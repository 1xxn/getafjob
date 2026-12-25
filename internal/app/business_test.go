package app

import (
	"testing"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/1xxn/getafjob/internal/billing"
	"github.com/1xxn/getafjob/internal/platform/db"
	"github.com/1xxn/getafjob/internal/platform/db/dbtest"
)

// The numbers count what they say: agents that are on, what the forms took, what went out without a question, and
// what waits too long.
func TestBusiness(t *testing.T) {
	pool := dbtest.AppPool(t)
	ctx, now := t.Context(), time.Now()
	if b, err := business(ctx, pool, now); err != nil || b.Accounts != 0 {
		t.Fatalf("empty instance: %+v, %v", b, err)
	}
	err := db.InSystemTx(ctx, pool, func(tx pgx.Tx) error {
		for _, q := range []string{
			`INSERT INTO users (email, created_at, last_seen_at) VALUES ('a@example.org', now() - interval '60 days', now()), ('b@example.org', now(), now())`,
			`INSERT INTO autonomy_settings (user_id, level, daily_limit, updated_at) SELECT id, 'autonomous', 10, now() FROM users WHERE email = 'a@example.org'`,
			`INSERT INTO autonomy_settings (user_id, level, daily_limit, updated_at, paused_at) SELECT id, 'autonomous', 10, now(), now() FROM users WHERE email = 'b@example.org'`,
			`INSERT INTO jobs (id, fingerprint, match_key, source, external_id, company, title, url, content_hash, first_seen, last_seen) OVERRIDING SYSTEM VALUE
				SELECT n, 'fp' || n, 'k' || n, 'demo', 'x' || n, 'Muster GmbH', 'Engineer', 'https://example.org', 'h', now(), now() FROM generate_series(1, 5) n`,
			// One sent alone, one after a question, one failed, one overdue, one overdue of the paused user.
			`INSERT INTO applications (id, user_id, job_id, state, created_at, updated_at, start_at)
				SELECT ('00000000-0000-7000-8000-00000000000' || n)::uuid, u.id, n, s, now() - interval '1 day', now(), now() - interval '5 hours'
				FROM (VALUES (1, 'submitted', 'a'), (2, 'submitted', 'a'), (3, 'failed', 'a'), (4, 'queued', 'a'), (5, 'queued', 'b')) x (n, s, who)
				JOIN users u ON u.email = x.who || '@example.org'`,
			`INSERT INTO submit_attempts (application_id, user_id, started_at, outcome) SELECT id, user_id, now() - interval '1 hour', 'submitted' FROM applications WHERE state = 'submitted'`,
			`INSERT INTO application_events (application_id, user_id, event, from_state, to_state, actor, at)
				SELECT id, user_id, 'x', 'running', 'needs_input', 'runner', now() FROM applications WHERE job_id = 2`,
			`INSERT INTO runs (id, application_id, user_id, runner_id, host, token_hash, leased_at, expires_at, finished_at, outcome, adapter)
				SELECT id, id, user_id, 'r', 'example.org', decode(md5(id::text) || md5(id::text), 'hex'), now(), now(), now(), CASE state WHEN 'submitted' THEN 'submitted' ELSE 'guard' END, 'lever'
				FROM applications WHERE state IN ('submitted', 'failed')`,
			`INSERT INTO backups (finished_at, bytes) VALUES (now() - interval '2 hours', 1)`,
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
	b, err := business(ctx, pool, now.Add(time.Second))
	if err != nil {
		t.Fatal(err)
	}
	if b.Accounts != 2 || b.New != 1 || b.Agents != 1 || b.SentWeek != 2 || b.SentLately != 2 || b.Senders != 1 || b.Alone != 1 || b.Overdue != 1 {
		t.Errorf("numbers %+v", b)
	}
	if len(b.Forms) != 1 || b.Forms[0].Sent != 2 || b.Forms[0].Failed != 1 {
		t.Errorf("forms %+v", b.Forms)
	}
	m, err := measure(ctx, pool, &billing.Service{}, now)
	if err != nil || len(m["getafjob.backup.age"]) != 1 || m["getafjob.backup.age"][0].value < 7000 || m["getafjob.applications.overdue"][0].value != 1 {
		t.Fatalf("gauges %+v, %v", m, err)
	}
}
