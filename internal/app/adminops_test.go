package app

import (
	"context"
	"fmt"
	"io"
	"log/slog"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/1xxn/getafjob/internal/platform/db"
	"github.com/1xxn/getafjob/internal/platform/db/dbtest"
	"github.com/1xxn/getafjob/internal/platform/queue"
	"github.com/1xxn/getafjob/internal/web"
)

// The admin pages read runners from runs, boards with their state and the queue by kind and state; a failed job
// goes back to the queue.
func TestAdminOps(t *testing.T) {
	pool := dbtest.AppPool(t)
	ctx := t.Context()
	ins, err := queue.NewInserter(pool, slog.New(slog.NewTextHandler(io.Discard, nil)))
	if err != nil {
		t.Fatal(err)
	}
	ops := adminOps{pool: pool, queue: ins}
	now := time.Now()
	var failed int64
	if err := db.InSystemTx(ctx, pool, func(tx pgx.Tx) error {
		var user uuid.UUID
		if err := tx.QueryRow(ctx, "INSERT INTO users (email) VALUES ('ops@example.org') RETURNING id").Scan(&user); err != nil {
			return err
		}
		var job int64
		if err := tx.QueryRow(ctx, `INSERT INTO jobs (fingerprint, match_key, source, external_id, company, title, url, content_hash,
			first_seen, last_seen) VALUES ('fp-ops', 'k', 'demo', 'fp-ops', 'Muster GmbH', 'Go Developer', 'https://example.org', 'h', $1, $1)
			RETURNING id`, now).Scan(&job); err != nil {
			return err
		}
		var app uuid.UUID
		if err := tx.QueryRow(ctx, `INSERT INTO applications (user_id, job_id, state, created_at, updated_at)
			VALUES ($1, $2, 'running', $3, $3) RETURNING id`, user, job, now).Scan(&app); err != nil {
			return err
		}
		for i, outcome := range []any{nil, "submitted", "parked"} {
			if _, err := tx.Exec(ctx, `INSERT INTO runs (application_id, user_id, runner_id, host, token_hash, leased_at, expires_at,
				finished_at, outcome) VALUES ($1, $2, 'runner-a', 'example.org', $3, $4, $5, $6, $7)`, app, user,
				token(), now.Add(-time.Duration(i)*time.Minute), now.Add(time.Hour),
				map[bool]any{true: nil, false: now}[outcome == nil], outcome); err != nil {
				return err
			}
		}
		if _, err := tx.Exec(ctx, `INSERT INTO boards (ats, slug, company, last_error) VALUES
			('greenhouse', 'muster', 'Muster GmbH', NULL), ('lever', 'beispiel', 'Beispiel AG', 'http 404')`); err != nil {
			return err
		}
		return tx.QueryRow(ctx, `INSERT INTO river_job (args, kind, max_attempts, state, finalized_at, errors, attempt)
			VALUES ('{}', 'admin_ops_test', 1, 'discarded', now(), ARRAY['{"error":"boom","attempt":1}'::jsonb], 1) RETURNING id`).Scan(&failed)
	}); err != nil {
		t.Fatal(err)
	}

	runners, err := ops.Runners(ctx, now)
	if err != nil || len(runners) != 1 || runners[0].ID != "runner-a" || runners[0].Active != 1 || runners[0].Runs24h != 3 ||
		runners[0].Submitted24h != 1 || runners[0].Stopped24h != 1 {
		t.Fatalf("runners = %+v, %v", runners, err)
	}

	list, total, err := ops.Sources(ctx, "", "failing", 10, 0)
	if err != nil || total != 1 || len(list) != 1 || list[0].Slug != "beispiel" || list[0].LastError != "http 404" {
		t.Fatalf("failing = %+v %d %v", list, total, err)
	}
	if list, _, _ := ops.Sources(ctx, "mus%", "", 10, 0); len(list) != 0 {
		t.Errorf("a %% in the search matched as a wildcard: %+v", list)
	}
	if ok, err := ops.SetSourceEnabled(ctx, list0ID(t, ops, "muster"), false); !ok || err != nil {
		t.Fatalf("disable: %v %v", ok, err)
	}
	if list, total, _ := ops.Sources(ctx, "muster", "disabled", 10, 0); total != 1 || len(list) != 1 || list[0].Enabled {
		t.Errorf("disabled = %+v", list)
	}

	if c, err := ops.Tenants(ctx); err != nil || c.Crawl != "" || len(c.Systems) != 0 {
		t.Fatalf("tenants before any index = %+v, %v", c, err)
	}
	if _, err := pool.Exec(ctx, `INSERT INTO ats_tenants (system, supported, tenants, crawl, counted_at) VALUES
		('teamtailor', false, 878, 'CC-MAIN-2026-47', $1), ('greenhouse', true, 6517, 'CC-MAIN-2026-47', $1)`, now); err != nil {
		t.Fatal(err)
	}
	if c, err := ops.Tenants(ctx); err != nil || c.Crawl != "CC-MAIN-2026-47" || len(c.Systems) != 2 ||
		c.Systems[0].System != "greenhouse" || !c.Systems[0].Supported || c.Systems[1].Tenants != 878 {
		t.Fatalf("tenants = %+v, %v", c, err)
	}

	counts, failures, err := ops.Queue(ctx, now)
	if err != nil || len(failures) != 1 || failures[0].ID != failed || failures[0].Error != "boom" {
		t.Fatalf("queue = %+v %+v %v", counts, failures, err)
	}
	if err := ops.Retry(ctx, failed); err != nil {
		t.Fatal(err)
	}
	if row, err := ins.JobGet(context.WithoutCancel(ctx), failed); err != nil || row.State == "discarded" {
		t.Errorf("after retry: %v %v", row, err)
	}
}

// The detection lag counts jobs published and first seen in the window, per system and for the slowest boards (#718).
func TestAdminLag(t *testing.T) {
	pool := dbtest.AppPool(t)
	ctx := t.Context()
	ops := adminOps{pool: pool}
	now := time.Now()
	jobs := []struct {
		source string
		lag    time.Duration
		posted time.Duration // before now
	}{
		{"greenhouse:muster", 10 * time.Minute, time.Hour},
		{"greenhouse:muster", 20 * time.Minute, time.Hour},
		{"greenhouse:muster", 30 * time.Minute, time.Hour},
		{"greenhouse:beispiel", 2 * time.Hour, 3 * time.Hour},
		{"lever:acme", 5 * time.Hour, 6 * time.Hour},
		{"lever:acme", 0, 30 * 24 * time.Hour}, // published before the window: a board read for the first time
	}
	if err := db.InSystemTx(ctx, pool, func(tx pgx.Tx) error {
		for i, j := range jobs {
			posted := now.Add(-j.posted)
			fp := "lag-" + strconv.Itoa(i)
			if _, err := tx.Exec(ctx, `INSERT INTO jobs (fingerprint, match_key, source, external_id, company, title, url,
				content_hash, first_seen, last_seen, posted_at, found_by)
				VALUES ($1, $1, $2, $1, 'Muster GmbH', 'Go Developer', 'https://example.org', 'h', $3, $3, $4, $2)`,
				fp, j.source, posted.Add(j.lag), posted); err != nil {
				return err
			}
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	systems, slowest, err := ops.Lag(ctx, now.AddDate(0, 0, -7))
	if err != nil || len(systems) != 2 || systems[0].Source != "lever" || systems[0].Jobs != 1 ||
		systems[0].Median != 5*time.Hour || systems[1].Source != "greenhouse" || systems[1].Jobs != 4 {
		t.Fatalf("systems = %+v, %v", systems, err)
	}
	if m := systems[1].Median; m != 25*time.Minute {
		t.Errorf("greenhouse median = %v, want 25m", m)
	}
	if len(slowest) != 1 || slowest[0].Source != "greenhouse:muster" || slowest[0].Median != 20*time.Minute {
		t.Errorf("slowest = %+v, want greenhouse:muster alone (3 jobs)", slowest)
	}
}

// Server runners send the applications of everyone without a home runner or the extension from one address (#620).
func TestServerRunnerUsers(t *testing.T) {
	pool := dbtest.AppPool(t)
	ctx := t.Context()
	ops := adminOps{pool: pool}
	now := time.Now()
	if err := db.InSystemTx(ctx, pool, func(tx pgx.Tx) error {
		var job int64
		if err := tx.QueryRow(ctx, `INSERT INTO jobs (fingerprint, match_key, source, external_id, company, title, url, content_hash,
			first_seen, last_seen) VALUES ('fp-ip', 'k', 'demo', 'fp-ip', 'Muster GmbH', 'Go Developer', 'https://example.org', 'h', $1, $1)
			RETURNING id`, now).Scan(&job); err != nil {
			return err
		}
		for i, c := range []struct {
			choice string // "" = no settings: the server runner
			ago    time.Duration
		}{{"", time.Hour}, {"server", 2 * time.Hour}, {"home_runner", time.Hour}, {"", 40 * 24 * time.Hour}} {
			var user uuid.UUID
			if err := tx.QueryRow(ctx, "INSERT INTO users (email) VALUES ($1) RETURNING id",
				"ip"+strconv.Itoa(i)+"@example.org").Scan(&user); err != nil {
				return err
			}
			if c.choice != "" {
				if _, err := tx.Exec(ctx, `INSERT INTO autonomy_settings (user_id, runner_choice, updated_at) VALUES ($1, $2, $3)`,
					user, c.choice, now); err != nil {
					return err
				}
			}
			var app uuid.UUID
			if err := tx.QueryRow(ctx, `INSERT INTO applications (user_id, job_id, state, created_at, updated_at)
				VALUES ($1, $2, 'running', $3, $3) RETURNING id`, user, job, now).Scan(&app); err != nil {
				return err
			}
			at := now.Add(-c.ago)
			if _, err := tx.Exec(ctx, `INSERT INTO runs (application_id, user_id, runner_id, host, token_hash, leased_at, expires_at)
				VALUES ($1, $2, 'runner-a', 'example.org', $3, $4, $5)`, app, user, token(), at, at.Add(time.Hour)); err != nil {
				return err
			}
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	if n, err := ops.ServerRunnerUsers(ctx, now.AddDate(0, 0, -30)); err != nil || n != 2 {
		t.Errorf("server runner users = %d, %v; want 2 (home runner and old runs left out)", n, err)
	}
}

// token is a random 32 byte hash for a run.
func token() []byte {
	a, b := uuid.New(), uuid.New()
	return append(a[:], b[:]...)
}

func list0ID(t *testing.T, ops adminOps, slug string) int64 {
	t.Helper()
	list, _, err := ops.Sources(t.Context(), slug, "", 1, 0)
	if err != nil || len(list) != 1 {
		t.Fatalf("source %s: %v %v", slug, list, err)
	}
	return list[0].ID
}

// Fixed sources are the last full crawl's sources without a board prefix (and Apple by country): a failing or empty
// one first, then by name; a watch pass does not count (#768).
func TestFixedSources(t *testing.T) {
	pool := dbtest.AppPool(t)
	ctx := t.Context()
	ops := adminOps{pool: pool}
	now := time.Now()
	if err := db.InSystemTx(ctx, pool, func(tx pgx.Tx) error {
		if _, err := tx.Exec(ctx, `INSERT INTO crawl_runs (started_at, finished_at, sources, errors, watch) VALUES
			($1, $1, ARRAY['amazon', 'apple:germany-DEU', 'greenhouse:acme', 'google'], '{"google": "http_500"}', false),
			($1, NULL, ARRAY['ibm'], '{}', false),
			($1, $1, ARRAY['linkedin'], '{}', true)`, now); err != nil {
			return err
		}
		for i, src := range []string{"amazon", "amazon", "greenhouse:acme"} {
			fp := "fixed-" + strconv.Itoa(i)
			if _, err := tx.Exec(ctx, `INSERT INTO jobs (fingerprint, match_key, source, external_id, company, title, url,
				content_hash, first_seen, last_seen) VALUES ($1, $1, $2, $1, 'Muster GmbH', 'Go Developer',
				'https://example.org', 'h', $3, $3)`, fp, src, now); err != nil {
				return err
			}
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	got, err := ops.FixedSources(ctx)
	if err != nil {
		t.Fatal(err)
	}
	var names []string
	for _, f := range got {
		names = append(names, fmt.Sprintf("%s:%d:%s", f.Name, f.Open, f.Error))
	}
	if want := "apple:germany-DEU:0: google:0:http_500 amazon:2:"; strings.Join(names, " ") != want {
		t.Errorf("fixed sources %v, want %s", names, want)
	}
}

// The views of the sources page: a gone board counts as gone, not as failing; pages follow each other.
func TestSourceViews(t *testing.T) {
	pool := dbtest.AppPool(t)
	ctx := t.Context()
	ops := adminOps{pool: pool}
	if err := db.InSystemTx(ctx, pool, func(tx pgx.Tx) error {
		_, err := tx.Exec(ctx, `INSERT INTO boards (ats, slug, company, config, origin, it_state, last_error, enabled) VALUES
			('greenhouse', 'katalog', 'Katalog GmbH', '{}', 'admin', 'it', NULL, true),
			('greenhouse', 'tot', '', '{}', 'enumerated', 'gone', 'http_404', true),
			('greenhouse', 'kaputt', '', '{}', 'enumerated', 'unknown', 'http_429', true),
			('greenhouse', 'leer', '', '{}', 'enumerated', 'none', NULL, true)`)
		return err
	}); err != nil {
		t.Fatal(err)
	}
	c, err := ops.SourceCounts(ctx)
	if err != nil || c != (web.SourceCounts{All: 4, Catalog: 1, IT: 1, None: 1, Unknown: 1, Gone: 1, Failing: 1}) {
		t.Fatalf("counts %+v, %v", c, err)
	}
	if list, total, err := ops.Sources(ctx, "", "failing", 10, 0); err != nil || total != 1 || list[0].Slug != "kaputt" {
		t.Errorf("failing %+v (%d), %v", list, total, err)
	}
	first, total, _ := ops.Sources(ctx, "", "all", 2, 0)
	second, _, _ := ops.Sources(ctx, "", "all", 2, 2)
	if total != 4 || len(first) != 2 || len(second) != 2 || first[0].Slug != "katalog" || first[1].Slug != "kaputt" {
		t.Errorf("pages %+v %+v of %d", first, second, total)
	}
}

// The live panel lists the Workday data centers with boards with IT jobs: how many, the oldest read (zero while one
// was never read) and what the newest run reported of their lanes (#802).
func TestCrawlLanes(t *testing.T) {
	pool := dbtest.AppPool(t)
	ctx := t.Context()
	ops := adminOps{pool: pool}
	now := time.Now().UTC().Truncate(time.Second)
	if err := db.InSystemTx(ctx, pool, func(tx pgx.Tx) error {
		_, err := tx.Exec(ctx, `INSERT INTO boards (ats, slug, company, config, origin, it_state, watched_at, last_crawled_at) VALUES
			('workday', 'a', '', '{"host": "a.wd5.myworkdayjobs.com", "site": "X"}', 'admin', 'it', $1, $1),
			('workday', 'b', '', '{"host": "b.wd5.myworkdayjobs.com", "site": "X"}', 'admin', 'it', NULL, $2),
			('workday', 'c', '', '{"host": "c.wd3.myworkdayjobs.com", "site": "X"}', 'admin', 'it', NULL, NULL),
			('workday', 'd', '', '{"host": "d.wd3.myworkdayjobs.com", "site": "X"}', 'admin', 'none', NULL, NULL),
			('greenhouse', 'e', '', '{}', 'admin', 'it', NULL, NULL)`, now.Add(-2*time.Hour), now.Add(-time.Hour))
		if err != nil {
			return err
		}
		_, err = tx.Exec(ctx, `INSERT INTO crawl_runs (started_at, watch, progress) VALUES ($1, true, $2)`, now,
			`{"run": 1, "kind": "watch", "lanes": [{"lane": "wd5", "requests": 9, "checks": 1}]}`)
		return err
	}); err != nil {
		t.Fatal(err)
	}
	a, err := ops.CrawlActivity(ctx, now)
	if err != nil || len(a.Lanes) != 2 {
		t.Fatalf("lanes %+v, %v", a.Lanes, err)
	}
	wd3, wd5 := a.Lanes[0], a.Lanes[1]
	if wd3.Lane != "wd3" || wd3.Boards != 1 || !wd3.Oldest.IsZero() || wd3.Requests != 0 {
		t.Errorf("wd3 %+v", wd3)
	}
	if wd5.Lane != "wd5" || wd5.Boards != 2 || !wd5.Oldest.Equal(now.Add(-2*time.Hour)) || wd5.Requests != 9 || wd5.Checks != 1 {
		t.Errorf("wd5 %+v", wd5)
	}
}
