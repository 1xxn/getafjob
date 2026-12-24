package discovery

import (
	"context"
	"time"
)

// Batch is what one source delivered.
type Batch struct {
	Postings []Posting
	Complete bool // false when the source caps its results (searches, page limits)
	// NotModified: the source answered 304, nothing changed since the last crawl (no postings).
	NotModified bool
	Validators  Validators // for the next conditional request
	Memo        []byte     // what the source keeps for its next read (Memoizer); nil keeps the last one
}

// Memoizer is a source that keeps something between reads, such as the searches a Workday board's facets gave
// (#802); it gets the memo of its last successful read before it is read.
type Memoizer interface {
	SetMemo(memo []byte)
}

// Validators are the HTTP cache validators of a source's last answer.
type Validators struct {
	ETag, LastModified string
}

// Conditional is a source that can ask "changed since?" with the validators of its last answer.
type Conditional interface {
	SetValidators(v Validators)
}

// Source fetches postings from one board or job board.
type Source interface {
	Name() string
	Fetch(ctx context.Context) (Batch, error)
}

// Detailer is a source whose list leaves out descriptions; Details loads them for one posting.
type Detailer interface {
	Details(ctx context.Context, p *Posting) error
}

// Stats summarizes a crawl.
type Stats struct {
	Fetched       int            `json:"fetched"`
	Seen          int            `json:"seen"`         // known jobs seen again (stubs, unchanged sources)
	NotModified   int            `json:"not_modified"` // sources that answered 304
	Invalid       int            `json:"invalid"`
	Details       int            `json:"details"`
	DetailsFailed int            `json:"details_failed"`
	DetailsLeft   int            `json:"details_left"` // waiting for a later crawl: budget or cap reached
	Duplicates    int            `json:"duplicates"`
	Changes       map[Change]int `json:"changes"`
	Closed        int            `json:"closed"`
	Rechecked     int            `json:"rechecked,omitempty"`    // jobs added by URL whose page was looked at again
	OutOfScope    int            `json:"out_of_scope,omitempty"` // jobs of company sources left out: not IT or not in DACH
}

// CrawlRun records one crawl's metadata and statistics.
type CrawlRun struct {
	ID         int64
	StartedAt  time.Time
	FinishedAt *time.Time
	Sources    []string
	Stats      Stats
	Errors     map[string]string
}

// ActiveRun records an ongoing crawl.
type ActiveRun struct {
	ID        int64
	StartedAt time.Time
	Sources   []string
	Progress  Progress // how far it is; zero before it reported
}

// Store persists the global job index.
type Store interface {
	StartRun(ctx context.Context, sources []string, at time.Time) (int64, error)
	// StartWatch starts the run of a watch pass; crawl status and schedule leave it out.
	StartWatch(ctx context.Context, sources []string, at time.Time) (int64, error)
	// Upsert records one posting; duplicate reports a job-board copy of a job already in the index. An empty
	// description keeps the stored one.
	Upsert(ctx context.Context, runID int64, p Posting, at time.Time) (change Change, duplicate bool, err error)
	// Skipped marks the jobs of fingerprints that were judged not to be IT jobs as seen at, and returns the
	// fingerprints it found.
	Skipped(ctx context.Context, fingerprints []string, at time.Time) (map[string]bool, error)
	// Skip remembers jobs that are not IT jobs, so their pages are not loaded again; it forgets those not seen for
	// SkipMemory.
	Skip(ctx context.Context, fingerprints []string, at time.Time) error
	// UpsertPosting records one posting directly (e.g. from single URL ingestion) and returns its ID.
	UpsertPosting(ctx context.Context, p Posting, at time.Time) (id int64, change Change, err error)
	OpenJobs(ctx context.Context, sources []string) ([]OpenJob, error)
	// Seen marks open jobs as seen at, by fingerprint, and returns the fingerprints it found.
	Seen(ctx context.Context, fingerprints []string, at time.Time) (map[string]bool, error)
	// Described returns the fingerprints of stored jobs that already have a description.
	Described(ctx context.Context, fingerprints []string) (map[string]bool, error)
	Close(ctx context.Context, runID int64, ids []int64, at time.Time) error
	// StaleImports returns open jobs added by URL that were not seen since seenBefore, longest unseen first.
	StaleImports(ctx context.Context, seenBefore time.Time, limit int) ([]ImportedJob, error)
	FinishRun(ctx context.Context, runID int64, s Stats, errs map[string]string, at time.Time) error
	LatestCrawlRun(ctx context.Context) (*CrawlRun, error)
	ActiveCrawlRun(ctx context.Context, since time.Time) (*ActiveRun, error)
}

// Board is a company board of an applicant tracking system; Config holds system-specific JSON (Workday host and
// site, Eightfold host and API). Validators come from the last successful crawl.
type Board struct {
	ID         int64
	ATS        string
	Slug       string
	Company    string
	Config     []byte
	Validators Validators
	Memo       []byte // see Memoizer
	Registry   RegistryEntry
}

// BoardState is what a crawl leaves on a board: validators of a successful fetch, or an error code (validators
// then stay as they were, unless the board is gone), its registry state and whether it had a new job.
type BoardState struct {
	ID         int64
	Company    string
	Validators Validators
	Memo       []byte // nil keeps the last one
	Error      string
	Registry   RegistryEntry
	New        bool
}

// Boards stores the boards to crawl.
type Boards interface {
	// ImportBoards adds new boards and refreshes name and config of known ones; enabled and crawl state stay.
	ImportBoards(ctx context.Context, boards []Board) (inserted, updated int, err error)
	EnabledBoards(ctx context.Context) ([]Board, error)
}

// Registry lists the boards a crawl reads.
type Registry interface {
	// CrawlBoards lists the boards a crawl at now reads: every enabled board with IT jobs, and of the others those
	// that are due, new ones first, at most MaxBoardChecks and MaxChecksPerSystem per system.
	CrawlBoards(ctx context.Context, now time.Time) ([]Board, error)
}

// Backlog lists the boards a backlog read reads between crawls (#754).
type Backlog interface {
	// DueBoards lists the enabled boards of part outside the IT state that are due at now, new ones first, at most
	// MaxBoardChecks and MaxChecksPerSystem per system.
	DueBoards(ctx context.Context, now time.Time, part Part) ([]Board, error)
}

// Part is the systems a backlog read takes: a batch waits for its slowest site, so the SlowSystems are read apart
// and keep their site busy without the others waiting for them.
type Part string

// Parts.
const (
	AllSystems  Part = ""     // a crawl
	FastSystems Part = "fast" // all but SlowSystems
	SlowOnly    Part = "slow" // SlowSystems
)

// BoardStates records the outcome of a crawl per board.
type BoardStates interface {
	SaveBoardStates(ctx context.Context, states []BoardState, at time.Time) error
}

// Watchlist lists the boards a watch pass reads and records what it saw of them (ADR 0039).
type Watchlist interface {
	// LatestJobID returns the newest job of the index (0: none); the jobs a pass adds come after it.
	LatestJobID(ctx context.Context) (int64, error)
	// WatchBoards lists at most n enabled boards with IT jobs that a pass at now reads: the busy ones (a new job
	// within BusyFor) and those no pass read for WatchEvery, longest unread first, a busy one BusyLead ahead of its
	// turn, at most MaxWatchPerLane of one lane.
	WatchBoards(ctx context.Context, now time.Time, n int) ([]Board, error)
	// SaveWatched records when a pass read the boards, their validators (unless the read failed) and new jobs; the
	// registry state stays with the crawl.
	SaveWatched(ctx context.Context, states []BoardState, at time.Time) error
}
