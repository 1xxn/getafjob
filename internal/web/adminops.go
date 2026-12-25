package web

import (
	"context"
	"errors"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/1xxn/getafjob/internal/discovery"
	"github.com/1xxn/getafjob/internal/discovery/urlimport"
	"github.com/1xxn/getafjob/internal/identity"
	"github.com/1xxn/getafjob/internal/web/views"
)

// RunnerStat is one runner as its runs show it.
type RunnerStat struct {
	ID                                        string
	LastLease                                 time.Time
	Active, Runs24h, Submitted24h, Stopped24h int
}

// SourceStat is one board of the crawl.
type SourceStat struct {
	ID                 int64
	ATS, Slug, Company string
	Enabled            bool
	LastCrawled        *time.Time
	LastError          string
	ITState            string // registry state (ADR 0038): unknown, it, none, gone
	ITJobs             int
}

// SourceLag is how long after publication getafjob found the new jobs of a job system or a board (#718).
type SourceLag struct {
	Source      string // a job system, or a board as system:slug
	Jobs        int
	Median, P90 time.Duration
}

// TenantCensus is how many tenants each job system has in the URL index read last (#677); no Crawl before the first.
type TenantCensus struct {
	Crawl   string
	At      time.Time
	Systems []TenantStat // most tenants first
}

// TenantStat is one job system: its tenants and whether getafjob reads its boards.
type TenantStat struct {
	System    string
	Supported bool
	Tenants   int
}

// QueueCount is how many jobs of a kind are in a state.
type QueueCount struct {
	Kind, State string
	Count       int
}

// QueueFailure is a job that failed and may run again.
type QueueFailure struct {
	ID          int64
	Kind, State string
	Attempt     int
	Error       string
	At          time.Time
}

// AdminOps reads and changes what the admin console shows about runners, sources and the job queue.
type AdminOps interface {
	Business(ctx context.Context, now time.Time) (BusinessStat, error)
	Runners(ctx context.Context, now time.Time) ([]RunnerStat, error)
	// ServerRunnerUsers counts the people whose applications the server runners sent since since (#620).
	ServerRunnerUsers(ctx context.Context, since time.Time) (int, error)
	Sources(ctx context.Context, q, state string, limit, offset int) ([]SourceStat, int, error)
	// SourceCounts counts the boards per view of the sources page.
	SourceCounts(ctx context.Context) (SourceCounts, error)
	SetSourceEnabled(ctx context.Context, id int64, enabled bool) (bool, error)
	Queue(ctx context.Context, now time.Time) ([]QueueCount, []QueueFailure, error)
	Retry(ctx context.Context, id int64) error
	Tenants(ctx context.Context) (TenantCensus, error)
	// Lag is the detection lag of the jobs published and first seen since since: per job system, and the slowest
	// boards.
	Lag(ctx context.Context, since time.Time) (systems, slowest []SourceLag, err error)
	// CrawlActivity is what the crawl and watch queues run or hold at now and the progress of the runs under way
	// (#755).
	CrawlActivity(ctx context.Context, now time.Time) (CrawlActivity, error)
	// FixedSources reports the sources every crawl reads besides the boards: their open jobs, when a job of theirs
	// was seen last and the error of the last full crawl (#768).
	FixedSources(ctx context.Context) ([]FixedSource, error)
}

// SourceCounts are the boards per view of the sources page: the curated catalog, the registry states, failing
// (an error other than a board that is gone) and switched off.
type SourceCounts struct {
	All, Catalog, IT, None, Unknown, Gone, Failing, Disabled int
}

// FixedSource is a source every crawl reads besides the registry boards (Google, Amazon, portals, ...).
type FixedSource struct {
	Name     string
	Open     int
	LastSeen *time.Time
	Error    string
}

// CrawlActivity is what the crawl queues do now (#755) and how the Workday data centers fare (#802).
type CrawlActivity struct {
	Jobs  []CrawlJob
	Runs  []discovery.Progress
	Lanes []CrawlLane
}

// CrawlJob is a job of the crawl or watch queue that runs or waits.
type CrawlJob struct {
	Kind    string
	Queue   string
	Running bool
	Since   time.Time
}

// CrawlLane is a Workday data center: its boards with IT jobs, when the longest unread of them was read last (zero:
// never), and what its request lane did lately.
type CrawlLane struct {
	discovery.LaneState
	Boards int
	Oldest time.Time
}

// sourcesPage is how many boards one page of the sources list shows.
const sourcesPage = 200

// runnerIdle is how long a runner may go without a run before it counts as quiet.
const runnerIdle = time.Hour

// sharedIPDays is the window in which applications of several people from the server's one address count (#620).
const sharedIPDays = 30

func (s *Server) adminRunners(w http.ResponseWriter, r *http.Request, u *identity.User) {
	if s.Ops == nil {
		s.notFound(w, r, u)
		return
	}
	now := time.Now()
	list, err := s.Ops.Runners(r.Context(), now)
	if err != nil {
		s.failed(w, r, u, err)
		return
	}
	d := views.AdminRunnersData{Name: u.DisplayName, HomeRunner: s.Features.HomeRunner}
	if n, err := s.Ops.ServerRunnerUsers(r.Context(), now.AddDate(0, 0, -sharedIPDays)); err == nil && n > 1 {
		d.SharedIP = n
	}
	for _, x := range list {
		d.Runners = append(d.Runners, views.AdminRunnerRow{ID: x.ID, LastLease: views.When(r.Context(), x.LastLease),
			Active: x.Active, Runs: x.Runs24h, Submitted: x.Submitted24h, Stopped: x.Stopped24h,
			Quiet: now.Sub(x.LastLease) > runnerIdle && x.Active == 0})
	}
	s.render(w, r, http.StatusOK, views.AdminRunnersPage(d))
}

func (s *Server) adminSources(w http.ResponseWriter, r *http.Request, u *identity.User) {
	if s.Ops == nil {
		s.notFound(w, r, u)
		return
	}
	q, state := r.URL.Query().Get("q"), r.URL.Query().Get("state")
	if !slices.Contains([]string{"all", "catalog", "failing", "disabled", "it", "none", "gone", "unknown"}, state) {
		state = "catalog" // the curated employers first; the registry's tens of thousands on demand
	}
	from, _ := strconv.Atoi(r.URL.Query().Get("from"))
	from = max(from, 0)
	list, total, err := s.Ops.Sources(r.Context(), q, state, sourcesPage, from)
	if err != nil {
		s.failed(w, r, u, err)
		return
	}
	page := func(at int) string {
		return "/admin/sources?" + url.Values{"q": {q}, "state": {state}, "from": {strconv.Itoa(at)}}.Encode()
	}
	d := views.AdminSourcesData{Name: u.DisplayName, Query: q, State: state, Total: total, Notice: adminNotice(r),
		Back: page(from), From: from}
	if from+len(list) < total {
		d.Next = page(from + sourcesPage)
	}
	if from > 0 {
		d.Prev = page(max(from-sourcesPage, 0))
	}
	if c, err := s.Ops.SourceCounts(r.Context()); err == nil {
		d.Counts = &views.AdminSourceCounts{All: c.All, Catalog: c.Catalog, IT: c.IT, None: c.None, Unknown: c.Unknown,
			Gone: c.Gone, Failing: c.Failing, Disabled: c.Disabled}
	}
	for _, x := range list {
		row := views.AdminSourceRow{ID: strconv.FormatInt(x.ID, 10), ATS: x.ATS, Slug: x.Slug, Company: x.Company,
			Enabled: x.Enabled, Error: x.LastError, ITState: x.ITState, ITJobs: x.ITJobs}
		if x.LastCrawled != nil {
			row.LastCrawled = views.When(r.Context(), *x.LastCrawled)
		}
		d.Sources = append(d.Sources, row)
	}
	if s.Discovery != nil {
		if st, err := s.Discovery.CrawlStatus(r.Context()); err == nil {
			d.Running, d.Queued = st.Running, st.Queued
			if st.LastRunAt != nil && !st.LastRunAt.IsZero() {
				d.LastRun = views.Since(r.Context(), *st.LastRunAt)
			}
		}
		live := s.crawlLive(r.Context())
		d.Live = &live
		if fixed, err := s.Ops.FixedSources(r.Context()); err == nil {
			for _, f := range fixed {
				row := views.AdminFixedRow{Name: f.Name, Open: f.Open, Error: f.Error}
				if f.LastSeen != nil {
					row.LastSeen = views.When(r.Context(), *f.LastSeen)
				}
				d.Fixed = append(d.Fixed, row)
			}
		}
		if c, err := s.Discovery.Coverage(r.Context(), coverageDays); err == nil {
			d.Coverage = adminCoverage(c)
		}
	}
	if systems, slowest, err := s.Ops.Lag(r.Context(), time.Now().AddDate(0, 0, -lagDays)); err == nil {
		d.Lag = adminLag(r.Context(), systems, slowest)
	}
	if c, err := s.Ops.Tenants(r.Context()); err == nil && c.Crawl != "" {
		d.JobSystems = &views.AdminJobSystems{Crawl: c.Crawl, At: views.When(r.Context(), c.At)}
		for _, x := range c.Systems {
			d.JobSystems.Rows = append(d.JobSystems.Rows, views.AdminJobSystemRow{System: x.System, Supported: x.Supported, Tenants: x.Tenants})
		}
	}
	s.render(w, r, http.StatusOK, views.AdminSourcesPage(d))
}

// adminSourceSwitch switches a board on or off and goes back to the list as it was.
func (s *Server) adminSourceSwitch(enabled bool) func(http.ResponseWriter, *http.Request, *identity.User) {
	return func(w http.ResponseWriter, r *http.Request, u *identity.User) {
		id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
		if err != nil || s.Ops == nil {
			s.notFound(w, r, u)
			return
		}
		ok, err := s.Ops.SetSourceEnabled(r.Context(), id, enabled)
		if err != nil {
			s.failed(w, r, u, err)
			return
		}
		if !ok {
			s.notFound(w, r, u)
			return
		}
		code := "admin.source_disabled"
		if enabled {
			code = "admin.source_enabled"
		}
		if err := s.Identity.RecordAdmin(r.Context(), u.ID, code, map[string]any{"source": id}); err != nil {
			s.failed(w, r, u, err)
			return
		}
		http.Redirect(w, r, localBack(r.PostFormValue("back")), http.StatusSeeOther) //nolint:gosec // localBack keeps only paths on this site
	}
}

// adminCrawl starts a crawl of every enabled source now.
func (s *Server) adminCrawl(w http.ResponseWriter, r *http.Request, u *identity.User) {
	if s.Discovery == nil {
		s.notFound(w, r, u)
		return
	}
	if _, err := s.Discovery.TriggerCrawl(r.Context()); err != nil {
		s.failed(w, r, u, err)
		return
	}
	if err := s.Identity.RecordAdmin(r.Context(), u.ID, "admin.crawl_started", nil); err != nil {
		s.failed(w, r, u, err)
		return
	}
	http.Redirect(w, r, "/admin/sources?done=crawl", http.StatusSeeOther)
}

// adminCrawlLive renders the live crawl panel of the sources page; it reloads itself (#755).
func (s *Server) adminCrawlLive(w http.ResponseWriter, r *http.Request, u *identity.User) {
	if s.Ops == nil {
		s.notFound(w, r, u)
		return
	}
	s.render(w, r, http.StatusOK, views.AdminCrawlLive(s.crawlLive(r.Context())))
}

// crawlLive reads the crawl activity for the live panel; a failed read shows an idle panel that tries again.
func (s *Server) crawlLive(ctx context.Context) views.AdminCrawlLiveData {
	now := time.Now()
	a, err := s.Ops.CrawlActivity(ctx, now)
	if err != nil {
		s.Logger.WarnContext(ctx, "crawl activity not read", "err", err)
		return views.AdminCrawlLiveData{}
	}
	d := views.AdminCrawlLiveData{Active: len(a.Jobs) > 0 || len(a.Runs) > 0}
	for _, j := range a.Jobs {
		d.Jobs = append(d.Jobs, views.AdminCrawlJob{Kind: j.Kind, Queue: j.Queue, Running: j.Running,
			Since: views.Since(ctx, j.Since)})
	}
	for _, l := range a.Lanes {
		row := views.AdminCrawlLane{Lane: l.Lane, Boards: l.Boards, Requests: l.Requests, Checks: l.Checks,
			Browser: l.Browser}
		if !l.Oldest.IsZero() {
			row.Oldest = views.Ago(ctx, l.Oldest)
		}
		if l.RestUntil.After(now) {
			row.RestUntil = l.RestUntil.In(views.Zone(ctx)).Format("15:04")
		}
		d.Lanes = append(d.Lanes, row)
	}
	for _, p := range a.Runs {
		d.Runs = append(d.Runs, views.AdminCrawlRun{ID: strconv.FormatInt(p.Run, 10), Kind: p.Kind, Phase: p.Phase,
			Sources: p.Sources, Read: p.Read, Failed: p.Failed, Active: p.Active, Listed: p.Listed, Stored: p.Stored,
			New: p.New, Details: p.Details, DetailsTodo: p.DetailsTodo,
			Started: p.Started.In(views.Zone(ctx)).Format("15:04"), Updated: views.Since(ctx, p.At),
			Stalled: now.Sub(p.At) > 2*time.Minute})
	}
	return d
}

func (s *Server) adminQueue(w http.ResponseWriter, r *http.Request, u *identity.User) {
	if s.Ops == nil {
		s.notFound(w, r, u)
		return
	}
	counts, failures, err := s.Ops.Queue(r.Context(), time.Now())
	if err != nil {
		s.failed(w, r, u, err)
		return
	}
	d := views.AdminQueueData{Name: u.DisplayName, Notice: adminNotice(r)}
	byKind := map[string]*views.AdminQueueRow{}
	for _, c := range counts {
		row, ok := byKind[c.Kind]
		if !ok {
			d.Kinds = append(d.Kinds, views.AdminQueueRow{Kind: c.Kind, States: map[string]int{}})
			row = &d.Kinds[len(d.Kinds)-1]
			byKind[c.Kind] = row
		}
		row.States[c.State] = c.Count
	}
	for _, f := range failures {
		d.Failures = append(d.Failures, views.AdminQueueFailure{ID: strconv.FormatInt(f.ID, 10), Kind: f.Kind, State: f.State,
			Attempt: f.Attempt, Error: f.Error, At: views.When(r.Context(), f.At)})
	}
	s.render(w, r, http.StatusOK, views.AdminQueuePage(d))
}

// adminRetry puts a failed job back in the queue.
func (s *Server) adminRetry(w http.ResponseWriter, r *http.Request, u *identity.User) {
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil || s.Ops == nil {
		s.notFound(w, r, u)
		return
	}
	if err := s.Ops.Retry(r.Context(), id); err != nil {
		if errors.Is(err, context.Canceled) {
			return
		}
		http.Redirect(w, r, "/admin/queue?done=retry_failed", http.StatusSeeOther)
		return
	}
	if err := s.Identity.RecordAdmin(r.Context(), u.ID, "admin.job_retried", map[string]any{"job": id}); err != nil {
		s.failed(w, r, u, err)
		return
	}
	http.Redirect(w, r, "/admin/queue?done=retried", http.StatusSeeOther)
}

// coverageDays is the window of the coverage on the sources page.
const coverageDays = 90

// lagDays is the window of the detection lag on the sources page.
const lagDays = 7

func adminLag(ctx context.Context, systems, slowest []SourceLag) *views.AdminLag {
	rows := func(in []SourceLag) []views.AdminLagRow {
		out := make([]views.AdminLagRow, 0, len(in))
		for _, x := range in {
			out = append(out, views.AdminLagRow{Source: x.Source, Jobs: x.Jobs, Median: views.Span(ctx, x.Median),
				P90: views.Span(ctx, x.P90)})
		}
		return out
	}
	return &views.AdminLag{Days: lagDays, Systems: rows(systems), Slowest: rows(slowest)}
}

func adminCoverage(c discovery.Coverage) *views.AdminCoverage {
	out := &views.AdminCoverage{Days: coverageDays, Reports: c.Reports, Unreadable: c.Unreadable, Indexed: c.Indexed(),
		Listed: c.Listed()}
	for _, ch := range c.Channels {
		out.Rows = append(out.Rows, views.AdminCoverageRow{Channel: string(ch.Channel), Reports: ch.Reports,
			Missed: ch.Missed, Hosts: strings.Join(ch.MissedHosts, ", ")})
	}
	return out
}

// adminAddBoard adds the career site of a company to the sources; the search reads it from then on.
func (s *Server) adminAddBoard(w http.ResponseWriter, r *http.Request, u *identity.User) {
	if s.Discovery == nil {
		s.notFound(w, r, u)
		return
	}
	key := "flash.board.added"
	if _, err := s.Discovery.AddBoard(r.Context(), strings.TrimSpace(r.PostFormValue("url"))); err != nil {
		if key = boardErrorKey(err); key == "" {
			s.failed(w, r, u, err)
			return
		}
	}
	s.flash(w, key)
	http.Redirect(w, r, "/admin/sources", http.StatusSeeOther)
}

// boardErrorKey names why a link gave no career site; empty for a server error.
func boardErrorKey(err error) string {
	switch {
	case errors.Is(err, urlimport.ErrInvalidURL):
		return "flash.board.invalid_failed"
	case errors.Is(err, urlimport.ErrFetchFailed):
		return "flash.board.fetch_failed"
	case errors.Is(err, urlimport.ErrUnsupportedBoard):
		return "flash.board.unknown_failed"
	default:
		return ""
	}
}
