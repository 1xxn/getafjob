package answers

import (
	"context"
	"encoding/json"
	"os"
	"testing"
	"time"
)

// The corpus holds the questions of several hundred real application forms. It is not part of the repository: name
// it with GETAFJOB_FORM_CORPUS (JSON) to see how many questions the solvers answer without the language model.
// GETAFJOB_FORM_ANSWERS names a file for every question with its answer, to judge them by hand.
func TestCorpus(t *testing.T) {
	path := os.Getenv("GETAFJOB_FORM_CORPUS")
	if path == "" {
		t.Skip("GETAFJOB_FORM_CORPUS not set")
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	var forms []struct {
		ATS      string `json:"ats"`
		Company  string `json:"company"`
		Title    string `json:"job_title"`
		Location string `json:"location"`
		Language string `json:"language"`
		Fields   []struct {
			Label       string   `json:"label"`
			Required    bool     `json:"required"`
			Kind        string   `json:"kind"`
			Options     []string `json:"options"`
			Description string   `json:"description"`
			Section     string   `json:"section"`
		} `json:"fields"`
	}
	if err := json.Unmarshal(raw, &forms); err != nil {
		t.Fatal(err)
	}
	type row struct {
		Person   string   `json:"person"`
		Form     int      `json:"form"`
		Company  string   `json:"company"`
		Location string   `json:"location"`
		Label    string   `json:"label"`
		Kind     string   `json:"kind"`
		Required bool     `json:"required"`
		Options  []string `json:"options,omitempty"`
		Value    string   `json:"value,omitempty"`
		Method   Method   `json:"method,omitempty"`
		Basis    string   `json:"basis,omitempty"`
	}
	var rows []row
	d := Derived{Now: func() time.Time { return today }}
	_, _ = d.Solve(context.Background(), applicant(), []Question{{Label: "Where do you live?"}}) // loads the places
	for _, person := range []struct {
		name string
		k    func() Knowledge
	}{{"applicant", applicant}, {"newcomer", newcomer}} {
		var all, answered, required, settled, complete int
		var slowest time.Duration
		for n, f := range forms {
			k := person.k()
			k.Job = Job{Company: f.Company, Title: f.Title, Location: f.Location, Source: f.ATS + ":" + f.Company, Language: f.Language}
			var qs []Question
			for _, x := range f.Fields {
				if x.Kind != "file" {
					qs = append(qs, Question{Label: x.Label, Hint: x.Description, Section: x.Section, Input: x.Kind, Options: x.Options, Required: x.Required})
				}
			}
			start := time.Now()
			got, err := Solve(context.Background(), []Solver{Mandate{}, Same{}, d, Similar{}}, k, qs)
			if err != nil {
				t.Fatal(err)
			}
			slowest = max(slowest, time.Since(start))
			open := 0
			for i, a := range got {
				r := row{Person: person.name, Form: n, Company: f.Company, Location: f.Location, Label: qs[i].Label, Kind: qs[i].Input, Required: qs[i].Required, Options: qs[i].Options}
				all++
				if a != nil {
					r.Value, r.Method, r.Basis = a.Value, a.Method, a.Basis
					answered++
				}
				if qs[i].Required {
					required++
					if a != nil {
						settled++
					} else {
						open++
					}
				}
				rows = append(rows, r)
			}
			if open == 0 {
				complete++
			}
		}
		t.Logf("%s: %d forms, %d of %d questions answered (%.1f %%), %d of %d required ones (%.1f %%), %d forms without an open required question (%.1f %%), slowest page %s",
			person.name, len(forms), answered, all, 100*float64(answered)/float64(all), settled, required, 100*float64(settled)/float64(required),
			complete, 100*float64(complete)/float64(len(forms)), slowest.Round(time.Millisecond))
		if settled*2 < required {
			t.Errorf("%s: less than half of the required questions answered", person.name)
		}
	}
	if out := os.Getenv("GETAFJOB_FORM_ANSWERS"); out != "" {
		f, err := os.Create(out)
		if err != nil {
			t.Fatal(err)
		}
		defer f.Close()
		enc := json.NewEncoder(f)
		enc.SetEscapeHTML(false)
		for _, r := range rows {
			if err := enc.Encode(r); err != nil {
				t.Fatal(err)
			}
		}
	}
}
