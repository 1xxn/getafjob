package pgstore_test

import (
	"context"
	"os"
	"slices"
	"strconv"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/1xxn/getafjob/internal/operator"
	"github.com/1xxn/getafjob/internal/platform/db"
	"github.com/1xxn/getafjob/internal/platform/db/dbtest"
)

// limit is how long a page of the console may ask the database. The median counts: on a shared machine single calls take
// long for reasons of their own.
const limit = 50 * time.Millisecond

// TestSpeed fills a database with a large service and measures what the console asks for. It takes minutes, so it runs
// only with GETAFJOB_SPEED=1.
func TestSpeed(t *testing.T) {
	if os.Getenv("GETAFJOB_SPEED") != "1" {
		t.Skip("GETAFJOB_SPEED=1 measures")
	}
	const accounts, perAccount = 10_000, 20 // 200,000 applications with five events each
	e := newEnv(t)
	e.at = time.Now()
	dsn := dbtest.Owner(t, e.pool)
	owner, err := pgxpool.New(t.Context(), dsn)
	e.ok(err)
	defer owner.Close()
	fill := func(query string, args ...any) {
		t.Helper()
		if err := db.InSystemTx(t.Context(), owner, func(tx pgx.Tx) error { _, err := tx.Exec(t.Context(), query, args...); return err }); err != nil {
			t.Fatalf("%s: %v", query, err)
		}
	}
	fill(`INSERT INTO users (email, display_name, created_at, last_seen_at) SELECT 'person' || n || '@example.org', 'Person ' || n, now() - n * interval '1 hour' / 5, now() - (n % 700) * interval '1 hour' FROM generate_series(1, $1) n`, accounts)
	fill(`INSERT INTO jobs (fingerprint, match_key, source, external_id, company, title, url, content_hash, first_seen, last_seen)
		SELECT 'f' || n, 'm' || n, 'greenhouse', 'x' || n, 'Firma ' || n % 3000, 'Go Developer', 'https://example.org/' || n, 'x', now() - (n % 90) * interval '1 day', now() FROM generate_series(1, 20000) n`)
	fill(`INSERT INTO autonomy_settings (user_id, level, daily_limit, updated_at, mandate_at) SELECT id, CASE WHEN random() < 0.8 THEN 'autonomous' ELSE 'suggest' END, 10, created_at, created_at FROM users`)
	fill(`INSERT INTO billing_subscriptions (user_id, subscription_id, plan, granted, granted_version, price_cents, status, started_at, period_start, period_end, synced_at)
		SELECT id, id::text, 'plus', 'plus', 1, 1900, CASE WHEN random() < 0.03 THEN 'past_due' ELSE 'active' END, created_at, now(), now() + interval '20 days', now() FROM users WHERE random() < 0.2`)
	fill(`INSERT INTO applications (user_id, job_id, state, created_at, updated_at)
		SELECT u.id, j.id, (ARRAY['submitted', 'submitted', 'confirmed', 'confirmed', 'interview', 'rejected', 'parked', 'parked', 'failed', 'queued'])[1 + (g + j.id) % 10], at, at
		FROM (SELECT id, row_number() OVER () AS r FROM users) u CROSS JOIN generate_series(1, $1) g
		JOIN jobs j ON j.id = 1 + (u.r * 37 + g * 911) % 20000 CROSS JOIN LATERAL (SELECT now() - random() * interval '90 days' + (u.r + g) * interval '0' AS at) t
		ON CONFLICT DO NOTHING`, perAccount)
	fill(`INSERT INTO runs (application_id, user_id, runner_id, host, token_hash, leased_at, expires_at, finished_at, outcome, adapter)
		SELECT id, user_id, 'runner-' || job_id % 3, 'example.org', sha256(id::text::bytea), updated_at, updated_at, updated_at,
			CASE WHEN state IN ('parked', 'failed') THEN 'parked' ELSE 'submitted' END, (ARRAY['greenhouse', 'personio', 'lever', 'ashby', 'workday', 'softgarden'])[1 + job_id % 6]
		FROM applications WHERE state <> 'queued'`)
	fill(`INSERT INTO run_checkpoints (run_id, user_id, step, page, url, at) SELECT id, user_id, (ARRAY['prepare', 'execute', 'submit'])[n], 1, 'https://example.org', leased_at FROM runs CROSS JOIN generate_series(1, 3) n`)
	fill(`INSERT INTO submit_attempts (application_id, user_id, started_at, finished_at, outcome) SELECT id, user_id, updated_at, updated_at, 'submitted' FROM applications WHERE state IN ('submitted', 'confirmed', 'interview', 'rejected')`)
	fill(`INSERT INTO application_events (application_id, user_id, event, from_state, to_state, actor, detail, at)
		SELECT a.id, a.user_id, 'x', 'running', CASE WHEN n = 5 THEN a.state ELSE (ARRAY['matched', 'queued', 'running', 'submitting'])[n] END, 'runner',
			CASE WHEN n = 5 AND a.state IN ('parked', 'failed') THEN '{"reason": "the form did not move on"}'::jsonb ELSE '{}' END, a.updated_at
		FROM generate_series(1, 5) n CROSS JOIN applications a`)
	fill(`INSERT INTO mail_log (user_id, kind, at, result) SELECT id, 'new_jobs', now() - n * interval '1 day', 'sent' FROM users CROSS JOIN generate_series(1, 10) n`)
	fill(`INSERT INTO operator_log (at, source, code, subject) SELECT now(), 'console', 'admin.user_enabled', id FROM users`)
	if _, err := owner.Exec(t.Context(), "VACUUM ANALYZE"); err != nil {
		t.Fatal(err)
	}
	t.Logf("%d accounts, %d applications, %d events", e.number("SELECT count(*) FROM users"), e.number("SELECT count(*) FROM applications"), e.number("SELECT count(*) FROM application_events"))

	begin := time.Now()
	e.ok(e.svc.CountDays(t.Context()))
	t.Logf("first count of %d days: %v", e.number("SELECT count(DISTINCT day) FROM metrics_daily"), time.Since(begin).Round(time.Millisecond))
	begin = time.Now()
	e.ok(e.svc.CountDays(t.Context()))
	t.Logf("every five minutes: %v", time.Since(begin).Round(time.Millisecond))
	if _, err := owner.Exec(t.Context(), "ANALYZE"); err != nil {
		t.Fatal(err)
	}

	var people, apps []uuid.UUID
	e.read("SELECT array_agg(id) FROM (SELECT id FROM users ORDER BY random() LIMIT 50) x", nil, &people)
	e.read("SELECT array_agg(id) FROM (SELECT id FROM applications ORDER BY random() LIMIT 50) x", nil, &apps)
	customers := func(f operator.CustomerFilter) func(context.Context, int) error {
		return func(ctx context.Context, _ int) error { _, err := e.svc.Customers(ctx, f); return err }
	}
	page, err := e.svc.Customers(t.Context(), operator.CustomerFilter{Sort: operator.SortSent})
	e.ok(err)
	for _, q := range []struct {
		name string
		run  func(ctx context.Context, i int) error
	}{
		{"nothing (the way to the database)", func(ctx context.Context, _ int) error { return e.pool.Ping(ctx) }},
		{"customers", customers(operator.CustomerFilter{})},
		{"customers, search", func(ctx context.Context, i int) error {
			_, err := e.svc.Customers(ctx, operator.CustomerFilter{Query: "person" + strconv.Itoa(i*97)})
			return err
		}},
		{"customers, seen last", customers(operator.CustomerFilter{Sort: operator.SortSeen})},
		{"customers, most sent", customers(operator.CustomerFilter{Sort: operator.SortSent})},
		{"customers, most sent, page 2", customers(operator.CustomerFilter{Sort: operator.SortSent, Cursor: page.Next})},
		{"customers, running", customers(operator.CustomerFilter{State: operator.StateRunning})},
		{"customers, help", customers(operator.CustomerFilter{State: operator.StateHelp})},
		{"customers, plus", customers(operator.CustomerFilter{Plan: "plus"})},
		{"customer", func(ctx context.Context, i int) error {
			_, err := e.svc.Customer(ctx, people[i%len(people)])
			return err
		}},
		{"systems, 30 days", func(ctx context.Context, _ int) error {
			_, err := e.svc.Systems(ctx, e.at.AddDate(0, 0, -30), e.at)
			return err
		}},
		{"applications, failed", func(ctx context.Context, _ int) error {
			_, _, err := e.svc.Applications(ctx, operator.ApplicationFilter{Failed: true})
			return err
		}},
		{"applications, failed, one system", func(ctx context.Context, _ int) error {
			_, _, err := e.svc.Applications(ctx, operator.ApplicationFilter{Failed: true, System: "personio"})
			return err
		}},
		{"application", func(ctx context.Context, i int) error {
			_, err := e.svc.Application(ctx, apps[i%len(apps)])
			return err
		}},
		{"days, 30", func(ctx context.Context, _ int) error {
			_, err := e.svc.Days(ctx, e.at.AddDate(0, 0, -30), e.at)
			return err
		}},
		{"alerts", func(ctx context.Context, _ int) error { _, err := e.svc.Alerts(ctx); return err }},
		{"log", func(ctx context.Context, _ int) error {
			_, _, err := e.svc.Entries(ctx, operator.EntryFilter{})
			return err
		}},
		{"quality", func(ctx context.Context, _ int) error { _, err := e.svc.Quality(ctx); return err }},
	} {
		var took []time.Duration
		for i := range 40 {
			begin := time.Now()
			e.ok(q.run(t.Context(), i))
			took = append(took, time.Since(begin))
		}
		slices.Sort(took)
		p50, p95 := took[len(took)/2], took[len(took)*95/100]
		t.Logf("%-36s p50 %8v p95 %8v", q.name, p50.Round(100*time.Microsecond), p95.Round(100*time.Microsecond))
		if p50 > limit {
			t.Errorf("%s: p50 %v", q.name, p50)
		}
	}
}
