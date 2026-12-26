package app

import (
	"bufio"
	"cmp"
	"encoding/json"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/1xxn/getafjob/internal/answers"
	"github.com/1xxn/getafjob/internal/application"
	"github.com/1xxn/getafjob/internal/profile"
	"github.com/1xxn/getafjob/internal/runner/browser"
	"github.com/1xxn/getafjob/internal/runner/executor"
	"github.com/1xxn/getafjob/internal/runner/planner"
)

// What a complete profile with the mandate reaches on the real forms of testdata/forms without a language model and
// without saved answers. Better numbers may be written here, worse ones fail the test.
//
// The numbers flatter: the rules were written while reading these forms. Part 1, 438 forms, was read throughout. Part 2,
// 112 forms of other companies, was measured before anybody read it: 37 forms done (33.0 %), 226 questions open and 3
// answers wrong, when part 1 stood at 50.7 %. The rules were then widened with one half of it in view, which raised the
// unread half from 32.7 to 40.0 %; after that the second half was read as well.
//
// With the settled profile two more samples of unread forms were measured, none of them in this file: 110 forms with
// 43.8 % of the fitting ones waiting (35.2 % in Germany, Austria, Switzerland or remote) and 7 forms with a wrong
// answer, and after one round of widening 100 others with 35.2 % (25.0 %) waiting and 4 wrong, 2 left out for no good
// reason. Then every answer had to pass a general guard (internal/answers/guard.go), and four more samples were measured
// before anybody read them: 75 forms, 8 with something wrong; 78, 6; 124, 6; and last 75 forms, nearly all at home, with 3
// (4.0 %) wrong and 50.0 % of the fitting ones at home waiting. Expect a form nobody has seen to do as well as the last
// one, not as well as the totals here. Measure new forms with FORMS_CORPUS before reading them.
//
// On 26 December two more samples were counted before anybody read them, all jobs at home: 174 forms, 61.7 % of the fitting
// ones ready and 9 wrong (5.2 %), and 177 forms of other companies, 63.3 % ready and 7 wrong (4.0 %). The code of the day
// before did nearly as well on both (61.7 and 62.0 % ready, 11 and 7 wrong): what was learned from read forms hardly carries
// over. After that a no became rarer, which cost three forms here.
const (
	formsReady   = 360 // fitting forms the autopilot fills in alone
	formsWaiting = 135 // fitting forms with a question for the user
	formsWrong   = 0   // forms with a wrong answer, or left out for no good reason
)

type corpusForm struct {
	ID       string        `json:"id"`
	Language string        `json:"language"`
	Location string        `json:"location"`
	Company  string        `json:"company"`
	Title    string        `json:"title"`
	Home     bool          `json:"home"`   // the job is in Germany, Austria or Switzerland, or remote and open to them
	Part     int           `json:"part"`   // 2: added later, see formsReady
	Misfit   string        `json:"misfit"` // judged: why the job is not for the applicant, "-" for no reason although the rules may think so
	Fields   []corpusField `json:"fields"`
}

type corpusField struct {
	Label    string            `json:"label"`
	Kind     string            `json:"kind"`
	Required bool              `json:"required"`
	Options  []string          `json:"options"`
	Hint     string            `json:"hint"`
	Section  string            `json:"section"`
	Name     string            `json:"name"`
	HTMLID   string            `json:"html_id"`
	Number   bool              `json:"number"`
	Class    string            `json:"class"`
	Judged   map[string]string `json:"judged"`
	Want     string            `json:"want"`
}

func (f corpusForm) fields() []browser.Field {
	fields := make([]browser.Field, len(f.Fields))
	for i, x := range f.Fields {
		fields[i] = browser.Field{ID: fmt.Sprintf("0-%d", i), Kind: x.Kind, Label: x.Label, Required: x.Required, Hint: x.Hint, Section: x.Section,
			Name: x.Name, HTMLID: x.HTMLID}
		if x.Number {
			fields[i].InputType = "number"
		}
		for _, o := range x.Options {
			fields[i].Options = append(fields[i].Options, browser.Option{Label: o, Value: o})
		}
	}
	return fields
}

// invented is the invented applicant the forms are filled for, with what a CV and the old profile form hold.
func invented() applicant {
	p := profile.Profile{
		Personal: profile.Personal{FirstName: "Max", LastName: "Mustermann", Email: "max.mustermann@example.org", Phone: "+49 30 1234567",
			Street: "Beispielstr. 12", PostalCode: "10115", City: "Berlin", Country: "Germany", LinkedIn: "https://www.linkedin.com/in/max-mustermann",
			GitHub: "https://github.com/maxmustermann", Website: "https://example.org", Pronouns: "he/him", Salutation: "mr", BirthDate: "1990-05-17", Nationality: "German"},
		Work: profile.Work{CurrentTitle: "Senior Software Engineer", CurrentEmployer: "Beispiel Software GmbH", YearsTotal: "8", YearsRelevant: "6",
			NoticePeriod: "3 months", EarliestStart: "2027-04-01", SalaryExpectation: "75000", WorkCountries: []string{"EU"}, WorkAuthorizedEU: profile.Yes,
			NeedsSponsorship: profile.No, WillingToRelocate: profile.Yes, DriversLicense: "B", WorkplacePreferred: "remote", HeardFrom: "LinkedIn", OfficeDays: "3", Travel: "25"},
		Skills:    []string{"Go", "Python", "TypeScript", "PostgreSQL", "Kubernetes", "Docker", "AWS", "Terraform", "React", "gRPC", "Linux", "Git", "CI/CD"},
		Languages: []profile.Language{{Name: "German", Level: "Native"}, {Name: "English", Level: "C1"}},
		Statements: profile.Statements{Relatives: "none", PublicOffice: "none", Restrictions: "none", SideJobs: "none", Recording: "yes", Checks: "agree",
			WorkingTime: "full_time", Contract: "permanent", Clearance: "none", Military: "not_applicable"},
	}
	prefs := profile.Preferences{Titles: []string{"Senior Software Engineer", "Backend Engineer"}, Remote: true, TalentPool: true, Diversity: "decline"}
	work := []profile.WorkExperience{
		{Company: "Beispiel Software GmbH", Title: "Senior Software Engineer", Location: "Berlin", WorkplaceType: "hybrid", StartDate: "2022-03", IsCurrent: true,
			DescriptionBullets: []string{"Build payment services in Go on Kubernetes and AWS", "Lead a team of four engineers"}},
		{Company: "Muster IT AG", Title: "Software Engineer", Location: "Hamburg", WorkplaceType: "onsite", StartDate: "2018-10", EndDate: "2022-02",
			DescriptionBullets: []string{"Built web applications with TypeScript, React and PostgreSQL"}}}
	edu := []profile.EducationStation{
		{Institution: "Universität Beispielstadt", Degree: "Master", FieldOfStudy: "Computer Science", StartDate: "2016-10", EndDate: "2018-09", Grade: "1.7"},
		{Institution: "Hochschule Musterstadt", Degree: "Bachelor", FieldOfStudy: "Computer Science", StartDate: "2013-10", EndDate: "2016-09", Grade: "2.0"}}
	id := func(n byte) uuid.UUID { return uuid.UUID{15: n} }
	return applicant{Snapshot: profile.Snapshot{Profile: p, Preferences: prefs}, work: work, edu: edu,
		docs:  []profile.Document{{ID: id(1), Name: "cv.pdf", Kind: profile.KindCV}},
		texts: []profile.TextBlock{{ID: id(2), Name: "Cover letter", Language: "en", Body: "[COVER LETTER TEXT EN]"}, {ID: id(3), Name: "Anschreiben", Language: "de", Body: "[ANSCHREIBEN TEXT DE]"}}}
}

// setUp is the invented applicant after the setup: they confirmed that the CV is complete, took the drafts of the texts
// as they were, said how they use AI tools and how long they have worked with the skills their CV does not date, and
// ticked what else they have done from a list of common practices.
func setUp() applicant {
	a := invented()
	a.work[0].DescriptionBullets = append(a.work[0].DescriptionBullets, "Reduced failed settlement runs by 90 percent by replacing nightly cron jobs with a queue")
	a.Profile.Skills = append(a.Profile.Skills, "SQL", "REST APIs", "Scrum", "Automated tests", "Code reviews", "GitHub Copilot", "Claude Code")
	a.Profile.SkillYears = map[string]int{"Python": 4, "Docker": 6, "Terraform": 3, "Linux": 8}
	a.Profile.Work.AIUse, a.Profile.Work.OperatingSystem = "daily", "linux"
	a.Profile.Settled, a.Profile.Statements.InterviewRules, a.Profile.Statements.Ties = true, "agree", "none"
	a.docs = append(a.docs, profile.Document{ID: uuid.UUID{15: 4}, Name: "arbeitszeugnis.pdf", Kind: profile.KindCertificate, Language: "de"},
		profile.Document{ID: uuid.UUID{15: 5}, Name: "masterzeugnis.pdf", Kind: profile.KindCertificate, Language: "de"})
	for _, lang := range []string{"en", "de"} {
		a.Profile.Stories = append(a.Profile.Stories, profile.DraftStories(a.Profile, a.Preferences.Titles, a.work, a.edu, lang)...)
	}
	return a
}

// today is the fixed day of the measurement.
var today = time.Date(2026, 12, 24, 12, 0, 0, 0, time.UTC)

// testSolvers are the solvers of a server without a language model on a fixed day, so that "when can you start" does not
// change its answer with the calendar.
func testSolvers() []answers.Solver {
	out := answerSolvers(nil, nil)
	for i, s := range out {
		if _, ok := s.(answers.Derived); ok {
			out[i] = answers.Derived{Now: func() time.Time { return today }}
		}
	}
	return out
}

// fill fills a form as the server does ahead of an application.
func (a applicant) fill(t *testing.T, form corpusForm, solvers []answers.Solver) filledForm {
	t.Helper()
	job := application.Job{Title: form.Title, Location: form.Location, Company: form.Company}
	run := a.run(job, "", uuid.Nil, today)
	run.Language = form.Language
	k := a.knowledge(job, application.Settings{Mandate: &today}, "", nil)
	out, err := fillForm(t.Context(), planner.FromRun(run), k, solvers, form.fields())
	if err != nil {
		t.Fatal(err)
	}
	return out
}

// readForms reads the forms of the repository, or the ones FORMS_CORPUS names.
func readForms(t *testing.T) []corpusForm {
	t.Helper()
	f, err := os.Open(cmp.Or(os.Getenv("FORMS_CORPUS"), filepath.Join("..", "..", "testdata", "forms", "corpus.jsonl")))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = f.Close() }()
	var out []corpusForm
	lines := bufio.NewScanner(f)
	lines.Buffer(nil, 1<<20)
	for lines.Scan() {
		var form corpusForm
		if err := json.Unmarshal(lines.Bytes(), &form); err != nil {
			t.Fatal(err)
		}
		out = append(out, form)
	}
	if err := lines.Err(); err != nil {
		t.Fatal(err)
	}
	return out
}

// TestForms measures runner and server together: the runner's rules, then the server's answers for what they leave open,
// then the rules again with those answers, as in a run. Run it with -v for the numbers; FORMS_DUMP=file writes every
// answer with its verdict and every open question, FORMS_CORPUS=file reads other forms.
func TestForms(t *testing.T) {
	who, solvers := setUp(), testSolvers()
	var dump *json.Encoder
	if path := os.Getenv("FORMS_DUMP"); path != "" {
		w, err := os.Create(path)
		if err != nil {
			t.Fatal(err)
		}
		defer func() { _ = w.Close() }()
		dump = json.NewEncoder(w)
		dump.SetEscapeHTML(false)
	}
	tallies := map[string]*tally{}
	open, required := 0, 0
	verdicts, classes, methods, histogram, reasons := map[string]int{}, map[string]int{}, map[answers.Method]int{}, map[int]int{}, map[string]int{}
	for _, form := range readForms(t) {
		page := who.fill(t, form, solvers)
		values, qs := page.values, page.open
		for _, a := range page.found {
			methods[a.Method]++
		}
		wrong := false
		if why := page.fit.Misfit; why != "" {
			reasons[why]++
			switch form.Misfit {
			case why:
			case "":
				t.Logf("%s: nobody has judged that %q is the reason against it", form.ID, why)
			default:
				wrong = true
				t.Logf("%s: is left out for %q, judged %q", form.ID, why, form.Misfit)
			}
		}
		for i, x := range form.Fields {
			id := fmt.Sprintf("0-%d", i)
			basis := ""
			if a := page.found[id]; a != nil {
				basis = string(a.Method) + " " + a.Basis
			}
			if x.Required {
				required++
			}
			v, ok := values[id]
			text, verdict := cmp.Or(v.Text, strings.Join(v.Files, "; ")), "open"
			switch {
			case ok && x.Judged[text] != "":
				verdict = x.Judged[text]
			case ok && x.Want != "":
				verdict = "wrong"
				if _, same := executor.Match(x.Want, []string{text}); same {
					verdict = "right"
				}
			case ok:
				verdict = "unjudged"
			case !x.Required:
				continue
			default:
				classes[x.Class]++
			}
			verdicts[verdict]++
			if verdict == "wrong" {
				wrong = true
				t.Logf("%s: wrong answer %q to %q %q (%s, job in %s)", form.ID, text, x.Label, x.Options, cmp.Or(basis, v.Source), form.Location)
			}
			if dump != nil {
				picked := ""
				if n, _, ok := executor.MatchValue(v, x.Options); ok {
					picked = x.Options[n]
				}
				if err := dump.Encode(map[string]any{"form": form.ID, "field": i, "label": x.Label, "kind": x.Kind, "required": x.Required, "options": x.Options,
					"hint": x.Hint, "section": x.Section, "location": form.Location, "class": x.Class, "value": text, "picked": picked, "source": v.Source,
					"basis": basis, "verdict": verdict, "misfit": page.fit.Misfit}); err != nil {
					t.Fatal(err)
				}
			}
		}
		system, _, _ := strings.Cut(form.ID, "-")
		groups := []string{"all", system}
		if form.Home {
			groups = append(groups, "home")
		}
		if form.Part == 2 {
			groups = append(groups, "part 2")
		}
		for _, g := range groups {
			if tallies[g] == nil {
				tallies[g] = &tally{}
			}
			tallies[g].add(page.fit, wrong)
		}
		if page.fit.Misfit == "" {
			open += len(qs)
			histogram[min(len(qs), 7)]++
		}
	}
	for _, name := range slices.Sorted(maps.Keys(tallies)) {
		t.Logf("%-11s %v", name, tallies[name])
	}
	t.Logf("in fitting forms %d required questions open, per form (7: or more) %v; of %d in all forms open by class %v", open, histogram, required, classes)
	t.Logf("answers of the server %v; verdicts %v; misfits %v", methods, verdicts, reasons)
	if os.Getenv("FORMS_CORPUS") != "" {
		return // the bounds belong to the corpus of the repository
	}
	if all := tallies["all"]; all.ready < formsReady || all.waiting > formsWaiting || all.wrong > formsWrong {
		t.Errorf("%d forms ready, %d waiting, %d with something wrong; before %d, %d, %d", all.ready, all.waiting, all.wrong, formsReady, formsWaiting, formsWrong)
	}
}

// tally counts forms: a misfit is left out by the autopilot, a ready one filled in alone, a waiting one has a question
// for the user. Wrong are forms with a wrong answer or left out for no good reason.
type tally struct{ ready, waiting, misfit, wrong int }

func (c *tally) add(fit answers.Fit, wrong bool) {
	switch {
	case fit.Misfit != "":
		c.misfit++
	case len(fit.Open) == 0:
		c.ready++
	default:
		c.waiting++
	}
	if wrong {
		c.wrong++
	}
}

func (c *tally) String() string {
	fits, all := float64(max(c.ready+c.waiting, 1)), float64(c.ready+c.waiting+c.misfit)
	return fmt.Sprintf("%4d fit: %4d ready (%4.1f%%), %3d wait (%4.1f%%); %3d misfits; %2d with something wrong (%.1f%% of all)",
		c.ready+c.waiting, c.ready, 100*float64(c.ready)/fits, c.waiting, 100*float64(c.waiting)/fits, c.misfit, c.wrong, 100*float64(c.wrong)/all)
}

// TestWordings asks questions in the words of this project: what the rules make of a subject must not depend on how one
// form puts it. See testdata/forms/wordings.tsv.
func TestWordings(t *testing.T) {
	b, err := os.ReadFile(filepath.Join("..", "..", "testdata", "forms", "wordings.tsv"))
	if err != nil {
		t.Fatal(err)
	}
	solvers, who, n := testSolvers(), invented(), 0
	for line := range strings.Lines(string(b)) {
		c := strings.Split(strings.TrimRight(line, "\r\n"), "\t")
		if strings.HasPrefix(line, "#") || len(c) != 5 {
			continue
		}
		label, want := c[0], c[3]
		kind, language, _ := strings.Cut(c[4], "/")
		form := corpusForm{ID: "wording", Language: cmp.Or(language, "en"), Location: c[2], Company: "Widget Works"}
		form.Fields = append(form.Fields, corpusField{Label: label, Kind: kind, Required: true})
		if c[1] != "" {
			form.Fields[0].Options = strings.Split(c[1], "|")
		}
		got := ""
		if v, ok := who.fill(t, form, solvers).values["0-0"]; ok {
			got = v.Text
			if at, _, ok := executor.MatchValue(v, form.Fields[0].Options); ok && kind != "checkbox_group" {
				got = form.Fields[0].Options[at]
			}
		}
		n++
		if want == "-" && got != "" || want != "-" && got != want && (!strings.Contains(want, "*") || !wildcard(want, got)) {
			t.Errorf("%q %q in %s = %q, want %q", label, form.Fields[0].Options, c[2], got, want)
		}
	}
	if n < 1100 {
		t.Errorf("only %d questions read", n)
	}
}

// wildcard compares an answer with one that leaves out its start or its end.
func wildcard(want, got string) bool {
	start, end, _ := strings.Cut(want, "*")
	return got != "" && strings.HasPrefix(got, start) && strings.Contains(got, end)
}
