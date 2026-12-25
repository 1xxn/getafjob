package pgstore_test

import (
	"context"
	"errors"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/1xxn/getafjob/internal/foresight"
	"github.com/1xxn/getafjob/internal/foresight/adapters/pgstore"
	"github.com/1xxn/getafjob/internal/platform/db"
	"github.com/1xxn/getafjob/internal/platform/db/dbtest"
)

// world is a small index with users, and the parts of the service played by the test.
type world struct {
	t     *testing.T
	pool  *pgxpool.Pool
	store *pgstore.Store
	svc   *foresight.Service
	now   time.Time

	mu    sync.Mutex
	forms map[string][]foresight.Field // by title
	fails map[string]error
	asked []string
	known map[string]bool // questions the user has an answer to
	basis string
	fits  int
}

func (w *world) Plan(j foresight.Job) (string, foresight.State) {
	switch {
	case strings.HasPrefix(j.Title, "wall"):
		return "", foresight.Blocked
	case strings.HasPrefix(j.Title, "account"):
		return "", foresight.Account
	case strings.HasPrefix(j.Title, "none"):
		return "", foresight.None
	}
	return j.Company, ""
}

func (w *world) Fields(_ context.Context, j foresight.Job) ([]foresight.Field, error) {
	w.mu.Lock()
	defer w.mu.Unlock()
	w.asked = append(w.asked, j.Title)
	return w.forms[j.Title], w.fails[j.Title]
}

func (w *world) Applicant(context.Context, uuid.UUID) (foresight.Applicant, error) { return w, nil }
func (w *world) Basis() string                                                     { return w.basis }

func (w *world) Fit(_ context.Context, _ foresight.Job, fields []foresight.Field) (foresight.Fit, error) {
	w.mu.Lock()
	defer w.mu.Unlock()
	w.fits++
	var f foresight.Fit
	for _, x := range fields {
		if x.Label == "Only for students" {
			f.Misfit = "student"
		}
		if x.Required && !w.known[x.Label] {
			f.Open = append(f.Open, foresight.Question{Label: x.Label, Input: x.Kind, Options: x.Options, Required: true})
		}
	}
	return f, nil
}

func (w *world) Preview(context.Context, foresight.Job, []foresight.Field) ([]foresight.Entry, error) {
	return []foresight.Entry{{Label: "Name", Value: "Max Mustermann", Source: "profile.personal.full_name"}}, nil
}

func (w *world) Covers(_ context.Context, q foresight.Question, others []foresight.Question) []bool {
	out := make([]bool, len(others))
	for i, o := range others {
		out[i] = foresight.Closeness(q.Label, o.Label) > 0.6
	}
	return out
}

func (w *world) Suggest(foresight.Question) string { return "" }

func (w *world) Seal(_ context.Context, _ uuid.UUID, _ string, b []byte) ([]byte, error) {
	return append([]byte("sealed:"), b...), nil
}

func (w *world) Open(_ context.Context, _ uuid.UUID, _ string, b []byte) ([]byte, error) {
	return b[7:], nil
}

func newWorld(t *testing.T) *world {
	pool := dbtest.AppPool(t)
	w := &world{t: t, pool: pool, store: pgstore.New(pool), now: time.Date(2026, 12, 28, 9, 0, 0, 0, time.UTC), forms: map[string][]foresight.Field{},
		fails: map[string]error{}, known: map[string]bool{"Name": true}, basis: "one"}
	w.svc = foresight.NewService(foresight.Parts{Store: w.store, Reader: w, Checker: w, Sealer: w,
		Accounts: func(context.Context, uuid.UUID) (bool, error) { return false, nil }}).WithClock(func() time.Time { return w.now })
	return w
}

func (w *world) exec(sql string, args ...any) {
	w.t.Helper()
	if err := db.InSystemTx(w.t.Context(), w.pool, func(tx pgx.Tx) error { _, err := tx.Exec(w.t.Context(), sql, args...); return err }); err != nil {
		w.t.Fatal(err)
	}
}

func (w *world) user(email, level string) (id uuid.UUID) {
	w.t.Helper()
	if err := db.InSystemTx(w.t.Context(), w.pool, func(tx pgx.Tx) error {
		return tx.QueryRow(w.t.Context(), "INSERT INTO users (email) VALUES ($1) RETURNING id", email).Scan(&id)
	}); err != nil {
		w.t.Fatal(err)
	}
	w.exec("INSERT INTO autonomy_settings (user_id, level, min_score, daily_limit, updated_at) VALUES ($1, $2, 60, 10, $3)", id, level, w.now)
	return id
}

// job adds a posting that fits the user, with the labels of its required questions.
func (w *world) job(u uuid.UUID, title string, score int, labels ...string) (id int64) {
	w.t.Helper()
	if err := db.InSystemTx(w.t.Context(), w.pool, func(tx pgx.Tx) error {
		return tx.QueryRow(w.t.Context(), `INSERT INTO jobs (fingerprint, match_key, source, external_id, company, title, url, content_hash, first_seen, last_seen)
			VALUES ($1, $1, 'greenhouse:x', $1, $2, $3, 'https://jobs.example.org/' || $1, 'v1', $4, $4) RETURNING id`, uuid.NewString(), strings.Fields(title)[0]+" GmbH", title, w.now).Scan(&id)
	}); err != nil {
		w.t.Fatal(err)
	}
	w.match(u, id, score, `[{"code": "title.exact", "points": 40}, {"code": "skills.fit", "points": 10, "params": {"have": "Go", "missing": "Rust, Kafka", "more": "Redis"}}]`)
	fields := []foresight.Field{{Label: "Name", Kind: "text", Required: true}, {Label: "Hobbies", Kind: "text"}}
	for _, l := range labels {
		fields = append(fields, foresight.Field{Label: l, Kind: "text", Required: true})
	}
	w.forms[title] = fields
	return id
}

func (w *world) match(u uuid.UUID, id int64, score int, reasons string) {
	w.t.Helper()
	w.exec("INSERT INTO matches (user_id, job_id, score, decision, reasons, rules, computed_at) VALUES ($1, $2, $3, 'match', $4, 0, $5)", u, id, score, reasons, w.now)
}

func (w *world) read() foresight.ReadStats {
	w.t.Helper()
	w.asked = nil
	st, err := w.svc.ReadForms(w.t.Context())
	if err != nil {
		w.t.Fatal(err)
	}
	return st
}

func must[T any](t *testing.T) func(T, error) T {
	return func(v T, err error) T {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
		return v
	}
}

func TestOutlook(t *testing.T) {
	w, ctx := newWorld(t), t.Context()
	u, other := w.user("max@example.org", "autonomous"), w.user("erika@example.org", "suggest")
	w.job(u, "ready one", 90)
	w.job(u, "asks one", 95, "Were you ever on call at work?")
	w.job(u, "asks two", 85, "Were you ever on call at work? *", "What is your favorite editor?")
	w.job(u, "student", 88, "Only for students")
	w.job(u, "wall", 91)
	w.job(u, "wall weak", 65)
	w.job(u, "none", 82)
	w.job(u, "weak", 40)
	quiet := w.job(other, "nobody runs", 99) // Erika's agent is off: her jobs cost no request
	if on := must[bool](t)(w.svc.Undecided(ctx, u)); !on {
		t.Error("forms nobody looked at, yet the user is decided")
	}
	if st := w.read(); st != (foresight.ReadStats{Read: 4, Known: 3}) || slices.Contains(w.asked, "nobody runs") || slices.Contains(w.asked, "weak") {
		t.Fatalf("read %+v: %v", st, w.asked)
	}
	if st := w.read(); st != (foresight.ReadStats{}) {
		t.Errorf("read again: %+v", st)
	}
	if n := must[int](t)(w.svc.Refresh(ctx, u)); n != 4 {
		t.Errorf("checked %d", n)
	}
	if n := must[int](t)(w.svc.Refresh(ctx, u)); n != 0 || w.fits != 4 {
		t.Errorf("checked %d again", n)
	}
	want := foresight.Outlook{Ready: 1, Unknown: 1, Waiting: 2, Misfit: 1, ByHand: 1}
	if got := must[foresight.Outlook](t)(w.svc.Outlook(ctx, u)); got != want {
		t.Errorf("outlook %+v, want %+v", got, want)
	}
	if on := must[bool](t)(w.svc.Undecided(ctx, u)); on {
		t.Error("undecided with a ready job")
	}
	if l := must[[]foresight.Candidate](t)(w.svc.LeftOut(ctx, u, 10)); len(l) != 1 || l[0].Misfit != "student" {
		t.Errorf("left out %+v", l)
	}
	if l := must[[]foresight.Candidate](t)(w.svc.ByHand(ctx, u, 10)); len(l) != 1 || l[0].Title != "wall" {
		t.Errorf("by hand %+v", l)
	}
	// One answer opens the first job; the second asks one more.
	un := must[[]foresight.Unlock](t)(w.svc.Unlocks(ctx, u, 5))
	if len(un) != 2 || un[0].Jobs != 1 || un[0].Asked != 2 || !slices.Equal(un[0].Companies, []string{"asks GmbH"}) || un[1].Jobs != 0 {
		t.Fatalf("unlocks %+v", un)
	}
	if err := w.svc.Dismiss(ctx, u, un[0].Key); err != nil {
		t.Fatal(err)
	}
	if un := must[[]foresight.Unlock](t)(w.svc.Unlocks(ctx, u, 5)); len(un) != 1 || un[0].Question.Label != "What is your favorite editor?" {
		t.Errorf("after dismissing: %+v", un)
	}
	// The answer changes what the checks rest on.
	w.basis, w.known["Were you ever on call at work?"], w.known["Were you ever on call at work? *"] = "two", true, true
	if n := must[int](t)(w.svc.Refresh(ctx, u)); n != 4 {
		t.Errorf("checked %d after the answer", n)
	}
	if got := must[foresight.Outlook](t)(w.svc.Outlook(ctx, u)); got.Ready != 2 || got.Waiting != 1 {
		t.Errorf("outlook after the answer %+v", got)
	}
	// Nothing of one user reaches another.
	if got := must[foresight.Outlook](t)(w.svc.Outlook(ctx, other)); got != (foresight.Outlook{Unknown: 1}) {
		t.Errorf("Erika's outlook %+v", got)
	}
	if e := must[[]foresight.Entry](t)(w.svc.Preview(ctx, u, quiet-8)); len(e) != 1 {
		t.Errorf("preview %+v", e)
	}
	if _, err := w.svc.Preview(ctx, other, quiet); !errors.Is(err, foresight.ErrNotFound) {
		t.Errorf("preview of an unknown form: %v", err)
	}
	asks := must[[]foresight.SkillAsk](t)(w.svc.SkillAsks(ctx, u, 5))
	if len(asks) != 3 || asks[0].Jobs != 8 || !slices.ContainsFunc(asks, func(a foresight.SkillAsk) bool { return a.Name == "Redis" }) {
		t.Errorf("skill asks %+v", asks)
	}
}

func TestReading(t *testing.T) {
	w, ctx := newWorld(t), t.Context()
	u := w.user("max@example.org", "approve")
	a := w.job(u, "slow one", 90)
	w.job(u, "slow two", 80)
	b := w.job(u, "gone", 85)
	c := w.job(u, "picture", 84)
	w.fails["slow one"], w.fails["gone"], w.fails["picture"] = foresight.ErrRefused, foresight.ErrGone, foresight.ErrCheck
	if st := w.read(); st.Refused != 1 || st.Read != 2 || slices.Contains(w.asked, "slow two") {
		t.Fatalf("%+v: a site that refuses is left alone, asked %v", st, w.asked)
	}
	delete(w.fails, "slow one")
	if w.read(); len(w.asked) != 0 {
		t.Errorf("asked %v while the site rests", w.asked)
	}
	w.now = w.now.Add(4 * time.Hour)
	if st := w.read(); st.Read != 2 || !slices.Equal(w.asked, []string{"slow one", "slow two"}) {
		t.Errorf("after the rest %+v %v", st, w.asked)
	}
	for id, want := range map[int64]foresight.State{a: foresight.Read, b: foresight.None, c: foresight.Blocked} {
		if f := must[foresight.Form](t)(w.store.Form(ctx, id)); f.State != want {
			t.Errorf("%d is %s, want %s", id, f.State, want)
		}
	}
	// A changed posting is read again at once, an unchanged one after a week.
	w.exec("UPDATE jobs SET content_hash = 'v2' WHERE id = $1", a)
	if w.read(); !slices.Equal(w.asked, []string{"slow one"}) {
		t.Errorf("after a change %v", w.asked)
	}
	w.now = w.now.Add(8 * 24 * time.Hour)
	if w.read(); !slices.Contains(w.asked, "slow two") {
		t.Errorf("after a week %v", w.asked)
	}
}

func TestFormSeen(t *testing.T) {
	w, ctx := newWorld(t), t.Context()
	u := w.user("max@example.org", "approve")
	id, known := w.job(u, "none", 90), w.job(u, "read", 90, "Known question")
	w.read()
	page := func(labels ...string) (fs []foresight.Field) {
		for _, l := range labels {
			fs = append(fs, foresight.Field{Label: l, Kind: "text", Required: true})
		}
		return fs
	}
	labels := func(id int64) (out []string) {
		for _, f := range must[foresight.Form](t)(w.store.Form(ctx, id)).Fields {
			out = append(out, f.Label)
		}
		return out
	}
	for _, p := range [][]foresight.Field{page("Name"), page("Why us?", "Name"), page("Signed in as max@example.org")} {
		if err := w.svc.FormSeen(ctx, id, "read", p); err != nil {
			t.Fatal(err)
		}
	}
	if got := labels(id); !slices.Equal(got, []string{"Name", "Why us?", "Signed in as <email>"}) {
		t.Errorf("seen page by page: %v", got)
	}
	// What a run learned stays, also when the posting changes.
	w.exec("UPDATE jobs SET content_hash = 'v2' WHERE id = $1", id)
	w.now = w.now.Add(60 * 24 * time.Hour)
	w.read()
	if len(labels(id)) != 3 {
		t.Errorf("forgotten: %v", labels(id))
	}
	if err := w.svc.FormSeen(ctx, known, "read", page("Something else")); err != nil || slices.Contains(labels(known), "Something else") {
		t.Errorf("a form a reader knows was changed: %v, %v", labels(known), err)
	}
	if err := w.svc.FormSeen(ctx, known, "blocked", nil); err != nil {
		t.Fatal(err)
	}
	if f := must[foresight.Form](t)(w.store.Form(ctx, known)); f.State != foresight.Blocked {
		t.Errorf("a wall met by a run: %s", f.State)
	}
	if err := w.svc.FormSeen(ctx, 1<<40, "blocked", nil); !errors.Is(err, foresight.ErrNotFound) {
		t.Errorf("a job that is gone: %v", err)
	}
}

func TestPlannedAndQuestionADay(t *testing.T) {
	w, ctx := newWorld(t), t.Context()
	u := w.user("max@example.org", "approve")
	first, second, own := w.job(u, "ready one", 90), w.job(u, "none", 85), w.job(u, "chosen", 95)
	w.read()
	must[int](t)(w.svc.Refresh(ctx, u))
	at := w.now.Add(time.Hour)
	w.exec("INSERT INTO applications (user_id, job_id, state, start_at, created_at, updated_at) VALUES ($1, $2, 'queued', $4, $5, $5), ($1, $3, 'queued', $6, $5, $5)", u, first, second, at.Add(time.Hour), w.now, at)
	w.exec("INSERT INTO applications (user_id, job_id, state, wanted_at, urgent, created_at, updated_at) VALUES ($1, $2, 'queued', $3, true, $3, $3)", u, own, w.now)
	l := must[[]foresight.Planned](t)(w.svc.Planned(ctx, u))
	if len(l) != 2 || l[0].JobID != second || !l[0].Start.Equal(at) || l[0].Standing != foresight.Unknown || l[1].Standing != foresight.Ready || len(l[1].Reasons) != 2 {
		t.Errorf("planned %+v", l)
	}
	push := func() bool { return must[bool](t)(w.svc.MayPush(ctx, u)) }
	if !push() || push() {
		t.Error("more or less than one question a day")
	}
	w.now = w.now.Add(25 * time.Hour)
	if !push() {
		t.Error("no question on the next day")
	}
}
