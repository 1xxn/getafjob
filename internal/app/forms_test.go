package app

import (
	"bufio"
	"cmp"
	"context"
	"encoding/json"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/1xxn/getafjob/internal/answers"
	"github.com/1xxn/getafjob/internal/application"
	"github.com/1xxn/getafjob/internal/profile"
	"github.com/1xxn/getafjob/internal/runner/browser"
	"github.com/1xxn/getafjob/internal/runner/engine"
	"github.com/1xxn/getafjob/internal/runner/executor"
	"github.com/1xxn/getafjob/internal/runner/planner"
)

// What a complete profile with the mandate reaches on the real forms of testdata/forms without a language model and
// without saved answers. Better numbers may be written here, worse ones fail the test.
//
// The numbers flatter: the rules were written while reading these forms. Part 1, 438 forms, was read throughout. Part 2,
// 112 forms of other companies, was measured before anybody read it: 37 forms done (33.0 %), 226 questions open and 3
// answers wrong, when part 1 stood at 50.7 %. The rules were then widened with one half of it in view, which raised the
// unread half from 32.7 to 40.0 %; after that the second half was read as well. Expect a form nobody has seen to do about
// as well as that half did, not as well as the totals here. Measure new forms with FORMS_CORPUS before reading them.
const (
	formsDone  = 285 // forms the autopilot fills in alone
	formsOpen  = 769 // required questions left for the user
	formsWrong = 0   // answers judged wrong
)

type corpusForm struct {
	ID       string        `json:"id"`
	Language string        `json:"language"`
	Location string        `json:"location"`
	Company  string        `json:"company"`
	Home     bool          `json:"home"` // the job is in Germany, Austria or Switzerland, or remote and open to them
	Part     int           `json:"part"` // 2: added later, see formsDone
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

func (f corpusForm) page() *browser.State {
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
	return &browser.State{Frames: []*browser.Frame{{Fields: fields}}}
}

// persona is the invented applicant the forms are filled for.
type persona struct {
	p     profile.Profile
	prefs profile.Preferences
	work  []profile.WorkExperience
	edu   []profile.EducationStation
}

func invented() persona {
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
	prefs := profile.Preferences{Remote: true, TalentPool: true, Diversity: "decline"}
	work := []profile.WorkExperience{
		{Company: "Beispiel Software GmbH", Title: "Senior Software Engineer", Location: "Berlin", WorkplaceType: "hybrid", StartDate: "2022-03", IsCurrent: true,
			DescriptionBullets: []string{"Build payment services in Go on Kubernetes and AWS", "Lead a team of four engineers"}},
		{Company: "Muster IT AG", Title: "Software Engineer", Location: "Hamburg", WorkplaceType: "onsite", StartDate: "2018-10", EndDate: "2022-02",
			DescriptionBullets: []string{"Built web applications with TypeScript, React and PostgreSQL"}}}
	edu := []profile.EducationStation{
		{Institution: "Universität Beispielstadt", Degree: "Master", FieldOfStudy: "Computer Science", StartDate: "2016-10", EndDate: "2018-09", Grade: "1.7"},
		{Institution: "Hochschule Musterstadt", Degree: "Bachelor", FieldOfStudy: "Computer Science", StartDate: "2013-10", EndDate: "2016-09", Grade: "2.0"}}
	return persona{p: p, prefs: prefs, work: work, edu: edu}
}

// testSolvers are the solvers of a server without a language model on a fixed day, so that "when can you start" does not
// change its answer with the calendar.
func testSolvers() []answers.Solver {
	day := time.Date(2026, 12, 24, 12, 0, 0, 0, time.UTC)
	out := answerSolvers(nil, nil)
	for i, s := range out {
		if _, ok := s.(answers.Derived); ok {
			out[i] = answers.Derived{Now: func() time.Time { return day }}
		}
	}
	return out
}

// filled is a form after planner, server and planner again, as in a run.
type filled struct {
	values map[string]executor.Value // by field
	basis  map[string]string         // of the server's answers, by field
	found  []*answers.Answer
	open   []engine.Question
}

func (a persona) fill(t *testing.T, form corpusForm, solvers []answers.Solver) filled {
	t.Helper()
	const cv, letter = "00000000-0000-4000-8000-000000000001", "00000000-0000-4000-8000-000000000002"
	p, prefs, work, edu := a.p, a.prefs, a.work, a.edu
	job := application.Job{Location: form.Location, Company: form.Company}
	known := knowledgeOf(p, prefs, work, edu, job)
	known.Mandate = true
	pl := &planner.Planner{K: planner.Knowledge{CV: cv, Language: form.Language, Profile: facts(p, prefs),
		Texts:     []planner.Text{{ID: "1", Name: "Cover letter", Language: "en", Body: "[COVER LETTER TEXT EN]"}, {ID: "2", Name: "Anschreiben", Language: "de", Body: "[ANSCHREIBEN TEXT DE]"}},
		Documents: []planner.Document{{ID: cv, File: "cv.pdf", Kind: "cv"}, {ID: letter, File: "cover-letter.pdf", Kind: "cover_letter"}}}}
	pl.K.Profile["job.location"] = form.Location
	for _, w := range work {
		pl.K.WorkExperiences = append(pl.K.WorkExperiences, planner.WorkExperience{Company: w.Company, Title: w.Title, Location: w.Location,
			WorkplaceType: w.WorkplaceType, StartDate: w.StartDate, EndDate: w.EndDate, IsCurrent: w.IsCurrent, Description: strings.Join(w.DescriptionBullets, "\n• ")})
	}
	for _, e := range edu {
		pl.K.Educations = append(pl.K.Educations, planner.EducationStation{Institution: e.Institution, Degree: e.Degree, FieldOfStudy: e.FieldOfStudy,
			StartDate: e.StartDate, EndDate: e.EndDate, Grade: e.Grade})
	}
	page := form.page()
	_, qs, err := pl.Plan(t.Context(), page)
	if err != nil {
		t.Fatal(err)
	}
	found, err := answers.Solve(t.Context(), solvers, known, askedOf(qs))
	if err != nil {
		t.Fatal(err)
	}
	basis := map[string]string{}
	for i, a := range found {
		if a != nil {
			pl.Learn(qs[i], engine.Resolution{Index: i, ID: fmt.Sprint(i), Answer: a.Value})
			basis[qs[i].FieldID] = string(a.Method) + " " + a.Basis
		}
	}
	plan, qs, err := pl.Plan(context.Background(), page)
	if err != nil {
		t.Fatal(err)
	}
	values := map[string]executor.Value{}
	for _, v := range plan.Values {
		values[v.FieldID] = v
	}
	return filled{values: values, basis: basis, found: found, open: qs}
}

// TestForms measures runner and server together: the runner's rules, then the server's answers for what they leave open,
// then the rules again with those answers, as in a run. Run it with -v for the numbers; FORMS_DUMP=file writes every
// answer with its verdict and every open question, FORMS_CORPUS=file reads other forms.
func TestForms(t *testing.T) {
	who, solvers := invented(), testSolvers()
	corpus := cmp.Or(os.Getenv("FORMS_CORPUS"), filepath.Join("..", "..", "testdata", "forms", "corpus.jsonl"))
	f, err := os.Open(corpus)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = f.Close() }()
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
	forms, done, open, required, resolved := map[string]int{}, map[string]int{}, 0, 0, 0
	verdicts, classes, methods, histogram := map[string]int{}, map[string]int{}, map[answers.Method]int{}, map[int]int{}
	lines := bufio.NewScanner(f)
	lines.Buffer(nil, 1<<20)
	for lines.Scan() {
		var form corpusForm
		if err := json.Unmarshal(lines.Bytes(), &form); err != nil {
			t.Fatal(err)
		}
		page := who.fill(t, form, solvers)
		values, basis, qs := page.values, page.basis, page.open
		for _, a := range page.found {
			if a != nil {
				methods[a.Method]++
				resolved++
			}
		}
		for i, x := range form.Fields {
			if x.Required {
				required++
			}
			v, ok := values[fmt.Sprintf("0-%d", i)]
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
				t.Logf("%s: wrong answer %q to %q %q (%s, job in %s)", form.ID, text, x.Label, x.Options, cmp.Or(basis[fmt.Sprintf("0-%d", i)], v.Source), form.Location)
			}
			if dump != nil {
				picked := ""
				if n, _, ok := executor.MatchValue(v, x.Options); ok {
					picked = x.Options[n]
				}
				if err := dump.Encode(map[string]any{"form": form.ID, "field": i, "label": x.Label, "kind": x.Kind, "required": x.Required, "options": x.Options,
					"hint": x.Hint, "section": x.Section, "location": form.Location, "class": x.Class, "value": text, "picked": picked, "source": v.Source,
					"basis": basis[fmt.Sprintf("0-%d", i)], "verdict": verdict}); err != nil {
					t.Fatal(err)
				}
			}
		}
		system, _, _ := strings.Cut(form.ID, "-")
		forms[system]++
		forms["all"]++
		open += len(qs)
		histogram[min(len(qs), 7)]++
		if form.Home {
			forms["home"]++
			if len(qs) == 0 {
				done["home"]++
			}
		}
		if form.Part == 2 {
			forms["part 2"]++
			if len(qs) == 0 {
				done["part 2"]++
			}
		}
		if len(qs) == 0 {
			done[system]++
			done["all"]++
		}
	}
	if err := lines.Err(); err != nil {
		t.Fatal(err)
	}
	t.Logf("jobs in Germany, Austria, Switzerland or remote and open to them: %d of %d forms without a question = %.1f%%", done["home"], forms["home"], 100*float64(done["home"])/float64(forms["home"]))
	delete(forms, "home")
	for _, name := range slices.Sorted(maps.Keys(forms)) {
		t.Logf("%-11s %4d of %4d forms without a question = %5.1f%%", name, done[name], forms[name], 100*float64(done[name])/float64(forms[name]))
	}
	t.Logf("%d of %d required questions open = %.1f%%, by class %v, per form (7: or more) %v", open, required, 100*float64(open)/float64(required), classes, histogram)
	t.Logf("%d answers of the server: %v; verdicts %v", resolved, methods, verdicts)
	if os.Getenv("FORMS_CORPUS") != "" {
		return // the bounds belong to the corpus of the repository
	}
	if done["all"] < formsDone || open > formsOpen || verdicts["wrong"] > formsWrong {
		t.Errorf("%d forms done, %d questions open, %d answers wrong; before %d, %d, %d", done["all"], open, verdicts["wrong"], formsDone, formsOpen, formsWrong)
	}
}

func askedOf(qs []engine.Question) []answers.Question {
	out := make([]application.Question, len(qs))
	for i, q := range qs {
		out[i] = application.Question{Label: q.Label, Hint: q.Hint, Section: q.Section, Input: q.Input, Options: q.Options, Required: q.Required, MaxLength: q.MaxLength}
	}
	return deskQuestions(out)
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
