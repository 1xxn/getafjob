package application_test

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/1xxn/getafjob/internal/application"
)

type fakePlannerStore struct {
	users      []uuid.UUID
	settings   map[uuid.UUID]application.Settings
	submits    map[uuid.UUID]int
	active     map[uuid.UUID]int
	nav        application.NavCounts
	pace       application.PaceState
	starts     map[int64]*time.Time
	plans      map[uuid.UUID]application.Plan
	candidates map[uuid.UUID][]application.PlannerCandidate
	guard      map[int64]error
	apps       map[int64]application.App
	queued     []int64
	waiting    int // applications without a place in the plan
}

func newFakePlannerStore() *fakePlannerStore {
	return &fakePlannerStore{
		settings:   make(map[uuid.UUID]application.Settings),
		submits:    make(map[uuid.UUID]int),
		active:     make(map[uuid.UUID]int),
		plans:      make(map[uuid.UUID]application.Plan),
		candidates: make(map[uuid.UUID][]application.PlannerCandidate),
		guard:      make(map[int64]error),
		starts:     make(map[int64]*time.Time),
		apps:       make(map[int64]application.App),
	}
}

func (f *fakePlannerStore) Create(_ context.Context, userID uuid.UUID, jobID int64, state application.State, at time.Time) (uuid.UUID, error) {
	id := uuid.New()
	f.apps[jobID] = application.App{ID: id, JobID: jobID, State: state, Version: 1, UpdatedAt: at}
	return id, nil
}

func (f *fakePlannerStore) Get(_ context.Context, _ uuid.UUID, id uuid.UUID) (application.App, error) {
	for _, a := range f.apps {
		if a.ID == id {
			return a, nil
		}
	}
	return application.App{}, application.ErrNotFound
}

func (f *fakePlannerStore) Questions(context.Context, uuid.UUID, uuid.UUID) ([]application.Question, error) {
	return nil, nil
}

func (f *fakePlannerStore) Evidence(context.Context, uuid.UUID, uuid.UUID) (application.Evidence, error) {
	return application.Evidence{}, nil
}

func (f *fakePlannerStore) Kept(context.Context, uuid.UUID, uuid.UUID) ([]application.Kept, error) {
	return nil, nil
}

func (f *fakePlannerStore) CheckpointScreenshot(context.Context, uuid.UUID, uuid.UUID, int64) (string, error) {
	return "", nil
}

func (f *fakePlannerStore) Apply(_ context.Context, _ uuid.UUID, app application.App, c application.Change) error {
	a, ok := f.apps[app.JobID]
	if !ok || a.Version != app.Version {
		return application.ErrConflict
	}
	a.State = c.To
	a.Version++
	a.UpdatedAt = c.At
	a.Retries, a.RetryAt = c.Retries, c.RetryAt
	if c.Wanted != nil {
		a.Wanted = c.Wanted
	}
	f.apps[app.JobID] = a
	if c.To == application.Queued {
		f.queued = append(f.queued, app.JobID)
		f.starts[app.JobID] = c.StartAt
	}
	return nil
}

func (f *fakePlannerStore) Candidate(_ context.Context, _ uuid.UUID, jobID int64) (application.Candidate, error) {
	if err, ok := f.guard[jobID]; ok && err != nil {
		if errors.Is(err, application.ErrExcluded) {
			return application.Candidate{Excluded: true}, nil
		}
		if errors.Is(err, application.ErrDuplicate) {
			return application.Candidate{SameJob: []application.State{application.Submitted}}, nil
		}
	}
	return application.Candidate{}, nil
}

func (f *fakePlannerStore) StaleSubmitting(context.Context, time.Time) ([]application.Ref, error) {
	return nil, nil
}

func (f *fakePlannerStore) HandoffsDue(context.Context, time.Time) ([]application.Handoff, error) {
	return nil, nil
}

func (f *fakePlannerStore) MarkWarned(context.Context, application.Ref, time.Time) (bool, error) {
	return false, nil
}

func (f *fakePlannerStore) ExpiredScreenshots(context.Context, time.Time) ([]application.ExpiredScreenshot, error) {
	return nil, nil
}

func (f *fakePlannerStore) ClearScreenshot(context.Context, uuid.UUID, int64) error {
	return nil
}

func (f *fakePlannerStore) Settings(_ context.Context, userID uuid.UUID) (application.Settings, error) {
	if s, ok := f.settings[userID]; ok {
		return s, nil
	}
	return application.DefaultSettings, nil
}

func (f *fakePlannerStore) LookedAt(_ context.Context, userID uuid.UUID) error {
	st := f.settings[userID]
	st.FirstLook = max(st.FirstLook-1, 0)
	f.settings[userID] = st
	return nil
}

func (f *fakePlannerStore) SaveSettings(_ context.Context, userID uuid.UUID, st application.Settings, _ time.Time) error {
	f.settings[userID] = st
	return nil
}

func (f *fakePlannerStore) SaveHomeRunnerToken(context.Context, uuid.UUID, []byte, time.Time) error {
	return nil
}

func (f *fakePlannerStore) UserByHomeRunnerToken(context.Context, []byte) (uuid.UUID, error) {
	return uuid.Nil, application.ErrNotFound
}

func (f *fakePlannerStore) RuleInput(context.Context, uuid.UUID, application.App, uuid.UUID, time.Time) (application.RuleInput, error) {
	return application.RuleInput{}, nil
}

func (f *fakePlannerStore) Approve(context.Context, uuid.UUID, application.App, time.Time) error {
	return nil
}

func (f *fakePlannerStore) Approvals(context.Context, uuid.UUID) ([]application.Approval, error) {
	return nil, nil
}

func (f *fakePlannerStore) PlanUsers(context.Context, int, int) ([]uuid.UUID, error) {
	return f.users, nil
}

func (f *fakePlannerStore) ActiveApplicationsCount(_ context.Context, userID uuid.UUID) (int, error) {
	return f.active[userID], nil
}

func (f *fakePlannerStore) Places(_ context.Context, u uuid.UUID, lim application.Limits, now time.Time) (application.Places, error) {
	a := application.Account{MaySend: true}
	if p, ok := f.plans[u]; ok {
		a.Plan = &p
	}
	n, _ := lim.Allowance(a, now)
	return application.Places{PerMonth: n, Sent: f.submits[u], Held: f.active[u], Waiting: f.waiting}, nil
}

func (f *fakePlannerStore) GivePlaces(context.Context, uuid.UUID, application.Limits, time.Time) (int, error) {
	return 0, nil
}

func (f *fakePlannerStore) SetSendingStopped(context.Context, uuid.UUID, *time.Time) error {
	return nil
}

func (f *fakePlannerStore) SetDeleting(context.Context, uuid.UUID, *time.Time) error { return nil }

func (f *fakePlannerStore) SetPlan(_ context.Context, u uuid.UUID, p application.Plan, _ time.Time) error {
	f.plans[u] = p
	return nil
}

func (f *fakePlannerStore) RetryDue(_ context.Context, now time.Time) (refs []application.Ref, err error) {
	for _, a := range f.apps {
		if a.RetryAt != nil && !now.Before(*a.RetryAt) && (a.State == application.Parked || a.State == application.Failed) {
			refs = append(refs, application.Ref{ID: a.ID})
		}
	}
	return refs, nil
}

func (f *fakePlannerStore) Waiting(context.Context, uuid.UUID) ([]application.Waiting, error) {
	return nil, nil
}

func (f *fakePlannerStore) PlannerCandidates(_ context.Context, userID uuid.UUID, _ application.Choice) ([]application.PlannerCandidate, error) {
	return f.candidates[userID], nil
}

func (f *fakePlannerStore) PutBackPlanned(context.Context, uuid.UUID, application.Choice, time.Time) error {
	return nil
}

func (f *fakePlannerStore) PlannerPace(context.Context, uuid.UUID) (application.PaceState, error) {
	return f.pace, nil
}

func (f *fakePlannerStore) PlannerReach(_ context.Context, userID uuid.UUID, _ int) (int, error) {
	return len(f.candidates[userID]), nil
}

func (f *fakePlannerStore) SubmitsSince(_ context.Context, userID uuid.UUID, _ time.Time) (int, error) {
	return f.submits[userID], nil
}

func (f *fakePlannerStore) UserApplications(_ context.Context, _ uuid.UUID) ([]application.ApplicationSummary, error) {
	return nil, nil
}

func (f *fakePlannerStore) ByJob(_ context.Context, _ uuid.UUID, _ int64) (application.App, error) {
	return application.App{}, application.ErrNotFound
}

func (f *fakePlannerStore) SetCvDocument(_ context.Context, _, _ uuid.UUID, _ *uuid.UUID, _ time.Time) error {
	return nil
}

func (f *fakePlannerStore) SetJobCvDocument(_ context.Context, _ uuid.UUID, _ int64, _ *uuid.UUID, _ time.Time) (uuid.UUID, error) {
	return uuid.New(), nil
}

func (f *fakePlannerStore) UserScreenshots(_ context.Context, _ uuid.UUID) ([]string, error) {
	return nil, nil
}

func (f *fakePlannerStore) GetNotes(_ context.Context, _, appID uuid.UUID) (application.NoteData, error) {
	return application.NoteData{ApplicationID: appID}, nil
}

func (f *fakePlannerStore) SaveNotes(_ context.Context, _, _ uuid.UUID, _, _ string, _, _ *time.Time, _ time.Time) error {
	return nil
}

func (f *fakePlannerStore) PipelineApplications(_ context.Context, _ uuid.UUID) ([]application.PipelineApplication, error) {
	return nil, nil
}

func (f *fakePlannerStore) QueueItems(context.Context, uuid.UUID) ([]application.QueueItem, error) {
	return nil, nil
}

func (f *fakePlannerStore) MoveQueued(context.Context, uuid.UUID, uuid.UUID, bool) (bool, error) {
	return false, nil
}

func (f *fakePlannerStore) PauseQueued(context.Context, uuid.UUID, uuid.UUID, bool) (bool, error) {
	return false, nil
}

func (f *fakePlannerStore) BookmarkJob(_ context.Context, _ uuid.UUID, _ int64, _ time.Time) (uuid.UUID, error) {
	return uuid.New(), nil
}

func TestPlanner(t *testing.T) {
	u1 := uuid.New()
	u2 := uuid.New()
	u3 := uuid.New()
	now := time.Date(2026, 11, 8, 12, 0, 0, 0, time.UTC)

	store := newFakePlannerStore()
	store.users = []uuid.UUID{u1, u2, u3}

	// u1: autonomous, daily_limit = 5. Both matching jobs (101, 102) should be queued immediately (#156)
	store.settings[u1] = application.Settings{Level: application.LevelAutonomous, MinScore: 75, DailyLimit: 5}
	store.candidates[u1] = []application.PlannerCandidate{
		{JobID: 101, Score: 95},
		{JobID: 102, Score: 85},
	}

	// u2: suggest level -> AutoQueue is false -> skipped
	store.settings[u2] = application.Settings{Level: application.LevelSuggest, MinScore: 75, DailyLimit: 5}
	store.candidates[u2] = []application.PlannerCandidate{
		{JobID: 201, Score: 90},
	}

	// u3: approve level, daily_limit = 5, but submits = 5 -> quota full, skipped
	store.settings[u3] = application.Settings{Level: application.LevelApprove, MinScore: 80, DailyLimit: 5}
	store.submits[u3] = 5
	store.candidates[u3] = []application.PlannerCandidate{
		{JobID: 301, Score: 92},
	}

	svc := application.NewService(store).WithClock(func() time.Time { return now })
	st, err := svc.PlanFor(t.Context(), store.users...)
	if err != nil {
		t.Fatalf("Plan() unexpected error: %v", err)
	}

	if st.UsersEligible != 3 {
		t.Errorf("UsersEligible = %d, want 3", st.UsersEligible)
	}
	if st.JobsPlanned != 2 {
		t.Errorf("JobsPlanned = %d, want 2", st.JobsPlanned)
	}
	if !slices.Contains(store.queued, 101) || !slices.Contains(store.queued, 102) {
		t.Errorf("queued jobs = %v, want to contain 101 and 102", store.queued)
	}

	// While the jobs of u1 are rated anew nothing is planned for them: the scores belong to their old wishes.
	t.Run("waits for the ratings of new wishes", func(t *testing.T) {
		fresh := newFakePlannerStore()
		fresh.users, fresh.settings[u1], fresh.candidates[u1] = []uuid.UUID{u1}, store.settings[u1], store.candidates[u1]
		busy := true
		svc := application.NewService(fresh).WithClock(func() time.Time { return now }).
			WithRating(func(_ context.Context, id uuid.UUID) (bool, error) { return busy && id == u1, nil })
		if st, err := svc.PlanFor(t.Context(), store.users...); err != nil || st.JobsPlanned != 0 {
			t.Fatalf("planned %d, %v while rating", st.JobsPlanned, err)
		}
		busy = false
		if st, err := svc.PlanFor(t.Context(), store.users...); err != nil || st.JobsPlanned == 0 {
			t.Fatalf("planned %d, %v after rating", st.JobsPlanned, err)
		}
	})

	// Test candidate guards: if job 101 is excluded, planner falls back to job 102
	t.Run("skips guarded candidate", func(t *testing.T) {
		store2 := newFakePlannerStore()
		store2.users = []uuid.UUID{u1}
		store2.settings[u1] = application.Settings{Level: application.LevelAutonomous, MinScore: 75, DailyLimit: 5}
		store2.candidates[u1] = []application.PlannerCandidate{
			{JobID: 101, Score: 95},
			{JobID: 102, Score: 85},
		}
		store2.guard[101] = application.ErrExcluded // job 101 excluded by hard filter

		svc2 := application.NewService(store2).WithClock(func() time.Time { return now })
		st2, err := svc2.PlanFor(t.Context(), store2.users...)
		if err != nil {
			t.Fatalf("Plan() unexpected error: %v", err)
		}
		if st2.JobsPlanned != 1 {
			t.Errorf("JobsPlanned = %d, want 1", st2.JobsPlanned)
		}
		if !slices.Contains(store2.queued, 102) {
			t.Errorf("queued jobs = %v, want to contain 102", store2.queued)
		}
	})

	// Test quota full: if submits + active >= daily_limit, no job planned
	t.Run("quota full", func(t *testing.T) {
		store3 := newFakePlannerStore()
		store3.users = []uuid.UUID{u1}
		store3.settings[u1] = application.Settings{Level: application.LevelAutonomous, MinScore: 75, DailyLimit: 5}
		store3.submits[u1] = 3
		store3.active[u1] = 2 // 3 + 2 = 5 == daily_limit
		store3.candidates[u1] = []application.PlannerCandidate{{JobID: 101, Score: 95}}

		svc3 := application.NewService(store3).WithClock(func() time.Time { return now })
		st3, err := svc3.PlanFor(t.Context(), store3.users...)
		if err != nil {
			t.Fatalf("Plan() unexpected error: %v", err)
		}
		if st3.JobsPlanned != 0 {
			t.Errorf("JobsPlanned = %d, want 0 when quota is full", st3.JobsPlanned)
		}
	})
}

// Nobody gets more applications to look at than they asked for: the ones after them are to go out alone.
func TestPlannerStartsOnlyTheFirstLooks(t *testing.T) {
	u := uuid.New()
	store := newFakePlannerStore()
	store.settings[u] = application.Settings{Level: application.LevelAutonomous, MinScore: 60, DailyLimit: 10, FirstLook: 3}
	for i := range 6 {
		store.candidates[u] = append(store.candidates[u], application.PlannerCandidate{JobID: int64(i + 1), Score: 90, Standing: application.StandingReady})
	}
	store.nav = application.NavCounts{Approvals: 1}
	svc := application.NewService(store)
	if st, err := svc.PlanFor(t.Context(), u); err != nil || st.JobsPlanned != 2 {
		t.Fatalf("planned %d, %v; want 2 beside the one that waits", st.JobsPlanned, err)
	}
}

// A pile of applications that wait for the user stops new ones; answering them starts the planner again.
func TestPlannerWaitsForTheUser(t *testing.T) {
	u := uuid.New()
	store := newFakePlannerStore()
	store.settings[u] = application.Settings{Level: application.LevelAutonomous, MinScore: 60, DailyLimit: 10}
	store.candidates[u] = []application.PlannerCandidate{{JobID: 1, Score: 90}}
	store.nav = application.NavCounts{NeedsInput: application.WaitingLimit}
	svc := application.NewService(store)
	if st, err := svc.PlanFor(t.Context(), u); err != nil || st.JobsPlanned != 0 {
		t.Fatalf("planned %d, %v; want nothing while %d wait", st.JobsPlanned, err, application.WaitingLimit)
	}
	store.nav = application.NavCounts{Unfinished: 100}
	paused := store.settings[u]
	now := time.Now()
	paused.Paused = &now
	store.settings[u] = paused
	if st, err := svc.PlanFor(t.Context(), u); err != nil || st.JobsPlanned != 0 {
		t.Fatalf("planned %d, %v; want nothing while paused", st.JobsPlanned, err)
	}
	paused.Paused = nil
	store.settings[u] = paused
	if st, err := svc.PlanFor(t.Context(), u); err != nil || st.JobsPlanned != 1 {
		t.Fatalf("planned %d, %v; want one", st.JobsPlanned, err)
	}
}

// The plan limits what goes out in 30 days, whatever the daily limit; a plan that ended leaves the instance's number.
func TestPlannerHonorsThePlan(t *testing.T) {
	u, now := uuid.New(), time.Date(2026, 12, 1, 9, 0, 0, 0, time.UTC)
	store := newFakePlannerStore()
	store.settings[u] = application.Settings{Level: application.LevelAutonomous, MinScore: 60, DailyLimit: 50}
	for i := range 10 {
		store.candidates[u] = append(store.candidates[u], application.PlannerCandidate{JobID: int64(i + 1), Score: 90})
	}
	store.submits[u] = 3
	svc := application.NewService(store).WithClock(func() time.Time { return now }).WithPlanLimit(application.Limits{PerMonth: 3}.Fixed)
	if st, err := svc.PlanFor(t.Context(), u); err != nil || st.JobsPlanned != 0 {
		t.Fatalf("planned %d, %v; the free applications are used up", st.JobsPlanned, err)
	}
	if err := svc.CheckGuard(t.Context(), u, 1); err != nil {
		t.Fatalf("guard = %v; a job the user picks may wait for the next free place", err)
	}
	store.waiting = 3
	if err := svc.CheckGuard(t.Context(), u, 1); !errors.Is(err, application.ErrPlan) {
		t.Fatalf("guard = %v, want ErrPlan once a whole period waits", err)
	}
	end := now.Add(time.Hour)
	if err := svc.SetPlan(t.Context(), u, application.Plan{PerMonth: 5, Until: &end}); err != nil {
		t.Fatal(err)
	}
	if st, err := svc.PlanFor(t.Context(), u); err != nil || st.JobsPlanned != 2 {
		t.Fatalf("planned %d, %v; want the 2 that are left", st.JobsPlanned, err)
	}
	now = end
	if use, err := svc.Usage(t.Context(), u); err != nil || use.PerMonth != 3 {
		t.Fatalf("after the plan ended: %+v, %v", use, err)
	}
}

// Giving and withdrawing a consent is recorded, other changes of the settings are not.
func TestConsentsAreRecorded(t *testing.T) {
	u, now := uuid.New(), time.Now()
	var got []string
	svc := application.NewService(newFakePlannerStore()).WithOnConsent(func(_ context.Context, _ uuid.UUID, c application.Consent, given bool) error {
		got = append(got, fmt.Sprintf("%s %t", c, given))
		return nil
	})
	st := application.Settings{Level: application.LevelAutonomous, MinScore: 60, DailyLimit: 5, RunnerChoice: application.RunnerServer}
	for _, x := range [][2]*time.Time{{nil, nil}, {&now, nil}, {&now, &now}, {&now, &now}, {nil, &now}, {nil, nil}} {
		st.Mandate, st.Assist = x[0], x[1]
		if err := svc.SaveSettings(t.Context(), u, st); err != nil {
			t.Fatal(err)
		}
	}
	if want := []string{"mandate true", "assist true", "mandate false", "assist false"}; !slices.Equal(got, want) {
		t.Fatalf("recorded %q, want %q", got, want)
	}
}

// Technical stops are tried again after growing waits and then stay; a stop that waits for the user never is.
func TestRetries(t *testing.T) {
	u, now := uuid.New(), time.Date(2026, 12, 1, 9, 0, 0, 0, time.UTC)
	store := newFakePlannerStore()
	svc := application.NewService(store).WithClock(func() time.Time { return now })
	id, _, err := svc.Queue(t.Context(), u, 7)
	if err != nil {
		t.Fatal(err)
	}
	stop := func(reason string) application.App {
		t.Helper()
		if err := svc.Start(t.Context(), u, id, application.ActorRunner); err != nil {
			t.Fatal(err)
		}
		if _, err := svc.Fire(t.Context(), u, id, application.EvPark, application.ActorRunner, map[string]any{"reason": reason}); err != nil {
			t.Fatal(err)
		}
		a, _ := svc.Get(t.Context(), u, id)
		return a
	}
	for i, wait := range []time.Duration{5 * time.Minute, time.Hour, 6 * time.Hour} {
		a := stop(application.RunnerLost)
		if a.RetryAt == nil || a.RetryAt.Sub(now) != wait || a.Retries != i {
			t.Fatalf("stop %d: retry at %v after %d tries, want in %v", i, a.RetryAt, a.Retries, wait)
		}
		if n, err := svc.RetryDue(t.Context()); n != 0 || err != nil {
			t.Fatalf("retried %d too early, %v", n, err)
		}
		now = now.Add(wait)
		if n, err := svc.RetryDue(t.Context()); n != 1 || err != nil {
			t.Fatalf("retried %d, %v; want 1", n, err)
		}
	}
	if a := stop(application.RunnerLost); a.RetryAt != nil {
		t.Fatalf("a fourth try at %v", a.RetryAt)
	}
	if _, err := svc.Retry(t.Context(), u, id); err != nil { // the user's own try starts the count anew
		t.Fatal(err)
	}
	if a := stop("waiting for your answers; the browser was closed"); a.RetryAt != nil || a.Retries != 0 {
		t.Fatalf("waiting for answers: retry %v after %d", a.RetryAt, a.Retries)
	}
}

func (f *fakePlannerStore) NavCounts(context.Context, uuid.UUID) (application.NavCounts, error) {
	return f.nav, nil
}

func (f *fakePlannerStore) ParkReasons(context.Context, uuid.UUID) (map[uuid.UUID]string, error) {
	return nil, nil
}

func (f *fakePlannerStore) Outcomes(context.Context, uuid.UUID) ([]application.Outcome, error) {
	return nil, nil
}

func (f *fakePlannerStore) SubmitsPerDay(context.Context, uuid.UUID, time.Time) (map[time.Time]int, error) {
	return nil, nil
}

func (f *fakePlannerStore) Briefs(context.Context, uuid.UUID, []uuid.UUID) ([]application.Brief, error) {
	return nil, nil
}

func (f *fakePlannerStore) StatesByJob(context.Context, uuid.UUID, []int64) (map[int64]application.State, error) {
	return nil, nil
}

func (f *fakePlannerStore) AnswerUsage(context.Context, uuid.UUID) (map[string]int, error) {
	return nil, nil
}
