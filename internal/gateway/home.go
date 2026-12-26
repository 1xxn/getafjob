package gateway

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"sync"
	"time"

	"connectrpc.com/connect/v2"
	"connectrpc.com/connect/v2/connecthttp"
	"google.golang.org/protobuf/types/known/durationpb"
	"google.golang.org/protobuf/types/known/timestamppb"

	"github.com/1xxn/getafjob/internal/application"
	runnerv1 "github.com/1xxn/getafjob/internal/gen/proto/runner/v1"
	"github.com/1xxn/getafjob/internal/gen/proto/runner/v1/runnerv1connect"
	"github.com/1xxn/getafjob/internal/runner/agent"
	"github.com/1xxn/getafjob/internal/runner/browser"
)

// Runs in the user's own browser. The run itself works here, with the same agent, limits and submit register as every
// other; the extension only carries out its steps in the page.

const (
	homeWait = 20 * time.Second // a service worker loses a request that takes longer than 30 s
	// homeGone is how long a run waits for its extension. A worker the browser stopped comes back with an alarm, within a
	// minute; after reapIdle the run would count as lost.
	homeGone    = 90 * time.Second
	homeAgain   = time.Minute
	homeNoQueue = 5 * time.Minute
	printWait   = 100 * time.Second
	// maxStep is what the result of a step may bring: a page with all its frames.
	maxStep = 4 << 20
)

// homeRun is a run whose page is in a user's browser.
type homeRun struct {
	id   string
	stop context.CancelFunc

	one sync.Mutex // held while a step is on its way

	mu      sync.Mutex
	n       int32
	step    []byte // JSON; nil: none is open
	files   map[string]string
	answers chan homeAnswer
	changed chan struct{} // closed when step or over changes
	over    bool
}

type homeAnswer struct {
	result string
	err    error
}

var _ browser.Far = (*homeRun)(nil)

func newHomeRun(id string, stop context.CancelFunc) *homeRun {
	return &homeRun{id: id, stop: stop, changed: make(chan struct{})}
}

// signal wakes whoever waits for a change. h.mu is held.
func (h *homeRun) signal() {
	close(h.changed)
	h.changed = make(chan struct{})
}

// Do implements browser.Far.
func (h *homeRun) Do(ctx context.Context, s browser.FarStep) (json.RawMessage, error) {
	h.one.Lock()
	defer h.one.Unlock()
	return h.do(ctx, s)
}

func (h *homeRun) do(ctx context.Context, s browser.FarStep) (json.RawMessage, error) {
	b, err := json.Marshal(s)
	if err != nil {
		return nil, err
	}
	answers := make(chan homeAnswer, 1)
	h.mu.Lock()
	if h.over {
		h.mu.Unlock()
		return nil, browser.ErrFarGone
	}
	h.n++
	h.step, h.answers = b, answers
	h.signal()
	h.mu.Unlock()
	t := time.NewTimer(homeGone)
	defer t.Stop()
	select {
	case a := <-answers:
		if a.err != nil {
			return nil, a.err
		}
		return json.RawMessage(a.result), nil
	case <-ctx.Done():
		return nil, ctx.Err()
	case <-t.C:
		h.end()
		return nil, browser.ErrFarGone
	}
}

// Upload implements browser.Far.
func (h *homeRun) Upload(ctx context.Context, frame int, id string, paths []string) (names []string, err error) {
	h.one.Lock()
	defer h.one.Unlock()
	files := map[string]string{}
	s := browser.FarStep{Do: browser.FarUpload, Frame: frame, Arg: id}
	for _, p := range paths {
		name := filepath.Base(p)
		files[name], s.Files = p, append(s.Files, name)
	}
	set := func(f map[string]string) { h.mu.Lock(); h.files = f; h.mu.Unlock() }
	set(files)
	defer set(nil)
	raw, err := h.do(ctx, s)
	if err != nil {
		return nil, err
	}
	return names, json.Unmarshal(raw, &names)
}

// answer takes the result of a step; one that comes twice counts once.
func (h *homeRun) answer(n int32, result, fault string) {
	h.mu.Lock()
	defer h.mu.Unlock()
	if n != h.n || h.step == nil {
		return
	}
	a := homeAnswer{result: result}
	switch {
	case fault != "":
		a.err = fmt.Errorf("the browser: %s", clip(fault, 200))
	case !json.Valid([]byte(result)):
		a.result = "null"
	}
	h.step = nil
	h.answers <- a
}

// next waits for a step and returns its number, 0 for none within homeWait; over when the run has ended.
func (h *homeRun) next(ctx context.Context) (n int32, step string, over bool) {
	t := time.NewTimer(homeWait)
	defer t.Stop()
	for {
		h.mu.Lock()
		n, b, over, changed := h.n, h.step, h.over, h.changed
		h.mu.Unlock()
		if over || b != nil {
			return n, string(b), over
		}
		select {
		case <-changed:
		case <-t.C:
			return 0, "", false
		case <-ctx.Done():
			return 0, "", false
		}
	}
}

// end lets nobody wait for the page any more.
func (h *homeRun) end() {
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.over {
		return
	}
	h.over = true
	if h.step != nil {
		h.step = nil
		h.answers <- homeAnswer{err: browser.ErrFarGone}
	}
	h.signal()
}

// inside carries calls of the run to the service of this very process.
type inside struct{ h http.Handler }

type answerWriter struct {
	head http.Header
	code int
	body bytes.Buffer
}

func (w *answerWriter) Header() http.Header         { return w.head }
func (w *answerWriter) WriteHeader(code int)        { w.code = code }
func (w *answerWriter) Write(b []byte) (int, error) { return w.body.Write(b) }

// RoundTrip implements http.RoundTripper.
func (x inside) RoundTrip(r *http.Request) (*http.Response, error) {
	w := &answerWriter{head: http.Header{}, code: http.StatusOK}
	in := r.Clone(r.Context())
	if in.Body == nil {
		in.Body = http.NoBody
	}
	x.h.ServeHTTP(w, in)
	if err := r.Context().Err(); err != nil {
		return nil, err
	}
	return &http.Response{Status: http.StatusText(w.code), StatusCode: w.code, Proto: "HTTP/1.1", ProtoMajor: 1, ProtoMinor: 1,
		Header: w.head, Body: io.NopCloser(&w.body), ContentLength: int64(w.body.Len()), Request: r}, nil
}

func (s *Server) insideClient() runnerv1connect.RunnerServiceClient {
	mux := http.NewServeMux()
	s.Mount(mux)
	return runnerv1connect.NewRunnerServiceClient(connect.NewClient(connecthttp.NewTransport(&http.Client{Transport: inside{mux}}, "http://inside")))
}

type extensionService struct{ s *Server }

var _ runnerv1connect.ExtensionServiceHandler = extensionService{}

func (x extensionService) who(ctx context.Context) (*application.Device, error) {
	d, err := x.s.device(ctx, callToken(ctx))
	if err == nil && d.Kind != application.DeviceExtension {
		return nil, connect.NewError(connect.CodePermissionDenied, "only for the extension")
	}
	return d, err
}

func (s *Server) homeRunOf(d *application.Device, run string) *homeRun {
	v, ok := s.homes.Load(d.ID)
	if !ok || run != "" && v.(*homeRun).id != run {
		return nil
	}
	return v.(*homeRun)
}

// Next implements the service.
func (x extensionService) Next(ctx context.Context, req *runnerv1.NextRequest) (*runnerv1.NextResponse, error) {
	d, err := x.who(ctx)
	if err != nil {
		return nil, err
	}
	h := x.s.homeRunOf(d, req.GetRun())
	var last *application.DeviceWork
	switch {
	case req.GetRun() == "" && h != nil: // the browser was closed in the middle: its page is gone
		h.end()
		return x.idle(ctx, d, req, 3*time.Second)
	case req.GetRun() != "" && h == nil:
		return x.idle(ctx, d, req, time.Second)
	case h == nil:
		if req.GetPaused() || x.s.DevicesOn == nil || !x.s.DevicesOn(ctx) {
			return x.idle(ctx, d, req, homeNoQueue)
		}
		if h, err = x.s.startHome(ctx, d); err != nil {
			return nil, err
		}
		if h == nil {
			again := homeNoQueue
			if q, err := x.s.Apps.QueueItems(ctx, d.UserID); err != nil || len(q) > 0 {
				again = homeAgain
			}
			return x.idle(ctx, d, req, again)
		}
		last, _ = x.s.Devices.Report(ctx, *d, req.GetVersion(), false) // what it is about to work on
	case req.GetStep() > 0:
		h.answer(req.GetStep(), req.GetResultJson(), req.GetError())
	}
	n, step, over := h.next(ctx)
	if over {
		return x.idle(ctx, d, req, time.Second)
	}
	return &runnerv1.NextResponse{Run: h.id, Step: n, StepJson: step, Last: deviceWork(last)}, nil
}

func (x extensionService) idle(ctx context.Context, d *application.Device, req *runnerv1.NextRequest, again time.Duration) (*runnerv1.NextResponse, error) {
	last, err := x.s.Devices.Report(ctx, *d, req.GetVersion(), req.GetPaused())
	if err != nil {
		return nil, err
	}
	return &runnerv1.NextResponse{AgainIn: durationpb.New(again), Last: deviceWork(last)}, nil
}

func deviceWork(last *application.DeviceWork) *runnerv1.DeviceWork {
	if last == nil {
		return nil
	}
	return &runnerv1.DeviceWork{Title: last.Title, Company: last.Company, State: string(last.State), At: timestamppb.New(last.At), Running: last.Running}
}

// File implements the service.
func (x extensionService) File(ctx context.Context, req *runnerv1.FileRequest) (*runnerv1.FileResponse, error) {
	d, err := x.who(ctx)
	if err != nil {
		return nil, err
	}
	path := ""
	if h := x.s.homeRunOf(d, req.GetRun()); h != nil && req.GetRun() != "" {
		h.mu.Lock()
		path = h.files[req.GetName()]
		h.mu.Unlock()
	}
	if path == "" {
		return nil, connect.NewError(connect.CodeNotFound, "not a file of this step")
	}
	b, err := os.ReadFile(path) // by the name the run gave it, never one from outside
	if err != nil {
		return nil, err
	}
	return &runnerv1.FileResponse{Content: b}, nil
}

// startHome leases an application for the extension and starts its run here; nil when there is none.
func (s *Server) startHome(ctx context.Context, d *application.Device) (*homeRun, error) {
	run, ref, err := s.lease(ctx, "extension-"+d.ID.String()[:8], d)
	if err != nil || run == nil {
		return nil, err
	}
	rctx, stop := context.WithCancel(context.WithoutCancel(ctx)) // the run outlives this call
	h := newHomeRun(run.GetRunId(), stop)
	s.homes.Store(d.ID, h)
	sess := NewHandoffSession(ref.UserID)
	sess.AtHome = true
	s.handoffs.Store(ref.AppID, sess)
	a := &agent.Agent{Client: s.insideClient(), Logger: s.Logger, Wait: 10 * time.Second,
		QuestionHold: 30 * time.Second} // the extension does one at a time: a question must not hold up the next for long
	home := agent.Home{Page: h, Print: s.print, Resume: func(ctx context.Context) error {
		sess, ok := s.SessionFor(ref.AppID)
		if !ok {
			return ErrNotWaiting
		}
		return s.resume(ctx, ref.UserID, ref.AppID, sess, "extension", &runnerv1.HandoffEvent{Msg: &runnerv1.HandoffEvent_Resume{Resume: true}})
	}}
	go func() {
		defer stop()
		if err := a.RunHome(rctx, run, home); err != nil {
			s.Logger.WarnContext(rctx, "run in the user's browser ended with an error", "run", h.id, "err", err)
		}
		h.end()
		s.homes.CompareAndDelete(d.ID, h)
	}()
	return h, nil
}

// printJob is a page one of the server's runners prints for a run in a user's browser.
type printJob struct {
	id   string
	page string
	done chan []byte
}

// print has a page printed. Without a runner of the server nothing can: the run is tried again later then.
func (s *Server) print(ctx context.Context, page string) ([]byte, error) {
	j := &printJob{id: rand.Text(), page: page, done: make(chan []byte, 1)}
	s.printing.Lock()
	s.prints = append(s.prints, j)
	s.printing.Unlock()
	defer func() {
		s.printing.Lock()
		s.prints = slices.DeleteFunc(s.prints, func(x *printJob) bool { return x == j })
		s.printing.Unlock()
		s.printed.Delete(j.id)
	}()
	ctx, cancel := context.WithTimeout(ctx, printWait)
	defer cancel()
	select {
	case pdf := <-j.done:
		if !bytes.HasPrefix(pdf, []byte("%PDF-")) {
			return nil, errors.New("the document could not be printed")
		}
		return pdf, nil
	case <-ctx.Done():
		return nil, errors.New("no runner of the server printed the document")
	}
}

// nextPrint hands the oldest page to a runner.
func (s *Server) nextPrint() *runnerv1.Print {
	s.printing.Lock()
	defer s.printing.Unlock()
	if len(s.prints) == 0 {
		return nil
	}
	j := s.prints[0]
	s.prints = s.prints[1:]
	s.printed.Store(j.id, j)
	return &runnerv1.Print{Id: j.id, Page: j.page}
}

// Printed implements the service.
func (s *Server) Printed(ctx context.Context, req *runnerv1.PrintedRequest) (*runnerv1.PrintedResponse, error) {
	if dev, err := s.runner(ctx); err != nil {
		return nil, err
	} else if dev != nil {
		return nil, connect.NewError(connect.CodePermissionDenied, "only for runners of the server")
	}
	if v, ok := s.printed.LoadAndDelete(req.GetId()); ok {
		v.(*printJob).done <- req.GetPdf()
	}
	return &runnerv1.PrintedResponse{}, nil
}
