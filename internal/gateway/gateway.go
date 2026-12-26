// Package gateway serves the runner gateway (ADR 0007): runners lease one run at a time over Connect RPC with only
// the data it needs and a short-lived token; they never reach the database.
package gateway

import (
	"bytes"
	"cmp"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"slices"
	"strings"
	"sync"
	"time"

	"connectrpc.com/connect/v2"
	"connectrpc.com/connect/v2/connecthttp"
	"github.com/google/uuid"
	gotel "go.opentelemetry.io/otel"
	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/metric"
	"google.golang.org/protobuf/types/known/durationpb"
	"google.golang.org/protobuf/types/known/timestamppb"

	"github.com/1xxn/getafjob/internal/application"
	runnerv1 "github.com/1xxn/getafjob/internal/gen/proto/runner/v1"
	"github.com/1xxn/getafjob/internal/gen/proto/runner/v1/runnerv1connect"
	"github.com/1xxn/getafjob/internal/runner/ats"
)

// Limits of run calls.
const (
	MaxMessage    = 12 << 20 // a screenshot plus page data
	maxScreenshot = 8 << 20
	maxData       = 256 << 10
)

// Data assembles what a run needs (profile facts, answers, texts, documents) without the run's ID and token.
type Data interface {
	RunData(ctx context.Context, userID uuid.UUID, jobID int64) (*runnerv1.Run, error)
	Document(ctx context.Context, userID uuid.UUID, documentID string) ([]byte, error)
}

// Resolution is a value the server found for the question at Index; ID names what is stored about it.
type Resolution struct {
	Index  int
	ID     uuid.UUID
	Answer string
}

// Resolver finds the values of form questions the runner has none for. Questions it leaves out go to the user.
type Resolver interface {
	Resolve(ctx context.Context, userID, appID uuid.UUID, page string, qs []application.Question) ([]Resolution, error)
}

// Screenshots keeps run screenshots sealed per user (blob store).
type Screenshots interface {
	Put(ctx context.Context, userID uuid.UUID, key string, data []byte) error
}

// PortalSessionSaver stores the session cookies of a new sign-in in the remote browser, keeping the daily limit.
type PortalSessionSaver interface {
	RefreshCookies(ctx context.Context, userID uuid.UUID, portal string, cookiesJSON []byte) error
}

// Server implements the runner service.
type Server struct {
	Runs *application.Runs
	Apps *application.Service
	Data Data
	// Answers answers form questions on the server (nil: all go to the user).
	Answers Resolver
	Shots   Screenshots
	Secret  string // shared by the server's runners; empty: no runner can register
	// Devices connects the users' own computers, which come in over Public; DevicesOn is the operator's switch. Nil: only
	// the server's runners lease.
	Devices   *application.Devices
	DevicesOn func(ctx context.Context) bool
	// ExtensionOn lets extensions connect that only save jobs and fill in forms, also while DevicesOn is off (nil: no).
	ExtensionOn func(ctx context.Context) bool
	Logger      *slog.Logger
	Notify      func(ctx context.Context, userID, appID uuid.UUID)
	// NotifyCheck tells the user who is away that checks wait for them, once until a round (nil: no notice).
	NotifyCheck func(ctx context.Context, userID, appID uuid.UUID)
	// NotifyApproval tells the user that a filled application waits for the approval (nil: no notice).
	NotifyApproval func(ctx context.Context, userID, appID uuid.UUID)
	// Ended is called when a run no longer works on an application, so the user's next ones can be planned.
	Ended        func(ctx context.Context, userID uuid.UUID)
	ATSMetrics   *ats.Tracker
	Portals      PortalSessionSaver
	StepDuration metric.Float64Histogram
	// Forms keeps what runs see of application forms, per job (nil: nothing is kept).
	Forms FormSink
	// Accounts keeps the users' accounts with employers' sites (nil: no run gets one).
	Accounts SiteAccounts
	// Presence tells whether the user is there to take a check (nil: always).
	Presence Presence
	// ReadsMail reports whether codes and links from the user's mail reach a waiting run by themselves (DeliverCode,
	// DeliverLink); such a run keeps its browser without the user. Nil: they do not.
	ReadsMail func(ctx context.Context, userID uuid.UUID) bool
	// Paused, when set and true, hands out no run (maintenance mode, #518); runs already going are parked elsewhere.
	Paused func(ctx context.Context) bool
	// Seen hears that a runner asks for work, every few seconds; nil: nobody.
	Seen      func(ctx context.Context, r RunnerSeen)
	leasing   sync.RWMutex // held for reading while a run is handed out
	draining  bool         // behind leasing: no run is handed out any more
	handoffs  sync.Map     // map[uuid.UUID]*HandoffSession
	runners   sync.Map     // map[string]runnerSession
	runSteps  sync.Map     // map[uuid.UUID]runStepState
	frameAuth sync.Map     // map[string]frameGrant, token -> run for screencast frames
	seen      sync.Map     // map[uuid.UUID]time.Time, run -> last call of its runner
	sessionOf sync.Map     // map[string]uuid.UUID, run token -> application of its live session
	homes     sync.Map     // map[uuid.UUID]*homeRun, device -> its run
	printing  sync.Mutex
	prints    []*printJob // behind printing: nobody took them yet
	printed   sync.Map    // map[string]*printJob, taken by a runner
}

// Lost runs: a runner calls at least every keepalive interval (agent: 20 s); after reapIdle without a call the
// run's browser is gone and its application is parked.
const (
	reapIdle  = 2 * time.Minute
	reapEvery = 30 * time.Second
)

// ReapLost parks, every reapEvery until ctx ends, the applications of runs whose runner stopped calling (#160).
// After a server restart every unfinished run gets reapIdle from the start to call again. It also hands over what only a
// user's own computer could send and none is there for.
func (s *Server) ReapLost(ctx context.Context) {
	since := time.Now()
	lastSeen := func(id uuid.UUID) (time.Time, bool) {
		v, ok := s.seen.Load(id)
		if !ok {
			return time.Time{}, false
		}
		return v.(time.Time), true
	}
	t := time.NewTicker(reapEvery)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		}
		n, err := s.Runs.ReapLost(ctx, lastSeen, since, reapIdle)
		if n > 0 && s.Logger != nil {
			s.Logger.WarnContext(ctx, "parked runs whose runner stopped", "count", n)
		}
		if s.Devices != nil {
			_, derr := s.Devices.LeaveToUser(ctx)
			err = errors.Join(err, derr)
		}
		if err != nil && s.Logger != nil {
			s.Logger.WarnContext(ctx, "reap lost runs", "err", err)
		}
		now := time.Now()
		s.seen.Range(func(k, v any) bool {
			if now.Sub(v.(time.Time)) >= reapIdle {
				s.seen.Delete(k)
			}
			return true
		})
		s.runSteps.Range(func(k, v any) bool {
			if now.Sub(v.(runStepState).at) >= reapIdle {
				s.runSteps.Delete(k)
			}
			return true
		})
	}
}

// drainEvery is how often Drain looks whether everything is sent.
const drainEvery = 300 * time.Millisecond

// Drain prepares the end of the server: no run is handed out any more, runs that fill in a form or wait are set aside and
// go on later, and it returns once none is submitting. The server has to answer calls until then. When ctx ends before,
// its error says that a submit has no result yet. There is no way back.
func (s *Server) Drain(ctx context.Context) error {
	s.leasing.Lock() // waits for a run that is being handed out
	s.draining = true
	s.leasing.Unlock()
	t := time.NewTicker(drainEvery)
	defer t.Stop()
	for {
		n, err := s.Runs.Drain(ctx)
		if err == nil && n == 0 {
			return nil
		}
		if err != nil && ctx.Err() == nil && s.Logger != nil {
			s.Logger.WarnContext(ctx, "drain", "err", err)
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-t.C:
		}
	}
}

// frameGrantTTL bounds how long a frame call trusts an earlier token check; frames only publish to viewers.
const frameGrantTTL = 10 * time.Second

type frameGrant struct {
	ref     application.RunRef
	expires time.Time
}

type runStepState struct {
	at      time.Time
	job     int64
	adapter string
	portal  string
	docs    []string
}

type runnerSession struct {
	version string
	places  int
}

// HandoffSession is the live view of one run: the runner publishes screencast frames for the whole run, any number
// of viewers subscribe, and viewer input reaches the runner while it waits for the user.
type HandoffSession struct {
	UserID uuid.UUID
	AtHome bool // its page is in the user's own browser: there is no picture of it
	Input  chan *runnerv1.HandoffEvent
	Done   chan struct{}
	once   sync.Once
	mu     sync.Mutex
	last   []byte
	subs   map[chan []byte]struct{}
	waited time.Time // last time the runner waited for input, i.e. the user has control
	asked  Turn      // what the run waits for; Kind is empty while it works
}

// turn is what the run waits for right now; an empty Kind: nothing.
func (h *HandoffSession) turn() Turn {
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.asked
}

func (h *HandoffSession) ask(t Turn) {
	h.mu.Lock()
	h.asked = t
	h.mu.Unlock()
}

func (h *HandoffSession) viewers() int {
	h.mu.Lock()
	defer h.mu.Unlock()
	return len(h.subs)
}

// interactiveFor is how long after its last wait call the runner still counts as waiting for input; the runner
// repeats the call at least every 3 seconds while it holds the handoff.
const interactiveFor = 5 * time.Second

// MarkWaiting records that the runner waits for the user right now.
func (h *HandoffSession) MarkWaiting() {
	h.mu.Lock()
	h.waited = time.Now()
	h.mu.Unlock()
}

// Interactive reports whether the runner currently waits for the user, so viewer input reaches the page.
func (h *HandoffSession) Interactive() bool {
	h.mu.Lock()
	defer h.mu.Unlock()
	return time.Since(h.waited) < interactiveFor
}

// NewHandoffSession starts the live view session of one run of the user.
func NewHandoffSession(userID uuid.UUID) *HandoffSession {
	return &HandoffSession{UserID: userID, Input: make(chan *runnerv1.HandoffEvent, 50), Done: make(chan struct{}),
		subs: map[chan []byte]struct{}{}}
}

func (h *HandoffSession) closeDone() {
	h.once.Do(func() { close(h.Done) })
}

// LastFrame returns the most recent screencast frame of the session, if any.
func (h *HandoffSession) LastFrame() []byte {
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.last
}

// Subscribe returns a channel with the newest frames for one viewer; a slow viewer skips frames instead of
// slowing down others. Call the returned func to unsubscribe.
func (h *HandoffSession) Subscribe() (<-chan []byte, func()) {
	ch := make(chan []byte, 2)
	h.mu.Lock()
	h.subs[ch] = struct{}{}
	h.mu.Unlock()
	return ch, func() {
		h.mu.Lock()
		delete(h.subs, ch)
		h.mu.Unlock()
	}
}

// Publish stores the newest frame and hands it to every viewer.
func (h *HandoffSession) Publish(f []byte) {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.last = f
	for ch := range h.subs {
		select {
		case ch <- f:
		default: // drop the oldest queued frame, keep the newest
			select {
			case <-ch:
			default:
			}
			select {
			case ch <- f:
			default:
			}
		}
	}
}

// SessionFor returns the active handoff session of an application, if any.
func (s *Server) SessionFor(appID uuid.UUID) (*HandoffSession, bool) {
	v, ok := s.handoffs.Load(appID)
	if !ok {
		return nil, false
	}
	return v.(*HandoffSession), true
}

var _ runnerv1connect.RunnerServiceHandler = (*Server)(nil)

// Mount mounts the service onto mux.
func (s *Server) Mount(mux *http.ServeMux) {
	srv := connect.NewServer()
	runnerv1connect.RegisterRunnerServiceHandler(srv, s)
	connecthttp.Mount(mux, srv, connecthttp.WithReadMaxBytes(MaxMessage))
}

func bearer(h *connect.Header) string {
	if h == nil {
		return ""
	}
	v := h.Get("Authorization")
	if t, ok := strings.CutPrefix(v, "Bearer "); ok {
		return strings.TrimSpace(t)
	}
	return ""
}

// runner checks who asks for work: on the internal address one of the server's runners by the secret (constant time), on
// the public one a user's computer by its token. Neither is accepted at the other's.
func (s *Server) runner(ctx context.Context) (*application.Device, error) {
	info, _ := connect.CallInfoForServerContext(ctx)
	var h *connect.Header
	if info != nil {
		h = info.RequestHeader()
	}
	tok := bearer(h)
	if tok == "" {
		return nil, connect.NewError(connect.CodeUnauthenticated, "missing token")
	}
	if public(ctx) {
		return s.device(ctx, tok)
	}
	if s.Secret != "" {
		got, want := sha256.Sum256([]byte(tok)), sha256.Sum256([]byte(s.Secret))
		if subtle.ConstantTimeCompare(got[:], want[:]) == 1 {
			return nil, nil //nolint:nilnil // no device: a runner of the server
		}
	}
	return nil, connect.NewError(connect.CodeUnauthenticated, "runner not authenticated")
}

// run returns the run of the call's token.
func (s *Server) run(ctx context.Context) (application.RunRef, error) {
	info, _ := connect.CallInfoForServerContext(ctx)
	var h *connect.Header
	if info != nil {
		h = info.RequestHeader()
	}
	ref, err := s.Runs.Authorize(ctx, bearer(h))
	if errors.Is(err, application.ErrNoRun) {
		return ref, connect.NewError(connect.CodeUnauthenticated, err.Error())
	}
	if err == nil {
		s.seen.Store(ref.RunID, time.Now())
	}
	return ref, err
}

// callToken returns the bearer token of a run call.
func callToken(ctx context.Context) string {
	info, _ := connect.CallInfoForServerContext(ctx)
	if info == nil {
		return ""
	}
	return bearer(info.RequestHeader())
}

// frameRun authorizes a screencast frame call.
func (s *Server) frameRun(ctx context.Context) (application.RunRef, error) {
	ref, err := s.granted(ctx, callToken(ctx))
	if errors.Is(err, application.ErrNoRun) {
		return ref, connect.NewError(connect.CodeUnauthenticated, err.Error())
	}
	if err == nil {
		s.seen.Store(ref.RunID, time.Now())
	}
	return ref, err
}

// granted returns the run of a token, reusing a check from the last frameGrantTTL.
func (s *Server) granted(ctx context.Context, token string) (application.RunRef, error) {
	if v, ok := s.frameAuth.Load(token); ok && time.Now().Before(v.(frameGrant).expires) {
		return v.(frameGrant).ref, nil
	}
	ref, err := s.Runs.Authorize(ctx, token)
	if err != nil {
		s.frameAuth.Delete(token)
		return ref, err
	}
	s.frameAuth.Store(token, frameGrant{ref: ref, expires: time.Now().Add(frameGrantTTL)})
	return ref, nil
}

// code maps application errors to Connect codes.
func code(err error) error {
	switch {
	case err == nil:
		return nil
	case errors.Is(err, application.ErrTransition), errors.Is(err, application.ErrAlreadySubmitted),
		errors.Is(err, application.ErrConflict):
		return connect.NewError(connect.CodeFailedPrecondition, err.Error())
	case errors.Is(err, application.ErrNoRun):
		return connect.NewError(connect.CodeUnauthenticated, err.Error())
	case errors.Is(err, application.ErrNeedsApproval):
		return connect.NewError(connect.CodeAborted, err.Error())
	case errors.Is(err, application.ErrExcluded), errors.Is(err, application.ErrDuplicate),
		errors.Is(err, application.ErrCompanyWindow), errors.Is(err, application.ErrClosed), errors.Is(err, application.ErrStopped),
		errors.Is(err, application.ErrPlan):
		return connect.NewError(connect.CodePermissionDenied, err.Error())
	default:
		return err
	}
}

// Register announces a runner; the ID only names it in logs and leases.
func (s *Server) Register(ctx context.Context, req *runnerv1.RegisterRequest) (*runnerv1.RegisterResponse, error) {
	if _, err := s.runner(ctx); err != nil {
		return nil, err
	}
	b := make([]byte, 8)
	_, _ = rand.Read(b)
	runnerID := "runner-" + hex.EncodeToString(b)
	s.runners.Store(runnerID, runnerSession{version: req.GetVersion(), places: int(req.GetMaxParallel())})
	return &runnerv1.RegisterResponse{RunnerId: runnerID,
		HeartbeatInterval: durationpb.New(30 * time.Second)}, nil
}

// Heartbeat keeps a runner registered.
func (s *Server) Heartbeat(ctx context.Context, req *runnerv1.HeartbeatRequest) (*runnerv1.HeartbeatResponse, error) {
	if _, err := s.runner(ctx); err != nil {
		return nil, err
	}
	return &runnerv1.HeartbeatResponse{}, nil
}

// RunnerSeen is a runner of the server that asks for work. After a restart of the server its version and places are not known.
type RunnerSeen struct {
	ID, Version string
	Places      int
}

func (s *Server) sawRunner(ctx context.Context, id string) {
	if s.Seen == nil {
		return
	}
	x := RunnerSeen{ID: id}
	if v, ok := s.runners.Load(id); ok {
		r := v.(runnerSession)
		x.Version, x.Places = r.version, r.places
	}
	s.Seen(ctx, x)
}

// Lease hands out the next run.
func (s *Server) Lease(ctx context.Context, req *runnerv1.LeaseRequest) (*runnerv1.LeaseResponse, error) {
	dev, err := s.runner(ctx)
	if err != nil {
		return nil, err
	}
	runnerID := req.GetRunnerId()
	if runnerID == "" || len(runnerID) > 100 {
		return nil, connect.NewError(connect.CodeInvalidArgument, "runner id")
	}
	if dev == nil {
		s.sawRunner(ctx, runnerID)
	}
	if dev != nil && dev.Kind == application.DeviceExtension {
		return nil, connect.NewError(connect.CodePermissionDenied, "the extension gets its steps from ExtensionService")
	}
	if dev == nil && req.GetPrints() {
		if p := s.nextPrint(); p != nil {
			return &runnerv1.LeaseResponse{Print: p}, nil
		}
	}
	run, _, err := s.lease(ctx, runnerID, dev)
	return &runnerv1.LeaseResponse{Run: run}, err
}

// lease hands out the next run; nil when there is none.
func (s *Server) lease(ctx context.Context, runnerID string, dev *application.Device) (*runnerv1.Run, application.RunRef, error) {
	none := application.RunRef{}
	s.leasing.RLock()
	defer s.leasing.RUnlock()
	if s.draining || s.Paused != nil && s.Paused(ctx) {
		return nil, none, nil
	}
	// Who it is comes from the token, never from the runner ID: a computer gets only what its own user has.
	l, ok, err := s.Runs.Lease(ctx, runnerID, dev)
	if err != nil || !ok {
		return nil, none, err
	}
	ref := application.RunRef{RunID: l.RunID, AppID: l.AppID, UserID: l.UserID}
	run, err := s.Data.RunData(ctx, l.UserID, l.JobID)
	if err != nil {
		_ = s.Runs.Park(ctx, ref, "run data: "+err.Error(), "")
		return nil, none, err
	}
	if dev != nil && dev.Kind == application.DeviceExtension {
		run.StartUrl = cmp.Or(ats.OwnAddress(l.Source, l.FormURL), run.GetStartUrl())
	}
	run.RunId, run.Token, run.ExpiresAt = l.RunID.String(), l.Token, timestamppb.New(l.ExpiresAt)
	urls := append([]string{run.GetStartUrl()}, run.GetOrigins()...)
	adapter := ats.Detect("", urls...)
	_ = s.Runs.SetAdapter(ctx, ref, adapter)
	docIDs := make([]string, 0, len(run.GetDocuments()))
	for _, d := range run.GetDocuments() {
		docIDs = append(docIDs, d.GetId())
	}
	s.runSteps.Store(ref.RunID, runStepState{at: time.Now(), job: l.JobID, adapter: adapter, portal: run.GetPortal(), docs: docIDs})
	s.Logger.InfoContext(ctx, "run leased", "run", l.RunID, "runner", runnerID, "host", l.Host)
	return run, ref, nil
}

// FetchDocument returns a document that belongs to the run.
func (s *Server) FetchDocument(ctx context.Context, req *runnerv1.FetchDocumentRequest) (*runnerv1.FetchDocumentResponse, error) {
	ref, err := s.run(ctx)
	if err != nil {
		return nil, err
	}
	id := req.GetDocumentId()
	allowed := false
	cached := false
	if val, ok := s.runSteps.Load(ref.RunID); ok {
		if docs := val.(runStepState).docs; docs != nil {
			cached = true
			allowed = slices.Contains(docs, id)
		}
	}
	if !cached {
		app, err := s.Apps.Get(ctx, ref.UserID, ref.AppID)
		if err != nil {
			return nil, err
		}
		run, err := s.Data.RunData(ctx, ref.UserID, app.JobID)
		if err != nil {
			return nil, err
		}
		allowed = slices.ContainsFunc(run.GetDocuments(), func(d *runnerv1.Document) bool { return d.GetId() == id })
	}
	if !allowed {
		return nil, connect.NewError(connect.CodePermissionDenied, "not a document of this run")
	}
	b, err := s.Data.Document(ctx, ref.UserID, id)
	if err != nil {
		return nil, err
	}
	return &runnerv1.FetchDocumentResponse{Content: b}, nil
}

// screenshot stores a PNG of the run and returns its key; empty input stores nothing.
func (s *Server) screenshot(ctx context.Context, ref application.RunRef, png []byte) (string, error) {
	if len(png) == 0 {
		return "", nil
	}
	if len(png) > maxScreenshot || !bytes.HasPrefix(png, []byte("\x89PNG\r\n\x1a\n")) {
		return "", connect.NewError(connect.CodeInvalidArgument, "screenshot must be a PNG of at most 8 MB")
	}
	key := fmt.Sprintf("runs/%s/%d.png", ref.RunID, time.Now().UnixNano())
	return key, s.Shots.Put(ctx, ref.UserID, key, png)
}

// Checkpoint records a step.
func (s *Server) Checkpoint(ctx context.Context, req *runnerv1.CheckpointRequest) (*runnerv1.CheckpointResponse, error) {
	ref, err := s.run(ctx)
	if err != nil {
		return nil, err
	}
	m := req
	data := m.GetDataJson()
	if len(data) == 0 {
		data = []byte("{}")
	}
	if len(data) > maxData || !json.Valid(data) || len(m.GetStep()) > 20 || len(m.GetUrl()) > 2000 {
		return nil, connect.NewError(connect.CodeInvalidArgument, "checkpoint too large or malformed")
	}
	key, err := s.screenshot(ctx, ref, m.GetScreenshot())
	if err != nil {
		return nil, err
	}
	if cookies := m.GetUpdatedSessionCookiesJson(); len(cookies) > 0 && s.Portals != nil {
		portal := ""
		if val, ok := s.runSteps.Load(ref.RunID); ok {
			portal = val.(runStepState).portal
		} else if s.Apps != nil && s.Data != nil {
			if app, err := s.Apps.Get(ctx, ref.UserID, ref.AppID); err == nil {
				if run, err := s.Data.RunData(ctx, ref.UserID, app.JobID); err == nil {
					portal = run.GetPortal()
				}
			}
		}
		if portal != "" {
			_ = s.Portals.RefreshCookies(ctx, ref.UserID, portal, cookies)
		}
	}
	s.recordStepDuration(ctx, ref, m.GetStep())
	err = s.Runs.Checkpoint(ctx, ref, application.Checkpoint{Step: m.GetStep(), Page: int(m.GetPage()), URL: m.GetUrl(),
		Data: data, Screenshot: key})
	return &runnerv1.CheckpointResponse{}, err
}

// Ask hands the run to the user.
func (s *Server) Ask(ctx context.Context, req *runnerv1.AskRequest) (*runnerv1.AskResponse, error) {
	ref, err := s.run(ctx)
	if err != nil {
		return nil, err
	}
	qs := req.GetQuestions()
	if len(qs) == 0 || len(qs) > maxQuestions {
		return nil, connect.NewError(connect.CodeInvalidArgument, "between 1 and 50 questions")
	}
	if err := s.Runs.Ask(ctx, ref, questions(qs, 300)); err != nil {
		return nil, code(err)
	}
	s.recordATSOutcome(ctx, ref, ats.OutcomeAsked)
	kind, viewers := clip(qs[0].GetKind(), 20), 0
	if v, ok := s.handoffs.Load(ref.AppID); ok {
		sess := v.(*HandoffSession)
		viewers = sess.viewers()
		sess.ask(Turn{Kind: kind, Page: clip(req.GetPage(), 2000), Since: time.Now()})
	}
	away := kind != application.QuestionField && s.away(ctx, ref.UserID, kind, viewers)
	switch {
	case !away && s.Notify != nil:
		s.Notify(ctx, ref.UserID, ref.AppID)
	case away && s.NotifyCheck != nil && s.firstCheck(ctx, ref):
		s.NotifyCheck(ctx, ref.UserID, ref.AppID)
	}
	s.ended(ctx, ref)
	return &runnerv1.AskResponse{Away: away}, nil
}

// firstCheck reports whether no other application waits for a check yet: checks are collected for one round, so the user
// hears of the first one only.
func (s *Server) firstCheck(ctx context.Context, ref application.RunRef) bool {
	n, err := s.Apps.Checks(ctx, ref.UserID)
	return err != nil || n == 0
}

const (
	maxQuestions = 50
	maxOptions   = 300 // lists of countries and nationalities have about 250
)

// questions reads the runner's questions with everything the page wrote cut to a length; labels up to label bytes.
func questions(qs []*runnerv1.Question, label int) []application.Question {
	out := make([]application.Question, len(qs))
	for i, q := range qs {
		var opts []string
		for _, o := range q.GetOptions() {
			if len(opts) == maxOptions {
				break
			}
			opts = append(opts, clip(o, 200))
		}
		out[i] = application.Question{Kind: clip(q.GetKind(), 20), Label: clip(q.GetLabel(), label), Input: clip(q.GetInput(), 20),
			Options: opts, Hint: clip(q.GetHint(), 300), Section: clip(q.GetSection(), 100), Required: q.GetRequired(),
			MaxLength: int(max(q.GetMaxLength(), 0))}
	}
	return out
}

func (s *Server) ended(ctx context.Context, ref application.RunRef) {
	if s.Ended != nil {
		s.Ended(ctx, ref.UserID)
	}
}

// Resolve answers form questions from what the user gave and allowed. Whatever it cannot answer stays out of the
// response; the runner then asks the user.
func (s *Server) Resolve(ctx context.Context, req *runnerv1.ResolveRequest) (*runnerv1.ResolveResponse, error) {
	ref, err := s.run(ctx)
	if err != nil {
		return nil, err
	}
	res := &runnerv1.ResolveResponse{}
	qs := req.GetQuestions()
	if s.Answers == nil || len(qs) == 0 {
		return res, nil
	}
	if len(qs) > maxQuestions {
		qs = qs[:maxQuestions]
	}
	found, err := s.Answers.Resolve(ctx, ref.UserID, ref.AppID, clip(req.GetUrl(), 2000), questions(qs, 2000))
	if err != nil {
		s.Logger.WarnContext(ctx, "resolve form questions", "run", ref.RunID, "questions", len(qs), "err", err)
	}
	for _, r := range found {
		if r.Index >= 0 && r.Index < len(qs) {
			res.Resolutions = append(res.Resolutions, &runnerv1.Resolution{Question: int32(r.Index), Id: r.ID.String(), Answer: r.Answer}) //nolint:gosec // below maxQuestions
		}
	}
	s.Logger.InfoContext(ctx, "form questions resolved", "run", ref.RunID, "questions", len(qs), "resolved", len(res.Resolutions))
	return res, nil
}

// Bounced records that the form refused the submit.
func (s *Server) Bounced(ctx context.Context, req *runnerv1.BouncedRequest) (*runnerv1.BouncedResponse, error) {
	ref, err := s.run(ctx)
	if err != nil {
		return nil, err
	}
	return &runnerv1.BouncedResponse{}, code(s.Runs.Bounced(ctx, ref, clip(req.GetReason(), 1000)))
}

// BeginSubmit registers the submit.
func (s *Server) BeginSubmit(ctx context.Context, req *runnerv1.BeginSubmitRequest) (*runnerv1.BeginSubmitResponse, error) {
	ref, err := s.run(ctx)
	if err != nil {
		return nil, err
	}
	err = s.Runs.BeginSubmit(ctx, ref)
	if errors.Is(err, application.ErrNeedsApproval) && s.NotifyApproval != nil {
		s.NotifyApproval(ctx, ref.UserID, ref.AppID)
	}
	if err != nil {
		s.ended(ctx, ref)
	}
	return &runnerv1.BeginSubmitResponse{}, code(err)
}

// Submitted records the submit.
func (s *Server) Submitted(ctx context.Context, req *runnerv1.SubmittedRequest) (*runnerv1.SubmittedResponse, error) {
	ref, err := s.run(ctx)
	if err != nil {
		return nil, err
	}
	var effect any
	if e := req.GetEffectJson(); len(e) > 0 && len(e) <= maxData && json.Valid(e) {
		effect = json.RawMessage(e)
	}
	if req.GetUnclear() {
		err = s.Runs.Unclear(ctx, ref, effect)
	} else {
		err = s.Runs.Submitted(ctx, ref, req.GetConfirmed(), effect)
	}
	if err != nil {
		return nil, code(err)
	}
	if req.GetUnclear() && s.Notify != nil {
		s.Notify(ctx, ref.UserID, ref.AppID) // only the user can tell now whether it was sent
	}
	s.recordATSOutcome(ctx, ref, ats.OutcomeSubmitted)
	s.finishStepDuration(ctx, ref, "submit")
	s.ended(ctx, ref)
	return &runnerv1.SubmittedResponse{}, nil
}

// Park stops the run.
func (s *Server) Park(ctx context.Context, req *runnerv1.ParkRequest) (*runnerv1.ParkResponse, error) {
	ref, err := s.run(ctx)
	if err != nil {
		return nil, err
	}
	defer s.runSteps.Delete(ref.RunID)
	key, err := s.screenshot(ctx, ref, req.GetScreenshot())
	if err != nil {
		return nil, err
	}
	reason := clip(req.GetReason(), 1000)
	if err := s.Runs.Park(ctx, ref, reason, key); err != nil {
		return nil, code(err)
	}
	if !application.IsWaitingForUserPark(reason) {
		s.recordATSOutcome(ctx, ref, ats.OutcomeParked)
	}
	s.ended(ctx, ref)
	return &runnerv1.ParkResponse{}, nil
}

func (s *Server) recordATSOutcome(ctx context.Context, ref application.RunRef, outcome ats.Outcome) {
	if s.ATSMetrics == nil {
		return
	}
	if val, ok := s.runSteps.Load(ref.RunID); ok {
		if adapter := val.(runStepState).adapter; adapter != "" {
			s.ATSMetrics.Record(ctx, adapter, outcome)
			return
		}
	}
	var urls []string
	if s.Apps != nil && s.Data != nil {
		if app, err := s.Apps.Get(ctx, ref.UserID, ref.AppID); err == nil {
			if run, err := s.Data.RunData(ctx, ref.UserID, app.JobID); err == nil {
				urls = append([]string{run.GetStartUrl()}, run.GetOrigins()...)
			}
		}
	}
	s.ATSMetrics.Record(ctx, ats.Detect("", urls...), outcome)
}

func clip(s string, n int) string {
	if len(s) > n {
		return strings.ToValidUTF8(s[:n], "")
	}
	return s
}

// Handoff exchanges live screencast frames and user input during an interactive handoff.
func (s *Server) Handoff(ctx context.Context, req *runnerv1.HandoffRequest) (*runnerv1.HandoffResponse, error) {
	frame := req.GetFrame()
	var (
		ref application.RunRef
		err error
	)
	if len(frame) > 0 && !req.GetWait() && !req.GetDone() {
		ref, err = s.frameRun(ctx) // frames arrive many times a second; authorize from a short cache
	} else {
		ref, err = s.run(ctx)
	}
	token := callToken(ctx)
	if err != nil && req.GetDone() {
		// The run was finished (parked, submitted) before its runner closed the live view; the token no longer
		// authorizes calls, but it still names the session to close.
		if app, ok := s.sessionOf.LoadAndDelete(token); ok {
			if v, ok := s.handoffs.LoadAndDelete(app.(uuid.UUID)); ok {
				v.(*HandoffSession).closeDone()
			}
		}
		return &runnerv1.HandoffResponse{}, nil
	}
	if err != nil {
		return nil, err
	}
	if req.GetDone() {
		s.sessionOf.Delete(token)
		if v, ok := s.handoffs.LoadAndDelete(ref.AppID); ok {
			v.(*HandoffSession).closeDone()
		}
		s.seen.Delete(ref.RunID)
		s.frameAuth.Range(func(k, v any) bool {
			if v.(frameGrant).ref.AppID == ref.AppID {
				s.frameAuth.Delete(k)
			}
			return true
		})
		return &runnerv1.HandoffResponse{}, nil
	}
	v, _ := s.handoffs.LoadOrStore(ref.AppID, NewHandoffSession(ref.UserID))
	s.sessionOf.Store(token, ref.AppID)
	sess := v.(*HandoffSession)

	if len(frame) > 0 {
		if len(frame) <= maxScreenshot {
			sess.Publish(frame)
		}
		if !req.GetWait() {
			// A frame call never takes viewer input; only the runner's wait loop does, so no input is lost.
			return &runnerv1.HandoffResponse{}, nil
		}
	}

	var out []*runnerv1.HandoffEvent
	drain := func() {
		for {
			select {
			case ev := <-sess.Input:
				out = append(out, ev)
			default:
				return
			}
		}
	}
	if req.GetWait() {
		sess.MarkWaiting()
	}
	drain()
	if len(out) == 0 && req.GetWait() {
		select {
		case <-ctx.Done():
			return nil, ctx.Err()
		case <-time.After(3 * time.Second):
		case ev := <-sess.Input:
			out = append(out, ev)
			drain()
		}
	}
	if len(out) > 0 && slices.ContainsFunc(out, func(ev *runnerv1.HandoffEvent) bool { return ev.GetResume() || ev.GetPark() || ev.GetOpenLink() != "" }) {
		sess.ask(Turn{})
	}
	return &runnerv1.HandoffResponse{Events: out, Away: req.GetWait() && len(out) == 0 && s.away(ctx, ref.UserID, sess.turn().Kind, sess.viewers())}, nil
}

func (s *Server) histogram() metric.Float64Histogram {
	if s.StepDuration != nil {
		return s.StepDuration
	}
	h, err := gotel.Meter("github.com/1xxn/getafjob/internal/gateway").Float64Histogram(
		"getafjob.run.step.duration",
		metric.WithUnit("s"),
		metric.WithDescription("Duration of a run step in seconds."),
	)
	if err != nil {
		return nil
	}
	return h
}

func (s *Server) recordStepDuration(ctx context.Context, ref application.RunRef, step string) {
	val, ok := s.runSteps.Load(ref.RunID)
	if !ok {
		return
	}
	st := val.(runStepState)
	took := time.Since(st.at)
	s.runSteps.Store(ref.RunID, runStepState{at: time.Now(), job: st.job, adapter: st.adapter, portal: st.portal, docs: st.docs})
	if h := s.histogram(); h != nil {
		h.Record(ctx, took.Seconds(), metric.WithAttributes(
			attribute.String("step", step),
			attribute.String("adapter", st.adapter),
		))
	}
}

func (s *Server) finishStepDuration(ctx context.Context, ref application.RunRef, step string) {
	val, ok := s.runSteps.LoadAndDelete(ref.RunID)
	if !ok {
		return
	}
	st := val.(runStepState)
	took := time.Since(st.at)
	if h := s.histogram(); h != nil {
		h.Record(ctx, took.Seconds(), metric.WithAttributes(
			attribute.String("step", step),
			attribute.String("adapter", st.adapter),
		))
	}
}
