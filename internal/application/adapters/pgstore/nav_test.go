package pgstore_test

import (
	"testing"

	"github.com/jackc/pgx/v5"

	"github.com/1xxn/getafjob/internal/application"
	"github.com/1xxn/getafjob/internal/platform/db"
)

// The navigation counts a run parked to wait for answers as a question, like the questions page lists it.
func TestNavCountsWaitingAnswers(t *testing.T) {
	pool, st, svc, _ := setup(t)
	ctx := t.Context()
	runs := application.NewRuns(svc, st)
	max := user(t, pool, "max@example.org")
	autopilot(t, svc, max)
	id := queued(t, svc, max, jobAt(t, pool, "https://a.example.org/1", "Muster", "muster|go"))
	l, ok, err := runs.Lease(ctx, "r1", application.RunnerServer, nil)
	if err != nil || !ok {
		t.Fatalf("lease: %v, %v", ok, err)
	}
	ref, _ := runs.Authorize(ctx, l.Token)
	if err := runs.Ask(ctx, ref, []application.Question{{Kind: "field", Label: "Salary"}}); err != nil {
		t.Fatal(err)
	}
	if err := runs.Park(ctx, ref, "waiting for your answers; the browser was closed to free the runner", ""); err != nil {
		t.Fatal(err)
	}
	if a, _ := st.Get(ctx, max, id); a.State != application.Parked {
		t.Fatalf("state = %s, want parked", a.State)
	}
	if n, err := svc.NavCounts(ctx, max); err != nil || n.NeedsInput != 1 {
		t.Fatalf("nav counts = %+v, %v; want one question", n, err)
	}
}

// A run whose browser stopped is tried again on its own and waits for nobody; after the last try it counts as
// unfinished, still not as waiting for the user. One the user paused never counts (#661).
func TestNavCountsStopped(t *testing.T) {
	pool, st, svc, _ := setup(t)
	ctx := t.Context()
	runs := application.NewRuns(svc, st)
	max := user(t, pool, "max@example.org")
	autopilot(t, svc, max)
	queued(t, svc, max, jobAt(t, pool, "https://a.example.org/1", "Muster", "muster|go"))
	l, ok, err := runs.Lease(ctx, "r1", application.RunnerServer, nil)
	if err != nil || !ok {
		t.Fatalf("lease: %v, %v", ok, err)
	}
	ref, _ := runs.Authorize(ctx, l.Token)
	if err := runs.Park(ctx, ref, application.RunnerLost, ""); err != nil {
		t.Fatal(err)
	}
	paused := queued(t, svc, max, jobAt(t, pool, "https://b.example.org/2", "Beispiel", "beispiel|go"))
	if _, err := svc.Fire(ctx, max, paused, application.EvPark, application.ActorUser,
		map[string]any{"reason": "parked by user"}); err != nil {
		t.Fatal(err)
	}
	if n, err := svc.NavCounts(ctx, max); err != nil || n.Unfinished != 0 || n.NeedsYou() != 0 {
		t.Fatalf("nav counts = %+v, %v; want nothing while it is tried again", n, err)
	}
	if err := db.InUserTx(ctx, pool, max, func(tx pgx.Tx) error {
		_, err := tx.Exec(ctx, "UPDATE applications SET retry_at = NULL")
		return err
	}); err != nil {
		t.Fatal(err)
	}
	if n, err := svc.NavCounts(ctx, max); err != nil || n.Unfinished != 1 || n.NeedsYou() != 0 {
		t.Fatalf("nav counts = %+v, %v; want one unfinished", n, err)
	}
}
