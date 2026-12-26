package db_test

import (
	"context"
	"database/sql"
	"errors"
	"testing"
	"time"

	"github.com/pressly/goose/v3"

	"github.com/1xxn/getafjob/db/migrations"
	"github.com/1xxn/getafjob/internal/platform/config"
	"github.com/1xxn/getafjob/internal/platform/db"
	"github.com/1xxn/getafjob/internal/platform/db/dbtest"
)

func TestMigrateAndReadiness(t *testing.T) {
	url := dbtest.Start(t)
	var pw config.Secret
	ctx, cancel := context.WithTimeout(t.Context(), 2*time.Minute)
	defer cancel()

	pool, err := db.Open(ctx, url, pw, "getafjob-test")
	if err != nil {
		t.Fatal(err)
	}
	defer pool.Close()
	if err := db.Ping(pool)(ctx); err != nil {
		t.Fatalf("ping: %v", err)
	}
	if err := db.SchemaCurrent(pool)(ctx); err == nil {
		t.Fatal("fresh database must report pending migrations")
	}

	applied, err := db.Migrate(ctx, pool)
	if err != nil {
		t.Fatalf("migrate: %v", err)
	}
	if len(applied) == 0 {
		t.Fatal("no migration applied")
	}
	if err := db.SchemaCurrent(pool)(ctx); err != nil {
		t.Fatalf("schema not current after migrate: %v", err)
	}
	again, err := db.Migrate(ctx, pool)
	if err != nil || len(again) != 0 {
		t.Fatalf("second migrate: %v, %v", again, err)
	}

	var ext string
	if err := pool.QueryRow(ctx, "SELECT extname FROM pg_extension WHERE extname = 'pg_trgm'").Scan(&ext); err != nil {
		t.Fatalf("pg_trgm missing: %v", err)
	}
}

// An update never makes an instance send on its own: who had the old "autonomous", which asked before nearly every
// submit, goes on being asked.
func TestAutopilotIsNotTurnedOnByAnUpdate(t *testing.T) {
	url := dbtest.Start(t)
	ctx, cancel := context.WithTimeout(t.Context(), 2*time.Minute)
	defer cancel()
	sqlDB, err := sql.Open("pgx", url.Reveal())
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = sqlDB.Close() }()
	p, err := goose.NewProvider(goose.DialectPostgres, sqlDB, migrations.FS, goose.WithDisableGlobalRegistry(true))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := p.UpTo(ctx, 66); err != nil {
		t.Fatal(err)
	}
	for _, level := range []string{"suggest", "approve", "autonomous"} {
		if _, err := sqlDB.ExecContext(ctx, `WITH u AS (INSERT INTO users (email) VALUES ($1 || '@example.org') RETURNING id)
			INSERT INTO autonomy_settings (user_id, level, min_score, daily_limit, updated_at) SELECT id, $1, 80, 5, now() FROM u`, level); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := p.Up(ctx); err != nil {
		t.Fatal(err)
	}
	for was, want := range map[string]string{"suggest": "suggest", "approve": "approve", "autonomous": "approve"} {
		var got string
		if err := sqlDB.QueryRowContext(ctx, `SELECT s.level FROM autonomy_settings s JOIN users u ON u.id = s.user_id
			WHERE u.email = $1`, was+"@example.org").Scan(&got); err != nil || got != want {
			t.Errorf("%s became %q, want %q (%v)", was, got, want, err)
		}
	}
}

// Contracts from before the passes, codes and refunds go on, and the way back works with data in the tables.
func TestMoneyMigrationsKeepContracts(t *testing.T) {
	url := dbtest.Start(t)
	ctx, cancel := context.WithTimeout(t.Context(), 2*time.Minute)
	defer cancel()
	sqlDB, err := sql.Open("pgx", url.Reveal())
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = sqlDB.Close() }()
	p, err := goose.NewProvider(goose.DialectPostgres, sqlDB, migrations.FS, goose.WithDisableGlobalRegistry(true))
	if err != nil {
		t.Fatal(err)
	}
	const before = 93
	if _, err := p.UpTo(ctx, before); err != nil {
		t.Fatal(err)
	}
	if _, err := sqlDB.ExecContext(ctx, `SET app.system = 'on';
		INSERT INTO users (id, email) VALUES ('00000000-0000-4000-8000-000000000001', 'max@example.org');
		INSERT INTO audit_events (user_id, actor, code, params) SELECT id, 'user', 'identity.terms_accepted', '{"version": "2026-12-24"}' FROM users;
		INSERT INTO billing_orders (id, user_id, plan, price_cents, terms_version, start_now_at, created_at, completed_at, plan_version)
			SELECT gen_random_uuid(), id, 'plus', 1900, '2026-12-24', now(), now(), now(), 1 FROM users;
		INSERT INTO billing_subscriptions (user_id, subscription_id, plan, granted, price_cents, status, started_at, period_start, period_end, synced_at, granted_version)
			SELECT id, 'sub_1', 'plus', 'plus', 1900, 'active', now(), now(), now() + interval '1 month', now(), 1 FROM users`); err != nil {
		t.Fatal(err)
	}
	for range 2 {
		if _, err := p.Up(ctx); err != nil {
			t.Fatal(err)
		}
		var cents, terms int
		if err := sqlDB.QueryRowContext(ctx, "SELECT (SELECT sum(month_cents) FROM billing_subscriptions), (SELECT count(*) FROM terms_accepted)").Scan(&cents, &terms); err != nil || cents != 1900 || terms != 1 {
			t.Fatalf("%d cents a month, %d agreed, %v", cents, terms, err)
		}
		if _, err := sqlDB.ExecContext(ctx, `SET app.system = 'on';
			INSERT INTO user_plans (user_id, per_month, until, updated_at, source) SELECT id, 60, now(), now(), 'coupon' FROM users ON CONFLICT DO NOTHING`); err != nil {
			t.Fatal(err)
		}
		if _, err := p.DownTo(ctx, before); err != nil {
			t.Fatal(err)
		}
	}
}

func TestPasswordOverridesURL(t *testing.T) {
	url := dbtest.Start(t)
	ctx := t.Context()
	// A wrong password in GETAFJOB_DATABASE_PASSWORD overrides the right one in the URL → ping fails.
	pool, err := db.Open(ctx, url, "wrong", "getafjob-test")
	if err != nil {
		t.Fatal(err)
	}
	defer pool.Close()
	if err := pool.Ping(ctx); err == nil {
		t.Fatal("ping with wrong password succeeded")
	}
}

func TestOpenRejectsMissingAndBrokenURL(t *testing.T) {
	if _, err := db.Open(t.Context(), "", "", "x"); !errors.Is(err, db.ErrNoDatabase) {
		t.Fatalf("err = %v", err)
	}
	if _, err := db.Open(t.Context(), "postgres://u:hunter2@h:notaport/db", "", "x"); err == nil ||
		err.Error() != "cannot parse GETAFJOB_DATABASE_URL" {
		t.Fatalf("err = %v", err)
	}
}
