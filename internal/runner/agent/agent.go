// Package agent is the runner's loop: it registers at the gateway, leases one run at a time, runs it in a fresh
// browser with only that run's documents, and reports every step over the run's token.
package agent

import (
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
	"github.com/go-rod/rod"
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
	Kind        runnerv1.RunnerKind // server or home runner
	Poll        time.Duration       // between leases when there is nothing to do; 0: 15 s
	Wait        time.Duration       // per click; 0: the engine's default
	HandoffHold time.Duration       // how long a handoff keeps the browser open; 0: 15 min
	// QuestionHold is the hold when every question can be answered in the form (no captcha, code or sign-in); the
	// browser is then closed to free the runner and the answer starts a new run (#201). 0: 2 min.
	QuestionHold time.Duration
	Parallel     int // runs that work at the same time; runs waiting for the user do not count; 0: 1
}

func (a *Agent) log() *slog.Logger {
	if a != nil && a.Logger != nil {
		return a.Logger
	}
	return slog.New(slog.DiscardHandler)
}

// slots counts the runs of an agent. A run waiting for the user keeps its browser but frees its slot, so other
// applications go on; open browsers stay below twice the slots to bound memory.
type slots struct {
	mu       sync.Mutex
	parallel int
	open     int // browsers, working or waiting
	waiting  int
	changed  chan struct{}
}

func newSlots(parallel int) *slots {
	return &slots{parallel: max(parallel, 1), changed: make(chan struct{}, 1)}
}

func (s *slots) free() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.open-s.waiting < s.parallel && s.open < 2*s.parallel
}

func (s *slots) update(open, waiting int) {
	s.mu.Lock()
	s.open += open
	s.waiting += waiting
	s.mu.Unlock()
	select {
	case s.changed <- struct{}{}:
	default:
	}
}

type waitKey struct{}

// markWaiting tells the agent's slots that the run waits for the user (true) or works again (false).
func markWaiting(ctx context.Context, waiting bool) {
	if s, ok := ctx.Value(waitKey{}).(*slots); ok {
		if waiting {
			s.update(0, 1)
		} else {
			s.update(0, -1)
		}
	}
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
		poll = 15 * time.Second
	}
	kind := a.Kind
	if kind == runnerv1.RunnerKind_RUNNER_KIND_UNSPECIFIED {
		kind = runnerv1.RunnerKind_RUNNER_KIND_SERVER
	}
	var id string
	for id == "" { // the gateway may start after the runner
		reg, err := a.Client.Register(auth(ctx, a.Secret), &runnerv1.RegisterRequest{Version: buildinfo.Version,
			Kind: kind, MaxParallel: int32(max(min(a.Parallel, 64), 1))})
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
	sl := newSlots(a.Parallel)
	var wg sync.WaitGroup
	defer wg.Wait()
	runCtx := context.WithValue(ctx, waitKey{}, sl)
	for {
		if !sl.free() {
			select {
			case <-ctx.Done():
				return nil
			case <-sl.changed:
			}
			continue
		}
		l, err := a.Client.Lease(auth(ctx, a.Secret), &runnerv1.LeaseRequest{RunnerId: id})
		switch {
		case ctx.Err() != nil:
			return nil
		case err != nil:
			a.Logger.WarnContext(ctx, "lease failed", "err", err)
		case l.GetRun() != nil:
			run := l.GetRun()
			sl.update(1, 0)
			wg.Go(func() {
				defer sl.update(-1, 0)
				if err := a.RunOne(runCtx, run); err != nil {
					a.Logger.WarnContext(ctx, "run ended with an error", "run", run.GetRunId(), "err", err)
				}
			})
			continue // ask for the next run at once
		}
		select {
		case <-ctx.Done():
			return nil
		case <-sl.changed:
		case <-time.After(poll):
		}
	}
}

// RunOne runs a leased application in a fresh browser; the documents live in a temporary directory that is
// removed afterwards.
func (a *Agent) RunOne(ctx context.Context, run *runnerv1.Run) error {
	ctx, cancel := context.WithDeadline(ctx, run.GetExpiresAt().AsTime())
	defer cancel()
	tok := run.GetToken()
	c := &coordinator{client: a.Client, token: tok}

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
	k, err := a.knowledge(ctx, run, dir)
	if err != nil {
		return c.Park(ctx, "documents: "+err.Error(), nil)
	}
	docs, err := browser.NewDocuments(dir)
	if err != nil {
		return err
	}
	b, err := browser.Launch(ctx, a.Browser)
	if err != nil {
		return c.Park(ctx, "browser: "+err.Error(), nil)
	}
	defer func() { _ = b.Close(context.WithoutCancel(ctx)) }()
	if t, ok := k.LetterText(); ok {
		if name, err := writeLetter(b, dir, k, t); err != nil {
			a.log().WarnContext(ctx, "cover letter file not made", "run_id", run.GetRunId(), "err", err)
		} else {
			k.Documents = append(k.Documents, planner.Document{ID: t.ID, File: name, Kind: "cover_letter", Language: k.Language,
				Source: planner.LetterSource(t)})
		}
	}
	p, err := b.Page(proto.TargetCreateTarget{})
	if err != nil {
		return err
	}
	stopStream := a.startLiveScreencast(ctx, p, tok)
	defer func() { stopStream() }()

	if len(run.GetSessionCookiesJson()) > 0 {
		var cookies []*proto.NetworkCookieParam
		if err := json.Unmarshal(run.GetSessionCookiesJson(), &cookies); err == nil && len(cookies) > 0 {
			_ = (proto.NetworkSetCookies{Cookies: cookies}).Call(p)
		}
	}
	ad := ats.For("", append([]string{run.GetStartUrl()}, run.GetOrigins()...)...)
	runLog := a.log().With("run_id", run.GetRunId(), "ats", ad.Name)
	e := ad.NewEngine(&executor.Executor{Docs: docs}, &planner.Planner{K: k}, c, a.Wait)
	e.Logger = runLog
	startTime := time.Now()
	endState := "error"
	defer func() {
		lvl := slog.LevelInfo
		if endState == "error" || endState == "submit_unknown" {
			lvl = slog.LevelWarn
		}
		runLog.Log(ctx, lvl, "run ended", "state", endState, "duration_ms", time.Since(startTime).Milliseconds())
	}()
	runLog.InfoContext(ctx, "run started")
	if !webAddress(run.GetStartUrl()) { // never file:, data: or browser pages, whatever a source delivered
		endState = "parked"
		return c.Park(ctx, "open the posting: not a web address", nil)
	}
	if err := p.Context(ctx).Navigate(run.GetStartUrl()); err != nil {
		endState = "parked"
		return c.Park(ctx, "open the posting: "+err.Error(), nil)
	}
	_ = p.Context(ctx).WaitLoad()
	if info, err := p.Info(); err == nil && (ats.IsPortal(ad.Name) || run.GetPortal() != "") {
		html, _ := p.HTML()
		if ats.IsSessionExpired(run.GetPortal(), info.URL, html) {
			runLog.WarnContext(ctx, "portal session expired, requesting handoff", "portal", run.GetPortal())
			if err := c.Ask(ctx, []engine.Question{{
				Kind:  "session_expired",
				Label: fmt.Sprintf("Portal session expired for %s. Please sign in again in the remote browser.", run.GetPortal()),
			}}); err != nil {
				return err
			}
			_, ok, herr := a.handoff(ctx, p, c, run)
			if herr != nil {
				return herr
			}
			if !ok {
				endState = "stopped"
				return nil
			}
			if res, err := (proto.NetworkGetCookies{}).Call(p); err == nil && len(res.Cookies) > 0 {
				params := proto.CookiesToParams(res.Cookies)
				if updatedJSON, err := json.Marshal(params); err == nil {
					cp := engine.Checkpoint{Page: 1, Step: engine.StepPrepare}
					if info, err := p.Info(); err == nil {
						cp.URL = info.URL
					}
					_ = c.CheckpointWithCookies(ctx, cp, updatedJSON)
				}
			}
			if err := p.Context(ctx).Navigate(run.GetStartUrl()); err != nil {
				endState = "parked"
				return c.Park(ctx, "open posting after sign in: "+err.Error(), nil)
			}
			_ = p.Context(ctx).WaitLoad()
		}
	}
	form, err := e.Prepare(ctx, p)
	for errors.Is(err, engine.ErrAsked) { // a check for humans in front of the form
		if form != nil && form != p {
			stopStream()
			p, stopStream = form, a.startLiveScreencast(ctx, form, tok)
		}
		_, ok, herr := a.handoff(ctx, p, c, run)
		if herr != nil {
			return herr
		}
		if !ok {
			endState = "stopped"
			return nil
		}
		form, err = e.Prepare(ctx, p)
	}
	if err != nil {
		endState = "parked"
		reasonCode := "no_form"
		switch {
		case errors.Is(err, engine.ErrEmailApply):
			reasonCode = "email_apply"
		case errors.Is(err, engine.ErrSignIn):
			reasonCode = "sign_in"
		}
		runLog.WarnContext(ctx, "run prepare failed", "step", engine.StepPrepare, "reason_code", reasonCode)
		lastPage := p
		if form != nil {
			lastPage = form
		}
		lastURL := run.GetStartUrl()
		if info, infoErr := lastPage.Info(); infoErr == nil && info.URL != "" {
			lastURL = info.URL
		}
		shot, _ := lastPage.Screenshot(false, nil)
		return c.Park(ctx, noFormReason(lastURL, err), shot)
	}
	if form != nil {
		addOrigin := func(o string) {
			if o != "" && !slices.Contains(k.Origins, o) {
				k.Origins = append(k.Origins, o)
			}
		}
		if info, infoErr := form.Info(); infoErr == nil {
			for _, o := range ats.Origins("", info.URL) {
				addOrigin(o)
			}
		}
		if st, exErr := browser.Extract(form); exErr == nil {
			for _, fr := range st.Frames {
				if orig := fr.Origin(); ats.IsKnownOrigin(orig) {
					addOrigin(orig)
				}
			}
		}
		e.Planner = &planner.Planner{K: k}
	}
	if form != nil && form != p {
		stopStream()
		stopStream = a.startLiveScreencast(ctx, form, tok)
	}
	for {
		err = e.Run(ctx, form)
		switch {
		case errors.Is(err, engine.ErrAsked):
			ans, ok, herr := a.handoff(ctx, form, c, run)
			if herr != nil {
				return herr
			}
			if !ok {
				endState = "stopped"
				return nil
			}
			// What the user just said wins over everything known before.
			fresh := make([]planner.Answer, 0, len(ans)+len(k.Answers))
			code := ""
			for _, an := range ans {
				if isCode(c.asked, an.GetQuestion()) { // used once, never kept as an answer
					code = strings.TrimSpace(an.GetAnswer())
					continue
				}
				fresh = append(fresh, planner.Answer{ID: an.GetId(), Question: an.GetQuestion(), Answer: an.GetAnswer()})
			}
			if pl, ok := e.Planner.(*planner.Planner); ok {
				k = pl.K // with the values found on the pages before
			}
			k.Answers, k.Code = append(fresh, k.Answers...), code
			e.Planner = &planner.Planner{K: k}
		case err == nil:
			endState = "submitted"
			return nil
		case errors.Is(err, engine.ErrParked):
			endState = "parked"
			return nil
		case c.submitting:
			// The submit was registered and the click may have gone out: no report; the server turns the run into
			// submit_unknown, which is reconciled and never retried.
			endState = "submit_unknown"
			return err
		default:
			shot, _ := form.Screenshot(false, nil)
			return errors.Join(err, c.Park(ctx, "run: "+err.Error(), shot))
		}
	}
}

// startLiveScreencast streams the page to the gateway for the live view during the whole run. Frames are acked at
// once and sent from a goroutine that always takes the newest frame, so a slow gateway never stalls Chromium.
func (a *Agent) startLiveScreencast(ctx context.Context, p *rod.Page, tok string) func() {
	if p == nil {
		return func() {}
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

// handoff holds the browser session for the user (default 15 min) and dispatches user input back to Chromium
// without ever logging or storing the input; the run's live stream keeps running meanwhile.
func (a *Agent) handoff(ctx context.Context, p *rod.Page, c *coordinator, run *runnerv1.Run) ([]*runnerv1.Answer, bool, error) {
	hold, reason := a.HandoffHold, "handoff window closed"
	if hold <= 0 {
		hold = 15 * time.Minute
	}
	if formAnswerable(c.asked) {
		hold, reason = a.QuestionHold, "waiting for your answers; the browser was closed to free the runner"
		if hold <= 0 {
			hold = 2 * time.Minute
		}
	}
	hctx, cancel := context.WithTimeout(ctx, hold)
	defer cancel()
	markWaiting(ctx, true)
	defer markWaiting(ctx, false)

	tok := run.GetToken()
	if _, err := a.Client.Handoff(auth(hctx, tok), &runnerv1.HandoffRequest{}); err != nil {
		if connect.CodeOf(err) == connect.CodeUnimplemented {
			return nil, false, nil
		}
		return nil, false, err
	}

	for {
		res, err := a.Client.Handoff(auth(hctx, tok), &runnerv1.HandoffRequest{Wait: true})
		if err != nil {
			if connect.CodeOf(err) == connect.CodeUnimplemented {
				return nil, false, nil
			}
			if hctx.Err() != nil {
				shot, _ := p.Screenshot(false, nil)
				return nil, false, c.Park(ctx, reason, shot)
			}
			return nil, false, err
		}
		for _, ev := range res.GetEvents() {
			switch {
			case ev.GetResume():
				return ev.GetAnswers(), true, nil
			case ev.GetPark():
				shot, _ := p.Screenshot(false, nil)
				return nil, false, c.Park(ctx, "parked by user during handoff", shot)
			case ev.GetMouse() != nil:
				m := ev.GetMouse()
				_ = (proto.InputDispatchMouseEvent{
					Type:       proto.InputDispatchMouseEventType(m.GetType()),
					X:          m.GetX(),
					Y:          m.GetY(),
					Button:     proto.InputMouseButton(m.GetButton()),
					ClickCount: int(m.GetClickCount()),
				}).Call(p)
			case ev.GetKey() != nil:
				k := ev.GetKey()
				_ = (proto.InputDispatchKeyEvent{
					Type:                  proto.InputDispatchKeyEventType(k.GetType()),
					Text:                  k.GetText(),
					Key:                   k.GetKey(),
					Code:                  k.GetCode(),
					WindowsVirtualKeyCode: int(k.GetWindowsVirtualKeyCode()),
				}).Call(p)
			}
		}
	}
}

// knowledge fetches the run's documents into dir and builds the planner's knowledge.
func (a *Agent) knowledge(ctx context.Context, run *runnerv1.Run, dir string) (planner.Knowledge, error) {
	k := planner.Knowledge{Profile: run.GetProfile(), CV: run.GetCvDocumentId(), Language: run.GetLanguage(),
		Origins: run.GetOrigins()}
	for _, an := range run.GetAnswers() {
		k.Answers = append(k.Answers, planner.Answer{ID: an.GetId(), Question: an.GetQuestion(), Answer: an.GetAnswer()})
	}
	for _, t := range run.GetTexts() {
		k.Texts = append(k.Texts, planner.Text{ID: t.GetId(), Name: t.GetName(), Language: t.GetLanguage(), Body: t.GetBody()})
	}
	for _, w := range run.GetWorkExperiences() {
		k.WorkExperiences = append(k.WorkExperiences, planner.WorkExperience{
			ID:                 w.GetId(),
			Company:            w.GetCompany(),
			Title:              w.GetTitle(),
			Location:           w.GetLocation(),
			WorkplaceType:      w.GetWorkplaceType(),
			StartDate:          w.GetStartDate(),
			EndDate:            w.GetEndDate(),
			IsCurrent:          w.GetIsCurrent(),
			DescriptionBullets: w.GetDescriptionBullets(),
			Description:        strings.Join(w.GetDescriptionBullets(), "\n• "),
			SortOrder:          int(w.GetSortOrder()),
		})
	}
	for _, e := range run.GetEducations() {
		k.Educations = append(k.Educations, planner.EducationStation{
			ID:           e.GetId(),
			Institution:  e.GetInstitution(),
			Degree:       e.GetDegree(),
			FieldOfStudy: e.GetFieldOfStudy(),
			StartDate:    e.GetStartDate(),
			EndDate:      e.GetEndDate(),
			IsCurrent:    e.GetIsCurrent(),
			Grade:        e.GetGrade(),
			SortOrder:    int(e.GetSortOrder()),
		})
	}
	used := map[string]bool{}
	for _, d := range run.GetDocuments() {
		name := safeName(d.GetFileName(), d.GetId())
		if used[name] {
			name = d.GetId() + "-" + name
		}
		used[name] = true
		resp, err := a.Client.FetchDocument(auth(ctx, run.GetToken()), &runnerv1.FetchDocumentRequest{DocumentId: d.GetId()})
		if err != nil {
			return k, err
		}
		if err := os.WriteFile(filepath.Join(dir, name), resp.GetContent(), 0o600); err != nil {
			return k, err
		}
		k.Documents = append(k.Documents, planner.Document{ID: d.GetId(), File: name, Kind: d.GetKind(), Language: d.GetLanguage()})
	}
	return k, nil
}

// writeLetter prints the user's cover letter text into the run's documents and returns the file name.
func writeLetter(b *browser.Browser, dir string, k planner.Knowledge, t planner.Text) (string, error) {
	title := map[bool]string{true: "Anschreiben", false: "Cover letter"}[k.Language == "de"]
	if name := strings.TrimSpace(k.Profile["personal.full_name"]); name != "" {
		title += " " + name
	}
	pdf, err := b.LetterPDF(title, k.Language, t.Body)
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
	submitting bool
	asked      []engine.Question // the last questions, to pick the handoff hold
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
	c.asked = qs
	_, err := c.client.Ask(auth(ctx, c.token), &runnerv1.AskRequest{Questions: questions(qs)})
	return err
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
	if _, err := c.client.BeginSubmit(auth(ctx, c.token), &runnerv1.BeginSubmitRequest{}); err != nil {
		if connect.CodeOf(err) == connect.CodeAborted { // the server asked the user for the approval
			return errors.Join(engine.ErrNeedsApproval, err)
		}
		if connect.CodeOf(err) == connect.CodePermissionDenied { // a guard: the server parked the application
			return errors.Join(engine.ErrParked, err)
		}
		return err
	}
	c.submitting = true
	return nil
}

func (c *coordinator) Bounced(ctx context.Context, reason string) error {
	_, err := c.client.Bounced(auth(ctx, c.token), &runnerv1.BouncedRequest{Reason: reason})
	if err == nil {
		c.submitting = false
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
		c.submitting = false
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
		return engine.ParkSignIn + host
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
