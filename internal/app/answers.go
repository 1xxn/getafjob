package app

import (
	"context"
	"errors"
	"strings"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/1xxn/getafjob/internal/answers"
	answersstore "github.com/1xxn/getafjob/internal/answers/adapters/pgstore"
	"github.com/1xxn/getafjob/internal/application"
	"github.com/1xxn/getafjob/internal/gateway"
	"github.com/1xxn/getafjob/internal/platform/crypto"
	"github.com/1xxn/getafjob/internal/profile"
)

// answerDesk answers form questions from what the user gave and allowed.
type answerDesk struct {
	data runData
	apps *application.Service
	svc  *answers.Service
}

var _ gateway.Resolver = (*answerDesk)(nil)

func newAnswerDesk(pool *pgxpool.Pool, env *crypto.Envelope, data runData, apps *application.Service) *answerDesk {
	return &answerDesk{data: data, apps: apps, svc: answers.NewService(answersstore.New(pool), env, answers.Mandate{}, answers.Same{})}
}

// knowledge collects all an answer to a form of the application may rest on.
func (d *answerDesk) knowledge(ctx context.Context, userID, appID uuid.UUID) (answers.Knowledge, error) {
	app, err := d.apps.Get(ctx, userID, appID)
	if err != nil {
		return answers.Knowledge{}, err
	}
	job, err := d.data.jobs.Job(ctx, app.JobID)
	if err != nil {
		return answers.Knowledge{}, err
	}
	st, err := d.apps.Settings(ctx, userID)
	if err != nil {
		return answers.Knowledge{}, err
	}
	snap, err := d.data.profiles.Get(ctx, userID)
	if err != nil {
		return answers.Knowledge{}, err
	}
	saved, err := d.data.items.Answers(ctx, userID)
	if err != nil {
		return answers.Knowledge{}, err
	}
	k := answers.Knowledge{Mandate: st.Mandate != nil, Facts: facts(snap.Profile, snap.Preferences), Skills: snap.Profile.Skills,
		Job: answers.Job{Company: job.Company, Title: job.Title, Location: job.Location, Source: job.Source,
			Language: formLanguage(snap.Preferences.CoverLetterLang, job), Description: job.Description}}
	for _, l := range snap.Profile.Languages {
		k.Languages = append(k.Languages, answers.Language{Name: l.Name, Level: l.Level})
	}
	for _, a := range profile.AnswersFor(saved, appID.String()) {
		k.Saved = append(k.Saved, answers.Saved{ID: a.ID.String(), Question: a.Question, Answer: a.Answer})
	}
	work, err := d.data.stations.WorkExperiences(ctx, userID)
	if err != nil {
		return k, err
	}
	for _, w := range work {
		k.Work = append(k.Work, answers.Station{Name: w.Company, Title: w.Title, Location: w.Location, Start: w.StartDate,
			End: w.EndDate, Current: w.IsCurrent, Bullets: w.DescriptionBullets})
	}
	edu, err := d.data.stations.Educations(ctx, userID)
	if err != nil {
		return k, err
	}
	for _, e := range edu {
		k.Education = append(k.Education, answers.Station{Name: e.Institution, Start: e.StartDate, End: e.EndDate, Current: e.IsCurrent,
			Title: strings.TrimSpace(e.Degree + " " + e.FieldOfStudy)})
	}
	return k, nil
}

func deskQuestions(qs []application.Question) []answers.Question {
	out := make([]answers.Question, len(qs))
	for i, q := range qs {
		out[i] = answers.Question{Label: q.Label, Hint: q.Hint, Section: q.Section, Input: q.Input, Options: q.Options,
			Required: q.Required, MaxLength: q.MaxLength}
	}
	return out
}

// Resolve implements gateway.Resolver.
func (d *answerDesk) Resolve(ctx context.Context, userID, appID uuid.UUID, _ string, qs []application.Question) ([]gateway.Resolution, error) {
	k, err := d.knowledge(ctx, userID, appID)
	if err != nil {
		return nil, err
	}
	found, err := d.svc.Resolve(ctx, userID, appID, k, deskQuestions(qs))
	out := make([]gateway.Resolution, len(found))
	for i, r := range found {
		out[i] = gateway.Resolution{Index: r.Index, ID: r.ID, Answer: r.Answer.Value}
	}
	return out, err
}

// Continue queues the user's applications whose open questions all have an answer by now: one answer often clears
// several. It runs after the user gave an answer, changed the profile or the mandate, never on its own, so a form
// that keeps refusing an answer cannot loop.
func (d *answerDesk) Continue(ctx context.Context, userID uuid.UUID) (int, error) {
	waiting, err := d.apps.Waiting(ctx, userID)
	if err != nil {
		return 0, err
	}
	n := 0
	var errs []error
	for _, w := range waiting {
		if w.State != application.Parked || w.Stop != application.StopAnswers || !allFields(w.Questions) {
			continue
		}
		k, err := d.knowledge(ctx, userID, w.ID)
		if err != nil {
			errs = append(errs, err)
			continue
		}
		if !d.svc.CanAnswer(ctx, k, deskQuestions(w.Questions)) {
			continue
		}
		switch _, err := d.apps.Continue(ctx, userID, w.ID); {
		case err == nil:
			n++
		case errors.Is(err, application.ErrConflict), errors.Is(err, application.ErrTransition), errors.Is(err, application.ErrAlreadySubmitted):
		default:
			errs = append(errs, err)
		}
	}
	return n, errors.Join(errs...)
}

func allFields(qs []application.Question) bool {
	for _, q := range qs {
		if q.Kind != application.QuestionField {
			return false
		}
	}
	return len(qs) > 0
}
