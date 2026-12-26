package pgstore_test

import (
	"context"
	"errors"
	"fmt"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/1xxn/getafjob/internal/application"
	"github.com/1xxn/getafjob/internal/platform/db"
)

func exec(t *testing.T, pool *pgxpool.Pool, sql string, args ...any) {
	t.Helper()
	if err := db.InSystemTx(t.Context(), pool, func(tx pgx.Tx) error {
		_, err := tx.Exec(t.Context(), sql, args...)
		return err
	}); err != nil {
		t.Fatal(err)
	}
}

func usage(t *testing.T, svc *application.Service, u uuid.UUID) application.Usage {
	t.Helper()
	use, err := svc.Usage(t.Context(), u)
	if err != nil {
		t.Fatal(err)
	}
	return use
}

// pick queues n jobs the user chose, each at another employer and site.
func pick(t *testing.T, pool *pgxpool.Pool, svc *application.Service, u uuid.UUID, n int) []uuid.UUID {
	t.Helper()
	out := make([]uuid.UUID, n)
	for i := range n {
		key := uuid.NewString()
		id, _, err := svc.Choose(t.Context(), u, jobAt(t, pool, "https://"+key+".example.org/1", "Firma "+key, key))
		if err != nil {
			t.Fatal(err)
		}
		out[i] = id
	}
	return out
}

// An account that was disabled, is being deleted or whose contract stopped gets no run, a run it has does not submit, and
// its home runner's key opens nothing. Allowed again, it goes on.
func TestStoppedAccountSendsNothing(t *testing.T) {
	for name, stop := range map[string]func(t *testing.T, pool *pgxpool.Pool, svc *application.Service, u uuid.UUID, on bool){
		"disabled": func(t *testing.T, pool *pgxpool.Pool, _ *application.Service, u uuid.UUID, on bool) {
			exec(t, pool, "UPDATE users SET disabled_at = CASE WHEN $2 THEN now() END WHERE id = $1", u, on)
		},
		"being deleted": func(t *testing.T, _ *pgxpool.Pool, svc *application.Service, u uuid.UUID, on bool) {
			if err := svc.Deleting(t.Context(), u, on); err != nil {
				t.Fatal(err)
			}
		},
		"contract": func(t *testing.T, _ *pgxpool.Pool, svc *application.Service, u uuid.UUID, on bool) {
			if err := svc.StopSending(t.Context(), u, on); err != nil {
				t.Fatal(err)
			}
		},
	} {
		t.Run(name, func(t *testing.T) {
			pool, st, svc, now := setup(t)
			ctx := t.Context()
			runs := application.NewRuns(svc, st)
			u := user(t, pool, "max@example.org")
			first := pick(t, pool, svc, u, 1)[0]
			l, ok, err := runs.Lease(ctx, "r1", nil)
			if err != nil || !ok || l.AppID != first {
				t.Fatalf("lease: %+v, %v, %v", l, ok, err)
			}
			if err := svc.SaveSettings(ctx, u, application.DefaultSettings); err != nil {
				t.Fatal(err)
			}
			_, key, err := pairing(t, svc, st, u)
			if err != nil {
				t.Fatal(err)
			}

			stop(t, pool, svc, u, true)
			if _, err := runs.Authorize(ctx, l.Token); !errors.Is(err, application.ErrNoRun) {
				t.Fatalf("the run of a stopped account goes on: %v", err)
			}
			exec(t, pool, "UPDATE applications SET state = 'submitting' WHERE id = $1", first)
			if _, err := runs.Authorize(ctx, l.Token); err != nil {
				t.Fatalf("a submit on its way could not be reported: %v", err)
			}
			exec(t, pool, "UPDATE applications SET state = 'running' WHERE id = $1", first)
			if err := runs.BeginSubmit(ctx, application.RunRef{RunID: l.RunID, AppID: l.AppID, UserID: u}); !errors.Is(err, application.ErrStopped) {
				t.Fatalf("submit of a stopped account: %v", err)
			}
			if app, err := svc.Get(ctx, u, first); err != nil || app.State != application.Parked || app.Attempted {
				t.Fatalf("after the refused submit: %+v, %v", app, err)
			}
			second := pick(t, pool, svc, u, 1)[0]
			*now = now.Add(time.Hour)
			if l, ok, err := runs.Lease(ctx, "r1", nil); ok || err != nil {
				t.Fatalf("a stopped account got a run: %+v, %v", l, err)
			}
			// The lease and the start are two steps: an account stopped in between does not start.
			if err := svc.Start(ctx, u, second, application.ActorRunner); !errors.Is(err, application.ErrStopped) {
				t.Fatalf("start of a stopped account: %v", err)
			}
			if _, err := application.NewDevices(svc, st).ByToken(ctx, key); !errors.Is(err, application.ErrNoDevice) {
				t.Fatal("the key of a stopped account still opens its runs")
			}
			if users, err := svc.PlanUsers(ctx, 0, 1); err != nil || len(users) != 0 {
				t.Fatalf("still planned for: %v, %v", users, err)
			}

			stop(t, pool, svc, u, false)
			if id, err := application.NewDevices(svc, st).ByToken(ctx, key); err != nil || id.UserID != u {
				t.Fatalf("key after it is allowed again: %v, %v", id, err)
			}
			if l, ok, err := runs.Lease(ctx, "r1", nil); err != nil || !ok || l.AppID != second {
				t.Fatalf("allowed again: %+v, %v, %v", l, ok, err)
			}
		})
	}
}

// Places are reserved when something is queued, given back when it stops for good, and used by a submit.
func TestPlacesOfAPlan(t *testing.T) {
	pool, st, svc, now := setup(t)
	svc.WithPlanLimit(application.Limits{PerMonth: 2}.Fixed)
	ctx := t.Context()
	runs := application.NewRuns(svc, st)
	u := user(t, pool, "max@example.org")
	want := func(when string, sent, held, waiting int) {
		t.Helper()
		if use := usage(t, svc, u); use.Sent != sent || use.Held != held || use.Waiting != waiting {
			t.Fatalf("%s: %+v, want %d sent, %d held, %d waiting", when, use, sent, held, waiting)
		}
	}
	apps := pick(t, pool, svc, u, 4)
	want("four picked, two places", 0, 2, 2)
	items, err := svc.QueueItems(ctx, u)
	if err != nil || len(items) != 4 || items[0].NoPlace || items[1].NoPlace || !items[2].NoPlace || !items[3].NoPlace {
		t.Fatalf("queue: %+v, %v", items, err)
	}
	if err := svc.CheckGuard(ctx, u, jobAt(t, pool, "https://more.example.org/1", "Mehr GmbH", "mehr|1")); !errors.Is(err, application.ErrPlan) {
		t.Fatalf("a third one may not wait beside a whole period: %v", err)
	}

	run := func() application.RunRef {
		t.Helper()
		*now = now.Add(application.HostGap + time.Second)
		l, ok, err := runs.Lease(ctx, "r1", nil)
		if err != nil || !ok {
			t.Fatalf("lease: %v, %v", ok, err)
		}
		return application.RunRef{RunID: l.RunID, AppID: l.AppID, UserID: u}
	}
	r1 := run()
	if err := svc.BeginSubmit(ctx, u, r1.AppID); err != nil {
		t.Fatal(err)
	}
	want("one being sent", 1, 1, 2)
	if err := runs.Bounced(ctx, r1, "a field is missing"); err != nil {
		t.Fatal(err)
	}
	want("the form refused it, the run goes on", 0, 2, 2)
	if err := svc.BeginSubmit(ctx, u, r1.AppID); err != nil {
		t.Fatal(err)
	}
	if err := runs.Submitted(ctx, r1, true, nil); err != nil {
		t.Fatal(err)
	}
	want("sent", 1, 1, 2)

	r2 := run()
	if err := runs.Park(ctx, r2, "run data: broken", ""); err != nil {
		t.Fatal(err)
	}
	want("a technical stop is tried again and keeps its place", 1, 1, 2)
	if n, err := svc.GivePlaces(ctx, u); err != nil || n != 0 {
		t.Fatalf("gave %d places, %v; none is free", n, err)
	}
	if err := svc.SkipJob(ctx, u, mustGet(t, svc, u, r2.AppID).JobID); err != nil {
		t.Fatal(err)
	}
	want("dropped by the user", 1, 0, 2)
	if _, ok, err := runs.Lease(ctx, "r1", nil); ok || err != nil {
		t.Fatalf("an application without a place started: %v, %v", ok, err)
	}
	if n, err := svc.GivePlaces(ctx, u); err != nil || n != 1 {
		t.Fatalf("gave %d places, %v; want one", n, err)
	}
	want("the next one got the place", 1, 1, 1)
	r3 := run()
	if r3.AppID != apps[2] {
		t.Fatal("not in the order of the user's picks")
	}
	if err := runs.Ask(ctx, r3, []application.Question{{Kind: application.QuestionField, Label: "Notice period"}}); err != nil {
		t.Fatal(err)
	}
	want("its run still waits", 1, 1, 1)
	if err := runs.Park(ctx, r3, "waiting for your answers; the browser was closed", ""); err != nil {
		t.Fatal(err)
	}
	want("an open question holds no place", 1, 0, 1)

	*now = now.Add(application.PlanWindow)
	if n, err := svc.GivePlaces(ctx, u); err != nil || n != 1 {
		t.Fatalf("next period: gave %d places, %v", n, err)
	}
	if r := run(); r.AppID != apps[3] {
		t.Fatal("what waited for the plan does not go on by itself")
	}
}

func mustGet(t *testing.T, svc *application.Service, u, id uuid.UUID) application.App {
	t.Helper()
	app, err := svc.Get(t.Context(), u, id)
	if err != nil {
		t.Fatal(err)
	}
	return app
}

// Applications that reach the submit at the same time never overdraw the plan, also when it shrank while they ran. The
// one too many waits for the next period.
func TestParallelSubmitsHonorThePlan(t *testing.T) {
	pool, _, svc, _ := setup(t)
	limit := application.Limits{PerMonth: 10}
	svc.WithPlanLimit(func(context.Context) (application.Limits, error) { return limit, nil })
	ctx := t.Context()
	u := user(t, pool, "max@example.org")
	apps := pick(t, pool, svc, u, 10)
	for _, id := range apps {
		if err := svc.Start(ctx, u, id, application.ActorRunner); err != nil {
			t.Fatal(err)
		}
	}
	limit.PerMonth = 3
	errs := make([]error, len(apps))
	var wg sync.WaitGroup
	for i, id := range apps {
		wg.Go(func() { errs[i] = svc.BeginSubmit(ctx, u, id) })
	}
	wg.Wait()
	sent := 0
	for _, err := range errs {
		switch {
		case err == nil:
			sent++
		case !errors.Is(err, application.ErrPlan):
			t.Fatal(err)
		}
	}
	if sent != 3 {
		t.Fatalf("%d submits, the plan allows 3", sent)
	}
}

// A run that finds the plan used up when it is about to send goes back to the queue and waits there.
func TestSubmitBeyondThePlanWaits(t *testing.T) {
	pool, st, svc, now := setup(t)
	limit := application.Limits{PerMonth: 1}
	svc.WithPlanLimit(func(context.Context) (application.Limits, error) { return limit, nil })
	ctx := t.Context()
	runs := application.NewRuns(svc, st)
	u := user(t, pool, "max@example.org")
	id := pick(t, pool, svc, u, 1)[0]
	l, ok, err := runs.Lease(ctx, "r1", nil)
	if err != nil || !ok {
		t.Fatalf("lease: %v, %v", ok, err)
	}
	other := pick(t, pool, svc, u, 1)[0]
	exec(t, pool, "INSERT INTO submit_attempts (application_id, user_id, started_at, outcome, finished_at) VALUES ($1, $2, $3, 'submitted', $3)", other, u, *now)
	if err := svc.SaveSettings(ctx, u, application.Settings{Level: application.LevelAutonomous, MinScore: 60, DailyLimit: 50}); err != nil {
		t.Fatal(err)
	}
	if err := runs.BeginSubmit(ctx, application.RunRef{RunID: l.RunID, AppID: id, UserID: u}); !errors.Is(err, application.ErrPlan) {
		t.Fatalf("submit beyond the plan: %v", err)
	}
	app := mustGet(t, svc, u, id)
	if app.State != application.Queued || app.PlaceAt != nil || app.Attempted {
		t.Fatalf("not waiting for the plan: %+v", app)
	}
	if _, err := runs.Authorize(ctx, l.Token); !errors.Is(err, application.ErrNoRun) {
		t.Fatalf("its run goes on: %v", err)
	}
}

// A job the user picks takes the place of one the autopilot only planned.
func TestPicksComeBeforePlannedOnes(t *testing.T) {
	pool, _, svc, _ := setup(t)
	svc.WithPlanLimit(application.Limits{PerMonth: 1}.Fixed)
	u := user(t, pool, "max@example.org")
	planned := queued(t, svc, u, jobAt(t, pool, "https://a.example.org/1", "Acme", "acme|1"))
	picked := pick(t, pool, svc, u, 1)[0]
	if mustGet(t, svc, u, planned).PlaceAt != nil || mustGet(t, svc, u, picked).PlaceAt == nil {
		t.Fatal("the planned one kept the place")
	}
	if use := usage(t, svc, u); use.Held != 1 || use.Waiting != 1 {
		t.Fatalf("usage: %+v", use)
	}
}

// The first month may have another number; after it the count starts anew with the usual one.
func TestFirstMonth(t *testing.T) {
	pool, _, svc, now := setup(t)
	svc.WithPlanLimit(application.Limits{PerMonth: 2, FirstMonth: 4}.Fixed)
	u := user(t, pool, "max@example.org")
	exec(t, pool, "UPDATE users SET created_at = $2 WHERE id = $1", u, *now)
	*now = now.Add(20 * 24 * time.Hour)
	for i, id := range pick(t, pool, svc, u, 5) {
		if has := mustGet(t, svc, u, id).PlaceAt != nil; has != (i < 4) {
			t.Fatalf("application %d has a place: %v", i+1, has)
		}
		if i < 4 {
			exec(t, pool, fmt.Sprintf("INSERT INTO submit_attempts (application_id, user_id, started_at, outcome) VALUES ('%s', $1, $2, 'submitted')", id), u, *now)
			exec(t, pool, "UPDATE applications SET state = 'submitted', place_at = NULL WHERE id = $1", id)
		}
	}
	use := usage(t, svc, u)
	if end := now.Add(10 * 24 * time.Hour); use.PerMonth != 4 || use.Sent != 4 || use.FreeAt == nil || !use.FreeAt.Equal(end) {
		t.Fatalf("first month: %+v, free at %v, want %v", use, use.FreeAt, end)
	}
	*now = now.Add(10 * 24 * time.Hour)
	if use := usage(t, svc, u); use.PerMonth != 2 || use.Sent != 0 {
		t.Fatalf("second month: %+v", use)
	}
}

// Deleting an account and coming back does not give the free applications a second time.
func TestReturnedAccountKeepsWhatItSent(t *testing.T) {
	pool, _, svc, now := setup(t)
	svc.WithPlanLimit(application.Limits{PerMonth: 5, FirstMonth: 10}.Fixed)
	u := user(t, pool, "back@example.org")
	exec(t, pool, "UPDATE users SET created_at = $2 WHERE id = $1", u, *now)
	if got := usage(t, svc, u); got.PerMonth != 10 || got.Sent != 0 {
		t.Fatalf("new account: %+v", got)
	}
	exec(t, pool, "INSERT INTO returned_users (user_id, since, sent, until) VALUES ($1, $2, 4, $3)", u, now.AddDate(0, 0, -40), now.AddDate(0, 0, 10))
	if got := usage(t, svc, u); got.PerMonth != 5 || got.Sent != 4 {
		t.Errorf("back again: %+v", got)
	}
	exec(t, pool, "UPDATE returned_users SET until = $1", now.Add(-time.Hour))
	if got := usage(t, svc, u); got.PerMonth != 5 || got.Sent != 0 {
		t.Errorf("after the month: %+v", got)
	}
}

// Taking back "not this job" works also where the guard would refuse another application, and plans nothing by itself.
func TestUnskipBringsTheJobBack(t *testing.T) {
	pool, _, svc, _ := setup(t)
	u := user(t, pool, "undo@example.org")
	id := pick(t, pool, svc, u, 1)[0]
	job := mustGet(t, svc, u, id).JobID
	for _, want := range []struct {
		plan bool
		st   application.State
	}{{false, application.Matched}, {true, application.Queued}} {
		if err := svc.SkipJob(t.Context(), u, job); err != nil {
			t.Fatal(err)
		}
		if err := svc.Unskip(t.Context(), u, job, want.plan); err != nil {
			t.Fatal(err)
		}
		if got := mustGet(t, svc, u, id).State; got != want.st {
			t.Errorf("plan %v: %s, want %s", want.plan, got, want.st)
		}
	}
}
