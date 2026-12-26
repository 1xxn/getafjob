package documents

import (
	"fmt"
	"regexp"
	"slices"
	"strings"
	"testing"
	"unicode"

	"github.com/1xxn/getafjob/internal/platform/prose"
	"github.com/1xxn/getafjob/internal/platform/vocab"
)

// Invented postings in the forms real ones come in.
var invented = []Posting{
	{Company: "Beispielbank AG", Title: "Senior Java Entwickler (m/w/d) Zahlungsverkehr", Location: "Frankfurt am Main, Deutschland", Text: `Über uns
Wir sind eine Bank und wickeln Zahlungen für 200 Firmenkunden ab.

Ihre Aufgaben
- Entwicklung von Diensten für Zahlungen mit Java und Spring Boot
- Betrieb der Dienste auf Kubernetes
- Code Reviews und Einarbeitung neuer Kolleginnen und Kollegen

Ihr Profil
- Mindestens 5 Jahre Erfahrung in der Entwicklung mit Java
- Gute Kenntnisse in PostgreSQL und Kafka
- Wünschenswert: Erfahrung mit Terraform
- Abgeschlossenes Studium der Informatik oder eine vergleichbare Ausbildung
- Sehr gute Deutschkenntnisse, Englisch mindestens B2

Ihre Bewerbung senden Sie uns bitte mit Angabe Ihrer Gehaltsvorstellung und des frühestmöglichen Eintrittstermins.
Kennziffer: 2026-114
Ihre Ansprechpartnerin: Frau Dr. Claudia Vogt`},
	{Company: "Laufrad Beispiel GmbH", Title: "Systemadministrator*in (m/w/d)", Location: "Köln", Text: `Deine Aufgaben
• Du betreust unsere Windows-Server und das Active Directory.
• Du verwaltest Endgeräte mit Intune und hilfst im Second-Level-Support.
• Du automatisierst mit PowerShell.
Das bringst du mit
• Eine Ausbildung zum Fachinformatiker für Systemintegration
• Erfahrung mit Microsoft 365 und VMware
• Von Vorteil: ITIL
Das bieten wir dir
• 30 Tage Urlaub, zwei Tage pro Woche im Büro`},
	{Company: "Alpenwerk Beispiel AG", Title: "Data Engineer 80-100% (w/m/d)", Location: "Zürich, Schweiz", Text: `Deine Aufgaben
- Aufbau unserer Datenplattform mit Databricks und dbt
- Pflege der Strecken in Airflow
Dein Profil
- Mehrere Jahre Erfahrung mit Python und SQL
- Du sprichst Deutsch und Englisch auf dem Niveau B2
Bitte sende uns deine Unterlagen mit deiner Gehaltsvorstellung.`},
	{Company: "exampletravel", Title: "Backend Engineer (Go) - Bookings", Location: "Berlin, Germany", Text: `About us
Example Travel helps travelers to book trains and hotels.
What you'll do
- Build booking services in Go, ready to go live every day
- Take part in our on-call rotation
What you bring
- 3+ years of experience as a backend engineer
- Hands-on experience with Go, PostgreSQL and Kubernetes
- Fluent English, German is a plus
Nice to have
- Terraform, Kafka
- You use AI tools such as Copilot in your work
Please include your salary expectations and your earliest start date.
Contact: Jane Example`},
	{Company: "Example Analytics Ltd.", Title: "Junior Data Scientist", Location: "Remote, Europe", Text: `Requirements:
- Degree in computer science, mathematics or similar
- Python, pandas and scikit-learn
- SQL
Bonus: experience with PyTorch`},
	{Company: "Beispiel Personalservice", Title: "IT-Projektmanager (m/w/d) SAP", Location: "Mannheim", Text: `Im Auftrag eines Kunden suchen wir einen IT-Projektmanager.
Aufgaben
- Leitung von Projekten zur Einführung von SAP S/4HANA
- Abstimmung mit den Fachbereichen
Profil
- Erfahrung in der Projektleitung
- Kenntnisse in Scrum und Jira`},
}

var everybody = map[string]Person{"max": maxM, "erika": erika, "jonas": jonas, "petra": petra, "sofia": sofia, "lena": lena,
	"nobody": {FirstName: "Noa", LastName: "Neu"}}

func TestLetterParts(t *testing.T) {
	for _, x := range []struct {
		person        Person
		posting       int
		subject       string
		starts, holds []string
		never         string
	}{
		{lena, 0, "Bewerbung als Senior Java Entwicklerin Zahlungsverkehr, Kennziffer 2026-114", []string{"Sehr geehrte Frau Dr. Vogt,\n\n"},
			[]string{"bei der Beispielbank AG", "Kündigungsfrist beträgt sechs Wochen zum Quartalsende", "72.000 Euro brutto im Jahr", "Mit freundlichen Grüßen\nLena Muster"}, `\b(euch|eure\w*|ihr)\b`},
		{erika, 1, "Bewerbung als Systemadministratorin", []string{"Hallo zusammen,\n\n"}, []string{"bei der Laufrad Beispiel GmbH", "Viele Grüße\nErika Musterfrau"}, `\b(Ihre\w*|Ihnen|Sie)\b|Gehalt`},
		{sofia, 2, "Bewerbung als Data Engineer", []string{"Hallo zusammen\n\n"}, []string{"Freundliche Grüsse\nSofia Ejemplo"}, `ß|Euro|CHF`},
		{maxM, 3, "Application: Backend Engineer, Bookings", []string{"Dear Jane Example,\n\n"}, []string{"Example Travel", "I can start on 1 April 2027", "85,000 euros gross a year", "Kind regards\nMax Mustermann"}, `exampletravel`},
		{jonas, 4, "Application: Junior Data Scientist", []string{"Dear hiring team,"}, []string{"Example Analytics", "Python"}, `Ltd`},
		{petra, 5, "Bewerbung als IT-Projektmanagerin SAP", []string{"Sehr geehrte Damen und Herren,\n\n"}, nil, `Beispiel Personalservice`},
	} {
		for seed := range 12 {
			l := WriteLetter(invented[x.posting], x.person, fmt.Sprint(seed), testNow)
			if l.Subject != x.subject {
				t.Errorf("subject %q, want %q", l.Subject, x.subject)
			}
			for _, s := range x.starts {
				if !strings.HasPrefix(l.Body, s) {
					t.Errorf("%s: starts with %q", x.subject, l.Body[:40])
				}
			}
			for _, s := range x.holds {
				if !strings.Contains(l.Body, s) {
					t.Errorf("%s: %q is missing in\n%s", x.subject, s, l.Body)
				}
			}
			if m := regexp.MustCompile(x.never).FindString(l.Body); m != "" {
				t.Errorf("%s: holds %q\n%s", x.subject, m, l.Body)
			}
			if l != WriteLetter(invented[x.posting], x.person, fmt.Sprint(seed), testNow) {
				t.Error("the same seed gives another letter")
			}
		}
	}
}

// A student job is no professional experience: neither counted nor added to the years with a technology.
func TestLetterYears(t *testing.T) {
	p := Person{FirstName: "Max", LastName: "Mustermann", Skills: []string{"Go"}, Work: []Station{
		{Company: "Beispiel AG", Title: "Backend Engineer", Start: "2020-01", End: "2023-12", Lines: []string{"Built services in Go"}},
		{Company: "Beispiel Labor GmbH", Title: "Working Student Backend", Start: "2017-01", End: "2019-12", Lines: []string{"Tested services in Go"}}}}
	k := know(p, testNow)
	if k.total != 4 || k.terms[0].years != 4 {
		t.Errorf("%d years in all, %d with Go, want 4", k.total, k.terms[0].years)
	}
	if p.YearsTotal = "3"; know(p, testNow).total != 3 {
		t.Error("the confirmed number does not win")
	}
}

// No wording says what the user feels, likes or has read, gives a reason they never gave, or praises them.
func TestWordingsClaimNothing(t *testing.T) {
	rx := regexp.MustCompile(`(?i)interess|interested|gelesen|\bread (your|the)\b|stolz|proud|passion|begeister|leidenschaft|excited|\blove|\balways\b|immer schon|deshalb|because|\bweil\b|\bso I\b|perfe[ck]t|ideal|exzellent|excellent|besonders|expert`)
	for _, set := range []map[string][]string{openings, plainOpenings, situations, longs, mores, fields, schools, certificates, closings} {
		for _, list := range set {
			for _, w := range list {
				if m := rx.FindString(w); m != "" {
					t.Errorf("%q in %q", m, w)
				}
			}
		}
	}
}

// Studies without a degree are not completed, and neither are those that end later.
func TestLetterSchool(t *testing.T) {
	of := func(s School) string {
		p := Person{FirstName: "Max", LastName: "Mustermann", Education: []School{s}}
		return WriteLetter(invented[4], p, "1", testNow).Body
	}
	s := School{Institution: "TU Musterstadt", Degree: "Bachelor", Field: "Computer Science", Start: "2019-10", End: "2023-09"}
	if b := of(s); !strings.Contains(b, "TU Musterstadt") {
		t.Errorf("no degree in\n%s", b)
	}
	s.End = "2090-09"
	if b := of(s); !regexp.MustCompile(`still studying|At the moment I study`).MatchString(b) {
		t.Errorf("not said to go on:\n%s", b)
	}
	s.End, s.Degree = "2021-09", "Informatikstudium (ohne Abschluss)"
	if b := of(s); strings.Contains(b, "TU Musterstadt") {
		t.Errorf("studies without a degree:\n%s", b)
	}
}

func TestLettersDiffer(t *testing.T) {
	seen := map[string]bool{}
	for seed := range 40 {
		seen[WriteLetter(invented[0], lena, fmt.Sprint(seed), testNow).Body] = true
	}
	if len(seen) < 30 {
		t.Errorf("%d different letters of 40", len(seen))
	}
}

// profileText is everything a person said about themselves.
func profileText(p Person) string {
	parts := append([]string{p.FirstName, p.LastName, p.Title, p.Summary, p.Salary, p.Start, p.Notice, p.City}, p.Skills...)
	parts = append(parts, p.Certificates...)
	for _, l := range p.Languages {
		parts = append(parts, l.Name, l.Level)
	}
	for _, s := range p.Work {
		parts = append(parts, s.Company, s.Title, titleIn(s.Title, prose.English), s.Location, s.Start, s.End)
		parts = append(parts, s.Lines...)
	}
	for _, s := range p.Education {
		parts = append(parts, s.Institution, s.Degree, s.Field, s.Start, s.End, s.Grade)
	}
	for _, s := range p.Stories {
		parts = append(parts, s.Text)
	}
	return strings.Join(parts, "\n")
}

// ownWords are the words of the wordings themselves.
var ownWords = func() map[string]bool {
	var b strings.Builder
	for _, m := range []map[string][]string{openings, plainOpenings, situations, longs, mores, fields, schools, certificates, closings} {
		for _, ps := range m {
			b.WriteString(strings.Join(ps, " ") + " ")
		}
	}
	for _, x := range topics {
		b.WriteString(x.en + " " + x.de + " ")
	}
	for _, x := range languageNames {
		b.WriteString(x.en + " " + x.de + " ")
	}
	b.WriteString("Application Bewerbung Kennziffer Jahr Es Dear Ms Mr Sehr Damen Herren Herr Frau Guten Tag Hallo Freundliche Grüssen Grüßen Grüsse Grüße Viele Mit Kind Dort There Before Davor Außerdem Ausserdem Als As In At Bei Beim Zu Aufgaben " +
		"Prozent Millionen Euro Kündigungsfrist Monate Wochen Monatsende Quartalsende Gehaltsvorstellung Mein Lebenslauf My CV Niveau Muttersprache Ich I " + strings.Join(germanMonths, " "))
	for m := 1; m <= 12; m++ {
		b.WriteString(" " + testNow.AddDate(0, m, 0).Format("January"))
	}
	return wordsOf(b.String())
}()

func wordsOf(s string) map[string]bool {
	out := map[string]bool{}
	for _, w := range strings.FieldsFunc(s, func(r rune) bool { return !unicode.IsLetter(r) && !unicode.IsDigit(r) && r != '#' && r != '+' }) {
		out[strings.ToLower(w)] = true
	}
	return out
}

// invent returns what a text says that neither the profile nor (for company, role and contact) the posting does: technologies,
// numbers and names.
func invent(text string, p Person, posting Posting) []string {
	own := profileText(p)
	r := Read(posting)
	theirs := strings.Join([]string{posting.Company, r.Company, posting.Title, r.Role.Name, r.Role.Male, r.Role.Female, r.Reference, r.Contact.Name}, "\n")
	allowed := wordsOf(own + "\n" + theirs)
	var out []string

	k := know(p, testNow)
	for _, i := range skillsIn(text, vocab.Normalize(text)) {
		name := vocab.Skills[i].Name
		if !slices.ContainsFunc(k.terms, func(t term) bool { return slices.Contains(t.skills, i) }) && vocab.SkillCounts(vocab.Normalize(own + "\n" + theirs))[i] == 0 {
			out = append(out, "technology "+name)
		}
	}
	numbersOf := map[string]bool{fmt.Sprint(k.total): true, number(k.total, "en"): true, number(k.total, "de"): true}
	for _, t := range k.terms {
		for _, l := range []string{"en", "de"} {
			numbersOf[number(t.years, l)] = true
		}
	}
	for _, m := range regexp.MustCompile(`\d+`).FindAllString(own, -1) {
		numbersOf[strings.TrimLeft(m, "0")] = true
	}
	if m := payRxOf.FindStringSubmatch(p.Salary); m != nil {
		numbersOf[m[1]+m[3]], numbersOf["000"] = true, true
	}
	for w := range wordsOf(text) {
		if strings.ContainsAny(w[:1], "0123456789") && !numbersOf[w] && !numbersOf[strings.TrimLeft(w, "0")] && !allowed[w] {
			out = append(out, "number "+w)
		}
	}
	for l, words := range numbers {
		for n, w := range words {
			if n < 2 || !wordsOf(text)[w] || numbersOf[w] || allowed[w] {
				continue
			}
			if _, unit, _ := strings.Cut(p.Notice, " "); number(n, l) == w && unit != "" && strings.HasPrefix(p.Notice, fmt.Sprint(n)) {
				continue
			}
			out = append(out, "number "+w)
		}
	}
	names := regexp.MustCompile(`\p{Lu}[\p{L}\d]+`)
	for _, w := range names.FindAllString(text, -1) {
		low := strings.ToLower(w)
		if strings.Contains(own+theirs, w) || ownWords[low] || allowed[strings.TrimSuffix(low, "n")] || allowed[strings.ReplaceAll(low, "ss", "ß")] {
			continue
		}
		out = append(out, "name "+w)
	}
	return out
}

func TestNothingIsInvented(t *testing.T) {
	postings := invented
	if real := corpusOf(t); real != nil {
		postings = append(postings, real...)
	}
	for _, posting := range postings {
		for who, p := range everybody {
			for seed := range 4 {
				l := WriteLetter(posting, p, who+fmt.Sprint(seed), testNow)
				if bad := invent(l.Subject+"\n"+l.Body, p, posting); len(bad) > 0 {
					t.Errorf("%s, %s: %v\n%s", who, posting.Title, bad, l.Body)
				}
				if strings.ContainsAny(l.Body, "–—{}[]\x00") || strings.Contains(l.Body, "..") || strings.Contains(l.Body, "  ") || strings.Contains(l.Body, " .") || strings.Contains(l.Body, " ,") {
					t.Errorf("%s, %s: marks\n%s", who, posting.Title, l.Body)
				}
				if n := len(strings.Fields(l.Body)); n > 230 {
					t.Errorf("%s, %s: %d words", who, posting.Title, n)
				}
			}
		}
	}
}

func BenchmarkLetter(b *testing.B) {
	for i := range b.N {
		WriteLetter(invented[i%len(invented)], maxM, "seed", testNow)
	}
}
