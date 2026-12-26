package web_test

import (
	"context"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/1xxn/getafjob/internal/discovery"
	"github.com/1xxn/getafjob/internal/identity"
	"github.com/1xxn/getafjob/internal/web"
)

type fakeOps struct {
	enabled map[int64]bool
	retried []int64
}

func (f *fakeOps) Business(context.Context, time.Time) (web.BusinessStat, error) {
	return web.BusinessStat{Accounts: 1200, Agents: 800, SentMonth: 4000, Alone: 3000, Confirmed: 2000, Overdue: 2,
		Forms: []web.FormStat{{System: "greenhouse", Sent: 40, Failed: 2}, {System: "lever", Sent: 1, Failed: 9}}}, nil
}

func (f *fakeOps) Runners(context.Context, time.Time) ([]web.RunnerStat, error) {
	return []web.RunnerStat{{ID: "runner-a", LastLease: time.Now(), Active: 1, Runs24h: 3, Submitted24h: 1}}, nil
}

func (f *fakeOps) ServerRunnerUsers(context.Context, time.Time) (int, error) { return 3, nil }

func (f *fakeOps) SourceCounts(context.Context) (web.SourceCounts, error) {
	return web.SourceCounts{All: 18601, Catalog: 230, IT: 1470, None: 3763, Unknown: 12400, Gone: 945, Failing: 12}, nil
}

func (f *fakeOps) Sources(context.Context, string, string, int, int) ([]web.SourceStat, int, error) {
	return []web.SourceStat{{ID: 7, ATS: "lever", Slug: "beispiel", Company: "Beispiel AG", Enabled: f.enabled[7], LastError: "http 404"}}, 1, nil
}

func (f *fakeOps) SetSourceEnabled(_ context.Context, id int64, on bool) (bool, error) {
	if id != 7 {
		return false, nil
	}
	f.enabled[id] = on
	return true, nil
}

func (f *fakeOps) Queue(context.Context, time.Time) ([]web.QueueCount, []web.QueueFailure, error) {
	return []web.QueueCount{{Kind: "crawl", State: "completed", Count: 2}},
		[]web.QueueFailure{{ID: 42, Kind: "match", State: "discarded", Attempt: 3, Error: "boom", At: time.Now()}}, nil
}

func (f *fakeOps) Tenants(context.Context) (web.TenantCensus, error) {
	return web.TenantCensus{Crawl: "CC-MAIN-2026-47", At: time.Now(), Systems: []web.TenantStat{
		{System: "greenhouse", Supported: true, Tenants: 6517}, {System: "bamboohr", Tenants: 3539}}}, nil
}

func (f *fakeOps) FixedSources(context.Context) ([]web.FixedSource, error) {
	seen := time.Date(2026, 12, 17, 12, 0, 0, 0, time.UTC)
	return []web.FixedSource{{Name: "eightfold-example", Error: "http_429"}, {Name: "amazon", Open: 230, LastSeen: &seen}}, nil
}

func (f *fakeOps) CrawlActivity(_ context.Context, now time.Time) (web.CrawlActivity, error) {
	return web.CrawlActivity{
		Jobs: []web.CrawlJob{{Kind: "crawl", Running: true, Since: now.Add(-time.Minute)}, {Kind: "board_backlog", Since: now},
			{Kind: "board_backlog", Queue: "slow", Since: now}},
		Lanes: []web.CrawlLane{
			{LaneState: discovery.LaneState{Lane: "wd5", Requests: 12, Checks: 2, RestUntil: now.Add(4 * time.Minute)},
				Boards: 29, Oldest: now.Add(-2 * time.Hour)},
			{LaneState: discovery.LaneState{Lane: "wd3"}, Boards: 150},
		},
		Runs: []discovery.Progress{{Run: 7, Kind: "crawl", Phase: discovery.PhaseRead, Sources: 640, Read: 120, Failed: 2,
			Active: []string{"greenhouse:acme"}, Listed: 3100, Stored: 2900, New: 41, Started: now.Add(-90 * time.Second),
			At: now}},
	}, nil
}

func (f *fakeOps) Lag(context.Context, time.Time) ([]web.SourceLag, []web.SourceLag, error) {
	return []web.SourceLag{{Source: "lever", Jobs: 4, Median: 25 * time.Minute, P90: 3 * time.Hour}},
		[]web.SourceLag{{Source: "lever:beispiel", Jobs: 3, Median: 50 * time.Hour, P90: 70 * time.Hour}}, nil
}

func (f *fakeOps) Retry(_ context.Context, id int64) error {
	f.retried = append(f.retried, id)
	return nil
}

// Runners, sources and the queue are for admins only; switching a source and running a job again are audited.
func TestAdminOpsPages(t *testing.T) {
	ops := &fakeOps{enabled: map[int64]bool{7: true}}
	a := newApp(t, func(s *web.Server) { s.Ops = ops })
	admin := signedInAs(t, a, "ops-admin@example.org", identity.RoleOwner)
	user := signedIn(t, a)

	for path, want := range map[string]string{
		"/admin/runners": `data-runner="runner-a"`,
		// three people apply through the server runners: the shared address is flagged (#620)
		"/admin/runners?": `data-shared-ip`,
		"/admin/sources":  `data-source="7"`,
		// the coverage of jobs found elsewhere stands above the boards (#674), here still without reports
		"/admin/sources?q=": `id="adm-coverage"`,
		// the job systems of the URL index, those without an adapter included (#677)
		"/admin/sources?state=": `data-system="bamboohr"`,
		// the detection lag per system and the slowest boards (#718)
		"/admin/sources?state=it": `data-lag="lever:beispiel"`,
		// what the crawl queues run and how far a run is, live (#755)
		"/admin/sources?q=x":  `data-crawl-job="board_backlog"`,
		"/admin/sources/live": `Reading now: greenhouse:acme`,
		// the Workday data centers: a resting one marked, the backlog of the slow queue named apart (#802)
		"/admin/sources/live?a": `data-lane="wd5"`,
		"/admin/sources/live?b": `Crawler rests until`,
		"/admin/sources/live?c": `Board backlog (Workday)`,
		"/admin/sources/live?d": `150 boards with IT jobs, oldest read: never`,
		// fixed sources with their open jobs, a failing one marked (#768)
		"/admin/sources?q=y": `data-fixed="amazon"`,
		"/admin/sources?q=z": `http_429`,
		// views with their counts; the catalog is the default view (#768 follow-up)
		"/admin/sources?q=c":            `data-count="gone"`,
		"/admin/sources?q=d&state=gone": `aria-current="page" class="adm-count"`,
		"/admin/queue":                  `data-job="42"`,
	} {
		if rec := a.do(http.MethodGet, path, nil, user, nil); rec.Code != http.StatusNotFound {
			t.Errorf("user sees %s: %d", path, rec.Code)
		}
		if body := a.do(http.MethodGet, path, nil, admin, nil).Body.String(); !strings.Contains(body, want) {
			t.Errorf("%s lacks %s", path, want)
		}
	}
	if rec := a.do(http.MethodPost, "/admin/sources/7/disable", nil, user, nil); rec.Code != http.StatusNotFound || !ops.enabled[7] {
		t.Errorf("user switched a source: %d", rec.Code)
	}
	rec := a.do(http.MethodPost, "/admin/sources/7/disable", map[string][]string{"back": {"/admin/sources?state=failing"}}, admin, nil)
	if rec.Code != http.StatusSeeOther || rec.Header().Get("Location") != "/admin/sources?state=failing" || ops.enabled[7] {
		t.Fatalf("disable %d %s", rec.Code, rec.Header().Get("Location"))
	}
	if rec := a.do(http.MethodPost, "/admin/sources/9/enable", nil, admin, nil); rec.Code != http.StatusNotFound {
		t.Errorf("unknown source %d", rec.Code)
	}
	if rec := a.do(http.MethodPost, "/admin/queue/42/retry", nil, admin, nil); rec.Header().Get("Location") != "/admin/queue?done=retried" ||
		len(ops.retried) != 1 {
		t.Fatalf("retry %d", rec.Code)
	}
	log := a.do(http.MethodGet, "/admin/users", nil, admin, nil).Body.String()
	for _, want := range []string{"Board 7 switched off", "Job 42 queued again"} {
		if !strings.Contains(log, want) {
			t.Errorf("admin log lacks %q", want)
		}
	}
}
