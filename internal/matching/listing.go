package matching

import (
	"context"
	"errors"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/google/uuid"
)

// ErrNotFound: the job does not exist or has no result for the user.
var ErrNotFound = errors.New("matching: not found")

// PageSize is the number of jobs on one list page.
const PageSize = 50

// Bounds of a list request.
const (
	maxQuery = 200
	maxPage  = 200
)

// Filter selects the jobs of a list page. Empty fields do not filter.
type Filter struct {
	Query         string     // full-text search over title, company and description
	Decisions     []Decision // e.g. match and maybe
	Workplace     string     // remote, hybrid or onsite
	Location      string     // city or country substring
	Source        string     // ATS platform (e.g. greenhouse, lever, ashby, workday, personio)
	MinSalary     int        // minimum salary in EUR
	FreshnessDays int        // 1 (24h), 3, 7, 14, 30, or 0 (all)
	Sort          string     // "match", "newest", "salary", "company"
	Blocked       bool       // show only blocked jobs
	FormOnly      bool       // only jobs that take applications through a form (applymode.Form)
	SavedOnly     bool       // only jobs the user saved
	SeenAfter     time.Time  // only jobs first seen after it (saved search alerts); zero: all
	SeenBefore    time.Time  // only jobs first seen at or before it (saved search alerts); zero: all
	AfterJob      int64      // only jobs after it (new since a list was shown, List.Latest); 0: all
	MinScore      int        // only jobs with at least this score; 0: all
	Page          int        // from 1
	ItemsOnly     bool       // leaves out Counts, BlockedCount and Latest, which cost more than the list
}

// Item is one job in a list.
type Item struct {
	JobID          int64
	Title          string
	Company        string
	Location       string
	Workplace      string
	Posted         time.Time // zero: unknown
	FirstSeen      time.Time
	Score          int
	Decision       Decision
	SalaryMin      int
	SalaryMax      int
	SalaryCurrency string
	Source         string
	URL            string
	ApplyURL       string
	Blocked        bool
}

// Appeared is when the job came out: its posting date when that is older than the day getafjob found it, else when
// getafjob found it (the posting date has no time of day). The list's "newest" order uses the same rule.
func (it Item) Appeared() time.Time {
	fs := it.FirstSeen.UTC()
	if !it.Posted.IsZero() && it.Posted.Before(time.Date(fs.Year(), fs.Month(), fs.Day(), 0, 0, 0, 0, time.UTC)) {
		return it.Posted
	}
	return it.FirstSeen
}

// List is one page of results.
type List struct {
	Items        []Item
	Total        int // hits of the filter
	Counts       map[Decision]int
	BlockedCount int
	// Latest is the newest job the user has a result for; jobs after it are new to the list (Listings.NewSince).
	Latest int64
}

// Detail is one job with its reasons.
type Detail struct {
	Item
	Description string
	Open        bool
	Reasons     []Reason
	ComputedAt  time.Time
}

// MatchSummary is one job match of the user for export or summary.
type MatchSummary struct {
	JobID      int64
	Title      string
	Company    string
	Location   string
	Workplace  string
	Score      int
	Decision   Decision
	Reasons    []Reason
	ComputedAt time.Time
}

// BlocklistItem represents a blocked employer or keyword.
type BlocklistItem struct {
	ID        int64     `json:"id"`
	UserID    uuid.UUID `json:"user_id"`
	Kind      string    `json:"kind"` // "company" or "keyword"
	Pattern   string    `json:"pattern"`
	CreatedAt time.Time `json:"created_at"`
}

// Reader reads results per user (row-level security).
type Reader interface {
	ListMatches(ctx context.Context, userID uuid.UUID, f Filter, offset, limit int) ([]Item, int, error)
	MatchCounts(ctx context.Context, userID uuid.UUID) (map[Decision]int, int, error)
	// LatestMatchedJob returns the newest job the user has a result for (0: none).
	LatestMatchedJob(ctx context.Context, userID uuid.UUID) (int64, error)
	Match(ctx context.Context, userID uuid.UUID, jobID int64) (Detail, error) // ErrNotFound
	UserMatches(ctx context.Context, userID uuid.UUID) ([]MatchSummary, error)
	ListBlocklist(ctx context.Context, userID uuid.UUID) ([]BlocklistItem, error)
	AddBlocklist(ctx context.Context, userID uuid.UUID, kind, pattern string) error
	RemoveBlocklist(ctx context.Context, userID uuid.UUID, id int64) error
	RemoveBlocklistByPattern(ctx context.Context, userID uuid.UUID, kind, pattern string) error
}

// Listings serves the job list and detail pages.
type Listings struct{ r Reader }

// NewListings returns the read side of matching.
func NewListings(r Reader) *Listings { return &Listings{r: r} }

// Clean bounds a filter from user input: page 1 to maxPage, query of at most maxQuery characters, known values.
func (f Filter) Clean() Filter {
	f.Query = strings.Join(strings.Fields(f.Query), " ")
	if utf8.RuneCountInString(f.Query) > maxQuery {
		f.Query = string([]rune(f.Query)[:maxQuery])
	}
	f.Page = min(max(f.Page, 1), maxPage)
	if !slices.Contains([]string{"remote", "hybrid", "onsite"}, f.Workplace) {
		f.Workplace = ""
	}
	f.Location = strings.TrimSpace(f.Location)
	if utf8.RuneCountInString(f.Location) > 100 {
		f.Location = string([]rune(f.Location)[:100])
	}
	f.Source = strings.ToLower(strings.TrimSpace(f.Source))
	if utf8.RuneCountInString(f.Source) > 50 {
		f.Source = string([]rune(f.Source)[:50])
	}
	f.MinSalary = max(f.MinSalary, 0)
	if f.MinSalary > 10_000_000 {
		f.MinSalary = 10_000_000
	}
	if !slices.Contains([]int{1, 3, 7, 14, 30}, f.FreshnessDays) {
		f.FreshnessDays = 0
	}
	if !slices.Contains([]string{"match", "newest", "salary", "company"}, f.Sort) {
		f.Sort = "match"
	}
	var ds []Decision
	for _, d := range f.Decisions {
		if (d == Match || d == Maybe || d == Skip) && !slices.Contains(ds, d) {
			ds = append(ds, d)
		}
	}
	f.Decisions = ds
	return f
}

// List returns one page of the user's open jobs, ordered by criteria.
func (l *Listings) List(ctx context.Context, userID uuid.UUID, f Filter) (List, error) {
	f = f.Clean()
	items, total, err := l.r.ListMatches(ctx, userID, f, (f.Page-1)*PageSize, PageSize)
	if err != nil {
		return List{}, err
	}
	if f.ItemsOnly {
		return List{Items: items, Total: total}, nil
	}
	counts, blocked, err := l.r.MatchCounts(ctx, userID)
	if err != nil {
		return List{}, err
	}
	latest, err := l.r.LatestMatchedJob(ctx, userID)
	if err != nil {
		return List{}, err
	}
	return List{Items: items, Total: total, Counts: counts, BlockedCount: blocked, Latest: latest}, nil
}

// NewSince counts the jobs of the filter that came after job latest (List.Latest of the list the user sees): what
// a watch pass added since (ADR 0039).
func (l *Listings) NewSince(ctx context.Context, userID uuid.UUID, f Filter, latest int64) (int, error) {
	if latest <= 0 {
		return 0, nil
	}
	f = f.Clean()
	f.AfterJob = latest
	_, total, err := l.r.ListMatches(ctx, userID, f, 0, 1)
	return total, err
}

// Fresh is what an alert announces (#717): the user's best open jobs after a job.
type Fresh struct {
	Best    []Item // best first
	Total   int    // all of them
	Through int64  // the newest job rated for the user: the fits after it are not known yet
}

// NewFits returns at most n of the user's open fitting jobs after job after with at least minScore, leaving out what
// the list leaves out (blocked companies and keywords).
func (l *Listings) NewFits(ctx context.Context, userID uuid.UUID, after int64, minScore, n int) (Fresh, error) {
	through, err := l.r.LatestMatchedJob(ctx, userID)
	if err != nil || after <= 0 || through <= after {
		return Fresh{Through: through}, err
	}
	f := Filter{Decisions: []Decision{Match, Maybe}, Sort: "match", AfterJob: after, MinScore: minScore}
	items, total, err := l.r.ListMatches(ctx, userID, f, 0, n)
	return Fresh{Best: items, Total: total, Through: through}, err
}

// Detail returns one job with its reasons.
func (l *Listings) Detail(ctx context.Context, userID uuid.UUID, jobID int64) (Detail, error) {
	return l.r.Match(ctx, userID, jobID)
}

// Listed reports whether a job is in the user's job list: rated, and neither filtered out nor a poor fit (#674).
func (l *Listings) Listed(ctx context.Context, userID uuid.UUID, jobID int64) (bool, error) {
	d, err := l.Detail(ctx, userID, jobID)
	if errors.Is(err, ErrNotFound) {
		return false, nil
	}
	return err == nil && d.Decision != Skip, err
}

// UserMatches returns all matches computed for the user.
func (l *Listings) UserMatches(ctx context.Context, userID uuid.UUID) ([]MatchSummary, error) {
	return l.r.UserMatches(ctx, userID)
}

// Blocklist returns all blocked employers and keywords for the user.
func (l *Listings) Blocklist(ctx context.Context, userID uuid.UUID) ([]BlocklistItem, error) {
	return l.r.ListBlocklist(ctx, userID)
}

// AddBlocklist adds a company or keyword to the candidate's blocklist.
func (l *Listings) AddBlocklist(ctx context.Context, userID uuid.UUID, kind, pattern string) error {
	pattern = strings.TrimSpace(pattern)
	if pattern == "" || (kind != "company" && kind != "keyword") {
		return errors.New("matching: invalid blocklist item")
	}
	if utf8.RuneCountInString(pattern) > 200 {
		pattern = string([]rune(pattern)[:200])
	}
	return l.r.AddBlocklist(ctx, userID, kind, pattern)
}

// RemoveBlocklist removes a blocklist item by ID.
func (l *Listings) RemoveBlocklist(ctx context.Context, userID uuid.UUID, id int64) error {
	return l.r.RemoveBlocklist(ctx, userID, id)
}

// RemoveBlocklistByPattern removes a blocklist item by kind and pattern.
func (l *Listings) RemoveBlocklistByPattern(ctx context.Context, userID uuid.UUID, kind, pattern string) error {
	pattern = strings.TrimSpace(pattern)
	if pattern == "" {
		return errors.New("matching: empty pattern")
	}
	return l.r.RemoveBlocklistByPattern(ctx, userID, kind, pattern)
}
