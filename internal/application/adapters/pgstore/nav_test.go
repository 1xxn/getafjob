package pgstore_test

import (
	"testing"
	"time"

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

// An invitation waits for the user until its date is agreed; an offer waits until they decide.
func TestNavCountsInvitations(t *testing.T) {
	pool, _, svc, _ := setup(t)
	ctx := t.Context()
	max := user(t, pool, "max@example.org")
	autopilot(t, svc, max)
	id := queued(t, svc, max, jobAt(t, pool, "https://a.example.org/1", "Muster", "muster|go"))
	set := func(state application.State) {
		t.Helper()
		if err := db.InUserTx(ctx, pool, max, func(tx pgx.Tx) error {
			_, err := tx.Exec(ctx, "UPDATE applications SET state = $1", string(state))
			return err
		}); err != nil {
			t.Fatal(err)
		}
	}
	invited := func(want int, what string) {
		t.Helper()
		if n, err := svc.NavCounts(ctx, max); err != nil || n.Invited != want || n.NeedsYou() != want {
			t.Fatalf("%s: %+v, %v; want %d", what, n, err, want)
		}
	}
	set(application.Interview)
	invited(1, "invited")
	at := time.Now().Add(48 * time.Hour)
	if err := svc.SaveNotes(ctx, max, id, "", "", &at, nil); err != nil {
		t.Fatal(err)
	}
	invited(0, "with a date")
	set(application.Offer)
	invited(1, "offer")
}

// The first looks are stored, count down one by one and stop at zero.
func TestFirstLooks(t *testing.T) {
	pool, st, svc, _ := setup(t)
	ctx := t.Context()
	max := user(t, pool, "max@example.org")
	set := application.DefaultSettings
	set.Level, set.FirstLook = application.LevelAutonomous, 2
	if err := svc.SaveSettings(ctx, max, set); err != nil {
		t.Fatal(err)
	}
	for _, want := range []int{1, 0, 0} {
		if err := st.LookedAt(ctx, max); err != nil {
			t.Fatal(err)
		}
		if got, err := svc.Settings(ctx, max); err != nil || got.FirstLook != want {
			t.Fatalf("%d left, %v; want %d", got.FirstLook, err, want)
		}
	}
}
