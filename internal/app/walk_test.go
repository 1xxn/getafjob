package app

import (
	"context"
	"fmt"
	"slices"
	"strings"
	"testing"

	"github.com/1xxn/getafjob/internal/preview"

	"github.com/1xxn/getafjob/internal/answers"
	"github.com/1xxn/getafjob/internal/application"
	"github.com/1xxn/getafjob/internal/documents"
	"github.com/1xxn/getafjob/internal/matching"
	"github.com/1xxn/getafjob/internal/profile"
	"github.com/1xxn/getafjob/internal/profile/cvimport"
)

// walker is an invented person with their CV, what they say in the setup and what must come out of it.
type walker struct {
	name, cv, lang string
	permit         []string
	settled        bool
	stated         bool // the CV names the years itself
	salary         string
	years, home    string
	regions        []string
	jobs           map[string]matching.Decision
	holds, never   []string // of everything written about them
}

var walkers = []walker{
	{name: "EU permit, no address", lang: "en", permit: []string{"EU"}, salary: "negotiable", years: "4", regions: []string{"EU"},
		cv: `Erika Musterfrau
erika.musterfrau@example.org

Summary
Data engineer who builds reliable pipelines.

Experience
Data Engineer, Beispiel Analytics GmbH    01/2023 - present
- Built batch pipelines in Python and Airflow for 40 data sources
- Reduced the run time of the nightly load by 60 percent
Data Engineering Intern, Example Labs    03/2022 - 09/2022
- Wrote unit tests in Python

Education
M.Sc. Computer Science, TU Musterstadt    2020 - 2022

Skills
Python, Airflow, PostgreSQL, dbt, GitLab
CI, Docker

Languages
German: native
English: C1
`,
		jobs:  map[string]matching.Decision{"Remote - USA": matching.Skip, "Remote - Spain": matching.Match, "Remote - Europe": matching.Match, "Remote": matching.Maybe, "Remote - United Kingdom": matching.Skip},
		never: []string{"proud", "stolz", "United States", "Intern"}},
	{name: "career changer", lang: "de", permit: []string{"EU"}, salary: "52000", years: "2", home: "DE", regions: []string{"Germany"},
		cv: `Jonas Beispiel
Musterweg 4, 04109 Leipzig
jonas.beispiel@example.org | 0341 1234567

Berufserfahrung
Junior Softwareentwickler, Muster Software GmbH    10/2024 - heute
- Entwicklung von REST-Schnittstellen in Java und Spring Boot
- Automatisierte Tests mit JUnit
Werkstudent Softwareentwicklung, Beispiel IT AG    04/2023 - 09/2024
- Pflege interner Werkzeuge in Python
Umschulung zum Fachinformatiker Anwendungsentwicklung, Bildungswerk Musterstadt    08/2022 - 03/2024

Kenntnisse
Java, Spring Boot, Python, SQL, Git

Sprachen
Deutsch: Muttersprache
Englisch: B2
`,
		jobs:  map[string]matching.Decision{"Leipzig": matching.Match, "Remote - Deutschland": matching.Match, "Remote - USA": matching.Skip, "Remote, Schweiz": matching.Skip, "Remote": matching.Maybe},
		never: []string{"drei Jahre", "vier Jahre", "stolz", "weil", "interessiert"}},
	{name: "Swiss resident", lang: "de", permit: []string{"Switzerland"}, settled: true, stated: true, salary: "110000", years: "9", home: "CH", regions: []string{"Switzerland"},
		cv: `Sofia Muster
Beispielstrasse 12, 8004 Zürich
sofia.muster@example.org | +41 44 123 45 67

Profil
Platform Engineer mit neun Jahren Berufserfahrung.

Berufserfahrung
Senior Platform Engineer, Alpen Beispiel AG    05/2020 - heute
- Betrieb von Kubernetes auf AWS mit Terraform
- Rufbereitschaft für 30 Dienste
System Engineer, Muster Hosting GmbH    03/2017 - 04/2020
- Automatisierung mit Ansible

Kenntnisse
Kubernetes, Terraform, AWS, Ansible, Linux

Sprachen
Deutsch: Muttersprache
Englisch: C1
`,
		jobs:  map[string]matching.Decision{"Zürich": matching.Match, "Remote - Schweiz": matching.Match, "Remote - Germany": matching.Skip, "Remote - EU": matching.Skip, "Remote - DACH": matching.Match, "Remote - USA": matching.Skip},
		holds: []string{"9"}, never: []string{"zehn Jahre", "stolz", "betrieb ich von"}},
}

// setUpFrom is a person after the setup: what the reader found, and the answers of the setup.
func (w walker) setUpFrom(t *testing.T) (applicant, cvimport.ParsedCV) {
	t.Helper()
	cv := cvimport.ParseAll(w.cv)
	p := cv.Profile
	p.Work.WorkCountries, p.Settled = w.permit, w.settled
	if !w.stated {
		p.Work.YearsTotal = profile.YearsOfExperience(cv.Experiences, today) // not of the day the test runs
	}
	var ok bool
	if p.Work.SalaryExpectation, ok = profile.ReadSalary(w.salary); !ok {
		t.Fatalf("%s: salary %q", w.name, w.salary)
	}
	titles := cvimport.ProposeTitles(cv)
	prefs := profile.Preferences{Titles: titles, Remote: true, CoverLetterLang: w.lang}
	if p.Personal.City != "" {
		prefs.Locations = []string{p.Personal.City}
	}
	for _, s := range profile.DraftStories(p, titles, cv.Experiences, cv.Educations, w.lang) {
		p.SetStory(s)
	}
	return applicant{Snapshot: profile.Snapshot{Profile: p, Preferences: prefs}, work: cv.Experiences, edu: cv.Educations}, cv
}

// Three invented people from their CV to a letter and a form: every statement about them is in the CV or in what they said.
// go test -v prints all of it for reading.
func TestWalk(t *testing.T) {
	for _, w := range walkers {
		t.Run(w.name, func(t *testing.T) {
			who, cv := w.setUpFrom(t)
			p := who.Profile
			if p.Work.YearsTotal != w.years || p.Personal.Home() != w.home || !slices.Equal(who.Regions(), w.regions) {
				t.Errorf("years %q, home %q, regions %v", p.Work.YearsTotal, p.Personal.Home(), who.Regions())
			}
			shown := profile.Shown(p, who.work)
			var marked []string
			for _, x := range slices.Concat(profile.Practices, profile.AITools) {
				if shown(x) {
					marked = append(marked, x)
				}
			}
			out := []string{fmt.Sprintf("%s %s, %s %s, country %q, %s years, regions %v", p.Personal.FirstName, p.Personal.LastName, p.Personal.PostalCode, p.Personal.City, p.Personal.Country, p.Work.YearsTotal, who.Regions()),
				fmt.Sprintf("skills %q, marked %q, titles %q, language %s", p.Skills, marked, who.Preferences.Titles, cv.Language)}
			for _, s := range p.Stories {
				out = append(out, "story "+s.Topic+": "+s.Text)
			}
			m := matching.NewMatcher(preview.Criteria(who.Snapshot), nil)
			for loc, want := range w.jobs {
				j := matching.Job{Title: who.Preferences.Titles[0], Location: loc, Description: strings.Join(p.Skills, ", ")}
				if r := m.Evaluate(j, today); r.Decision != want {
					t.Errorf("%s: %s %+v, want %s", loc, r.Decision, r.Reasons, want)
				}
			}
			job := application.Job{Company: "Beispiel Cloud AG", Title: who.Preferences.Titles[0], Location: "Berlin", Description: map[string]string{
				"de": "Wir suchen dich. Dein Profil: mehrere Jahre Erfahrung mit " + strings.Join(p.Skills, ", ") + ". Bitte nenne uns deine Gehaltsvorstellung.",
				"en": "We are looking for you. Requirements: several years of experience with " + strings.Join(p.Skills, ", ") + ". Please include your salary expectations."}[w.lang]}
			for _, seed := range []string{"1", "2", "3", "4", "5", "6"} {
				out = append(out, "letter "+seed+":\n"+documents.WriteLetter(posting(job, w.lang), who.person(), seed, today).Body)
			}
			qs := map[string][]string{"de": {"Wie viele Jahre Berufserfahrung hast du?", "Wie hoch ist deine Gehaltsvorstellung?", "Bist du berechtigt, in Deutschland zu arbeiten?", "In welchem Land wohnst du?", "Warum möchtest du bei uns arbeiten?", "Hast du Erfahrung mit Kafka?", "Was zeichnet dich aus?"},
				"en": {"How many years of professional experience do you have?", "What are your salary expectations?", "Are you authorized to work in Germany?", "Which country do you live in?", "Why do you want to work here?", "Do you have experience with Kafka?", "Are you authorized to work in the US?"}}[w.lang]
			asked := make([]answers.Question, len(qs))
			for i, q := range qs {
				asked[i] = answers.Question{Label: q, Required: true}
			}
			found, _ := answers.Solve(context.Background(), testSolvers(), who.knowledge(job, application.Settings{}, "", nil), asked)
			for i, q := range qs {
				a := "(asks the user)"
				if found[i] != nil {
					a = found[i].Value
				}
				out = append(out, q+" "+a)
			}
			all := strings.Join(out, "\n")
			t.Log("\n" + all)
			for i := range out[2:] { // the topics are no part of what is said
				if _, text, ok := strings.Cut(out[i+2], ":"); ok && (strings.HasPrefix(out[i+2], "story ") || strings.HasPrefix(out[i+2], "letter ")) {
					out[i+2] = text
				}
			}
			said := strings.Join(out[2:], "\n")
			for _, s := range w.holds {
				if !strings.Contains(said, s) {
					t.Errorf("%q is missing", s)
				}
			}
			for _, s := range w.never {
				if strings.Contains(said, s) {
					t.Errorf("%q is said", s)
				}
			}
		})
	}
}
