package pgstore_test

import (
	"context"
	"errors"
	"slices"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/1xxn/getafjob/internal/application"
	"github.com/1xxn/getafjob/internal/platform/db"
)

func TestPgstorePlannerAndPacing(t *testing.T) {
	ctx := context.Background()
	pool, st, svc, now := setup(t)

	u1 := user(t, pool, "planner1@example.org")
	u2 := user(t, pool, "planner2@example.org")
	u3 := user(t, pool, "planner3@example.org")

	// u1: checks every application, limit 5 -> eligible for PlanUsers
	if err := svc.SaveSettings(ctx, u1, application.Settings{Level: application.LevelApprove, MinScore: 80, DailyLimit: 5}); err != nil {
		t.Fatalf("SaveSettings(u1): %v", err)
	}
	// u2: suggest level -> not eligible
	if err := svc.SaveSettings(ctx, u2, application.Settings{
		Level:      application.LevelSuggest,
		MinScore:   80,
		DailyLimit: 5,
	}); err != nil {
		t.Fatalf("SaveSettings(u2): %v", err)
	}

	// u3: daily_limit = 0 -> not eligible
	if err := svc.SaveSettings(ctx, u3, application.Settings{
		Level:      application.LevelAutonomous,
		MinScore:   80,
		DailyLimit: 0,
	}); err != nil {
		t.Fatalf("SaveSettings(u3): %v", err)
	}

	// 1. PlanUsers
	users, err := st.PlanUsers(ctx, 0, 1)
	if err != nil {
		t.Fatalf("PlanUsers() err = %v", err)
	}
	hasU1, hasU2, hasU3 := false, false, false
	for _, id := range users {
		if id == u1 {
			hasU1 = true
		}
		if id == u2 {
			hasU2 = true
		}
		if id == u3 {
			hasU3 = true
		}
	}
	if !hasU1 {
		t.Errorf("PlanUsers missing u1 (approve, limit 5)")
	}
	if hasU2 {
		t.Errorf("PlanUsers should not include u2 (suggest)")
	}
	if hasU3 {
		t.Errorf("PlanUsers should not include u3 (daily_limit 0)")
	}

	// 2. ActiveApplicationsCount
	j1 := jobAt(t, pool, "https://boards.greenhouse.io/corp/1", "Corp", "corp|1")
	j2 := jobAt(t, pool, "https://boards.greenhouse.io/corp/2", "Corp", "corp|2")
	j3 := jobAt(t, pool, "https://boards.greenhouse.io/corp/3", "Corp", "corp|3")

	app1 := queued(t, svc, u1, j1)
	queued(t, svc, u1, j2)
	_ = j3

	count, err := st.ActiveApplicationsCount(ctx, u1)
	if err != nil {
		t.Fatalf("ActiveApplicationsCount() err = %v", err)
	}
	if count != 2 {
		t.Errorf("ActiveApplicationsCount = %d, want 2", count)
	}

	// 4. PlannerCandidates
	// Insert match rows for u1
	if err := db.InSystemTx(ctx, pool, func(tx pgx.Tx) error {
		_, err := tx.Exec(ctx, `
			INSERT INTO matches (user_id, job_id, score, decision, rules, computed_at)
			VALUES ($1, $2, 95, 'match', 0, $4),
			       ($1, $3, 70, 'match', 0, $4)
		`, u1, j3, j2, *now)
		return err
	}); err != nil {
		t.Fatalf("insert matches: %v", err)
	}

	// j2 already has an application in queued, so only j3 should be returned as candidate
	cands, err := st.PlannerCandidates(ctx, u1, application.Choice{MinScore: 80, StrongScore: 80})
	if err != nil {
		t.Fatalf("PlannerCandidates() err = %v", err)
	}
	if len(cands) != 1 || cands[0].JobID != j3 || cands[0].Score != 95 {
		t.Errorf("PlannerCandidates() = %+v, want only j3 (score 95)", cands)
	}
	// The reach counts the same jobs without the limit: j3 at 60 or 95, nothing above 95 (#618).
	for minScore, want := range map[int]int{60: 1, 95: 1, 96: 0} {
		if n, err := st.PlannerReach(ctx, u1, minScore); err != nil || n != want {
			t.Errorf("PlannerReach(%d) = %d, %v, want %d", minScore, n, err, want)
		}
	}
	if _, err := st.PlannerReach(ctx, u1, 101); !errors.Is(err, application.ErrInvalidSettings) {
		t.Errorf("PlannerReach(101) err = %v", err)
	}

	// 5. LeaseCandidate enforces daily quota
	runs := application.NewRuns(svc, st)
	// u1 currently has 2 queued applications (j1, j2) and 0 submits
	// Lease j1
	l1, ok, err := runs.Lease(ctx, "r1", application.RunnerServer, nil)
	if err != nil || !ok || l1.AppID != app1 {
		t.Fatalf("Lease(r1) = %+v, ok=%v, err=%v", l1, ok, err)
	}
	ref1, err := runs.Authorize(ctx, l1.Token)
	if err != nil {
		t.Fatalf("Authorize(l1): %v", err)
	}
	if err := runs.Park(ctx, ref1, "done", ""); err != nil {
		t.Fatalf("Park(l1): %v", err)
	}

	// Fake submit attempt so u1 has a submit recorded
	if err := db.InSystemTx(ctx, pool, func(tx pgx.Tx) error {
		_, err := tx.Exec(ctx, `INSERT INTO submit_attempts (application_id, user_id, started_at, outcome) VALUES ($1, $2, $3, 'submitted')`, app1, u1, *now)
		return err
	}); err != nil {
		t.Fatalf("insert submit_attempt: %v", err)
	}

	submits, err := st.SubmitsSince(ctx, u1, now.Add(-24*time.Hour))
	if err != nil || submits != 1 {
		t.Fatalf("SubmitsSince() = %d, err = %v, want 1", submits, err)
	}

	// If we set daily_limit = 1, then with 1 submit, the user's daily quota is exhausted!
	if err := svc.SaveSettings(ctx, u1, application.Settings{
		Level:      application.LevelApprove,
		MinScore:   80,
		DailyLimit: 1,
	}); err != nil {
		t.Fatalf("SaveSettings: %v", err)
	}

	// Move now past HostGap so host is not busy
	*now = now.Add(application.HostGap + time.Minute)

	// Lease should now find nothing because u1's daily quota of 1 is reached!
	if _, ok, err := runs.Lease(ctx, "r2", application.RunnerServer, nil); ok || err != nil {
		t.Fatalf("Lease when quota is exhausted: ok = %v, err = %v, want ok=false", ok, err)
	}

	// If we raise daily_limit to 5, quota is free again, and lease succeeds!
	if err := svc.SaveSettings(ctx, u1, application.Settings{
		Level:      application.LevelApprove,
		MinScore:   80,
		DailyLimit: 5,
	}); err != nil {
		t.Fatalf("SaveSettings: %v", err)
	}

	if l2, ok, err := runs.Lease(ctx, "r2", application.RunnerServer, nil); !ok || err != nil {
		t.Fatalf("Lease with daily_limit=5: ok=%v, err=%v", ok, err)
	} else if l2.JobID != j2 {
		t.Errorf("Lease got job %d, want j2 (%d)", l2.JobID, j2)
	}
}

// The autopilot picks only jobs a run can finish: no job boards without a form, no LinkedIn without Easy Apply. A job
// that reads like the profile under another title is for the user to pick. Of
// equally good ones the newest goes first, and one company gets no more than it may get in the window.
func TestPlannerPicksJobsWithAForm(t *testing.T) {
	pool, st, svc, now := setup(t)
	ctx := t.Context()
	u := user(t, pool, "max@example.org")
	autopilot(t, svc, u)
	add := func(url, company string, age time.Duration) int64 {
		t.Helper()
		id := jobAt(t, pool, url, company, url)
		if err := db.InSystemTx(t.Context(), pool, func(tx pgx.Tx) error {
			if _, err := tx.Exec(t.Context(), "UPDATE jobs SET first_seen = $2 WHERE id = $1", id, now.Add(-age)); err != nil {
				return err
			}
			_, err := tx.Exec(t.Context(), `INSERT INTO matches (user_id, job_id, score, decision, rules, computed_at)
				VALUES ($1, $2, 90, 'match', 0, $3)`, u, id, *now)
			return err
		}); err != nil {
			t.Fatal(err)
		}
		return id
	}
	older := add("https://jobs.example.org/1", "Acme", 48*time.Hour)
	newer := add("https://jobs.example.org/2", "Muster", time.Hour)
	add("https://www.stepstone.de/stellenangebote--3", "Beispiel", time.Hour)
	add("https://de.linkedin.com/jobs/view/4", "Probe", time.Hour)
	other := add("https://jobs.example.org/8", "Fremd", time.Hour)
	if err := db.InSystemTx(ctx, pool, func(tx pgx.Tx) error {
		_, err := tx.Exec(ctx, `UPDATE matches SET reasons = '[{"code": "similarity.high", "points": 40}, {"code": "title.none", "points": 0}]' WHERE job_id = $1`, other)
		return err
	}); err != nil {
		t.Fatal(err)
	}
	cands, err := st.PlannerCandidates(ctx, u, application.Choice{MinScore: 60, StrongScore: 80})
	if err != nil || len(cands) != 2 || cands[0].JobID != newer || cands[1].JobID != older {
		t.Fatalf("candidates = %+v, %v; want the newer, then the older form", cands, err)
	}
	if n, err := st.PlannerReach(ctx, u, 60); err != nil || n != 2 {
		t.Fatalf("reach = %d, %v", n, err)
	}
	for _, url := range []string{"5", "6", "7"} {
		add("https://jobs.example.org/"+url, "Acme", 24*time.Hour)
	}
	if _, err := svc.PlanFor(ctx, u); err != nil {
		t.Fatal(err)
	}
	items, err := svc.QueueItems(ctx, u)
	if err != nil {
		t.Fatal(err)
	}
	acme := 0
	for _, it := range items {
		if it.Company == "Acme" {
			acme++
		}
	}
	if acme != application.CompanyLimit || len(items) != application.CompanyLimit+1 {
		t.Fatalf("%d queued, %d at Acme; want %d there", len(items), acme, application.CompanyLimit)
	}
}

// The autopilot takes what it can fill in alone first, then forms nobody has read, then strong fits with a question.
// Misfits and forms behind a bot check are never chosen, a job that needs an account only when that is allowed.
func TestPlannerOrder(t *testing.T) {
	pool, st, _, now := setup(t)
	ctx := t.Context()
	u := user(t, pool, "order@example.org")
	names := map[int64]string{}
	add := func(name string, score int, form, misfit string, open int) {
		t.Helper()
		id := jobAt(t, pool, "https://jobs.example.org/"+name, name, name) //nolint:contextcheck // it takes the test's
		names[id] = name
		if err := db.InSystemTx(ctx, pool, func(tx pgx.Tx) error {
			if _, err := tx.Exec(ctx, `INSERT INTO matches (user_id, job_id, score, decision, rules, computed_at) VALUES ($1, $2, $3, 'match', 0, $4)`, u, id, score, *now); err != nil {
				return err
			}
			if form == "" {
				return nil
			}
			if _, err := tx.Exec(ctx, `INSERT INTO job_forms (job_id, state, hash, content_hash, read_at, next_read) VALUES ($1, $2, 'h', '', $3, $3)`, id, form, *now); err != nil {
				return err
			}
			if open < 0 {
				return nil
			}
			_, err := tx.Exec(ctx, `INSERT INTO form_checks (user_id, job_id, form_hash, basis, misfit, open_count, checked_at) VALUES ($1, $2, 'h', 'b', $3, $4, $5)`, u, id, misfit, open, *now)
			return err
		}); err != nil {
			t.Fatal(err)
		}
	}
	add("unread", 95, "", "", -1)
	add("unchecked", 85, "read", "", -1)
	add("asks", 97, "read", "", 2)
	add("asks-weak", 70, "read", "", 1)
	add("misfit", 99, "read", "country", 0)
	add("wall", 99, "blocked", "", -1)
	add("account", 92, "account", "", -1)
	add("ready-weak", 61, "read", "", 0)
	add("ready", 90, "read", "", 0)
	for accounts, want := range map[bool][]string{
		false: {"ready", "ready-weak", "unread", "unchecked", "asks"},
		true:  {"ready", "ready-weak", "unread", "account", "unchecked", "asks"},
	} {
		cands, err := st.PlannerCandidates(ctx, u, application.Choice{MinScore: 60, StrongScore: 80, Accounts: accounts})
		if err != nil {
			t.Fatal(err)
		}
		var got []string
		for _, c := range cands {
			got = append(got, names[c.JobID])
		}
		if !slices.Equal(got, want) {
			t.Errorf("accounts %v: %v, want %v", accounts, got, want)
		}
	}
	if n, err := st.PlannerReach(ctx, u, 60); err != nil || n != 7 {
		t.Errorf("reach = %d, %v; want all but the misfit and the wall", n, err)
	}
}

// What was planned is looked at again until it starts: a job that is not for the user any more goes, one the user marked
// stays marked, and an open question that was known before changes nothing.
func TestPlannedIsPutBack(t *testing.T) {
	pool, _, svc, now := setup(t)
	ctx := t.Context()
	u := user(t, pool, "putback@example.org")
	autopilot(t, svc, u)
	svc.WithPace(application.Pace{Notice: time.Hour, From: 0, To: 24, Zone: time.UTC})
	exec := func(sql string, args ...any) {
		t.Helper()
		if err := db.InSystemTx(ctx, pool, func(tx pgx.Tx) error { _, err := tx.Exec(ctx, sql, args...); return err }); err != nil {
			t.Fatal(err)
		}
	}
	add := func(name string) int64 {
		id := jobAt(t, pool, "https://"+name+".example.org/1", name, name)
		exec(`INSERT INTO matches (user_id, job_id, score, decision, rules, computed_at) VALUES ($1, $2, 90, 'match', 0, $3)`, u, id, *now)
		return id
	}
	check := func(id int64, misfit string, open int) {
		t.Helper()
		exec(`INSERT INTO job_forms (job_id, state, hash, content_hash, read_at, next_read) VALUES ($1, 'read', 'h', '', $2, $2) ON CONFLICT DO NOTHING`, id, *now)
		exec(`INSERT INTO form_checks (user_id, job_id, form_hash, basis, misfit, open_count, checked_at) VALUES ($1, $2, 'h', 'b', $3, $4, $5)
			ON CONFLICT (user_id, job_id) DO UPDATE SET misfit = EXCLUDED.misfit, open_count = EXCLUDED.open_count, checked_at = EXCLUDED.checked_at`, u, id, misfit, open, *now)
	}
	planned := func() (ids []int64) {
		t.Helper()
		if _, err := svc.PlanFor(ctx, u); err != nil {
			t.Fatal(err)
		}
		items, err := svc.QueueItems(ctx, u)
		if err != nil {
			t.Fatal(err)
		}
		for _, x := range items {
			ids = append(ids, x.JobID)
		}
		slices.Sort(ids)
		return ids
	}
	misfit, excluded, marked := add("misfit"), add("excluded"), add("marked")
	if _, err := svc.Bookmark(ctx, u, marked); err != nil {
		t.Fatal(err)
	}
	*now = now.Add(time.Hour)
	if got := planned(); !slices.Equal(got, []int64{misfit, excluded, marked}) {
		t.Fatalf("planned %v", got)
	}
	*now = now.Add(time.Minute)
	check(misfit, "country", 0)
	check(marked, "student", 0)
	exec(`UPDATE matches SET decision = 'skip' WHERE job_id = $1`, excluded)
	asks := add("asks")
	check(asks, "", 1)
	if got := planned(); !slices.Equal(got, []int64{asks}) {
		t.Fatalf("planned %v, want only %d", got, asks)
	}
	if st, err := svc.StatesByJob(ctx, u, []int64{misfit, excluded, marked}); err != nil || len(st) != 1 || st[marked] != application.Matched {
		t.Errorf("left %v, %v; want only the marked one", st, err)
	}
	items, err := svc.QueueItems(ctx, u)
	if err != nil {
		t.Fatal(err)
	}
	*now = now.Add(time.Minute)
	planned()
	if again, err := svc.QueueItems(ctx, u); err != nil || len(again) != 1 || again[0].ID != items[0].ID {
		t.Errorf("a known question put it back: %+v, %v", again, err)
	}
	// A question that came up later lets another job go first.
	next := add("ready")
	check(next, "", 0)
	check(asks, "", 2)
	if got := planned(); !slices.Equal(got, []int64{next}) {
		t.Errorf("planned %v, want %d instead of the one with new questions", got, next)
	}
}

// A planned application waits for its time; one the user starts does not.
func TestPlannedStart(t *testing.T) {
	pool, st, svc, now := setup(t)
	ctx := t.Context()
	u := user(t, pool, "start@example.org")
	autopilot(t, svc, u)
	svc.WithPace(application.Pace{Notice: time.Hour, From: 0, To: 24, Zone: time.UTC})
	for _, name := range []string{"one", "two", "three", "four"} {
		id := jobAt(t, pool, "https://"+name+".example.org/1", name, name)
		if err := db.InSystemTx(ctx, pool, func(tx pgx.Tx) error {
			_, err := tx.Exec(ctx, `INSERT INTO matches (user_id, job_id, score, decision, rules, computed_at) VALUES ($1, $2, 90, 'match', 0, $3)`, u, id, *now)
			return err
		}); err != nil {
			t.Fatal(err)
		}
	}
	if s, err := svc.PlanFor(ctx, u); err != nil || s.JobsPlanned != application.FirstWithNotice {
		t.Fatalf("planned %+v, %v", s, err)
	}
	items, err := svc.QueueItems(ctx, u)
	if err != nil || len(items) != 3 || items[0].StartAt == nil || items[0].StartAt.Before(now.Add(time.Hour)) || !items[1].StartAt.After(*items[0].StartAt) {
		t.Fatalf("queue = %+v, %v", items, err)
	}
	if p, err := st.PlannerPace(ctx, u); err != nil || p.Planned != 3 || p.Sent != 0 || !p.Last.Equal(*items[2].StartAt) {
		t.Errorf("pace = %+v, %v", p, err)
	}
	runs := application.NewRuns(svc, st)
	if _, ok, err := runs.Lease(ctx, "r1", application.RunnerServer, nil); ok || err != nil {
		t.Fatalf("leased %v, %v before its time", ok, err)
	}
	// Moving the second up gives it the first one's time.
	if ok, err := svc.MoveQueued(ctx, u, items[1].ID, true); err != nil || !ok {
		t.Fatal(ok, err)
	}
	*now = items[0].StartAt.Add(time.Second)
	if l, ok, err := runs.Lease(ctx, "r1", application.RunnerServer, nil); !ok || err != nil || l.AppID != items[1].ID {
		t.Fatalf("leased %+v, %v, %v; want the one moved up", l, ok, err)
	}
}
