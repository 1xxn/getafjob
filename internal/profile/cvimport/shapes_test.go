package cvimport

import (
	"fmt"
	"os"
	"slices"
	"strings"
	"testing"
)

// shapes are the ways to write the head of a station: T title, C company, P place, D dates, \t a gap.
var shapes = []string{
	"T\nC, P\nD", "D\nT\nC, P", "T, C, P\tD", "C, P\tD\nT", "C \u2013 T (D)", "T | C | P | D", "D: T, C, P", "D\tT\n\tC, P", "T at C, D", "C (P)\nT\nD",
	"T\nC · P · D", "D | C | T", "T \u2013 C, P\nD", "C\nT\nD\nP", "T @ C\tD", "D\tC, P\n\tT", "T\tD\nC\tP", "C\tP\nT\tD", "T (C, P), D", "D\nC, P\nT", "T, C (D)", "D  T bei C, P",
	"C | T\nD | P", "T\nC\nP\nD",
}

type shapeStation struct{ title, company, place, start, end string }

// People with firms that no word gives away beside those with a legal form.
var shapePeople = [][]shapeStation{
	{{"Senior Backend Engineer", "Vexora", "Berlin", "2021-03", ""}, {"Software Developer", "Blue Heron Ltd", "London", "2018-01", "2021-02"}, {"Junior Developer", "Kestrel Labs", "Leeds", "2015-09", "2017-12"}},
	{{"Teamleiter IT-Infrastruktur", "Kranich & Söhne", "Hamburg", "2020-10", ""}, {"Systemadministrator", "Nordwind Energie GmbH", "Bremen", "2014-04", "2020-09"}, {"IT-Systemelektroniker", "Elektro Hansen", "Kiel", "2010-08", "2014-03"}},
	{{"Site Reliability Engineer", "Tandem Health", "Stockholm", "2022-06", ""}, {"DevOps Engineer", "Quintessa", "Copenhagen", "2019-02", "2022-05"}, {"Platform Engineer", "Ostrava Digital s.r.o.", "Prague", "2016-11", "2019-01"}},
	// names without capitals, with a place or a trade in them, and titles without the usual words
	{{"Head of Platform", "findora", "Munich", "2021-03", ""}, {"Tech Lead", "Berliner Wasserkraft", "Berlin", "2018-01", "2021-02"}, {"Werkstudent Data Science", "BKX", "Potsdam", "2015-09", "2017-12"}},
	{{"Scrum Master", "Haven & Sons", "Vienna", "2020-10", ""}, {"SAP FI/CO Consultant", "7Bridges", "Graz", "2014-04", "2020-09"}, {"IT-Support", "Munich Marine", "Olching", "2010-08", "2014-03"}},
}

var shapeDates = map[string]func(s shapeStation) string{
	"03/2021 - heute":    func(s shapeStation) string { return numeric(s.start) + " \u2013 " + or(numeric(s.end), "heute") },
	"Mar 2021 - Present": func(s shapeStation) string { return named(s.start, 3) + " - " + or(named(s.end, 3), "Present") },
	"March 2021 to date": func(s shapeStation) string { return named(s.start, 9) + " to " + or(named(s.end, 9), "present") },
	"2021 - now":         func(s shapeStation) string { return s.start[:4] + "\u2013" + or(s.end[:min(4, len(s.end))], "now") },
	"since 03/2021":      func(s shapeStation) string { return sinceOr(s, "since ") },
	"Seit 03/2021":       func(s shapeStation) string { return sinceOr(s, "Seit ") },
	"01.03.2021 - 28.02.2023": func(s shapeStation) string {
		return "01." + strings.ReplaceAll(numeric(s.start), "/", ".") + " - " + or(ifSet("28.", strings.ReplaceAll(numeric(s.end), "/", ".")), "aktuell")
	},
	"03.2021 bis 02.2023": func(s shapeStation) string {
		return strings.ReplaceAll(numeric(s.start), "/", ".") + " bis " + or(strings.ReplaceAll(numeric(s.end), "/", "."), "heute")
	},
	"2021/03 - 2023/02": func(s shapeStation) string {
		return strings.Replace(s.start, "-", "/", 1) + " \u2014 " + or(strings.Replace(s.end, "-", "/", 1), "current")
	},
	"Mar 2021 - Present (2 yrs)": func(s shapeStation) string {
		return named(s.start, 3) + " - " + or(named(s.end, 3), "Present") + " (2 yrs 3 mos)"
	},
}

var monthNames = []string{"January", "February", "March", "April", "May", "June", "July", "August", "September", "October", "November", "December"}

func or(a, b string) string {
	if a == "" {
		return b
	}
	return a
}

func ifSet(prefix, s string) string {
	if s == "" {
		return ""
	}
	return prefix + s
}

func numeric(s string) string {
	if s == "" {
		return ""
	}
	return s[5:] + "/" + s[:4]
}

func named(s string, n int) string {
	if s == "" {
		return ""
	}
	name := monthNames[int(s[5]-'0')*10+int(s[6]-'0')-1]
	return name[:min(n, len(name))] + " " + s[:4]
}

func sinceOr(s shapeStation, since string) string {
	if s.end == "" {
		return since + numeric(s.start)
	}
	return numeric(s.start) + " - " + numeric(s.end)
}

// Every order of title, company, place and dates in every usual form of a date.
func TestShapes(t *testing.T) {
	bodies := [][]string{{"• Improved the build and cut its time by half", "• Took part in the on-call rota"}, {"Improved the build and cut its time by half."}, nil, {"- Kept 40 services running", "- Hired three engineers"}, {"• Support for 200 users at five sites"}}
	right, all := 0, 0
	misses := map[string]int{}
	for _, shape := range shapes {
		for form, date := range shapeDates {
			for p, people := range shapePeople {
				var b strings.Builder
				b.WriteString("Max Mustermann\nmax@example.org\n\nExperience\n\n")
				for _, s := range people {
					b.WriteString(strings.NewReplacer("T", s.title, "C", s.company, "P", s.place, "D", date(s)).Replace(shape) + "\n")
					for _, l := range bodies[p] {
						b.WriteString(l + "\n")
					}
					b.WriteString("\n")
				}
				got := ParseAll(b.String()).Experiences
				for i, s := range people {
					all++
					start, end := s.start, s.end
					if form == "2021 - now" {
						start, end = start[:4], end[:min(4, len(end))]
					}
					if len(got) == len(people) && got[i].Title == s.title && got[i].Company == s.company && got[i].StartDate == start && got[i].EndDate == end && got[i].IsCurrent == (s.end == "") {
						right++
						continue
					}
					misses[fmt.Sprintf("%q", shape)]++
					misses[form]++
					misses[fmt.Sprintf("person %d", p)]++
					if f := os.Getenv("SHAPE"); f != "" && f == form {
						t.Logf("%q: want %q %q, got %d", shape, s.title, s.company, len(got))
						if i < len(got) {
							t.Logf("    %q %q %q %s-%s", got[i].Title, got[i].Company, got[i].Location, got[i].StartDate, got[i].EndDate)
						}
					}
				}
			}
		}
	}
	keys := make([]string, 0, len(misses))
	for k := range misses {
		keys = append(keys, k)
	}
	slices.SortFunc(keys, func(a, b string) int { return misses[b] - misses[a] })
	for _, k := range keys {
		t.Logf("%4d %s", misses[k], k)
	}
	if s := share(right, all); s < 95 {
		t.Errorf("%.1f %% of %d stations read", s, all)
	}
}

// eduShapes: G degree with its field, S school, N grade, D dates.
var eduShapes = []string{
	"G\nS\nD", "D\tG\n\tS", "D\tG, S", "S\tD\nG", "G, S, D", "S \u2013 G (D)", "G | S | D", "D\nG\nS", "G\tD\nS\nN", "D: G, S, N", "G (D)\nS, N", "S\nG, D\nN", "D\tS\n\tG\n\tN", "G at S\nD",
}

var shapeStudies = []struct{ written, degree, field, school, grade, start, end string }{
	{"M.Sc. Computer Science", "M.Sc.", "Computer Science", "University of Eastmoor", "Grade: 1.3", "2016-10", "2018-09"},
	{"Bachelor of Engineering in Mechatronics", "Bachelor of Engineering", "Mechatronics", "Eastmoor Polytechnic", "GPA: 3.6/4.0", "2012-10", "2016-09"},
	{"Master Wirtschaftsinformatik", "Master", "Wirtschaftsinformatik", "Hochschule Nordkap", "Note: 1,7", "2016-10", "2018-09"},
	{"Bachelor of Science Angewandte Informatik", "Bachelor of Science", "Angewandte Informatik", "TU Nordkap", "Abschlussnote 2,1", "2012-10", "2016-09"},
	{"Ausbildung zum Fachinformatiker Systemintegration", "Ausbildung", "Fachinformatiker Systemintegration", "Berufskolleg Weserstadt", "Note: 2,0", "2009-08", "2012-07"},
}

func TestEducationShapes(t *testing.T) {
	right, all := 0, 0
	for _, shape := range eduShapes {
		for form, date := range shapeDates {
			if strings.Contains(form, "yrs") {
				continue
			}
			for _, pair := range [][2]int{{0, 1}, {2, 3}, {3, 4}} {
				var b strings.Builder
				b.WriteString("Max Mustermann\nmax@example.org\n\nEducation\n\n")
				for _, i := range pair {
					s := shapeStudies[i]
					b.WriteString(strings.NewReplacer("G", s.written, "S", s.school, "N", s.grade, "D", date(shapeStation{start: s.start, end: s.end})).Replace(shape) + "\n\n")
				}
				got := ParseAll(b.String()).Educations
				for n, i := range pair {
					s := shapeStudies[i]
					all++
					start, end := s.start, s.end
					if form == "2021 - now" {
						start, end = start[:4], end[:4]
					}
					if len(got) == 2 && got[n].Degree == s.degree && got[n].FieldOfStudy == s.field && got[n].Institution == s.school && got[n].StartDate == start && got[n].EndDate == end &&
						(got[n].Grade != "") == strings.Contains(shape, "N") {
						right++
					} else if os.Getenv("SHAPE") == form {
						t.Logf("%q %s: %+v", shape, s.written, got)
					}
				}
			}
		}
	}
	if s := share(right, all); s < 95 {
		t.Errorf("%.1f %% of %d read", s, all)
	}
}
