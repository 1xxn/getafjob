package planner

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

	"github.com/1xxn/getafjob/internal/runner/browser"
	"github.com/1xxn/getafjob/internal/runner/executor"
)

// testdata/forms/corpus.jsonl holds the questions of 550 public application forms, one form per line, without the posting.
// The last 112 ("part" 2) were measured before anybody had read them; internal/app/forms_test.go says how that went and
// why the totals are better than what a new form can expect. "judged" are verdicts about answers for the invented applicant below, by value; "want" is
// the answer where only one is right. "class" says what an open question needs: a fact, a consent, a choice between
// options that mean a fact, a text, or the person.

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

type corpusForm struct {
	ID       string        `json:"id"`
	Language string        `json:"language"`
	Location string        `json:"location"`
	Fields   []corpusField `json:"fields"`
}

// What the planner reaches on the corpus by itself, before the server and the user are asked. Better numbers may be
// written here, worse ones fail the test.
var reached = map[string]int{ // forms without an open question
	"ashby": 24, "greenhouse": 16, "lever": 19, "personio": 39, "recruitee": 14, "teamtailor": 3, "workable": 5,
}

const (
	reachedOpen    = 1583 // required questions left open
	reachedWrong   = 0    // answers judged wrong
	reachedPartial = 8    // answers that are true but say less than the field asks
)

func corpus(t testing.TB) []corpusForm {
	t.Helper()
	f, err := os.Open(filepath.Join("..", "..", "..", "testdata", "forms", "corpus.jsonl"))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = f.Close() }()
	var forms []corpusForm
	s := bufio.NewScanner(f)
	s.Buffer(nil, 1<<20)
	for s.Scan() {
		var x corpusForm
		if err := json.Unmarshal(s.Bytes(), &x); err != nil {
			t.Fatal(err)
		}
		forms = append(forms, x)
	}
	if err := s.Err(); err != nil {
		t.Fatal(err)
	}
	return forms
}

// applicant is an EU citizen living in Berlin with a complete profile.
func applicant(f corpusForm) Knowledge {
	const cv, letter = "00000000-0000-4000-8000-000000000001", "00000000-0000-4000-8000-000000000002"
	return Knowledge{
		CV: cv, Language: f.Language,
		Profile: map[string]string{
			"personal.first_name": "Max", "personal.last_name": "Mustermann", "personal.full_name": "Max Mustermann",
			"personal.email": "max.mustermann@example.org", "personal.phone": "+49 30 1234567", "personal.city": "Berlin",
			"personal.country": "Germany", "personal.street": "Beispielstr. 12", "personal.postal_code": "10115",
			"personal.linkedin": "https://www.linkedin.com/in/max-mustermann", "personal.github": "https://github.com/maxmustermann",
			"personal.website": "https://example.org", "personal.pronouns": "he/him", "personal.salutation": "mr",
			"personal.birth_date": "1990-05-17", "personal.nationality": "German",
			"work.current_title": "Senior Software Engineer", "work.current_employer": "Beispiel Software GmbH", "work.years_total": "8",
			"work.years_relevant": "6", "work.notice_period": "3 months", "work.earliest_start": "2027-04-01",
			"work.salary_expectation": "75000", "work.work_countries": "EU", "work.work_authorized_eu": "true",
			"work.needs_sponsorship": "false", "work.willing_to_relocate": "true", "work.drivers_license": "B",
			"work.workplace_preferred": "remote", "work.heard_from": "LinkedIn", "work.office_days": "3", "work.travel": "25",
			"preferences.talent_pool": "true", "preferences.diversity": "decline", "job.location": f.Location,
		},
		Texts: []Text{{ID: "1", Name: "Cover letter", Language: "en", Body: "[COVER LETTER TEXT EN]"},
			{ID: "2", Name: "Anschreiben", Language: "de", Body: "[ANSCHREIBEN TEXT DE]"}},
		Documents: []Document{{ID: cv, File: "cv.pdf", Kind: "cv"}, {ID: letter, File: "cover-letter.pdf", Kind: "cover_letter"}},
		WorkExperiences: []WorkExperience{
			{Company: "Beispiel Software GmbH", Title: "Senior Software Engineer", Location: "Berlin", WorkplaceType: "hybrid", StartDate: "2022-03",
				IsCurrent: true, Description: "[JOB DESCRIPTION 1]"},
			{Company: "Muster IT AG", Title: "Software Engineer", Location: "Hamburg", WorkplaceType: "onsite", StartDate: "2018-10", EndDate: "2022-02",
				Description: "[JOB DESCRIPTION 2]"}},
		Educations: []EducationStation{
			{Institution: "Universität Beispielstadt", Degree: "Master", FieldOfStudy: "Computer Science", StartDate: "2016-10", EndDate: "2018-09", Grade: "1.7"},
			{Institution: "Hochschule Musterstadt", Degree: "Bachelor", FieldOfStudy: "Computer Science", StartDate: "2013-10", EndDate: "2016-09", Grade: "2.0"}},
	}
}

// page returns the form as the extraction shows it once the runner has opened the lists.
func (f corpusForm) page() *browser.State {
	fields := make([]browser.Field, len(f.Fields))
	for i, x := range f.Fields {
		b := browser.Field{ID: fmt.Sprintf("0-%d", i), Kind: x.Kind, Label: x.Label, Required: x.Required, Hint: x.Hint, Section: x.Section,
			Name: x.Name, HTMLID: x.HTMLID}
		if x.Number {
			b.InputType = "number"
		}
		for _, o := range x.Options {
			b.Options = append(b.Options, browser.Option{Label: o, Value: o})
		}
		fields[i] = b
	}
	return &browser.State{Frames: []*browser.Frame{{Fields: fields}}}
}

// verdict judges an answer: right, partial, unclear, wrong, or unjudged for one nobody has looked at.
func (x corpusField) verdict(v executor.Value) string {
	text := cmp.Or(v.Text, strings.Join(v.Files, "; "))
	if j := x.Judged[text]; j != "" {
		return j
	}
	if x.Want == "" {
		return "unjudged"
	}
	if _, ok := executor.Match(x.Want, []string{text}); ok {
		return "right"
	}
	return "wrong"
}

type tally struct{ forms, done, required, open, wrong int }

// TestFormCorpus measures the planner on real questions. Run it with -v for the numbers. With FORMS_DUMP=file it writes
// every answer with its verdict and every open question, to judge the answers of a changed rule ("unjudged") and put the
// verdict into the corpus.
func TestFormCorpus(t *testing.T) {
	var dump *json.Encoder
	if path := os.Getenv("FORMS_DUMP"); path != "" {
		f, err := os.Create(path)
		if err != nil {
			t.Fatal(err)
		}
		defer func() { _ = f.Close() }()
		dump = json.NewEncoder(f)
		dump.SetEscapeHTML(false)
	}
	systems, verdicts, classes, histogram := map[string]*tally{}, map[string]int{}, map[string]int{}, map[int]int{}
	all := &tally{}
	for _, form := range corpus(t) {
		system, _, _ := strings.Cut(form.ID, "-")
		if systems[system] == nil {
			systems[system] = &tally{}
		}
		plan, qs, err := (&Planner{K: applicant(form)}).Plan(context.Background(), form.page())
		if err != nil {
			t.Fatal(err)
		}
		values := map[string]executor.Value{}
		for _, v := range plan.Values {
			values[v.FieldID] = v
		}
		required, wrong := 0, 0
		for i, x := range form.Fields {
			if x.Required {
				required++
			}
			v, ok := values[fmt.Sprintf("0-%d", i)]
			verdict := "open"
			switch {
			case ok:
				verdict = x.verdict(v)
				verdicts[verdict]++
				if verdict == "wrong" || verdict == "unjudged" {
					wrong++
					t.Errorf("%s: %s answer %q to %q %q (%s, job in %s)", form.ID, verdict, cmp.Or(v.Text, strings.Join(v.Files, ";")), x.Label, x.Options, v.Source, form.Location)
				}
			case x.Required:
				classes[x.Class]++
			default:
				continue
			}
			if dump != nil {
				if err := dump.Encode(map[string]any{"form": form.ID, "field": i, "label": x.Label, "kind": x.Kind, "options": x.Options, "hint": x.Hint,
					"location": form.Location, "class": x.Class, "value": cmp.Or(v.Text, strings.Join(v.Files, "; ")), "source": v.Source, "verdict": verdict}); err != nil {
					t.Fatal(err)
				}
			}
		}
		histogram[min(len(qs), 7)]++
		for _, s := range []*tally{all, systems[system]} {
			s.forms++
			s.required += required
			s.open += len(qs)
			s.wrong += wrong
			if len(qs) == 0 && wrong == 0 {
				s.done++
			}
		}
	}
	t.Logf("%-11s %5s %18s %9s %6s %6s", "system", "forms", "no question", "required", "open", "wrong")
	for _, name := range append(slices.Sorted(maps.Keys(systems)), "all") {
		s := systems[name]
		if name == "all" {
			s = all
		}
		t.Logf("%-11s %5d %8d = %5.1f%% %9d %6d %6d", name, s.forms, s.done, 100*float64(s.done)/float64(s.forms), s.required, s.open, s.wrong)
		if name != "all" && s.done < reached[name] {
			t.Errorf("%s: %d forms without an open question, %d before", name, s.done, reached[name])
		}
	}
	t.Logf("open questions per form (7: or more): %v", histogram)
	t.Logf("open questions by class: %v", classes)
	t.Logf("answers: %v", verdicts)
	if all.open > reachedOpen {
		t.Errorf("%d questions open, %d before", all.open, reachedOpen)
	}
	if verdicts["wrong"] > reachedWrong || verdicts["partial"] > reachedPartial {
		t.Errorf("answers %v, wrong before: %d, partial: %d", verdicts, reachedWrong, reachedPartial)
	}
}
