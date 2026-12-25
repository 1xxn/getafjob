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
		{box("I agree that my data is kept in the talent pool for future opportunities"), ConsentLater},
		{box("Ich willige ein, dass meine Daten für weitere Stellen gespeichert werden"), ConsentLater},
		{box("Example Corp has my consent to retain my data to consider me for employment and for up to 2 years thereafter."), ConsentLater},
		{Question{Label: "Please email me about future job openings", Input: "radio", Options: []string{"Yes", "No"}}, ConsentLater},
		{Question{Label: "I would like to hear about other job opportunities via SMS.", Input: "radio", Options: []string{"Yes", "No"}}, ConsentBeyond},
		{box("Keep my data in the talent pool and send me your newsletter"), ConsentBeyond},
		{box("En envoyant ma candidature, je déclare avoir lu la Politique de confidentialité."), ConsentPrivacy},
		{box("När jag skickar in ansökan godkänner jag Integritetspolicy."), ConsentPrivacy},
		{box("Ved å sende inn søknaden bekrefter jeg å ha lest Retningslinjer for personvern."), ConsentPrivacy},
		{box("Jeg har læst Privatlivspolitik og bekræfter det."), ConsentPrivacy},
		{box("Olen lukenut ja ymmärtänyt: Tietosuojakäytäntö."), ConsentPrivacy},
		{box("Ik ga akkoord met de opslag van mijn persoonsgegevens."), ConsentPrivacy},
		{box("He leído y acepto la política de privacidad."), ConsentPrivacy},
		{box("Declaro que li a política de privacidade."), ConsentPrivacy},
		{box("Ho letto e accetto l'informativa sulla privacy."), ConsentPrivacy},
		{box("Acepto que usen mis datos personales para marketing."), ConsentBeyond},
		{box("Ja, ik ga akkoord met de Algemene Voorwaarden."), ConsentTerms},
		{Question{Label: "Ich habe die Datenschutzhinweise gelesen und akzeptiere sie.", Input: "text"}, ConsentPrivacy},
		{Question{Label: "I have worked with privacy policies and accept challenges. How?", Input: "textarea"}, ConsentNone},
		{Question{Label: "We use AI tools to help sort applications. People decide.", Input: "radio", Options: []string{"Acknowledged"}}, ConsentNotice},
		{Question{Label: "I understand that Example Corp may use AI tools in the interview process.", Input: "radio", Options: []string{"Yes"}}, ConsentNotice},
		{Question{Label: "You may have to show proof of your right to work later.", Input: "checkbox", Options: []string{"Acknowledged"}}, ConsentNotice},
		{box("I acknowledge the following disclaimer: These questions are intended to check export rules and to inform about visa and relocation."), ConsentNotice},
		{box("I acknowledge the following disclaimer: These questions are intended to check export rules, and I agree to be bound by them."), ConsentNone},
		{Question{Label: "Our AI policy for candidates", Hint: "You must not use AI tools in interviews.", Input: "checkbox", Options: []string{"Acknowledged"}}, ConsentRules},
		{Question{Label: "I agree to the AI policy: everything I submit before the interviews is my own work.", Input: "checkbox"}, ConsentNone},
		{Question{Label: "I consent to the use of AI for evaluating my candidacy.", Input: "radio", Options: []string{"Yes", "No"}}, ConsentNone},
		{Question{Label: "Next steps", Input: "checkbox", Options: []string{"I understand that mails follow and I have marked the sender as safe."}}, ConsentNone},
		{Question{Label: "The salary for this role is 40,000.", Input: "radio", Options: []string{"Acknowledged"}}, ConsentNone},
		{box("I agree to the nondisclosure agreement and the privacy policy"), ConsentBeyond},
		{box("I have read the arbitration agreement and certify that my answers are true"), ConsentBeyond},
		{box("I consent to a background check and the processing of my personal data"), ConsentBeyond},
		{box("I agree to receive marketing messages under the privacy policy"), ConsentBeyond},
		{box("I am willing to relocate"), ConsentNone},
		{box("I have a car"), ConsentNone},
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

// Keeping the data for later jobs is the user's own choice, on top of the mandate.
func TestMandateLaterJobs(t *testing.T) {
	qs := []Question{
		{Label: "Data Consent", Hint: "May we keep your data to consider you for future roles?", Input: "radio", Options: []string{"I agree", "No, I do not agree"}, Required: true},
		{Label: "Data Consent", Hint: "May we keep your data to consider you for future roles?", Input: "radio", Options: []string{"I agree", "No, I do not agree"}},
	}
	for pool, want := range map[string]string{"true": "I agree", "false": "", "": ""} {
		got, err := Solve(context.Background(), []Solver{Mandate{}}, Knowledge{Mandate: true, Facts: map[string]string{"preferences.talent_pool": pool}}, qs)
		if err != nil {
			t.Fatal(err)
		}
		if v := value(got[0]); v != want {
			t.Errorf("talent pool %q: %q, want %q", pool, v, want)
		}
		if got[1] != nil {
			t.Errorf("an optional consent was given: %q", got[1].Value)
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
