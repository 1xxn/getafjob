package web

import (
	"context"
	"time"

	"github.com/1xxn/getafjob/internal/discovery"
)

// AdminOps is what the console shows and does about the sources of jobs, the work in the background and the parts of
// the service.
type AdminOps interface {
	Sources(ctx context.Context, f SourceFilter) (SourcePage, error)
	// Source is one source with its last days; false when there is none.
	Source(ctx context.Context, id int64, now time.Time) (SourceDetail, bool, error)
	// SourceCounts counts the sources per view of their list.
	SourceCounts(ctx context.Context) (map[string]int, error)
	// Systems are the job systems there are sources of, by name.
	Systems(ctx context.Context) ([]string, error)
	SetSourceEnabled(ctx context.Context, id int64, enabled bool) (bool, error)
	// ReadNext puts a source in front of all others for the next pass.
	ReadNext(ctx context.Context, id int64, now time.Time) (bool, error)
	// FixedSources are read by every search besides the career pages: their open jobs, when a job of theirs was seen
	// last and the error of the last full search (#768).
	FixedSources(ctx context.Context) ([]FixedSource, error)
	Tenants(ctx context.Context) (TenantCensus, error)
	// Lag is how long after publication jobs published and first seen since since were found: per job system, and the
	// slowest sources.
	Lag(ctx context.Context, since time.Time) (systems, slowest []SourceLag, err error)
	// CrawlActivity is what the search runs or holds now, and how far its runs are (#755).
	CrawlActivity(ctx context.Context, now time.Time) (CrawlActivity, error)

	// Work is what waits, runs and failed in the background, by kind.
	Work(ctx context.Context, now time.Time) ([]Work, error)
	Failures(ctx context.Context, limit int) ([]WorkFailure, error)
	Retry(ctx context.Context, id int64) error
	// PlanNow chooses the next applications of everybody at once instead of within five minutes.
	PlanNow(ctx context.Context) error
	// Parts are the parts of the service that are connected, by their name.
	Parts(ctx context.Context) (map[string]int, error)
	// Load is how much the runners did lately.
	Load(ctx context.Context, now time.Time) (RunLoad, error)
}

// Views of the list of sources. The first one is the default.
const (
	SourcesActive  = "active"  // read regularly: they have IT jobs
	SourcesFailing = "failing" // could not be read last time
	SourcesOwn     = "own"     // of the catalog or added by hand
	SourcesQuiet   = "quiet"   // no IT job at the moment
	SourcesNew     = "new"     // never read
	SourcesGone    = "gone"
	SourcesOff     = "off"
	SourcesAll     = "all"
)

// SourceViews are all views in the order of the page.
var SourceViews = []string{SourcesActive, SourcesFailing, SourcesOwn, SourcesQuiet, SourcesNew, SourcesOff, SourcesGone, SourcesAll}

// SourceFilter narrows the list of sources. Without a view it is all of them.
type SourceFilter struct {
	Query, View, System string
	Cursor              string
	Limit               int
}

// SourcePage is a page of the list.
type SourcePage struct {
	Rows  []SourceStat
	Total int
	Next  string
}

// SourceStat is a career page or job board getafjob reads.
type SourceStat struct {
	ID                 int64
	ATS, Slug, Company string
	Enabled            bool
	LastRead           *time.Time
	LastError          string // code
	State              string // registry state (ADR 0038): unknown, it, none, gone
	Jobs               int    // IT jobs open there
	Failures           int    // in a row
}

// Name is the company, or how the system calls the page.
func (s SourceStat) Name() string {
	if s.Company != "" {
		return s.Company
	}
	return s.Slug
}

// SourceDetail is one source.
type SourceDetail struct {
	SourceStat
	Own       bool // of the catalog or added by hand
	Added     time.Time
	LastNew   *time.Time // when it had a new job last
	NextCheck *time.Time
	Days      []SourceDay
	Newest    []SourceJob
}

// SourceDay is a day of a source.
type SourceDay struct {
	Day                 time.Time
	Reads, Failed, Jobs int
	Error               string // the last one of the day
}

// SourceJob is a job a source has.
type SourceJob struct {
	ID       int64
	Title    string
	Found    time.Time
	Location string
}

// SourceLag is how long after publication getafjob found the new jobs of a job system or a source (#718).
type SourceLag struct {
	Source      string // a job system, or a source as system:slug
	Jobs        int
	Median, P90 time.Duration
}

// TenantCensus is how many companies use each job system, by the web index read last (#677); no Crawl before the first.
type TenantCensus struct {
	Crawl   string
	At      time.Time
	Systems []TenantStat // most companies first
}

// TenantStat is one job system: its companies and whether getafjob reads it.
type TenantStat struct {
	System    string
	Supported bool
	Tenants   int
}

// FixedSource is a source every search reads besides the career pages (Google, Amazon, portals, ...).
type FixedSource struct {
	Name     string
	Open     int
	LastSeen *time.Time
	Error    string
}

// CrawlActivity is what the search does now (#755) and how the Workday data centers fare (#802).
type CrawlActivity struct {
	Jobs  []CrawlJob
	Runs  []discovery.Progress
	Lanes []CrawlLane
}

// CrawlJob is a job of the search that runs or waits.
type CrawlJob struct {
	Kind    string
	Queue   string
	Running bool
	Since   time.Time
}

// CrawlLane is a Workday data center: its sources with IT jobs, when the longest unread of them was read last (zero:
// never), and what its request lane did lately.
type CrawlLane struct {
	discovery.LaneState
	Boards int
	Oldest time.Time
}

// Work is one kind of work in the background.
type Work struct {
	Kind             string
	Waiting, Running int       // waiting: due already
	Later            int       // planned for a time that has not come
	Failed           int       // given up in the last day
	Done             int       // in the last day
	Oldest           time.Time // since when the first of the waiting ones is due; zero: none waits
}

// WorkFailure is work that failed: it is tried again, or was given up.
type WorkFailure struct {
	ID      int64
	Kind    string
	GivenUp bool
	Attempt int
	Error   string
	At      time.Time
}

// RunLoad is how much the runners of the server did in the last seven days.
type RunLoad struct {
	Runs      int
	Average   time.Duration // of a run
	Customers int           // whose applications they were
}
