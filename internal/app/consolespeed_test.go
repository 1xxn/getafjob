package app

import (
	"context"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/1xxn/getafjob/internal/identity"
	identitystore "github.com/1xxn/getafjob/internal/identity/adapters/pgstore"
	"github.com/1xxn/getafjob/internal/platform/config"
	"github.com/1xxn/getafjob/internal/platform/db"
	"github.com/1xxn/getafjob/internal/platform/db/dbtest"
	"github.com/1xxn/getafjob/internal/web"
)

// TestConsoleSpeed measures every page of the console with 10,000 customers, 200,000 applications and 5,000 sources:
// GETAFJOB_SPEED=1 go test ./internal/app -run TestConsoleSpeed -v. The goal is 150 ms.
func TestConsoleSpeed(t *testing.T) {
	if os.Getenv("GETAFJOB_SPEED") != "1" {
		t.Skip("GETAFJOB_SPEED=1 measures")
	}
	ctx, pool := t.Context(), dbtest.AppPool(t)
	owner, err := pgxpool.New(ctx, dbtest.Owner(t, pool))
	if err != nil {
		t.Fatal(err)
	}
	defer owner.Close()
	for _, query := range []string{
		`INSERT INTO users (email, display_name, created_at, last_seen_at) SELECT 'person' || n || '@example.org', 'Person ' || n, now() - n * interval '12 minutes', now() - (n % 700) * interval '1 hour' FROM generate_series(1, 10000) n`,
		`INSERT INTO boards (ats, slug, company, config, origin, it_state, it_jobs, last_error, failures, last_crawled_at) SELECT (ARRAY['greenhouse', 'personio', 'lever', 'ashby', 'workday'])[1 + n % 5], 'firma' || n, 'Firma ' || n, '{}', CASE WHEN n % 20 = 0 THEN 'admin' ELSE 'enumerated' END, 'it', n % 30, CASE WHEN n % 50 = 0 THEN 'http_429' END, 0, now() - n * interval '1 second' FROM generate_series(1, 5000) n`,
		`INSERT INTO board_days (board_id, day, reads, jobs) SELECT b.id, current_date - d, 90, 5 FROM boards b CROSS JOIN generate_series(0, 29) d`,
		`INSERT INTO jobs (fingerprint, match_key, source, external_id, company, title, url, content_hash, first_seen, last_seen, posted_at, found_by)
			SELECT 'f' || n, 'm' || n, b.ats || ':' || b.slug, 'x' || n, b.company, 'Go Developer', 'https://example.org/' || n, 'x', now() - (n % 90) * interval '1 day', now(), now() - (n % 90) * interval '1 day' - interval '40 minutes', b.ats || ':' || b.slug
			FROM generate_series(1, 80000) n JOIN boards b ON b.slug = 'firma' || (1 + n % 5000)`,
		`INSERT INTO autonomy_settings (user_id, level, daily_limit, updated_at, mandate_at) SELECT id, CASE WHEN random() < 0.8 THEN 'autonomous' ELSE 'suggest' END, 10, created_at, created_at FROM users`,
		`INSERT INTO applications (user_id, job_id, state, created_at, updated_at)
			SELECT u.id, j.id, (ARRAY['submitted', 'submitted', 'confirmed', 'confirmed', 'interview', 'rejected', 'parked', 'parked', 'failed', 'queued'])[1 + (g + j.id) % 10], at, at
			FROM (SELECT id, row_number() OVER () AS r FROM users) u CROSS JOIN generate_series(1, 20) g
			JOIN jobs j ON j.id = 1 + (u.r * 37 + g * 911) % 80000 CROSS JOIN LATERAL (SELECT now() - random() * interval '90 days' + (u.r + g) * interval '0' AS at) t ON CONFLICT DO NOTHING`,
		`INSERT INTO runs (application_id, user_id, runner_id, host, token_hash, leased_at, expires_at, finished_at, outcome, adapter)
			SELECT id, user_id, 'runner-' || job_id % 3, 'example.org', sha256(id::text::bytea), updated_at, updated_at, updated_at, CASE WHEN state IN ('parked', 'failed') THEN 'parked' ELSE 'submitted' END, (ARRAY['greenhouse', 'personio', 'lever', 'ashby', 'workday', 'softgarden'])[1 + job_id % 6]
			FROM applications WHERE state <> 'queued'`,
		`INSERT INTO submit_attempts (application_id, user_id, started_at, finished_at, outcome) SELECT id, user_id, updated_at, updated_at, 'submitted' FROM applications WHERE state IN ('submitted', 'confirmed', 'interview', 'rejected')`,
		`INSERT INTO application_events (application_id, user_id, event, from_state, to_state, actor, detail, at)
			SELECT a.id, a.user_id, 'x', 'running', CASE WHEN n = 5 THEN a.state ELSE (ARRAY['matched', 'queued', 'running', 'submitting'])[n] END, 'runner', CASE WHEN n = 5 AND a.state IN ('parked', 'failed') THEN '{"reason": "the form did not move on"}'::jsonb ELSE '{}' END, a.updated_at
			FROM generate_series(1, 5) n CROSS JOIN applications a`,
		`INSERT INTO mail_log (user_id, kind, at, result) SELECT id, 'new_jobs', now() - n * interval '1 day', 'sent' FROM users CROSS JOIN generate_series(1, 10) n`,
		`INSERT INTO operator_log (at, source, code, subject) SELECT now() - random() * interval '90 days', 'console', 'admin.user_enabled', id FROM users`,
		`INSERT INTO river_job (args, kind, max_attempts, state, finalized_at, attempt) SELECT '{}', (ARRAY['match', 'watch', 'mail_send', 'application_plan_slot'])[1 + n % 4], 1, 'completed', now() - random() * interval '1 day', 1 FROM generate_series(1, 60000) n`,
	} {
		if err := db.InSystemTx(ctx, owner, func(tx pgx.Tx) error { _, err := tx.Exec(ctx, query); return err }); err != nil {
			t.Fatalf("%s: %v", query, err)
		}
	}
	if _, err := owner.Exec(ctx, "VACUUM ANALYZE"); err != nil {
		t.Fatal(err)
	}

	base, _ := url.Parse("https://jobs.example.org")
	cfg := config.Config{PublicURL: base, SignUp: "closed", TimeZone: time.UTC}
	ops := newOperator(cfg, pool, nil)
	ops.AddFigures(jobFigures(pool))
	if err := ops.CountDays(ctx); err != nil {
		t.Fatal(err)
	}
	if _, err := owner.Exec(ctx, "ANALYZE"); err != nil {
		t.Fatal(err)
	}
	ids := identity.NewService(identitystore.New(pool), nil, base)
	link, _, err := ids.Invite(ctx, identity.InviteRequest{Email: "operator@example.org", Role: identity.RoleOwner})
	if err != nil {
		t.Fatal(err)
	}
	_, session, err := ids.AcceptInvitation(ctx, link[strings.LastIndex(link, "/")+1:], "Operator", "en")
	if err != nil {
		t.Fatal(err)
	}
	var customer, app uuid.UUID
	var source string
	if err := db.InSystemTx(ctx, pool, func(tx pgx.Tx) error {
		if _, err := tx.Exec(ctx, "UPDATE sessions SET method = 'passkey'"); err != nil {
			return err
		}
		return tx.QueryRow(ctx, "SELECT (SELECT id FROM users WHERE email = 'person77@example.org'), (SELECT id FROM applications WHERE state = 'failed' LIMIT 1), (SELECT id::text FROM boards WHERE slug = 'firma50')").Scan(&customer, &app, &source)
	}); err != nil {
		t.Fatal(err)
	}
	mux := http.NewServeMux()
	(&web.Server{Identity: ids, Operator: ops, Ops: adminOps{pool: pool}, System: systemFacts{pool: pool, cfg: cfg}, TimeZone: time.UTC, Logger: slog.New(slog.DiscardHandler)}).Register(mux)

	for _, path := range []string{"/admin", "/admin/customers", "/admin/customers?q=person77", "/admin/customers?state=help", "/admin/customers?sort=sent", "/admin/customers/" + customer.String(), "/admin/search?q=firma",
		"/admin/applications", "/admin/applications?system=workday&days=30", "/admin/applications/" + app.String(), "/admin/jobs", "/admin/jobs/sources", "/admin/jobs/sources?q=firma+77", "/admin/jobs/sources?after=4900", "/admin/jobs/sources/" + source,
		"/admin/jobs/crawler", "/admin/operation", "/admin/operation/errors", "/admin/operation/mails", "/admin/money", "/admin/settings", "/admin/log", "/admin/log?q=person77"} {
		var took []time.Duration
		for range 30 {
			r := httptest.NewRequestWithContext(context.WithoutCancel(ctx), http.MethodGet, "https://jobs.example.org"+path, nil)
			r.AddCookie(&http.Cookie{Name: web.SessionCookie, Value: string(session)})
			w := httptest.NewRecorder()
			begin := time.Now()
			mux.ServeHTTP(w, r)
			took = append(took, time.Since(begin))
			if w.Code != http.StatusOK {
				t.Fatalf("%s: %d %s", path, w.Code, w.Header().Get("Location"))
			}
		}
		slices.Sort(took)
		p50, p95 := took[len(took)/2], took[len(took)*95/100]
		t.Logf("%-46s p50 %5d ms  p95 %5d ms", path, p50.Milliseconds(), p95.Milliseconds())
		if p50 > 150*time.Millisecond {
			t.Errorf("%s: p50 %v", path, p50)
		}
	}
}
