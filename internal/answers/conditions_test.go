package answers

import (
	"testing"
	"time"
)

func TestConditions(t *testing.T) {
	const na = "Yes|No|N/A - I live outside the United States"
	check(t, []wording{
		{"US Applicants: Do you now or later require visa sponsorship to work in the United States?", na, "N/A - I live outside the United States", nil},
		{"US Applicants: Do you now or later require visa sponsorship to work in the United States?", yn, "", nil},
		{"US Applicants: Do you now or later require visa sponsorship to work in the United States?", na, "Yes", []string{"personal.country=United States", "personal.city=Boston"}},
		{"Non-US applicants: do you need a visa to work in Germany?", yn, "No", nil},
		{"If you are based in the U.S., please provide your zip code:", "", "N/A", nil},
		{"If you are based in Germany, please provide your postal code:", "", "10115", nil},
		{"If you are located outside of Germany, what is your country of residence?", "", "N/A", nil},
		{"If you live in Germany, do you have a driver's license?", yn, "Yes", nil},
		{"If your position is located in the US, can you come to the office?", yn, "", nil},            // the place of the job
		{"If you are applying for the role in the US, are you authorized to work there?", yn, "", nil}, // nobody here knows which one they apply for
		{"If you previously worked for Example Corp, why did you leave?", "", "N/A", nil},
		{"If you previously worked for Muster IT AG, why did you leave?", "", "", nil},
		{"If you currently hold a security clearance, which one?", "", "", nil},
		{"If you currently hold a security clearance, which one?", "", "N/A", []string{"statement.clearance=none"}},
		{"If you currently hold a visa, what type is it?", "", "N/A", nil},
		{"If you currently hold a visa, what type is it?", "", "", []string{"personal.nationality=Indian", "work.work_countries=Germany"}},
		{"Falls du von Mitarbeitenden empfohlen wurdest, von wem?", "", "Nicht zutreffend", nil},
		{"If you were referred by an employee, what is their name?", "", "", []string{"work.heard_from=Employee referral"}},
		{"Was this a referral? If yes, please name the employee who referred you.", "", "No", nil},
		{"Was this a referral? If yes, please name the employee who referred you.", "", "", []string{"work.heard_from=A friend"}},
		{"Are you a U.S. citizen? If yes, please explain.", "", "No", nil},
		{"Are you a German citizen? If so, please provide your passport number.", "", "", nil}, // a yes needs the rest
		{"Have you worked with Ceph? If so, for how long?", "", "", nil},                       // the profile does not name it, which is no "no"
		{"Falls du von Mitarbeitenden empfohlen wurdest, von wem? (Name?)", "", "Nicht zutreffend", nil},
		{"If yes, please describe your experience in detail.", "", "", nil},
	})
}

func TestFollowUps(t *testing.T) {
	yn, countries := []string{"Yes", "No"}, []string{"N/A", "France", "Germany", "India"}
	for _, c := range []struct {
		first, second Question
		want          string
	}{
		{Question{Label: "Are you a U.S. citizen, permanent resident or refugee?", Options: yn},
			Question{Label: "If no, please identify your most recent country of citizenship or permanent residency. If yes, select 'N/A'.", Options: countries}, "Germany"},
		{Question{Label: "Are you a German citizen or permanent resident?", Options: yn},
			Question{Label: "If no, please identify your most recent country of citizenship or permanent residency.", Options: countries}, "N/A"},
		{Question{Label: "Do you live in Germany?", Options: yn}, Question{Label: "If no, please identify your most recent country of citizenship or permanent residency.", Options: countries}, ""},
		{Question{Label: "Have you worked with Ceph clusters?", Options: yn}, Question{Label: "If yes, which Ceph clusters?", Options: countries}, ""},
	} {
		c.first.Input, c.second.Input, c.first.Required, c.second.Required = "radio", "select", true, true
		got, err := Solve(t.Context(), []Solver{Derived{Now: func() time.Time { return today }}}, applicant(), []Question{c.first, c.second})
		if err != nil {
			t.Fatal(err)
		}
		if v := value(got[1]); v != c.want {
			t.Errorf("%q after %q = %q, want %q", c.second.Label, c.first.Label, v, c.want)
		}
	}
}

// The question may stand in the hint below a label that is only a heading.
func TestQuestionInHint(t *testing.T) {
	for _, c := range []struct {
		q    Question
		want string
	}{
		{Question{Label: "Visa", Hint: "Do you now or in the future require visa support?", Input: "text", Required: true}, "No"},
		{Question{Label: "Legal authorisation", Hint: "Do you have legal authorisation to work in Germany?", Input: "radio", Options: []string{"Yes", "No"}, Required: true}, "Yes"},
		{Question{Label: "Disability", Hint: "Are you located in Germany?", Input: "radio", Options: []string{"Yes", "No"}, Required: true}, ""},
		{Question{Label: "Visa", Hint: "Do you need one? Why?", Input: "text", Required: true}, ""},
		{Question{Label: "Why do you want this job here", Hint: "Are you located in Germany?", Input: "text", Required: true}, ""},
	} {
		if v := value(ask(applicant(), c.q)); v != c.want {
			t.Errorf("%q with %q = %q, want %q", c.q.Label, c.q.Hint, v, c.want)
		}
	}
}

func TestNumberedOptions(t *testing.T) {
	q := Question{Label: "Work authorization in Germany", Input: "radio", Required: true,
		Options: []string{"1. I am authorized to work for any employer", "2. I require sponsorship", "3. Unknown"}}
	if v := value(ask(applicant(), q)); v != q.Options[0] {
		t.Errorf("got %q", v)
	}
}
