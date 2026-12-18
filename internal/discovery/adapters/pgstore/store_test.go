package pgstore_test

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strconv"
	"sync/atomic"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/1xxn/getafjob/internal/discovery"
	"github.com/1xxn/getafjob/internal/discovery/adapters/pgstore"
	"github.com/1xxn/getafjob/internal/platform/db/dbtest"
)

type source struct {
	name  string
	batch discovery.Batch
	err   error
}

func (s *source) Name() string { return s.name }

func (s *source) Fetch(context.Context) (discovery.Batch, error) { return s.batch, s.err }

func posting(src, id, company, title, location string) discovery.Posting {
	return discovery.Posting{
		Source: src, ExternalID: id, Company: company, Title: title, Location: location,
		URL: "https://jobs.example.org/" + src + "/" + id, ApplyURL: "https://jobs.example.org/" + src + "/" + id + "/apply",
		Description: "Build things with Max Mustermann.", Posted: "2026-11-01",
	}
}

type job struct {
	Status, Source, Title, URL, ApplyURL string
	AltURLs                              []string
}

func load(t *testing.T, pool *pgxpool.Pool, src, id string) (job, bool) {
	t.Helper()
	var j job
	err := pool.QueryRow(context.Background(),
		"SELECT status, source, title, url, apply_url, alt_urls FROM jobs WHERE fingerprint = $1",
		discovery.Fingerprint(src, id)).Scan(&j.Status, &j.Source, &j.Title, &j.URL, &j.ApplyURL, &j.AltURLs)
	if err != nil {
		return job{}, false
	}
	return j, true
}

func mustLoad(t *testing.T, pool *pgxpool.Pool, src, id string) job {
	t.Helper()
	j, ok := load(t, pool, src, id)
	if !ok {
		t.Fatalf("job %s/%s not found", src, id)
	}
	return j
}

func changes(t *testing.T, pool *pgxpool.Pool, src, id string) []string {
	t.Helper()
	rows, err := pool.Query(context.Background(),
		`SELECT s.change FROM job_snapshots s JOIN jobs j ON j.id = s.job_id WHERE j.fingerprint = $1 ORDER BY s.id`,
		discovery.Fingerprint(src, id))
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	var out []string
	for rows.Next() {
		var c string
		if err := rows.Scan(&c); err != nil {
			t.Fatal(err)
		}
		out = append(out, c)
	}
	return out
}

func equal(a, b []string) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}

func TestCrawl(t *testing.T) {
	pool := dbtest.AppPool(t)
	ctx := context.Background()
	now := time.Date(2026, 11, 5, 12, 0, 0, 0, time.UTC)
	// One source at a time: sources are stored as they answer (#757), and this test wants the company board first.
	svc := discovery.NewService(pgstore.New(pool)).WithClock(func() time.Time { return now }).WithParallelism(1)

	acme := &source{name: "greenhouse:acme", batch: discovery.Batch{Complete: true, Postings: []discovery.Posting{
		posting("greenhouse:acme", "1", "ACME GmbH", "Backend Engineer (m/w/d)", "Berlin"),
		posting("greenhouse:acme", "2", "ACME GmbH", "Site Reliability Engineer", "Hamburg"),
	}}}
	board := &source{name: "arbeitnow", batch: discovery.Batch{Postings: []discovery.Posting{
		posting("arbeitnow", "a1", "Acme", "Backend Engineer", "Berlin"),         // copy of acme 1
		posting("arbeitnow", "a2", "Globex AG", "Data Engineer (f/m/d)", "Köln"), // only here
		posting("arbeitnow", "a3", "Initech", "Platform Engineer", "München"),
		posting("arbeitnow", "a4", "Initech", "Platform Engineer", "München"), // reposted under a new ID
		{Source: "arbeitnow", ExternalID: "bad"},                              // invalid
	}}}

	// Crawl 1: new jobs; job-board copies of company jobs are duplicates.
	rep, err := svc.Crawl(ctx, []discovery.Source{acme, board})
	if err != nil {
		t.Fatal(err)
	}
	if rep.Stats.Changes[discovery.ChangeNew] != 4 || rep.Stats.Duplicates != 2 || rep.Stats.Invalid != 1 || rep.Stats.Fetched != 7 {
		t.Fatalf("crawl 1 stats = %+v", rep.Stats)
	}
	if _, ok := load(t, pool, "arbeitnow", "a1"); ok {
		t.Fatal("job-board copy stored")
	}

	// Crawl 2: the company board of Globex appears and replaces the job-board entry; acme drops job 1 and renames
	// job 2; a failing source changes nothing.
	acme.batch.Postings = []discovery.Posting{
		posting("greenhouse:acme", "2", "ACME GmbH", "Senior Site Reliability Engineer", "Hamburg"),
	}
	globex := &source{name: "greenhouse:globex", batch: discovery.Batch{Complete: true, Postings: []discovery.Posting{
		posting("greenhouse:globex", "g1", "Globex", "Data Engineer", "Köln"),
	}}}
	globex.batch.Postings[0].ApplyURL = ""
	broken := &source{name: "lever:umbrella", err: &discovery.SourceError{Source: "lever:umbrella", Code: "http_503"}}
	now = now.Add(time.Hour)
	rep, err = svc.Crawl(ctx, []discovery.Source{acme, board, globex, broken})
	if err != nil {
		t.Fatal(err)
	}
	if rep.Errors["lever:umbrella"] != "http_503" {
		t.Fatalf("errors = %v", rep.Errors)
	}
	if rep.Stats.Changes[discovery.ChangeMerged] != 1 || rep.Stats.Changes[discovery.ChangeUpdated] != 1 || rep.Stats.Closed != 1 {
		t.Fatalf("crawl 2 stats = %+v", rep.Stats)
	}
	g := mustLoad(t, pool, "greenhouse:globex", "g1")
	if g.Source != "greenhouse:globex" || g.Status != "open" || g.ApplyURL != "" ||
		!equal(g.AltURLs, []string{"https://jobs.example.org/arbeitnow/a2"}) {
		t.Fatalf("merged job = %+v", g)
	}
	if got := changes(t, pool, "greenhouse:globex", "g1"); !equal(got, []string{"new", "merged"}) {
		t.Fatalf("globex snapshots = %v", got)
	}
	if j := mustLoad(t, pool, "greenhouse:acme", "1"); j.Status != "closed" {
		t.Fatalf("acme 1 = %+v, want closed (complete source)", j)
	}
	if j := mustLoad(t, pool, "greenhouse:acme", "2"); j.Title != "Senior Site Reliability Engineer" {
		t.Fatalf("acme 2 = %+v", j)
	}

	// Crawl 3: a capped source closes unlisted jobs only after StaleAfter.
	board.batch.Postings = nil
	now = now.Add(24 * time.Hour)
	if _, err := svc.Crawl(ctx, []discovery.Source{board}); err != nil {
		t.Fatal(err)
	}
	if j := mustLoad(t, pool, "arbeitnow", "a3"); j.Status != "open" {
		t.Fatalf("a3 closed after one day: %+v", j)
	}
	now = now.Add(discovery.StaleAfter)
	rep, err = svc.Crawl(ctx, []discovery.Source{board})
	if err != nil {
		t.Fatal(err)
	}
	if j := mustLoad(t, pool, "arbeitnow", "a3"); j.Status != "closed" || rep.Stats.Closed != 1 {
		t.Fatalf("a3 = %+v, closed = %d", j, rep.Stats.Closed)
	}

	// Crawl 4: a closed job that comes back is reopened; an unchanged one records nothing.
	acme.batch.Postings = append(acme.batch.Postings, posting("greenhouse:acme", "1", "ACME GmbH", "Backend Engineer (m/w/d)", "Berlin"))
	now = now.Add(time.Hour)
	rep, err = svc.Crawl(ctx, []discovery.Source{acme})
	if err != nil {
		t.Fatal(err)
	}
	if rep.Stats.Changes[discovery.ChangeReopened] != 1 || rep.Stats.Changes[discovery.ChangeUnchanged] != 1 {
		t.Fatalf("crawl 4 stats = %+v", rep.Stats)
	}
	if got := changes(t, pool, "greenhouse:acme", "1"); !equal(got, []string{"new", "closed", "reopened"}) {
		t.Fatalf("acme 1 snapshots = %v", got)
	}
	if got := changes(t, pool, "greenhouse:acme", "2"); !equal(got, []string{"new", "updated"}) {
		t.Fatalf("acme 2 snapshots = %v", got)
	}

	var stats, errs []byte
	if err := pool.QueryRow(ctx, "SELECT stats, errors FROM crawl_runs WHERE id = $1", rep.RunID).Scan(&stats, &errs); err != nil {
		t.Fatal(err)
	}
	var st discovery.Stats
	if err := json.Unmarshal(stats, &st); err != nil || st.Changes[discovery.ChangeReopened] != 1 || string(errs) != "{}" {
		t.Fatalf("run = %s %s (%v)", stats, errs, err)
	}
}

type detailed struct {
	source
	calls atomic.Int32
}

func (d *detailed) Details(_ context.Context, p *discovery.Posting) error {
	d.calls.Add(1)
	if p.ExternalID == "broken" {
		return errors.New("http_500")
	}
	p.Description = "Details for " + p.Title
	return nil
}

func TestCrawlLoadsDetailsOnce(t *testing.T) {
	pool := dbtest.AppPool(t)
	ctx := context.Background()
	svc := discovery.NewService(pgstore.New(pool))
	list := func() []discovery.Posting {
		out := []discovery.Posting{
			posting("arbeitsagentur", "10001", "Musterfirma GmbH", "Go Developer", "Berlin, Deutschland"),
			posting("arbeitsagentur", "broken", "Beispiel AG", "Data Analyst", "Bonn, Deutschland"),
		}
		for i := range out {
			out[i].Description = ""
		}
		return out
	}
	src := &detailed{source: source{name: "arbeitsagentur", batch: discovery.Batch{Postings: list()}}}

	rep, err := svc.Crawl(ctx, []discovery.Source{src})
	if err != nil {
		t.Fatal(err)
	}
	if rep.Stats.Details != 1 || rep.Stats.DetailsFailed != 1 || src.calls.Load() != 2 {
		t.Fatalf("crawl 1 stats = %+v, calls = %d", rep.Stats, src.calls.Load())
	}

	src.batch.Postings = list()
	src.calls.Store(0)
	rep, err = svc.Crawl(ctx, []discovery.Source{src})
	if err != nil {
		t.Fatal(err)
	}
	// Only the job without a stored description is asked again; the described one stays unchanged.
	if src.calls.Load() != 1 || rep.Stats.Changes[discovery.ChangeUnchanged] != 2 {
		t.Fatalf("crawl 2 stats = %+v, calls = %d", rep.Stats, src.calls.Load())
	}
	var desc string
	if err := pool.QueryRow(ctx, "SELECT description FROM jobs WHERE fingerprint = $1",
		discovery.Fingerprint("arbeitsagentur", "10001")).Scan(&desc); err != nil || desc != "Details for Go Developer" {
		t.Fatalf("description = %q (%v)", desc, err)
	}
}

// Details stop when DetailBudget is spent; the rest waits for the next crawl (#706).
func TestCrawlDetailBudget(t *testing.T) {
	pool := dbtest.AppPool(t)
	var calls atomic.Int64
	start := time.Date(2026, 12, 4, 12, 0, 0, 0, time.UTC)
	// Every look at the clock is ten minutes later: the budget allows one detail after it is set.
	clock := func() time.Time { return start.Add(time.Duration(calls.Add(1)) * 10 * time.Minute) }
	svc := discovery.NewService(pgstore.New(pool)).WithClock(clock)
	var list []discovery.Posting
	for _, id := range []string{"20001", "20002", "20003"} {
		p := posting("arbeitsagentur", id, "Musterfirma GmbH", "Go Developer "+id, "Berlin, Deutschland")
		p.Description = ""
		list = append(list, p)
	}
	src := &detailed{source: source{name: "arbeitsagentur", batch: discovery.Batch{Postings: list}}}
	rep, err := svc.Crawl(context.Background(), []discovery.Source{src})
	if err != nil {
		t.Fatal(err)
	}
	if rep.Stats.Details != 1 || rep.Stats.DetailsLeft != 2 || src.calls.Load() != 1 {
		t.Fatalf("stats = %+v, calls = %d", rep.Stats, src.calls.Load())
	}
}

func TestCrawlCanceled(t *testing.T) {
	pool := dbtest.AppPool(t)
	ctx, cancel := context.WithCancel(context.Background())
	svc := discovery.NewService(pgstore.New(pool))
	src := &source{name: "greenhouse:acme", batch: discovery.Batch{Complete: true, Postings: []discovery.Posting{
		posting("greenhouse:acme", "1", "ACME GmbH", "Backend Engineer", "Berlin"),
	}}}
	cancel()
	if _, err := svc.Crawl(ctx, []discovery.Source{src}); !errors.Is(err, context.Canceled) {
		t.Fatalf("err = %v, want canceled", err)
	}
}

// cancelingSource cancels the crawl while it is fetched, after the run has started.
type cancelingSource struct {
	source
	cancel context.CancelFunc
}

func (s *cancelingSource) Fetch(ctx context.Context) (discovery.Batch, error) {
	s.cancel()
	return s.source.Fetch(ctx)
}

// A crawl that stops early still finishes its run and says why.
func TestCrawlStoppedFinishesRun(t *testing.T) {
	pool := dbtest.AppPool(t)
	ctx, cancel := context.WithCancel(context.Background())
	st := pgstore.New(pool)
	src := &cancelingSource{source: source{name: "greenhouse:acme", batch: discovery.Batch{Complete: true, Postings: []discovery.Posting{
		posting("greenhouse:acme", "1", "ACME GmbH", "Backend Engineer", "Berlin"),
	}}}, cancel: cancel}
	rep, err := discovery.NewService(st).Crawl(ctx, []discovery.Source{src})
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("err = %v, want canceled", err)
	}
	if active, err := st.ActiveCrawlRun(context.Background(), time.Now().Add(-time.Hour)); err != nil || active != nil {
		t.Fatalf("run still active: %+v, %v", active, err)
	}
	last, err := st.LatestCrawlRun(context.Background())
	if err != nil || last == nil || last.ID != rep.RunID || last.Errors["crawl failed"] != "canceled" {
		t.Fatalf("last run = %+v, %v", last, err)
	}
}

func TestImportBoards(t *testing.T) {
	pool := dbtest.AppPool(t)
	ctx := context.Background()
	st := pgstore.New(pool)
	boards := []discovery.Board{
		{ATS: "greenhouse", Slug: "acme", Company: "ACME"},
		{ATS: "eightfold", Slug: "example.org", Company: "Example", Config: []byte(`{"host":"careers.example.org","api":"v2"}`)},
	}
	if in, up, err := st.ImportBoards(ctx, boards); err != nil || in != 2 || up != 0 {
		t.Fatalf("first import: %d added, %d updated, %v", in, up, err)
	}
	if _, err := pool.Exec(ctx, "UPDATE boards SET enabled = false WHERE slug = 'acme'"); err != nil {
		t.Fatal(err)
	}
	boards[1].Company = "Example Streaming"
	if in, up, err := st.ImportBoards(ctx, boards); err != nil || in != 0 || up != 2 {
		t.Fatalf("second import: %d added, %d updated, %v", in, up, err)
	}
	got, err := st.EnabledBoards(ctx)
	if err != nil || len(got) != 1 || got[0].Company != "Example Streaming" || string(got[0].Config) == "{}" {
		t.Fatalf("enabled = %+v, %v (a disabled board stays disabled)", got, err)
	}
	if _, _, err := st.ImportBoards(ctx, []discovery.Board{{ATS: "taleo", Slug: "x", Company: "X"}}); err == nil {
		t.Fatal("unknown system accepted")
	}
}

// stubbed lists jobs as stubs (a sitemap) and fills them in Details.
type stubbed struct {
	source
	calls atomic.Int32
}

func (s *stubbed) Details(_ context.Context, p *discovery.Posting) error {
	s.calls.Add(1)
	if p.ExternalID == "broken" {
		return errors.New("no_jobposting")
	}
	p.Title, p.Company, p.Location, p.Description = "Software Engineer "+p.ExternalID, "Example Social", "Berlin", "Details"
	if p.ExternalID == "chef" {
		p.Title = "Koch (m/w/d)"
	}
	return nil
}

func TestCrawlStubs(t *testing.T) {
	pool := dbtest.AppPool(t)
	ctx := context.Background()
	now := time.Date(2026, 11, 5, 12, 0, 0, 0, time.UTC)
	svc := discovery.NewService(pgstore.New(pool)).WithClock(func() time.Time { return now })
	stub := func(id string) discovery.Posting {
		return discovery.Posting{Source: "sitemap:example", ExternalID: id, URL: "https://careers.example.com/jobs/" + id, Stub: true}
	}
	src := &stubbed{source: source{name: "sitemap:example", batch: discovery.Batch{Complete: true,
		Postings: []discovery.Posting{stub("1"), stub("2"), stub("broken"), stub("chef")}}}}

	rep, err := svc.Crawl(ctx, []discovery.Source{src})
	if err != nil || rep.Stats.Changes[discovery.ChangeNew] != 2 || rep.Stats.DetailsFailed != 1 || rep.Stats.OutOfScope != 1 ||
		src.calls.Load() != 4 {
		t.Fatalf("crawl 1: stats %+v, calls %d, %v", rep.Stats, src.calls.Load(), err)
	}
	for _, id := range []string{"broken", "chef"} {
		if _, ok := load(t, pool, "sitemap:example", id); ok {
			t.Fatalf("%s stored: no details, or not an IT job", id)
		}
	}
	if o := rep.Outcomes["sitemap:example"]; o != (discovery.SourceOutcome{ITJobs: 2, New: 2, Pending: true}) {
		t.Errorf("outcome = %+v", o)
	}

	src.calls.Store(0)
	now = now.Add(6 * time.Hour)
	rep, err = svc.Crawl(ctx, []discovery.Source{src})
	// Known jobs are only seen again, the job that is not IT is not loaded again; the broken one is asked again,
	// nothing closes.
	if err != nil || rep.Stats.Seen != 2 || rep.Stats.OutOfScope != 1 || src.calls.Load() != 1 || rep.Stats.Closed != 0 ||
		len(rep.Stats.Changes) != 0 {
		t.Fatalf("crawl 2: stats %+v, calls %d, %v", rep.Stats, src.calls.Load(), err)
	}
	var last time.Time
	if err := pool.QueryRow(ctx, "SELECT last_seen FROM jobs WHERE fingerprint = $1",
		discovery.Fingerprint("sitemap:example", "1")).Scan(&last); err != nil || !last.Equal(now) {
		t.Fatalf("last_seen = %v (%v), want %v", last, err, now)
	}

	src.batch.Postings = []discovery.Posting{stub("1")}
	rep, err = svc.Crawl(ctx, []discovery.Source{src})
	if err != nil || rep.Stats.Closed != 1 {
		t.Fatalf("crawl 3: job 2 left the complete sitemap and must close: %+v, %v", rep.Stats, err)
	}
}

func TestBoardChecks(t *testing.T) {
	pool := dbtest.AppPool(t)
	ctx := context.Background()
	st := pgstore.New(pool)
	now := time.Date(2026, 11, 5, 12, 0, 0, 0, time.UTC)
	run, err := st.StartRun(ctx, []string{}, now)
	if err != nil {
		t.Fatal(err)
	}
	for _, p := range []discovery.Posting{
		posting("arbeitnow", "1", "Acme GmbH", "Go Developer", "Berlin"),
		posting("himalayas", "2", "Muster AG", "SRE", "Remote"),
		posting("arbeitsagentur", "3", "Offline", "Ops", "Hamburg"),
		posting("greenhouse:beispiel", "4", "Beispiel", "QA", "Berlin"),
	} {
		if _, _, err := st.Upsert(ctx, run, p, now); err != nil {
			t.Fatal(err)
		}
	}
	keys := func(at time.Time) []string {
		t.Helper()
		hits, err := st.BoardCandidates(ctx, at, 100)
		if err != nil {
			t.Fatal(err)
		}
		var out []string
		for _, h := range hits {
			out = append(out, h.MatchKey)
		}
		slices.Sort(out)
		return out
	}
	if got := keys(now); !equal(got, []string{"acme|go developer", "muster|sre", "offline|ops"}) {
		t.Fatalf("candidates = %v", got)
	}

	if _, _, err := st.ImportBoards(ctx, []discovery.Board{{ATS: "ashby", Slug: "acme", Company: "Acme"}}); err != nil {
		t.Fatal(err)
	}
	added, err := st.RecordBoardChecks(ctx, []discovery.BoardCheck{
		{CompanyKey: "acme", Result: discovery.CheckFound, Board: &discovery.Board{ATS: "ashby", Slug: "ACME", Company: "Acme GmbH"}},
		{CompanyKey: "muster", Result: discovery.CheckFound, Board: &discovery.Board{ATS: "lever", Slug: "muster", Company: "Muster AG"}},
		{CompanyKey: "offline", Result: discovery.CheckError},
	}, now)
	if err != nil || added != 1 {
		t.Fatalf("added = %d, %v (a known slug in other case is not added)", added, err)
	}
	var origin string
	if err := pool.QueryRow(ctx, "SELECT origin FROM boards WHERE ats = 'lever' AND slug = 'muster'").Scan(&origin); err != nil || origin != "discovered" {
		t.Fatalf("origin = %q, %v", origin, err)
	}
	var linked int
	if err := pool.QueryRow(ctx, "SELECT count(*) FROM board_checks WHERE board_id IS NOT NULL").Scan(&linked); err != nil || linked != 2 {
		t.Fatalf("linked checks = %d, %v", linked, err)
	}
	if got := keys(now.Add(time.Hour)); len(got) != 0 {
		t.Errorf("checked companies still candidates: %v", got)
	}
	if got := keys(now.Add(discovery.BoardRetry + time.Minute)); !equal(got, []string{"offline|ops"}) {
		t.Errorf("after a day = %v (only the inconclusive check expires)", got)
	}
	if got := keys(now.Add(discovery.BoardRecheck + time.Minute)); len(got) != 3 {
		t.Errorf("after 30 days = %v", got)
	}
	if _, err := st.RecordBoardChecks(ctx, []discovery.BoardCheck{{CompanyKey: "muster", Result: discovery.CheckNone}}, now); err != nil {
		t.Fatalf("re-recording a check: %v", err)
	}
}

func TestCrawlNotModified(t *testing.T) {
	pool := dbtest.AppPool(t)
	ctx := context.Background()
	now := time.Date(2026, 11, 5, 12, 0, 0, 0, time.UTC)
	svc := discovery.NewService(pgstore.New(pool)).WithClock(func() time.Time { return now })
	v := discovery.Validators{ETag: `W/"1"`}
	acme := &source{name: "greenhouse:acme", batch: discovery.Batch{Complete: true, Validators: v, Postings: []discovery.Posting{
		posting("greenhouse:acme", "1", "ACME", "Backend Engineer", "Berlin"),
		posting("greenhouse:acme", "2", "ACME", "SRE", "Hamburg"),
	}}}
	if rep, err := svc.Crawl(ctx, []discovery.Source{acme}); err != nil || rep.Validators["greenhouse:acme"] != v {
		t.Fatalf("crawl 1: %+v, %v", rep, err)
	}

	// 304: nothing listed, yet nothing closes, and the open jobs count as seen.
	acme.batch = discovery.Batch{NotModified: true, Validators: v}
	now = now.Add(time.Hour)
	rep, err := svc.Crawl(ctx, []discovery.Source{acme})
	if err != nil || rep.Stats.NotModified != 1 || rep.Stats.Seen != 2 || rep.Stats.Closed != 0 || rep.Validators["greenhouse:acme"] != v {
		t.Fatalf("crawl 2: %+v, %v", rep, err)
	}
	var seen time.Time
	if err := pool.QueryRow(ctx, "SELECT min(last_seen) FROM jobs WHERE status = 'open'").Scan(&seen); err != nil || !seen.Equal(now) {
		t.Fatalf("last_seen = %v, %v", seen, err)
	}
	if j := mustLoad(t, pool, "greenhouse:acme", "1"); j.Status != "open" {
		t.Fatalf("job closed after 304: %+v", j)
	}
}

func TestSaveBoardStates(t *testing.T) {
	pool := dbtest.AppPool(t)
	ctx := context.Background()
	st := pgstore.New(pool)
	if _, _, err := st.ImportBoards(ctx, []discovery.Board{{ATS: "greenhouse", Slug: "acme", Company: "ACME"}}); err != nil {
		t.Fatal(err)
	}
	boards, err := st.EnabledBoards(ctx)
	if err != nil || len(boards) != 1 || boards[0].Validators != (discovery.Validators{}) {
		t.Fatalf("boards = %+v, %v", boards, err)
	}
	id, at := boards[0].ID, time.Date(2026, 11, 5, 12, 0, 0, 0, time.UTC)
	v := discovery.Validators{ETag: `W/"1"`, LastModified: "Wed, 04 Nov 2026 10:00:00 GMT"}
	validators := func() (discovery.Validators, string) {
		t.Helper()
		b, err := st.EnabledBoards(ctx)
		if err != nil {
			t.Fatal(err)
		}
		var lastErr *string
		if err := pool.QueryRow(ctx, "SELECT last_error FROM boards WHERE id = $1", id).Scan(&lastErr); err != nil {
			t.Fatal(err)
		}
		if lastErr == nil {
			return b[0].Validators, ""
		}
		return b[0].Validators, *lastErr
	}
	if err := st.SaveBoardStates(ctx, []discovery.BoardState{{ID: id, Validators: v}}, at); err != nil {
		t.Fatal(err)
	}
	if got, e := validators(); got != v || e != "" {
		t.Fatalf("after success: %+v, %q", got, e)
	}
	if err := st.SaveBoardStates(ctx, []discovery.BoardState{{ID: id, Error: "http_503"}}, at); err != nil {
		t.Fatal(err)
	}
	if got, e := validators(); got != v || e != "http_503" {
		t.Fatalf("after failure: %+v, %q (validators stay)", got, e)
	}
	if err := st.SaveBoardStates(ctx, []discovery.BoardState{{ID: id}}, at); err != nil {
		t.Fatal(err)
	}
	if got, e := validators(); got != (discovery.Validators{}) || e != "" {
		t.Fatalf("after answer without validators: %+v, %q", got, e)
	}
}

// A posting added by URL that the index has already gets that job's ID, never 0.
func TestUpsertPostingDuplicate(t *testing.T) {
	pool := dbtest.AppPool(t)
	st := pgstore.New(pool)
	ctx, now := context.Background(), time.Now()
	first := posting("greenhouse:acme", "1", "ACME GmbH", "Backend Engineer", "Berlin")
	first.PostedAt = now.Add(-20 * time.Minute).UTC().Truncate(time.Second)
	id, _, err := st.UpsertPosting(ctx, first, now)
	if err != nil || id == 0 {
		t.Fatalf("first = %d, %v", id, err)
	}
	// The detection lag keeps the source's time and the source that found the job (#718).
	var postedAt time.Time
	var foundBy string
	if err := pool.QueryRow(ctx, "SELECT posted_at, found_by FROM jobs WHERE id = $1", id).Scan(&postedAt, &foundBy); err != nil ||
		!postedAt.Equal(first.PostedAt) || foundBy != "greenhouse:acme" {
		t.Errorf("posted_at %v, found_by %q, %v", postedAt, foundBy, err)
	}
	dup, change, err := st.UpsertPosting(ctx, posting("arbeitnow", "77", "ACME", "Backend Engineer (m/w/d)", "Berlin"), now)
	if err != nil || dup != id || change != discovery.ChangeUnchanged {
		t.Fatalf("duplicate = %d %q, %v; want %d", dup, change, err, id)
	}
}

// checker answers per URL; unknown URLs are ImportUnknown.
type checker map[string]discovery.ImportState

func (c checker) CheckImport(_ context.Context, url string) discovery.ImportState { return c[url] }

// A crawl rechecks jobs added by URL or from the browser that were not seen for ImportRecheck: gone ones close, open
// ones are seen again, an unknown answer changes nothing until the job was not seen for StaleAfter; recently seen
// ones are left alone.
func TestCrawlRechecksImports(t *testing.T) {
	pool := dbtest.AppPool(t)
	ctx := context.Background()
	st := pgstore.New(pool)
	now := time.Date(2026, 11, 13, 12, 0, 0, 0, time.UTC)
	old := now.Add(-discovery.ImportRecheck - time.Hour)
	add := func(id, title string, at time.Time) discovery.Posting {
		p := posting("import:careers.example.org", id, "Muster GmbH", title, "Berlin")
		if _, _, err := st.UpsertPosting(ctx, p, at); err != nil {
			t.Fatal(err)
		}
		return p
	}
	gone, open, silent := add("1", "Platform Engineer", old), add("2", "Backend Engineer", old), add("3", "SRE", old)
	fresh := add("4", "Data Engineer", now.Add(-time.Hour))
	stale := posting("browser:jobs.example.org", "5", "Muster GmbH", "QA Engineer", "Berlin")
	if _, _, err := st.AddPosting(ctx, stale, now.Add(-discovery.StaleAfter)); err != nil {
		t.Fatal(err)
	}
	c := checker{gone.URL: discovery.ImportGone, open.URL: discovery.ImportOpen, fresh.URL: discovery.ImportGone}
	rep, err := discovery.NewService(st).WithClock(func() time.Time { return now }).WithImportChecker(c).Crawl(ctx, nil)
	if err != nil {
		t.Fatal(err)
	}
	if rep.Stats.Rechecked != 4 || rep.Stats.Closed != 2 {
		t.Errorf("stats = %+v", rep.Stats)
	}
	for _, w := range []struct {
		p      discovery.Posting
		status string
		seen   time.Time
	}{{gone, "closed", old}, {open, "open", now}, {silent, "open", old}, {fresh, "open", now.Add(-time.Hour)},
		{stale, "closed", now.Add(-discovery.StaleAfter)}} {
		var status string
		var seen time.Time
		if err := pool.QueryRow(ctx, "SELECT status, last_seen FROM jobs WHERE fingerprint = $1",
			discovery.Fingerprint(w.p.Source, w.p.ExternalID)).Scan(&status, &seen); err != nil {
			t.Fatal(err)
		}
		if status != w.status || !seen.Equal(w.seen) {
			t.Errorf("%s: %s seen %v, want %s seen %v", w.p.Title, status, seen, w.status, w.seen)
		}
	}
}

// A page sent from the browser never changes an open job: under its own ID it only marks the job seen, under another
// source's company and title it is that job, and a company board replaces it.
func TestAddPosting(t *testing.T) {
	pool := dbtest.AppPool(t)
	st := pgstore.New(pool)
	ctx, now := context.Background(), time.Now().UTC().Truncate(time.Second)
	b := posting("browser:jobs.example.org", "7", "Muster GmbH", "QA Engineer", "Berlin")
	id, change, err := st.AddPosting(ctx, b, now)
	if err != nil || change != discovery.ChangeNew {
		t.Fatalf("first = %d %q, %v", id, change, err)
	}
	forged := b
	forged.Title, forged.Description = "Chief Engineer", "forged"
	again, change, err := st.AddPosting(ctx, forged, now.Add(time.Hour))
	if err != nil || again != id || change != discovery.ChangeUnchanged {
		t.Fatalf("again = %d %q, %v; want %d unchanged", again, change, err, id)
	}
	var title string
	var seen time.Time
	if err := pool.QueryRow(ctx, "SELECT title, last_seen FROM jobs WHERE id = $1", id).Scan(&title, &seen); err != nil {
		t.Fatal(err)
	}
	if title != "QA Engineer" || !seen.Equal(now.Add(time.Hour)) {
		t.Errorf("job = %q seen %v, want QA Engineer seen %v", title, seen, now.Add(time.Hour))
	}

	board, _, err := st.UpsertPosting(ctx, posting("greenhouse:muster", "1", "Muster GmbH", "Backend Engineer", "Berlin"), now)
	if err != nil {
		t.Fatal(err)
	}
	if got, change, err := st.AddPosting(ctx, posting("browser:jobs.example.org", "8", "Muster GmbH", "Backend Engineer", "Berlin"), now); err != nil || got != board || change != discovery.ChangeUnchanged {
		t.Errorf("same job = %d %q, %v; want %d unchanged", got, change, err, board)
	}
	if got, change, err := st.UpsertPosting(ctx, posting("greenhouse:muster", "2", "Muster GmbH", "QA Engineer", "Berlin"), now); err != nil || got != id || change != discovery.ChangeMerged {
		t.Errorf("company board = %d %q, %v; want %d merged", got, change, err, id)
	}
}

func TestMultiCityDoesNotMergeCrossCity(t *testing.T) {
	st := pgstore.New(dbtest.AppPool(t))
	ctx, now := context.Background(), time.Now()
	berlinID, _, err := st.UpsertPosting(ctx, posting("greenhouse:acme", "1", "ACME GmbH", "Backend Engineer", "Berlin"), now)
	if err != nil || berlinID == 0 {
		t.Fatalf("berlin insert = %d, %v", berlinID, err)
	}
	munichID, ch, err := st.UpsertPosting(ctx, posting("linkedin", "99", "ACME", "Backend Engineer (m/w/d)", "Munich"), now)
	if err != nil {
		t.Fatalf("munich upsert = %v", err)
	}
	if munichID == berlinID || ch != discovery.ChangeNew {
		t.Fatalf("munich posting merged into berlin (%d vs %d, change=%s)", munichID, berlinID, ch)
	}
	sameCityID, _, err := st.UpsertPosting(ctx, posting("arbeitnow", "77", "ACME", "Backend Engineer (m/w/d)", "Berlin, Germany"), now)
	if err != nil || sameCityID != berlinID {
		t.Fatalf("same city = %d, %v; want %d", sameCityID, err, berlinID)
	}
}

func TestSaveBoardStatesUpdatesSlugCompany(t *testing.T) {
	pool := dbtest.AppPool(t)
	ctx := context.Background()
	st := pgstore.New(pool)
	if _, _, err := st.ImportBoards(ctx, []discovery.Board{
		{ATS: "greenhouse", Slug: "addepar1", Company: "Addepar1"},
		{ATS: "greenhouse", Slug: "realtimeboardglobal", Company: "Miro"},
	}); err != nil {
		t.Fatal(err)
	}
	boards, err := st.EnabledBoards(ctx)
	if err != nil || len(boards) != 2 {
		t.Fatalf("boards = %+v, %v", boards, err)
	}
	bySlug := map[string]int64{}
	for _, b := range boards {
		bySlug[b.Slug] = b.ID
	}
	at := time.Date(2026, 11, 15, 1, 0, 0, 0, time.UTC)
	if err := st.SaveBoardStates(ctx, []discovery.BoardState{
		{ID: bySlug["addepar1"], Company: "Addepar"},
		{ID: bySlug["realtimeboardglobal"], Company: "Realtime Board Inc."},
	}, at); err != nil {
		t.Fatal(err)
	}
	after, err := st.EnabledBoards(ctx)
	if err != nil {
		t.Fatal(err)
	}
	got := map[string]string{}
	for _, b := range after {
		got[b.Slug] = b.Company
	}
	if got["addepar1"] != "Addepar" {
		t.Errorf("addepar1 company = %q, want %q", got["addepar1"], "Addepar")
	}
	if got["realtimeboardglobal"] != "Miro" {
		t.Errorf("realtimeboardglobal company = %q, want %q (explicit name kept)", got["realtimeboardglobal"], "Miro")
	}
}

// Company sources store only IT jobs in DACH or remote; job boards store everything (ADR 0038).
func TestCrawlITOnly(t *testing.T) {
	pool := dbtest.AppPool(t)
	ctx := context.Background()
	svc := discovery.NewService(pgstore.New(pool))
	board := &source{name: "greenhouse:acme", batch: discovery.Batch{Complete: true, Postings: []discovery.Posting{
		posting("greenhouse:acme", "1", "ACME", "Backend Engineer", "Berlin"),
		posting("greenhouse:acme", "2", "ACME", "Koch (m/w/d)", "Berlin"),
		posting("greenhouse:acme", "4", "ACME", "Backend Engineer", "Austin, TX"),
	}}}
	jobBoard := &source{name: "arbeitnow", batch: discovery.Batch{Postings: []discovery.Posting{
		posting("arbeitnow", "3", "Muster GmbH", "Koch (m/w/d)", "Hamburg"),
	}}}
	rep, err := svc.Crawl(ctx, []discovery.Source{board, jobBoard})
	if err != nil || rep.Stats.OutOfScope != 2 || rep.Stats.Changes[discovery.ChangeNew] != 2 {
		t.Fatalf("stats %+v, %v", rep.Stats, err)
	}
	if _, ok := load(t, pool, "greenhouse:acme", "2"); ok {
		t.Error("a company board stored a job that is not IT")
	}
	if _, ok := load(t, pool, "greenhouse:acme", "4"); ok {
		t.Error("a company board stored a job outside DACH")
	}
	mustLoad(t, pool, "greenhouse:acme", "1")
	mustLoad(t, pool, "arbeitnow", "3")
	if o := rep.Outcomes["greenhouse:acme"]; o != (discovery.SourceOutcome{ITJobs: 1, New: 1}) {
		t.Errorf("board outcome = %+v", o)
	}
}

// A due board that an open job links to comes first in its system; a slow system gives MaxChecksSlowSystem boards
// per lane (a Workday data center, #802) to a batch, and systems take turns.
func TestDueBoardsLinkedFirst(t *testing.T) {
	pool := dbtest.AppPool(t)
	ctx := context.Background()
	st := pgstore.New(pool)
	for _, b := range []struct{ ats, slug, config string }{
		{"greenhouse", "a", "{}"}, {"greenhouse", "b", "{}"}, {"greenhouse", "linked", "{}"},
	} {
		if _, err := pool.Exec(ctx, `INSERT INTO boards (ats, slug, company, config, origin)
			VALUES ($1, $2, '', $3, 'enumerated')`, b.ats, b.slug, b.config); err != nil {
			t.Fatal(err)
		}
	}
	for i := range discovery.MaxChecksSlowSystem + 5 {
		slug := "w" + strconv.Itoa(i)
		if _, err := pool.Exec(ctx, `INSERT INTO boards (ats, slug, company, config, origin)
			VALUES ('workday', $1, '', jsonb_build_object('host', $1 || '.wd3.myworkdayjobs.com', 'site', 'External'),
			'enumerated')`, slug); err != nil {
			t.Fatal(err)
		}
	}
	for _, slug := range []string{"x0", "x1"} {
		if _, err := pool.Exec(ctx, `INSERT INTO boards (ats, slug, company, config, origin)
			VALUES ('workday', $1, '', jsonb_build_object('host', $1 || '.wd5.myworkdayjobs.com', 'site', 'External'),
			'enumerated')`, slug); err != nil {
			t.Fatal(err)
		}
	}
	now := time.Date(2026, 12, 18, 12, 0, 0, 0, time.UTC)
	run, err := st.StartRun(ctx, []string{}, now)
	if err != nil {
		t.Fatal(err)
	}
	p := posting("arbeitnow", "1", "Linked GmbH", "Backend Engineer", "Berlin")
	p.ApplyURL = "https://job-boards.greenhouse.io/Linked/jobs/42"
	w := posting("arbeitnow", "2", "W GmbH", "Data Engineer", "Berlin")
	w.URL = "https://w40.wd3.myworkdayjobs.com/External/job/Berlin/Data-Engineer_R-1"
	for _, p := range []discovery.Posting{p, w} {
		if _, _, err := st.Upsert(ctx, run, p, now); err != nil {
			t.Fatal(err)
		}
	}
	due, err := st.DueBoards(ctx, now, discovery.AllSystems)
	if err != nil {
		t.Fatal(err)
	}
	for part, want := range map[discovery.Part]string{discovery.FastSystems: "greenhouse", discovery.SlowOnly: "workday"} {
		list, err := st.DueBoards(ctx, now, part)
		if err != nil || len(list) == 0 {
			t.Fatalf("%s: %d boards, %v", part, len(list), err)
		}
		for _, b := range list {
			if b.ATS != want {
				t.Errorf("%s part lists %s", part, b.ATS)
			}
		}
	}
	var greenhouse, workday []string
	for _, b := range due {
		switch b.ATS {
		case "greenhouse":
			greenhouse = append(greenhouse, b.Slug)
		case "workday":
			workday = append(workday, b.Slug)
		}
	}
	if want := []string{"linked", "a", "b"}; !slices.Equal(greenhouse, want) {
		t.Errorf("greenhouse %v, want %v", greenhouse, want)
	}
	if len(workday) != discovery.MaxChecksSlowSystem+2 || workday[0] != "w40" || !slices.Contains(workday, "x1") {
		t.Errorf("workday: %d boards, first %v, x1 in them %v", len(workday), workday[:1], slices.Contains(workday, "x1"))
	}
	if due[0].ATS == due[1].ATS {
		t.Errorf("systems do not take turns: %s, %s", due[0].ATS, due[1].ATS)
	}
}

func TestCrawlBoardsRegistry(t *testing.T) {
	pool := dbtest.AppPool(t)
	ctx := context.Background()
	st := pgstore.New(pool)
	boards := []discovery.Board{{ATS: "ashby", Slug: "it"}, {ATS: "ashby", Slug: "later"}, {ATS: "ashby", Slug: "due"},
		{ATS: "ashby", Slug: "gone"}, {ATS: "ashby", Slug: "new"}}
	for i := range discovery.MaxChecksPerSystem + 2 {
		boards = append(boards, discovery.Board{ATS: "greenhouse", Slug: "g" + strconv.Itoa(i)})
	}
	// An enumerated tenant known before the catalog still waits behind the catalog boards of its system (#694).
	if _, err := pool.Exec(ctx, `INSERT INTO boards (ats, slug, company, config, origin)
		VALUES ('greenhouse', 'tenant', '', '{}', 'enumerated')`); err != nil {
		t.Fatal(err)
	}
	if _, _, err := st.ImportBoards(ctx, boards); err != nil {
		t.Fatal(err)
	}
	ids := map[string]int64{}
	rows, err := pool.Query(ctx, "SELECT slug, id FROM boards")
	if err != nil {
		t.Fatal(err)
	}
	for rows.Next() {
		var slug string
		var id int64
		if err := rows.Scan(&slug, &id); err != nil {
			t.Fatal(err)
		}
		ids[slug] = id
	}
	rows.Close()
	now := time.Date(2026, 12, 3, 12, 0, 0, 0, time.UTC)
	at := func(d time.Duration) *time.Time { x := now.Add(d); return &x }
	v := discovery.Validators{ETag: `"e"`}
	if err := st.SaveBoardStates(ctx, []discovery.BoardState{
		{ID: ids["it"], Validators: v, Registry: discovery.RegistryEntry{State: discovery.ITListed, ITJobs: 3}},
		{ID: ids["later"], Registry: discovery.RegistryEntry{State: discovery.ITNone, NextCheck: at(time.Hour)}},
		{ID: ids["due"], Registry: discovery.RegistryEntry{State: discovery.ITNone, NextCheck: at(-time.Hour)}},
		{ID: ids["gone"], Validators: v, Error: "http_404",
			Registry: discovery.RegistryEntry{State: discovery.ITGone, Failures: 3, NextCheck: at(-2 * time.Hour)}},
	}, now.Add(-time.Minute)); err != nil {
		t.Fatal(err)
	}
	got, err := st.CrawlBoards(ctx, now)
	if err != nil {
		t.Fatal(err)
	}
	var ashby []string
	greenhouse := 0
	for _, b := range got {
		if b.ATS == "greenhouse" {
			greenhouse++
			if b.Slug == "tenant" {
				t.Error("enumerated tenant read before catalog boards")
			}
			continue
		}
		ashby = append(ashby, b.Slug)
	}
	// IT boards first, then due ones: new before the longest due.
	if want := []string{"it", "new", "gone", "due"}; !slices.Equal(ashby, want) || greenhouse != discovery.MaxChecksPerSystem {
		t.Fatalf("ashby %v (want %v), greenhouse %d", ashby, want, greenhouse)
	}
	if got[0].Registry != (discovery.RegistryEntry{State: discovery.ITListed, ITJobs: 3}) || got[0].Validators != v {
		t.Errorf("IT board = %+v", got[0])
	}
	// A backlog read reads the due ones alone, with the same limits (#754).
	due, err := st.DueBoards(ctx, now, discovery.AllSystems)
	if err != nil {
		t.Fatal(err)
	}
	var dueAshby []string
	for _, b := range due {
		if b.ATS == "ashby" {
			dueAshby = append(dueAshby, b.Slug)
		}
	}
	if want := []string{"new", "gone", "due"}; !slices.Equal(dueAshby, want) || len(due) != len(got)-1 {
		t.Errorf("due ashby %v (want %v), %d due of %d", dueAshby, want, len(due), len(got))
	}
	var etag *string
	if err := pool.QueryRow(ctx, "SELECT etag FROM boards WHERE id = $1", ids["gone"]).Scan(&etag); err != nil || etag != nil {
		t.Errorf("gone board keeps validators: %v, %v", etag, err)
	}
}

func TestSkipped(t *testing.T) {
	st := pgstore.New(dbtest.AppPool(t))
	ctx := context.Background()
	at := time.Date(2026, 12, 3, 12, 0, 0, 0, time.UTC)
	if err := st.Skip(ctx, []string{"a", "b", "a"}, at); err != nil {
		t.Fatal(err)
	}
	got, err := st.Skipped(ctx, []string{"a", "c"}, at.Add(discovery.SkipMemory-time.Hour))
	if err != nil || len(got) != 1 || !got["a"] {
		t.Fatalf("skipped = %v, %v", got, err)
	}
	// b was not seen for SkipMemory and is forgotten; a was seen again and stays.
	if err := st.Skip(ctx, nil, at.Add(discovery.SkipMemory+time.Hour)); err != nil {
		t.Fatal(err)
	}
	got, err = st.Skipped(ctx, []string{"a", "b"}, at.Add(discovery.SkipMemory+time.Hour))
	if err != nil || len(got) != 1 || !got["a"] {
		t.Fatalf("after forgetting: %v, %v", got, err)
	}
}

// A board the URL index found before the catalog was imported becomes a catalog board, so it is read before the
// enumerated tenants; a board switched off stays off.
func TestCatalogImportLiftsEnumeratedBoards(t *testing.T) {
	pool := dbtest.AppPool(t)
	ctx := context.Background()
	st := pgstore.New(pool)
	if _, err := pool.Exec(ctx, `INSERT INTO boards (ats, slug, company, config, origin, enabled) VALUES
		('greenhouse', 'muster', '', '{}', 'enumerated', true), ('greenhouse', 'aus', '', '{}', 'enumerated', false)`); err != nil {
		t.Fatal(err)
	}
	if _, _, err := st.ImportBoards(ctx, []discovery.Board{{ATS: "greenhouse", Slug: "muster", Company: "Muster GmbH"},
		{ATS: "greenhouse", Slug: "aus", Company: "Aus AG"}}); err != nil {
		t.Fatal(err)
	}
	for slug, want := range map[string]string{"muster": "admin true", "aus": "admin false"} {
		var origin string
		var enabled bool
		if err := pool.QueryRow(ctx, "SELECT origin, enabled FROM boards WHERE slug = $1", slug).Scan(&origin, &enabled); err != nil {
			t.Fatal(err)
		}
		if got := fmt.Sprintf("%s %v", origin, enabled); got != want {
			t.Errorf("%s: %s, want %s", slug, got, want)
		}
	}
}
