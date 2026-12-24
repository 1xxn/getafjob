package web

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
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

func autopilotValues(change map[string]string) url.Values {
	f := url.Values{"mode": {"autonomous"}, "daily_limit": {"7"}, "fit": {"strong"}, "titles": {"Go Engineer\nSRE"}, "locations": {"Berlin"}, "remote": {"on"}, "min_salary": {"70000"}}
	for k, v := range change {
		f.Set(k, v)
	}
	return f
}

// The page stores mode, wishes, selectivity, the mandate with its time and the standing answers; the mandate ends with
// its tick, and settings of other pages stay.
func TestAutopilotSave(t *testing.T) {
	ctx, u := t.Context(), &identity.User{ID: uuid.New(), DisplayName: "Max"}
	st := &fakeAppStore{userID: u.ID, settings: &application.Settings{Level: application.LevelSuggest, MinScore: 60, DailyLimit: 10, RunnerChoice: application.RunnerHomeRunner}}
	srv := settingsServer(st, views.Features{})
	save := func(change map[string]string) int {
		return postForm(srv.autopilotSave, u, autopilotValues(change), nil).Code
	}
	if code := save(map[string]string{"mandate": "on", "work_eu": "on", "work_countries": "Norway", "office_days": "2", "travel": "25", "willing_to_relocate": "no",
		"heard_from": "Career page", "salutation": "ms", "birth_date": "1990-05-17", "nationality": "German", "diversity_self": "on"}); code != http.StatusSeeOther {
		t.Fatalf("save: %d", code)
	}
	got := *st.settings
	if got.Level != application.LevelAutonomous || got.DailyLimit != 7 || got.MinScore != strongFit || got.Mandate == nil || got.RunnerChoice != application.RunnerHomeRunner {
		t.Fatalf("settings = %+v", got)
	}
	snap, _ := srv.Profile.Get(ctx, u.ID)
	if w := snap.Profile.Work; strings.Join(w.WorkCountries, ",") != "EU,Norway" || w.WorkAuthorizedEU != profile.Yes || w.OfficeDays != "2" || w.Travel != "25" ||
		w.WillingToRelocate != profile.No || w.HeardFrom != "Career page" || snap.Profile.Personal.BirthDate != "1990-05-17" {
		t.Errorf("standing answers = %+v", snap.Profile)
	}
	if p := snap.Preferences; len(p.Titles) != 2 || !p.Remote || p.MinSalary != 70000 || p.Diversity != "answer" || p.TalentPool {
		t.Errorf("wishes = %+v", p)
	}
	page := getPage(srv.autopilotPage, u, "/autopilot", nil).Body.String()
	for _, want := range []string{`value="autonomous" checked`, `value="strong" checked`, "Allowed since", `value="Career page"`, "0 of 7 sent in the last 24 hours"} {
		if !strings.Contains(page, want) {
			t.Errorf("page lacks %q", want)
		}
	}

	// Saving again keeps the time of the mandate; without the tick it ends. An answer taken back counts as not given.
	given := *got.Mandate
	save(map[string]string{"mandate": "on"})
	if st.settings.Mandate == nil || !st.settings.Mandate.Equal(given) {
		t.Errorf("mandate = %v, want %v", st.settings.Mandate, given)
	}
	if snap, _ := srv.Profile.Get(ctx, u.ID); snap.Profile.Work.WorkAuthorizedEU != profile.Unknown || len(snap.Profile.Work.WorkCountries) != 0 {
		t.Errorf("visa answer = %+v", snap.Profile.Work)
	}
	save(nil)
	if st.settings.Mandate != nil {
		t.Error("the mandate cannot be withdrawn")
	}

	// Wrong values come back with what was typed; nothing is stored.
	for name, v := range map[string]string{"min_salary": "a lot", "daily_limit": "0", "mode": "wild", "birth_date": "tomorrow"} {
		rec := postForm(srv.autopilotSave, u, autopilotValues(map[string]string{name: v}), nil)
		if rec.Code != http.StatusUnprocessableEntity || !strings.Contains(rec.Body.String(), "This value is not valid.") {
			t.Errorf("%s=%q: %d", name, v, rec.Code)
		}
	}
	if st.settings.DailyLimit != 7 {
		t.Errorf("a wrong form was stored: %+v", st.settings)
	}
}

// The language model answers only after its own tick, and the page asks for it only when the server has one. Saving
// without the question leaves the consent alone.
func TestAutopilotAssist(t *testing.T) {
	u := &identity.User{ID: uuid.New()}
	st := &fakeAppStore{userID: u.ID, settings: &application.Settings{Level: application.LevelAutonomous, MinScore: 60, DailyLimit: 10}}
	srv := settingsServer(st, views.Features{})
	asks := func() bool {
		return strings.Contains(getPage(srv.autopilotPage, u, "/autopilot", nil).Body.String(), `name="assist"`)
	}
	postForm(srv.autopilotSave, u, autopilotValues(map[string]string{"assist": "on"}), nil)
	if asks() || st.settings.Assist != nil {
		t.Fatal("asks without a model")
	}
	srv.Public.Model = true
	if !asks() {
		t.Fatal("does not ask with a model")
	}
	postForm(srv.autopilotSave, u, autopilotValues(map[string]string{"mandate": "on"}), nil)
	if st.settings.Assist != nil {
		t.Fatal("the mandate allows the model too")
	}
	postForm(srv.autopilotSave, u, autopilotValues(map[string]string{"assist": "on"}), nil)
	if st.settings.Assist == nil || !strings.Contains(getPage(srv.autopilotPage, u, "/autopilot", nil).Body.String(), `data-since="assist"`) {
		t.Fatal("the consent was not kept")
	}
	srv.Public.Model = false
	postForm(srv.autopilotSave, u, autopilotValues(nil), nil)
	if st.settings.Assist == nil {
		t.Fatal("a page without the question withdrew the consent")
	}
	srv.Public.Model = true
	postForm(srv.autopilotSave, u, autopilotValues(nil), nil)
	if st.settings.Assist != nil {
		t.Fatal("the consent cannot be withdrawn")
	}
}

// Every statement has a field on the page that takes each of its values and empties again; a value that does not exist
// is refused.
func TestAutopilotStatements(t *testing.T) {
	u := &identity.User{ID: uuid.New()}
	srv := settingsServer(&fakeAppStore{userID: u.ID}, views.Features{})
	fact := func(key string) string {
		snap, err := srv.Profile.Get(t.Context(), u.ID)
		if err != nil {
			t.Fatal(err)
		}
		v, _, ok := snap.Profile.Fact(key)
		if !ok {
			t.Fatalf("no fact %s", key)
		}
		return v
	}
	for key, values := range profile.StatementValues {
		name := strings.TrimPrefix(key, "statement.")
		for _, v := range values {
			send, shown := v, `value="`+v+`" selected`
			if len(values) == 1 {
				send, shown = "on", `name="`+name+`" value="on" checked`
			}
			if rec := postForm(srv.autopilotSave, u, autopilotValues(map[string]string{name: send}), nil); rec.Code != http.StatusSeeOther || fact(key) != v {
				t.Fatalf("%s = %q after %q: %d", key, fact(key), send, rec.Code)
			}
			if page := getPage(srv.autopilotPage, u, "/autopilot", nil).Body.String(); !strings.Contains(page, `name="`+name+`"`) || !strings.Contains(page, shown) {
				t.Errorf("the page does not show %s = %s", key, v)
			}
		}
		if rec := postForm(srv.autopilotSave, u, autopilotValues(map[string]string{name: "maybe"}), nil); rec.Code != http.StatusUnprocessableEntity {
			t.Errorf("%s takes any value: %d", key, rec.Code)
		}
		if postForm(srv.autopilotSave, u, autopilotValues(nil), nil); fact(key) != "" {
			t.Errorf("%s cannot be taken back", key)
		}
	}
}

// Settings that cannot be read are an error on every page that saves them, never a reason to store the defaults.
func TestUnreadableSettingsAreNotOverwritten(t *testing.T) {
	u := &identity.User{ID: uuid.New()}
	was := application.Settings{Level: application.LevelAutonomous, MinScore: 85, DailyLimit: 25}
	st := &fakeAppStore{userID: u.ID, settings: &was, err: errors.New("no connection")}
	f := views.Features{Mailbox: true}
	srv := settingsServer(st, f)
	for name, h := range map[string]func(http.ResponseWriter, *http.Request, *identity.User){
		"autopilot": srv.autopilotSave, "setup": srv.setupSaveStart, "connections": with(f, srv.connectionsSave), "pause": srv.autopilotPause} {
		if rec := postForm(h, u, autopilotValues(nil), nil); rec.Code != http.StatusInternalServerError || st.settings != &was {
			t.Errorf("%s: %d, settings %+v", name, rec.Code, st.settings)
		}
	}
}

// A plan shows what is left of it, and says when nothing more goes out.
func TestAutopilotShowsThePlan(t *testing.T) {
	u := &identity.User{ID: uuid.New()}
	st := &fakeAppStore{userID: u.ID, sent: 5, settings: &application.Settings{Level: application.LevelAutonomous, MinScore: 60, DailyLimit: 10}}
	srv := settingsServer(st, views.Features{})
	page := func() string { return getPage(srv.autopilotPage, u, "/autopilot", nil).Body.String() }
	if strings.Contains(page(), "data-plan") {
		t.Error("a plan shows without one")
	}
	st.perMonth = 30
	if !strings.Contains(page(), "5 of 30 from your plan") {
		t.Error("the plan does not show")
	}
	st.perMonth = 5
	if !strings.Contains(page(), "Your plan is used up.") {
		t.Error("nothing says that the plan is used up")
	}
}

// The fit words stand for a range of scores: a score inside it stays, the other word moves it.
func TestFitWordsKeepTheScore(t *testing.T) {
	u := &identity.User{ID: uuid.New()}
	for _, c := range []struct {
		have int
		fit  string
		want int
	}{{70, "good", 70}, {85, "strong", 85}, {85, "good", 60}, {70, "strong", 80}, {40, "good", 60}} {
		st := &fakeAppStore{userID: u.ID, settings: &application.Settings{Level: application.LevelApprove, MinScore: c.have, DailyLimit: 5}}
		postForm(settingsServer(st, views.Features{}).autopilotSave, u, autopilotValues(map[string]string{"fit": c.fit}), nil)
		if st.settings.MinScore != c.want {
			t.Errorf("%d and %s: %d, want %d", c.have, c.fit, st.settings.MinScore, c.want)
		}
	}
}

// Jobs the user started count too: past the limit the line does not claim "12 of 1".
func TestSentPastTheLimit(t *testing.T) {
	u := &identity.User{ID: uuid.New()}
	for sent, want := range map[int]string{1: "1 of 2 sent in the last 24 hours", 12: "12 sent in the last 24 hours, limit 2"} {
		st := &fakeAppStore{userID: u.ID, sent: sent, settings: &application.Settings{Level: application.LevelAutonomous, MinScore: 60, DailyLimit: 2}}
		if body := getPage(settingsServer(st, views.Features{}).autopilotPage, u, "/autopilot", nil).Body.String(); !strings.Contains(body, want) {
			t.Errorf("%d sent: page lacks %q", sent, want)
		}
	}
}

func TestAutopilotPause(t *testing.T) {
	u := &identity.User{ID: uuid.New()}
	given := time.Now()
	st := &fakeAppStore{userID: u.ID, settings: &application.Settings{Level: application.LevelAutonomous, MinScore: 60, DailyLimit: 5, Mandate: &given}}
	srv := settingsServer(st, views.Features{})
	postForm(srv.autopilotPause, u, url.Values{"on": {"1"}}, nil)
	if st.settings.Paused == nil || st.settings.Mandate == nil || !st.settings.On() {
		t.Fatalf("paused = %+v", st.settings)
	}
	if body := getPage(srv.autopilotPage, u, "/autopilot", nil).Body.String(); !strings.Contains(body, `data-autopilot="paused"`) {
		t.Error("the page does not show the pause")
	}
	postForm(srv.autopilotPause, u, url.Values{"on": {"0"}}, nil)
	if st.settings.Paused != nil {
		t.Fatal("still paused")
	}
}

func TestOldSettingsPagesRedirect(t *testing.T) {
	u := &identity.User{ID: uuid.New()}
	srv := settingsServer(&fakeAppStore{userID: u.ID}, views.Features{})
	for section, want := range map[string]string{"search": "/autopilot", "automation": "/autopilot", "integrations": "/settings/connections"} {
		if rec := getPage(srv.settingsPage, u, "/", map[string]string{"section": section}); rec.Code != http.StatusMovedPermanently || rec.Header().Get("Location") != want {
			t.Errorf("%s: %d %s", section, rec.Code, rec.Header().Get("Location"))
		}
	}
	// Without anything to connect there is no such page.
	for _, section := range []string{"connections", "nonsense"} {
		if rec := getPage(srv.settingsPage, u, "/", map[string]string{"section": section}); rec.Code != http.StatusNotFound {
			t.Errorf("%s: %d, want 404", section, rec.Code)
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
	if body := getPage(with(off, srv.settingsPage), u, "/", map[string]string{"section": "connections"}).Body.String(); !strings.Contains(body, views.T(t.Context(), "profile.runner.off.home_runner")) {
		t.Error("a runner that is switched off is not explained")
	}
}

func TestConnectionsEasyApply(t *testing.T) {
	u := &identity.User{ID: uuid.New()}
	st := &fakeAppStore{userID: u.ID, settings: &application.Settings{Level: application.LevelApprove, MinScore: 80, DailyLimit: 5}}
	accounts := &fakePortalsService{adminEnabled: true, accounts: []portals.AccountView{{Portal: portals.PortalLinkedIn, Status: portals.StatusActive, DailyLimit: 5}}}
	on := views.Features{EasyApply: true}
	srv := settingsServer(st, on)
	srv.Portals = accounts
	body := getPage(with(on, srv.settingsPage), u, "/", map[string]string{"section": "connections"}).Body.String()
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

func TestConnectionsMailbox(t *testing.T) {
	u := &identity.User{ID: uuid.New()}
	on := views.Features{Mailbox: true}
	srv, box := settingsServer(&fakeAppStore{userID: u.ID}, on), &mailboxSvc{}
	srv.Tracking = box
	form := url.Values{"mailbox_host": {"imap.example.org"}, "mailbox_username": {"max"}, "mailbox_port": {"99999"}}
	if rec := postForm(with(on, srv.connectionsSave), u, form, nil); rec.Code != http.StatusUnprocessableEntity || !strings.Contains(rec.Body.String(), `value="99999"`) || box.port != 0 {
		t.Fatalf("invalid port: %d", rec.Code)
	}
	form.Set("mailbox_port", "")
	if rec := postForm(with(on, srv.connectionsSave), u, form, nil); rec.Code != http.StatusSeeOther || box.port != 993 {
		t.Fatalf("save: %d, port %d", rec.Code, box.port)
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
