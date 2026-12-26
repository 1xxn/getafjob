package app

import (
	"context"
	"log/slog"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/riverqueue/river"

	"github.com/1xxn/getafjob/internal/application"
	applicationstore "github.com/1xxn/getafjob/internal/application/adapters/pgstore"
	"github.com/1xxn/getafjob/internal/platform/db"
	"github.com/1xxn/getafjob/internal/platform/db/dbtest"
)

// planUsers adds n users whose autopilot is on, each with matches among jobs open postings.
func planUsers(t *testing.T, n, jobs, matches int) (users []uuid.UUID, apps *application.Service, w *planSlotWorker) {
	t.Helper()
	pool := dbtest.AppPool(t)
	if err := db.InSystemTx(t.Context(), pool, func(tx pgx.Tx) error {
		for _, s := range []struct {
			sql  string
			args []any
		}{
			{`INSERT INTO users (email) SELECT 'user' || i || '@example.org' FROM generate_series(1, $1::int) i`, []any{n}},
			{`INSERT INTO autonomy_settings (user_id, level, min_score, daily_limit, updated_at) SELECT id, 'autonomous', 60, 10, now() FROM users`, nil},
			{`INSERT INTO jobs (fingerprint, match_key, source, external_id, company, title, location, url, content_hash, first_seen, last_seen)
				SELECT 'f' || i, 'k' || i, 'sitemap:x', i, 'Firma ' || i, 'Go Developer', 'Berlin', 'https://firma' || i || '.example.org/1', 'h', now(), now()
				FROM generate_series(1, $1::int) i`, []any{jobs}},
			{`INSERT INTO matches (user_id, job_id, score, decision, reasons, rules, computed_at)
				SELECT u.id, j.id, 60 + (j.id + u.n) % 40, 'match', '[{"code": "title.exact"}]', 0, now()
				FROM (SELECT id, row_number() OVER () AS n FROM users) u
				CROSS JOIN LATERAL (SELECT ((u.n * 7 + k * 13) % $1::int) AS o FROM generate_series(1, $2::int) k) x
				JOIN (SELECT id, row_number() OVER (ORDER BY id) - 1 AS n FROM jobs) j ON j.n = x.o
				ON CONFLICT DO NOTHING`, []any{jobs, matches}},
		} {
			if _, err := tx.Exec(t.Context(), s.sql, s.args...); err != nil {
				return err
			}
		}
		rows, err := tx.Query(t.Context(), "SELECT id FROM users ORDER BY id")
		if err != nil {
			return err
		}
		users, err = pgx.CollectRows(rows, pgx.RowTo[uuid.UUID])
		return err
	}); err != nil {
		t.Fatal(err)
	}
	pace := application.DefaultPace
	apps = application.NewService(applicationstore.New(pool)).WithPace(pace)
	return users, apps, &planSlotWorker{userPlanner: &userPlanner{svc: apps, logger: slog.New(slog.DiscardHandler)}}
}

// A round reaches every user exactly once, spread over its time, and one whose plan fails does not stop the others.
func TestPlanRound(t *testing.T) {
	users, apps, slot := planUsers(t, 60, 30, 8)
	broken := users[17]
	apps.WithRating(func(_ context.Context, u uuid.UUID) (bool, error) {
		if u == broken {
			return false, context.DeadlineExceeded
		}
		return false, nil
	})
	var slots []river.InsertManyParams
	round := &planRoundWorker{svc: apps, logger: slot.logger, insert: func(_ context.Context, s []river.InsertManyParams) error { slots = s; return nil }}
	if err := round.Work(t.Context(), &river.Job[PlanRoundArgs]{}); err != nil {
		t.Fatal(err)
	}
	if len(slots) != 3 {
		t.Fatalf("%d slots for 60 users, want 3", len(slots))
	}
	seen := map[uuid.UUID]int{}
	for i, s := range slots {
		if i > 0 && s.InsertOpts.ScheduledAt.Sub(slots[i-1].InsertOpts.ScheduledAt) != planSpread/3 {
			t.Errorf("slot %d starts at %v", i, s.InsertOpts.ScheduledAt)
		}
		args := s.Args.(PlanSlotArgs)
		in, err := apps.PlanUsers(t.Context(), args.Slot, args.Of)
		if err != nil {
			t.Fatal(err)
		}
		for _, u := range in {
			seen[u]++
		}
		if err := slot.Work(t.Context(), &river.Job[PlanSlotArgs]{Args: args}); err != nil {
			t.Fatal(err)
		}
	}
	for _, u := range users {
		items, err := apps.QueueItems(t.Context(), u)
		if err != nil {
			t.Fatal(err)
		}
		if seen[u] != 1 || (len(items) > 0) == (u == broken) {
			t.Errorf("user %s: in %d slots, %d planned", u, seen[u], len(items))
		}
	}
	if last := slots[2].InsertOpts.ScheduledAt; time.Until(last) >= planEvery {
		t.Error("the slots reach into the next round")
	}
}
