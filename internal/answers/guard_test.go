package answers

import "testing"

// withStatements is the applicant who confirmed that their profile is complete.
func withStatements() Knowledge {
	k := applicant()
	k.Settled = true
	k.Facts["work.ai_use"] = "daily"
	for _, s := range []string{"ties", "relatives", "clearance"} {
		k.Facts["statement."+s] = "none"
	}
	return k
}

// Each of these once got a wrong answer on a form nobody had read. They stay open now, whatever rule takes them.
func TestStandsNot(t *testing.T) {
	yesNo := []string{"Yes", "No"}
	for _, q := range []Question{
		{Label: "Would you agree to a drug screening?", Options: yesNo, Input: "radio"},
		{Label: "What is your Social Security Number?", Hint: "This is a secure site", Input: "text"},
		{Label: "How many years of Go do you have, and which frameworks have you used?", Input: "text"},
		{Label: "Desired pay and location", Input: "text", MaxLength: 5},
		{Label: "Have you worked at a startup before?", Options: yesNo, Input: "radio"},
		{Label: "Do you have experience working for a consulting organization?", Options: yesNo, Input: "radio"},
		{Label: "Strong problem-solving skills with a proactive approach to challenges.", Options: yesNo, Input: "radio"},
		{Label: "Do you have a close relationship (such as marriage) with any current member of our staff?", Options: []string{"Sometimes", "Often"}, Input: "radio"},
		{Label: "How many years of full-time, post-graduation work experience do you have?", Options: []string{"0-1", "1-3", "3-5", "5-10", "10+"}, Input: "radio"},
		{Label: "How many years of hands-on experience do you have administering production databases?", Input: "text"},
		{Label: "What is an accomplishment you are proud of that is not included on your résumé?", Input: "textarea"},
		{Label: "Is your permission to work in the UK time-limited?", Options: yesNo, Input: "radio"},
		{Label: "Do you have this background, related to large-scale product use cases?", Options: yesNo, Input: "radio"},
		{Label: "Wie viele Jahre Erfahrung hast du in der direkten fachlichen Verantwortung für Abläufe?", Input: "text"},
	} {
		q.Required = true
		if a := ask(withStatements(), q); a != nil {
			t.Errorf("%q = %q (%s), want it open", q.Label, a.Value, a.Basis)
		}
	}
}

// What the guard must let through.
func TestStands(t *testing.T) {
	yesNo := []string{"Yes", "No"}
	for _, c := range []struct {
		q    Question
		want string
	}{
		{Question{Label: "Do you have experience with Kyverno?", Options: yesNo, Input: "radio"}, "No"},
		{Question{Label: "Do you have a degree in law?", Options: yesNo, Input: "radio"}, "No"},
		{Question{Label: "Have you worked with OpenStack in the past? If so, for how long?", Input: "text"}, "No, I have not worked with OpenStack yet."},
		{Question{Label: "Do you have experience with AI tools such as Gemini?", Options: yesNo, Input: "radio"}, "Yes"},
		{Question{Label: "Haben Sie Erfahrungen mit Go, PHP und Apache?", Options: []string{"Ja", "Nein", "Teilweise"}, Input: "radio"}, "Teilweise"},
		{Question{Label: "Will you need a permit to be able to live and work in Belgium?", Options: yesNo, Input: "radio"}, "No"},
		{Question{Label: "Do you have the right to reside and work in the country where this role is advertised?", Options: yesNo, Input: "radio"}, "Yes"},
		{Question{Label: "Ist dein Hauptwohnsitz in Deutschland?", Options: []string{"Ja", "Nein"}, Input: "radio"}, "Ja"},
	} {
		c.q.Required = true
		if a := ask(withStatements(), c.q); a == nil || a.Value != c.want {
			t.Errorf("%q = %+v, want %q", c.q.Label, a, c.want)
		}
	}
}

// Statements about the applicant are no notices, whatever the button says.
func TestStatementsAreNoNotices(t *testing.T) {
	for _, option := range []string{"Confirm", "Acknowledge/Confirm", "Acknowledged"} {
		q := Question{Label: "Please confirm you are not using AI to complete this application", Input: "checkbox_group", Options: []string{option}, Required: true}
		if as, _ := (Mandate{}).Solve(t.Context(), Knowledge{Mandate: true}, []Question{q}); as[0] != nil {
			t.Errorf("%q = %q, want it open", option, as[0].Value)
		}
	}
}

func TestHalf(t *testing.T) {
	for _, c := range []struct {
		label, value, basis string
		want                bool
	}{
		{"Desired Pay & Notice Period", "3 months", "work.notice_period", true},
		{"Notice period", "3 months", "work.notice_period", false},
		{"Current location and city", "Berlin", "personal.city", false},
		{"What is your salary expectation, and when can you start?", "75000", "work.salary_expectation", true},
	} {
		if got := Half(Question{Label: c.label, Input: "text"}, c.value, c.basis); got != c.want {
			t.Errorf("Half(%q, %q) = %v", c.label, c.value, got)
		}
	}
}
