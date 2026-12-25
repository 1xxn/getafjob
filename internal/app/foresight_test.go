package app

import (
	"bufio"
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/1xxn/getafjob/internal/answers"
	"github.com/1xxn/getafjob/internal/application"
	"github.com/1xxn/getafjob/internal/foresight"
	"github.com/1xxn/getafjob/internal/profile"
)

// aheadOf checks forms ahead for an invented applicant with the mandate.
func aheadOf(who applicant) ahead {
	return ahead{formDesk: &formDesk{desk: &answerDesk{svc: answers.NewService(nil, nil, testSolvers()...)}, who: who, st: application.Settings{Mandate: new(time.Now())}}}
}

func corpusForms(t *testing.T) (jobs []foresight.Job, fields [][]foresight.Field) {
	t.Helper()
	f, err := os.Open(filepath.Join("..", "..", "testdata", "forms", "corpus.jsonl"))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = f.Close() }()
	lines := bufio.NewScanner(f)
	lines.Buffer(nil, 1<<20)
	for lines.Scan() {
		var x corpusForm
		if err := json.Unmarshal(lines.Bytes(), &x); err != nil {
			t.Fatal(err)
		}
		j := foresight.Job{ID: int64(len(jobs) + 1), Company: x.Company, Location: x.Location}
		if x.Language == "de" {
			j.Description = "Wir suchen dich und du bist bei uns mit der Erfahrung"
		}
		var fs []foresight.Field
		for _, y := range x.Fields {
			fd := foresight.Field{Label: y.Label, Kind: y.Kind, Options: y.Options, Required: y.Required, Hint: y.Hint, Section: y.Section, Name: y.Name, HTMLID: y.HTMLID}
			if y.Number {
				fd.InputType = "number"
			}
			fs = append(fs, fd)
		}
		jobs, fields = append(jobs, j), append(fields, fs)
	}
	return jobs, fields
}

// The check ahead is quick, also for many forms at a time: a user has up to 300 to check after every change.
func TestFitOfKnownForms(t *testing.T) {
	a := aheadOf(setUp())
	jobs, fields := corpusForms(t)
	if raceEnabled {
		jobs = jobs[:len(jobs)/8] // the race detector slows it down many times; all of them run in task test:budget
	}
	var ready, misfit atomic.Int32
	var wg sync.WaitGroup
	slots, start := make(chan struct{}, 4), time.Now()
	for i, j := range jobs {
		slots <- struct{}{}
		wg.Go(func() {
			defer func() { <-slots }()
			fit, err := a.Fit(t.Context(), j, fields[i])
			switch {
			case err != nil:
				t.Error(err)
			case fit.Misfit != "":
				misfit.Add(1)
			case len(fit.Open) == 0:
				ready.Add(1)
			}
		})
	}
	wg.Wait()
	took := time.Since(start)
	t.Logf("%d forms: %d ready, %d not for the applicant, %v for all, %v for 300", len(jobs), ready.Load(), misfit.Load(), took, took*300/time.Duration(len(jobs)))
	if int(ready.Load()) < len(jobs)/2 {
		t.Errorf("only %d of %d ready", ready.Load(), len(jobs))
	}
	if took > time.Minute {
		t.Errorf("took %v", took)
	}
}

// What the runner would type stands in the preview with where it comes from.
func TestPreview(t *testing.T) {
	a := aheadOf(setUp())
	entries, err := a.Preview(t.Context(), foresight.Job{Title: "Go Developer", Company: "Muster GmbH", Location: "Berlin, Germany"}, []foresight.Field{
		{Label: "First Name", Kind: "text", Required: true}, {Label: "Resume", Kind: "file", Required: true},
		{Label: "How many years of experience do you have with Rust?", Kind: "text", Required: true}, {Label: "Your favorite color", Kind: "text"}})
	if err != nil || len(entries) != 3 {
		t.Fatalf("%+v, %v", entries, err)
	}
	if e := entries[0]; e.Value != "Max" || e.Source != "profile.personal.first_name" {
		t.Errorf("name %+v", e)
	}
	if e := entries[1]; e.Value != "cv.pdf" {
		t.Errorf("cv %+v", e)
	}
	if e := entries[2]; e.Value != "0" || e.Source != string(answers.MethodDerived) || e.Basis == "" {
		t.Errorf("years %+v", e)
	}
}

func TestCoversAndSuggest(t *testing.T) {
	who := invented()
	who.answers = []profile.Answer{{Question: "How many people have you led in your last team?", Answer: "Four"}}
	a := aheadOf(who)
	qs := []foresight.Question{
		{Label: "Have you ever been on call?", Input: "radio", Options: []string{"Yes", "No"}, Required: true},
		{Label: "Have you ever been on call? *", Input: "select", Options: []string{"Yes", "No"}, Required: true},
		{Label: "Have you ever been on call?", Input: "radio", Options: []string{"Ja", "Nein"}, Required: true},
		{Label: "Do you have experience on stage?", Input: "radio", Options: []string{"Yes", "No"}, Required: true},
		{Label: "Why do you want to work for us?", Input: "textarea", Required: true},
	}
	if got := a.Covers(t.Context(), qs[0], qs); !got[0] || !got[1] || got[3] || got[4] {
		t.Errorf("covers = %v", got)
	}
	if got := a.Covers(t.Context(), qs[4], qs); slices.Contains(got, true) {
		t.Errorf("an answer for one employer covers %v", got)
	}
	if got := a.Suggest(foresight.Question{Label: "How many people did you lead in your last team?"}); got != "Four" {
		t.Errorf("suggestion = %q", got)
	}
	if got := a.Suggest(foresight.Question{Label: "What is your favorite color?", Input: "text"}); got != "" {
		t.Errorf("suggestion out of nowhere: %q", got)
	}
	// Not confirmed yet, so not answered, but what would be true if the profile were complete.
	rust := foresight.Question{Label: "Do you have experience with Rust?", Input: "radio", Options: []string{"Yes", "No"}, Required: true}
	if fit, err := a.Fit(t.Context(), foresight.Job{Location: "Berlin"}, []foresight.Field{{Label: rust.Label, Kind: "radio", Options: rust.Options, Required: true}}); err != nil || len(fit.Open) != 1 {
		t.Errorf("an unconfirmed profile answers: %+v, %v", fit, err)
	}
	if got := a.Suggest(rust); got != "No" {
		t.Errorf("suggestion for Rust = %q", got)
	}
	if got := a.Suggest(foresight.Question{Label: "Tell us about a project you are proud of", Input: "textarea", Required: true}); got == "" {
		t.Error("no story suggested")
	}
}
