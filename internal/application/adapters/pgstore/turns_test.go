package pgstore_test

import (
	"fmt"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/1xxn/getafjob/internal/application"
)

// One user clicks on 50 jobs, 19 others have one planned application each. Three runners at 45 seconds a run: the picks
// come first, but only one at a time, and nobody waits for them all.
func TestFiftyPicksHoldNobodyUp(t *testing.T) {
	pool, st, svc, now := setup(t)
	runs := application.NewRuns(svc, st)
	busy := user(t, pool, "busy@example.org")
	pick(t, pool, svc, busy, 50)
	var others []uuid.UUID
	for i := range 19 {
		u := user(t, pool, fmt.Sprintf("user%d@example.org", i))
		others = append(others, u)
	}
	autopilot(t, svc, others...)
	for i, u := range others {
		key := fmt.Sprintf("plan|%d", i)
		queued(t, svc, u, jobAt(t, pool, fmt.Sprintf("https://site%d.example.net/1", i), key, key))
	}
	const work = 45 * time.Second
	var slots [3]*application.Lease
	begin, served, picks, lastOther := *now, map[uuid.UUID]bool{}, 0, time.Duration(0)
	for len(served) < 19 {
		if now.Sub(begin) > time.Hour {
			t.Fatalf("only %d of 19 users served in an hour", len(served))
		}
		for i := range slots {
			if slots[i] != nil {
				if err := runs.Park(t.Context(), application.RunRef{RunID: slots[i].RunID, AppID: slots[i].AppID, UserID: slots[i].UserID}, "external: done", ""); err != nil {
					t.Fatal(err)
				}
				slots[i] = nil
			}
		}
		of := 0
		for i := range slots {
			l, ok, err := runs.Lease(t.Context(), "r1", application.RunnerServer, nil)
			if err != nil {
				t.Fatal(err)
			}
			if !ok {
				break
			}
			slots[i] = &l
			if l.UserID == busy {
				of++
				picks++
				continue
			}
			served[l.UserID] = true
			lastOther = now.Sub(begin)
		}
		if of > 1 {
			t.Fatalf("%d runs of the busy user at a time", of)
		}
		if now.Equal(begin) && of != 1 {
			t.Fatal("the first pick did not go first")
		}
		*now = now.Add(work)
	}
	// 19 applications on two free slots take 10 rounds; the picks beyond the hourly ones only take their turn.
	if lastOther > 10*work || picks < application.ExpressLimit {
		t.Fatalf("the last of the others started after %v, %d picks meanwhile", lastOther, picks)
	}
	t.Logf("last of the 19 others started after %v, %d picks meanwhile", lastOther, picks)
}

// Twenty employers on one system share its limits, whatever their address; a run on a user's own computer does not count.
func TestSystemLimits(t *testing.T) {
	pool, st, svc, now := setup(t)
	runs := application.NewRuns(svc, st)
	sys := application.Systems[0]
	hosts := []string{"boards.greenhouse.io", "job-boards.eu.greenhouse.io", "careers.example.org"}
	var last uuid.UUID
	for i := range 20 {
		last = user(t, pool, fmt.Sprintf("user%d@example.org", i))
		autopilot(t, svc, last)
		job := jobAt(t, pool, "https://"+hosts[i%3]+"/firma/"+fmt.Sprint(i), fmt.Sprint("Firma ", i), fmt.Sprint("firma|", i))
		exec(t, pool, "UPDATE jobs SET source = 'greenhouse:firma' WHERE id = $1", job)
		queued(t, svc, last, job)
	}
	if err := svc.SaveSettings(t.Context(), last, application.Settings{Level: application.LevelAutonomous, MinScore: 60, DailyLimit: 5,
		RunnerChoice: application.RunnerHomeRunner}); err != nil {
		t.Fatal(err)
	}
	lease := func(choice application.RunnerChoice) bool {
		t.Helper()
		_, ok, err := runs.Lease(t.Context(), "r1", choice, nil)
		if err != nil {
			t.Fatal(err)
		}
		return ok
	}
	if !lease(application.RunnerServer) || lease(application.RunnerServer) {
		t.Fatal("two starts at once on one system")
	}
	if !lease(application.RunnerHomeRunner) {
		t.Fatal("a run from the user's own address waited for the server's")
	}
	started := 1
	for range 10 {
		*now = now.Add(sys.Gap)
		if lease(application.RunnerServer) {
			started++
		}
	}
	if started != sys.Parallel {
		t.Fatalf("%d runs at a time on one system, want %d", started, sys.Parallel)
	}
}

// After an update what the autopilot planned waits until its job is rated with the new rules, and nothing new is chosen by
// an old rating. What the user picked goes.
func TestOldRatingsStartNothing(t *testing.T) {
	pool, st, svc, _ := setup(t)
	svc.WithRules(7)
	runs := application.NewRuns(svc, st)
	u := user(t, pool, "max@example.org")
	autopilot(t, svc, u)
	rated := func(key string, rules int) int64 {
		id := jobAt(t, pool, "https://"+key+".example.org/1", "Firma "+key, key)
		exec(t, pool, `INSERT INTO matches (user_id, job_id, score, decision, reasons, rules, computed_at)
			VALUES ($1, $2, 90, 'match', '[{"code": "title.exact"}]', $3, now())`, u, id, rules)
		return id
	}
	planned, picked := rated("planned", 6), rated("picked", 6)
	rated("candidate", 6)
	queued(t, svc, u, planned)
	if _, _, err := svc.Choose(t.Context(), u, picked); err != nil {
		t.Fatal(err)
	}
	lease := func() int64 {
		t.Helper()
		l, _, err := runs.Lease(t.Context(), "r1", application.RunnerServer, nil)
		if err != nil {
			t.Fatal(err)
		}
		return l.JobID
	}
	if got := lease(); got != picked {
		t.Fatalf("leased job %d, want the one the user picked, %d", got, picked)
	}
	if got := lease(); got != 0 {
		t.Fatalf("job %d started on an old rating", got)
	}
	choice := application.Choice{MinScore: 60, StrongScore: 80, Rules: 7}
	if list, err := st.PlannerCandidates(t.Context(), u, choice); err != nil || len(list) != 0 {
		t.Fatalf("chosen by old ratings: %+v, %v", list, err)
	}
	exec(t, pool, "UPDATE matches SET rules = 7 WHERE user_id = $1", u)
	if list, err := st.PlannerCandidates(t.Context(), u, choice); err != nil || len(list) != 1 {
		t.Fatalf("after the new rating: %+v, %v", list, err)
	}
	if got := lease(); got != planned {
		t.Fatalf("after the new rating job %d started, want %d", got, planned)
	}
}
