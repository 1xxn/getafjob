// Package agent is the runner's loop: it registers at the gateway, leases one run at a time, runs it in a fresh
// browser with only that run's documents, and reports every step over the run's token.
package agent

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"

	"connectrpc.com/connect/v2"
	"github.com/go-rod/rod/lib/proto"

	runnerv1 "github.com/1xxn/getafjob/internal/gen/proto/runner/v1"
	"github.com/1xxn/getafjob/internal/gen/proto/runner/v1/runnerv1connect"
	"github.com/1xxn/getafjob/internal/platform/applymode"
	"github.com/1xxn/getafjob/internal/platform/buildinfo"
	"github.com/1xxn/getafjob/internal/runner/ats"
	"github.com/1xxn/getafjob/internal/runner/browser"
	"github.com/1xxn/getafjob/internal/runner/engine"
	"github.com/1xxn/getafjob/internal/runner/executor"
	"github.com/1xxn/getafjob/internal/runner/planner"
)

// Agent leases and runs applications.
type Agent struct {
	Client      runnerv1connect.RunnerServiceClient
	Secret      string
	Browser     browser.Options
	Logger      *slog.Logger
	Poll        time.Duration // between leases when there is nothing to do; 0: 5 s
	Wait        time.Duration // per click; 0: the engine's default
	HandoffHold time.Duration // how long a handoff keeps the browser open; 0: 15 min
	// QuestionHold is the hold when every question can be answered in the form (no captcha, code or sign-in); the
	// browser is then closed to free the runner and the answer starts a new run (#201). 0: 2 min.
	QuestionHold time.Duration
	Stall        time.Duration // how long a page may do nothing before the run is stopped and tried again later; 0: 2 min
	Parallel     int           // runs that work at the same time; runs waiting for the user do not count; 0: 1
	Yield        time.Duration // when every browser is taken and there is work, a run whose user did nothing for so long is parked; 0: 1 min

	// Prints: a runner of the server also prints documents for runs in the users' browsers.
	Prints bool

	// Hold keeps the agent from asking for work while it reports true; what runs goes on. Nil: never.
	Hold func() bool

	drain drain
}

func (a *Agent) log() *slog.Logger {
	if a != nil && a.Logger != nil {
		return a.Logger
	}
	return slog.New(slog.DiscardHandler)
}

func auth(ctx context.Context, token string) context.Context {
	ctx, info := connect.NewClientContext(ctx)
	info.RequestHeader().Set("Authorization", "Bearer "+token)
	return ctx
}

// Run registers and works until ctx ends.
func (a *Agent) Run(ctx context.Context) error {
	poll := a.Poll
	if poll == 0 {
		poll = 5 * time.Second
	}
	var id string
	for id == "" { // the gateway may start after the runner
		reg, err := a.Client.Register(auth(ctx, a.Secret), &runnerv1.RegisterRequest{Version: buildinfo.Version,
			MaxParallel: int32(max(min(a.Parallel, 64), 1))})
		if err == nil {
			id = reg.GetRunnerId()
			break
		}
		if connect.CodeOf(err) == connect.CodeUnauthenticated {
			return fmt.Errorf("register at the gateway: %w", err)
		}
		a.Logger.WarnContext(ctx, "gateway not reachable yet", "err", err)
		select {
		case <-ctx.Done():
			return nil
		case <-time.After(poll):
		}
	}
	a.Logger.InfoContext(ctx, "runner registered", "runner", id, "parallel", max(a.Parallel, 1))
	sl := newSlots(a.Parallel, a.Yield)
	var wg sync.WaitGroup
	defer wg.Wait()
	runCtx := context.WithValue(ctx, waitKey{}, sl)
	draining := a.drain.started()
	for {
		select {
		case <-draining:
			return nil
		default:
		}
		if !sl.free() {
			select {
			case <-ctx.Done():
				return nil
			case <-draining:
				return nil
			case <-sl.changed:
			case <-time.After(poll): // a run may have waited long enough by now
			}
			continue
		}
		if a.Hold != nil && a.Hold() {
			select {
			case <-ctx.Done():
				return nil
			case <-draining:
				return nil
			case <-time.After(time.Second):
			}
			continue
		}
		l, err := a.Client.Lease(auth(ctx, a.Secret), &runnerv1.LeaseRequest{RunnerId: id, Prints: a.Prints})
		switch {
		case ctx.Err() != nil:
			return nil
		case err != nil:
			a.Logger.WarnContext(ctx, "lease failed", "err", err)
		case l.GetPrint() != nil:
			sl.start()
			wg.Go(func() {
				defer sl.end()
				a.print(runCtx, l.GetPrint())
			})
			continue
		case l.GetRun() != nil:
			run := l.GetRun()
			sl.start()
			wg.Go(func() {
				defer sl.end()
				sl.room(runCtx, 30*time.Second)
				if err := a.RunOne(runCtx, run); err != nil {
					a.Logger.WarnContext(ctx, "run ended with an error", "run", run.GetRunId(), "err", err)
				}
			})
			continue // ask for the next run at once
		}
		select {
		case <-ctx.Done():
			return nil
		case <-draining:
			return nil
		case <-sl.changed:
		case <-time.After(poll):
		}
	}
}

// RunOne runs a leased application in a fresh browser; the documents live in a temporary directory that is
// removed afterwards.
func (a *Agent) RunOne(ctx context.Context, run *runnerv1.Run) error { return a.runOne(ctx, run, nil) }

func (a *Agent) runOne(ctx context.Context, run *runnerv1.Run, home *Home) error {
	ctx, cancel := context.WithDeadline(ctx, run.GetExpiresAt().AsTime())
	defer cancel()
	ctx, stop := context.WithCancelCause(ctx)
	defer stop(nil)
	c := &coordinator{client: a.Client, token: run.GetToken(), personal: personal(run.GetProfile()), stop: stop}
	defer a.drain.join(c)()
	err := a.work(ctx, run, c, home)
	if errors.Is(context.Cause(ctx), errDraining) && !c.busy() {
		pctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 10*time.Second)
		defer cancel()
		// The server may have ended the run already, then it refuses the call.
		if perr := c.Park(pctx, runnerStopped, nil); connect.CodeOf(perr) != connect.CodeUnauthenticated {
			return perr
		}
		return nil
	}
	return err
}

func (a *Agent) work(ctx context.Context, run *runnerv1.Run, c *coordinator, home *Home) error {
	tok := run.GetToken()

	// Register handoff session with gateway immediately so screencast can be viewed at any time (#157).
	_, _ = a.Client.Handoff(auth(ctx, tok), &runnerv1.HandoffRequest{})
	defer func() {
		_, _ = a.Client.Handoff(auth(context.WithoutCancel(ctx), tok), &runnerv1.HandoffRequest{Done: true})
	}()

	dir, err := os.MkdirTemp("", "getafjob-run-*")
	if err != nil {
		return err
	}
	defer func() { _ = os.RemoveAll(dir) }()
	k, pages, err := a.knowledge(ctx, run, dir)
	if err != nil {
		return c.Park(ctx, "documents: "+err.Error(), nil)
	}
	docs, err := browser.NewDocuments(dir)
	if err != nil {
		return err
	}
	var (
		p     *browser.Page
		pdfOf func(ctx context.Context, page string) ([]byte, error)
	)
	if home != nil {
		p, pdfOf = browser.FarPage(ctx, home.Page), home.Print
	} else {
		b, err := browser.Launch(ctx, a.Browser)
		if err != nil {
			return c.Park(ctx, "browser: "+err.Error(), nil)
		}
		defer func() { _ = b.Close(context.WithoutCancel(ctx)) }()
		pdfOf = func(_ context.Context, page string) ([]byte, error) { return b.PagePDF(page) }
		tab, err := b.Page(proto.TargetCreateTarget{})
		if err != nil {
			return err
		}
		p = browser.Of(tab)
	}
	for name, page := range pages {
		pdf, err := pdfOf(ctx, string(page))
		if err == nil {
			err = os.WriteFile(filepath.Join(dir, name), pdf, 0o600)
		}
		if err != nil {
			return c.Park(ctx, "documents: "+err.Error(), nil)
		}
	}
	if t, ok := k.LetterText(); ok {
		if name, err := writeLetter(ctx, pdfOf, dir, k, t); err != nil {
			a.log().WarnContext(ctx, "cover letter file not made", "run_id", run.GetRunId(), "err", err)
		} else {
			k.Documents = append(k.Documents, planner.Document{ID: t.ID, File: name, Kind: "cover_letter", Language: k.Language,
				Source: planner.LetterSource(t)})
		}
	}
	stopStream := a.startLiveScreencast(ctx, p, tok)
	defer func() { stopStream() }()

	if len(run.GetSessionCookiesJson()) > 0 && home == nil {
		var cookies []*proto.NetworkCookieParam
		if err := json.Unmarshal(run.GetSessionCookiesJson(), &cookies); err == nil && len(cookies) > 0 {
			_ = (proto.NetworkSetCookies{Cookies: cookies}).Call(p)
		}
	}
	ad := ats.For("", append([]string{run.GetStartUrl()}, run.GetOrigins()...)...)
	runLog := a.log().With("run_id", run.GetRunId(), "ats", ad.Name)
	w := &worker{agent: a, run: run, coord: c, k: k, page: p, home: home, show: func(next *browser.Page) {
		stopStream()
		stopStream = a.startLiveScreencast(ctx, next, tok)
	}}
	w.engine = ad.NewEngine(&executor.Executor{Docs: docs}, &planner.Planner{K: k}, c, a.Wait)
	w.engine.Logger, w.engine.OnArrival = runLog, w.arrived
	c.engine = w.engine
	startTime := time.Now()
	runLog.InfoContext(ctx, "run started")
	work, pulse := watch(ctx, a.stall())
	defer pulse.stop()
	c.pulse, w.pulse, w.engine.Alive = pulse, pulse, pulse.beat
	endState, err := w.do(work)
	if err != nil && errors.Is(context.Cause(work), errStalled) && ctx.Err() == nil && !c.busy() {
		endState, err = "stalled", c.Park(ctx, "run: "+errStalled.Error(), nil) // the browser hangs, the server tries again later
	}
	lvl := slog.LevelInfo
	if endState == "error" || endState == "submit_unknown" || endState == "stalled" {
		lvl = slog.LevelWarn
	}
	runLog.Log(ctx, lvl, "run ended", "state", endState, "duration_ms", time.Since(startTime).Milliseconds())
	return err
}

// worker carries one run through its browser.
type worker struct {
	agent  *Agent
	run    *runnerv1.Run
	coord  *coordinator
	engine *engine.Engine
	k      planner.Knowledge
	page   *browser.Page
	home   *Home               // set when the page is in the user's own browser
	show   func(*browser.Page) // moves the live view to another page
	pulse  *pulse
}

// do opens the posting, finds the form and fills it until the application is sent, parked or handed over for good.
func (w *worker) do(ctx context.Context) (endState string, err error) {
	c, start := w.coord, w.run.GetStartUrl()
	if !webAddress(start) { // never file:, data: or browser pages, whatever a source delivered
		return "parked", c.Park(ctx, "open the posting: not a web address", nil)
	}
	if err := w.open(ctx, start); errors.Is(err, browser.ErrFarGone) {
		return w.parked(ctx, browserClosed, nil)
	} else if err != nil {
		return w.parked(ctx, "open the posting: "+err.Error(), nil)
	}
	if ended, state, err := w.portalSignIn(ctx); ended {
		return state, err
	}
	for prepared := false; ; {
		if !prepared {
			if _, err = w.engine.Prepare(ctx, w.page); err == nil {
				prepared = true
			}
			w.follow()
		}
		if prepared {
			err = w.engine.Run(ctx, w.page)
			w.follow()
		}
		switch {
		case err == nil, errors.Is(err, engine.ErrSent):
			return "submitted", nil
		case errors.Is(err, engine.ErrAsked):
			ans, ok, err := w.handoff(ctx)
			if err != nil {
				return "error", err
			}
			if !ok {
				return "stopped", nil
			}
			w.learn(ans)
		case errors.Is(err, engine.ErrParked):
			return "parked", nil
		case c.busy():
			// The submit was registered and the click may have gone out: no report; the server turns the run into
			// submit_unknown, which is reconciled and never retried.
			return "submit_unknown", err
		case errors.Is(err, browser.ErrFarGone): // the user closed the browser or the page: it goes on later
			return w.parked(ctx, browserClosed, nil)
		case errors.Is(err, context.DeadlineExceeded) && ctx.Err() == nil: // a step took too long: the page hangs
			return w.parked(ctx, "run: "+errStalled.Error(), nil)
		case !prepared:
			url := start
			if info, infoErr := w.page.Info(); infoErr == nil && info.URL != "" {
				url = info.URL
			}
			return w.parked(ctx, noFormReason(url, err), browser.Shot(w.page))
		default:
			state, perr := w.parked(ctx, "run: "+err.Error(), browser.Shot(w.page))
			return state, errors.Join(err, perr)
		}
	}
}

// parked stops the run, unless its browser hangs: then the whole run is stopped for that.
func (w *worker) parked(ctx context.Context, reason string, shot []byte) (string, error) {
	if ctx.Err() != nil {
		return "error", ctx.Err()
	}
	return "parked", w.coord.Park(ctx, reason, shot)
}

// open loads a page; one that does not finish loading is read as it is.
func (w *worker) open(ctx context.Context, url string) error {
	return w.page.Context(ctx).Load(url, 45*time.Second)
}

// follow keeps the live view on the page the engine works on.
func (w *worker) follow() {
	if p := w.engine.Page(); p != nil && !p.Far() && p.TargetID != w.page.TargetID {
		w.page = p
		w.show(p)
	}
}

// arrived adds the site of the form to those the values may go to: the page the posting led to and the frames of known
// application systems in it. The server checks the sites again before a submit and before it hands out an account.
func (w *worker) arrived(st *browser.State) {
	pl, ok := w.engine.Planner.(*planner.Planner)
	if !ok || len(st.Frames) == 0 {
		return
	}
	add := func(o string) {
		if o != "" && !slices.Contains(pl.K.Origins, o) {
			pl.K.Origins = append(slices.Clone(pl.K.Origins), o)
		}
	}
	for _, o := range ats.Origins("", st.Frames[0].URL) {
		add(o)
	}
	for _, fr := range st.Frames {
		if o := fr.Origin(); ats.IsKnownOrigin(o) {
			add(o)
		}
	}
}

// learn gives the planner what the user just said: it wins over everything known before.
func (w *worker) learn(ans []*runnerv1.Answer) {
	if pl, ok := w.engine.Planner.(*planner.Planner); ok {
		w.k = pl.K // with the values found on the pages before
	}
	fresh := make([]planner.Answer, 0, len(ans)+len(w.k.Answers))
	code := ""
	for _, an := range ans {
		if isCode(w.coord.asked, an.GetQuestion()) { // used once, never kept as an answer
			code = strings.TrimSpace(an.GetAnswer())
			continue
		}
		fresh = append(fresh, planner.Answer{ID: an.GetId(), Question: an.GetQuestion(), Answer: an.GetAnswer()})
	}
	w.k.Answers, w.k.Code = append(fresh, w.k.Answers...), code
	w.engine.Planner = &planner.Planner{K: w.k}
}

// portalSignIn hands an expired portal session to the user before the posting is read.
func (w *worker) portalSignIn(ctx context.Context) (ended bool, state string, err error) {
	portal := w.run.GetPortal()
	if w.home != nil {
		return false, "", nil
	}
	info, err := w.page.Info()
	if err != nil || portal == "" && !ats.IsPortal(ats.Detect("", w.run.GetStartUrl())) {
		return false, "", nil //nolint:nilerr // the page is read again in a moment
	}
	html, _ := w.page.HTML()
	if !ats.IsSessionExpired(portal, info.URL, html) {
		return false, "", nil
	}
	w.agent.log().WarnContext(ctx, "portal session expired, requesting handoff", "portal", portal)
	if err := w.coord.Ask(ctx, []engine.Question{{
		Kind:  "session_expired",
		Label: fmt.Sprintf("Portal session expired for %s. Please sign in again in the remote browser.", portal),
	}}); err != nil {
		return true, "error", err
	}
	if _, ok, err := w.handoff(ctx); err != nil {
		return true, "error", err
	} else if !ok {
		return true, "stopped", nil
	}
	if res, err := (proto.NetworkGetCookies{}).Call(w.page); err == nil && len(res.Cookies) > 0 {
		if updated, err := json.Marshal(proto.CookiesToParams(res.Cookies)); err == nil {
			cp := engine.Checkpoint{Page: 1, Step: engine.StepPrepare}
			if info, err := w.page.Info(); err == nil {
				cp.URL = info.URL
			}
			_ = w.coord.CheckpointWithCookies(ctx, cp, updated)
		}
	}
	if err := w.open(ctx, w.run.GetStartUrl()); err != nil {
		state, err = w.parked(ctx, "open the posting: "+err.Error(), nil)
		return true, state, err
	}
	return false, "", nil
}

// startLiveScreencast streams the page to the gateway for the live view during the whole run. Frames are acked at
// once and sent from a goroutine that always takes the newest frame, so a slow gateway never stalls Chromium.
func (a *Agent) startLiveScreencast(ctx context.Context, p *browser.Page, tok string) func() {
	if p == nil {
		return func() {}
	}
	if p.Far() {
		return a.stayAlive(ctx, tok)
	}
	quality, maxW, maxH := 60, 1280, 1024
	if err := (proto.PageStartScreencast{
		Format:    proto.PageStartScreencastFormatJpeg,
		Quality:   &quality,
		MaxWidth:  &maxW,
		MaxHeight: &maxH,
	}).Call(p); err != nil {
		a.Logger.WarnContext(ctx, "live view unavailable", "err", err)
		return func() {}
	}
	sctx, stop := context.WithCancel(ctx)
	latest := make(chan []byte, 1)
	waitEvents := p.Context(sctx).EachEvent(func(e *proto.PageScreencastFrame) {
		_ = (proto.PageScreencastFrameAck{SessionID: e.SessionID}).Call(p)
		select {
		case <-latest: // replace an unsent frame with the newer one
		default:
		}
		select {
		case latest <- e.Data:
		default:
		}
	})
	var wg sync.WaitGroup
	wg.Go(waitEvents)
	wg.Go(func() {
		// A still page sends no frames; the keepalive tells the gateway the run's browser is alive (#160).
		keepalive := time.NewTicker(20 * time.Second)
		defer keepalive.Stop()
		for {
			select {
			case <-sctx.Done():
				return
			case f := <-latest:
				_, _ = a.Client.Handoff(auth(sctx, tok), &runnerv1.HandoffRequest{Frame: f})
			case <-keepalive.C:
				_, _ = a.Client.Handoff(auth(sctx, tok), &runnerv1.HandoffRequest{})
			}
		}
	})
	return func() {
		stop()
		_ = (proto.PageStopScreencast{}).Call(p)
		done := make(chan struct{})
		go func() { wg.Wait(); close(done) }()
		select {
		case <-done:
		case <-time.After(2 * time.Second):
		}
	}
}

// awayGrace is how long a run keeps its browser after the user left: they may only be changing pages.
var awayGrace = 20 * time.Second

// handoff holds the browser for whoever takes the run's question: the user in the live view or on the answer form, or
// the user's mail for a code or a link. While nobody is there it ends soon. User input goes to Chromium without ever
// being logged or stored; the live stream keeps running meanwhile. ok is false when the run ended here.
func (w *worker) handoff(ctx context.Context) (ans []*runnerv1.Answer, ok bool, err error) {
	a, c := w.agent, w.coord
	hold, reason := a.HandoffHold, checkReason(c.asked, w.page)
	if hold <= 0 {
		hold = 15 * time.Minute
	}
	if formAnswerable(c.asked) {
		hold, reason = a.QuestionHold, "waiting for your answers; the browser was closed to free the runner"
		if hold <= 0 {
			hold = 2 * time.Minute
		}
	}
	before := typed(w.page)
	atHome := w.home != nil && !formAnswerable(c.asked)
	if atHome { // the user is where the page is, whether or not they have the app open
		c.away = false
		if err := w.page.Tell(browser.FarStep{Do: browser.FarHold, Arg: c.asked[0].Kind}); err != nil {
			return nil, false, err
		}
		defer func() { _ = w.page.Tell(browser.FarStep{Do: browser.FarGo}) }()
	}
	giveUp := func() ([]*runnerv1.Answer, bool, error) {
		w.keep(ctx, before)
		return nil, false, c.Park(ctx, reason, browser.Shot(w.page))
	}
	if c.away {
		return giveUp()
	}
	hctx, cancel := context.WithTimeout(ctx, hold)
	defer cancel()
	waiting := startWaiting(ctx, cancel) // its browser is needed: the same as nobody coming
	defer waiting.done()
	w.pulse.rest(true)
	defer w.pulse.rest(false)

	tok := w.run.GetToken()
	var alone time.Time // since when nobody is there
	var look homeLook
	for {
		if atHome {
			done, err := look.done(w)
			if err == nil && done {
				err = w.home.Resume(ctx)
			}
			if err != nil {
				return giveUp()
			}
		}
		res, err := a.Client.Handoff(auth(hctx, tok), &runnerv1.HandoffRequest{Wait: true})
		if err != nil {
			if connect.CodeOf(err) == connect.CodeUnimplemented {
				return nil, false, nil
			}
			// Within one process the server may notice the end of the time first.
			if (hctx.Err() != nil || connect.CodeOf(err) == connect.CodeDeadlineExceeded) && ctx.Err() == nil {
				return giveUp()
			}
			return nil, false, err
		}
		switch {
		case !res.GetAway() || atHome:
			alone = time.Time{}
		case alone.IsZero():
			alone = time.Now()
		case time.Since(alone) >= awayGrace:
			return giveUp()
		}
		for _, ev := range res.GetEvents() {
			switch {
			case ev.GetResume():
				return ev.GetAnswers(), true, nil
			case ev.GetOpenLink() != "":
				if info, err := w.page.Info(); err != nil || !ats.SameSite(ev.GetOpenLink(), info.URL) {
					reason = "check: the link from the mail does not belong to the site of the form"
					return giveUp()
				}
				w.pulse.rest(false)
				return nil, true, w.engine.OpenConfirmation(ctx, w.page, ev.GetOpenLink())
			case ev.GetPark():
				return nil, false, c.Park(ctx, "parked by user during handoff", browser.Shot(w.page))
			case ev.GetMouse() != nil:
				waiting.touch()
				m := ev.GetMouse()
				_ = (proto.InputDispatchMouseEvent{
					Type:       proto.InputDispatchMouseEventType(m.GetType()),
					X:          m.GetX(),
					Y:          m.GetY(),
					Button:     proto.InputMouseButton(m.GetButton()),
					ClickCount: int(m.GetClickCount()),
				}).Call(w.page)
			case ev.GetKey() != nil:
				waiting.touch()
				k := ev.GetKey()
				_ = (proto.InputDispatchKeyEvent{
					Type:                  proto.InputDispatchKeyEventType(k.GetType()),
					Text:                  k.GetText(),
					Key:                   k.GetKey(),
					Code:                  k.GetCode(),
					WindowsVirtualKeyCode: int(k.GetWindowsVirtualKeyCode()),
				}).Call(w.page)
			}
		}
	}
}

// checkReason is the park reason of a run that waited for something only a person or their mail can give.
func checkReason(asked []engine.Question, p *browser.Page) string {
	host := "the site"
	if info, err := p.Info(); err == nil {
		host = cmp.Or(applymode.Host(info.URL), host)
	}
	what := "a check for humans"
	if len(asked) > 0 {
		switch asked[0].Kind {
		case "security_code":
			what = "a code from your mail"
		case engine.QuestionLink:
			what = "a link from your mail"
		case "session_expired":
			what = "a sign-in"
		}
	}
	return "check: " + what + " on " + host
}

// knowledge fetches the run's documents into dir and builds the planner's knowledge. Documents that come as pages are returned
// by file name: the browser has to print them first.
func (a *Agent) knowledge(ctx context.Context, run *runnerv1.Run, dir string) (planner.Knowledge, map[string][]byte, error) {
	k, pages := planner.FromRun(run), map[string][]byte{}
	k.Documents = nil
	used := map[string]bool{}
	for _, d := range run.GetDocuments() {
		name := safeName(d.GetFileName(), d.GetId())
		if used[name] {
			name = d.GetId() + "-" + name
		}
		used[name] = true
		resp, err := a.Client.FetchDocument(auth(ctx, run.GetToken()), &runnerv1.FetchDocumentRequest{DocumentId: d.GetId()})
		if err != nil {
			return k, nil, err
		}
		if browser.IsPage(resp.GetContent()) {
			pages[name] = resp.GetContent()
		} else if err := os.WriteFile(filepath.Join(dir, name), resp.GetContent(), 0o600); err != nil {
			return k, nil, err
		}
		k.Documents = append(k.Documents, planner.Document{ID: d.GetId(), File: name, Kind: d.GetKind(), Language: d.GetLanguage()})
	}
	return k, pages, nil
}

// writeLetter prints the user's cover letter text into the run's documents and returns the file name.
func writeLetter(ctx context.Context, pdfOf func(context.Context, string) ([]byte, error), dir string, k planner.Knowledge, t planner.Text) (string, error) {
	title := map[bool]string{true: "Anschreiben", false: "Cover letter"}[k.Language == "de"]
	if name := strings.TrimSpace(k.Profile["personal.full_name"]); name != "" {
		title += " " + name
	}
	pdf, err := pdfOf(ctx, browser.LetterPage(title, k.Language, t.Body))
	if err != nil {
		return "", err
	}
	file := safeName(strings.ReplaceAll(title, " ", "_")+".pdf", t.ID)
	for _, d := range k.Documents {
		if d.File == file {
			file = t.ID + ".pdf"
		}
	}
	return file, os.WriteFile(filepath.Join(dir, file), pdf, 0o600)
}

// safeName keeps a file name as the form will show it, without any path; fallback is the document ID.
func safeName(name, id string) string {
	name = filepath.Base(strings.ReplaceAll(name, `\`, "/"))
	if name == "." || name == "/" || name == ".." || strings.TrimSpace(name) == "" || len(name) > 200 {
		return id + ".pdf"
	}
	return name
}

// coordinator reports a run to the gateway.
type coordinator struct {
	client     runnerv1connect.RunnerServiceClient
	token      string
	mu         sync.Mutex
	submitting bool                    // from before the submit is registered until its result is
	draining   bool                    // the run ends as soon as it is not submitting
	stop       context.CancelCauseFunc // ends the run
	asked      []engine.Question       // the last questions, to pick the handoff hold
	away       bool                    // nobody is there to take them
	engine     *engine.Engine
	pulse      *pulse
	personal   []string // the user's own data, which must not leave with a form's texts
}

// formAnswerable reports whether the user can answer every asked question in the web form, without the browser.
func formAnswerable(qs []engine.Question) bool {
	for _, q := range qs {
		if q.Kind != "field" {
			return false
		}
	}
	return len(qs) > 0
}

// isCode reports whether an answer is for a one-time code the run asked for.
func isCode(asked []engine.Question, question string) bool {
	for _, q := range asked {
		if q.Kind == "security_code" && (len(asked) == 1 || planner.SameQuestion(q.Label, question)) {
			return true
		}
	}
	return false
}

// maxAsk is how many questions the gateway takes at once; the rest comes up in the next round.
const maxAsk = 50

var (
	_ engine.Coordinator = (*coordinator)(nil)
	_ engine.Resolver    = (*coordinator)(nil)
	_ engine.Accounts    = (*coordinator)(nil)

	_ engine.FormReporter = (*coordinator)(nil)
)

func (c *coordinator) Checkpoint(ctx context.Context, cp engine.Checkpoint) error {
	data, err := json.Marshal(cp)
	if err != nil {
		return err
	}
	if len(data) > 200<<10 { // page data is capped by the gateway; keep the step, drop the details
		data, _ = json.Marshal(map[string]any{"step": cp.Step, "page": cp.Page, "truncated": true})
	}
	_, err = c.client.Checkpoint(auth(ctx, c.token), &runnerv1.CheckpointRequest{Step: string(cp.Step), Page: int32(min(cp.Page, 100)), //nolint:gosec // bounded
		Url: cp.URL, DataJson: data, Screenshot: cp.Screenshot})
	return err
}

func (c *coordinator) CheckpointWithCookies(ctx context.Context, cp engine.Checkpoint, cookiesJSON []byte) error {
	data, err := json.Marshal(cp)
	if err != nil {
		return err
	}
	if len(data) > 200<<10 {
		data, _ = json.Marshal(map[string]any{"step": cp.Step, "page": cp.Page, "truncated": true})
	}
	_, err = c.client.Checkpoint(auth(ctx, c.token), &runnerv1.CheckpointRequest{
		Step:                      string(cp.Step),
		Page:                      int32(min(cp.Page, 100)), //nolint:gosec // bounded
		Url:                       cp.URL,
		DataJson:                  data,
		Screenshot:                cp.Screenshot,
		UpdatedSessionCookiesJson: cookiesJSON,
	})
	return err
}

func (c *coordinator) Ask(ctx context.Context, qs []engine.Question) error {
	qs = qs[:min(len(qs), maxAsk)]
	c.asked, c.away = qs, false
	page := ""
	if c.engine != nil && c.engine.Page() != nil {
		if info, err := c.engine.Page().Info(); err == nil {
			page = info.URL
		}
	}
	res, err := c.client.Ask(auth(ctx, c.token), &runnerv1.AskRequest{Questions: questions(qs), Page: page})
	c.away = res.GetAway()
	return err
}

// Account implements engine.Accounts.
func (c *coordinator) Account(ctx context.Context, page string) (engine.Login, error) {
	res, err := c.client.SiteAccount(auth(ctx, c.token), &runnerv1.SiteAccountRequest{Page: page})
	if code := connect.CodeOf(err); err != nil && (code == connect.CodePermissionDenied || code == connect.CodeUnimplemented) {
		return engine.Login{}, engine.ErrSignIn
	}
	return engine.Login{Name: res.GetLogin(), Password: res.GetPassword(), Known: res.GetKnown()}, err
}

// AccountWorks implements engine.Accounts.
func (c *coordinator) AccountWorks(ctx context.Context, page string) error {
	_, err := c.client.SiteAccount(auth(ctx, c.token), &runnerv1.SiteAccountRequest{Page: page, Works: true})
	return err
}

// FormSeen implements engine.FormReporter. The form is kept for everyone, so a text with the user's own data in it
// ("Welcome back, Max") stays here.
func (c *coordinator) FormSeen(ctx context.Context, state engine.FormState, _ string, fields []browser.Field) error {
	req := &runnerv1.ReportFormRequest{State: string(state)}
	for _, f := range fields {
		opts := make([]string, 0, len(f.Options))
		for _, o := range f.Options {
			opts = append(opts, o.Label)
		}
		if len(req.Fields) == maxReport || c.isPersonal(append([]string{f.Label, f.Hint, f.Section}, opts...)) {
			continue
		}
		req.Fields = append(req.Fields, &runnerv1.FormField{Kind: f.Kind, Label: f.Label, Options: opts, Required: f.Required, Hint: f.Hint,
			Section: f.Section, Name: f.Name, HtmlId: f.HTMLID, InputType: f.InputType, Multiple: f.Multiple,
			MaxLength: int32(min(max(f.MaxLength, 0), 1<<20))})
	}
	_, err := c.client.ReportForm(auth(ctx, c.token), req)
	if connect.CodeOf(err) == connect.CodeUnimplemented {
		return nil
	}
	return err
}

// maxReport is how many fields of a form the gateway takes.
const maxReport = 400

// personal are the values that name the user.
func personal(profile map[string]string) []string {
	var out []string
	for _, k := range []string{"personal.first_name", "personal.last_name", "personal.full_name", "personal.email", "personal.phone"} {
		if v := strings.ToLower(strings.TrimSpace(profile[k])); len(v) >= 3 {
			out = append(out, v)
		}
	}
	return out
}

func (c *coordinator) isPersonal(texts []string) bool {
	return slices.ContainsFunc(texts, func(t string) bool {
		t = strings.ToLower(t)
		return slices.ContainsFunc(c.personal, func(v string) bool { return strings.Contains(t, v) })
	})
}

func questions(qs []engine.Question) []*runnerv1.Question {
	out := make([]*runnerv1.Question, len(qs))
	for i, q := range qs {
		out[i] = &runnerv1.Question{Kind: q.Kind, Label: q.Label, Input: q.Input, Options: q.Options, Hint: q.Hint,
			Section: q.Section, Required: q.Required, MaxLength: int32(min(max(q.MaxLength, 0), 1<<20))}
	}
	return out
}

func (c *coordinator) Resolve(ctx context.Context, url string, qs []engine.Question) ([]engine.Resolution, error) {
	res, err := c.client.Resolve(auth(ctx, c.token), &runnerv1.ResolveRequest{Url: url, Questions: questions(qs)})
	if err != nil {
		return nil, err
	}
	out := make([]engine.Resolution, len(res.GetResolutions()))
	for i, r := range res.GetResolutions() {
		out[i] = engine.Resolution{Index: int(r.GetQuestion()), ID: r.GetId(), Answer: r.GetAnswer()}
	}
	return out, nil
}

func (c *coordinator) BeginSubmit(ctx context.Context) error {
	if !c.begin() {
		return errDraining
	}
	if _, err := c.client.BeginSubmit(auth(ctx, c.token), &runnerv1.BeginSubmitRequest{}); err != nil {
		c.settled()
		if connect.CodeOf(err) == connect.CodeAborted { // the server asked the user for the approval
			return errors.Join(engine.ErrNeedsApproval, err)
		}
		if connect.CodeOf(err) == connect.CodePermissionDenied { // a guard: the server parked the application
			return errors.Join(engine.ErrParked, err)
		}
		return err
	}
	return nil
}

func (c *coordinator) Bounced(ctx context.Context, reason string) error {
	_, err := c.client.Bounced(auth(ctx, c.token), &runnerv1.BouncedRequest{Reason: reason})
	if err == nil {
		c.settled()
	}
	return err
}

func (c *coordinator) Submitted(ctx context.Context, confirmed bool, eff browser.Effect) error {
	return c.sent(ctx, &runnerv1.SubmittedRequest{Confirmed: confirmed}, eff)
}

func (c *coordinator) Unclear(ctx context.Context, eff browser.Effect) error {
	return c.sent(ctx, &runnerv1.SubmittedRequest{Unclear: true}, eff)
}

func (c *coordinator) sent(ctx context.Context, req *runnerv1.SubmittedRequest, eff browser.Effect) error {
	req.EffectJson, _ = json.Marshal(eff)
	_, err := c.client.Submitted(auth(ctx, c.token), req)
	if err == nil {
		c.settled()
	}
	return err
}

func (c *coordinator) Park(ctx context.Context, reason string, screenshot []byte) error {
	_, err := c.client.Park(auth(ctx, c.token), &runnerv1.ParkRequest{Reason: reason, Screenshot: screenshot})
	return err
}

// noFormReason explains a run that found no form: on a job portal or mailto link the application happens elsewhere (#159).
func noFormReason(pageURL string, err error) string {
	host := applymode.Host(pageURL)
	switch {
	case errors.Is(err, engine.ErrEmailApply):
		return "external: apply by email on " + host
	case errors.Is(err, engine.ErrSignIn) && !applymode.IsPortal(host):
		return engine.ParkAccount + host
	case (errors.Is(err, engine.ErrNoForm) || errors.Is(err, engine.ErrSignIn)) && applymode.IsPortal(host):
		return "external: " + host + " shows the posting but no application form; apply there or mark it as applied"
	case errors.Is(err, engine.ErrNoForm):
		return "no application form found on " + host
	default:
		return "find the form: " + err.Error()
	}
}

// webAddress reports whether s is an absolute http or https URL with a host.
func webAddress(s string) bool {
	u, err := url.Parse(s)
	return err == nil && (u.Scheme == "https" || u.Scheme == "http") && u.Host != ""
}
