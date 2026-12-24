package application

import (
	"context"
	"errors"
	"fmt"

	"github.com/google/uuid"
)

// WaitingLimit is how many applications may wait for a user before the autopilot starts no more: a pile nobody works
// through helps no one, and one answer often clears many of them.
const WaitingLimit = 20

// Plan queues matching applications for every user whose autopilot applies on its own, up to their daily limit
// (submits in QuotaWindow plus applications on their way). Candidates come by score, and those that fail a guard are
// left out. A failing user does not stop the others; their errors are returned together.
func (s *Service) Plan(ctx context.Context) (PlanStats, error) {
	users, err := s.store.PlanUsers(ctx)
	if err != nil {
		return PlanStats{}, err
	}
	return s.PlanFor(ctx, users...)
}

// PlanFor plans for the given users only, as after a finished run or a changed setting.
func (s *Service) PlanFor(ctx context.Context, users ...uuid.UUID) (PlanStats, error) {
	st := PlanStats{UsersEligible: len(users)}
	var errs []error
	for _, u := range users {
		n, err := s.planUser(ctx, u)
		st.JobsPlanned += n
		if err != nil {
			errs = append(errs, fmt.Errorf("plan user %s: %w", u, err))
		}
	}
	return st, errors.Join(errs...)
}

// planUser queues the user's candidates and returns how many it queued.
func (s *Service) planUser(ctx context.Context, u uuid.UUID) (int, error) {
	cfg, err := s.Settings(ctx, u)
	if err != nil {
		return 0, err
	}
	if !cfg.AutoQueue() {
		return 0, nil
	}
	if s.rating != nil {
		if busy, err := s.rating(ctx, u); err != nil || busy {
			return 0, err
		}
	}
	counts, err := s.store.NavCounts(ctx, u)
	if err != nil {
		return 0, err
	}
	if counts.NeedsInput+counts.Approvals >= WaitingLimit {
		return 0, nil
	}
	now := s.now()
	use, err := s.Usage(ctx, u)
	if err != nil {
		return 0, err
	}
	left, limited := use.Left()
	active, err := s.store.ActiveApplicationsCount(ctx, u)
	if err != nil {
		return 0, err
	}
	full := func() bool { return use.Today+active >= cfg.DailyLimit || limited && active >= left }
	if full() {
		return 0, nil
	}
	cands, err := s.store.PlannerCandidates(ctx, u, cfg.MinScore)
	if err != nil {
		return 0, err
	}
	planned := 0
	var errs []error
	for _, c := range cands {
		if full() {
			break
		}
		cand, err := s.store.Candidate(ctx, u, c.JobID)
		if err != nil {
			errs = append(errs, err)
			continue
		}
		if GuardQueue(cand, now) != nil {
			continue
		}
		if _, _, err := s.Queue(ctx, u, c.JobID); err != nil {
			errs = append(errs, err)
			continue
		}
		planned++
		active++
	}
	return planned, errors.Join(errs...)
}
