// Package documents makes what goes out with an application: the CV arranged for a job and the cover letter. Both say
// only what the user's profile says; the posting decides about the order and about what is mentioned at all.
package documents

import (
	"slices"
	"strings"
	"time"

	"github.com/1xxn/getafjob/internal/platform/prose"
)

// Person is what the user told about themselves.
type Person struct {
	FirstName, LastName, Email, Phone string
	Street, PostalCode, City, Country string
	LinkedIn, GitHub, Website         string
	Salutation                        string // mr, ms or empty
	Title, Summary                    string
	YearsTotal                        string // years of work as typed; empty: what the stations add up to
	Skills                            []string
	SkillYears                        map[string]int // years the stations do not show
	Languages                         []Language
	Certificates                      []string
	Work                              []Station
	Education                         []School
	Stories                           []Story
	Start, Notice, Salary             string // as typed; the salary is a year's gross pay in euros
	DocumentLanguage                  string // en or de; empty: the language of the posting
}

// Language is a language the person speaks.
type Language struct{ Name, Level string }

// Station is a position they held. Dates are YYYY-MM or YYYY.
type Station struct {
	Company, Title, Location, Start, End string
	Current                              bool
	Lines                                []string
}

// School is a station of their education.
type School struct {
	Institution, Degree, Field, Start, End, Grade string
	Current                                       bool
}

// Story is a text they confirmed (profile.Story).
type Story struct{ Topic, Language, Text string }

// Posting is a job as its source gave it.
type Posting struct {
	Company, Title, Location, Text string
	Language                       string // en or de; empty: read from the text
}

func (p Person) name() string { return strings.TrimSpace(p.FirstName + " " + p.LastName) }

// byDate returns the stations, the present ones first, then the latest start first.
func (p Person) byDate() []Station {
	out := slices.Clone(p.Work)
	slices.SortStableFunc(out, func(a, b Station) int {
		if a.Current != b.Current {
			return map[bool]int{true: -1, false: 1}[a.Current]
		}
		return strings.Compare(b.Start, a.Start)
	})
	return out
}

// language is the language of the documents.
func (p Person) language(r Reading) string {
	if p.DocumentLanguage == prose.English || p.DocumentLanguage == prose.German {
		return p.DocumentLanguage
	}
	return r.Language
}

// span is a time in months since year 0, to being exclusive.
type span struct{ from, to int }

func (s Station) span(now time.Time) (span, bool) {
	from, ok := monthOf(s.Start)
	if !ok {
		return span{}, false
	}
	today := now.Year()*12 + int(now.Month())
	if s.Current {
		return span{from, max(from, today)}, true
	}
	to, ok := monthOf(s.End)
	if !ok {
		return span{}, false
	}
	if strings.Contains(s.End, "-") {
		to++
	}
	return span{from, max(from, min(to, today))}, true
}

// monthOf reads YYYY-MM or YYYY; a year alone is its January.
func monthOf(s string) (int, bool) {
	for _, layout := range []string{"2006-01", "2006"} {
		if t, err := time.Parse(layout, strings.TrimSpace(s)); err == nil {
			return t.Year()*12 + int(t.Month()) - 1, true
		}
	}
	return 0, false
}

// years adds up spans, overlaps counted once, in full years.
func years(spans []span) int {
	slices.SortFunc(spans, func(a, b span) int { return a.from - b.from })
	months, end := 0, 0
	for _, s := range spans {
		if from := max(s.from, end); s.to > from {
			months += s.to - from
			end = s.to
		}
	}
	return months / 12
}
