package app

import (
	"bytes"
	"context"
	"log/slog"
	"net/url"
	"strings"
	"testing"

	"github.com/1xxn/getafjob/internal/answers"
	"github.com/1xxn/getafjob/internal/application"
	"github.com/1xxn/getafjob/internal/platform/config"
	"github.com/1xxn/getafjob/internal/profile"
)

// The profile as the app stores it settles the usual questions of a form.
func TestProfileAnswersForms(t *testing.T) {
	p := profile.Profile{
		Personal: profile.Personal{FirstName: "Max", LastName: "Mustermann", City: "Berlin", Country: "Germany"},
		Work: profile.Work{YearsTotal: "8", NoticePeriod: "3 months", SalaryExpectation: "75.000 €", WorkAuthorizedEU: profile.Yes,
			WillingToRelocate: profile.No, OfficeDays: "3", Travel: "0"},
		Skills: []string{"Go", "PostgreSQL"}, Languages: []profile.Language{{Name: "Deutsch", Level: "Muttersprache"}, {Name: "Englisch", Level: "C1"}},
	}
	work := []profile.WorkExperience{{Company: "Beispiel Software GmbH", Title: "Software Engineer", StartDate: "2020-01", IsCurrent: true, DescriptionBullets: []string{"Dienste in Go"}}}
	edu := []profile.EducationStation{{Institution: "Universität Beispielstadt", Degree: "Bachelor", FieldOfStudy: "Informatik", StartDate: "2016-10", EndDate: "2019-09"}}
	job := application.Job{Company: "Example Corp", Title: "Backend Engineer", Location: "Berlin", Source: "personio:example"}
	k := knowledgeOf(p, profile.Preferences{Remote: true}, work, edu, job)
	yesNo := []string{"Yes", "No"}
	for _, c := range []struct {
		q    answers.Question
		want string
	}{
		{answers.Question{Label: "Are you authorized to work in Germany?", Input: "radio", Options: yesNo}, "Yes"},
		{answers.Question{Label: "Will you require visa sponsorship?", Input: "radio", Options: yesNo}, "No"},
		{answers.Question{Label: "Gehaltsvorstellung (brutto pro Jahr in EUR)", Input: "text"}, "75000"},
		{answers.Question{Label: "Can you work in our office 2 days a week?", Input: "radio", Options: yesNo}, "Yes"},
		{answers.Question{Label: "Are you willing to travel?", Input: "radio", Options: yesNo}, "No"},
		{answers.Question{Label: "Deutschkenntnisse", Input: "select", Options: []string{"B2", "C1", "C2"}}, "C2"},
		{answers.Question{Label: "Höchster Bildungsabschluss", Input: "select", Options: []string{"Bachelor", "Master"}}, "Bachelor"},
		{answers.Question{Label: "Have you worked for Example Corp before?", Input: "radio", Options: yesNo}, "No"},
		{answers.Question{Label: "Do you have experience with Go?", Input: "radio", Options: yesNo}, "Yes"},
		{answers.Question{Label: "Why do you want to work here?", Input: "textarea"}, ""}, // nobody writes texts unasked
	} {
		got, err := answers.Solve(context.Background(), answerSolvers(nil, nil), k, []answers.Question{c.q})
		if err != nil {
			t.Fatal(err)
		}
		v := ""
		if got[0] != nil {
			v = got[0].Value
		}
		if v != c.want {
			t.Errorf("%q = %q, want %q", c.q.Label, v, c.want)
		}
	}
	if k.Drafts {
		t.Error("texts are written without the user's permission")
	}
}

// Without a key there is no model; with one nothing is sent or logged at start.
func TestAnswerModelNeedsAKey(t *testing.T) {
	var logs bytes.Buffer
	logger := slog.New(slog.NewTextHandler(&logs, nil))
	proxy, _ := url.Parse("http://egress:4750")
	cfg := config.Config{AnswerModel: "claude-opus-5-6", AnswerEffort: "medium", AnswerFallbacks: true, EgressProxy: proxy}
	if m, err := newAnswerModel(cfg, logger); m != nil || err != nil {
		t.Fatalf("model without a key: %v, %v", m, err)
	}
	if n := len(answerSolvers(nil, nil)); n != 4 {
		t.Errorf("%d solvers without a model", n)
	}
	cfg.AnthropicKey = "test-key-not-real"
	m, err := newAnswerModel(cfg, logger)
	if err != nil || m == nil {
		t.Fatalf("model = %v, %v", m, err)
	}
	if n := len(answerSolvers(nil, m)); n != 5 {
		t.Errorf("%d solvers with a model", n)
	}
	if strings.Contains(logs.String(), "test-key") {
		t.Errorf("key in the log: %s", logs.String())
	}
}
