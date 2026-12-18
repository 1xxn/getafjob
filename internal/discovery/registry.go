package discovery

import (
	"strings"
	"time"

	"github.com/1xxn/getafjob/internal/platform/vocab"
)

// Board registry (ADR 0038): every known board has a state. Boards with IT jobs are read in every crawl; the others
// only when they are due, at most MaxBoardChecks per crawl and MaxChecksPerSystem per system, so tens of thousands of
// boards cost a few hundred requests per crawl.

// ITState is a board's place in the registry.
type ITState string

// Registry states.
const (
	ITUnknown ITState = "unknown" // not read yet
	ITListed  ITState = "it"      // lists IT jobs: read in every crawl
	ITNone    ITState = "none"    // lists no IT job: read again after NoITRecheck
	ITGone    ITState = "gone"    // the system does not know the board any more: read again after GoneRecheck
)

// Registry budgets and intervals.
const (
	MaxBoardChecks     = 2000 // boards outside the IT state read per crawl or backlog batch: every system's share
	MaxChecksPerSystem = 150  // of them on one system: at HostGap about two and a half minutes of its site
	NoITRecheck        = 7 * 24 * time.Hour
	GoneRecheck        = 30 * 24 * time.Hour
	FailedRecheck      = 24 * time.Hour      // a board outside the IT state that failed
	GoneAfter          = 3                   // answers in a row that the board does not exist
	PendingTries       = 3                   // reads in a row that left jobs unjudged before FailedRecheck
	BotCheckTries      = 3                   // bot checks in a row, DeferRecheck apart, before FailedRecheck
	DeferRecheck       = 20 * time.Minute    // a board not read for want of a turn (Deferred) or after a bot check
	SkipMemory         = 30 * 24 * time.Hour // a job judged not IT is remembered while seen within this
)

// SlowSystems have a request gap three times HostGap (sources.WorkdayGap): a batch takes MaxChecksSlowSystem of their
// boards per lane (a Workday data center), so every share takes about as long and no lane waits for another.
var SlowSystems = []string{"workday"}

// MaxChecksSlowSystem is the share of a slow system.
const MaxChecksSlowSystem = MaxChecksPerSystem / 3

// ITOnly reports whether a source stores only jobs InScope: company boards and career sites do, job boards and
// portals (read with the users' searches) store everything they list.
func ITOnly(source string) bool {
	return !IsAggregator(source) && !strings.HasPrefix(source, "import:")
}

// IsITJob reports whether a posting is an IT job; without a description the title decides alone.
func IsITJob(p Posting) bool { return vocab.IsITJob(p.Title, p.Description) }

// SourceOutcome is what one crawl saw of a source.
type SourceOutcome struct {
	Error       string // error code; empty when the source answered
	NotModified bool
	ITJobs      int  // jobs in scope listed (only counted for ITOnly sources)
	New         int  // jobs new to the index
	Pending     bool // jobs that could not be judged yet (no details this crawl)
}

// RegistryEntry is a board's registry state.
type RegistryEntry struct {
	State     ITState
	Failures  int        // failed or unfinished (Pending) crawls in a row
	NextCheck *time.Time // nil: due in the next crawl
	ITJobs    int
}

// notFound are the error codes of a board the system does not know.
var notFound = map[string]bool{"http_404": true, "http_410": true}

// Next returns the registry state after a crawl at at saw o.
func (e RegistryEntry) Next(o SourceOutcome, at time.Time) RegistryEntry {
	due := func(d time.Duration) *time.Time { t := at.Add(d); return &t }
	if e.State == "" {
		e.State = ITUnknown
	}
	switch {
	case Deferred(o.Error): // not read for want of a turn: no failure, and soon again
		if e.State != ITListed {
			e.NextCheck = due(DeferRecheck)
		}
		return e
	case o.Error != "":
		e.Failures++
		switch {
		// A board never read that the system does not know is a stale entry (the URL index lags by months): gone at
		// once. One that answered before gets GoneAfter tries, a 404 may be passing.
		case notFound[o.Error] && (e.Failures >= GoneAfter || e.State == ITUnknown):
			e.State, e.NextCheck, e.ITJobs = ITGone, due(GoneRecheck), 0
		case e.State == ITListed:
			e.NextCheck = nil
		case o.Error == BotCheck && e.Failures < BotCheckTries:
			// Bot checks come in runs and pass within minutes (#802): another try soon, a day only after a few.
			e.NextCheck = due(DeferRecheck)
		default:
			e.NextCheck = due(FailedRecheck)
		}
		return e
	case o.NotModified:
		e.Failures = 0
		if e.State == ITListed {
			e.NextCheck = nil
		} else {
			e.NextCheck = due(NoITRecheck)
		}
		return e
	}
	failures := e.Failures
	e.Failures, e.ITJobs = 0, o.ITJobs
	switch {
	case o.ITJobs > 0:
		e.State, e.NextCheck = ITListed, nil
	case o.Pending:
		if e.State == ITGone {
			e.State = ITUnknown
		}
		// Judge the rest in the next crawl; jobs whose details keep failing (pages without a JobPosting) would hold
		// the board in every batch, so after PendingTries reads in a row it waits like a failed one.
		e.Failures, e.NextCheck = failures+1, nil
		if e.Failures >= PendingTries {
			e.NextCheck = due(FailedRecheck)
		}
	default:
		e.State, e.NextCheck = ITNone, due(NoITRecheck)
	}
	return e
}
