package app

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"log/slog"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/riverqueue/river"

	"github.com/1xxn/getafjob/internal/application"
	applicationstore "github.com/1xxn/getafjob/internal/application/adapters/pgstore"
	"github.com/1xxn/getafjob/internal/foresight"
	"github.com/1xxn/getafjob/internal/foresight/adapters/forms"
	foresightstore "github.com/1xxn/getafjob/internal/foresight/adapters/pgstore"
	"github.com/1xxn/getafjob/internal/platform/config"
	"github.com/1xxn/getafjob/internal/platform/crypto"
	"github.com/1xxn/getafjob/internal/platform/db"
	"github.com/1xxn/getafjob/internal/platform/db/dbtest"
	"github.com/1xxn/getafjob/internal/profile"
	profilestore "github.com/1xxn/getafjob/internal/profile/adapters/pgstore"
)

// boards answers for the Greenhouse API with invented forms: by job, the questions beside the usual ones.
type boards map[string][]string

func (b boards) GetJSON(_ context.Context, u string, out any) error {
	id, _, _ := strings.Cut(u[strings.LastIndex(u, "/")+1:], "?")
	extra, ok := b[id]
	if !ok {
		return foresight.ErrGone
	}
	q := func(label, name string) string {
		return fmt.Sprintf(`{"label":%q,"required":true,"fields":[{"name":%q,"type":"input_text"}]}`, label, name)
	}
	qs := []string{q("First Name", "first_name"), q("Email", "email")}
	for i, l := range extra {
		qs = append(qs, q(l, fmt.Sprintf("question_%d", i)))
	}
	return json.Unmarshal([]byte(`{"questions":[`+strings.Join(qs, ",")+`]}`), out)
}

func (boards) PostJSON(context.Context, string, any, any) error { return foresight.ErrGone }
func (boards) GetPage(context.Context, string) ([]byte, error)  { return nil, foresight.ErrGone }

func (b boards) job(t *testing.T, pool *pgxpool.Pool, u uuid.UUID, id string, score int, questions ...string) (jobID int64) {
	t.Helper()
	b[id] = questions
	if err := db.InSystemTx(t.Context(), pool, func(tx pgx.Tx) error {
		if err := tx.QueryRow(t.Context(), `INSERT INTO jobs (fingerprint, match_key, source, external_id, company, title, location, url, content_hash, first_seen, last_seen)
			VALUES ($1, $1, 'greenhouse:' || $1, $1, $1, 'Go Developer', 'Berlin, Germany', 'https://boards.greenhouse.io/x/jobs/' || $1, 'h', now(), now()) RETURNING id`, id).Scan(&jobID); err != nil {
			return err
		}
		_, err := tx.Exec(t.Context(), `INSERT INTO matches (user_id, job_id, score, decision, reasons, rules, computed_at) VALUES ($1, $2, $3, 'match', '[{"code": "title.exact"}]', 0, now())`, u, jobID, score)
		return err
	}); err != nil {
		t.Fatal(err)
	}
	return jobID
}

// The whole way without a language model: forms are read, checked against the profile, and the autopilot takes what it
// can answer alone although another job fits better. An answer brings that one next.
func TestAutopilotReadsBeforeItChooses(t *testing.T) {
	pool, ctx := dbtest.AppPool(t), t.Context()
	ring, err := crypto.NewKeyring(config.Secret(base64.RawURLEncoding.EncodeToString(bytes.Repeat([]byte{7}, 32))), "")
	if err != nil {
		t.Fatal(err)
	}
	env := crypto.NewEnvelope(ring, pool)
	var u uuid.UUID
	if err := db.InSystemTx(ctx, pool, func(tx pgx.Tx) error {
		return tx.QueryRow(ctx, "INSERT INTO users (email) VALUES ('max@example.org') RETURNING id").Scan(&u)
	}); err != nil {
		t.Fatal(err)
	}
	pstore, astore := profilestore.New(pool), applicationstore.New(pool).WithSealer(env)
	profiles, items := profile.NewService(pstore, env), profile.NewItems(pstore, env)
	apps := application.NewService(astore)
	who := invented()
	if err := profiles.SaveProfile(ctx, u, who.Profile, 0); err != nil {
		t.Fatal(err)
	}
	if err := apps.SaveSettings(ctx, u, application.Settings{Level: application.LevelAutonomous, MinScore: 60, DailyLimit: 1, Mandate: new(time.Now())}); err != nil {
		t.Fatal(err)
	}
	desk := newAnswerDesk(pool, env, runData{profiles: profiles, items: items, docs: profile.NewDocuments(pstore, nil, env), stations: profile.NewStations(pstore, env),
		jobs: astore, apps: astore, now: time.Now}, apps, nil, nil)
	web := boards{}
	const duty = "How often were you on call in your last job?"
	asks := web.job(t, pool, u, "101", 98, duty)
	ready := web.job(t, pool, u, "102", 75)
	svc := foresight.NewService(foresight.Parts{Store: foresightstore.New(pool), Reader: forms.New(web), Checker: desk, Sealer: env, Stopped: desk.stopped,
		Accounts: func(context.Context, uuid.UUID) (bool, error) { return false, nil }})
	if st, err := svc.ReadForms(ctx); err != nil || st.Read != 2 {
		t.Fatalf("%+v, %v", st, err)
	}
	w := &planWorker{userPlanner: &userPlanner{svc: apps, desk: desk, forms: svc, logger: slog.New(slog.DiscardHandler)}}
	plan := func() (jobs []int64) {
		t.Helper()
		if err := w.Work(ctx, &river.Job[PlanArgs]{Args: PlanArgs{UserID: u}}); err != nil {
			t.Fatal(err)
		}
		list, err := apps.QueueItems(ctx, u)
		if err != nil {
			t.Fatal(err)
		}
		for _, x := range list {
			jobs = append(jobs, x.JobID)
		}
		return jobs
	}
	if got := plan(); !slices.Equal(got, []int64{ready}) {
		t.Fatalf("chose %v, want %d, not %d with its open question", got, ready, asks)
	}
	un, err := svc.Unlocks(ctx, u, 3)
	if err != nil || len(un) != 1 || un[0].Question.Label != duty || un[0].Jobs != 1 {
		t.Fatalf("unlocks %+v, %v", un, err)
	}
	if _, err := items.SaveAnswer(ctx, u, profile.Answer{Question: duty, Answer: "Once a month"}); err != nil {
		t.Fatal(err)
	}
	if err := apps.SkipJob(ctx, u, ready); err != nil {
		t.Fatal(err)
	}
	if got := plan(); !slices.Equal(got, []int64{asks}) {
		t.Fatalf("after the answer: %v, want %d", got, asks)
	}
	planned, err := svc.Planned(ctx, u)
	if err != nil || len(planned) != 1 || planned[0].Standing != foresight.Ready {
		t.Errorf("planned %+v, %v", planned, err)
	}
	entries, err := svc.Preview(ctx, u, asks)
	if err != nil || !slices.ContainsFunc(entries, func(e foresight.Entry) bool { return e.Label == duty && e.Value == "Once a month" }) {
		t.Errorf("preview %+v, %v", entries, err)
	}
}
