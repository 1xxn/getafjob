// Package wishes understands what a user tells the agent in a sentence: "Backend or platform, Berlin or remote, two
// days in the office at most", "no consultancies", "pause until Monday". It knows a fixed set of wishes in English and
// German and nothing else: what it does not understand it names, so the user never believes something was heard that
// was not.
package wishes

import (
	"slices"
	"strings"
	"time"

	"github.com/1xxn/getafjob/internal/platform/jobkind"
)

// Look is what the agent looks for and how it applies, as far as a sentence can change it.
type Look struct {
	Titles       []string       `json:"titles,omitempty"`
	Places       []string       `json:"places,omitempty"` // "Berlin", "Berlin +50 km" or a country
	Remote       bool           `json:"remote,omitempty"` // remote jobs count as well
	Regions      []string       `json:"regions,omitempty"`
	OfficeDays   *int           `json:"office_days,omitempty"`
	Travel       *int           `json:"travel,omitempty"` // percent
	MinSalary    int            `json:"min_salary,omitempty"`
	NotTitles    []string       `json:"not_titles,omitempty"` // words in a title
	NotCompanies []string       `json:"not_companies,omitempty"`
	NotKinds     []jobkind.Kind `json:"not_kinds,omitempty"`
	Language     string         `json:"language,omitempty"` // postings in this language only: de or en
	Contract     string         `json:"contract,omitempty"` // permanent, freelance or either
	Time         string         `json:"time,omitempty"`     // full_time, part_time or either
	Strict       bool           `json:"strict,omitempty"`   // strong fits only
	PerDay       int            `json:"per_day,omitempty"`
	Paused       bool           `json:"paused,omitempty"`
	PausedUntil  time.Time      `json:"paused_until,omitzero"`
}

// Field names a part of Look.
type Field string

// Fields.
const (
	Titles       Field = "titles"
	Places       Field = "places"
	Remote       Field = "remote"
	Regions      Field = "regions"
	OfficeDays   Field = "office_days"
	Travel       Field = "travel"
	MinSalary    Field = "min_salary"
	NotTitles    Field = "not_titles"
	NotCompanies Field = "not_companies"
	NotKinds     Field = "not_kinds"
	Language     Field = "language"
	Contract     Field = "contract"
	Time         Field = "time"
	Strict       Field = "strict"
	PerDay       Field = "per_day"
	Paused       Field = "paused"
)

// Op is what happens to a field.
type Op string

// Operations.
const (
	Add  Op = "add"  // to a list
	Drop Op = "drop" // from a list
	Only Op = "only" // the list becomes this and what follows with Only
	Set  Op = "set"  // a single value
	Off  Op = "off"  // the wish no longer holds
)

// Change is one thing that was understood. The interface shows it as a text of its field and operation.
type Change struct {
	Field Field     `json:"field"`
	Op    Op        `json:"op"`
	Value string    `json:"value,omitempty"`
	N     int       `json:"n,omitempty"`
	At    time.Time `json:"at,omitzero"`
}

// Result is what a sentence means.
type Result struct {
	Changes []Change `json:"changes,omitempty"`
	Unknown []string `json:"unknown,omitempty"` // the parts nobody understood, as written
}

// list returns the list a field stands for.
func (l *Look) list(f Field) *[]string {
	switch f {
	case Titles:
		return &l.Titles
	case Places:
		return &l.Places
	case Regions:
		return &l.Regions
	case NotTitles:
		return &l.NotTitles
	case NotCompanies:
		return &l.NotCompanies
	default:
		return nil
	}
}

func same(a string) func(string) bool {
	return func(b string) bool { return fold(a) == fold(b) }
}

// Apply returns the look after the changes and those of them that changed something.
func Apply(l Look, changes []Change) (Look, []Change) {
	l = l.clone()
	var done []Change
	cleared := map[Field]bool{}
	for _, c := range changes {
		before := l.clone()
		switch p := l.list(c.Field); {
		case p != nil:
			applyList(p, c, cleared)
		case c.Field == NotKinds:
			applyKinds(&l, c)
		default:
			applyValue(&l, c)
		}
		if !equal(before, l) {
			done = append(done, c)
		}
	}
	return l, done
}

func applyList(p *[]string, c Change, cleared map[Field]bool) {
	switch c.Op {
	case Only:
		if !cleared[c.Field] {
			*p, cleared[c.Field] = nil, true
		}
		fallthrough
	case Add:
		if !slices.ContainsFunc(*p, same(c.Value)) {
			*p = append(*p, c.Value)
		}
	case Drop:
		*p = slices.DeleteFunc(*p, func(s string) bool { return covers(c.Value, s) })
	case Off:
		*p = nil
	case Set:
		*p = []string{c.Value}
	}
}

// covers reports whether dropping a value takes an entry of the list with it: "Berlin" also drops "Berlin +50 km".
func covers(value, entry string) bool {
	v, e := " "+plain(value)+" ", " "+plain(entry)+" "
	return strings.HasPrefix(e, v) || v == e
}

func applyKinds(l *Look, c Change) {
	k := jobkind.Kind(c.Value)
	switch c.Op {
	case Add, Set, Only:
		if !slices.Contains(l.NotKinds, k) {
			l.NotKinds = append(l.NotKinds, k)
		}
	case Drop, Off:
		l.NotKinds = slices.DeleteFunc(l.NotKinds, func(x jobkind.Kind) bool { return x == k })
	}
}

func applyValue(l *Look, c Change) {
	off := c.Op == Off
	number := func() *int {
		if off {
			return nil
		}
		return &c.N
	}
	switch c.Field {
	case Remote:
		l.Remote = !off
	case OfficeDays:
		l.OfficeDays = number()
	case Travel:
		l.Travel = number()
	case MinSalary:
		l.MinSalary = c.N
	case Language:
		l.Language = c.Value
	case Contract:
		l.Contract = c.Value
	case Time:
		l.Time = c.Value
	case Strict:
		l.Strict = !off
	case PerDay:
		l.PerDay = c.N
	case Paused:
		l.Paused, l.PausedUntil = !off, c.At
	default:
	}
}

func (l Look) clone() Look {
	l.Titles, l.Places, l.Regions = slices.Clone(l.Titles), slices.Clone(l.Places), slices.Clone(l.Regions)
	l.NotTitles, l.NotCompanies, l.NotKinds = slices.Clone(l.NotTitles), slices.Clone(l.NotCompanies), slices.Clone(l.NotKinds)
	return l
}

func equal(a, b Look) bool {
	num := func(x, y *int) bool { return x == nil && y == nil || x != nil && y != nil && *x == *y }
	return slices.Equal(a.Titles, b.Titles) && slices.Equal(a.Places, b.Places) && slices.Equal(a.Regions, b.Regions) &&
		slices.Equal(a.NotTitles, b.NotTitles) && slices.Equal(a.NotCompanies, b.NotCompanies) && slices.Equal(a.NotKinds, b.NotKinds) &&
		num(a.OfficeDays, b.OfficeDays) && num(a.Travel, b.Travel) && a.Remote == b.Remote && a.MinSalary == b.MinSalary &&
		a.Language == b.Language && a.Contract == b.Contract && a.Time == b.Time && a.Strict == b.Strict && a.PerDay == b.PerDay &&
		a.Paused == b.Paused && a.PausedUntil.Equal(b.PausedUntil)
}
