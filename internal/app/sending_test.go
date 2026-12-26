package app

import (
	"testing"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/1xxn/getafjob/internal/platform/db"
	"github.com/1xxn/getafjob/internal/platform/db/dbtest"
	"github.com/1xxn/getafjob/internal/platform/maintenance"
)

// After a restore nothing starts, and only what was due before the loss is unclear: it may have gone out.
func TestAfterRestore(t *testing.T) {
	pool := dbtest.AppPool(t)
	ctx := t.Context()
	err := db.InSystemTx(ctx, pool, func(tx pgx.Tx) error {
		for _, q := range []string{
			`INSERT INTO users (email, created_at) VALUES ('max@example.org', now())`,
			`INSERT INTO jobs (id, fingerprint, match_key, source, external_id, company, title, url, content_hash, first_seen, last_seen) OVERRIDING SYSTEM VALUE
				SELECT n, 'fp' || n, 'k' || n, 'demo', 'x' || n, 'Muster GmbH', 'Engineer', 'https://example.org', 'h', now(), now() FROM generate_series(1, 5) n`,
			`INSERT INTO applications (user_id, job_id, state, created_at, updated_at, start_at)
				SELECT u.id, v.job, v.state, now(), now(), now() + v.at FROM users u,
				(VALUES (1, 'running', interval '-1 minute'), (2, 'queued', interval '-1 minute'), (3, 'queued', interval '3 hours'),
					(4, 'submitted', interval '-1 day'), (5, 'parked', interval '-1 day')) v (job, state, at)`,
		} {
			if _, err := tx.Exec(ctx, q); err != nil {
				return err
			}
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	for i, want := range []int{2, 0} { // a second call finds nothing more
		if n, err := afterRestore(ctx, pool, time.Now()); err != nil || n != want {
			t.Fatalf("call %d: %d marked, %v; want %d", i+1, n, err, want)
		}
	}
	got := map[int64]string{}
	err = db.InSystemTx(ctx, pool, func(tx pgx.Tx) error {
		rows, err := tx.Query(ctx, "SELECT job_id, state FROM applications")
		if err != nil {
			return err
		}
		var job int64
		var state string
		_, err = pgx.ForEachRow(rows, []any{&job, &state}, func() error { got[job] = state; return nil })
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	for job, want := range map[int64]string{1: "submit_unknown", 2: "submit_unknown", 3: "queued", 4: "submitted", 5: "parked"} {
		if got[job] != want {
			t.Errorf("application %d is %s, want %s", job, got[job], want)
		}
	}
	if !maintenance.New(pool).Held(ctx) {
		t.Error("sending is not held")
	}
}
