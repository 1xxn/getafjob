package urlimport

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/1xxn/getafjob/internal/discovery"
)

type mockDiscovery struct {
	posted []discovery.Posting
	added  []discovery.Posting // through AddPosting
	latest *discovery.CrawlRun
	active *discovery.ActiveRun
	change discovery.Change // what the next upsert reports; empty: new
}

func (m *mockDiscovery) UpsertPosting(_ context.Context, p discovery.Posting, _ time.Time) (int64, discovery.Change, error) {
	m.posted = append(m.posted, p)
	if m.change != "" {
		return int64(len(m.posted)), m.change, nil
	}
	return int64(len(m.posted)), discovery.ChangeNew, nil
}

func (m *mockDiscovery) AddPosting(_ context.Context, p discovery.Posting, _ time.Time) (int64, discovery.Change, error) {
	m.added = append(m.added, p)
	return int64(100 + len(m.added)), discovery.ChangeNew, nil
}

type mockCoverage struct{ seen []discovery.Sighting }

func (m *mockCoverage) RecordSighting(_ context.Context, r discovery.Sighting) error {
	m.seen = append(m.seen, r)
	return nil
}

func (m *mockCoverage) Coverage(context.Context, time.Time, int) (discovery.Coverage, error) {
	return discovery.Coverage{Reports: len(m.seen)}, nil
}

func (m *mockDiscovery) LatestCrawlRun(_ context.Context) (*discovery.CrawlRun, error) {
	return m.latest, nil
}

func (m *mockDiscovery) ActiveCrawlRun(_ context.Context, _ time.Time) (*discovery.ActiveRun, error) {
	return m.active, nil
}

type mockBoards struct {
	imported []discovery.Board
}

func (m *mockBoards) ImportBoards(_ context.Context, boards []discovery.Board) (int, int, error) {
	m.imported = append(m.imported, boards...)
	return len(boards), 0, nil
}

func (m *mockBoards) EnabledBoards(_ context.Context) ([]discovery.Board, error) {
	return m.imported, nil
}

type mockMatcher struct {
	evaluated []discovery.Posting
}

func (m *mockMatcher) EvaluateAndSave(_ context.Context, _ uuid.UUID, _ int64, p discovery.Posting, _ time.Time) error {
	m.evaluated = append(m.evaluated, p)
	return nil
}

type mockQueue struct {
	queued bool
}

func (m *mockQueue) QueueCrawl(_ context.Context) (bool, error) {
	m.queued = true
	return true, nil
}

func (m *mockQueue) IsQueued(_ context.Context) (bool, error) {
	return m.queued, nil
}

func TestService_ImportJob(t *testing.T) {
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "text/html")
		_, _ = w.Write([]byte(`<!DOCTYPE html>
<html>
<head>
  <title>Senior Go Developer | ACME Robotics</title>
  <meta property="og:description" content="Design microservices in Go. €75,000 – €95,000 p.a." />
  <meta property="job:location" content="Berlin" />
</head>
<body>
  <h1>Senior Go Developer</h1>
</body>
</html>`))
	}))
	defer ts.Close()

	disc := &mockDiscovery{}
	matcher := &mockMatcher{}

	svc := NewService(Options{
		Client:       ts.Client(),
		AllowPrivate: true,
		Discovery:    disc,
		Matcher:      matcher,
	})

	uID := uuid.New()
	imp, err := svc.ImportJob(t.Context(), uID, ts.URL+"/jobs/42")
	if err != nil {
		t.Fatalf("ImportJob failed: %v", err)
	}

	if imp.JobID != 1 || imp.Outcome != discovery.OutcomeNew || imp.Channel != discovery.ChannelCareers {
		t.Errorf("import = %+v, want job 1, new, careers", imp)
	}
	if len(disc.posted) != 1 {
		t.Fatalf("posted len = %d, want 1", len(disc.posted))
	}
	p := disc.posted[0]
	if p.Title != "Senior Go Developer" {
		t.Errorf("Title = %q, want 'Senior Go Developer'", p.Title)
	}
	if p.Company != "ACME Robotics" {
		t.Errorf("Company = %q, want 'ACME Robotics'", p.Company)
	}
	if p.SalaryMin != 75000 || p.SalaryMax != 95000 {
		t.Errorf("Salary = %d - %d, want 75000 - 95000", p.SalaryMin, p.SalaryMax)
	}
	if len(matcher.evaluated) != 1 {
		t.Fatalf("evaluated = %d, want 1", len(matcher.evaluated))
	}
}

func TestService_CrawlControls(t *testing.T) {
	now := time.Date(2026, 11, 9, 14, 0, 0, 0, time.UTC)
	lastRun := now.Add(-15 * time.Minute)
	disc := &mockDiscovery{
		latest: &discovery.CrawlRun{
			ID:         10,
			FinishedAt: &lastRun,
			Stats: discovery.Stats{
				Fetched: 50,
			},
		},
	}
	queue := &mockQueue{}

	svc := NewService(Options{
		Discovery: disc,
		Queue:     queue,
		Now:       func() time.Time { return now },
	})

	st, err := svc.CrawlStatus(t.Context())
	if err != nil {
		t.Fatalf("CrawlStatus error: %v", err)
	}
	if st.Running || st.Queued {
		t.Errorf("expected idle, got running=%v queued=%v", st.Running, st.Queued)
	}
	if st.LastRunAt == nil || *st.LastRunAt != lastRun {
		t.Errorf("LastRunAt = %v, want %v", st.LastRunAt, lastRun)
	}
	if st.LastStats.Fetched != 50 {
		t.Errorf("Fetched = %d, want 50", st.LastStats.Fetched)
	}

	queued, err := svc.TriggerCrawl(t.Context())
	if err != nil || !queued {
		t.Fatalf("TriggerCrawl failed: %v", err)
	}

	st, err = svc.CrawlStatus(t.Context())
	if err != nil {
		t.Fatalf("CrawlStatus error: %v", err)
	}
	if !st.Queued {
		t.Errorf("expected Queued = true after trigger")
	}
}

func TestService_AddBoard(t *testing.T) {
	boards := &mockBoards{}
	svc := NewService(Options{
		Boards: boards,
	})

	// 1. Direct Lever ATS URL
	b, err := svc.AddBoard(t.Context(), "https://jobs.lever.co/musterfirma")
	if err != nil {
		t.Fatalf("AddBoard Lever failed: %v", err)
	}
	if b.ATS != "lever" || b.Slug != "musterfirma" {
		t.Errorf("Board = %+v, want lever / musterfirma", b)
	}
	if len(boards.imported) != 1 {
		t.Errorf("imported boards = %d, want 1", len(boards.imported))
	}

	// 2. Careers page with embedded Greenhouse
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "text/html")
		_, _ = w.Write([]byte(`<!DOCTYPE html>
<html>
<head><title>Careers at Beispiel Labs</title></head>
<body>
  <iframe src="https://boards.greenhouse.io/embed/job_board?for=beispiel"></iframe>
</body>
</html>`))
	}))
	defer ts.Close()

	svcWithClient := NewService(Options{
		Client:       ts.Client(),
		AllowPrivate: true,
		Boards:       boards,
	})

	b2, err := svcWithClient.AddBoard(t.Context(), ts.URL+"/careers")
	if err != nil {
		t.Fatalf("AddBoard embedded failed: %v", err)
	}
	if b2.ATS != "greenhouse" || b2.Slug != "beispiel" {
		t.Errorf("Board = %+v, want greenhouse / beispiel", b2)
	}

	// 3. Career page with its own JSON-LD postings: the config stays valid JSON whatever the URL holds.
	ld := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "text/html")
		_, _ = w.Write([]byte(`<html><body><script type="application/ld+json">{"@context":"https://schema.org","@type":"JobPosting",
"title":"Platform Engineer","hiringOrganization":{"@type":"Organization","name":"Muster GmbH"}}</script></body></html>`))
	}))
	defer ld.Close()
	b3, err := NewService(Options{Client: ld.Client(), AllowPrivate: true, Boards: boards}).AddBoard(t.Context(), ld.URL+`/jobs?team="x","y":"z`)
	if err != nil {
		t.Fatalf("AddBoard JSON-LD failed: %v", err)
	}
	var cfg map[string]string
	if err := json.Unmarshal(b3.Config, &cfg); err != nil || len(cfg) != 1 || cfg["url"] != ld.URL+`/jobs?team="x","y":"z` {
		t.Errorf("config = %s (%v)", b3.Config, err)
	}
}

// Career sites often embed megabytes of scripts after the posting data; such a page imports from its first part (#213).
func TestService_ImportJobFromLargePage(t *testing.T) {
	head := `<!DOCTYPE html><html><head><title>x</title><script type="application/ld+json">{"@context":"https://schema.org",
"@type":"JobPosting","title":"Platform Engineer","hiringOrganization":{"@type":"Organization","name":"Muster Software GmbH"},
"jobLocation":{"@type":"Place","address":{"addressLocality":"Berlin"}},"description":"Run Kubernetes."}</script></head><body>`
	filler := strings.Repeat("<script>var x='"+strings.Repeat("a", 1000)+"';</script>\n", 12_000) // about 12 MB
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "text/html")
		_, _ = w.Write([]byte(head + filler + "</body></html>"))
	}))
	defer ts.Close()
	disc := &mockDiscovery{}
	svc := NewService(Options{Client: ts.Client(), AllowPrivate: true, Discovery: disc})
	if _, err := svc.ImportJob(t.Context(), uuid.New(), ts.URL+"/jobs/1"); err != nil {
		t.Fatalf("ImportJob: %v", err)
	}
	if len(disc.posted) != 1 || disc.posted[0].Title != "Platform Engineer" || disc.posted[0].Company != "Muster Software GmbH" {
		t.Fatalf("posted %+v", disc.posted)
	}
}

func TestService_CheckImport(t *testing.T) {
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/open":
			_, _ = w.Write([]byte(`<html><body><script type="application/ld+json">{"@context":"https://schema.org","@type":"JobPosting",
"title":"Platform Engineer","hiringOrganization":{"@type":"Organization","name":"Muster GmbH"}}</script></body></html>`))
		case "/empty":
			_, _ = w.Write([]byte(`<html><body></body></html>`))
		case "/gone":
			w.WriteHeader(http.StatusGone)
		case "/error":
			w.WriteHeader(http.StatusServiceUnavailable)
		default:
			http.NotFound(w, r)
		}
	}))
	svc := NewService(Options{Client: ts.Client(), AllowPrivate: true})
	for path, want := range map[string]discovery.ImportState{
		"/open": discovery.ImportOpen, "/empty": discovery.ImportGone, "/gone": discovery.ImportGone,
		"/missing": discovery.ImportGone, "/error": discovery.ImportUnknown,
	} {
		if got := svc.CheckImport(t.Context(), ts.URL+path); got != want {
			t.Errorf("%s: state %d, want %d", path, got, want)
		}
	}
	ts.Close()
	if got := svc.CheckImport(t.Context(), ts.URL+"/open"); got != discovery.ImportUnknown {
		t.Errorf("no answer: state %d, want unknown", got)
	}
	if got := NewService(Options{}).CheckImport(t.Context(), "http://127.0.0.1/job"); got != discovery.ImportUnknown {
		t.Errorf("private address: state %d, want unknown", got)
	}
}

// Every import is a job found elsewhere: new to the index, known and listed, known but hidden for the user, or
// unreadable. Each is recorded with its channel and host, without the user (#674).
func TestService_ImportReportsCoverage(t *testing.T) {
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.HasSuffix(r.URL.Path, "/gone") {
			http.NotFound(w, r)
			return
		}
		_, _ = w.Write([]byte(`<html><head><title>Platform Engineer | Muster GmbH</title></head><body><h1>Platform Engineer</h1></body></html>`))
	}))
	defer ts.Close()

	disc, cov := &mockDiscovery{}, &mockCoverage{}
	listed := true
	svc := NewService(Options{Client: ts.Client(), AllowPrivate: true, Discovery: disc, Coverage: cov,
		Listed: func(context.Context, uuid.UUID, int64) (bool, error) { return listed, nil }})
	user := uuid.New()
	for _, c := range []struct {
		change discovery.Change
		listed bool
		path   string
		want   discovery.Outcome
	}{
		{discovery.ChangeNew, true, "/jobs/1", discovery.OutcomeNew},
		{discovery.ChangeUnchanged, true, "/jobs/2", discovery.OutcomeKnown},
		{discovery.ChangeUpdated, false, "/jobs/3", discovery.OutcomeHidden},
		{discovery.ChangeNew, true, "/gone", discovery.OutcomeUnreadable},
	} {
		disc.change, listed = c.change, c.listed
		imp, err := svc.ImportJob(t.Context(), user, ts.URL+c.path)
		if imp.Outcome != c.want || (c.want == discovery.OutcomeUnreadable) != (err != nil) {
			t.Errorf("%s: %+v, %v, want %s", c.path, imp, err, c.want)
		}
	}
	if len(cov.seen) != 4 {
		t.Fatalf("recorded %d sightings, want 4", len(cov.seen))
	}
	if r := cov.seen[3]; r.Outcome != discovery.OutcomeUnreadable || r.JobID != 0 || r.Channel != discovery.ChannelCareers ||
		r.Host != "127.0.0.1" || r.URL != ts.URL+"/gone" {
		t.Errorf("unreadable sighting = %+v", r)
	}
	// A link that is not a public web address is no job found elsewhere.
	if _, err := svc.ImportJob(t.Context(), user, "not a link"); err == nil || len(cov.seen) != 4 {
		t.Errorf("invalid link recorded: %v, %d", err, len(cov.seen))
	}
}
