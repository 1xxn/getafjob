package pgstore_test

import (
	"context"
	"errors"
	"slices"
	"strconv"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/1xxn/getafjob/internal/application"
	"github.com/1xxn/getafjob/internal/platform/db"
)

func jobAt(t *testing.T, pool *pgxpool.Pool, url, company, key string) int64 {
	t.Helper()
	var id int64
	now := time.Now()
	if err := db.InSystemTx(t.Context(), pool, func(tx pgx.Tx) error {
		return tx.QueryRow(t.Context(), `INSERT INTO jobs (fingerprint, match_key, source, external_id, company, title, url,
			content_hash, first_seen, last_seen) VALUES ($1, $2, 'sitemap:x', $1, $3, 'Go Developer', $4, 'h', $5, $5)
			RETURNING id`, uuid.NewString(), key, company, url, now).Scan(&id)
	}); err != nil {
		t.Fatal(err)
	}
	return id
}

func queued(t *testing.T, svc *application.Service, u uuid.UUID, jobID int64) uuid.UUID {
	t.Helper()
	id, err := svc.Create(t.Context(), u, jobID)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := svc.Fire(t.Context(), u, id, application.EvQueue, application.ActorWorker, nil); err != nil {
		t.Fatal(err)
	}
	return id
}

// autopilot switches a user's autopilot on, so queued applications start on their own.
func autopilot(t *testing.T, svc *application.Service, users ...uuid.UUID) {
	t.Helper()
	for _, u := range users {
		if err := svc.SaveSettings(t.Context(), u, application.Settings{Level: application.LevelAutonomous, MinScore: 60,
			DailyLimit: 50, RunnerChoice: application.RunnerServer}); err != nil {
			t.Fatal(err)
		}
	}
}

func TestLeaseHonorsHostLimits(t *testing.T) {
	pool, st, svc, now := setup(t)
	ctx := t.Context()
	runs := application.NewRuns(svc, st)
	max := user(t, pool, "max@example.org")
	autopilot(t, svc, max)
	if _, ok, err := runs.Lease(ctx, "r1", application.RunnerServer, nil); ok || err != nil {
		t.Fatalf("empty queue: %v, %v", ok, err)
	}
	a1 := queued(t, svc, max, jobAt(t, pool, "https://boards.greenhouse.io/acme/jobs/1", "Acme", "acme|1"))
	*now = now.Add(time.Second)
	a2 := queued(t, svc, max, jobAt(t, pool, "https://BOARDS.greenhouse.io/beispiel/jobs/2", "Beispiel", "beispiel|2"))
	*now = now.Add(time.Second)
	a3 := queued(t, svc, max, jobAt(t, pool, "https://jobs.lever.co/muster/3", "Muster", "muster|3"))

	l1, ok, err := runs.Lease(ctx, "r1", application.RunnerServer, nil)
	if err != nil || !ok || l1.AppID != a1 || l1.Host != "boards.greenhouse.io" || len(l1.Token) < 40 {
		t.Fatalf("first lease: %+v, %v, %v", l1, ok, err)
	}
	l2, ok, _ := runs.Lease(ctx, "r2", application.RunnerServer, nil)
	if !ok || l2.AppID != a3 {
		t.Fatalf("second lease skips the busy host: %+v", l2)
	}
	if _, ok, _ := runs.Lease(ctx, "r3", application.RunnerServer, nil); ok {
		t.Fatal("third lease on a busy host")
	}
	ref, err := runs.Authorize(ctx, l1.Token)
	if err != nil || ref.AppID != a1 {
		t.Fatalf("authorize: %+v, %v", ref, err)
	}
	if err := runs.Park(ctx, ref, "test", ""); err != nil {
		t.Fatal(err)
	}
	if _, err := runs.Authorize(ctx, l1.Token); !errors.Is(err, application.ErrNoRun) {
		t.Fatalf("finished run still authorized: %v", err)
	}
	if _, ok, _ := runs.Lease(ctx, "r3", application.RunnerServer, nil); ok {
		t.Fatal("lease within the host gap")
	}
	*now = now.Add(application.HostGap + time.Second)
	if l, ok, _ := runs.Lease(ctx, "r3", application.RunnerServer, nil); !ok || l.AppID != a2 {
		t.Fatalf("after the gap: %+v, %v", l, ok)
	}
	*now = now.Add(application.RunTTL)
	if _, err := runs.Authorize(ctx, l2.Token); !errors.Is(err, application.ErrNoRun) {
		t.Fatalf("expired run authorized: %v", err)
	}
	for _, bad := range []string{"", "short", l1.Token + "x"} {
		if _, err := runs.Authorize(ctx, bad); !errors.Is(err, application.ErrNoRun) {
			t.Errorf("token %q: %v", bad, err)
		}
	}
}

// An application that waits for the user, for a code or a CAPTCHA, does not hold up their others on the same site.
func TestWaitingRunHoldsNobodyUp(t *testing.T) {
	pool, st, svc, now := setup(t)
	ctx := t.Context()
	runs := application.NewRuns(svc, st)
	max := user(t, pool, "max@example.org")
	autopilot(t, svc, max)
	first := queued(t, svc, max, jobAt(t, pool, "https://jobs.lever.co/acme/1", "Acme", "acme|1"))
	*now = now.Add(time.Second)
	second := queued(t, svc, max, jobAt(t, pool, "https://jobs.lever.co/muster/2", "Muster", "muster|2"))
	l, ok, err := runs.Lease(ctx, "r1", application.RunnerServer, nil)
	if err != nil || !ok || l.AppID != first {
		t.Fatalf("first lease: %+v, %v, %v", l, ok, err)
	}
	ref, err := runs.Authorize(ctx, l.Token)
	if err != nil {
		t.Fatal(err)
	}
	*now = now.Add(application.HostGap + time.Second)
	if l, ok, _ := runs.Lease(ctx, "r2", application.RunnerServer, nil); ok {
		t.Fatalf("two working runs of one user on a host: %+v", l)
	}
	if err := runs.Ask(ctx, ref, []application.Question{{Kind: "security_code", Label: "Code"}}); err != nil {
		t.Fatal(err)
	}
	if l, ok, err := runs.Lease(ctx, "r2", application.RunnerServer, nil); err != nil || !ok || l.AppID != second {
		t.Fatalf("held up by a run that waits for the user: %+v, %v, %v", l, ok, err)
	}
}

// Users take turns: the one with fewer working runs goes first, whoever queued more. One host works on at most
// HostParallel runs; what a user picked goes first, within the same limits.
func TestLeaseIsFairAndUrgentGoesFirst(t *testing.T) {
	pool, st, svc, _ := setup(t)
	ctx := t.Context()
	runs := application.NewRuns(svc, st)
	users := []uuid.UUID{user(t, pool, "a@example.org"), user(t, pool, "b@example.org"), user(t, pool, "c@example.org"),
		user(t, pool, "d@example.org")}
	autopilot(t, svc, users...)
	n := 0
	at := func(host string) int64 {
		n++
		return jobAt(t, pool, "https://"+host+"/"+strconv.Itoa(n), "Company "+strconv.Itoa(n), "job|"+strconv.Itoa(n))
	}
	for i := range 4 { // the first user fills the queue before anyone else
		queued(t, svc, users[0], at("h"+strconv.Itoa(i)+".example.org"))
	}
	queued(t, svc, users[1], at("x.example.org"))
	lease := func() (application.Lease, bool) {
		t.Helper()
		l, ok, err := runs.Lease(ctx, "r1", application.RunnerServer, nil)
		if err != nil {
			t.Fatal(err)
		}
		return l, ok
	}
	var order []uuid.UUID
	for range 3 {
		l, ok := lease()
		if !ok {
			t.Fatal("nothing leased")
		}
		order = append(order, l.UserID)
	}
	if order[0] != users[0] || order[1] != users[1] || order[2] != users[0] {
		t.Fatalf("order = %v, want a, b, a", order)
	}
	for range 2 {
		lease()
	}
	for _, u := range users {
		queued(t, svc, u, at("busy.example.org"))
	}
	for i := range application.HostParallel {
		if l, ok := lease(); !ok || l.Host != "busy.example.org" {
			t.Fatalf("lease %d on the shared host: %+v, %v", i, l, ok)
		}
	}
	if l, ok := lease(); ok {
		t.Fatalf("one run too many on the host: %+v", l)
	}
	queued(t, svc, users[2], at("other.example.org"))
	if _, _, err := svc.Choose(ctx, users[3], at("busy.example.org")); err != nil {
		t.Fatal(err)
	}
	mine := at("mine.example.org")
	if _, _, err := svc.Choose(ctx, users[3], mine); err != nil {
		t.Fatal(err)
	}
	if l, ok := lease(); !ok || l.JobID != mine {
		t.Fatalf("a pick goes first, but not on a host that is busy: %+v, %v", l, ok)
	}
}

// With the autopilot off or paused only what the user chose or approved starts.
func TestLeaseHonorsThePause(t *testing.T) {
	pool, st, svc, now := setup(t)
	ctx := t.Context()
	runs := application.NewRuns(svc, st)
	max := user(t, pool, "max@example.org")
	auto := queued(t, svc, max, jobAt(t, pool, "https://a.example.org/1", "Muster", "muster|1"))
	if _, ok, err := runs.Lease(ctx, "r1", application.RunnerServer, nil); ok || err != nil {
		t.Fatalf("autopilot off: leased %v, %v", ok, err)
	}
	autopilot(t, svc, max)
	cfg, _ := svc.Settings(ctx, max)
	cfg.Paused = now
	if err := svc.SaveSettings(ctx, max, cfg); err != nil {
		t.Fatal(err)
	}
	if _, ok, err := runs.Lease(ctx, "r1", application.RunnerServer, nil); ok || err != nil {
		t.Fatalf("paused: leased %v, %v", ok, err)
	}
	chosen, _, err := svc.Choose(ctx, max, jobAt(t, pool, "https://b.example.org/2", "Beispiel", "beispiel|2"))
	if err != nil {
		t.Fatal(err)
	}
	if l, ok, _ := runs.Lease(ctx, "r1", application.RunnerServer, nil); !ok || l.AppID != chosen {
		t.Fatalf("chosen while paused: %+v, %v", l, ok)
	}
	cfg.Paused = nil
	if err := svc.SaveSettings(ctx, max, cfg); err != nil {
		t.Fatal(err)
	}
	if l, ok, _ := runs.Lease(ctx, "r1", application.RunnerServer, nil); !ok || l.AppID != auto {
		t.Fatalf("after the pause: %+v, %v", l, ok)
	}
}

// A form that refuses the submit has sent nothing: the run goes on and the next submit replaces the attempt. One the
// page left unclear is never sent again.
func TestRefusedSubmitMayFollowAnother(t *testing.T) {
	pool, st, svc, _ := setup(t)
	ctx := t.Context()
	runs := application.NewRuns(svc, st)
	max := user(t, pool, "max@example.org")
	id, _, err := svc.Choose(ctx, max, jobAt(t, pool, "https://a.example.org/1", "Muster", "muster|1"))
	if err != nil {
		t.Fatal(err)
	}
	l, ok, err := runs.Lease(ctx, "r1", application.RunnerServer, nil)
	if err != nil || !ok {
		t.Fatalf("lease: %v, %v", ok, err)
	}
	ref, _ := runs.Authorize(ctx, l.Token)
	if _, err := svc.Approve(ctx, max, id); err != nil {
		t.Fatal(err)
	}
	for range 2 {
		if err := runs.BeginSubmit(ctx, ref); err != nil {
			t.Fatal(err)
		}
		if err := runs.Bounced(ctx, ref, "it asks for a code"); err != nil {
			t.Fatal(err)
		}
	}
	if a, _ := svc.Get(ctx, max, id); a.State != application.Running || a.Attempted {
		t.Fatalf("after a refused submit: %s, attempted %v", a.State, a.Attempted)
	}
	if n, err := st.SubmitsSince(ctx, max, time.Time{}); n != 0 || err != nil {
		t.Fatalf("a refused submit counts: %d, %v", n, err)
	}
	if err := runs.BeginSubmit(ctx, ref); err != nil {
		t.Fatal(err)
	}
	if err := runs.Unclear(ctx, ref, nil); err != nil {
		t.Fatal(err)
	}
	if a, _ := svc.Get(ctx, max, id); a.State != application.SubmitUnknown || !a.Attempted {
		t.Fatalf("after an unclear submit: %s, attempted %v", a.State, a.Attempted)
	}
	if _, err := svc.Retry(ctx, max, id); err == nil {
		t.Fatal("an application that may have been sent was queued again")
	}
}

// The user finished the form in the live view: the application enters the register and is never sent again.
func TestSentByTheUserInTheLiveView(t *testing.T) {
	pool, st, svc, _ := setup(t)
	ctx := t.Context()
	runs := application.NewRuns(svc, st)
	max := user(t, pool, "max@example.org")
	id, _, _ := svc.Choose(ctx, max, jobAt(t, pool, "https://a.example.org/1", "Muster", "muster|1"))
	l, _, _ := runs.Lease(ctx, "r1", application.RunnerServer, nil)
	ref, err := runs.Authorize(ctx, l.Token)
	if err != nil {
		t.Fatal(err)
	}
	if err := runs.Ask(ctx, ref, []application.Question{{Kind: "captcha", Label: "x"}}); err != nil {
		t.Fatal(err)
	}
	if _, err := svc.Fire(ctx, max, id, application.EvAnswer, application.ActorUser, nil); err != nil {
		t.Fatal(err)
	}
	if a, _ := svc.Get(ctx, max, id); !a.HandedOver {
		t.Fatal("the user had the browser")
	}
	if err := runs.Submitted(ctx, ref, true, nil); err != nil {
		t.Fatal(err)
	}
	if a, _ := svc.Get(ctx, max, id); a.State != application.Confirmed || !a.Attempted {
		t.Fatalf("state %s, attempted %v", a.State, a.Attempted)
	}
	if n, err := st.SubmitsSince(ctx, max, time.Time{}); n != 1 || err != nil {
		t.Fatalf("submits = %d, %v", n, err)
	}
}

func TestConcurrentLeasesRespectTheHost(t *testing.T) {
	pool, st, svc, _ := setup(t)
	ctx := t.Context()
	runs := application.NewRuns(svc, st)
	max := user(t, pool, "max@example.org")
	autopilot(t, svc, max)
	for i := range 4 {
		queued(t, svc, max, jobAt(t, pool, "https://jobs.ashbyhq.com/acme/"+string(rune('a'+i)), "Acme", "acme|"+string(rune('a'+i))))
	}
	var wg sync.WaitGroup
	var mu sync.Mutex
	n := 0
	for range 4 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if _, ok, err := runs.Lease(ctx, "r", application.RunnerServer, nil); ok && err == nil {
				mu.Lock()
				n++
				mu.Unlock()
			}
		}()
	}
	wg.Wait()
	if n != 1 {
		t.Fatalf("%d leases on one host", n)
	}
}

func TestRunFlowAndGuardAtLease(t *testing.T) {
	pool, st, svc, _ := setup(t)
	ctx := t.Context()
	runs := application.NewRuns(svc, st)
	max := user(t, pool, "max@example.org")
	autopilot(t, svc, max)
	excluded := queued(t, svc, max, jobAt(t, pool, "https://a.example.org/1", "Beispiel", "beispiel|sales"))
	if err := db.InUserTx(ctx, pool, max, func(tx pgx.Tx) error {
		_, err := tx.Exec(ctx, `INSERT INTO matches (user_id, job_id, score, decision, reasons, rules, computed_at)
			SELECT $1, job_id, 0, 'skip', '[{"code":"title.excluded","points":0,"hard":true}]', 1, now() FROM applications WHERE id = $2`, max, excluded)
		return err
	}); err != nil {
		t.Fatal(err)
	}
	good := queued(t, svc, max, jobAt(t, pool, "https://b.example.org/2", "Muster", "muster|go"))
	l, ok, err := runs.Lease(ctx, "r1", application.RunnerServer, nil)
	if err != nil || !ok || l.AppID != good {
		t.Fatalf("lease after a failing guard: %+v, %v, %v", l, ok, err)
	}
	if a, _ := st.Get(ctx, max, excluded); a.State != application.Parked {
		t.Fatalf("excluded = %s", a.State)
	}
	ref, _ := runs.Authorize(ctx, l.Token)
	if err := runs.Checkpoint(ctx, ref, application.Checkpoint{Step: "extract", Page: 1, URL: "https://b.example.org/2",
		Data: []byte(`{"fields":[]}`), Screenshot: "runs/x/1.png"}); err != nil {
		t.Fatal(err)
	}
	if _, err := svc.Approve(ctx, max, good); err != nil {
		t.Fatal(err)
	}
	if err := runs.BeginSubmit(ctx, ref); err != nil {
		t.Fatal(err)
	}
	if err := runs.Submitted(ctx, ref, true, map[string]any{"navigated": true}); err != nil {
		t.Fatal(err)
	}
	if a, _ := st.Get(ctx, max, good); a.State != application.Confirmed {
		t.Fatalf("state = %s", a.State)
	}
	var n int
	_ = db.InUserTx(ctx, pool, max, func(tx pgx.Tx) error {
		return tx.QueryRow(ctx, "SELECT count(*) FROM run_checkpoints WHERE run_id = $1", ref.RunID).Scan(&n)
	})
	if n != 1 {
		t.Fatalf("checkpoints = %d", n)
	}
}

// Runs whose runner stopped calling are parked; runs with a recent call stay (#160).
func TestReapLostParksSilentRuns(t *testing.T) {
	pool, st, svc, now := setup(t)
	ctx := t.Context()
	runs := application.NewRuns(svc, st)
	max := user(t, pool, "max@example.org")
	autopilot(t, svc, max)
	silent := queued(t, svc, max, jobAt(t, pool, "https://jobs.lever.co/acme/1", "Acme", "acme|1"))
	alive := queued(t, svc, max, jobAt(t, pool, "https://b.example.org/2", "Muster", "muster|2"))
	l1, ok1, err1 := runs.Lease(ctx, "r1", application.RunnerServer, nil)
	l2, ok2, err2 := runs.Lease(ctx, "r1", application.RunnerServer, nil)
	if !ok1 || !ok2 || err1 != nil || err2 != nil {
		t.Fatalf("leases: %v %v %v %v", ok1, ok2, err1, err2)
	}
	seen := map[uuid.UUID]time.Time{}
	for _, l := range []application.Lease{l1, l2} {
		if l.AppID == alive {
			seen[l.RunID] = now.Add(110 * time.Second)
		}
	}
	*now = now.Add(3 * time.Minute)
	n, err := runs.ReapLost(ctx, func(id uuid.UUID) (time.Time, bool) { t, ok := seen[id]; return t, ok },
		time.Time{}, 2*time.Minute)
	if err != nil || n != 1 {
		t.Fatalf("reaped %d, %v; want 1", n, err)
	}
	if a, _ := svc.Get(ctx, max, silent); a.State != application.Parked {
		t.Fatalf("silent run: %s", a.State)
	}
	if a, _ := svc.Get(ctx, max, alive); a.State != application.Running {
		t.Fatalf("run with a recent call: %s", a.State)
	}
}

// Maintenance and a restart end the runs: what was being filled in is queued again with its place, a question stays with
// the user, and a run in submitting keeps its token and finishes the attempt (#518, #854).
func TestSetAside(t *testing.T) {
	pool, st, svc, _ := setup(t)
	ctx := t.Context()
	runs := application.NewRuns(svc, st)
	max := user(t, pool, "max@example.org")
	autopilot(t, svc, max)
	running := queued(t, svc, max, jobAt(t, pool, "https://jobs.lever.co/acme/1", "Acme", "acme|1"))
	submitting := queued(t, svc, max, jobAt(t, pool, "https://b.example.org/2", "Muster", "muster|2"))
	waiting := queued(t, svc, max, jobAt(t, pool, "https://c.example.org/3", "Beispiel", "beispiel|3"))
	leases := map[uuid.UUID]application.Lease{}
	for range 3 {
		l, ok, err := runs.Lease(ctx, "r1", application.RunnerServer, nil)
		if !ok || err != nil {
			t.Fatalf("lease: %v %v", ok, err)
		}
		leases[l.AppID] = l
	}
	ref := func(id uuid.UUID) application.RunRef {
		return application.RunRef{RunID: leases[id].RunID, AppID: id, UserID: max}
	}
	if _, err := svc.Approve(ctx, max, submitting); err != nil {
		t.Fatal(err)
	}
	if err := runs.BeginSubmit(ctx, ref(submitting)); err != nil {
		t.Fatal(err)
	}
	if err := runs.Ask(ctx, ref(waiting), []application.Question{{Kind: application.QuestionField, Label: "Salary"}}); err != nil {
		t.Fatal(err)
	}
	left, err := runs.Drain(ctx)
	if err != nil || left != 1 {
		t.Fatalf("%d submitting, %v; want 1", left, err)
	}
	for _, id := range []uuid.UUID{running, waiting} {
		want := map[uuid.UUID]application.State{running: application.Queued, waiting: application.Parked}[id]
		if a, _ := svc.Get(ctx, max, id); a.State != want || a.Retries != 0 || a.State == application.Queued && a.PlaceAt == nil {
			t.Errorf("%s: %+v, want %s", id, a, want)
		}
		if _, err := runs.Authorize(ctx, leases[id].Token); !errors.Is(err, application.ErrNoRun) {
			t.Errorf("token after maintenance park = %v, want ErrNoRun", err)
		}
	}
	if a, _ := svc.Get(ctx, max, submitting); a.State != application.Submitting {
		t.Fatalf("submitting run: %s", a.State)
	}
	if _, err := runs.Authorize(ctx, leases[submitting].Token); err != nil {
		t.Fatalf("submitting run lost its token: %v", err)
	}
	if ws, err := svc.Waiting(ctx, max); err != nil || len(ws) != 1 || ws[0].Stop != application.StopAnswers || len(ws[0].Questions) != 1 {
		t.Fatalf("the question got lost: %+v, %v", ws, err)
	}
	if err := runs.Submitted(ctx, ref(submitting), true, nil); err != nil {
		t.Fatal(err)
	}
	if left, err := runs.Drain(ctx); err != nil || left != 0 {
		t.Fatalf("%d submitting, %v; want none", left, err)
	}
}

// A run whose application the user parked ends with it: its token no longer works, so the old runner cannot touch
// the application after the user queued it again.
func TestUserParkEndsTheRun(t *testing.T) {
	pool, st, svc, _ := setup(t)
	ctx := t.Context()
	runs := application.NewRuns(svc, st)
	max := user(t, pool, "max@example.org")
	autopilot(t, svc, max)
	id := queued(t, svc, max, jobAt(t, pool, "https://a.example.org/1", "Muster", "muster|go"))
	l, ok, err := runs.Lease(ctx, "r1", application.RunnerServer, nil)
	if err != nil || !ok || l.AppID != id {
		t.Fatalf("lease: %+v, %v, %v", l, ok, err)
	}
	if _, err := svc.Fire(ctx, max, id, application.EvPark, application.ActorUser, map[string]any{"reason": "parked by user"}); err != nil {
		t.Fatal(err)
	}
	if _, err := runs.Authorize(ctx, l.Token); !errors.Is(err, application.ErrNoRun) {
		t.Fatalf("authorize after park = %v, want ErrNoRun", err)
	}
	if _, err := svc.Retry(ctx, max, id); err != nil {
		t.Fatal(err)
	}
	if a, _ := st.Get(ctx, max, id); a.State != application.Queued {
		t.Fatalf("state = %s, want queued", a.State)
	}
}

// Portal runs share the user's session cookies: one at a time per user and portal and a fixed gap, even without
// limits; other users and other hosts are not held up (#514).
func TestPortalRunsOneAtATime(t *testing.T) {
	pool, st, svc, now := setup(t)
	ctx := t.Context()
	runs := application.NewRuns(svc, st)
	max := user(t, pool, "max@example.org")
	erika := user(t, pool, "erika@example.org")
	autopilot(t, svc, max, erika)
	first := queued(t, svc, max, jobAt(t, pool, "https://www.linkedin.com/jobs/view/1", "Acme", "acme|1"))
	second := queued(t, svc, max, jobAt(t, pool, "https://www.linkedin.com/jobs/view/2", "Muster", "muster|2"))
	other := queued(t, svc, max, jobAt(t, pool, "https://jobs.lever.co/beispiel/3", "Beispiel", "beispiel|3"))
	erikas := queued(t, svc, erika, jobAt(t, pool, "https://de.linkedin.com/jobs/view/4", "Probe", "probe|4"))

	lease := func() application.Lease {
		t.Helper()
		l, ok, err := runs.Lease(ctx, "r1", application.RunnerServer, nil)
		if err != nil {
			t.Fatal(err)
		}
		if !ok {
			return application.Lease{}
		}
		return l
	}
	got := map[uuid.UUID]application.Lease{}
	for range 4 {
		if l := lease(); l.AppID != uuid.Nil {
			got[l.AppID] = l
		}
	}
	if _, ok := got[second]; ok || len(got) != 3 {
		t.Fatalf("leased %v; want first, other and erika's, not the second LinkedIn run of max", got)
	}
	for _, id := range []uuid.UUID{first, other, erikas} {
		if _, ok := got[id]; !ok {
			t.Errorf("%s not leased", id)
		}
	}
	// The first run ends: the gap still holds the next one back, then it runs.
	ref := application.RunRef{RunID: got[first].RunID, AppID: first, UserID: max}
	if err := runs.Park(ctx, ref, "parked by user", ""); err != nil {
		t.Fatal(err)
	}
	if l := lease(); l.AppID != uuid.Nil {
		t.Fatalf("leased %s within the portal gap", l.AppID)
	}
	*now = now.Add(application.PortalGap + time.Second)
	if l := lease(); l.AppID != second {
		t.Fatalf("after the gap leased %s, want the second LinkedIn run", l.AppID)
	}
}

// A form page on a site the job does not name needs approval, also when every other part of the rule is green (#545).
func TestSubmitOnAForeignOriginNeedsApproval(t *testing.T) {
	pool, st, svc, _ := setup(t)
	ctx := t.Context()
	svc.WithOriginCheck(func(_ context.Context, _ int64, o string) bool { return o == "https://b.example.org" })
	runs := application.NewRuns(svc, st)
	max := user(t, pool, "max@example.org")
	autopilot(t, svc, max)
	queued(t, svc, max, jobAt(t, pool, "https://b.example.org/2", "Muster", "muster|go"))
	l, ok, err := runs.Lease(ctx, "r1", application.RunnerServer, nil)
	if err != nil || !ok {
		t.Fatalf("lease: %v, %v", ok, err)
	}
	ref, _ := runs.Authorize(ctx, l.Token)
	for _, cp := range []application.Checkpoint{
		{Step: "extract", Page: 1, URL: "https://b.example.org/2", Data: []byte(`{"fields":[]}`)},
		{Step: "execute", Page: 1, URL: "https://B.example.org/apply",
			Data: []byte(`{"fields":[{"id":"0-1","kind":"text"}],"filled":[{"field_id":"0-1","source":"profile.email"}]}`)},
		{Step: "submit", Page: 2, URL: "https://partner.example.net/form", Data: []byte(`{"fields":[]}`)},
	} {
		cp.Screenshot = "runs/x/1.png"
		if err := runs.Checkpoint(ctx, ref, cp); err != nil {
			t.Fatal(err)
		}
	}
	app, _ := st.Get(ctx, max, l.AppID)
	in, err := st.RuleInput(ctx, max, app, ref.RunID, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	if want := []string{"https://b.example.org", "https://partner.example.net"}; !slices.Equal(in.FormOrigins, want) {
		t.Fatalf("form origins = %v, want %v", in.FormOrigins, want)
	}
	var ae *application.ApprovalError
	if err := runs.BeginSubmit(ctx, ref); !errors.As(err, &ae) || !slices.Contains(ae.Reasons, application.ReasonOrigin) {
		t.Fatalf("BeginSubmit() = %v, want approval for the origin", err)
	}
}
