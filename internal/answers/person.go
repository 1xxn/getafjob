package answers

import (
	"math"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/1xxn/getafjob/internal/platform/career"
)

// person is the knowledge taken apart once per page for the rules.
type person struct {
	k    Knowledge
	page []Question // everything open on the page
	now  time.Time

	home     *country // where they live
	city     spot
	jobSpots []spot
	jobAreas []area
	jobWords string // normalized location of the job
	work     []stint
	skills   []skill
}

// stint is a position with its months; dated is false when a date is missing or cannot be read.
type stint struct {
	Station
	from, to time.Time
	dated    bool
	text     string // normalized title and bullets
}

func newPerson(k Knowledge, now time.Time) *person {
	p := &person{k: k, now: now}
	p.home = countryByName(p.fact("personal.country"), false)
	if c := p.fact("personal.city"); c != "" {
		if found := spotsIn(c, false); len(found) > 0 {
			p.city = found[0]
		} else {
			p.city = spot{name: words(c)}
		}
		if p.home != nil {
			p.city.code = p.home.code
			if p.city.place != nil && p.city.place.Country != p.home.code {
				p.city.place = nil
			}
		}
	}
	p.jobWords = words(k.Job.Location)
	p.jobSpots = spotsIn(k.Job.Location, false)
	p.jobAreas = areasIn(k.Job.Location)
	for _, part := range strings.FieldsFunc(k.Job.Location, func(r rune) bool { return strings.ContainsRune(",;/|()", r) }) {
		part = strings.TrimSpace(part)
		if m := match(`^(?i:(?:fully )?remote) (DE|AT|CH|NL|UK|ES|FR|PL|PT|BE)$`).FindStringSubmatch(part); m != nil {
			part = m[1] // "Remote DE"
		}
		if len(part) == 2 && part == strings.ToUpper(part) { // "Berlin, DE"
			if c := countryByCode(part); c != nil && !slices.Contains(p.jobAreas, area{code: c.code}) {
				p.jobAreas = append(p.jobAreas, area{code: c.code})
			}
		}
	}
	// A state of the US makes its towns American, whatever small place elsewhere has the same name.
	for part := range strings.FieldsFuncSeq(k.Job.Location, func(r rune) bool { return strings.ContainsRune(";/|", r) }) {
		if w := strings.ReplaceAll(words(part), "georgia", ""); usStatesRx.MatchString(w) && len(areasIn(part)) == 0 {
			for _, s := range spotsIn(part, false) {
				p.jobSpots = slices.DeleteFunc(p.jobSpots, func(o spot) bool { return o.name == s.name && o.code != "US" })
			}
			if us := (area{code: "US"}); !slices.Contains(p.jobAreas, us) {
				p.jobAreas = append(p.jobAreas, us)
			}
		}
	}
	for _, w := range k.Work {
		s := stint{Station: w, text: words(w.Title + "\n" + strings.Join(w.Bullets, "\n"))}
		from, okFrom := month(w.Start)
		to, okTo := month(w.End)
		switch {
		case w.Current || w.End == "" && okFrom && len(k.Work) == 1:
			to, okTo = now, true
		case okTo && len(strings.TrimSpace(w.End)) > 4:
			to = to.AddDate(0, 1, 0) // the last month counts
		}
		if okFrom && okTo && !to.Before(from) {
			s.from, s.to, s.dated = from, to, true
		}
		p.work = append(p.work, s)
	}
	for _, s := range k.Skills {
		if w := techKey(s); w != "" {
			p.skills = append(p.skills, skill{name: s, key: w})
		}
	}
	return p
}

func (p *person) fact(key string) string { return strings.TrimSpace(p.k.Facts[key]) }

// tri is a yes/no that may be unknown.
type tri int

const (
	unknown tri = 0
	yes     tri = 1
	no      tri = -1
)

func (t tri) not() tri { return -t }

// factTri reads a yes/no fact.
func (p *person) factTri(key string) tri {
	switch p.fact(key) {
	case "true":
		return yes
	case "false":
		return no
	}
	return unknown
}

func either(ts ...tri) tri {
	out := no
	for _, t := range ts {
		if t == yes {
			return yes
		}
		if t == unknown {
			out = unknown
		}
	}
	return out
}

func both(ts ...tri) tri {
	out := yes
	for _, t := range ts {
		if t == no {
			return no
		}
		if t == unknown {
			out = unknown
		}
	}
	return out
}

var (
	isoMonthRx = regexp.MustCompile(`^(\d{4})(?:[-./](\d{1,2}))?(?:[-./]\d{1,2})?$`)
	numMonthRx = regexp.MustCompile(`^(?:\d{1,2}[./-])?(\d{1,2})[./-](\d{4})$`)
	namedRx    = regexp.MustCompile(`^(?:\d{1,2} )?([a-z]+) (\d{4})$`)
	monthNames = map[string]time.Month{"jan": 1, "feb": 2, "mar": 3, "mae": 3, "apr": 4, "may": 5, "mai": 5, "jun": 6,
		"jul": 7, "aug": 8, "sep": 9, "oct": 10, "okt": 10, "nov": 11, "dec": 12, "dez": 12}
)

// month reads the month of a station: 2022-03, 03/2022, March 2022, 2022.
func month(s string) (time.Time, bool) {
	s = strings.TrimSpace(s)
	if m := isoMonthRx.FindStringSubmatch(s); m != nil {
		y, _ := strconv.Atoi(m[1])
		mo := 7 // only a year: its middle, so that the difference of two years stays right
		if m[2] != "" {
			mo, _ = strconv.Atoi(m[2])
		}
		return monthOf(y, mo)
	}
	if m := numMonthRx.FindStringSubmatch(s); m != nil {
		mo, _ := strconv.Atoi(m[1])
		y, _ := strconv.Atoi(m[2])
		return monthOf(y, mo)
	}
	if m := namedRx.FindStringSubmatch(words(s)); m != nil && len(m[1]) >= 3 {
		if mo, ok := monthNames[m[1][:3]]; ok {
			y, _ := strconv.Atoi(m[2])
			return monthOf(y, int(mo))
		}
	}
	return time.Time{}, false
}

func monthOf(y, m int) (time.Time, bool) {
	if y < 1950 || y > 2100 || m < 1 || m > 12 {
		return time.Time{}, false
	}
	return time.Date(y, time.Month(m), 1, 0, 0, 0, 0, time.UTC), true
}

// years is how long the professional positions that pass lasted together; overlapping ones count once. ok is false when none
// passes with readable dates.
func (p *person) years(pass func(stint) bool) (float64, bool) {
	var in []stint
	for _, s := range p.work {
		if !career.Professional(s.Title) || !pass(s) {
			continue
		}
		if !s.dated {
			continue
		}
		in = append(in, s)
	}
	if len(in) == 0 {
		return 0, false
	}
	slices.SortFunc(in, func(a, b stint) int { return a.from.Compare(b.from) })
	var months float64
	var until time.Time
	for _, s := range in {
		from := s.from
		if from.Before(until) {
			from = until
		}
		if s.to.After(from) {
			months += float64((s.to.Year()-from.Year())*12 + int(s.to.Month()) - int(from.Month()))
			until = s.to
		}
	}
	return months / 12, true
}

// mostYears is the longest career the facts leave room for: a position dated by years alone may be up to a year longer.
func (p *person) mostYears() (float64, string, bool) {
	n, basis, ok := p.totalYears()
	if basis == "work" {
		for _, w := range p.k.Work {
			if len(strings.TrimSpace(w.Start)) == 4 || len(strings.TrimSpace(w.End)) == 4 {
				n++
			}
		}
	}
	return n, basis, ok
}

// totalYears is the experience the user stated, else the one their dated positions add up to.
func (p *person) totalYears() (float64, string, bool) {
	if n, ok := leadingNumber(p.fact("work.years_total")); ok {
		return n, "fact:work.years_total", true
	}
	ps := make([]career.Position, len(p.k.Work))
	for i, w := range p.k.Work {
		ps[i] = career.Position{Title: w.Title, Start: w.Start, End: w.End, Current: w.Current}
	}
	n, ok := career.Years(ps, p.now)
	return float64(n), "work", ok
}

var leadingRx = regexp.MustCompile(`\d+(?:[.,]\d+)?`)

func leadingNumber(s string) (float64, bool) {
	m := leadingRx.FindString(s)
	if m == "" {
		return 0, false
	}
	return number(m)
}

// whole writes a number of years: only full ones count.
func whole(n float64) string { return strconv.Itoa(int(math.Floor(n + 1e-9))) }

// current is the position held now; latest the last one, current or not.
func (p *person) current() (stint, bool) {
	for _, s := range p.work {
		if s.Current {
			return s, true
		}
	}
	return stint{}, false
}

func (p *person) latest() (stint, bool) {
	if s, ok := p.current(); ok {
		return s, true
	}
	var out stint
	found := false
	for _, s := range p.work {
		if s.dated && (!found || s.to.After(out.to)) {
			out, found = s, true
		}
	}
	return out, found
}
