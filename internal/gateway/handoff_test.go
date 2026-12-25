package gateway_test

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"connectrpc.com/connect/v2"
	"connectrpc.com/connect/v2/connecthttp"
	"github.com/google/uuid"

	"github.com/1xxn/getafjob/internal/application"
	"github.com/1xxn/getafjob/internal/gateway"
	runnerv1 "github.com/1xxn/getafjob/internal/gen/proto/runner/v1"
	"github.com/1xxn/getafjob/internal/gen/proto/runner/v1/runnerv1connect"
	"github.com/1xxn/getafjob/internal/portals"
)

const runToken = "run-token-0123456789abcdef0123456789abcdef0123"

// oneRun is a store with a single application in a run; the tests below need no database.
type oneRun struct {
	application.Store
	application.RunStore
	ref      application.RunRef
	app      application.App
	asked    []application.Question
	parked   map[uuid.UUID]string
	settings application.Settings
}

func (s *oneRun) UserByHomeRunnerToken(context.Context, []byte) (uuid.UUID, error) {
	return uuid.Nil, application.ErrNotFound
}
func (s *oneRun) RunByToken(context.Context, []byte) (application.RunRef, time.Time, *time.Time, error) {
	return s.ref, time.Now().Add(time.Hour), nil, nil
}
func (s *oneRun) Get(context.Context, uuid.UUID, uuid.UUID) (application.App, error) {
	return s.app, nil
}
func (s *oneRun) Apply(_ context.Context, _ uuid.UUID, _ application.App, c application.Change) error {
	s.app.State = c.To
	if qs, ok := c.Detail["questions"].([]application.Question); ok {
		s.asked = qs
	}
	return nil
}
func (s *oneRun) Questions(context.Context, uuid.UUID, uuid.UUID) ([]application.Question, error) {
	return s.asked, nil
}
func (s *oneRun) Settings(context.Context, uuid.UUID) (application.Settings, error) {
	return s.settings, nil
}
func (s *oneRun) PipelineApplications(context.Context, uuid.UUID) ([]application.PipelineApplication, error) {
	var out []application.PipelineApplication
	for id := range s.parked {
		out = append(out, application.PipelineApplication{ID: id, State: application.Parked})
	}
	return out, nil
}
func (s *oneRun) ParkReasons(context.Context, uuid.UUID) (map[uuid.UUID]string, error) {
	return s.parked, nil
}

type person struct{ here bool }

func (p *person) Here(uuid.UUID) bool { return p.here }

type runMail struct{}

func (runMail) RunData(context.Context, uuid.UUID, int64) (*runnerv1.Run, error) {
	return &runnerv1.Run{Profile: map[string]string{"personal.email": "max.mustermann@example.org"}}, nil
}
func (runMail) Document(context.Context, uuid.UUID, string) ([]byte, error) { return nil, nil }

type siteBook struct{ asked, worked []string }

func (b *siteBook) Account(_ context.Context, _ uuid.UUID, site, login string) (portals.SiteAccount, error) {
	b.asked = append(b.asked, site+" "+login)
	return portals.SiteAccount{Host: site, Login: login, Password: "secret"}, nil
}
func (b *siteBook) Works(_ context.Context, _ uuid.UUID, site string) error {
	b.worked = append(b.worked, site)
	return nil
}

type formBook struct {
	job    int64
	state  string
	fields []gateway.FormField
}

func (b *formBook) FormSeen(_ context.Context, job int64, state string, fields []gateway.FormField) error {
	b.job, b.state, b.fields = job, state, fields
	return nil
}

func single(t *testing.T, opts ...func(*gateway.Server)) (*oneRun, *gateway.Server, runnerv1connect.RunnerServiceClient) {
	t.Helper()
	ref := application.RunRef{RunID: uuid.New(), AppID: uuid.New(), UserID: uuid.New()}
	st := &oneRun{ref: ref, app: application.App{ID: ref.AppID, JobID: 7, State: application.Running}, parked: map[uuid.UUID]string{},
		settings: application.DefaultSettings}
	apps := application.NewService(st).WithOriginCheck(func(_ context.Context, job int64, origin string) bool {
		return job == 7 && (origin == "https://career5.successfactors.eu" || origin == "https://jobs.example.org")
	})
	srv := &gateway.Server{Runs: application.NewRuns(apps, st), Apps: apps, Data: runMail{}, Secret: secret,
		Logger: slog.New(slog.NewTextHandler(io.Discard, nil))}
	for _, o := range opts {
		o(srv)
	}
	mux := http.NewServeMux()
	srv.Mount(mux)
	hs := httptest.NewServer(mux)
	t.Cleanup(hs.Close)
	return st, srv, runnerv1connect.NewRunnerServiceClient(connect.NewClient(connecthttp.NewTransport(hs.Client(), hs.URL)))
}

func ask(t *testing.T, c runnerv1connect.RunnerServiceClient, kind, page string) *runnerv1.AskResponse {
	t.Helper()
	ctx := with(t.Context(), runToken)
	if _, err := c.Handoff(ctx, &runnerv1.HandoffRequest{}); err != nil {
		t.Fatal(err)
	}
	res, err := c.Ask(ctx, &runnerv1.AskRequest{Questions: []*runnerv1.Question{{Kind: kind, Label: kind}}, Page: page})
	if err != nil {
		t.Fatal(err)
	}
	return res
}

// While the user is away a check frees the browser at once, and they hear of the first one only.
func TestAwayUserFreesTheBrowser(t *testing.T) {
	p, notes, checks := &person{}, 0, 0
	st, srv, c := single(t, func(s *gateway.Server) {
		s.Presence = p
		s.Notify = func(context.Context, uuid.UUID, uuid.UUID) { notes++ }
		s.NotifyCheck = func(context.Context, uuid.UUID, uuid.UUID) { checks++ }
	})
	if !ask(t, c, "captcha", "https://jobs.example.org/apply").GetAway() || checks != 1 || notes != 0 {
		t.Fatalf("away: %d check notices, %d others", checks, notes)
	}
	st.app.State, st.parked[uuid.New()] = application.Running, "check: a check for humans on jobs.example.org"
	if !ask(t, c, "captcha", "https://jobs.example.org/apply").GetAway() || checks != 1 {
		t.Fatalf("the second check: %d notices", checks)
	}
	if res, err := c.Handoff(with(t.Context(), runToken), &runnerv1.HandoffRequest{Wait: true}); err != nil || !res.GetAway() {
		t.Fatalf("a run that waits for nobody: %v, %v", res, err)
	}
	p.here, st.app.State = true, application.Running
	if ask(t, c, "captcha", "https://jobs.example.org/apply").GetAway() || notes != 1 {
		t.Fatalf("with the user there: %d notices", notes)
	}
	if turns := srv.Turns(st.ref.UserID); len(turns) != 1 || turns[0].App != st.ref.AppID || turns[0].Kind != "captcha" {
		t.Fatalf("turns %+v", turns)
	}
	if turns := srv.Turns(uuid.New()); len(turns) != 0 {
		t.Fatalf("another user sees %+v", turns)
	}
}

// Codes and links from the mail go to the run that waits for them, and to no other.
func TestDeliverCodeAndLink(t *testing.T) {
	st, srv, c := single(t, func(s *gateway.Server) {
		s.Presence = &person{}
		s.ReadsMail = func(context.Context, uuid.UUID) bool { return true }
	})
	ctx, rc := t.Context(), with(t.Context(), runToken)
	u, app := st.ref.UserID, st.ref.AppID
	const page = "https://career5.successfactors.eu/careers?company=muster"
	if err := srv.DeliverCode(ctx, u, app, "123456"); !errors.Is(err, gateway.ErrNotWaiting) {
		t.Fatalf("no run: %v", err)
	}
	wait := func() *runnerv1.HandoffEvent {
		t.Helper()
		res, err := c.Handoff(rc, &runnerv1.HandoffRequest{Wait: true})
		if err != nil || len(res.GetEvents()) != 1 {
			t.Fatalf("events: %v, %v", res, err)
		}
		return res.GetEvents()[0]
	}
	// The mail answers this, so the run waits without the user.
	if ask(t, c, "confirm_link", page).GetAway() {
		t.Fatal("the run gave up on the mail")
	}
	if res, err := c.Handoff(rc, &runnerv1.HandoffRequest{Wait: true}); err != nil || res.GetAway() {
		t.Fatalf("waiting for the mail: %v, %v", res, err)
	}
	for _, bad := range []string{"https://evil.example.com/confirm", "http://career5.successfactors.eu/confirm", "https://max@career5.successfactors.eu/x", "javascript:alert(1)", ""} {
		if err := srv.DeliverLink(ctx, u, app, bad); !errors.Is(err, gateway.ErrNotWaiting) {
			t.Errorf("link %q: %v", bad, err)
		}
	}
	if err := srv.DeliverCode(ctx, u, app, "123456"); !errors.Is(err, gateway.ErrNotWaiting) {
		t.Fatalf("a code for a link: %v", err)
	}
	if err := srv.DeliverLink(ctx, uuid.New(), app, page+"&confirm=1"); !errors.Is(err, gateway.ErrNotWaiting) {
		t.Fatalf("another user: %v", err)
	}
	if err := srv.DeliverLink(ctx, u, app, page+"&confirm=1"); err != nil || st.app.State != application.Running {
		t.Fatalf("link: %v, state %s", err, st.app.State)
	}
	if ev := wait(); ev.GetOpenLink() != page+"&confirm=1" {
		t.Fatalf("event %v", ev)
	}
	ask(t, c, "security_code", page)
	if _, err := c.Handoff(rc, &runnerv1.HandoffRequest{Wait: true}); err != nil {
		t.Fatal(err)
	}
	if err := srv.DeliverCode(ctx, u, app, " 482913 "); err != nil {
		t.Fatal(err)
	}
	if ev := wait(); !ev.GetResume() || ev.GetAnswers()[0].GetAnswer() != "482913" {
		t.Fatalf("event %v", ev)
	}
}

// An account only with the user's permission and only for the site of the job.
func TestSiteAccount(t *testing.T) {
	book := &siteBook{}
	st, _, c := single(t, func(s *gateway.Server) { s.Accounts = book })
	ctx := with(t.Context(), runToken)
	get := func(page string, works bool) (*runnerv1.SiteAccountResponse, error) {
		return c.SiteAccount(ctx, &runnerv1.SiteAccountRequest{Page: page, Works: works})
	}
	const page = "https://career5.successfactors.eu/careers?company=muster&step=1"
	if _, err := get(page, false); codeOf(err) != connect.CodePermissionDenied {
		t.Fatalf("without permission: %v", err)
	}
	st.settings.Accounts = true
	if _, err := get("https://evil.example.com/login", false); codeOf(err) != connect.CodePermissionDenied {
		t.Fatalf("another site: %v", err)
	}
	if a, err := get(page, false); err != nil || a.GetLogin() != "max.mustermann@example.org" || a.GetPassword() != "secret" || a.GetKnown() {
		t.Fatalf("account: %v, %v", a, err)
	}
	if _, err := get(page, true); err != nil {
		t.Fatal(err)
	}
	if len(book.asked) != 1 || book.asked[0] != "career5.successfactors.eu/muster max.mustermann@example.org" || len(book.worked) != 1 {
		t.Fatalf("asked %v, worked %v", book.asked, book.worked)
	}
}

func TestReportForm(t *testing.T) {
	book := &formBook{}
	_, _, c := single(t, func(s *gateway.Server) { s.Forms = book })
	ctx := with(t.Context(), runToken)
	if _, err := c.ReportForm(ctx, &runnerv1.ReportFormRequest{State: "read", Fields: []*runnerv1.FormField{
		{Kind: "select", Label: strings.Repeat("a", 2000), Options: []string{"Ja", "Nein"}, Required: true},
	}}); err != nil {
		t.Fatal(err)
	}
	if book.job != 7 || book.state != "read" || len(book.fields) != 1 || len(book.fields[0].Label) != 1000 || !book.fields[0].Required || len(book.fields[0].Options) != 2 {
		t.Fatalf("kept %+v", book)
	}
	if _, err := c.ReportForm(ctx, &runnerv1.ReportFormRequest{State: "open"}); codeOf(err) != connect.CodeInvalidArgument {
		t.Fatalf("unknown state: %v", err)
	}
}
