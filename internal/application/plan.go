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

// ErrPlan reports a user who has sent as many applications as their plan allows.
var ErrPlan = errors.New("the plan's applications are used up")

// Plan is what a user may send within PlanWindow.
type Plan struct {
	PerMonth int        // 0: no limit
	Until    *time.Time // the plan ends then
}

// Usage is what a user has sent, against their own daily limit and their plan. Month counts only what the form took:
// failed, unclear and undone applications never cost anything.
type Usage struct {
	Today, DailyLimit int
	Month, PerMonth   int // PerMonth 0: no limit
}

// Left reports how many applications the plan still allows; unlimited plans say so.
func (u Usage) Left() (n int, limited bool) {
	if u.PerMonth == 0 {
		return 0, false
	}
	return max(u.PerMonth-u.Month, 0), true
}

// WithPlanLimit sets how many applications users without a plan of their own may send in PlanWindow; 0: no limit.
func (s *Service) WithPlanLimit(perMonth int) *Service { s.perMonth = perMonth; return s }

// Usage returns what the user has sent and may still send.
func (s *Service) Usage(ctx context.Context, userID uuid.UUID) (Usage, error) {
	st, err := s.store.Settings(ctx, userID)
	if err != nil {
		return Usage{}, err
	}
	now := s.now()
	u := Usage{DailyLimit: st.DailyLimit, PerMonth: s.perMonth}
	p, ok, err := s.store.Plan(ctx, userID)
	if err != nil {
		return Usage{}, err
	}
	if ok && (p.Until == nil || now.Before(*p.Until)) {
		u.PerMonth = p.PerMonth
	}
	if u.Today, err = s.store.SubmitsSince(ctx, userID, now.Add(-QuotaWindow)); err != nil {
		return Usage{}, err
	}
	u.Month, err = s.store.SentSince(ctx, userID, now.Add(-PlanWindow), now.Add(-submitTime))
	return u, err
}

// SetPlan gives a user a plan of their own.
func (s *Service) SetPlan(ctx context.Context, userID uuid.UUID, p Plan) error {
	if p.PerMonth < 0 || p.PerMonth > 100000 {
		return ErrInvalidSettings
	}
	return s.store.SetPlan(ctx, userID, p, s.now())
}
