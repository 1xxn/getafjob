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

	"github.com/1xxn/getafjob/internal/operator"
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

	if l, err := ops.Load(ctx, now); err != nil || l.Runs != 2 || l.Customers != 1 {
		t.Fatalf("load = %+v, %v", l, err)
	}
	if parts, err := ops.Parts(ctx); err != nil || parts["test-app"] == 0 { // the name of the test's own connection
		t.Errorf("parts = %+v, %v", parts, err)
	}

	bad, err := ops.Sources(ctx, web.SourceFilter{View: web.SourcesFailing, Limit: 10})
	if err != nil || bad.Total != 1 || len(bad.Rows) != 1 || bad.Rows[0].Slug != "beispiel" || bad.Rows[0].LastError != "http 404" {
		t.Fatalf("failing = %+v %v", bad, err)
	}
	if p, _ := ops.Sources(ctx, web.SourceFilter{Query: "mus%", Limit: 10}); len(p.Rows) != 0 {
		t.Errorf("a %% in the search matched as a wildcard: %+v", p)
	}
	muster := sourceID(t, ops, "muster")
	if ok, err := ops.ReadNext(ctx, muster, now); !ok || err != nil {
		t.Fatalf("read next: %v %v", ok, err)
	}
	if x, ok, err := ops.Source(ctx, muster, now); !ok || err != nil || x.LastRead != nil || x.Name() != "Muster GmbH" {
		t.Errorf("a source that comes next = %+v %v %v", x, ok, err)
	}
	if ok, err := ops.SetSourceEnabled(ctx, muster, false); !ok || err != nil {
		t.Fatalf("pause: %v %v", ok, err)
	}
	if ok, err := ops.ReadNext(ctx, muster, now); ok || err != nil {
		t.Errorf("a paused source is read: %v %v", ok, err)
	}
	if p, _ := ops.Sources(ctx, web.SourceFilter{Query: "muster", View: web.SourcesOff, Limit: 10}); p.Total != 1 || len(p.Rows) != 1 || p.Rows[0].Enabled {
		t.Errorf("paused = %+v", p)
	}
	if _, ok, err := ops.Source(ctx, 999999, now); ok || err != nil {
		t.Errorf("a source that is not there: %v %v", ok, err)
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

	work, err := ops.Work(ctx, now)
	if err != nil || len(work) != 1 || work[0].Failed != 1 || work[0].Waiting != 0 || !work[0].Oldest.IsZero() {
		t.Fatalf("work = %+v %v", work, err)
	}
	failures, err := ops.Failures(ctx, 5)
	if err != nil || len(failures) != 1 || failures[0].ID != failed || failures[0].Error != "boom" || !failures[0].GivenUp {
		t.Fatalf("failures = %+v %v", failures, err)
	}
	if err := ops.Retry(ctx, failed); err != nil {
		t.Fatal(err)
	}
	if row, err := ins.JobGet(context.WithoutCancel(ctx), failed); err != nil || row.State == "discarded" {
		t.Errorf("after retry: %v %v", row, err)
	}
	if work, err := ops.Work(ctx, time.Now()); err != nil || work[0].Waiting != 1 || work[0].Oldest.IsZero() {
		t.Errorf("work after retry = %+v %v", work, err)
	}
	if err := ops.PlanNow(ctx); err != nil {
		t.Error(err)
	}

	f, err := jobFigures(pool)(ctx, now.Add(-time.Hour), now.Add(time.Hour))
	if err != nil || f[operator.FigureJobsNew] != 1 || f[operator.FigureJobsOpen] != 1 {
		t.Errorf("figures of today = %v, %v", f, err)
	}
	f, err = jobFigures(pool)(ctx, now.Add(-49*time.Hour), now.Add(-25*time.Hour))
	if _, known := f[operator.FigureJobsOpen]; err != nil || known {
		t.Errorf("a past day has a state: %v, %v", f, err)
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

// token is a random 32 byte hash for a run.
func token() []byte {
	a, b := uuid.New(), uuid.New()
	return append(a[:], b[:]...)
}

func sourceID(t *testing.T, ops adminOps, slug string) int64 {
	t.Helper()
	p, err := ops.Sources(t.Context(), web.SourceFilter{Query: slug, Limit: 1})
	if err != nil || len(p.Rows) != 1 {
		t.Fatalf("source %s: %+v %v", slug, p, err)
	}
	return p.Rows[0].ID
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
	if err != nil || c[web.SourcesAll] != 4 || c[web.SourcesOwn] != 1 || c[web.SourcesActive] != 1 || c[web.SourcesQuiet] != 1 || c[web.SourcesNew] != 1 || c[web.SourcesGone] != 1 || c[web.SourcesFailing] != 1 || c[web.SourcesOff] != 0 {
		t.Fatalf("counts %+v, %v", c, err)
	}
	if p, err := ops.Sources(ctx, web.SourceFilter{View: web.SourcesFailing, Limit: 10}); err != nil || p.Total != 1 || p.Rows[0].Slug != "kaputt" {
		t.Errorf("failing %+v, %v", p, err)
	}
	first, err := ops.Sources(ctx, web.SourceFilter{View: web.SourcesAll, Limit: 3})
	if err != nil || first.Total != 4 || len(first.Rows) != 3 || first.Rows[0].Slug != "kaputt" || first.Next == "" {
		t.Fatalf("first page %+v, %v", first, err)
	}
	second, err := ops.Sources(ctx, web.SourceFilter{View: web.SourcesAll, Limit: 3, Cursor: first.Next})
	if err != nil || len(second.Rows) != 1 || second.Rows[0].Slug != "tot" || second.Next != "" {
		t.Errorf("second page %+v, %v", second, err)
	}
	if list, err := ops.Systems(ctx); err != nil || len(list) != 1 || list[0] != "greenhouse" {
		t.Errorf("systems %v, %v", list, err)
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
