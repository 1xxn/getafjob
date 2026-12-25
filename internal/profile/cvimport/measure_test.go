package cvimport

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/1xxn/getafjob/internal/platform/vocab"
	"github.com/1xxn/getafjob/internal/profile"
)

// wantCV is the expected result of a CV in testdata/cvs, written by hand from the document.
type wantCV struct {
	HeldOut          bool   `json:"held_out"`
	Kind             string `json:"kind"`
	Language         string `json:"language"`
	FirstName        string `json:"first_name"`
	LastName         string `json:"last_name"`
	Email            string `json:"email"`
	Phone            string `json:"phone"`
	Street           string `json:"street"`
	PostalCode       string `json:"postal_code"`
	City             string `json:"city"`
	Country          string `json:"country"`
	BirthDate        string `json:"birth_date"`
	Nationality      string `json:"nationality"`
	LinkedIn         string `json:"linkedin"`
	GitHub           string `json:"github"`
	Website          string `json:"website"`
	CurrentTitle     string `json:"current_title"`
	Stations         []wantStation
	OptionalStations []string `json:"optional_stations"`
	Education        []wantEducation
	Skills           []string
	OptionalSkills   []string `json:"optional_skills"` // fine to find, fine to leave out
	Languages        []profile.Language
	Certificates     []string
}

type wantStation struct {
	Title, Company, Location, Start, End string
	Current                              bool
	Bullets                              []string
}

type wantEducation struct {
	Degree, Field, School, Start, End, Grade string
	Current                                  bool
}

// tally counts right, found and expected values of one kind.
type tally struct{ right, found, want int }

func (c tally) precision() float64 { return share(c.right, c.found) }
func (c tally) recall() float64    { return share(c.right, c.want) }

func share(a, b int) float64 {
	if b == 0 {
		return 100
	}
	return 100 * float64(a) / float64(b)
}

type score struct {
	tallies map[string]*tally
	misses  []string
	cv      string
}

func (s *score) at(kind string) *tally {
	if s.tallies[kind] == nil {
		s.tallies[kind] = &tally{}
	}
	return s.tallies[kind]
}

// value counts a single value; key compares, so that spelling differences without meaning do not count.
func (s *score) value(kind, field, want, got string, key func(string) string) bool {
	c := s.at(kind)
	w, g := key(want), key(got)
	if w != "" {
		c.want++
	}
	if g != "" {
		c.found++
	}
	if w == g {
		if w != "" {
			c.right++
		}
		return true
	}
	s.miss("%s: want %q, got %q", field, want, got)
	return false
}

func (s *score) miss(format string, args ...any) {
	s.misses = append(s.misses, s.cv+" "+fmt.Sprintf(format, args...))
}

func (s *score) set(kind string, want, optional, got []string, key func(string) string) {
	c := s.at(kind)
	keys := func(list []string) map[string]string {
		out := map[string]string{}
		for _, v := range list {
			out[key(v)] = v
		}
		return out
	}
	w, o, g := keys(want), keys(optional), keys(got)
	for k, v := range g {
		if _, ok := w[k]; ok {
			c.right++
			c.found++
		} else if _, ok := o[k]; !ok {
			c.found++
			s.miss("%s: %q is too much", kind, v)
		}
	}
	for k, v := range w {
		c.want++
		if _, ok := g[k]; !ok {
			s.miss("%s: %q is missing", kind, v)
		}
	}
}

var plainText = strings.NewReplacer("\u2013", "-", "\u2014", "-", "\u2019", "'", "\u2018", "'")

func textKey(s string) string {
	return strings.Trim(strings.ToLower(strings.Join(strings.Fields(plainText.Replace(s)), " ")), " .,;:")
}

func digitsKey(s string) string {
	return strings.Map(func(r rune) rune {
		if r == '+' || (r >= '0' && r <= '9') {
			return r
		}
		return -1
	}, s)
}

func linkKey(s string) string {
	s = strings.ToLower(strings.TrimSuffix(s, "/"))
	for _, p := range []string{"https://", "http://", "www."} {
		s = strings.TrimPrefix(s, p)
	}
	return s
}

func skillKey(s string) string {
	if known := vocab.KnownSkills(s); len(known) == 1 {
		return strings.ToLower(known[0])
	}
	return textKey(s)
}

// compare scores one CV. A station or an education counts as right when title, company and dates (degree, field,
// school and dates) all are.
func (s *score) compare(want wantCV, got ParsedCV) {
	p := got.Profile.Personal
	for _, f := range []struct {
		field, want, got string
		key              func(string) string
	}{
		{"first name", want.FirstName, p.FirstName, textKey}, {"last name", want.LastName, p.LastName, textKey},
		{"email", want.Email, p.Email, textKey}, {"phone", want.Phone, p.Phone, digitsKey},
		{"street", want.Street, p.Street, textKey}, {"postal code", want.PostalCode, p.PostalCode, textKey},
		{"city", want.City, p.City, textKey}, {"country", want.Country, p.Country, textKey},
		{"birth date", want.BirthDate, p.BirthDate, textKey}, {"nationality", want.Nationality, p.Nationality, textKey},
		{"linkedin", want.LinkedIn, p.LinkedIn, linkKey}, {"github", want.GitHub, p.GitHub, linkKey},
		{"website", want.Website, p.Website, linkKey},
	} {
		s.value("contact", f.field, f.want, f.got, f.key)
	}
	s.value("current title", "current title", want.CurrentTitle, got.Profile.Work.CurrentTitle, textKey)

	s.stations(want, got.Experiences)
	s.education(want, got.Educations)
	s.set("skills", want.Skills, want.OptionalSkills, got.Profile.Skills, skillKey)
	s.set("certificates", want.Certificates, nil, got.Profile.Certifications, textKey)
	langs := func(list []profile.Language) (names, levels []string) {
		for _, l := range list {
			names = append(names, l.Name)
			levels = append(levels, l.Name+" "+l.Level)
		}
		return names, levels
	}
	wantNames, wantLevels := langs(want.Languages)
	names, levels := langs(got.Profile.Languages)
	s.set("languages", wantNames, nil, names, textKey)
	s.set("language levels", wantLevels, nil, levels, textKey)
}

func (s *score) stations(want wantCV, got []profile.WorkExperience) {
	got = slices.DeleteFunc(slices.Clone(got), func(w profile.WorkExperience) bool {
		return slices.ContainsFunc(want.OptionalStations, func(t string) bool { return textKey(t) == textKey(w.Title) })
	})
	pairs := align(len(want.Stations), len(got), func(i, j int) int {
		w, g := want.Stations[i], got[j]
		return 3*same(w.Start, g.StartDate) + 2*same(w.Title, g.Title) + same(w.Company, g.Company) + same(w.End, g.EndDate)
	})
	c := s.at("stations")
	c.want += len(want.Stations)
	c.found += len(got)
	for i, w := range want.Stations {
		var g profile.WorkExperience
		if j := pairs[i]; j >= 0 {
			g = got[j]
		} else {
			s.miss("station %q is missing", w.Title)
		}
		ok := s.value("station title", "title", w.Title, g.Title, textKey)
		ok = s.value("station company", "company of "+w.Title, w.Company, g.Company, textKey) && ok
		ok = s.value("station dates", "dates of "+w.Title, dates(w.Start, w.End, w.Current), dates(g.StartDate, g.EndDate, g.IsCurrent), textKey) && ok
		s.value("station place", "place of "+w.Title, w.Location, g.Location, textKey)
		s.set("bullets", w.Bullets, nil, g.DescriptionBullets, textKey)
		if ok {
			c.right++
		}
	}
	for j, g := range got {
		if !slices.Contains(pairs, j) {
			s.miss("station %q, %q, %s is too much", g.Title, g.Company, g.StartDate)
		}
	}
}

func (s *score) education(want wantCV, got []profile.EducationStation) {
	pairs := align(len(want.Education), len(got), func(i, j int) int {
		w, g := want.Education[i], got[j]
		return 2*same(w.Start+w.End, g.StartDate+g.EndDate) + same(w.Degree, g.Degree) + same(w.Field, g.FieldOfStudy) + same(w.School, g.Institution)
	})
	c := s.at("education")
	c.want += len(want.Education)
	c.found += len(got)
	for i, w := range want.Education {
		var g profile.EducationStation
		if j := pairs[i]; j >= 0 {
			g = got[j]
		} else {
			s.miss("education %q is missing", w.Degree)
		}
		ok := s.value("education degree", "degree", w.Degree, g.Degree, textKey)
		ok = s.value("education field", "field of "+w.Degree, w.Field, g.FieldOfStudy, textKey) && ok
		ok = s.value("education school", "school of "+w.Degree, w.School, g.Institution, textKey) && ok
		ok = s.value("education dates", "dates of "+w.Degree, dates(w.Start, w.End, w.Current), dates(g.StartDate, g.EndDate, g.IsCurrent), textKey) && ok
		s.value("education grade", "grade of "+w.Degree, w.Grade, g.Grade, textKey)
		if ok {
			c.right++
		}
	}
	for j, g := range got {
		if !slices.Contains(pairs, j) {
			s.miss("education %q, %q, %s is too much", g.Degree, g.Institution, g.StartDate)
		}
	}
}

func same(a, b string) int {
	if a != "" && textKey(a) == textKey(b) {
		return 1
	}
	return 0
}

func dates(start, end string, current bool) string {
	if start+end == "" && !current {
		return ""
	}
	if current {
		end += "+"
	}
	return start + " to " + end
}

// align pairs every expected entry with the found one that fits best, each found one once.
func align(want, got int, fit func(i, j int) int) []int {
	pairs, used := make([]int, want), map[int]bool{}
	for i := range pairs {
		pairs[i] = -1
	}
	for least := 8; least > 0; least-- {
		for i := range pairs {
			for j := 0; pairs[i] < 0 && j < got; j++ {
				if !used[j] && fit(i, j) >= least {
					pairs[i], used[j] = j, true
				}
			}
		}
	}
	return pairs
}

func (s *score) table() string {
	var b strings.Builder
	fmt.Fprintf(&b, "%-18s %9s %7s %6s\n", "", "precision", "recall", "of")
	kinds := make([]string, 0, len(s.tallies))
	for k := range s.tallies {
		kinds = append(kinds, k)
	}
	slices.Sort(kinds)
	for _, k := range kinds {
		c := s.tallies[k]
		fmt.Fprintf(&b, "%-18s %9.1f %7.1f %6d\n", k, c.precision(), c.recall(), c.want)
	}
	return b.String()
}

func measure(t *testing.T, heldOut bool) *score {
	t.Helper()
	files, err := filepath.Glob("testdata/cvs/*.json")
	if err != nil || len(files) < 24 {
		t.Fatalf("%d CVs, %v", len(files), err)
	}
	s := &score{tallies: map[string]*tally{}}
	for _, f := range files {
		raw, err := os.ReadFile(f)
		if err != nil {
			t.Fatal(err)
		}
		var want wantCV
		if err := json.Unmarshal(raw, &want); err != nil {
			t.Fatalf("%s: %v", f, err)
		}
		base := strings.TrimSuffix(f, ".json")
		if want.HeldOut != heldOut || !strings.Contains(base, os.Getenv("CV")) {
			continue
		}
		s.cv = filepath.Base(base)[:3]
		s.compare(want, readCV(t, base))
	}
	return s
}

// readCV reads the document that belongs to an expected result.
func readCV(t *testing.T, base string) ParsedCV {
	t.Helper()
	for ext, mime := range map[string]string{".pdf": profile.MimePDF, ".docx": profile.MimeDOCX} {
		b, err := os.ReadFile(base + ext)
		if err != nil {
			continue
		}
		layout, err := Read(mime, b)
		if err != nil {
			t.Fatalf("%s: %v", base, err)
		}
		return ParseLayout(layout)
	}
	t.Fatalf("%s has no document", base)
	return ParsedCV{}
}

// least is the lowest precision and recall of each kind. It may only go up.
var least = map[bool]map[string][2]float64{
	false: { // the CVs the reader was built with
		"bullets": {100, 100}, "certificates": {100, 100}, "contact": {100, 100}, "current title": {100, 100}, "education": {100, 100}, "education grade": {100, 100},
		"language levels": {100, 100}, "languages": {100, 100}, "skills": {100, 100}, "station place": {100, 100}, "stations": {100, 100},
	},
	true: { // the CVs that were read only after the reader was ready for them
		"bullets": {100, 100}, "certificates": {92, 96}, "contact": {100, 100}, "current title": {100, 100}, "education": {100, 100}, "education grade": {100, 100},
		"language levels": {100, 100}, "languages": {100, 100}, "skills": {99, 100}, "station place": {100, 98}, "stations": {100, 100},
	},
}

// TestMeasure prints precision and recall of each kind of value. CV=h02 looks at one CV, -v lists what is wrong.
func TestMeasure(t *testing.T) {
	for heldOut, kinds := range least {
		s := measure(t, heldOut)
		t.Logf("held out: %t\n%s", heldOut, s.table())
		if testing.Verbose() {
			t.Log("\n" + strings.Join(s.misses, "\n"))
		}
		if os.Getenv("CV") != "" {
			continue
		}
		for kind, b := range kinds {
			if c := s.at(kind); c.precision() < b[0] || c.recall() < b[1] {
				t.Errorf("held out %t: %s fell to %.1f and %.1f, at least %v", heldOut, kind, c.precision(), c.recall(), b)
			}
		}
	}
}
