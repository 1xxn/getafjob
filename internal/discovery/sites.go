package discovery

import (
	"context"
	"slices"
	"time"
)

// Career sites (ADR 0038, #680): company websites from public lists (domains with schema.org JobPosting markup from
// Web Data Commons, DACH companies with a website from Wikidata) are checked for a careers page. A known system the
// page embeds joins the registry as a board; JobPosting markup on the page, or on the job pages it links to, makes a
// careers board.

// Limits of one site run and how long a result holds. The client paces requests per site, so the budget bounds
// the run, not the load on any one site.
const (
	SiteBudget    = 30 * time.Minute
	maxSiteChecks = 500
	SiteRecheck   = 90 * 24 * time.Hour
	SiteRetry     = 14 * 24 * time.Hour // after a site that did not answer
)

// Site is a website to check.
type Site struct {
	Domain  string // host name, usually the registrable domain ("muster.de")
	Company string // name from the list; empty: from the jobs or the domain
}

// SiteResult is the outcome of checking one site.
type SiteResult string

// Site results.
const (
	SiteFound SiteResult = "found"
	SiteNone  SiteResult = "none"
	SiteError SiteResult = "error"
)

// RecheckAfter is how long a result holds.
func (r SiteResult) RecheckAfter() time.Duration {
	if r == SiteError {
		return SiteRetry
	}
	return SiteRecheck
}

// SiteCheck records one check and the boards it found.
type SiteCheck struct {
	Domain string
	Result SiteResult
	Boards []Board
}

// CareerSites stores the sites to check and their outcomes.
type CareerSites interface {
	// SiteListRelease names the release of list read last ("" before the first).
	SiteListRelease(ctx context.Context, list string) (string, error)
	// SaveSiteList adds the sites of a release (known ones stay as they are) and records the release as read. It
	// returns the number of sites added.
	SaveSiteList(ctx context.Context, list, release string, sites []Site, at time.Time) (added int, err error)
	// DueSites returns up to limit sites whose check is due at now, those never checked first.
	DueSites(ctx context.Context, now time.Time, limit int) ([]Site, error)
	// RecordSiteChecks stores the outcomes and adds the boards found (origin "discovered"); a board that exists
	// already stays as it is. It returns the number of boards added.
	RecordSiteChecks(ctx context.Context, checks []SiteCheck, at time.Time) (added int, err error)
}

// SiteFinder looks for the jobs of a website: the boards it embeds or a careers board. err means the site did not
// answer.
type SiteFinder interface {
	FindJobs(ctx context.Context, s Site) ([]Board, error)
}

// SiteList is a public list of websites that comes in releases.
type SiteList interface {
	Name() string
	// Release names the newest release.
	Release(ctx context.Context) (string, error)
	// Sites reads one release.
	Sites(ctx context.Context, release string) ([]Site, error)
}

// SiteStats summarizes a site run.
type SiteStats struct {
	Listed     int `json:"listed"` // sites added from new list releases
	ListErrors int `json:"list_errors"`
	Checked    int `json:"checked"`
	Found      int `json:"found"`
	Added      int `json:"added"` // boards
	Errors     int `json:"errors"`
}

// SiteDiscovery reads new list releases and checks the due sites.
type SiteDiscovery struct {
	store       CareerSites
	finder      SiteFinder
	lists       []SiteList
	now         func() time.Time
	parallelism int
	budget      time.Duration
}

// NewSiteDiscovery returns a discovery over store, finder and lists.
func NewSiteDiscovery(store CareerSites, finder SiteFinder, lists ...SiteList) *SiteDiscovery {
	return &SiteDiscovery{store: store, finder: finder, lists: lists, now: time.Now, parallelism: 4, budget: SiteBudget}
}

// WithBudget replaces the time budget of a run (tests).
func (d *SiteDiscovery) WithBudget(b time.Duration) *SiteDiscovery { d.budget = b; return d }

// WithClock replaces the clock (tests).
func (d *SiteDiscovery) WithClock(now func() time.Time) *SiteDiscovery { d.now = now; return d }

// Run reads the lists that have a new release, then checks due sites until the budget is spent. A list that cannot
// be read is counted and skipped; sites left when the budget ends wait for the next run.
func (d *SiteDiscovery) Run(ctx context.Context) (SiteStats, error) {
	var st SiteStats
	for _, l := range d.lists {
		added, err := d.readList(ctx, l)
		if err != nil {
			if ctx.Err() != nil {
				return st, ctx.Err()
			}
			st.ListErrors++
			continue
		}
		st.Listed += added
	}
	due, err := d.store.DueSites(ctx, d.now(), maxSiteChecks)
	if err != nil {
		return st, err
	}
	checks := make([]SiteCheck, len(due))
	end := d.now().Add(d.budget)
	parallel(len(due), d.parallelism, func(i int) {
		if !d.now().Before(end) {
			return // over budget: not checked, not recorded
		}
		boards, err := d.finder.FindJobs(ctx, due[i])
		switch {
		case err != nil:
			checks[i] = SiteCheck{Domain: due[i].Domain, Result: SiteError}
		case len(boards) > 0:
			checks[i] = SiteCheck{Domain: due[i].Domain, Result: SiteFound, Boards: boards}
		default:
			checks[i] = SiteCheck{Domain: due[i].Domain, Result: SiteNone}
		}
	})
	if err := ctx.Err(); err != nil {
		return st, err // canceled: results may be wrong, record nothing
	}
	checks = slices.DeleteFunc(checks, func(c SiteCheck) bool { return c.Result == "" })
	for _, c := range checks {
		st.Checked++
		switch c.Result {
		case SiteFound:
			st.Found++
		case SiteError:
			st.Errors++
		case SiteNone:
		}
	}
	st.Added, err = d.store.RecordSiteChecks(ctx, checks, d.now())
	return st, err
}

// readList stores the newest release of l unless it was read already.
func (d *SiteDiscovery) readList(ctx context.Context, l SiteList) (int, error) {
	release, err := l.Release(ctx)
	if err != nil {
		return 0, err
	}
	last, err := d.store.SiteListRelease(ctx, l.Name())
	if err != nil || last == release {
		return 0, err
	}
	sites, err := l.Sites(ctx, release)
	if err != nil {
		return 0, err
	}
	return d.store.SaveSiteList(ctx, l.Name(), release, sites, d.now())
}
