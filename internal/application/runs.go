package application

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"errors"
	"fmt"
	"time"

	"github.com/google/uuid"
)

// Run limits: a lease is valid for RunTTL. A user's runs go to one host one after the other with HostGap between them, and
// over all users a system takes what Systems says, any other host at most HostParallel at a time. What a user picked goes
// before everything else, one at a time and ExpressLimit an hour; their further picks take turns with the other users. A
// user's portal (LinkedIn, Indeed) gets one run at a time and at most one lease per PortalGap, always: every run there uses
// the same session cookies (#514). The gaps are fixed, no random jitter.
const (
	RunTTL       = 60 * time.Minute
	HostGap      = 90 * time.Second
	HostParallel = 3
	ExpressLimit = 5
	PortalGap    = 10 * time.Minute
)

// LeaseLimits are the times and numbers a lease has to respect.
type LeaseLimits struct {
	Now, Expires   time.Time
	GapStart       time.Time // no automatic run of the same user on the host since then
	PortalGapStart time.Time // no run of the same user on the portal since then
	HostParallel   int
	ExpressLimit   int
	Systems        []System
	Rules          int // ratings with older rules start nothing the autopilot chose
}

// ErrNoRun reports a token that names no active run.
var ErrNoRun = errors.New("no active run for this token")

// Lease is a leased run.
type Lease struct {
	RunID, AppID, UserID uuid.UUID
	JobID                int64
	Host                 string
	Token                string // only in the lease answer; the store keeps its hash
	ExpiresAt            time.Time
}

// RunRef names an active run.
type RunRef struct {
	RunID, AppID, UserID uuid.UUID
}

// Checkpoint is a stored step of a run.
type Checkpoint struct {
	Step       string
	Page       int
	URL        string
	Data       []byte // JSON
	Screenshot string // blob key, empty if none
	At         time.Time
}

// StepKept is the step in which a run keeps what the user typed into the form before it was parked.
const StepKept = "kept"

// Kept is a value the user typed into the form of an earlier run of the application.
type Kept struct {
	Question string `json:"question"`
	Answer   string `json:"answer"`
}

// RunStore persists runs (row-level security; leasing in the system role).
type RunStore interface {
	// UnfinishedRuns lists runs without a finish whose application still waits on its runner.
	UnfinishedRuns(ctx context.Context) ([]UnfinishedRun, error)
	// SubmittingRuns counts the runs that have been submitting since a time or later.
	SubmittingRuns(ctx context.Context, since time.Time) (int, error)
	// LeaseNext leases the queued application whose turn it is and that passes the limits.
	LeaseNext(ctx context.Context, runnerID string, tokenHash []byte, runnerChoice string, userID *uuid.UUID, l LeaseLimits) (Lease, bool, error)
	RunByToken(ctx context.Context, tokenHash []byte) (RunRef, time.Time, *time.Time, error)
	FinishRun(ctx context.Context, r RunRef, outcome string, at time.Time) error
	AddCheckpoint(ctx context.Context, r RunRef, c Checkpoint) error
	// SetAdapter records the ATS adapter of a run.
	SetAdapter(ctx context.Context, r RunRef, adapter string) error
	UserByHomeRunnerToken(ctx context.Context, tokenHash []byte) (uuid.UUID, error)
}

func tokenHash(token string) []byte {
	h := sha256.Sum256([]byte(token))
	return h[:]
}

// Runs leases applications to runners and authorizes the run calls.
type Runs struct {
	apps  *Service
	store RunStore
}

// NewRuns returns the run service on top of the application service.
func NewRuns(apps *Service, store RunStore) *Runs { return &Runs{apps: apps, store: store} }

// Lease hands out the next run: the application is started (guards run first; a failing guard parks it and the
// next one is tried). ok is false when there is nothing to do.
func (r *Runs) Lease(ctx context.Context, runnerID string, choice RunnerChoice, userID *uuid.UUID) (Lease, bool, error) {
	runnerChoice := string(choice)
	if runnerChoice == "" {
		runnerChoice = string(RunnerServer)
	}
	for range 5 {
		b := make([]byte, 32)
		_, _ = rand.Read(b)
		token := base64.RawURLEncoding.EncodeToString(b)
		now := r.apps.now()
		gap := HostGap
		if r.apps.noGap {
			gap = 0
		}
		l, ok, err := r.store.LeaseNext(ctx, runnerID, tokenHash(token), runnerChoice, userID, LeaseLimits{Now: now,
			Expires: now.Add(RunTTL), GapStart: now.Add(-gap), PortalGapStart: now.Add(-PortalGap), HostParallel: HostParallel,
			ExpressLimit: ExpressLimit, Systems: Systems, Rules: r.apps.rules})
		if err != nil || !ok {
			return Lease{}, false, err
		}
		ref := RunRef{RunID: l.RunID, AppID: l.AppID, UserID: l.UserID}
		if err := r.apps.Start(ctx, l.UserID, l.AppID, ActorRunner); err != nil {
			_ = r.store.FinishRun(ctx, ref, "guard", now)
			if errors.Is(err, ErrExcluded) || errors.Is(err, ErrDuplicate) || errors.Is(err, ErrCompanyWindow) ||
				errors.Is(err, ErrClosed) || errors.Is(err, ErrStopped) || errors.Is(err, ErrConflict) || errors.Is(err, ErrTransition) {
				continue
			}
			return Lease{}, false, err
		}
		l.Token = token
		return l, true, nil
	}
	return Lease{}, false, nil
}

// UserByHomeRunnerToken finds the user of a home runner token hash.
func (r *Runs) UserByHomeRunnerToken(ctx context.Context, tokenHash []byte) (uuid.UUID, error) {
	return r.store.UserByHomeRunnerToken(ctx, tokenHash)
}

// Authorize returns the active run of a token.
func (r *Runs) Authorize(ctx context.Context, token string) (RunRef, error) {
	if len(token) < 40 || len(token) > 100 {
		return RunRef{}, ErrNoRun
	}
	ref, expires, finished, err := r.store.RunByToken(ctx, tokenHash(token))
	if err != nil {
		return RunRef{}, err
	}
	if finished != nil || !r.apps.now().Before(expires) {
		return RunRef{}, ErrNoRun
	}
	return ref, nil
}

// UnfinishedRun is a run whose application still waits on its runner.
type UnfinishedRun struct {
	RunRef
	LeasedAt time.Time
}

// RunnerLost is the park reason of a run whose runner stopped answering.
const RunnerLost = "runner lost: the browser of this run stopped (restart or crash)"

// ReapLost parks the applications of runs whose runner has not been heard of for idle: lastSeen reports the last
// call of a run (false if none since since), since is when the caller started watching. Applications in
// submitting are left to RecoverCrashed, which never retries them.
func (r *Runs) ReapLost(ctx context.Context, lastSeen func(runID uuid.UUID) (time.Time, bool), since time.Time,
	idle time.Duration) (int, error) {
	runs, err := r.store.UnfinishedRuns(ctx)
	if err != nil {
		return 0, err
	}
	now := r.apps.now()
	n := 0
	var errs []error
	for _, u := range runs {
		last := u.LeasedAt
		if since.After(last) {
			last = since
		}
		if t, ok := lastSeen(u.RunID); ok && t.After(last) {
			last = t
		}
		if now.Sub(last) < idle {
			continue
		}
		if err := r.Park(ctx, u.RunRef, RunnerLost, ""); err != nil {
			errs = append(errs, err)
			continue
		}
		n++
	}
	return n, errors.Join(errs...)
}

// ParkedForMaintenance is the park reason of runs stopped because the instance went into maintenance.
const ParkedForMaintenance = "maintenance: the instance went into maintenance"

// RunnerStopped is the reason a runner gives for the runs it cannot finish because it is being stopped.
const RunnerStopped = "maintenance: the runner is being restarted"

// SetAside ends every run that still fills in a form or waits, so that its runner stops at the next call: the instance
// goes into maintenance or is being replaced. What was being filled in is queued again, what waits for the user goes on
// waiting without its browser. A run that is submitting keeps going. It returns how many it ended.
func (r *Runs) SetAside(ctx context.Context) (int, error) {
	runs, err := r.store.UnfinishedRuns(ctx)
	if err != nil {
		return 0, err
	}
	n := 0
	var errs []error
	for _, u := range runs {
		switch err := r.setAside(ctx, u.RunRef, ParkedForMaintenance); {
		case errors.Is(err, ErrTransition), errors.Is(err, ErrConflict): // it moved on meanwhile
		case err != nil:
			errs = append(errs, err)
		default:
			n++
		}
	}
	return n, errors.Join(errs...)
}

// setAside ends one run that is not submitting. Where the user had the browser they may have sent the form themselves:
// such an application stays parked for them (reason) and is not tried again on its own.
func (r *Runs) setAside(ctx context.Context, ref RunRef, reason string) error {
	app, err := r.apps.store.Get(ctx, ref.UserID, ref.AppID)
	if err != nil {
		return err
	}
	c := Change{Event: EvPark, Actor: ActorSystem}
	switch {
	case app.State == Running && !app.HandedOver:
		c.Event = EvPostpone
	case app.State == Running:
	case app.State == NeedsInput:
		if reason, err = r.waitsFor(ctx, ref, app); err != nil {
			return err
		}
	default:
		return fmt.Errorf("%w: set aside on %s", ErrTransition, app.State)
	}
	c.Detail = map[string]any{"reason": reason}
	if err := r.apps.changeFrom(ctx, ref.UserID, app, c); err != nil {
		return err
	}
	return r.store.FinishRun(ctx, ref, "parked", r.apps.now())
}

// waitsFor is the park reason of a run that asked something, so that it stays in the list where the user looks for it.
func (r *Runs) waitsFor(ctx context.Context, ref RunRef, app App) (string, error) {
	if app.AwaitingApproval() {
		return "waiting for your approval; the browser was closed", nil
	}
	qs, err := r.apps.store.Questions(ctx, ref.UserID, ref.AppID)
	if err != nil {
		return "", err
	}
	for _, q := range qs {
		if q.Kind != QuestionField {
			return "check: the browser was closed before it was done", nil
		}
	}
	return "waiting for your answers; the browser was closed", nil
}

// Drain ends the runs that are not submitting and returns how many are: call it until none is left.
func (r *Runs) Drain(ctx context.Context) (submitting int, err error) {
	_, err = r.SetAside(ctx)
	n, cerr := r.store.SubmittingRuns(ctx, r.apps.now().Add(-StuckAfter))
	return n, errors.Join(err, cerr)
}

// Checkpoint stores a step.
func (r *Runs) Checkpoint(ctx context.Context, ref RunRef, c Checkpoint) error {
	c.At = r.apps.now()
	return r.store.AddCheckpoint(ctx, ref, c)
}

// Ask hands the run to the user; the run stays active during the handoff so the runner can stream the browser
// and continue once the user answers.
func (r *Runs) Ask(ctx context.Context, ref RunRef, questions any) error {
	_, err := r.apps.Fire(ctx, ref.UserID, ref.AppID, EvAsk, ActorRunner, map[string]any{"questions": questions})
	return err
}

// BeginSubmit checks the guards and the rule, then registers the submit of the run's application. A failing guard
// stops the application and returns the guard's error. When the rule finds something and the user has not approved
// the submit yet, the run asks for the approval instead: the application waits on the approval list and an
// *ApprovalError (ErrNeedsApproval) is returned. An account that may not send any more stops here (ErrStopped), and an
// application beyond the plan goes back to the queue, where it waits for a place (ErrPlan). Only a nil answer allows
// the click.
func (r *Runs) BeginSubmit(ctx context.Context, ref RunRef) error {
	s := r.apps
	app, err := s.store.Get(ctx, ref.UserID, ref.AppID)
	if err != nil {
		return err
	}
	if app.State != Running {
		return fmt.Errorf("%w: %s on %s", ErrTransition, EvBeginSubmit, app.State)
	}
	c, err := s.store.Candidate(ctx, ref.UserID, app.JobID)
	if err != nil {
		return err
	}
	now := s.now()
	if gerr := Guard(c, now); gerr != nil {
		if _, err := s.apply(ctx, ref.UserID, ref.AppID, stopFor(gerr), ActorSystem, map[string]any{"guard": gerr.Error()}, false); err != nil {
			return err
		}
		return gerr
	}
	via := "approval"
	if app.Approved == nil {
		in, err := s.store.RuleInput(ctx, ref.UserID, app, ref.RunID, now)
		if err != nil {
			return err
		}
		in.Wanted = app.Wanted != nil
		for _, o := range in.FormOrigins {
			if s.vetted == nil || !s.vetted(ctx, app.JobID, o) {
				in.ForeignOrigins = append(in.ForeignOrigins, o)
			}
		}
		if reasons := Rule(in, now); len(reasons) > 0 {
			qs := []Question{{Kind: QuestionApproval, Label: QuestionApproval}}
			if _, err := s.applyChange(ctx, ref.UserID, ref.AppID, Change{Event: EvAsk, Actor: ActorRunner,
				Detail: map[string]any{"questions": qs, "reasons": reasons}, Approval: reasons}); err != nil {
				return err
			}
			return &ApprovalError{Reasons: reasons}
		}
		via = "rule"
	}
	_, err = s.applyChange(ctx, ref.UserID, ref.AppID, Change{Event: EvBeginSubmit, Actor: ActorRunner,
		Detail: map[string]any{"via": via}, BeginSubmit: true})
	switch {
	case errors.Is(err, ErrStopped):
		_, perr := s.apply(ctx, ref.UserID, ref.AppID, EvPark, ActorSystem, map[string]any{"guard": ErrStopped.Error()}, false)
		return errors.Join(err, perr)
	case errors.Is(err, ErrPlan):
		_, perr := s.apply(ctx, ref.UserID, ref.AppID, EvPostpone, ActorSystem, map[string]any{"reason": ErrPlan.Error()}, false)
		return errors.Join(err, perr)
	}
	return err
}

// Bounced reports that the form refused the submit (invalid fields, a code it wants first) and nothing was sent: the
// attempt is closed and the run goes on with the same page. The next submit is registered anew.
func (r *Runs) Bounced(ctx context.Context, ref RunRef, reason string) error {
	_, err := r.apps.applyChange(ctx, ref.UserID, ref.AppID, Change{Event: EvBounced, Actor: ActorRunner,
		Detail: map[string]any{"reason": reason}})
	return err
}

// Unclear records a submit whose result the page did not show: it may have been sent, so it is never sent again.
// A confirmation mail or the user settles it.
func (r *Runs) Unclear(ctx context.Context, ref RunRef, effect any) error {
	if _, err := r.apps.Fire(ctx, ref.UserID, ref.AppID, EvCrash, ActorRunner,
		map[string]any{"reason": "the page did not show whether it was sent", "effect": effect}); err != nil {
		return err
	}
	return r.store.FinishRun(ctx, ref, "submitted", r.apps.now())
}

// SetAdapter records the application system of a run; failing submits per system stop automatic ones there.
func (r *Runs) SetAdapter(ctx context.Context, ref RunRef, adapter string) error {
	return r.store.SetAdapter(ctx, ref, adapter)
}

// Submitted records the submit and, if the page confirmed it, the confirmation; the run ends. An application that is
// still running was sent while the user had the page; it enters the register now.
func (r *Runs) Submitted(ctx context.Context, ref RunRef, confirmed bool, effect any) error {
	app, err := r.apps.store.Get(ctx, ref.UserID, ref.AppID)
	if err != nil {
		return err
	}
	c := Change{Event: EvSubmitted, Actor: ActorRunner, Detail: map[string]any{"effect": effect}}
	if app.State == Running {
		c.BeginSubmit, c.Detail = true, map[string]any{"via": "user"}
	}
	if _, err := r.apps.applyChange(ctx, ref.UserID, ref.AppID, c); err != nil {
		return err
	}
	if confirmed {
		if _, err := r.apps.Fire(ctx, ref.UserID, ref.AppID, EvConfirm, ActorRunner, map[string]any{"via": "page"}); err != nil {
			return err
		}
	}
	return r.store.FinishRun(ctx, ref, "submitted", r.apps.now())
}

// IsWaitingForUserPark reports whether a park reason merely frees the browser while the user has something to do.
func IsWaitingForUserPark(reason string) bool {
	return StopOf(reason).NeedsYou()
}

// Park stops the run for a human look; one whose runner is only restarted (RunnerStopped) goes on later.
func (r *Runs) Park(ctx context.Context, ref RunRef, reason, screenshot string) error {
	if reason == RunnerStopped {
		if err := r.setAside(ctx, ref, reason); !errors.Is(err, ErrTransition) {
			return err
		}
	}
	if _, err := r.apps.Fire(ctx, ref.UserID, ref.AppID, EvPark, ActorRunner,
		map[string]any{"reason": reason, "screenshot": screenshot}); err != nil && !errors.Is(err, ErrTransition) {
		return err
	}
	outcome := "parked"
	if IsWaitingForUserPark(reason) {
		outcome = "asked"
	}
	return r.store.FinishRun(ctx, ref, outcome, r.apps.now())
}
