package web

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/1xxn/getafjob/internal/application"
	"github.com/1xxn/getafjob/internal/identity"
	"github.com/1xxn/getafjob/internal/portals"
	"github.com/1xxn/getafjob/internal/profile"
	"github.com/1xxn/getafjob/internal/tracking"
	"github.com/1xxn/getafjob/internal/web/views"
)

func settingsServer(st *fakeAppStore, f views.Features) *Server {
	return &Server{Profile: profile.NewService(&fakeProfileStore{}, plainSealer{}), Apps: application.NewService(st), Features: f, Logger: slog.Default()}
}

// with sets what the page middleware puts into the request.
func with(f views.Features, h func(http.ResponseWriter, *http.Request, *identity.User)) func(http.ResponseWriter, *http.Request, *identity.User) {
	return func(w http.ResponseWriter, r *http.Request, u *identity.User) {
		h(w, r.WithContext(views.WithFeatures(r.Context(), f)), u)
	}
}

func applyValues(change map[string]string) url.Values {
	f := url.Values{"mode": {"alone"}, "daily_limit": {"7"}, "fit": {"strong"}, "mandate": {"on"}}
	for k, v := range change {
		if f.Set(k, v); v == "" {
			f.Del(k)
		}
	}
	return f
}

// How the agent applies: the way, the limit, how picky, and the permission with its time. Without the permission it
// does not start, and taking it back stops the agent.
func TestApplySave(t *testing.T) {
	u := &identity.User{ID: uuid.New()}
	st := &fakeAppStore{userID: u.ID, settings: &application.Settings{Level: application.LevelSuggest, MinScore: 60, DailyLimit: 10, RunnerChoice: application.RunnerHomeRunner}}
	srv := settingsServer(st, views.Features{})
	if rec := postForm(srv.applySave, u, applyValues(map[string]string{"mandate": ""}), nil); rec.Code != http.StatusUnprocessableEntity || st.settings.On() ||
		!strings.Contains(rec.Body.String(), "Without this I cannot apply for you.") {
		t.Fatalf("without permission: %d %+v", rec.Code, st.settings)
	}
	if rec := postForm(srv.applySave, u, applyValues(nil), nil); rec.Code != http.StatusSeeOther || rec.Header().Get("Location") != "/settings/apply" {
		t.Fatalf("save: %d %s", rec.Code, rec.Header().Get("Location"))
	}
	if got := *st.settings; got.Level != application.LevelAutonomous || got.DailyLimit != 7 || got.MinScore != strongFit || got.Mandate == nil || got.RunnerChoice != application.RunnerHomeRunner {
		t.Fatalf("settings = %+v", got)
	}
	since := *st.settings.Mandate
	postForm(srv.applySave, u, applyValues(map[string]string{"mode": "each"}), nil)
	if st.settings.Level != application.LevelApprove || !st.settings.Mandate.Equal(since) {
		t.Fatalf("the permission lost its time: %+v", st.settings)
	}
	for _, bad := range []map[string]string{{"mode": "whatever"}, {"daily_limit": "0"}, {"daily_limit": "many"}} {
		if rec := postForm(srv.applySave, u, applyValues(bad), nil); rec.Code != http.StatusUnprocessableEntity {
			t.Errorf("%v: %d", bad, rec.Code)
		}
	}
	if rec := postForm(srv.applySave, u, applyValues(map[string]string{"mandate": ""}), nil); rec.Code != http.StatusSeeOther || st.settings.On() || st.settings.Mandate != nil {
		t.Fatalf("taken back: %d %+v", rec.Code, st.settings)
	}
}

// "Show me the first ones": every look counts, and after the last one the agent sends alone.
func TestFirstLooks(t *testing.T) {
	u := &identity.User{ID: uuid.New()}
	asked := time.Now()
	st := &fakeAppStore{userID: u.ID, app: application.App{ID: uuid.New(), State: application.Parked, ApprovalAsked: &asked, ApprovalReasons: []application.Reason{application.ReasonFirstLook}}}
	srv := settingsServer(st, views.Features{})
	first := applyValues(map[string]string{"mode": "first"})
	postForm(srv.applySave, u, first, nil)
	if st.settings.FirstLook != firstLooks || st.settings.Level != application.LevelAutonomous {
		t.Fatalf("%+v", st.settings)
	}
	id := map[string]string{"id": st.app.ID.String()}
	postForm(srv.appDo(srv.appSend, "flash.apps.sending"), u, nil, id)
	if st.settings.FirstLook != firstLooks-1 {
		t.Fatalf("after a look %d are left", st.settings.FirstLook)
	}
	postForm(srv.applySave, u, first, nil) // saving another part of the form does not start the count again
	if st.settings.FirstLook != firstLooks-1 {
		t.Fatalf("saved again: %d are left", st.settings.FirstLook)
	}
	st.app.State = application.Parked
	postForm(srv.appDo(srv.appSkip, "flash.apps.skipped"), u, nil, id) // leaving one out is a look as well
	if st.settings.FirstLook != firstLooks-2 {
		t.Fatalf("after leaving one out %d are left", st.settings.FirstLook)
	}
	postForm(srv.applySave, u, applyValues(map[string]string{"mode": "alone"}), nil)
	if st.settings.FirstLook != 0 {
		t.Fatal("sending alone still waits for looks")
	}
}

// Accounts at employers are a tick of their own and never go without the permission to apply.
func TestAccountsAtEmployers(t *testing.T) {
	u := &identity.User{ID: uuid.New()}
	st := &fakeAppStore{userID: u.ID}
	srv := settingsServer(st, views.Features{})
	postForm(srv.applySave, u, applyValues(nil), nil)
	if st.settings.Accounts {
		t.Fatal("allowed without a tick")
	}
	if rec := postForm(srv.accountsAllow, u, url.Values{"back": {"/"}}, nil); rec.Header().Get("Location") != "/" || !st.settings.Accounts {
		t.Fatalf("one tap: %s %+v", rec.Header().Get("Location"), st.settings)
	}
	postForm(srv.applySave, u, applyValues(map[string]string{"mandate": "", "accounts": "on"}), nil)
	if st.settings.Accounts {
		t.Fatal("accounts stay allowed without the permission to apply")
	}
	if rec := postForm(srv.accountsAllow, u, url.Values{"back": {"/"}}, nil); rec.Header().Get("Location") != "/settings/apply" || st.settings.Accounts {
		t.Fatalf("allowed without the permission: %s", rec.Header().Get("Location"))
	}
}

// topic is the page of one topic of the settings.
func topic(s *Server, name string) func(http.ResponseWriter, *http.Request, *identity.User) {
	return func(w http.ResponseWriter, r *http.Request, u *identity.User) {
		r.SetPathValue("topic", name)
		s.settingsTopic(w, r, u)
	}
}

// The language model is a permission of its own, asked only where there is one.
func TestApplyAssist(t *testing.T) {
	u := &identity.User{ID: uuid.New()}
	st := &fakeAppStore{userID: u.ID, settings: &application.Settings{Level: application.LevelAutonomous, MinScore: 60, DailyLimit: 10}}
	srv := settingsServer(st, views.Features{})
	asks := func() bool {
		return strings.Contains(getPage(topic(srv, "apply"), u, "/settings/apply", nil).Body.String(), `name="assist"`)
	}
	postForm(srv.applySave, u, applyValues(map[string]string{"assist": "on"}), nil)
	if asks() || st.settings.Assist != nil {
		t.Fatal("asks without a model")
	}
	srv.Public.Legal.Model = true
	postForm(srv.applySave, u, applyValues(nil), nil)
	if !asks() || st.settings.Assist != nil {
		t.Fatal("does not ask, or the other permission allows the model too")
	}
	postForm(srv.applySave, u, applyValues(map[string]string{"assist": "on"}), nil)
	if st.settings.Assist == nil {
		t.Fatal("the consent was not kept")
	}
	srv.Public.Legal.Model = false
	postForm(srv.applySave, u, applyValues(nil), nil)
	if st.settings.Assist == nil {
		t.Fatal("a page without the question withdrew the consent")
	}
	srv.Public.Legal.Model = true
	postForm(srv.applySave, u, applyValues(nil), nil)
	if st.settings.Assist != nil {
		t.Fatal("the consent cannot be withdrawn")
	}
}

// Settings that cannot be read are an error on every page that saves them, never a reason to store the defaults.
func TestUnreadableSettingsAreNotOverwritten(t *testing.T) {
	u := &identity.User{ID: uuid.New(), Email: "max@example.org"}
	was := application.Settings{Level: application.LevelAutonomous, MinScore: 85, DailyLimit: 25}
	st := &fakeAppStore{userID: u.ID, settings: &was, err: errors.New("no connection")}
	srv := settingsServer(st, views.Features{})
	for name, h := range map[string]func(http.ResponseWriter, *http.Request, *identity.User){"apply": srv.applySave, "connections": srv.connectionsSave, "pause": srv.pause} {
		if rec := postForm(h, u, applyValues(nil), nil); rec.Code != http.StatusInternalServerError || st.settings != &was {
			t.Errorf("%s: %d, settings %+v", name, rec.Code, st.settings)
		}
	}
}

// The words stand for a range of scores: a score inside it stays, the other word moves it.
func TestFitWordsKeepTheScore(t *testing.T) {
	u := &identity.User{ID: uuid.New()}
	for _, c := range []struct {
		have int
		fit  string
		want int
	}{{70, "good", 70}, {85, "strong", 85}, {85, "good", 60}, {70, "strong", 80}, {40, "good", 60}} {
		st := &fakeAppStore{userID: u.ID, settings: &application.Settings{Level: application.LevelApprove, MinScore: c.have, DailyLimit: 5}}
		postForm(settingsServer(st, views.Features{}).applySave, u, applyValues(map[string]string{"fit": c.fit}), nil)
		if st.settings.MinScore != c.want {
			t.Errorf("%d and %s: %d, want %d", c.have, c.fit, st.settings.MinScore, c.want)
		}
	}
}

func TestPause(t *testing.T) {
	u := &identity.User{ID: uuid.New()}
	given := time.Now()
	st := &fakeAppStore{userID: u.ID, settings: &application.Settings{Level: application.LevelAutonomous, MinScore: 60, DailyLimit: 5, Mandate: &given}}
	srv := settingsServer(st, views.Features{})
	if rec := postForm(srv.pause, u, url.Values{"on": {"1"}, "back": {"/me"}}, nil); rec.Header().Get("Location") != "/me" || st.settings.Paused == nil || st.settings.Mandate == nil || !st.settings.On() {
		t.Fatalf("paused = %+v", st.settings)
	}
	postForm(srv.pause, u, url.Values{"on": {"0"}, "back": {"//evil.example"}}, nil)
	if st.settings.Paused != nil {
		t.Fatal("still paused")
	}
}

func TestOldAddresses(t *testing.T) {
	s := newScenery("week", "en")
	for path, want := range map[string]string{"/settings/search": "/settings/apply", "/settings/account": "/settings/sign-in", "/autopilot": "/settings/apply",
		"/profile": "/me", "/tracker": "/applications", "/documents": "/me#documents", "/setup/check": "/setup/found", "/account": "/settings/sign-in", "/activity": "/"} {
		if rec := s.get(path, false); rec.Code != http.StatusMovedPermanently || rec.Header().Get("Location") != want {
			t.Errorf("%s: %d %s, want %s", path, rec.Code, rec.Header().Get("Location"), want)
		}
	}
}

func TestConnectionsRunner(t *testing.T) {
	u := &identity.User{ID: uuid.New()}
	st := &fakeAppStore{userID: u.ID, settings: &application.Settings{Level: application.LevelApprove, MinScore: 80, DailyLimit: 5}}
	on := views.Features{HomeRunner: true}
	srv := settingsServer(st, on)
	form := url.Values{"runner_choice": {"home_runner"}}
	if rec := postForm(with(on, srv.connectionsSave), u, form, nil); rec.Code != http.StatusSeeOther || st.settings.RunnerChoice != application.RunnerHomeRunner ||
		st.settings.Level != application.LevelApprove || st.settings.MinScore != 80 {
		t.Fatalf("%d %+v", rec.Code, st.settings)
	}
	// The key is shown in the answer itself, never in a URL.
	if rec := postForm(with(on, srv.runnerToken), u, nil, nil); rec.Code != http.StatusOK || rec.Header().Get("Location") != "" || len(st.tokenHash) != 32 {
		t.Fatalf("runnerToken = %d, location %q", rec.Code, rec.Header().Get("Location"))
	}
	// Switched off (ADR 0034) there is no key and no choice of it, and the page says why applications wait.
	off := views.Features{Mailbox: true}
	srv.Features = off
	if rec := postForm(with(off, srv.runnerToken), u, nil, nil); rec.Code != http.StatusNotFound {
		t.Errorf("runnerToken switched off = %d, want 404", rec.Code)
	}
	if rec := postForm(with(off, srv.connectionsSave), u, form, nil); rec.Code != http.StatusUnprocessableEntity {
		t.Errorf("saving a runner that is switched off = %d, want 422", rec.Code)
	}
	if body := getPage(with(off, topic(srv, "advanced")), u, "/", nil).Body.String(); !strings.Contains(body, "The way you chose is no longer offered.") {
		t.Error("a runner that is switched off is not explained")
	}
	if rec := postForm(with(off, srv.connectionsSave), u, url.Values{"runner_choice": {"server"}}, nil); rec.Code != http.StatusSeeOther || st.settings.RunnerChoice != application.RunnerServer {
		t.Errorf("back to the server: %d %s", rec.Code, st.settings.RunnerChoice)
	}
}

func TestConnectionsEasyApply(t *testing.T) {
	u := &identity.User{ID: uuid.New()}
	st := &fakeAppStore{userID: u.ID, settings: &application.Settings{Level: application.LevelApprove, MinScore: 80, DailyLimit: 5}}
	accounts := &fakePortalsService{adminEnabled: true, accounts: []portals.AccountView{{Portal: portals.PortalLinkedIn, Status: portals.StatusActive, DailyLimit: 5}}}
	on := views.Features{EasyApply: true}
	srv := settingsServer(st, on)
	srv.Portals = accounts
	body := getPage(with(on, topic(srv, "advanced")), u, "/", nil).Body.String()
	for _, want := range []string{`name="easy_apply_enabled"`, `name="easy_apply_terms_accepted"`, "LinkedIn", `name="disconnect_portal"`} {
		if !strings.Contains(body, want) {
			t.Errorf("page lacks %q", want)
		}
	}
	form := url.Values{"easy_apply_enabled": {"on"}}
	if rec := postForm(with(on, srv.connectionsSave), u, form, nil); rec.Code != http.StatusUnprocessableEntity || st.settings.EasyApplyEnabled {
		t.Fatalf("without the terms: %d %+v", rec.Code, st.settings)
	}
	form.Set("easy_apply_terms_accepted", "on")
	form.Set("portal_limit_linkedin", "7")
	if rec := postForm(with(on, srv.connectionsSave), u, form, nil); rec.Code != http.StatusSeeOther || !st.settings.EasyApplyEnabled || st.settings.EasyApplyTermsAcceptedAt == nil ||
		accounts.dailyLimits[portals.PortalLinkedIn] != 7 {
		t.Fatalf("with the terms: %d %+v %v", rec.Code, st.settings, accounts.dailyLimits)
	}
	postForm(with(on, srv.connectionsSave), u, url.Values{"disconnect_portal": {"linkedin"}}, nil)
	if len(accounts.disconnected) != 1 || accounts.disconnected[0] != "linkedin" {
		t.Fatalf("disconnected = %v", accounts.disconnected)
	}
}

type mailboxSvc struct {
	fakeTrackingSvc
	port int
}

func (m *mailboxSvc) SaveMailbox(_ context.Context, _ uuid.UUID, _ string, port int, _ bool, _, _ string, _ bool) error {
	m.port = port
	return nil
}

func TestMailboxSave(t *testing.T) {
	u := &identity.User{ID: uuid.New()}
	on := views.Features{Mailbox: true}
	srv, box := settingsServer(&fakeAppStore{userID: u.ID}, on), &mailboxSvc{}
	srv.Tracking = box
	save := func(form url.Values) *httptest.ResponseRecorder {
		return postForm(with(on, srv.mailboxSave), u, form, nil)
	}
	form := url.Values{"mailbox_host": {"imap.example.org"}, "mailbox_username": {"max"}, "mailbox_port": {"99999"}}
	if rec := save(form); rec.Code != http.StatusUnprocessableEntity || !strings.Contains(rec.Body.String(), `value="99999"`) || box.port != 0 {
		t.Fatalf("invalid port: %d", rec.Code)
	}
	form.Set("mailbox_port", "")
	if rec := save(form); rec.Code != http.StatusSeeOther || box.port != 993 {
		t.Fatalf("save: %d, port %d", rec.Code, box.port)
	}
	if rec := save(url.Values{"mailbox_host": {""}}); rec.Code != http.StatusUnprocessableEntity {
		t.Errorf("without a server: %d", rec.Code)
	}
}

func TestMailboxState(t *testing.T) {
	at := time.Now()
	for _, c := range []struct {
		mb   tracking.MailboxAccount
		want string
	}{
		{tracking.MailboxAccount{}, ""},
		{tracking.MailboxAccount{Host: "imap.example.org", Enabled: true}, "waiting"},
		{tracking.MailboxAccount{Host: "imap.example.org", Enabled: true, LastCheckedAt: &at}, "ok"},
		{tracking.MailboxAccount{Host: "imap.example.org", Enabled: true, LastCheckedAt: &at, LastError: "auth"}, "failed"},
	} {
		if got, _ := mailboxState(t.Context(), c.mb); got != c.want {
			t.Errorf("%+v: %q, want %q", c.mb, got, c.want)
		}
	}
}

// The password of an account at a company shows only on request.
func TestSitePasswordOnRequest(t *testing.T) {
	s := newScenery("week", "en")
	if strings.Contains(s.get("/settings/mail", false).Body.String(), "Muster-Wort") {
		t.Fatal("the password is on the page")
	}
	if body := s.post("/settings/accounts/password", url.Values{"host": {"karriere.seestern.example"}}, false).Body.String(); !strings.Contains(body, "Muster-Wort-7-Beispiel") {
		t.Fatal("the password does not show")
	}
}
