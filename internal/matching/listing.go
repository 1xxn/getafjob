package matching

import (
	"context"
	"errors"
	"slices"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/google/uuid"

	"github.com/1xxn/getafjob/internal/platform/places"
)

// ErrNotFound: the job does not exist or has no result for the user.
var ErrNotFound = errors.New("matching: not found")

// PageSize is the number of jobs on one list page; PageSizes are the ones a user can choose.
const PageSize = 30

// PageSizes are the page sizes to choose from.
var PageSizes = []int{PageSize, 60, 100}

// Bounds of a list request.
const (
	maxQuery = 200
	maxPage  = 5000
	maxPicks = 20 // values of one filter
)

// How an application to a job goes out.
const (
	HowAuto    = "auto"    // from the server
	HowBrowser = "browser" // from the user's own browser: the system looks at where an application comes from
	HowHand    = "hand"    // the site only lets people in, or takes mails
)

// Filter selects the jobs of a list page. Empty fields do not filter. Decisions and LeftOut are what the user looks at,
// the rest narrows it down; List counts every view with the rest applied.
type Filter struct {
	Query         string     // full-text search over title, company and description
	Decisions     []Decision // e.g. match and maybe
	LeftOut       bool       // only what the user left out, or excludes by company or word; else none of it
	Workplaces    []string   // remote, hybrid, onsite
	Location      string     // a city, a country, or a part of the place as written
	Km            int        // around the city of Location; 0: only there
	Source        string     // ATS platform (e.g. greenhouse, lever, ashby, workday, personio)
	MinSalary     int        // minimum salary, about in EUR
	WithSalary    bool       // only jobs that name a salary
	FreshnessDays int        // one of Freshness, or 0 (all)
	Levels        []string   // of Levels
	Techs         []string   // technologies as the reasons name them; one of them is enough
	Company       string     // part of its name
	How           []string   // HowAuto, HowBrowser, HowHand
	Browser       []Origin   // the systems of HowBrowser
	Sort          string     // "match", "newest", "salary", "company"
	SavedOnly     bool       // only jobs the user saved (searches of earlier versions)
	SeenAfter     time.Time  // only jobs first seen after it (saved search alerts); zero: all
	SeenBefore    time.Time  // only jobs first seen at or before it (saved search alerts); zero: all
	AfterJob      int64      // only jobs after it; 0: all
	MinScore      int        // only jobs with at least this score; 0: all
	Page          int        // from 1
	Size          int        // jobs on a page, one of PageSizes
	ItemsOnly     bool       // counts nothing but this view, which spares reading all other jobs

	locations []string // the places of open jobs that Location means; set by Listings
}

// Locations are the places of jobs, as written, that the filter lets through; ok is false when it does not ask for one.
func (f Filter) Locations() (list []string, ok bool) { return f.locations, f.Location != "" }

// Origin is an application system: the first part of a job's source, and the domains of its pages.
type Origin struct {
	Key   string
	Hosts []string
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
	Blocked        bool     // excluded by the user's list of companies and words
	Skipped        bool     // the user left it out
	Reasons        []Reason // in lists only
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
	Items []Item
	Total int // hits of the filter
	// Counts and LeftOut are the hits in every view: the filter without its Decisions and LeftOut.
	Counts  map[Decision]int
	LeftOut int
}

// All is the number of jobs that are not left out, however they fit.
func (l List) All() int { return l.Counts[Match] + l.Counts[Maybe] + l.Counts[Skip] }

// Facet names a filter with a count for each of its values.
type Facet string

// The facets: each counts its values with all other filters applied.
const (
	FacetWorkplace Facet = "workplace"
	FacetSalary    Facet = "salary" // one value "1": names a salary
	FacetAge       Facet = "age"    // values of Freshness; a job counts in all it is young enough for
	FacetLevel     Facet = "level"
	FacetTech      Facet = "tech"    // the most frequent ones
	FacetCompany   Facet = "company" // the most frequent ones
	FacetHow       Facet = "how"
)

// Count is one value of a facet and its jobs.
type Count struct {
	Value string
	N     int
}

// Facets are the values that occur in a view, the most frequent first.
type Facets map[Facet][]Count

// N is the count of one value.
func (f Facets) N(facet Facet, value string) int {
	for _, c := range f[facet] {
		if c.Value == value {
			return c.N
		}
	}
	return 0
}

// Market is what there is to choose from: all open jobs of the instance.
type Market struct{ Jobs, Companies, New int } // New: found within a day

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
	ListMatches(ctx context.Context, userID uuid.UUID, f Filter, offset, limit int) (List, error)
	Facets(ctx context.Context, userID uuid.UUID, f Filter) (Facets, error)
	Market(ctx context.Context) (Market, error)
	OpenLocations(ctx context.Context) ([]string, error) // the places of all open jobs, as written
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
type Listings struct {
	r      Reader
	spots  sync.Map // location as written -> spot
	mu     sync.Mutex
	market Market
	seen   time.Time // of market
}

// NewListings returns the read side of matching.
func NewListings(r Reader) *Listings { return &Listings{r: r} }

// Freshness are the ages in days a list can be limited to, Workplaces where the work can be.
var (
	Freshness  = []int{1, 3, 7, 14, 30}
	Workplaces = []string{"remote", "hybrid", "onsite"}
)

// Levels are the levels a posting can ask for, from the lowest.
func Levels() []string {
	out := make([]string, 0, len(levelNames))
	for l := levelIntern; l <= levelHead; l++ {
		out = append(out, levelNames[l])
	}
	return out
}

// known keeps the values that are in all, in its order.
func known(values, all []string) []string {
	var out []string
	for _, v := range all {
		if slices.Contains(values, v) {
			out = append(out, v)
		}
	}
	return out
}

func short(s string, n int) string {
	s = strings.TrimSpace(s)
	if utf8.RuneCountInString(s) > n {
		s = strings.TrimSpace(string([]rune(s)[:n]))
	}
	return s
}

// Clean bounds a filter from user input: page 1 to maxPage, query of at most maxQuery characters, known values.
func (f Filter) Clean() Filter {
	f.Query = strings.Join(strings.Fields(f.Query), " ")
	if utf8.RuneCountInString(f.Query) > maxQuery {
		f.Query = string([]rune(f.Query)[:maxQuery])
	}
	f.Page = min(max(f.Page, 1), maxPage)
	if !slices.Contains(PageSizes, f.Size) {
		f.Size = PageSize
	}
	f.Workplaces, f.Levels, f.How = known(f.Workplaces, Workplaces), known(f.Levels, Levels()), known(f.How, []string{HowAuto, HowBrowser, HowHand})
	f.Location, f.Company, f.Source = short(f.Location, 100), short(f.Company, 100), strings.ToLower(short(f.Source, 50))
	f.Km = min(max(f.Km, 0), 500)
	var techs []string
	for _, t := range f.Techs {
		if t = short(t, 60); t != "" && !slices.Contains(techs, t) && len(techs) < maxPicks {
			techs = append(techs, t)
		}
	}
	f.Techs = techs
	f.MinSalary = min(max(f.MinSalary, 0), 10_000_000)
	if !slices.Contains(Freshness, f.FreshnessDays) {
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
	f, err := l.locate(ctx, f.Clean())
	if err != nil {
		return List{}, err
	}
	return l.r.ListMatches(ctx, userID, f, (f.Page-1)*f.Size, f.Size)
}

// Facets counts the values of the filters in the view of f.
func (l *Listings) Facets(ctx context.Context, userID uuid.UUID, f Filter) (Facets, error) {
	f, err := l.locate(ctx, f.Clean())
	if err != nil {
		return nil, err
	}
	return l.r.Facets(ctx, userID, f)
}

// marketFor is how long the figures of all open jobs are kept: they are the same for everybody.
const marketFor = time.Minute

// Market is what the user's jobs were chosen from.
func (l *Listings) Market(ctx context.Context) (Market, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	if time.Since(l.seen) < marketFor {
		return l.market, nil
	}
	m, err := l.r.Market(ctx)
	if err == nil {
		l.market, l.seen = m, time.Now()
	}
	return m, err
}

// spot is what a written location means.
type spot struct {
	folded string
	cities [][]places.Place
	areas  []string // countries
}

func (l *Listings) spot(location string) spot {
	if x, ok := l.spots.Load(location); ok {
		return x.(spot) //nolint:forcetypeassert // only spots are stored
	}
	x := spot{folded: " " + strings.TrimSpace(normalize(location)) + " ", cities: places.In(location)}
	for _, a := range places.JobAreas(location) {
		x.areas = append(x.areas, a.Countries...)
	}
	l.spots.Store(location, x)
	return x
}

// locate finds the places of open jobs that the filter means: the ones that name it, the ones around the city it names,
// and the ones in the country it names.
func (l *Listings) locate(ctx context.Context, f Filter) (Filter, error) {
	if f.Location == "" {
		return f, nil
	}
	all, err := l.r.OpenLocations(ctx)
	if err != nil {
		return f, err
	}
	words, country := strings.TrimSpace(normalize(f.Location)), places.CountryCode(f.Location)
	city, isCity := places.Resolve(f.Location)
	if isCity || country != "" {
		words = " " + words + " " // "Essen" is not in "Hessen"; a name nobody knows may be a part of one
	}
	f.locations = []string{}
	for _, loc := range all {
		x := l.spot(loc)
		if strings.Contains(x.folded, words) || country != "" && slices.Contains(x.areas, country) ||
			isCity && country == "" && x.near(city, float64(f.Km)) {
			f.locations = append(f.locations, loc)
		}
	}
	return f, nil
}

// near reports whether one of the spot's cities is at most km from p. A name can mean several towns: the nearest counts.
func (x spot) near(p places.Place, km float64) bool {
	return slices.ContainsFunc(x.cities, func(found []places.Place) bool {
		return slices.ContainsFunc(found, func(c places.Place) bool { return places.Distance(p, c) <= max(km, 1) })
	})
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
	f := Filter{Decisions: []Decision{Match, Maybe}, Sort: "match", AfterJob: after, MinScore: minScore, ItemsOnly: true}
	list, err := l.r.ListMatches(ctx, userID, f, 0, n)
	return Fresh{Best: list.Items, Total: list.Total, Through: through}, err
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
