package profile

import (
	"slices"
	"testing"
)

func TestNormalizeQuestion(t *testing.T) {
	for in, want := range map[string]string{
		"Why do you want to work here? *":               "why do you want to work here",
		"Notice period (optional)":                      "notice period",
		"  Kündigungsfrist (Pflichtfeld)*":              "kündigungsfrist",
		"Are you legally authorized to work in the EU?": "are you legally authorized to work in the eu",
		"***": "",
	} {
		if got := NormalizeQuestion(in); got != want {
			t.Errorf("NormalizeQuestion(%q) = %q", in, got)
		}
	}
}

func TestFindAnswer(t *testing.T) {
	bank := []Answer{{Question: "Notice period?", Answer: "3 months"}, {Question: "Kündigungsfrist", Answer: "3 Monate"}}
	if a, ok := FindAnswer(bank, "Notice Period * (required)", ""); !ok || a.Answer != "3 months" {
		t.Errorf("found %+v, %v", a, ok)
	}
	if _, ok := FindAnswer(bank, "Notice period in weeks", ""); ok {
		t.Error("a different question matched")
	}
	if _, ok := FindAnswer(bank, "Notice period?", "0192f3a4-0000-7000-8000-000000000001"); ok {
		t.Error("a general answer matched for one application")
	}
}

// Consent is per employer: kept for its application, or for all employers only when chosen (#625).
func TestAnswerFor(t *testing.T) {
	const app, other = "0192f3a4-0000-7000-8000-000000000001", "0192f3a4-0000-7000-8000-000000000002"
	for _, q := range []string{"I agree to the processing of personal data", "Privacy Policy *", "Ich stimme der Datenschutzerklärung zu",
		"Einwilligung zur Speicherung meiner Daten", "I have read and accept the terms and conditions", "AGB gelesen"} {
		if !IsConsent(q) {
			t.Errorf("IsConsent(%q) = false", q)
		}
	}
	for _, q := range []string{"Notice period", "Years of experience with Go", "Do you need a visa?", "Tagbetrieb oder Schicht"} {
		if IsConsent(q) {
			t.Errorf("IsConsent(%q) = true", q)
		}
	}
	consent := "I agree to the processing of personal data"
	for _, tt := range []struct {
		a    Answer
		app  string
		want bool
	}{
		{Answer{Question: "Notice period"}, app, true},
		{Answer{Question: consent}, app, false}, // from before #625: not for every employer
		{Answer{Question: consent, AllEmployers: true}, app, true},
		{Answer{Question: consent, Application: app}, app, true},
		{Answer{Question: consent, Application: app}, other, false},
		{Answer{Question: consent, Application: app}, "", false},
	} {
		if got := tt.a.For(tt.app); got != tt.want {
			t.Errorf("%+v.For(%q) = %v", tt.a, tt.app, got)
		}
	}
	if got := AnswersFor([]Answer{{Question: "Notice period"}, {Question: consent}}, app); len(got) != 1 {
		t.Errorf("AnswersFor = %+v", got)
	}
	if errs := (Answer{Question: consent, Answer: "Yes", Application: "x"}).Validate(); len(errs) != 1 {
		t.Errorf("invalid application id passed: %v", errs)
	}
}

func TestTextBlock(t *testing.T) {
	tb := TextBlock{Name: "Intro", Body: "Dear {company} team,\n\nI am {full_name} and apply as {job_title}. {first_name} again: {city}."}
	if errs := tb.Validate(); len(errs) != 0 {
		t.Fatal(errs)
	}
	text, missing := tb.Fill(map[string]string{"company": "Muster GmbH", "full_name": "Max Mustermann", "first_name": "Max"})
	if text != "Dear Muster GmbH team,\n\nI am Max Mustermann and apply as {job_title}. Max again: {city}." ||
		!slices.Equal(missing, []string{"job_title", "city"}) {
		t.Errorf("fill = %q, missing %v", text, missing)
	}
	bad := TextBlock{Name: "x", Body: "Hello {employer}", Language: "fr"}
	if got := fields(bad.Validate()); !slices.Equal(got, []string{"body:profile.error.placeholder", "language:profile.error.invalid"}) {
		t.Errorf("errors = %v", got)
	}
	for _, body := range []string{"Hello {Company}", "Hallo {Firma}", "Hi {job title}"} {
		if got := fields(TextBlock{Name: "x", Body: body}.Validate()); !slices.Equal(got, []string{"body:profile.error.placeholder"}) {
			t.Errorf("%q: errors = %v", body, got)
		}
	}
	if errs := (TextBlock{Name: "x", Body: "Set notation {} and JSON {\"a\": 1} stay text"}).Validate(); len(errs) != 0 {
		t.Errorf("braces without a placeholder name refused: %v", errs)
	}
	if v := ProfileValues(Profile{Personal: Personal{FirstName: "Max", LastName: "Mustermann"}}); v["full_name"] != "Max Mustermann" {
		t.Errorf("values = %v", v)
	}
}
