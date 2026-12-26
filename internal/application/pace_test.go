package application_test

import (
	"slices"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/1xxn/getafjob/internal/application"
)

// paced plans once for a user at a time of day and returns when the jobs start.
func paced(t *testing.T, at time.Time, limit int, before application.PaceState, nav application.NavCounts, cands ...application.PlannerCandidate) map[int64]*time.Time {
	t.Helper()
	u := uuid.New()
	st := newFakePlannerStore()
	st.settings[u] = application.Settings{Level: application.LevelAutonomous, MinScore: 60, DailyLimit: limit}
	st.pace, st.nav, st.candidates[u] = before, nav, cands
	st.active[u] = before.Planned
	pace := application.DefaultPace
	pace.Zone = time.FixedZone("CET", 3600)
	if _, err := application.NewService(st).WithClock(func() time.Time { return at }).WithPace(pace).PlanFor(t.Context(), u); err != nil {
		t.Fatal(err)
	}
	return st.starts
}

func ready(ids ...int64) (out []application.PlannerCandidate) {
	for _, id := range ids {
		out = append(out, application.PlannerCandidate{JobID: id, Score: 90, Standing: application.StandingReady})
	}
	return out
}

func TestPace(t *testing.T) {
	ten := time.Date(2026, 12, 28, 9, 0, 0, 0, time.UTC) // 10:00 where the user is
	// 13 hours for 10 applications: 78 minutes apart. The first three with an hour of notice, no more planned at a time.
	got := paced(t, ten, 10, application.PaceState{}, application.NavCounts{}, ready(1, 2, 3, 4)...)
	for id, want := range map[int64]time.Duration{1: 60 * time.Minute, 2: 138 * time.Minute, 3: 216 * time.Minute} {
		if got[id] == nil || got[id].Sub(ten) != want {
			t.Errorf("job %d starts at %v, want after %v", id, got[id], want)
		}
	}
	if len(got) != application.FirstWithNotice {
		t.Errorf("%d planned", len(got))
	}
	// Later ones start at once when the last one was long ago.
	got = paced(t, ten, 10, application.PaceState{Sent: 3, Last: ten.Add(-3 * time.Hour)}, application.NavCounts{}, ready(1, 2)...)
	if at, ok := got[1]; !ok || at != nil || got[2] == nil || got[2].Sub(ten) != 78*time.Minute {
		t.Errorf("starts = %v", got)
	}
	// Nothing starts at night.
	night := time.Date(2026, 12, 28, 22, 30, 0, 0, time.UTC)
	got = paced(t, night, 10, application.PaceState{Sent: 9}, application.NavCounts{}, ready(1)...)
	if want := time.Date(2026, 12, 29, 7, 0, 0, 0, time.UTC); got[1] == nil || got[1].Before(want) || got[1].Sub(want) > 78*time.Minute {
		t.Errorf("at night: %v, want %v", got[1], want)
	}
	early := time.Date(2026, 12, 28, 3, 0, 0, 0, time.UTC)
	got = paced(t, early, 10, application.PaceState{Sent: 9}, application.NavCounts{}, ready(1)...)
	if want := time.Date(2026, 12, 28, 7, 0, 0, 0, time.UTC); got[1] == nil || got[1].Before(want) || got[1].Sub(want) > 78*time.Minute {
		t.Errorf("early: %v, want %v", got[1], want)
	}
	// Not everybody starts on the hour.
	quarters := map[int]int{}
	for range 400 {
		got = paced(t, early, 10, application.PaceState{Sent: 9}, application.NavCounts{}, ready(1)...)
		quarters[int(got[1].Sub(time.Date(2026, 12, 28, 7, 0, 0, 0, time.UTC))*4/(78*time.Minute))]++
	}
	for q := range 4 {
		if quarters[q] < 50 {
			t.Errorf("starts per quarter of the first gap: %v", quarters)
		}
	}
	// A high limit plans enough to last until the next look.
	if got = paced(t, ten, 400, application.PaceState{Sent: 9}, application.NavCounts{}, ready(1, 2, 3, 4, 5, 6, 7, 8, 9)...); len(got) < 7 {
		t.Errorf("%d planned at 400 a day", len(got))
	}
}

// A question nobody answers holds nothing up: ready jobs go on, a job with an open question comes only when there is
// nothing else, one at a time.
func TestQuestionsBlockNothing(t *testing.T) {
	at := time.Date(2026, 12, 28, 9, 0, 0, 0, time.UTC)
	asks := func(id int64) application.PlannerCandidate {
		return application.PlannerCandidate{JobID: id, Score: 95, Standing: application.StandingWaiting}
	}
	unknown := application.PlannerCandidate{JobID: 7, Score: 90, Standing: "unknown"}
	old := application.PaceState{Sent: 9}
	planned := func(nav application.NavCounts, before application.PaceState, cands ...application.PlannerCandidate) (ids []int64) {
		for id := range paced(t, at, 10, before, nav, cands...) {
			ids = append(ids, id)
		}
		slices.Sort(ids)
		return ids
	}
	pile := application.NavCounts{NeedsInput: application.WaitingLimit}
	for name, tt := range map[string]struct{ got, want []int64 }{
		"ready goes on beside a pile":       {planned(pile, old, append(ready(1), unknown)...), []int64{1}},
		"ready first, no question":          {planned(application.NavCounts{}, old, append(ready(1), asks(2))...), []int64{1}},
		"one question when nothing else":    {planned(application.NavCounts{}, old, asks(2), asks(3)), []int64{2}},
		"no question while others wait":     {planned(application.NavCounts{NeedsInput: application.AskingLimit}, old, asks(2)), nil},
		"no question while one is planned":  {planned(application.NavCounts{}, application.PaceState{Sent: 9, Planned: 1}, asks(2)), nil},
		"nothing when approvals are a pile": {planned(application.NavCounts{Approvals: application.WaitingLimit}, old, ready(1)...), nil},
	} {
		if !slices.Equal(tt.got, tt.want) {
			t.Errorf("%s: %v, want %v", name, tt.got, tt.want)
		}
	}
}
