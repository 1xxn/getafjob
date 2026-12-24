package answers

import (
	"strings"
	"testing"
)

// allStated is the applicant with every statement given.
var allStated = []string{"statement.relatives=none", "statement.public_office=none", "statement.restrictions=none", "statement.side_jobs=none", "statement.recording=yes",
	"statement.checks=agree", "statement.working_time=full_time", "statement.contract=permanent", "statement.clearance=none", "statement.military=done"}

func TestStatements(t *testing.T) {
	const jn = "Ja|Nein"
	cases := []wording{
		{"Do you have any relatives employed by Example Corp?", yn, "No", nil},
		{"Are any of your family members currently working for one of our business partners?", yn, "No", nil},
		{"Please let us know if any of your family members are employed by Example Corp.", "I don't have a family member working there|I have a family member working there", "I don't have a family member working there", nil},
		{"Do you have relatives at our company? If yes, please specify.", "", "No", nil},
		{"Arbeiten Verwandte von dir bei der Example Corp?", jn, "Nein", nil},
		{"Beschäftigen wir Angehörige von Ihnen?", jn, "Nein", nil},
		{"Do you or a relative have a financial interest in one of our clients?", yn, "", nil},
		{"Do you know anyone, relatives or professional connections, who works at Example Corp?", yn, "", nil},
		{"Names of relatives who work for us", "", "", nil},
		{"Would your relatives move with you if you work in Berlin?", yn, "", nil}, // family, but another question

		{"Are you a current or former government official?", "No, I am not|Yes, I am a current one|Yes, I am a former one", "No, I am not", nil},
		{"Are you a close relative of a government official?", yn, "No", nil},
		{"Bekleidest du oder ein naher Angehöriger ein öffentliches Amt?", jn, "Nein", nil},
		{"Do you have experience with public administration projects?", yn, "", nil},

		{"Are you subject to a non-compete agreement?", yn, "No", nil},
		{"Do you have any agreements with a former employer that may restrict your work for us?", yn, "No", nil},
		{"Are you restricted by any non-compete agreement? If so, how long?", "", "No", nil},
		{"Unterliegst du einem nachvertraglichen Wettbewerbsverbot?", jn, "Nein", nil},
		{"Can you confirm that you are not bound by a non-compete agreement?", yn, "", nil}, // the other way round
		{"I agree to sign a non-compete agreement", yn, "", nil},

		{"Do you have any outside business activities you would continue?", yn, "No", nil},
		{"Hast du eine Nebenbeschäftigung?", jn, "Nein", nil},
		{"Suchst du eine Nebenbeschäftigung?", jn, "", nil},

		{"Do you consent to your interview being recorded?", yn, "Yes", nil},
		{"Do you consent to your interview being recorded?", yn, "No", []string{"statement.recording=no"}},
		{"Interview recording consent", "Yes, I consent to be recorded|Opt out of recording", "Yes, I consent to be recorded", nil},
		{"Interview recording consent", "Yes, I consent to be recorded|Opt out of recording", "Opt out of recording", []string{"statement.recording=no"}},
		{"Dürfen wir das Gespräch mit einem KI-Notetaker transkribieren?", jn, "Ja", nil},
		{"For a good interview experience we use a recording platform. May we record the interview?", yn, "Yes", nil},
		{"I acknowledge that I have no permission to record the interview.", yn, "", nil},
		{"May we use your interview recording for marketing?", yn, "", nil},
		{"Do you consent to a check of your interview recording for fraud signals?", yn, "", nil},

		{"Do you agree to a background check?", yn, "Yes", nil},
		{"Are you able to provide references and criminal record checks?", yn, "Yes", nil},
		{"Do you agree to a background check including drug tests?", yn, "", nil},
		{"Do you agree to a background check including your credit history?", yn, "", nil},
		{"Have you ever failed a background check?", yn, "", []string{"statement.checks="}},
		{"Have you been convicted of a crime that a background check would show?", yn, "", nil},

		{"Do you hold an active security clearance?", yn, "No", nil},
		{"What type of security clearance do you hold?", "", "None", nil},
		{"Security clearance", "I hold an active one|I have never held one, but believe I am eligible|I'm not sure", "", nil},
		{"Do you hold or are eligible to obtain a security clearance?", yn, "", nil},

		{"Have you completed your military service?", "Yes|No|Not applicable", "Yes", nil},
		{"Have you completed your military service?", "Yes|No|Not applicable", "Not applicable", []string{"statement.military=not_applicable"}},
		{"Have you completed your military service?", yn, "", []string{"statement.military=not_applicable"}},
		{"Hast du deinen Wehrdienst geleistet?", jn, "Ja", nil},

		{"What kind of employment do you prefer?", "Permanent employment|Freelance / contracting", "Permanent employment", nil},
		{"What kind of employment do you prefer?", "Permanent employment|Freelance / contracting", "Freelance / contracting", []string{"statement.contract=freelance"}},
		{"What kind of employment do you prefer?", "Permanent employment|Freelance / contracting", "", []string{"statement.contract=either"}},
		{"Are you looking for contract or perm roles?", "Permanent|Contract|Both", "Both", []string{"statement.contract=either"}},
		{"Are you open to a B2B contract?", yn, "No", nil},
		{"Are you open to a B2B contract?", yn, "Yes", []string{"statement.contract=either"}},
		{"Welche Anstellungsart suchst du?", "Minijob|Werkstudent|Festanstellung", "Festanstellung", nil},
		{"Do you have experience with contract negotiation or type of contract drafting?", yn, "", nil},

		{"Are you available full time?", yn, "Yes", nil},
		{"Are you available full time?", yn, "No", []string{"statement.working_time=part_time"}},
		{"Möchtest du in Teilzeit oder Vollzeit arbeiten?", "Teilzeit|Vollzeit", "Vollzeit", nil},
		{"Möchtest du in Teilzeit oder Vollzeit arbeiten?", "Teilzeit|Vollzeit", "", []string{"statement.working_time=either"}},
		{"Availability", "Full-Time|Part-Time|Internship", "Full-Time", nil},
		{"Wie viele Stunden pro Woche möchtest du arbeiten?", "", "40", nil},
		{"Wie viele Stunden pro Woche möchtest du arbeiten?", "", "", []string{"statement.working_time=part_time"}},
		{"Gewünschtes Arbeitspensum", "50%|80%|100%", "100%", nil},
		{"Are you able to work at least 20 hours per week?", yn, "Yes", nil},
		{"Are you available full time during US business hours?", yn, "", nil},
		{"Have you worked full time in sales?", yn, "", nil},
		{"Are you authorized to work full time in Germany?", yn, "Yes", nil}, // a work permit
	}
	for i := range cases {
		cases[i].changes = append(append([]string{}, allStated...), cases[i].changes...)
	}
	check(t, cases)
	// Silence is never an answer: without the statement nothing of the kind is said.
	for _, c := range cases {
		q := Question{Label: c.label, Input: "text", Required: true}
		if c.options != "" {
			q.Input, q.Options = "radio", strings.Split(c.options, "|")
		}
		if a := ask(applicant(), q); a != nil && !strings.Contains(c.label, "authorized") {
			t.Errorf("without a statement %q = %q (%s)", c.label, a.Value, a.Basis)
		}
	}
}

// Without the statement the question is the user's, not one for the language model.
func TestStatementsNeverReachTheModel(t *testing.T) {
	k := applicant()
	k.Assist = true
	for _, l := range []string{"Do you have relatives who work for us?", "May we record the interview?", "Do you agree to a background check?", "Do you have a side job?", "What kind of employment do you prefer?"} {
		if _, ok := forModel(k, 0, Question{Label: l, Input: "text", Required: true}); ok {
			t.Errorf("%q would go to the model", l)
		}
	}
}

func TestStatementBoxes(t *testing.T) {
	k := with(allStated...)
	for _, c := range []struct {
		q    Question
		want string
	}{
		{Question{Label: "The company reserves the right to run background checks.", Input: "checkbox", Options: []string{"Acknowledged"}, Required: true}, "Yes"},
		{Question{Label: "Exclusivity", Hint: "I confirm that I have no other professional commitments.", Input: "radio", Options: []string{"Confirm"}, Required: true}, "Confirm"},
		{Question{Label: "Employment exclusivity", Hint: "I confirm that I have no other professional commitments.", Input: "radio", Options: []string{"Confirm"}, Required: true}, "Confirm"},
		{Question{Label: "Employment exclusivity", Hint: "I will not take another job within a year.", Input: "radio", Options: []string{"Confirm"}, Required: true}, ""},
		{Question{Label: "What kind of employment do you want?", Input: "checkbox_group", Options: []string{"Permanent", "Freelance", "Internship"}}, "Permanent"},
	} {
		if v := value(ask(k, c.q)); v != c.want {
			t.Errorf("%q = %q, want %q", c.q.Label, v, c.want)
		}
	}
	if v := value(ask(with("statement.recording=no"), Question{Label: "I agree that the interview is recorded.", Input: "checkbox", Required: true})); v != "" {
		t.Errorf("a refused recording was accepted: %q", v)
	}
	if v := value(ask(with("statement.contract=either"), Question{Label: "What kind of employment do you want?", Input: "checkbox_group", Options: []string{"Permanent", "Freelance", "Internship"}})); v != "Permanent; Freelance" {
		t.Errorf("either = %q", v)
	}
}
