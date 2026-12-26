package app

import (
	"errors"
	"io"
	"log/slog"
	"testing"

	"github.com/google/uuid"
	"github.com/riverqueue/river"

	"github.com/1xxn/getafjob/internal/platform/db/dbtest"
	"github.com/1xxn/getafjob/internal/platform/queue"
)

// Background jobs step aside only for a crawl that waits for the queue, not for one that runs or retries later.
func TestCrawlWaiting(t *testing.T) {
	pool := dbtest.AppPool(t)
	ctx := t.Context()
	ins, err := queue.NewInserter(pool, slog.New(slog.NewTextHandler(io.Discard, nil)))
	if err != nil {
		t.Fatal(err)
	}
	waiting := crawlWaiting(pool)
	if _, err := ins.Insert(ctx, TenantsArgs{}, nil); err != nil {
		t.Fatal(err)
	}
	if w, err := waiting(ctx); err != nil || w {
		t.Fatalf("no crawl: %v, %v", w, err)
	}
	if _, err := ins.Insert(ctx, CrawlArgs{Manual: true}, nil); err != nil {
		t.Fatal(err)
	}
	for _, state := range []string{"available", "running", "retryable"} {
		if _, err := pool.Exec(ctx, "UPDATE river_job SET state = $1::river_job_state WHERE kind = 'crawl'", state); err != nil {
			t.Fatal(err)
		}
		if w, err := waiting(ctx); err != nil || w != (state == "available") {
			t.Errorf("crawl %s: waiting = %v, %v", state, w, err)
		}
	}
}

// A crawl counts as on its way from the click until it ends: waiting, taken by the worker before its run row
// exists, or waiting for a retry. Only a finished job does not.
func TestCrawlQueueCountsRunningJobs(t *testing.T) {
	pool := dbtest.AppPool(t)
	ctx := t.Context()
	ins, err := queue.NewInserter(pool, slog.New(slog.NewTextHandler(io.Discard, nil)))
	if err != nil {
		t.Fatal(err)
	}
	q := NewCrawlQueue(ins, pool)
	if on, err := q.IsQueued(ctx); err != nil || on {
		t.Fatalf("before any crawl: %v, %v", on, err)
	}
	if _, err := q.QueueCrawl(ctx); err != nil {
		t.Fatal(err)
	}
	for _, state := range []string{"available", "running", "retryable", "completed"} {
		if _, err := pool.Exec(ctx, "UPDATE river_job SET state = $1::river_job_state, finalized_at = CASE WHEN $1::text = 'completed' THEN now() END WHERE kind = 'crawl'", state); err != nil {
			t.Fatal(err)
		}
		on, err := q.IsQueued(ctx)
		if err != nil || on != (state != "completed") {
			t.Errorf("state %s: on its way = %v, %v", state, on, err)
		}
	}
}

// A user's plan waits for the user's own rating, however far it is; the rating of another user or of all does not count,
// and a plan that would come too early is put off, not lost.
func TestRatingUserHoldsThePlan(t *testing.T) {
	pool := dbtest.AppPool(t)
	ctx, u := t.Context(), uuid.New()
	ins, err := queue.NewInserter(pool, slog.New(slog.NewTextHandler(io.Discard, nil)))
	if err != nil {
		t.Fatal(err)
	}
	for _, args := range []MatchArgs{{}, {UserID: uuid.New()}, {UserID: u}} {
		if on, err := ratingUser(pool)(ctx, u); err != nil || on {
			t.Fatalf("before %+v: %v, %v", args, on, err)
		}
		if _, err := ins.Insert(ctx, args, nil); err != nil {
			t.Fatal(err)
		}
	}
	w := &planWorker{userPlanner: &userPlanner{rating: ratingUser(pool)}}
	for _, state := range []string{"available", "running", "retryable"} {
		if _, err := pool.Exec(ctx, "UPDATE river_job SET state = $1::river_job_state", state); err != nil {
			t.Fatal(err)
		}
		var snooze *river.JobSnoozeError
		if err := w.Work(ctx, &river.Job[PlanArgs]{Args: PlanArgs{UserID: u}}); !errors.As(err, &snooze) {
			t.Errorf("rating %s: plan %v, want it put off", state, err)
		}
	}
	if _, err := pool.Exec(ctx, "UPDATE river_job SET state = 'completed', finalized_at = now()"); err != nil {
		t.Fatal(err)
	}
	if on, err := ratingUser(pool)(ctx, u); err != nil || on {
		t.Errorf("after the rating: %v, %v", on, err)
	}
}
