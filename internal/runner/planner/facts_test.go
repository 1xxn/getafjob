package planner

import (
	"context"
	"maps"
	"testing"

	"github.com/1xxn/getafjob/internal/runner/browser"
)

// plan returns what the planner enters into one field, "" when it leaves it open.
func planOne(t *testing.T, facts map[string]string, f browser.Field) string {
	t.Helper()
	k := know
	k.Answers = nil
	k.Profile = maps.Clone(know.Profile)
	k.Profile["work.work_countries"] = "EU"
	k.WorkExperiences = []WorkExperience{{Company: "Beispiel GmbH", Title: "Backend Engineer", IsCurrent: true}, {Company: "Muster AG", Title: "Developer"}}
	k.Educations = []EducationStation{{Institution: "TU Berlin", Degree: "Master", FieldOfStudy: "Computer Science", Grade: "1.7"}}
	for key, v := range facts {
		if v == "" {
			delete(k.Profile, key)
		} else {
			k.Profile[key] = v
		}
	}
	f.Required = true
	plan, qs, err := (&Planner{K: k}).Plan(context.Background(), state(f))
	if err != nil {
		t.Fatal(err)
	}
	if len(plan.Values)+len(qs) != 1 {
		t.Fatalf("%q: values %+v, questions %+v", f.Label, plan.Values, qs)
	}
	if len(qs) == 1 {
		return ""
	}
	return plan.Values[0].Text
}

func options(labels ...string) []browser.Option {
	out := make([]browser.Option, len(labels))
	for i, l := range labels {
		out[i].Label = l
	}
	return out
}

// The right to work is answered for the country the question is about, in the sense it asks.
func TestRightToWork(t *testing.T) {
	const berlin, london, remote = "Berlin, Germany", "London, UK", "Remote"
	for _, c := range []struct{ job, label, want string }{
		{berlin, "Are you legally authorized to work in the United States?", "No"},
		{berlin, "Are you authorized to work in Germany?", "Yes"},
		{berlin, "Do you have the right to work in the UK?", "No"},
		{berlin, "Are you allowed to work in Switzerland?", "Yes"},
		{berlin, "Haben Sie eine Arbeitserlaubnis für Deutschland?", "Yes"},
		{berlin, "Bist du berechtigt, in dem Land zu arbeiten, in dem du dich bewirbst?", "Yes"},
		{london, "Are you legally authorized to work in the country in which you are applying for a position?", "No"},
		{remote, "Are you legally authorized to work in the country where this job is located?", ""},
		{remote, "Are you authorized to work in your country of residence?", "Yes"},
		// without sponsorship flips nothing: a yes still means "may work"
		{berlin, "Are you authorised to work in Germany without sponsorship?", "Yes"},
		{london, "Do you have the right to work in the UK without needing visa sponsorship?", "No"},
		// needing a visa is the opposite
		{berlin, "Will you now or in the future require visa sponsorship?", "No"},
		{london, "Will you now or in the future require employer sponsorship?", "Yes"},
		{berlin, "Do you require sponsorship to work in the U.S.?", "Yes"},
		{remote, "Will you now or in the future require sponsorship for employment visa status?", ""},
		{berlin, "Benötigen Sie ein Visum für Deutschland?", "No"},
		{berlin, "Please note: we cannot sponsor visas. Are you authorized to work in Germany?", "Yes"},
		// two things in one
		{berlin, "Are you currently living in Sweden, and do you hold a valid work permit?", "No"},
		{berlin, "Are you authorized to work in Germany, or do you need sponsorship?", ""},
		{berlin, "Are you a U.S. citizen or permanent resident?", ""},
		{berlin, "If you hold a visa, when does your work permit expire?", ""},
		{"Remote - US; Berlin", "Do you require visa sponsorship?", ""},
	} {
		got := planOne(t, map[string]string{"job.location": c.job}, browser.Field{Kind: "radio", Label: c.label, Options: options("Yes", "No")})
		if got != c.want {
			t.Errorf("%s, %q = %q, want %q", c.job, c.label, got, c.want)
		}
	}
	for _, c := range []struct{ countries, authorized, job, want string }{
		{"Germany; India", "", "Berlin", "Yes"},
		{"Germany", "", "Vienna, Austria", "No"}, // once given, every other country means no
		{"", "true", "Vienna, Austria", "Yes"},
		{"", "", "Berlin", ""}, // never answered
		{"", "false", "Berlin", "No"},
		{"", "false", "London", ""},
	} {
		got := planOne(t, map[string]string{"work.work_countries": c.countries, "work.work_authorized_eu": c.authorized, "job.location": c.job},
			browser.Field{Kind: "text", Label: "Are you authorized to work in the country of the job?"})
		if got != c.want {
			t.Errorf("%+v = %q", c, got)
		}
	}
}

// A permit that needs a sponsor contradicts "may work there": the user decides.
func TestSponsorshipContradiction(t *testing.T) {
	f := browser.Field{Kind: "text", Label: "Do you require visa sponsorship?"}
	if got := planOne(t, map[string]string{"work.needs_sponsorship": "true", "job.location": "Berlin"}, f); got != "" {
		t.Errorf("got %q", got)
	}
}

func TestResidenceAndRelocation(t *testing.T) {
	for _, c := range []struct{ label, relocate, want string }{
		{"Are you based in Berlin?", "true", "Yes"},
		{"Are you based in Munich?", "true", ""}, // perhaps close enough: not ours to say
		{"Do you live in the Netherlands?", "true", "No"},
		{"Are you currently located in EMEA?", "true", "Yes"},
		{"Are you located in Athens or willing to relocate?", "true", "Yes"},
		{"Are you located in Athens or willing to relocate?", "false", "No"},
		{"Are you based in Berlin or willing to relocate?", "false", ""},
		{"Are you willing to relocate?", "", ""},
		{"Would you need relocation assistance?", "true", ""},
		{"Umzugsbereitschaft", "true", "Yes"},
	} {
		got := planOne(t, map[string]string{"work.willing_to_relocate": c.relocate}, browser.Field{Kind: "select", Label: c.label, Options: options("Yes", "No")})
		if got != c.want {
			t.Errorf("%q (%s) = %q, want %q", c.label, c.relocate, got, c.want)
		}
	}
}

// A fact is no answer to a question that only mentions its subject.
func TestFactsStayOutOfOtherQuestions(t *testing.T) {
	for _, label := range []string{
		"Why are you excited about this position?", "Will you require employer support to relocate your company car?",
		"Where did you read about our company? Please note the source", "Briefly describe one mobile feature you personally built",
		"How do you use AI coding tools (e.g. GitHub Copilot)?", "How many years of experience do you have with Power BI?",
		"If you were referred by an associate, please list their first and last name", "Name of the employee who referred you",
		"Country of birth", "What is your current salary?", "What is your monthly salary expectation in USD?", "Expected annual gross salary (GBP)",
		"What are your hourly salary expectations?", "Are you comfortable with the salary range listed in the job description?",
		"Your bachelor grade and why you chose the subject", "Do you have experience with high-availability software?",
		"What is the phone number of your emergency contact?", "Where are you based? Are you able to relocate?",
		"What is your work permit status in Germany?", "Do you hold a degree in law?", "Which university did you attend and why?", "To which country are you willing to relocate?",
	} {
		if got := planOne(t, nil, browser.Field{Kind: "text", Label: label}); got != "" {
			t.Errorf("%q = %q", label, got)
		}
	}
}

func TestFactsInTheFormOfTheField(t *testing.T) {
	for _, c := range []struct {
		f     browser.Field
		facts map[string]string
		want  string
	}{
		{browser.Field{Kind: "text", Label: "First", Name: "first_name"}, nil, "Max"},
		{browser.Field{Kind: "text", Label: "", Autocomplete: "family-name"}, nil, "Mustermann"},
		{browser.Field{Kind: "text", Label: "Current location"}, nil, "Berlin, Germany"},
		{browser.Field{Kind: "text", Label: "Where are you currently based?"}, nil, "Berlin, Germany"},
		{browser.Field{Kind: "text", Label: "City *"}, nil, "Berlin"},
		{browser.Field{Kind: "select", Label: "Current location", Options: options("APAC", "EMEA", "LATAM")}, nil, "emea"},
		{browser.Field{Kind: "text", Label: "Address"}, nil, "Musterstraße 1, 10115 Berlin, Germany"},
		{browser.Field{Kind: "text", Label: "Street address"}, nil, "Musterstraße 1"},
		{browser.Field{Kind: "text", Label: "Hausnummer"}, nil, "1"},
		{browser.Field{Kind: "text", Label: "What is the name of your current employer?", Name: "question_4711"}, nil, "Beispiel GmbH"},
		{browser.Field{Kind: "text", Label: "Current (or most recent) job title"}, nil, "Backend Engineer"},
		{browser.Field{Kind: "radio", Label: "Years of professional experience", Options: options("0-1 years", "2-4 years", "5-10 years", "10+ years")}, nil, "7"},
		{browser.Field{Kind: "radio", Label: "Years of professional experience", Options: options("0-5 years", "Yes")}, nil, ""},
		{browser.Field{Kind: "select", Label: "Notice period", Options: options("Immediately", "1 month", "3+ months")}, nil, "3 months"},
		{browser.Field{Kind: "text", Label: "Notice period in weeks"}, nil, "13"},
		{browser.Field{Kind: "text", Label: "If selected for this role, when can you start?"}, nil, "2027-01-01"},
		{browser.Field{Kind: "text", Label: "Earliest start date (DD/MM/YYYY)"}, nil, "01/01/2027"},
		{browser.Field{Kind: "date", Label: "Available from"}, map[string]string{"work.earliest_start": "1.4.2027"}, "2027-04-01"},
		{browser.Field{Kind: "date", Label: "Available from"}, map[string]string{"work.earliest_start": "as soon as possible"}, ""},
		{browser.Field{Kind: "text", Label: "When can you start?"}, map[string]string{"work.earliest_start": ""}, "Notice period: 3 months"},
		{browser.Field{Kind: "text", Label: "Salary expectations (gross/year in EUR)"}, nil, "75000"},
		{browser.Field{Kind: "text", Label: "Salary expectations"}, map[string]string{"job.location": "Berlin"}, "75000"},
		{browser.Field{Kind: "text", Label: "Salary expectations"}, map[string]string{"job.location": "London, UK"}, "75000 EUR"},
		{browser.Field{Kind: "text", InputType: "number", Label: "Salary expectations"}, map[string]string{"job.location": "London, UK"}, ""},
		{browser.Field{Kind: "text", Label: "Expected salary. Please enter numbers only."}, nil, "75000"},
		{browser.Field{Kind: "select", Label: "Salary expectations", Options: options("< 60.000 €", "60.000 - 70.000 €", "70.000 - 80.000 €")}, nil, "75000"},
		{browser.Field{Kind: "select", Label: "Salary expectations", Options: options("$60,000-$70,000", "$70,000-$80,000")}, nil, ""},
		{browser.Field{Kind: "text", Label: "Geburtsdatum (TT.MM.JJJJ)"}, map[string]string{"personal.birth_date": "1990-05-17"}, "17.05.1990"},
		{browser.Field{Kind: "text", Label: "Date of birth"}, nil, ""},
		{browser.Field{Kind: "select", Label: "Anrede", Options: options("Frau", "Herr", "Keine Angabe")}, map[string]string{"personal.salutation": "mr"}, "Mr"},
		{browser.Field{Kind: "select", Label: "Nationality", Options: options("Austria", "Germany")}, map[string]string{"personal.nationality": "German"}, "germany"},
		{browser.Field{Kind: "select", Label: "Hast du einen Führerschein?", Options: options("Ja", "Nein")}, map[string]string{"work.drivers_license": "B"}, "Yes"},
		{browser.Field{Kind: "select", Label: "How did you hear about us?", Options: options("LinkedIn", "Friend")}, map[string]string{"work.heard_from": "LinkedIn"}, "LinkedIn"},
		{browser.Field{Kind: "checkbox_group", Label: "Pronouns", Options: options("She/her", "He/him")}, map[string]string{"personal.pronouns": "he/him"}, "he/him"},
	} {
		if got := planOne(t, c.facts, c.f); got != c.want {
			t.Errorf("%q %v = %q, want %q", c.f.Label, optionLabels(c.f), got, c.want)
		}
	}
}

// A name means the last name when the form asks for the first name separately.
func TestNameNextToFirstName(t *testing.T) {
	k := know
	k.Answers = nil
	plan, _, _ := (&Planner{K: k}).Plan(context.Background(), state(
		browser.Field{Kind: "text", Label: "Vorname"}, browser.Field{Kind: "text", Label: "Name"},
		browser.Field{Kind: "text", Label: "Straße"}, browser.Field{Kind: "text", Label: "Hausnummer"}))
	want := []string{"Max", "Mustermann", "Musterstraße", "1"}
	for i, v := range plan.Values {
		if v.Text != want[i] {
			t.Errorf("%s = %q, want %q", v.Label, v.Text, want[i])
		}
	}
}

// Station values stay inside the employment and education sections of a form, and every field there is theirs.
func TestStationFieldsKeepOtherRulesOut(t *testing.T) {
	k := know
	k.Answers = nil
	k.WorkExperiences = []WorkExperience{{Company: "Beispiel GmbH", Title: "Backend Engineer", StartDate: "2022-03", IsCurrent: true}}
	k.Educations = []EducationStation{{Institution: "TU Berlin", Degree: "Diplom"}}
	plan, qs, _ := (&Planner{K: k}).Plan(context.Background(), state(
		browser.Field{Kind: "text", Label: "Company", Name: "employment[0][company]", Required: true},
		browser.Field{Kind: "text", Label: "Location", Name: "employment[0][location]", Required: true}, // not the applicant's home
		browser.Field{Kind: "text", Label: "End date", Name: "employment[0][end]", Required: true},      // the position is the current one
		browser.Field{Kind: "checkbox", Label: "I currently work here", Name: "employment[0][current]"},
		browser.Field{Kind: "select", Label: "Degree", HTMLID: "degree--0", Required: true, Options: options("Bachelor", "Master")},
		browser.Field{Kind: "text", Label: "School", HTMLID: "school--0", Required: true},
	))
	got := map[string]string{}
	for _, v := range plan.Values {
		got[v.Label] = v.Text
	}
	if len(got) != 3 || got["Company"] != "Beispiel GmbH" || got["I currently work here"] != "true" || got["School"] != "TU Berlin" {
		t.Errorf("values %v", got)
	}
	if len(qs) != 2 || qs[0].Label != "Location" || qs[1].Label != "Degree" {
		t.Errorf("questions %+v", qs)
	}
}

func TestCertificateFiles(t *testing.T) {
	k := know
	k.Documents = append(k.Documents[:0:0], k.Documents...)
	k.Documents[3].File = "Arbeitszeugnis_Beispiel.pdf"
	for _, c := range []struct {
		f    browser.Field
		want int
	}{
		{browser.Field{Label: "Arbeitszeugnisse", Multiple: true}, 2},
		{browser.Field{Label: "Arbeitszeugnis"}, 1},
		{browser.Field{Label: "Transcript of records"}, 0}, // another certificate would be the wrong document
		{browser.Field{Label: "Weitere Unterlagen", Multiple: true}, 2},
		{browser.Field{Label: "Other documents"}, 0},
		{browser.Field{Label: "Photo"}, 0},
	} {
		c.f.Kind = "file"
		plan, _, _ := (&Planner{K: k}).Plan(context.Background(), state(c.f))
		n := 0
		if len(plan.Values) > 0 {
			n = len(plan.Values[0].Files)
		}
		if n != c.want {
			t.Errorf("%q gets %d files, want %d", c.f.Label, n, c.want)
		}
	}
}

// A one-time code the user typed goes into the code field, one character per box when the form has a row of them.
func TestSecurityCodeFromTheUser(t *testing.T) {
	k := know
	k.Code = "A1B2"
	box := browser.Field{Kind: "text", Label: "Security code", MaxLength: 1, Required: true}
	plan, qs, _ := (&Planner{K: k}).Plan(context.Background(), state(box, box, box, box))
	got := ""
	for _, v := range plan.Values {
		got += v.Text
	}
	if got != "A1B2" || len(qs) != 0 || plan.Values[0].Source != "input" {
		t.Fatalf("row of boxes: %+v %+v", plan.Values, qs)
	}
	plan, qs, _ = (&Planner{K: k}).Plan(context.Background(), state(browser.Field{Kind: "text", Label: "Verification code", Required: true}))
	if len(qs) != 0 || len(plan.Values) != 1 || plan.Values[0].Text != "A1B2" {
		t.Fatalf("single field: %+v %+v", plan.Values, qs)
	}
	k.Code = ""
	if _, qs, _ = (&Planner{K: k}).Plan(context.Background(), state(box, box, box, box)); len(qs) != 1 || qs[0].Kind != "security_code" {
		t.Fatalf("questions %+v", qs)
	}
}

// A file made from the cover letter text goes only into fields the form does not go on without.
func TestLetterMadeFromText(t *testing.T) {
	k := know
	k.Documents = k.Documents[:2]
	letter, ok := k.LetterText()
	if !ok || letter.Name != "Cover letter" {
		t.Fatalf("letter %+v, %v", letter, ok)
	}
	k.Documents = append(k.Documents[:2:2], Document{ID: letter.ID, File: "Cover_letter.pdf", Kind: "cover_letter", Language: "en", Source: LetterSource(letter)})
	plan, qs, _ := (&Planner{K: k}).Plan(context.Background(), state(
		browser.Field{Kind: "file", Label: "Cover letter"}, browser.Field{Kind: "file", Label: "Motivation letter", Required: true}))
	if len(plan.Values) != 1 || plan.Values[0].FieldID != "0-b" || plan.Values[0].Source != "textblock#"+letter.ID || len(qs) != 0 {
		t.Fatalf("values %+v, questions %+v", plan.Values, qs)
	}
	if _, ok := know.LetterText(); !ok {
		t.Error("the German letter file is none for an English form")
	}
}
