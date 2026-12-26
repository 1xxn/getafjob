package application

import (
	"context"
	"errors"
	"fmt"
	"net/url"
	"slices"
	"strings"
	"time"

	"github.com/google/uuid"
)

// Actor is who caused a transition.
type Actor string

// Actors.
const (
	ActorUser   Actor = "user"
	ActorWorker Actor = "worker"
	ActorRunner Actor = "runner"
	ActorSystem Actor = "system"
)

// The user's turn in a run: the runner keeps the browser for HandoffWindow (agent.HandoffHold); a notice goes out
// HandoffNotice before the end, and an unanswered handoff is parked.
const (
	HandoffWindow = 15 * time.Minute
	HandoffNotice = 5 * time.Minute
)

// StuckAfter is how long an application may stay in submitting before it counts as crashed: a submit click with
// its verification takes seconds.
const StuckAfter = 15 * time.Minute

// Service changes application states.
type Service struct {
	store  Store
	now    func() time.Time
	vetted func(ctx context.Context, jobID int64, origin string) bool
	// limits says what users without a plan of their own may send (nil: no limit).
	limits func(ctx context.Context) (Limits, error)
	// onConsent runs when the user gives or withdraws one of the consents of the settings, for the record.
	onConsent func(ctx context.Context, userID uuid.UUID, c Consent, given bool) error
	// onSettings runs after saved settings, so a changed autopilot takes effect at once.
	onSettings func(ctx context.Context, userID uuid.UUID)
	// rating reports whether the user's jobs are still being rated by their latest wishes.
	rating func(ctx context.Context, userID uuid.UUID) (bool, error)
	rules  int   // the version of the rules a rating needs before the autopilot acts on it; 0: any
	noGap  bool  // see WithoutGap
	pace   *Pace // nil: automatic applications start at once
}

// NewService returns an application service.
func NewService(s Store) *Service { return &Service{store: s, now: time.Now} }

// WithOriginCheck sets how the rule tells whether a form origin belongs to the job. Without it every form origin
// counts as foreign, so a submit always needs approval.
func (s *Service) WithOriginCheck(vetted func(ctx context.Context, jobID int64, origin string) bool) *Service {
	s.vetted = vetted
	return s
}

// OwnOrigin reports whether a page belongs to the job: its own sites or a known application system.
func (s *Service) OwnOrigin(ctx context.Context, jobID int64, page string) bool {
	u, err := url.Parse(page)
	return err == nil && u.Host != "" && s.vetted != nil && s.vetted(ctx, jobID, strings.ToLower(u.Scheme+"://"+u.Host))
}

// Consent is something the user allows in the settings.
type Consent string

// The consents.
const (
	ConsentMandate Consent = "mandate" // getafjob acts for them in a form
	ConsentAssist  Consent = "assist"  // the language model reads parts of their profile
	// ConsentAccounts: getafjob creates accounts with employers' sites for them.
	ConsentAccounts Consent = "accounts"
)

// WithOnConsent registers fn to record that the user gave or withdrew a consent; settings whose change cannot be
// recorded are not saved.
func (s *Service) WithOnConsent(fn func(ctx context.Context, userID uuid.UUID, c Consent, given bool) error) *Service {
	s.onConsent = fn
	return s
}

// WithOnSettings registers fn to run after every saved change of the settings.
func (s *Service) WithOnSettings(fn func(ctx context.Context, userID uuid.UUID)) *Service {
	s.onSettings = fn
	return s
}

// WithRating holds the planner back while fn reports that the user's jobs are being rated: it would pick by old wishes.
func (s *Service) WithRating(fn func(ctx context.Context, userID uuid.UUID) (bool, error)) *Service {
	s.rating = fn
	return s
}

// WithRules sets the version of the matching rules. What the autopilot chose by an older rating waits until the job is
// rated again; what the user picked or approved goes on.
func (s *Service) WithRules(version int) *Service { s.rules = version; return s }

// WithoutGap lets a user's runs follow each other on one host at once: development, where every form has the same host.
func (s *Service) WithoutGap() *Service { s.noGap = true; return s }

// WithClock sets the clock (tests).
func (s *Service) WithClock(now func() time.Time) *Service { s.now = now; return s }

// Get returns an application of the user.
func (s *Service) Get(ctx context.Context, userID, id uuid.UUID) (App, error) {
	return s.store.Get(ctx, userID, id)
}

// Questions returns the questions of the last ask event of an application.
func (s *Service) Questions(ctx context.Context, userID, id uuid.UUID) ([]Question, error) {
	return s.store.Questions(ctx, userID, id)
}

// Evidence returns the audit evidence of an application.
func (s *Service) Evidence(ctx context.Context, userID, id uuid.UUID) (Evidence, error) {
	return s.store.Evidence(ctx, userID, id)
}

// Kept returns what the user typed into the forms of earlier runs of the application.
func (s *Service) Kept(ctx context.Context, userID, id uuid.UUID) ([]Kept, error) {
	return s.store.Kept(ctx, userID, id)
}

// CheckpointScreenshot returns the blob key of a checkpoint screenshot of an application.
func (s *Service) CheckpointScreenshot(ctx context.Context, userID, appID uuid.UUID, checkpointID int64) (string, error) {
	return s.store.CheckpointScreenshot(ctx, userID, appID, checkpointID)
}

// UserApplications returns all applications of the user with their timeline events.
func (s *Service) UserApplications(ctx context.Context, userID uuid.UUID) ([]ApplicationSummary, error) {
	return s.store.UserApplications(ctx, userID)
}

// UserScreenshots returns all distinct screenshot blob keys for the user.
func (s *Service) UserScreenshots(ctx context.Context, userID uuid.UUID) ([]string, error) {
	return s.store.UserScreenshots(ctx, userID)
}

// PurgeExpiredScreenshots deletes run screenshots older than ScreenshotRetention from the blob store and clears
// their checkpoint references.
func (s *Service) PurgeExpiredScreenshots(ctx context.Context, blobs ScreenshotDeleter) (int, error) {
	expired, err := s.store.ExpiredScreenshots(ctx, s.now().Add(-ScreenshotRetention))
	if err != nil {
		return 0, err
	}
	purged := 0
	var errs []error
	for _, sc := range expired {
		if blobs != nil {
			if err := blobs.Delete(ctx, sc.UserID, sc.Key); err != nil {
				errs = append(errs, err)
				continue
			}
		}
		if err := s.store.ClearScreenshot(ctx, sc.UserID, sc.CheckpointID); err != nil {
			errs = append(errs, err)
			continue
		}
		purged++
	}
	return purged, errors.Join(errs...)
}

// Create returns the user's application for a job, creating it as matched.
func (s *Service) Create(ctx context.Context, userID uuid.UUID, jobID int64) (uuid.UUID, error) {
	return s.store.Create(ctx, userID, jobID, Matched, s.now())
}

// ByJob returns the user's application for a job if one exists.
func (s *Service) ByJob(ctx context.Context, userID uuid.UUID, jobID int64) (App, error) {
	return s.store.ByJob(ctx, userID, jobID)
}

// SetCV sets or clears the chosen CV variant for an existing application.
func (s *Service) SetCV(ctx context.Context, userID, appID uuid.UUID, cvID *uuid.UUID) error {
	return s.store.SetCvDocument(ctx, userID, appID, cvID, s.now())
}

// SetJobCV sets or creates an application for a job with the chosen CV variant.
func (s *Service) SetJobCV(ctx context.Context, userID uuid.UUID, jobID int64, cvID *uuid.UUID) (uuid.UUID, error) {
	return s.store.SetJobCvDocument(ctx, userID, jobID, cvID, s.now())
}

// outcome is how a transition out of submitting or submit_unknown finishes the submit attempt ("" for others).
func outcome(from State, ev Event) string {
	switch {
	case from == Submitting && ev == EvSubmitted, from == SubmitUnknown && (ev == EvReconciled || ev == EvConfirm):
		return "submitted"
	case from == Submitting && (ev == EvCrash || ev == EvFail):
		return "unknown"
	case from == Submitting && ev == EvPark: // no effect was seen, which is no proof: never sent again
		return "not_sent"
	case from == Submitting && ev == EvBounced, from == SubmitUnknown && ev == EvNotSent:
		return "void" // the form refused it or the user says so: the next submit may replace it
	}
	return ""
}

// Fire applies an event. Starting a run and the submit have their own methods (guards, register).
func (s *Service) Fire(ctx context.Context, userID, id uuid.UUID, ev Event, actor Actor, detail map[string]any) (State, error) {
	if ev == EvStart || ev == EvBeginSubmit {
		return "", fmt.Errorf("%w: %s needs its own call", ErrTransition, ev)
	}
	return s.apply(ctx, userID, id, ev, actor, detail, false)
}

func (s *Service) apply(ctx context.Context, userID, id uuid.UUID, ev Event, actor Actor, detail map[string]any,
	submit bool,
) (State, error) {
	return s.applyChange(ctx, userID, id, Change{Event: ev, Actor: actor, Detail: detail, BeginSubmit: submit})
}

// stopReason is the reason or guard a change gives for a stop.
func stopReason(detail map[string]any) string {
	r, _ := detail["reason"].(string)
	if r == "" {
		r, _ = detail["guard"].(string)
	}
	return r
}

// applyChange fills in the states, time, outcome, handoff window and next automatic try of c and writes it.
func (s *Service) applyChange(ctx context.Context, userID, id uuid.UUID, c Change) (State, error) {
	app, err := s.store.Get(ctx, userID, id)
	if err != nil {
		return "", err
	}
	to, err := Next(app.State, c.Event)
	if err != nil {
		return app.State, err
	}
	if c.Event == EvRequeue && app.Attempted {
		return app.State, ErrAlreadySubmitted // a new run could fill the form but never send it
	}
	c.From, c.To, c.At, c.Outcome = app.State, to, s.now(), outcome(app.State, c.Event)
	if c.BeginSubmit && c.Event == EvSubmitted {
		c.Outcome = "submitted"
	}
	if c.Event == EvAsk {
		until := c.At.Add(HandoffWindow)
		c.HandoffUntil = &until
	} else {
		c.Approval = nil
	}
	c.plan(app)
	if c.Place == PlaceAsk || c.Event == EvBeginSubmit {
		if c.Limits, err = s.planLimits(ctx); err != nil {
			return app.State, err
		}
	}
	if err := s.store.Apply(ctx, userID, app, c); err != nil {
		return app.State, err
	}
	if c.Event == EvSkip && c.Actor == ActorUser {
		return to, s.lookedAt(ctx, userID, app)
	}
	return to, nil
}

// lookedAt counts an application the user has just decided on, when it waited only because it is one of the first.
func (s *Service) lookedAt(ctx context.Context, userID uuid.UUID, app App) error {
	if !app.AwaitingApproval() || !slices.Contains(app.ApprovalReasons, ReasonFirstLook) {
		return nil
	}
	return s.store.LookedAt(ctx, userID)
}

// plan sets the automatic tries of a change and what becomes of the application's place in the plan: a stop gets its
// next try, the user's own step starts the count anew.
func (c *Change) plan(app App) {
	defer c.place(app)
	switch {
	case c.To == Parked || c.To == Failed:
		c.Retries = app.Retries
		if !app.HandedOver && app.State != NeedsInput && !app.Attempted {
			c.RetryAt = retryAt(StopOf(stopReason(c.Detail)), app.Retries, c.At)
		}
	case c.Event == EvRequeue && c.Actor == ActorSystem:
		c.Retries = app.Retries + 1
	case c.Actor == ActorUser:
		c.Retries = 0
	default:
		c.Retries = app.Retries
	}
}

// place decides about the place of an application after its next try is known.
func (c *Change) place(app App) {
	switch c.To {
	case Queued:
		c.Place = PlaceAsk
		if c.Event == EvPostpone {
			c.Place = PlaceKeep
			if stopReason(c.Detail) == ErrPlan.Error() {
				c.Place = PlaceDrop
			}
		}
	case Running:
		c.Place = PlaceKeep
		if app.State == Submitting { // the form refused it, the same run goes on
			c.Place = PlaceTake
		}
	case NeedsInput:
		c.Place = PlaceKeep
	case Parked, Failed:
		c.Place = PlaceDrop
		if c.RetryAt != nil || app.AwaitingApproval() || StopOf(stopReason(c.Detail)) == StopApproval {
			c.Place = PlaceKeep // it goes on by itself, or needs only the user's yes
		}
	default:
		c.Place = PlaceDrop
	}
}

// changeFrom writes c for the application as it was read, and only while it is still like that (ErrConflict otherwise).
func (s *Service) changeFrom(ctx context.Context, userID uuid.UUID, app App, c Change) error {
	to, err := Next(app.State, c.Event)
	if err != nil {
		return err
	}
	c.From, c.To, c.At = app.State, to, s.now()
	c.plan(app)
	return s.store.Apply(ctx, userID, app, c)
}

// Start runs the guards and moves a queued application to running. A failing guard parks it with the reason; one
// whose posting is gone is skipped, there is nothing left to do. For an account that may not send it stays queued
// (ErrStopped).
func (s *Service) Start(ctx context.Context, userID, id uuid.UUID, actor Actor) error {
	app, err := s.store.Get(ctx, userID, id)
	if err != nil {
		return err
	}
	if app.State != Queued {
		return fmt.Errorf("%w: start on %s", ErrTransition, app.State)
	}
	c, err := s.store.Candidate(ctx, userID, app.JobID)
	if err != nil {
		return err
	}
	if gerr := Guard(c, s.now()); gerr != nil {
		if _, err := s.apply(ctx, userID, id, stopFor(gerr), ActorSystem, map[string]any{"guard": gerr.Error()}, false); err != nil {
			return err
		}
		return gerr
	}
	_, err = s.apply(ctx, userID, id, EvStart, actor, nil, false)
	return err
}

// stopFor is how a failing guard ends an application that has not been sent.
func stopFor(guard error) Event {
	if errors.Is(guard, ErrClosed) {
		return EvSkip
	}
	return EvPark
}

// BeginSubmit writes the submit attempt and the state submitting in one transaction, before the click. A second
// call for the same application fails with ErrAlreadySubmitted or ErrTransition; the click must not happen then.
// Runs reach it only through Runs.BeginSubmit, which checks the guards and the autonomy rule first.
func (s *Service) BeginSubmit(ctx context.Context, userID, id uuid.UUID) error {
	_, err := s.apply(ctx, userID, id, EvBeginSubmit, ActorRunner, nil, true)
	return err
}

// Settings returns the user's autonomy settings.
func (s *Service) Settings(ctx context.Context, userID uuid.UUID) (Settings, error) {
	return s.store.Settings(ctx, userID)
}

// Reach counts the open jobs that reach minScore and have no application yet: what applications that start on
// their own can choose from right now (#618).
func (s *Service) Reach(ctx context.Context, userID uuid.UUID, minScore int) (int, error) {
	return s.store.PlannerReach(ctx, userID, min(max(minScore, 0), 100))
}

// SaveSettings validates and stores the user's autonomy settings.
func (s *Service) SaveSettings(ctx context.Context, userID uuid.UUID, st Settings) error {
	if err := st.Validate(); err != nil {
		return err
	}
	before, err := s.store.Settings(ctx, userID)
	if err != nil {
		return err
	}
	if s.onConsent != nil {
		for _, c := range []struct {
			what    Consent
			was, is bool
		}{
			{ConsentMandate, before.Mandate != nil, st.Mandate != nil},
			{ConsentAssist, before.Assist != nil, st.Assist != nil},
			{ConsentAccounts, before.Accounts, st.Accounts},
		} {
			if c.is != c.was {
				if err := s.onConsent(ctx, userID, c.what, c.is); err != nil {
					return err
				}
			}
		}
	}
	if err := s.store.SaveSettings(ctx, userID, st, s.now()); err != nil {
		return err
	}
	if st.Accounts && !before.Accounts { // what waited for this goes on
		if _, err := s.requeue(ctx, userID, StopAccount, Change{Actor: ActorWorker, Detail: map[string]any{"via": "accounts"}}); err != nil {
			return err
		}
	}
	if s.onSettings != nil {
		s.onSettings(ctx, userID)
	}
	return nil
}

// GenerateHomeRunnerToken creates and records a new home runner token for the user, returning the plaintext token.
func (s *Service) GenerateHomeRunnerToken(ctx context.Context, userID uuid.UUID) (string, error) {
	plain, hash, err := NewHomeRunnerToken()
	if err != nil {
		return "", err
	}
	now := s.now()
	if err := s.store.SaveHomeRunnerToken(ctx, userID, hash, now); err != nil {
		return "", err
	}
	return plain, nil
}

// Queue queues the user's application for a job for the autopilot, creating it if needed: a new application is
// queued, a parked or failed one is queued again. Anything else (already queued, in a run, sent or skipped) stays
// as it is. The events name the worker as actor, so the queue is not read as the user's own choice.
func (s *Service) Queue(ctx context.Context, userID uuid.UUID, jobID int64) (uuid.UUID, State, error) {
	return s.queue(ctx, userID, jobID, Change{Actor: ActorWorker})
}

// Choose queues the application for a job the user picked: it starts at once, and starting it is the user's yes, so
// it needs no fit and no second confirmation unless they check every application before it goes out.
func (s *Service) Choose(ctx context.Context, userID uuid.UUID, jobID int64) (uuid.UUID, State, error) {
	now := s.now()
	return s.queue(ctx, userID, jobID, Change{Actor: ActorUser, Wanted: &now, Urgent: true})
}

func (s *Service) queue(ctx context.Context, userID uuid.UUID, jobID int64, c Change) (uuid.UUID, State, error) {
	id, err := s.Create(ctx, userID, jobID)
	if err != nil {
		return id, "", err
	}
	app, err := s.store.Get(ctx, userID, id)
	if err != nil {
		return id, "", err
	}
	switch app.State {
	case Matched:
		c.Event = EvQueue
	case Parked, Failed:
		c.Event = EvRequeue
	default:
		return id, app.State, nil
	}
	st, err := s.applyChange(ctx, userID, id, c)
	return id, st, err
}

// Resume starts a waiting application again after the user did their part (an answer, a check they are ready for now).
// It starts at once; any run that still waits for it ends.
func (s *Service) Resume(ctx context.Context, userID, id uuid.UUID) (State, error) {
	return s.applyChange(ctx, userID, id, Change{Event: EvRequeue, Actor: ActorUser, Urgent: true,
		Detail: map[string]any{"via": "answer"}})
}

// Continue queues a parked application whose questions have answers by now. Unlike Resume the user does not wait for
// it, so it keeps its place and the pace.
func (s *Service) Continue(ctx context.Context, userID, id uuid.UUID) (State, error) {
	return s.applyChange(ctx, userID, id, Change{Event: EvRequeue, Actor: ActorWorker, Detail: map[string]any{"via": "answers"}})
}

// StartRound starts the user's applications that wait for a check only they can do (a CAPTCHA, a code), while they are
// there: all of them at once and before everything else, so that the live view can show one after the other. It returns
// how many it started.
func (s *Service) StartRound(ctx context.Context, userID uuid.UUID) (int, error) {
	return s.requeue(ctx, userID, StopCheck, Change{Actor: ActorUser, Urgent: true, Detail: map[string]any{"via": "round"}})
}

// Checks counts the applications a round would start.
func (s *Service) Checks(ctx context.Context, userID uuid.UUID) (int, error) {
	ids, err := s.stopped(ctx, userID, StopCheck)
	return len(ids), err
}

// stopped lists the user's parked applications with a stop that were not sent.
func (s *Service) stopped(ctx context.Context, userID uuid.UUID, stop Stop) ([]uuid.UUID, error) {
	apps, reasons, err := s.List(ctx, userID)
	if err != nil {
		return nil, err
	}
	var out []uuid.UUID
	for _, a := range apps {
		if a.State == Parked && StopOf(reasons[a.ID]) == stop && (a.ApprovalAskedAt == nil || a.ApprovedAt != nil) {
			out = append(out, a.ID)
		}
	}
	return out, nil
}

func (s *Service) requeue(ctx context.Context, userID uuid.UUID, stop Stop, c Change) (int, error) {
	ids, err := s.stopped(ctx, userID, stop)
	if err != nil {
		return 0, err
	}
	c.Event = EvRequeue
	n := 0
	var errs []error
	for _, id := range ids {
		_, err := s.applyChange(ctx, userID, id, c)
		switch {
		case err == nil:
			n++
		case errors.Is(err, ErrConflict), errors.Is(err, ErrTransition), errors.Is(err, ErrAlreadySubmitted):
			// it moved on meanwhile
		default:
			errs = append(errs, err)
		}
	}
	return n, errors.Join(errs...)
}

// Waiting lists the user's applications whose last run asked something, oldest first.
func (s *Service) Waiting(ctx context.Context, userID uuid.UUID) ([]Waiting, error) {
	return s.store.Waiting(ctx, userID)
}

// RetryDue queues stopped applications whose next automatic try is due and returns how many.
func (s *Service) RetryDue(ctx context.Context) (int, error) {
	refs, err := s.store.RetryDue(ctx, s.now())
	if err != nil {
		return 0, err
	}
	n := 0
	var errs []error
	for _, r := range refs {
		_, err := s.applyChange(ctx, r.UserID, r.ID, Change{Event: EvRequeue, Actor: ActorSystem,
			Detail: map[string]any{"via": "retry"}})
		switch {
		case err == nil:
			n++
		case errors.Is(err, ErrConflict), errors.Is(err, ErrTransition), errors.Is(err, ErrAlreadySubmitted):
			// it moved on meanwhile
		default:
			errs = append(errs, err)
		}
	}
	return n, errors.Join(errs...)
}

// Approvals lists the user's approval list.
func (s *Service) Approvals(ctx context.Context, userID uuid.UUID) ([]Approval, error) {
	return s.store.Approvals(ctx, userID)
}

// NavCounts counts the user's applications that wait for an answer or an approval, and the running ones.
func (s *Service) NavCounts(ctx context.Context, userID uuid.UUID) (NavCounts, error) {
	return s.store.NavCounts(ctx, userID)
}

// Approve records the user's approval of the submit. A parked or failed application is queued again so that the
// next run submits it; a waiting one (needs_input) stays for the caller to resume the run or queue it again.
func (s *Service) Approve(ctx context.Context, userID, id uuid.UUID) (State, error) {
	app, err := s.store.Get(ctx, userID, id)
	if err != nil {
		return "", err
	}
	if !app.State.Approvable() {
		return app.State, fmt.Errorf("%w: approve on %s", ErrTransition, app.State)
	}
	if app.Attempted {
		return app.State, ErrAlreadySubmitted
	}
	if err := s.store.Approve(ctx, userID, app, s.now()); err != nil {
		return app.State, err
	}
	if err := s.lookedAt(ctx, userID, app); err != nil {
		return app.State, err
	}
	c := Change{Actor: ActorUser, Urgent: true, Detail: map[string]any{"via": "approval"}}
	switch app.State {
	case Parked, Failed:
		c.Event = EvRequeue
	case Matched:
		c.Event = EvQueue
	default:
		return app.State, nil
	}
	return s.applyChange(ctx, userID, id, c)
}

// RecoverCrashed turns applications stuck in submitting into submit_unknown; they are reconciled through the
// confirmation page or the inbox and never retried automatically.
func (s *Service) RecoverCrashed(ctx context.Context) (int, error) {
	refs, err := s.store.StaleSubmitting(ctx, s.now().Add(-StuckAfter))
	if err != nil {
		return 0, err
	}
	n := 0
	var errs []error
	for _, r := range refs {
		_, err := s.apply(ctx, r.UserID, r.ID, EvCrash, ActorSystem, map[string]any{"reason": "stuck in submitting"}, false)
		switch {
		case err == nil:
			n++
		case errors.Is(err, ErrConflict), errors.Is(err, ErrTransition):
			// it moved on meanwhile
		default:
			errs = append(errs, err)
		}
	}
	return n, errors.Join(errs...)
}

// WatchHandoffs sends the notice for handoff windows that close within HandoffNotice (once) and parks
// applications whose window has closed. It returns how many it warned and parked.
func (s *Service) WatchHandoffs(ctx context.Context, n Notifier) (warned, parked int, err error) {
	now := s.now()
	due, err := s.store.HandoffsDue(ctx, now.Add(HandoffNotice))
	if err != nil {
		return 0, 0, err
	}
	var errs []error
	for _, h := range due {
		if !now.Before(h.Until) {
			_, err := s.apply(ctx, h.UserID, h.ID, EvPark, ActorSystem, map[string]any{"reason": "handoff window closed"}, false)
			switch {
			case err == nil:
				parked++
			case errors.Is(err, ErrConflict), errors.Is(err, ErrTransition):
			default:
				errs = append(errs, err)
			}
			continue
		}
		if h.Warned {
			continue
		}
		ok, err := s.store.MarkWarned(ctx, h.Ref, now)
		if err != nil {
			errs = append(errs, err)
			continue
		}
		if ok {
			warned++
			if err := n.HandoffClosing(ctx, h.Ref, h.Until); err != nil {
				errs = append(errs, err)
			}
		}
	}
	return warned, parked, errors.Join(errs...)
}

// GetNotes returns private notes and interview dates for an application.
func (s *Service) GetNotes(ctx context.Context, userID, appID uuid.UUID) (NoteData, error) {
	return s.store.GetNotes(ctx, userID, appID)
}

// SaveNotes saves private notes, compensation discussed, and interview/follow-up dates for an application.
func (s *Service) SaveNotes(ctx context.Context, userID, appID uuid.UUID, notes, salary string, interviewAt, followUpAt *time.Time) error {
	return s.store.SaveNotes(ctx, userID, appID, notes, salary, interviewAt, followUpAt, s.now())
}

// Pipeline returns all applications of a user categorized for the pipeline tracker.
func (s *Service) Pipeline(ctx context.Context, userID uuid.UUID) ([]PipelineApplication, error) {
	return s.store.PipelineApplications(ctx, userID)
}

// Bookmark saves a job into the candidate's pipeline in matched state.
func (s *Service) Bookmark(ctx context.Context, userID uuid.UUID, jobID int64) (uuid.UUID, error) {
	return s.store.BookmarkJob(ctx, userID, jobID, s.now())
}

// ApplyExternal records that the user applied to the job outside getafjob: the application moves to submitted
// through the state machine with an event. One that is already sent stays as it is; one in a run is refused.
func (s *Service) ApplyExternal(ctx context.Context, userID uuid.UUID, jobID int64) (uuid.UUID, error) {
	id, err := s.store.BookmarkJob(ctx, userID, jobID, s.now())
	if err != nil {
		return uuid.Nil, err
	}
	app, err := s.store.Get(ctx, userID, id)
	if err != nil {
		return id, err
	}
	switch {
	case app.State.Sent():
		return id, nil
	case app.State.Open():
		return id, fmt.Errorf("%w: external submit on %s", ErrTransition, app.State)
	}
	_, err = s.Fire(ctx, userID, id, EvSubmitted, ActorUser, map[string]any{"external": true})
	return id, err
}

// Candidate collects guard inputs for a job of the user.
func (s *Service) Candidate(ctx context.Context, userID uuid.UUID, jobID int64) (Candidate, error) {
	return s.store.Candidate(ctx, userID, jobID)
}

// CheckGuard verifies whether an application can start for a job based on filters, duplicates, company limit and plan. A
// plan that is used up lets as many wait as it allows in one period.
func (s *Service) CheckGuard(ctx context.Context, userID uuid.UUID, jobID int64) error {
	if app, err := s.store.ByJob(ctx, userID, jobID); err == nil {
		if app.State.Open() || app.State.Sent() {
			return ErrDuplicate
		}
		if app.Attempted {
			return ErrAlreadySubmitted
		}
	}
	c, err := s.store.Candidate(ctx, userID, jobID)
	if err != nil {
		return err
	}
	if err := Guard(c, s.now()); err != nil {
		return err
	}
	use, err := s.Usage(ctx, userID)
	if err != nil {
		return err
	}
	if _, limited := use.Left(); limited && use.Waiting >= use.PerMonth {
		return ErrPlan
	}
	return nil
}

// Overview is what the dashboard shows of the user's applications: all of them with their pipeline data, why
// parked ones stopped, and the submits per day of the last 30 days.
type Overview struct {
	Apps         []PipelineApplication
	ParkReasons  map[uuid.UUID]string
	SubmitsByDay map[time.Time]int // UTC midnight -> count
	Since        time.Time
}

// Overview collects the dashboard data in three queries.
func (s *Service) Overview(ctx context.Context, userID uuid.UUID) (Overview, error) {
	apps, err := s.store.PipelineApplications(ctx, userID)
	if err != nil {
		return Overview{}, err
	}
	reasons, err := s.store.ParkReasons(ctx, userID)
	if err != nil {
		return Overview{}, err
	}
	since := s.now().UTC().Truncate(24*time.Hour).AddDate(0, 0, -29)
	days, err := s.store.SubmitsPerDay(ctx, userID, since)
	if err != nil {
		return Overview{}, err
	}
	return Overview{Apps: apps, ParkReasons: reasons, SubmitsByDay: days, Since: since}, nil
}

// Brief is an application with its state and the job's title, for lists of live runs.
type Brief struct {
	ID       uuid.UUID
	JobID    int64
	State    State
	Title    string
	Company  string
	Location string
}

// QueueItem is one application waiting for a runner, in queue order; a paused one is skipped until resumed.
type QueueItem struct {
	ID      uuid.UUID
	JobID   int64
	Title   string
	Company string
	Paused  bool
	StartAt *time.Time // of a planned one
	NoPlace bool       // waits for a place in the plan
}

// QueueItems lists the user's queued applications in the order their runs start.
func (s *Service) QueueItems(ctx context.Context, userID uuid.UUID) ([]QueueItem, error) {
	return s.store.QueueItems(ctx, userID)
}

// MoveQueued moves a queued application one place up or down; false when it is already at that end or no longer
// queued.
func (s *Service) MoveQueued(ctx context.Context, userID, id uuid.UUID, up bool) (bool, error) {
	return s.store.MoveQueued(ctx, userID, id, up)
}

// EmptyQueue takes everything that waits to be sent out of the queue of an account, for an operator who does not trust
// who chose it. The jobs stay fitting: the agent may choose them again. It returns how many there were.
func (s *Service) EmptyQueue(ctx context.Context, userID uuid.UUID) (n int, err error) {
	list, err := s.store.QueueItems(ctx, userID)
	if err != nil {
		return 0, err
	}
	for _, x := range list {
		switch _, err := s.Fire(ctx, userID, x.ID, EvUnplan, ActorSystem, map[string]any{"reason": "taken out by the operator"}); {
		case err == nil:
			n++
		case !errors.Is(err, ErrTransition) && !errors.Is(err, ErrConflict): // it has begun meanwhile
			return n, err
		}
	}
	return n, nil
}

// PauseQueued pauses or resumes a queued application: the lease skips a paused one.
func (s *Service) PauseQueued(ctx context.Context, userID, id uuid.UUID, paused bool) (bool, error) {
	return s.store.PauseQueued(ctx, userID, id, paused)
}

// Briefs returns the user's applications with the given IDs (unknown IDs are missing), in one query.
func (s *Service) Briefs(ctx context.Context, userID uuid.UUID, ids []uuid.UUID) ([]Brief, error) {
	if len(ids) == 0 {
		return nil, nil
	}
	return s.store.Briefs(ctx, userID, ids)
}

// StatesByJob returns the state of the user's application per job (jobs without one are missing).
func (s *Service) StatesByJob(ctx context.Context, userID uuid.UUID, jobIDs []int64) (map[int64]State, error) {
	if len(jobIDs) == 0 {
		return map[int64]State{}, nil
	}
	return s.store.StatesByJob(ctx, userID, jobIDs)
}

// SkipJob marks a job as skipped: it gets an application in state skipped, so it leaves the to-do lists. A job
// that is already being applied to or was sent is not changed (the transition is refused).
func (s *Service) SkipJob(ctx context.Context, userID uuid.UUID, jobID int64) error {
	id, err := s.store.BookmarkJob(ctx, userID, jobID, s.now())
	if err != nil {
		return err
	}
	app, err := s.store.Get(ctx, userID, id)
	if err != nil {
		return err
	}
	if app.State == Skipped {
		return nil
	}
	_, err = s.Fire(ctx, userID, id, EvSkip, ActorUser, map[string]any{"reason": "skipped by user"})
	return err
}

// Unskip takes back that the user did not want a job: it is planned again and waits for its turn. A job that is not
// skipped stays as it is.
func (s *Service) Unskip(ctx context.Context, userID uuid.UUID, jobID int64) error {
	app, err := s.store.ByJob(ctx, userID, jobID)
	if err != nil {
		return err
	}
	if app.State != Skipped {
		return nil
	}
	_, err = s.applyChange(ctx, userID, app.ID, Change{Event: EvRequeue, Actor: ActorUser, Detail: map[string]any{"reason": "wanted after all"}})
	return err
}

// StartNow starts a planned application now instead of at its time; ErrTransition when it is not planned any more.
func (s *Service) StartNow(ctx context.Context, userID, id uuid.UUID) error {
	now := s.now()
	_, err := s.applyChange(ctx, userID, id, Change{Event: EvSooner, Actor: ActorUser, Wanted: &now, Urgent: true})
	return err
}

// List returns the user's applications with the reason of every parked one (two queries).
func (s *Service) List(ctx context.Context, userID uuid.UUID) ([]PipelineApplication, map[uuid.UUID]string, error) {
	apps, err := s.store.PipelineApplications(ctx, userID)
	if err != nil {
		return nil, nil, err
	}
	reasons, err := s.store.ParkReasons(ctx, userID)
	if err != nil {
		return nil, nil, err
	}
	return apps, reasons, nil
}

// ParkReason returns why the application was parked last, or "" when it is not parked.
func (s *Service) ParkReason(ctx context.Context, userID, id uuid.UUID) (string, error) {
	reasons, err := s.store.ParkReasons(ctx, userID)
	if err != nil {
		return "", err
	}
	return reasons[id], nil
}

// Retry queues a parked or failed application again by the user's decision; sent ones are refused by the state
// machine and ones with a submit attempt by the register (ErrAlreadySubmitted), so nothing is ever sent twice.
func (s *Service) Retry(ctx context.Context, userID, id uuid.UUID) (State, error) {
	now := s.now()
	return s.applyChange(ctx, userID, id, Change{Event: EvRequeue, Actor: ActorUser, Wanted: &now, Urgent: true,
		Detail: map[string]any{"reason": "retried by user"}})
}

// AnswerUsage counts per answer bank entry (by id) the applications that used it.
func (s *Service) AnswerUsage(ctx context.Context, userID uuid.UUID) (map[string]int, error) {
	return s.store.AnswerUsage(ctx, userID)
}
