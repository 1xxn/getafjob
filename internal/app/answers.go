package app

import (
	"context"
	"errors"
	"log/slog"
	"strconv"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/1xxn/getafjob/internal/answers"
	"github.com/1xxn/getafjob/internal/answers/adapters/claude"
	answersstore "github.com/1xxn/getafjob/internal/answers/adapters/pgstore"
	"github.com/1xxn/getafjob/internal/application"
	"github.com/1xxn/getafjob/internal/gateway"
	"github.com/1xxn/getafjob/internal/matching"
	"github.com/1xxn/getafjob/internal/platform/config"
	"github.com/1xxn/getafjob/internal/platform/crypto"
	"github.com/1xxn/getafjob/internal/platform/netguard"
	"github.com/1xxn/getafjob/internal/profile"
)

// answerDesk answers form questions from what the user gave and allowed.
type answerDesk struct {
	data runData
	apps *application.Service
	svc  *answers.Service
}

var _ gateway.Resolver = (*answerDesk)(nil)

// newAnswerDesk returns the desk. Without an embedder similar questions are found by their words; without a model
// what no rule answers goes to the user.
func newAnswerDesk(pool *pgxpool.Pool, env *crypto.Envelope, data runData, apps *application.Service, emb matching.Embedder, model answers.Model) *answerDesk {
	return &answerDesk{data: data, apps: apps, svc: answers.NewService(answersstore.New(pool), env, answerSolvers(emb, model)...)}
}

// answerSolvers are the ways to an answer in the order they are asked.
func answerSolvers(emb matching.Embedder, model answers.Model) []answers.Solver {
	out := []answers.Solver{answers.Mandate{}, answers.Same{}, answers.Derived{}, answers.Similar{Model: emb}}
	if model != nil {
		out = append(out, answers.Assisted{Model: model})
	}
	return out
}

// newAnswerModel returns the language model for form questions, nil without an API key. serve reaches the API only
// through the egress proxy.
func newAnswerModel(cfg config.Config, logger *slog.Logger) (answers.Model, error) {
	if cfg.AnthropicKey == "" {
		return nil, nil //nolint:nilnil // off is no error
	}
	hc := netguard.NewClient(netguard.ClientOptions{Proxy: cfg.EgressProxy, Timeout: time.Minute, HeaderTimeout: time.Minute})
	c, err := claude.New(claude.Options{Key: cfg.AnthropicKey.Reveal(), Model: cfg.AnswerModel, Effort: cfg.AnswerEffort,
		Fallbacks: cfg.AnswerFallbacks, HTTP: hc, Logger: logger})
	if err != nil {
		return nil, err
	}
	logger.Info("language model answers form questions", "model", cfg.AnswerModel, "effort", cfg.AnswerEffort, "proxy", cfg.EgressProxy != nil)
	return c, nil
}

// applied returns the employers the user has sent another application to.
func (d *answerDesk) applied(ctx context.Context, userID uuid.UUID) (map[uuid.UUID]string, error) {
	apps, err := d.apps.Pipeline(ctx, userID)
	if err != nil {
		return nil, err
	}
	out := map[uuid.UUID]string{}
	for _, a := range apps {
		switch a.State {
		case application.Submitted, application.Confirmed, application.Interview, application.Offer, application.Rejected:
			out[a.ID] = a.Company
		default:
		}
	}
	return out, nil
}

// knowledge collects all an answer to a form of the application may rest on.
func (d *answerDesk) knowledge(ctx context.Context, userID, appID uuid.UUID, applied map[uuid.UUID]string) (answers.Knowledge, error) {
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
	a, err := d.data.applicant(ctx, userID)
	if err != nil {
		return answers.Knowledge{}, err
	}
	return a.knowledge(job, st, appID.String(), applied), nil
}

// knowledge is what an answer to a form of a job may rest on; appKey names the application, empty before there is one.
func (a applicant) knowledge(job application.Job, st application.Settings, appKey string, applied map[uuid.UUID]string) answers.Knowledge {
	k := knowledgeOf(a.Profile, a.Preferences, a.work, a.edu, job)
	k.Mandate, k.Assist = st.Mandate != nil, st.Assist != nil
	for _, x := range profile.AnswersFor(a.answers, appKey) {
		k.Saved = append(k.Saved, answers.Saved{ID: x.ID.String(), Question: x.Question, Answer: x.Answer})
	}
	for id, company := range applied {
		if id.String() != appKey {
			k.Applied = append(k.Applied, company)
		}
	}
	return k
}

// knowledgeOf is what the profile and the job say.
func knowledgeOf(p profile.Profile, prefs profile.Preferences, work []profile.WorkExperience, edu []profile.EducationStation, job application.Job) answers.Knowledge {
	k := answers.Knowledge{Facts: facts(p, prefs), Skills: p.Skills, SkillYears: p.SkillYears, Settled: p.Settled, Certificates: p.Certifications,
		Job: answers.Job{Company: job.Company, Title: job.Title, Location: job.Location, Source: job.Source,
			Language: formLanguage(prefs.CoverLetterLang, job), Description: job.Description}}
	if prefs.Remote { // false may mean that nobody asked
		k.Facts["preferences.remote"] = "true"
	}
	if prefs.MinSalary > 0 {
		k.Facts["preferences.min_salary"] = strconv.Itoa(prefs.MinSalary)
	}
	if s := strings.TrimSpace(p.Summary); s != "" {
		k.Facts["profile.summary"] = s
	}
	for _, s := range p.Stories {
		k.Stories = append(k.Stories, answers.Story{Topic: s.Topic, Language: s.Language, Text: s.Text})
	}
	for _, l := range p.Languages {
		k.Languages = append(k.Languages, answers.Language{Name: l.Name, Level: l.Level})
	}
	for _, w := range work {
		k.Work = append(k.Work, answers.Station{Name: w.Company, Title: w.Title, Location: w.Location, Workplace: w.WorkplaceType, Start: w.StartDate,
			End: w.EndDate, Current: w.IsCurrent, Bullets: w.DescriptionBullets})
	}
	for _, e := range edu {
		k.Education = append(k.Education, answers.Station{Name: e.Institution, Start: e.StartDate, End: e.EndDate, Current: e.IsCurrent,
			Title: strings.TrimSpace(e.Degree + " " + e.FieldOfStudy), Degree: e.Degree, Field: e.FieldOfStudy, Grade: e.Grade})
	}
	return k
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
	applied, err := d.applied(ctx, userID)
	if err != nil {
		return nil, err
	}
	k, err := d.knowledge(ctx, userID, appID, applied)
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
	if err != nil || len(waiting) == 0 {
		return 0, err
	}
	applied, err := d.applied(ctx, userID)
	if err != nil {
		return 0, err
	}
	n := 0
	var errs []error
	for _, w := range waiting {
		if w.State != application.Parked || w.Stop != application.StopAnswers || !allFields(w.Questions) {
			continue
		}
		k, err := d.knowledge(ctx, userID, w.ID, applied)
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
