package app

import (
	"cmp"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"slices"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/riverqueue/river"
	"github.com/riverqueue/river/rivertype"

	"github.com/1xxn/getafjob/internal/answers"
	"github.com/1xxn/getafjob/internal/application"
	"github.com/1xxn/getafjob/internal/discovery"
	"github.com/1xxn/getafjob/internal/discovery/adapters/sources"
	"github.com/1xxn/getafjob/internal/foresight"
	"github.com/1xxn/getafjob/internal/foresight/adapters/forms"
	foresightstore "github.com/1xxn/getafjob/internal/foresight/adapters/pgstore"
	"github.com/1xxn/getafjob/internal/gateway"
	"github.com/1xxn/getafjob/internal/platform/buildinfo"
	"github.com/1xxn/getafjob/internal/platform/crypto"
	"github.com/1xxn/getafjob/internal/profile"
	"github.com/1xxn/getafjob/internal/runner/browser"
)

// newForesight returns the service that reads forms ahead. Without a client it reads none, for serve.
func newForesight(pool *pgxpool.Pool, env *crypto.Envelope, desk *answerDesk, client *sources.Client) *foresight.Service {
	return foresight.NewService(foresight.Parts{Store: foresightstore.New(pool), Reader: forms.New(formFetcher{client}), Checker: desk, Sealer: env,
		Stopped: desk.stopped, Accounts: func(ctx context.Context, userID uuid.UUID) (bool, error) {
			st, err := desk.apps.Settings(ctx, userID)
			return st.Accounts, err
		}})
}

// formSink keeps what runs see of forms, so that they are known for the next user.
type formSink struct{ svc *foresight.Service }

func (f formSink) FormSeen(ctx context.Context, jobID int64, state string, fields []gateway.FormField) error {
	out := make([]foresight.Field, len(fields))
	for i, x := range fields {
		out[i] = foresight.Field(x)
	}
	return f.svc.FormSeen(ctx, jobID, state, out)
}

// formFetcher asks for forms through the crawler's polite client, without retries and behind its own requests.
type formFetcher struct{ client *sources.Client }

const formSource = "forms" // names the requests in errors

func (f formFetcher) GetJSON(ctx context.Context, u string, out any) error {
	return fetchError(f.client.Once().GetJSON(sources.Background(ctx), formSource, u, nil, nil, out))
}

func (f formFetcher) PostJSON(ctx context.Context, u string, body, out any) error {
	return fetchError(f.client.Once().PostJSON(sources.Background(ctx), formSource, u, nil, body, out))
}

func (f formFetcher) GetPage(ctx context.Context, u string) ([]byte, error) {
	b, _, err := f.client.Once().GetPage(sources.Background(ctx), formSource, u)
	return b, fetchError(err)
}

// fetchError tells a site that refuses and a page that is gone from other trouble.
func fetchError(err error) error {
	var se *discovery.SourceError
	if !errors.As(err, &se) {
		return err
	}
	switch se.Code {
	case discovery.BotCheck, discovery.SitePaused, "http_403", "http_429":
		return fmt.Errorf("%w: %w", foresight.ErrRefused, err)
	case discovery.SiteBusy:
		return foresight.ErrBusy
	case "http_404", "http_410":
		return foresight.ErrGone
	}
	return err
}

// ahead checks the forms of one user before a run, on what formDesk loaded.
type ahead struct {
	*formDesk
	basis string
}

var _ foresight.Applicant = ahead{}

// Applicant implements foresight.Checker.
func (d *answerDesk) Applicant(ctx context.Context, userID uuid.UUID) (foresight.Applicant, error) {
	f, err := d.forms(ctx, userID)
	if err != nil {
		return nil, err
	}
	return ahead{formDesk: f, basis: f.fingerprint(time.Now())}, nil
}

// fingerprint names everything the answers rest on, and the rules themselves: a new version of the program checks anew.
// Some answers change with the calendar, so a month does too.
func (f *formDesk) fingerprint(now time.Time) string {
	h := sha256.New()
	build := buildinfo.Get()
	e := json.NewEncoder(h)
	_ = e.Encode([]string{build.Version, build.Commit, now.Format("2006-01")})
	_ = e.Encode([]any{f.who.Profile, f.who.Preferences, f.who.texts, f.st.Mandate != nil})
	for _, x := range f.who.answers {
		_ = e.Encode([]string{x.ID.String(), x.Question, x.Answer, x.Application})
	}
	for _, x := range f.who.docs {
		_ = e.Encode([]string{x.ID.String(), x.Kind, x.Language, x.Name})
	}
	_ = e.Encode([]any{f.who.work, f.who.edu})
	if f.who.desk != nil {
		_ = e.Encode(f.who.desk.Options)
	}
	return hex.EncodeToString(h.Sum(nil)[:16])
}

// Basis implements foresight.Applicant.
func (a ahead) Basis() string { return a.basis }

// Fit implements foresight.Applicant.
func (a ahead) Fit(ctx context.Context, j foresight.Job, fields []foresight.Field) (foresight.Fit, error) {
	fit, err := a.fit(ctx, jobOf(j), browserFields(fields))
	out := foresight.Fit{Misfit: fit.Misfit}
	for _, q := range fit.Open {
		out.Open = append(out.Open, foresight.Question(q))
	}
	return out, err
}

// Preview implements foresight.Applicant.
func (a ahead) Preview(ctx context.Context, j foresight.Job, fields []foresight.Field) ([]foresight.Entry, error) {
	filled, err := a.fill(ctx, jobOf(j), browserFields(fields))
	if err != nil {
		return nil, err
	}
	var out []foresight.Entry
	for i, f := range fields {
		id := fmt.Sprintf("0-%d", i)
		v, ok := filled.values[id]
		if !ok {
			continue
		}
		e := foresight.Entry{Label: f.Label, Value: cmp.Or(v.Text, strings.Join(v.Files, ", ")), Source: v.Source}
		if x := filled.found[id]; x != nil {
			e.Source, e.Basis = string(x.Method), x.Basis
		}
		out = append(out, e)
	}
	return out, nil
}

// Covers implements foresight.Applicant: q counts as answered, and the ways that find saved answers again look at the
// others.
func (a ahead) Covers(ctx context.Context, q foresight.Question, others []foresight.Question) []bool {
	out := make([]bool, len(others))
	if answers.JobBound(q.Label) {
		return out
	}
	// Comparing is slow, and what shares hardly a word never means the same.
	var qs []answers.Question
	var at []int
	for i, o := range others {
		if foresight.Closeness(q.Label, o.Label) >= 0.2 {
			qs, at = append(qs, answers.Question(o)), append(at, i)
		}
		out[i] = foresight.SameWords(q, o)
	}
	k := answers.Knowledge{Saved: []answers.Saved{{Question: q.Label, Answer: sample(q)}}}
	var again []answers.Solver
	for _, s := range a.desk.svc.Local() {
		switch s.(type) {
		case answers.Same, answers.Similar:
			again = append(again, s)
		}
	}
	found, _ := answers.Solve(ctx, again, k, qs)
	for i, x := range found {
		out[at[i]] = out[at[i]] || x != nil
	}
	return out
}

// sample is an answer the question could have.
func sample(q foresight.Question) string {
	switch {
	case len(q.Options) > 0:
		return q.Options[0]
	case strings.Contains(q.Input, "checkbox"), q.Input == "aria_radio":
		return "Yes"
	case q.Input == "textarea" || q.Input == "richtext":
		return "Words of the user" // not carried into another language
	}
	return "1"
}

// closeQuestion is how many of its words a question shares with an earlier one for that answer to be a suggestion.
const closeQuestion = 0.5

// Suggest implements foresight.Applicant: the answer to the closest earlier question, else what would be true if the
// profile were complete and the stories drafted from it confirmed.
func (a ahead) Suggest(q foresight.Question) string {
	best, out := closeQuestion, ""
	for _, x := range a.who.answers {
		if s := foresight.Closeness(q.Label, x.Question); s >= best && (len(q.Options) == 0 || slices.Contains(q.Options, x.Answer)) {
			best, out = s, x.Answer
		}
	}
	if out != "" {
		return out
	}
	who := a.who
	who.Profile.Settled = true
	job := application.Job{Title: q.Label} // for the language
	for _, s := range profile.DraftStories(who.Profile, who.Preferences.Titles, who.work, who.edu, formLanguage("", job)) {
		if !slices.ContainsFunc(who.Profile.Stories, func(o profile.Story) bool { return o.Topic == s.Topic && o.Language == s.Language }) {
			who.Profile.SetStory(s)
		}
	}
	found, _ := answers.Solve(context.Background(), a.desk.svc.Local(), who.knowledge(job, a.st, "", nil), []answers.Question{answers.Question(q)})
	if found[0] == nil {
		return ""
	}
	return found[0].Value
}

func jobOf(j foresight.Job) application.Job {
	return application.Job{ID: j.ID, Source: j.Source, Company: j.Company, Title: j.Title, Location: j.Location, URL: j.URL, Apply: j.ApplyURL, Description: j.Description}
}

// browserFields is a form as the runner would see it.
func browserFields(fields []foresight.Field) []browser.Field {
	out := make([]browser.Field, len(fields))
	for i, f := range fields {
		out[i] = browser.Field{Kind: f.Kind, Label: f.Label, Required: f.Required, InputType: f.InputType, Name: f.Name, HTMLID: f.HTMLID, Hint: f.Hint,
			Section: f.Section, Multiple: f.Multiple, MaxLength: f.MaxLength}
		for _, o := range f.Options {
			out[i].Options = append(out[i].Options, browser.Option{Label: o, Value: o})
		}
	}
	return out
}

// stopped lists the questions of the user's applications that stopped for them: an answer lets them go on.
func (d *answerDesk) stopped(ctx context.Context, userID uuid.UUID) ([]foresight.Asked, error) {
	waiting, err := d.apps.Waiting(ctx, userID)
	if err != nil {
		return nil, err
	}
	var out []foresight.Asked
	for _, w := range waiting {
		if !allFields(w.Questions) || w.Stop != application.StopAnswers && w.State != application.NeedsInput {
			continue
		}
		a := foresight.Asked{JobID: w.JobID, Company: w.Company, Score: 100} // they are on their way already
		for _, q := range deskQuestions(w.Questions) {
			a.Open = append(a.Open, foresight.Question(q))
		}
		out = append(out, a)
	}
	return out, nil
}

// FormsArgs reads the forms of jobs that agents could choose.
type FormsArgs struct{}

// Kind implements river.JobArgs.
func (FormsArgs) Kind() string { return "forms" }

// InsertOpts: at most one reading waits or runs.
func (FormsArgs) InsertOpts() river.InsertOpts {
	return river.InsertOpts{MaxAttempts: 2, UniqueOpts: river.UniqueOpts{ByState: []rivertype.JobState{rivertype.JobStateAvailable,
		rivertype.JobStatePending, rivertype.JobStateRunning, rivertype.JobStateRetryable, rivertype.JobStateScheduled}}}
}

type formsWorker struct {
	river.WorkerDefaults[FormsArgs]
	svc    *foresight.Service
	logger *slog.Logger
}

func (w *formsWorker) Timeout(*river.Job[FormsArgs]) time.Duration { return 20 * time.Minute }

func (w *formsWorker) Work(ctx context.Context, _ *river.Job[FormsArgs]) error {
	st, err := w.svc.ReadForms(ctx)
	if st == (foresight.ReadStats{}) {
		return err
	}
	w.logger.InfoContext(ctx, "forms read", "read", st.Read, "known", st.Known, "failed", st.Failed, "refused", st.Refused)
	if c, cerr := river.ClientFromContextSafely[pgx.Tx](ctx); cerr == nil {
		if _, err := c.Insert(ctx, PlanRoundArgs{}, nil); err != nil {
			w.logger.WarnContext(ctx, "planner not queued", "err", err)
		}
	}
	return err
}

// readingFor reports a user whose jobs are better chosen in a moment: their forms are being read and none is ready yet.
func readingFor(pool *pgxpool.Pool, svc *foresight.Service) func(context.Context, uuid.UUID) (bool, error) {
	return func(ctx context.Context, userID uuid.UUID) (bool, error) {
		var on bool
		if err := pool.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM river_job WHERE kind = 'forms' AND state IN ('available', 'running'))`).Scan(&on); err != nil || !on {
			return false, err
		}
		return svc.Undecided(ctx, userID)
	}
}

// either reports whether one of the checks holds.
func either(checks ...func(context.Context, uuid.UUID) (bool, error)) func(context.Context, uuid.UUID) (bool, error) {
	return func(ctx context.Context, userID uuid.UUID) (bool, error) {
		for _, c := range checks {
			if on, err := c(ctx, userID); err != nil || on {
				return on, err
			}
		}
		return false, nil
	}
}
