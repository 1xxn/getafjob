package answers

import (
	"context"
	"testing"
)

func TestClassifyConsent(t *testing.T) {
	box := func(label string) Question { return Question{Label: label, Input: "checkbox", Required: true} }
	for _, c := range []struct {
		q    Question
		want Consent
	}{
		{box("I agree to the processing of my personal data"), ConsentPrivacy},
		{box("Ich habe die Datenschutzerklärung gelesen und stimme der Verarbeitung meiner Daten zu."), ConsentPrivacy},
		{box("By submitting this application I acknowledge the Privacy Notice"), ConsentPrivacy},
		{box("I accept the terms and conditions"), ConsentTerms},
		{box("Ich akzeptiere die Nutzungsbedingungen"), ConsentTerms},
		{box("I certify that the information I have provided is true and complete"), ConsentTruth},
		{box("Hiermit bestätige ich die Richtigkeit meiner Angaben"), ConsentTruth},
		{box("I agree that my data is kept in the talent pool for future opportunities"), ConsentBeyond},
		{box("Ich willige ein, dass meine Daten für weitere Stellen gespeichert werden"), ConsentBeyond},
		{box("I consent to a background check and the processing of my personal data"), ConsentBeyond},
		{box("I agree to receive marketing messages under the privacy policy"), ConsentBeyond},
		{box("I am willing to relocate"), ConsentNone},
		{box("I have a driving licence"), ConsentNone},
		{Question{Label: "Tell us about data protection projects you worked on", Input: "textarea", Required: true}, ConsentNone},
		{Question{Label: "Data privacy", Input: "radio", Options: []string{"I agree", "I do not agree"}}, ConsentPrivacy},
		{Question{Label: "Which privacy tools have you used?", Input: "select", Options: []string{"OneTrust", "TrustArc", "Osano", "Other", "None"}}, ConsentNone},
	} {
		if got := ClassifyConsent(c.q); got != c.want {
			t.Errorf("%q = %q, want %q", c.q.Label, got, c.want)
		}
	}
}

func TestMandate(t *testing.T) {
	qs := []Question{
		{Label: "I agree to the privacy policy", Input: "checkbox", Required: true},
		{Label: "I agree to the privacy policy", Input: "checkbox"}, // optional: stays empty
		{Label: "Data privacy", Input: "radio", Options: []string{"I do not agree", "I agree"}, Required: true},
		{Label: "Datenschutz", Input: "select", Options: []string{"Bitte wählen", "Ja, ich stimme zu", "Nein"}, Required: true},
		{Label: "Join our talent community and accept the privacy policy", Input: "checkbox", Required: true},
		{Label: "Years of experience", Input: "text", Required: true},
	}
	want := []string{"Yes", "", "I agree", "Ja, ich stimme zu", "", ""}
	for _, mandate := range []bool{true, false} {
		got, err := Solve(context.Background(), []Solver{Mandate{}}, Knowledge{Mandate: mandate}, qs)
		if err != nil {
			t.Fatal(err)
		}
		for i, a := range got {
			w := want[i]
			if !mandate {
				w = "" // without the mandate every consent is the user's
			}
			if v := value(a); v != w {
				t.Errorf("mandate %v, %q: %q, want %q", mandate, qs[i].Label, v, w)
			}
		}
	}
}

func value(a *Answer) string {
	if a == nil {
		return ""
	}
	return a.Value
}

type fixed string

func (f fixed) Solve(_ context.Context, _ Knowledge, qs []Question) ([]*Answer, error) {
	out := make([]*Answer, len(qs))
	for i := range qs {
		out[i] = &Answer{Value: string(f), Method: MethodAI}
	}
	return out, nil
}

// A solver's answer counts only when the form can take it, and a later solver sees only what is left.
func TestSolveKeepsOnlyFittingAnswers(t *testing.T) {
	qs := []Question{
		{Label: "Level", Input: "select", Options: []string{"Junior", "Senior"}},
		{Label: "Why?", Input: "textarea"},
		{Label: "Code", Input: "text", MaxLength: 3},
		{Label: "Languages", Input: "checkbox_group", Options: []string{"Go", "Java"}},
	}
	got, _ := Solve(context.Background(), []Solver{fixed("Principal"), fixed("Senior"), fixed("Go; Java")}, Knowledge{}, qs)
	for i, want := range []string{"Senior", "Principal", "", "Go; Java"} {
		if v := value(got[i]); v != want {
			t.Errorf("%s = %q, want %q", qs[i].Label, v, want)
		}
	}
}
