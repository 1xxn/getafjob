package career

import (
	"strings"
	"testing"
	"time"
)

func TestProfessional(t *testing.T) {
	for title, want := range map[string]bool{
		"Backend Engineer": true, "Werkstudent Softwareentwicklung": false, "Werkstudentin (Backend)": false, "Working Student Backend": false,
		"Software Engineering Intern": false, "Praktikant IT": false, "Praktikum Webentwicklung": false, "Pflichtpraktikum": false, "Trainee Software Development": false,
		"Ausbildung zum Fachinformatiker": false, "Auszubildender Fachinformatiker": false, "Dual Student Computer Science": false, "Studentische Hilfskraft": false,
		"Umschulung zur Fachinformatikerin": false, "Masterand": false, "Student": false, "Product Manager Intern": false,
		"International Project Manager": true, "Internal Tools Engineer": true, "Internship Coordinator": true, "Trainee Program Manager": true, "Leiter Ausbildung": true,
		"Student Services Developer": true, "Fachinformatiker für Systemintegration": true, "Krankenpfleger": true, "IT-Support intern/extern": true, "Lehrer": true,
	} {
		if got := Professional(title); got != want {
			t.Errorf("Professional(%q) = %v", title, got)
		}
	}
}

func TestYears(t *testing.T) {
	now := time.Date(2026, 12, 25, 0, 0, 0, 0, time.UTC)
	// The CV of the audit: seven years, and a student job before them that made it nine.
	audit := []Position{{Title: "Senior Backend Engineer", Start: "2022-01", Current: true}, {Title: "Backend Engineer", Start: "2019-09", End: "2021-12"},
		{Title: "Werkstudent Softwareentwicklung", Start: "2017-04", End: "2018-07"}}
	for _, c := range []struct {
		name string
		ps   []Position
		want int
		ok   bool
	}{
		{"student job left out", audit, 7, true},
		{"overlap once", []Position{{Title: "A", Start: "2020-01", End: "2022-12"}, {Title: "B", Start: "2021-01", End: "2023-12"}}, 4, true},
		{"years alone", []Position{{Title: "A", Start: "2019", End: "2021"}}, 2, true},
		{"months in front", []Position{{Title: "A", Start: "01/2020", End: "12/2021"}}, 2, true},
		{"unreadable date", []Position{{Title: "A", Start: "sometime", End: "2021"}}, 0, false},
		{"student jobs alone", audit[2:], 0, false},
		{"unreadable date of a student job", []Position{{Title: "A", Start: "2019", End: "2021"}, {Title: "Praktikum", Start: "x"}}, 2, true},
		{"none", nil, 0, false},
	} {
		if got, ok := Years(c.ps, now); got != c.want || ok != c.ok {
			t.Errorf("%s: %d %v, want %d %v", c.name, got, ok, c.want, c.ok)
		}
	}
}

func TestStated(t *testing.T) {
	narrow := func(s string) bool { return strings.Contains(s, "Go") }
	type said struct {
		years int
		whole bool
	}
	for text, want := range map[string]said{
		"Backend-Entwickler mit sieben Jahren Berufserfahrung.":                  {7, true},
		"Ich habe 7 Jahre Erfahrung in der Softwareentwicklung.":                 {7, true},
		"Software engineer with over 10 years of professional experience":        {10, true},
		"Engineer with 7+ years' experience building APIs":                       {7, true},
		"Zwölf Jahre einschlägige Berufserfahrung":                               {12, true},
		"I bring twenty years of experience.":                                    {20, true},
		"Fünf Jahre Erfahrung mit Go, neun Jahre Berufserfahrung":                {9, true},
		"Platform engineer with eight years of experience in Go and Kubernetes.": {8, false},
		"Backend-Entwickler mit mehr als sieben Jahren Erfahrung mit Go":         {7, false},
		"5 years of experience with Go":                                          {},
		"3 years of leadership experience":                                       {},
		"2019 - 2021 Erfahrung":                                                  {},
		"Erfahrung seit Jahren":                                                  {},
	} {
		if years, whole := Stated(text, narrow); years != want.years || whole != want.whole {
			t.Errorf("Stated(%q) = %d %v, want %v", text, years, whole, want)
		}
	}
}
