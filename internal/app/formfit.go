package app

import (
	"context"
	"fmt"
	"slices"
	"time"

	"github.com/google/uuid"

	"github.com/1xxn/getafjob/internal/answers"
	"github.com/1xxn/getafjob/internal/application"
	"github.com/1xxn/getafjob/internal/runner/browser"
	"github.com/1xxn/getafjob/internal/runner/engine"
	"github.com/1xxn/getafjob/internal/runner/executor"
	"github.com/1xxn/getafjob/internal/runner/planner"
)

// filledForm is a form after runner, server and runner again, as in a run.
type filledForm struct {
	values map[string]executor.Value  // by field
	found  map[string]*answers.Answer // what the server answered, by field
	open   []engine.Question
	fit    answers.Fit
}

// fillForm fills a form without a browser: the runner's rules, the solvers for what they leave open, and the rules
// again with those answers. Nothing is stored.
func fillForm(ctx context.Context, know planner.Knowledge, k answers.Knowledge, solvers []answers.Solver, fields []browser.Field) (filledForm, error) {
	if t, ok := know.LetterText(); ok { // a run prints the letter for forms that only take a file
		know.Documents = append(know.Documents, planner.Document{ID: "letter-" + t.ID, File: "cover-letter.pdf", Kind: "cover_letter", Language: t.Language, Source: planner.LetterSource(t)})
	}
	fields = slices.Clone(fields)
	for i := range fields {
		if fields[i].ID == "" {
			fields[i].ID = fmt.Sprintf("0-%d", i)
		}
	}
	pl := &planner.Planner{K: know}
	page := &browser.State{Frames: []*browser.Frame{{Fields: fields}}}
	_, qs, err := pl.Plan(ctx, page)
	if err != nil {
		return filledForm{}, err
	}
	asked := make([]application.Question, len(qs))
	for i, q := range qs {
		asked[i] = application.Question{Label: q.Label, Hint: q.Hint, Section: q.Section, Input: q.Input, Options: q.Options, Required: q.Required, MaxLength: q.MaxLength}
	}
	found, err := answers.Solve(ctx, solvers, k, deskQuestions(asked))
	if err != nil {
		return filledForm{}, err
	}
	out := filledForm{values: map[string]executor.Value{}, found: map[string]*answers.Answer{}}
	for i, a := range found {
		if a != nil {
			pl.Learn(qs[i], engine.Resolution{Index: i, ID: fmt.Sprint(i), Answer: a.Value})
			out.found[qs[i].FieldID] = a
		}
	}
	plan, qs, err := pl.Plan(ctx, page)
	if err != nil {
		return filledForm{}, err
	}
	for _, v := range plan.Values {
		out.values[v.FieldID] = v
	}
	out.open = qs
	form := make([]answers.Filled, len(fields))
	for i, f := range fields {
		form[i].Question = answers.Question{Label: f.Label, Hint: f.Hint, Section: f.Section, Input: f.Kind, Required: f.Required, MaxLength: f.MaxLength}
		for _, o := range f.Options {
			form[i].Options = append(form[i].Options, o.Label)
		}
		if v, ok := out.values[f.ID]; ok {
			form[i].Value = v.Text
			if n, _, ok := executor.MatchValue(v, form[i].Options); ok && f.Kind != "checkbox_group" {
				form[i].Value = form[i].Options[n]
			}
		}
	}
	out.fit.Misfit = answers.Misfit(k, form)
	for _, q := range qs {
		out.fit.Open = append(out.fit.Open, answers.Question{Label: q.Label, Hint: q.Hint, Section: q.Section, Input: q.Input, Options: q.Options, Required: q.Required, MaxLength: q.MaxLength})
	}
	return out, nil
}

// formDesk fills forms ahead for one user, who is loaded once for all of them.
type formDesk struct {
	desk    *answerDesk
	who     applicant
	st      application.Settings
	applied map[uuid.UUID]string
}

func (d *answerDesk) forms(ctx context.Context, userID uuid.UUID) (*formDesk, error) {
	who, err := d.data.applicant(ctx, userID)
	if err != nil {
		return nil, err
	}
	if who.desk, err = d.data.desk(ctx, userID, who); err != nil {
		return nil, err
	}
	st, err := d.apps.Settings(ctx, userID)
	if err != nil {
		return nil, err
	}
	applied, err := d.applied(ctx, userID)
	if err != nil {
		return nil, err
	}
	return &formDesk{desk: d, who: who, st: st, applied: applied}, nil
}

// fit says which required questions of a form nobody can answer yet, and whether the form shows that the job is not
// for the user. It asks no paid service and stores nothing.
func (f *formDesk) fit(ctx context.Context, job application.Job, form []browser.Field) (answers.Fit, error) {
	filled, err := f.fill(ctx, job, form)
	return filled.fit, err
}

// fill fills a form ahead with what the user gave so far.
func (f *formDesk) fill(ctx context.Context, job application.Job, form []browser.Field) (filledForm, error) {
	run := f.who.run(job, "", uuid.Nil, time.Now())
	f.who.write(run, job, uuid.Nil, uuid.Nil)
	return fillForm(ctx, planner.FromRun(run), f.who.knowledge(job, f.st, "", f.applied), f.desk.svc.Local(), form)
}
