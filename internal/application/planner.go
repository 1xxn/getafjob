package application

import (
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"time"

	"github.com/google/uuid"
)

// Limits of what waits for a user.
const (
	// WaitingLimit is how many applications may wait for a user before the autopilot starts no more that could end up
	// there too: a pile nobody works through helps no one. What it can finish alone goes on.
	WaitingLimit = 20
	// AskingLimit is how many may wait for them before it starts another one with a question it knows of.
	AskingLimit = 3
	// StrongFit is the score from which a job is worth a question to the user.
	StrongFit = 80
)

// Standings of a candidate: how far its form can be filled in alone.
const (
	StandingReady   = "ready"
	StandingWaiting = "waiting" // a question is open
)

// Choice says which jobs the autopilot may choose.
type Choice struct {
	MinScore    int
	StrongScore int  // for jobs with an open question
	Accounts    bool // also jobs that need an account with the employer
	Rules       int  // only jobs rated with these rules or newer ones
}

// PaceState is what the autopilot did and planned for a user.
type PaceState struct {
	Sent    int       // applications it sent, ever
	Planned int       // applications that wait for their start
	Last    time.Time // when the last of them starts or started
}

// Pace spreads the applications of a user over the day.
type Pace struct {
	Notice   time.Duration // before each of the first FirstWithNotice applications, so that the user can stop them
	From, To int           // the hours of the day in which applications start
	Zone     *time.Location
}

// DefaultPace is the pace of a server for real users.
var DefaultPace = Pace{Notice: time.Hour, From: 8, To: 21, Zone: time.UTC}

const (
	// FirstWithNotice is how many applications of a new user are announced before they start.
	FirstWithNotice = 3
	// The time between two starts, whatever the daily limit.
	minStartGap, maxStartGap = time.Minute, 3 * time.Hour
	// planEvery is how long the planned applications have to last until the next look for more.
	planEvery = 15 * time.Minute
)

// gap is the time between two starts so that a day has room for limit applications.
func (p Pace) gap(limit int) time.Duration {
	return min(max(time.Duration(p.To-p.From)*time.Hour/time.Duration(max(limit, 1)), minStartGap), maxStartGap)
}

// ahead is how many applications may be planned at a time. Few, so that a good new posting does not wait behind a whole
// day of older ones.
func (p Pace) ahead(limit int) int { return max(FirstWithNotice, int(planEvery/p.gap(limit))+1) }

// start is when the user's next application starts after st. Their day begins somewhere within the first gap, always at
// the same time, so that not everybody starts on the hour.
func (p Pace) start(u uuid.UUID, now time.Time, limit int, st PaceState) time.Time {
	t := now
	if st.Sent+st.Planned < FirstWithNotice {
		t = now.Add(p.Notice)
	}
	if next := st.Last.Add(p.gap(limit)); next.After(t) {
		t = next
	}
	local := t.In(p.Zone)
	from := time.Date(local.Year(), local.Month(), local.Day(), p.From, 0, 0, 0, p.Zone).
		Add(time.Duration(binary.BigEndian.Uint32(u[12:])%uint32(p.gap(limit)/time.Second)) * time.Second) //nolint:gosec // at most three hours
	switch h := local.Hour(); {
	case h < p.From:
		return from
	case h >= p.To:
		return from.AddDate(0, 0, 1)
	}
	return t
}

// WithPace spreads automatic applications; without it they start at once, up to the daily limit.
func (s *Service) WithPace(p Pace) *Service { s.pace = &p; return s }

// PlanUsers lists the users the planner has something to do for: their autopilot applies on its own, or applications wait
// for their plan. slot is one of of equal parts of all users.
func (s *Service) PlanUsers(ctx context.Context, slot, of int) ([]uuid.UUID, error) {
	return s.store.PlanUsers(ctx, slot, of)
}

// PlanFor queues matching applications for the given users whose autopilot applies on its own, up to their daily limit
// (submits in QuotaWindow plus applications on their way). Those it can fill in alone come first, and those that fail a
// guard are left out. A failing user does not stop the others; their errors are returned together.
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
	now := s.now()
	choice := Choice{MinScore: cfg.MinScore, StrongScore: max(cfg.MinScore, StrongFit), Accounts: cfg.Accounts, Rules: s.rules}
	if err := s.store.PutBackPlanned(ctx, u, choice, now); err != nil {
		return 0, err
	}
	counts, err := s.store.NavCounts(ctx, u)
	if err != nil {
		return 0, err
	}
	if counts.Approvals >= WaitingLimit {
		return 0, nil // the user looks at every application first and does not get to it
	}
	use, err := s.Usage(ctx, u)
	if err != nil {
		return 0, err
	}
	left, limited := use.Left()
	active, err := s.store.ActiveApplicationsCount(ctx, u)
	if err != nil {
		return 0, err
	}
	pace, err := s.store.PlannerPace(ctx, u)
	if err != nil {
		return 0, err
	}
	planned := 0
	full := func() bool {
		if cfg.FirstLook > 0 && active+counts.Approvals >= cfg.FirstLook {
			return true // no more than the user wants to see: the ones after them go out alone
		}
		return use.Today+active >= cfg.DailyLimit || limited && planned >= left || s.pace != nil && pace.Planned >= s.pace.ahead(cfg.DailyLimit)
	}
	if full() {
		return 0, nil
	}
	cands, err := s.store.PlannerCandidates(ctx, u, choice)
	if err != nil {
		return 0, err
	}
	var errs []error
	for _, c := range cands {
		if full() {
			break
		}
		switch {
		case c.Standing == StandingReady:
		case c.Standing == StandingWaiting && (pace.Planned > 0 || active > 0 || counts.NeedsInput >= AskingLimit):
			continue // a question only when there is nothing else to do
		case counts.NeedsInput+counts.Approvals >= WaitingLimit:
			continue
		}
		cand, err := s.store.Candidate(ctx, u, c.JobID)
		if err != nil {
			errs = append(errs, err)
			continue
		}
		if GuardQueue(cand, now) != nil {
			continue
		}
		ch := Change{Actor: ActorWorker}
		at := now
		if s.pace != nil {
			if at = s.pace.start(u, now, cfg.DailyLimit, pace); at.After(now) {
				ch.StartAt = &at
			}
		}
		if _, _, err := s.queue(ctx, u, c.JobID, ch); err != nil {
			errs = append(errs, err)
			continue
		}
		planned++
		active++
		pace.Planned++
		pace.Last = at
	}
	return planned, errors.Join(errs...)
}
