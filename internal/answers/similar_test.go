package answers

import (
	"context"
	"hash/fnv"
	"math"
	"testing"
)

// meaning is a small stand-in for the embedding model: words of one concept share a direction, function words count
// little. It knows closeness, not meaning, as the real one does: Java and JavaScript are neighbors.
type meaning struct{}

var concepts = map[string]string{"car": "vehicle", "auto": "vehicle", "vehicle": "vehicle", "own": "have", "possess": "have", "access": "have", "eigenes": "have", "habe": "have",
	"java": "java", "javascript": "java", "typescript": "java", "city": "city", "town": "city", "shifts": "shift", "schichten": "shift", "schichtarbeit": "shift", "shift": "shift",
	"work": "work", "arbeiten": "work", "certificate": "certificate", "certification": "certificate", "zertifikat": "certificate", "munich": "place", "berlin": "place",
	"notice": "notice", "salary": "pay", "pay": "pay", "compensation": "pay", "minimum": "limit", "maximum": "limit", "contract": "contract", "permanent": "contract"}

func (meaning) Embed(text string) ([]float32, error) {
	v := make([]float32, 64)
	for _, w := range vocabWords(text) {
		weight := float32(1)
		if stopRx.MatchString(w) {
			weight = 0.1
		}
		c := w
		if k, ok := concepts[w]; ok {
			c = k
		}
		h := fnv.New32a()
		_, _ = h.Write([]byte(c))
		v[h.Sum32()%64] += weight
	}
	var n float64
	for _, x := range v {
		n += float64(x) * float64(x)
	}
	for i := range v {
		v[i] /= float32(math.Sqrt(math.Max(n, 1e-9)))
	}
	return v, nil
}

func vocabWords(s string) []string {
	var out []string
	for i, w := 0, words(s); i < len(w); {
		j := i
		for j < len(w) && w[j] != ' ' {
			j++
		}
		out = append(out, w[i:j])
		i = j + 1
	}
	return out
}

func TestSimilar(t *testing.T) {
	yesNo := []string{"Yes", "No"}
	for _, c := range []struct {
		name, saved, answer string
		q                   Question
		model, words        string // the value with the model and without it
	}{
		{"other words", "Do you own a car?", "Yes", Question{Label: "Do you have access to a vehicle?", Input: "radio", Options: yesNo}, "Yes", ""},
		{"other order", "Do you have a forklift license, valid today?", "No", Question{Label: "Valid forklift license today: do you have it?", Input: "radio", Options: yesNo}, "No", "No"},
		{"other language", "Do you work shifts?", "No", Question{Label: "Arbeiten Sie in Schichten?", Input: "radio", Options: []string{"Ja", "Nein"}}, "Nein", ""},
		{"same words", "Do you have a CISSP certificate?", "Yes", Question{Label: "Do you have any CISSP certificate (required)?", Input: "radio", Options: yesNo}, "Yes", "Yes"},
		{"technology", "Do you have experience with Java?", "Yes", Question{Label: "Do you have experience with JavaScript?", Input: "radio", Options: yesNo}, "", ""},
		{"number", "Do you have 3 years of experience in sales?", "Yes", Question{Label: "Do you have 5 years of experience in sales?", Input: "radio", Options: yesNo}, "", ""},
		{"negation", "Can you work night shifts?", "Yes", Question{Label: "Can you not work night shifts?", Input: "radio", Options: yesNo}, "", ""},
		{"town", "Do you own a flat in Munich?", "Yes", Question{Label: "Do you own a flat in Berlin?", Input: "radio", Options: yesNo}, "", ""},
		{"country", "Do you own a house in Germany?", "No", Question{Label: "Do you own a house in France?", Input: "radio", Options: yesNo}, "", ""},
		{"company", "Do you use Fooly every day?", "Yes", Question{Label: "Do you use Barly every day?", Input: "radio", Options: yesNo}, "", ""},
		{"time", "What was your previous salary?", "60000", Question{Label: "What is your current salary?", Input: "text"}, "", ""},
		{"period", "What is your annual pay?", "60000", Question{Label: "What is your monthly pay?", Input: "text"}, "", ""},
		{"limit", "What is your minimum contract length?", "1 year", Question{Label: "What is your maximum contract length?", Input: "text"}, "", ""},
		{"way round", "Do you need a certificate?", "Yes", Question{Label: "Do you have a certificate?", Input: "radio", Options: yesNo}, "", ""},
		{"how many", "Do you have certificates?", "Yes", Question{Label: "How many certificates do you have?", Input: "text"}, "", ""},
		{"no such option", "Which shift do you prefer?", "Night", Question{Label: "Which shifts do you prefer?", Input: "radio", Options: []string{"Early", "Late"}}, "", ""},
		{"text in another language", "What do you do after work?", "I like to climb", Question{Label: "Was machst du nach der Arbeit?", Input: "text"}, "", ""},
		{"motivation", "Why do you want to work here?", "Because of the product", Question{Label: "Why would you want to work here?", Input: "textarea"}, "", ""},
		{"another job's permit", "Do you need a visa for the country of this job?", "No", Question{Label: "Do you need a visa for the country of the job?", Input: "radio", Options: yesNo}, "", ""},
		{"consent", "I agree to the privacy policy", "Yes", Question{Label: "I agree with the privacy policy", Input: "checkbox"}, "", ""},
		{"health", "Do you have a severe disability?", "No", Question{Label: "Do you have any severe disability?", Input: "radio", Options: yesNo}, "", ""},
	} {
		k := Knowledge{Saved: []Saved{{ID: "1", Question: c.saved, Answer: c.answer}}}
		for _, s := range []struct {
			solver Similar
			want   string
		}{{Similar{Model: meaning{}}, c.model}, {Similar{}, c.words}} {
			got, err := Solve(context.Background(), []Solver{s.solver}, k, []Question{c.q})
			if err != nil {
				t.Fatal(err)
			}
			if v := value(got[0]); v != s.want {
				t.Errorf("%s (model %v): %q, want %q", c.name, s.solver.Model != nil, v, s.want)
			}
			if got[0] != nil && (got[0].Basis != "saved:"+c.saved || got[0].Method != MethodBank) {
				t.Errorf("%s: %+v", c.name, got[0])
			}
		}
	}
}

// Two saved answers that disagree about what looks like one question leave it to the user.
func TestSimilarDisagreement(t *testing.T) {
	k := Knowledge{Saved: []Saved{{Question: "Do you own a car?", Answer: "Yes"}, {Question: "Do you possess a vehicle?", Answer: "No"}}}
	got, _ := Similar{Model: meaning{}}.Solve(context.Background(), k, []Question{{Label: "Do you have access to a car?", Input: "text"}})
	if got[0] != nil {
		t.Errorf("answered %q", got[0].Value)
	}
}

// An answer given for a job in one country says nothing about a job in another one, as long as the facts do.
func TestSameLeavesJobQuestionsToTheFacts(t *testing.T) {
	q := Question{Label: "Do you require visa sponsorship?", Input: "radio", Options: []string{"Yes", "No"}, Required: true}
	k := applicant()
	k.Saved = []Saved{{Question: q.Label, Answer: "No"}}
	solvers := []Solver{Same{}, Derived{}}
	for _, c := range []struct{ job, want, basis string }{
		{"Austin, TX, United States", "Yes", "fact:work.work_countries;job:location"},
		{"Moonbase", "No", "saved:Do you require visa sponsorship?"}, // no fact settles it: what the user said counts
	} {
		k.Job.Location = c.job
		got, _ := Solve(context.Background(), solvers, k, []Question{q})
		if value(got[0]) != c.want || got[0].Basis != c.basis {
			t.Errorf("%s: %+v, want %s from %s", c.job, got[0], c.want, c.basis)
		}
	}
}

func TestJobBound(t *testing.T) {
	for q, want := range map[string]bool{
		"Will you now or in the future require sponsorship?":            true,
		"Are you authorized to work in the country of this job?":        true,
		"Are you authorized to work in Germany?":                        false,
		"Are you authorized to work in your country of residence?":      false,
		"Have you worked for us before?":                                true,
		"Why do you want to join us?":                                   true,
		"Can you come to our office three days a week?":                 true,
		"Can you come to our Berlin office three days a week?":          false,
		"What is your notice period?":                                   false,
		"Warum möchtest du bei uns arbeiten?":                           true,
		"Hast du einen Führerschein?":                                   false,
		"How many years of experience do you have with Go in projects?": false,
	} {
		if got := JobBound(q); got != want {
			t.Errorf("JobBound(%q) = %v", q, got)
		}
	}
}
