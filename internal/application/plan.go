package application

import (
	"context"
	"errors"
	"time"

	"github.com/google/uuid"
)

// PlanWindow is the time a plan counts applications over.
const PlanWindow = 30 * 24 * time.Hour

// submitTime is how long a submit may be on its way; it counts against the plan for that long.
const submitTime = time.Hour

// Why nothing may be sent for a user right now.
var (
	// ErrPlan reports a user who has sent as many applications as their plan allows.
	ErrPlan = errors.New("the plan's applications are used up")
	// ErrStopped reports an account that may not send: disabled, being deleted, or its contract does not allow it.
	ErrStopped = errors.New("sending is stopped for this account")
)

// Plan is what a user may send within PlanWindow.
type Plan struct {
	PerMonth int        // 0: no limit
	Until    *time.Time // the plan ends then
}

// Limits are how many applications users without a plan of their own may send within PlanWindow.
type Limits struct {
	PerMonth   int // 0: no limit
	FirstMonth int // instead of PerMonth in the first PlanWindow of an account; 0: the same. Afterwards the count starts anew
}

// Fixed answers with the same numbers every time (WithPlanLimit).
func (l Limits) Fixed(context.Context) (Limits, error) { return l, nil }

// Account is what the right to send rests on, beside the application.
type Account struct {
	Created time.Time
	MaySend bool  // not disabled, not being deleted, not stopped by its contract
	Plan    *Plan // the user's own; nil: the instance's Limits apply
	// SentBefore counts until BeforeUntil: what they sent with an account they deleted shortly before this one.
	SentBefore  int
	BeforeUntil *time.Time
}

// Allowance is how many applications an account may send, 0 for no limit, and since when they are counted.
func (l Limits) Allowance(a Account, now time.Time) (n int, since time.Time) {
	since = now.Add(-PlanWindow)
	if a.Plan != nil && (a.Plan.Until == nil || now.Before(*a.Plan.Until)) {
		return a.Plan.PerMonth, since
	}
	if l.PerMonth == 0 || l.FirstMonth == 0 {
		return l.PerMonth, since
	}
	switch first := a.Created.Add(PlanWindow); {
	case now.Before(first):
		return l.FirstMonth, since
	case since.Before(first):
		since = first
	}
	return l.PerMonth, since
}

// SubmitUnderWay is the time since which a submit without a result counts as being on its way.
func SubmitUnderWay(now time.Time) time.Time { return now.Add(-submitTime) }

// Places are the places of a user's plan. An application holds one from when it is queued until it is sent (then it
// counts as sent) or stops for good. One that waits for an answer gives its place back and takes a new one when it goes
// on, so that open questions do not stop everything else.
type Places struct {
	PerMonth int        // 0: no limit
	Sent     int        // what the form took, with submits on their way; failed, unclear and undone ones never count
	Held     int        // applications that are not sent yet
	Waiting  int        // queued applications without a place: they go on when there is one
	FreeAt   *time.Time // when the oldest sent one stops counting; nil: none counts
}

// Left reports how many more applications can get a place; unlimited plans say so.
func (p Places) Left() (n int, limited bool) {
	if p.PerMonth == 0 {
		return 0, false
	}
	return max(p.PerMonth-p.Sent-p.Held, 0), true
}

// Place is what a transition does with the place of an application.
type Place string

// What a transition does with a place.
const (
	PlaceKeep Place = "keep"
	PlaceAsk  Place = "ask"  // take one if there is one left, else wait for it
	PlaceTake Place = "take" // take one in any case: it had one a moment ago
	PlaceDrop Place = "drop" // give it back, or it was used
)

// Usage is what a user has sent, against their own daily limit and their plan.
type Usage struct {
	Today, DailyLimit int
	Places
}

// WithPlanLimit sets how many applications users without a plan of their own may send. fn is asked every time, so the
// numbers may change while the server runs.
func (s *Service) WithPlanLimit(fn func(ctx context.Context) (Limits, error)) *Service {
	s.limits = fn
	return s
}

func (s *Service) planLimits(ctx context.Context) (Limits, error) {
	if s.limits == nil {
		return Limits{}, nil
	}
	return s.limits(ctx)
}

// Usage returns what the user has sent and may still send.
func (s *Service) Usage(ctx context.Context, userID uuid.UUID) (Usage, error) {
	st, err := s.store.Settings(ctx, userID)
	if err != nil {
		return Usage{}, err
	}
	lim, err := s.planLimits(ctx)
	if err != nil {
		return Usage{}, err
	}
	now := s.now()
	u := Usage{DailyLimit: st.DailyLimit}
	if u.Today, err = s.store.SubmitsSince(ctx, userID, now.Add(-QuotaWindow)); err != nil {
		return Usage{}, err
	}
	u.Places, err = s.store.Places(ctx, userID, lim, now)
	return u, err
}

// GivePlaces lets queued applications that wait for the user's plan go on, as far as there are places, and returns how
// many got one.
func (s *Service) GivePlaces(ctx context.Context, userID uuid.UUID) (int, error) {
	lim, err := s.planLimits(ctx)
	if err != nil {
		return 0, err
	}
	return s.store.GivePlaces(ctx, userID, lim, s.now())
}

// SetPlan gives a user a plan of their own.
func (s *Service) SetPlan(ctx context.Context, userID uuid.UUID, p Plan) error {
	if p.PerMonth < 0 || p.PerMonth > 100000 {
		return ErrInvalidSettings
	}
	return s.store.SetPlan(ctx, userID, p, s.now())
}

// StopSending stops everything that would go out for a user, or allows it again: their contract does not cover it.
// What is queued stays queued.
func (s *Service) StopSending(ctx context.Context, userID uuid.UUID, stopped bool) error {
	return s.store.SetSendingStopped(ctx, userID, s.when(stopped))
}

// Deleting stops everything that would go out for a user whose account is being deleted; off when the deletion could not
// begin.
func (s *Service) Deleting(ctx context.Context, userID uuid.UUID, on bool) error {
	return s.store.SetDeleting(ctx, userID, s.when(on))
}

func (s *Service) when(on bool) *time.Time {
	if !on {
		return nil
	}
	now := s.now()
	return &now
}
