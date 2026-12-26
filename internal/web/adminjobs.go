package web

import (
	"errors"
	"net/http"
	"slices"
	"strings"
	"time"

	"github.com/1xxn/getafjob/internal/discovery/urlimport"
	"github.com/1xxn/getafjob/internal/identity"
	"github.com/1xxn/getafjob/internal/web/views"
)

func (s *Server) jobRoutes() []operatorRoute {
	if s.Ops == nil {
		return nil
	}
	return []operatorRoute{
		{pattern: "GET /admin/jobs", handle: s.consoleJobs},
		{pattern: "GET /admin/jobs/sources", handle: s.consoleSources},
		{pattern: "POST /admin/jobs/sources", code: "admin.source_added", limited: true, handle: s.sourceAdd},
		{pattern: "GET /admin/jobs/sources/{id}", handle: s.consoleSource},
		{pattern: "POST /admin/jobs/sources/{id}/on", code: "admin.source_enabled", handle: s.sourceSwitch(true)},
		{pattern: "POST /admin/jobs/sources/{id}/off", code: "admin.source_disabled", handle: s.sourceSwitch(false)},
		{pattern: "POST /admin/jobs/sources/{id}/read", code: "admin.source_read", handle: s.sourceRead},
		{pattern: "GET /admin/jobs/crawler", handle: s.consoleCrawler},
		{pattern: "POST /admin/jobs/crawler/start", code: "admin.crawl_started", limited: true, handle: s.crawlerStart},
	}
}

const (
	lagDays      = 7  // how far back the delay of the search is measured
	coverageDays = 90 // the same for jobs users added by hand
	jobProblems  = 6  // how many sources with a problem the jobs page names
)

// consoleJobs answers whether jobs are found: figures, what needs a look, and how fast the search is.
func (s *Server) consoleJobs(w http.ResponseWriter, r *http.Request, u *identity.User) {
	ctx, now := r.Context(), time.Now()
	d := views.JobsConsoleData{Name: u.DisplayName}
	days, err := s.Operator.Days(ctx, now.AddDate(0, 0, 1-2*overviewDays), now)
	if err != nil {
		s.failed(w, r, u, err)
		return
	}
	d.Days = days
	bad, err := s.Ops.Sources(ctx, SourceFilter{View: SourcesFailing, Limit: jobProblems})
	if err != nil {
		s.failed(w, r, u, err)
		return
	}
	d.Failing = bad.Total
	for _, x := range bad.Rows {
		d.Problems = append(d.Problems, sourceRow(x))
	}
	fixed, err := s.Ops.FixedSources(ctx)
	if err != nil {
		s.failed(w, r, u, err)
		return
	}
	for _, x := range fixed {
		if x.Error != "" || x.Open == 0 {
			d.Fixed = append(d.Fixed, views.FixedRow(x))
		}
	}
	systems, _, err := s.Ops.Lag(ctx, now.AddDate(0, 0, -lagDays))
	if err != nil {
		s.failed(w, r, u, err)
		return
	}
	d.Lag = lagRows(systems)
	if s.Discovery != nil {
		if d.Search, err = s.Discovery.CrawlStatus(ctx); err == nil {
			d.Coverage, err = s.Discovery.Coverage(ctx, coverageDays)
		}
		if err != nil {
			s.failed(w, r, u, err)
			return
		}
	}
	s.render(w, r, http.StatusOK, views.JobsConsole(d))
}

func sourceRow(x SourceStat) views.SourceRow {
	return views.SourceRow{ID: x.ID, Name: x.Name(), System: x.ATS, On: x.Enabled, Read: x.LastRead, Error: x.LastError, State: x.State, Jobs: x.Jobs, Failures: x.Failures}
}

func lagRows(list []SourceLag) []views.LagRow {
	out := make([]views.LagRow, 0, len(list))
	for _, x := range list {
		out = append(out, views.LagRow(x))
	}
	return out
}

// consoleSources is the list of sources: which are read, and which cannot be?
func (s *Server) consoleSources(w http.ResponseWriter, r *http.Request, u *identity.User) {
	ctx := r.Context()
	d := views.SourcesData{Name: u.DisplayName, List: list(r, "state", "q", "system"), Views: SourceViews}
	if v := d.List.Get("state"); v != "" && !slices.Contains(SourceViews, v) {
		s.notFound(w, r, u)
		return
	}
	f := SourceFilter{Query: d.List.Get("q"), View: d.List.Get("state"), System: d.List.Get("system"), Cursor: r.URL.Query().Get("after"), Limit: 25}
	if f.View == "" {
		f.View = SourcesActive
	}
	p, err := s.Ops.Sources(ctx, f)
	if err == nil {
		d.Counts, err = s.Ops.SourceCounts(ctx)
	}
	if err == nil {
		d.Systems, err = s.Ops.Systems(ctx)
	}
	if err != nil {
		s.failed(w, r, u, err)
		return
	}
	for _, x := range p.Rows {
		d.Rows = append(d.Rows, sourceRow(x))
	}
	d.Total, d.List.Next = p.Total, p.Next
	s.render(w, r, http.StatusOK, views.Sources(d))
}

func (s *Server) consoleSource(w http.ResponseWriter, r *http.Request, u *identity.User) {
	id, ok := pathNumber(r)
	if !ok {
		s.notFound(w, r, u)
		return
	}
	x, ok, err := s.Ops.Source(r.Context(), id, time.Now())
	if err != nil {
		s.failed(w, r, u, err)
		return
	}
	if !ok {
		s.notFound(w, r, u)
		return
	}
	d := views.SourceData{Name: u.DisplayName, Row: sourceRow(x.SourceStat), Slug: x.Slug, Own: x.Own, Added: x.Added, LastNew: x.LastNew}
	for _, y := range x.Days {
		d.Days = append(d.Days, views.SourceDay(y))
	}
	for _, y := range x.Newest {
		d.Newest = append(d.Newest, views.SourceJob(y))
	}
	s.render(w, r, http.StatusOK, views.SourcePage(d))
}

// sourceAdd adds the career page of a company; the search reads it from then on.
func (s *Server) sourceAdd(w http.ResponseWriter, r *http.Request, u *identity.User) {
	if s.Discovery == nil {
		s.notFound(w, r, u)
		return
	}
	link := strings.TrimSpace(r.PostFormValue("url"))
	logDetail(r, "url", link)
	b, err := s.Discovery.AddBoard(r.Context(), link)
	if err != nil {
		logNothing(r)
		key := boardErrorKey(err)
		if key == "" {
			s.failed(w, r, u, err)
			return
		}
		s.flashed(w, r, key, "/admin/jobs/sources")
		return
	}
	s.flashed(w, r, "flash.board.added", "/admin/jobs/sources?state="+SourcesAll+"&q="+escaped(b.Slug))
}

// sourceStep carries out an action on a source and goes back to it.
func (s *Server) sourceStep(w http.ResponseWriter, r *http.Request, u *identity.User, key string, do func(id int64) (bool, error)) {
	id, ok := pathNumber(r)
	if !ok {
		s.notFound(w, r, u)
		return
	}
	ok, err := do(id)
	if err != nil {
		s.failed(w, r, u, err)
		return
	}
	if !ok {
		s.notFound(w, r, u)
		return
	}
	logDetail(r, "source", id)
	s.flashed(w, r, key, "/admin/jobs/sources/"+r.PathValue("id"))
}

func (s *Server) sourceSwitch(on bool) func(http.ResponseWriter, *http.Request, *identity.User) {
	key := "flash.console.source_off"
	if on {
		key = "flash.console.source_on"
	}
	return func(w http.ResponseWriter, r *http.Request, u *identity.User) {
		s.sourceStep(w, r, u, key, func(id int64) (bool, error) { return s.Ops.SetSourceEnabled(r.Context(), id, on) })
	}
}

func (s *Server) sourceRead(w http.ResponseWriter, r *http.Request, u *identity.User) {
	s.sourceStep(w, r, u, "flash.console.source_next", func(id int64) (bool, error) { return s.Ops.ReadNext(r.Context(), id, time.Now()) })
}

// consoleCrawler is the technical side of the search: what runs, how fast each system is, and what it does not know.
func (s *Server) consoleCrawler(w http.ResponseWriter, r *http.Request, u *identity.User) {
	ctx, now := r.Context(), time.Now()
	d := views.CrawlerData{Name: u.DisplayName, Now: now}
	a, err := s.Ops.CrawlActivity(ctx, now)
	if err != nil {
		s.failed(w, r, u, err)
		return
	}
	for _, x := range a.Jobs {
		d.Jobs = append(d.Jobs, views.CrawlStep(x))
	}
	for _, x := range a.Lanes {
		d.Lanes = append(d.Lanes, views.CrawlLane{Name: x.Lane, Sources: x.Boards, Requests: x.Requests, Checks: x.Checks, Oldest: x.Oldest, RestUntil: x.RestUntil})
	}
	d.Runs = a.Runs
	systems, slowest, err := s.Ops.Lag(ctx, now.AddDate(0, 0, -lagDays))
	if err != nil {
		s.failed(w, r, u, err)
		return
	}
	d.Lag, d.Slowest = lagRows(systems), lagRows(slowest)
	if c, err := s.Ops.Tenants(ctx); err != nil {
		s.failed(w, r, u, err)
		return
	} else if c.Crawl != "" {
		d.CensusAt = c.At
		for _, x := range c.Systems {
			d.Census = append(d.Census, views.CensusRow{System: x.System, Supported: x.Supported, Companies: x.Tenants})
		}
	}
	if s.Discovery != nil {
		if d.Search, err = s.Discovery.CrawlStatus(ctx); err == nil {
			d.Coverage, err = s.Discovery.Coverage(ctx, coverageDays)
		}
		if err != nil {
			s.failed(w, r, u, err)
			return
		}
	}
	s.render(w, r, http.StatusOK, views.Crawler(d))
}

// crawlerStart reads all sources now.
func (s *Server) crawlerStart(w http.ResponseWriter, r *http.Request, u *identity.User) {
	if s.Discovery == nil {
		s.notFound(w, r, u)
		return
	}
	queued, err := s.Discovery.TriggerCrawl(r.Context())
	if err != nil {
		s.failed(w, r, u, err)
		return
	}
	key := "flash.console.search_started"
	if !queued { // one runs or waits already
		logNothing(r)
		key = "flash.console.search_runs"
	}
	s.flashed(w, r, key, "/admin/jobs/crawler")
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
