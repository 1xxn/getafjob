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

	"github.com/1xxn/getafjob/internal/answers"
	"github.com/1xxn/getafjob/internal/application"
	"github.com/1xxn/getafjob/internal/profile"
	"github.com/1xxn/getafjob/internal/runner/browser"
	"github.com/1xxn/getafjob/internal/runner/engine"
	"github.com/1xxn/getafjob/internal/runner/executor"
	"github.com/1xxn/getafjob/internal/runner/planner"
)

// What a complete profile with the mandate reaches on the 438 real forms of testdata/forms without a language model and
// without saved answers. Better numbers may be written here, worse ones fail the test.
const (
	formsDone  = 222 // forms the autopilot fills in alone
	formsOpen  = 636 // required questions left for the user
	formsWrong = 0   // answers judged wrong
)

type corpusForm struct {
	ID       string `json:"id"`
	Language string `json:"language"`
	Location string `json:"location"`
	Company  string `json:"company"`
	Home     bool   `json:"home"` // the job is in Germany, Austria or Switzerland, or remote and open to them
	Fields   []struct {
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
	} `json:"fields"`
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

// TestForms measures runner and server together: the runner's rules, then the server's answers for what they leave open,
// then the rules again with those answers, as in a run. Run it with -v for the numbers; FORMS_DUMP=file writes every
// answer with its verdict and every open question, FORMS_CORPUS=file reads other forms.
func TestForms(t *testing.T) {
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
	const cv, letter = "00000000-0000-4000-8000-000000000001", "00000000-0000-4000-8000-000000000002"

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
		found, err := answers.Solve(t.Context(), answerSolvers(nil, nil), known, askedOf(qs))
		if err != nil {
			t.Fatal(err)
		}
		basis := map[string]string{}
		for i, a := range found {
			if a != nil {
				pl.Learn(qs[i], engine.Resolution{Index: i, ID: fmt.Sprint(i), Answer: a.Value})
				basis[qs[i].FieldID] = string(a.Method) + " " + a.Basis
				methods[a.Method]++
				resolved++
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
				if err := dump.Encode(map[string]any{"form": form.ID, "field": i, "label": x.Label, "kind": x.Kind, "required": x.Required, "options": x.Options,
					"hint": x.Hint, "section": x.Section, "location": form.Location, "class": x.Class, "value": text, "source": v.Source,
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
