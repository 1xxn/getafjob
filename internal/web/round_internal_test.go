package web

import (
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/1xxn/getafjob/internal/application"
	"github.com/1xxn/getafjob/internal/platform/i18n"
	"github.com/1xxn/getafjob/internal/web/views"
)

// The round keeps count while the browsers start, moves on by itself and never under the user's hands.
func TestRoundKeepsCount(t *testing.T) {
	s := newScenery("round", i18n.EN)
	cookies := map[string]string{}
	do := func(form url.Values) *httptest.ResponseRecorder {
		req := httptest.NewRequest(http.MethodPost, "/round", strings.NewReader(form.Encode()))
		req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		req.Header.Set("HX-Request", "true")
		req.AddCookie(&http.Cookie{Name: SessionCookie, Value: s.token})
		for k, v := range cookies {
			req.AddCookie(&http.Cookie{Name: k, Value: v})
		}
		rec := httptest.NewRecorder()
		s.handler().ServeHTTP(rec, req)
		for _, c := range rec.Result().Cookies() {
			cookies[c.Name] = c.Value
		}
		return rec
	}
	var ids []string
	for _, w := range s.apps.wait {
		ids = append(ids, w.ID.String())
	}
	live := func(id string, on bool) {
		for i := range s.apps.list {
			if s.apps.list[i].ID.String() != id {
				continue
			}
			a := &s.apps.list[i]
			if a.State = application.Submitted; on {
				a.State = application.NeedsInput
				until := time.Now().Add(5 * time.Minute)
				s.apps.wait = append(s.apps.wait, application.Waiting{ID: a.ID, State: a.State, Company: a.Company, Stop: application.StopCheck, HandoffUntil: &until, Questions: []application.Question{{Kind: "captcha", Label: "captcha"}}})
			} else {
				s.apps.wait = nil
			}
		}
	}
	at := func(rec *httptest.ResponseRecorder, id, shown, more string) {
		t.Helper()
		body := rec.Body.String()
		if rec.Code != http.StatusOK || !strings.Contains(body, `data-shown="`+shown+`"`) || !strings.Contains(body, more) || id != "" && !strings.Contains(body, `data-round="`+id+`"`) {
			t.Fatalf("%d, want %s %s %q: %.400s", rec.Code, id, shown, more, body)
		}
	}
	first := url.Values{"at": {ids[0]}, "shown": {"closed"}, "open": {"1"}}
	at(do(first), "", "opening", "3 more after this one")
	for _, a := range s.apps.list {
		if strings.Contains(strings.Join(ids, " "), a.ID.String()) && a.State != application.Queued {
			t.Errorf("%s is %s, not started", a.Company, a.State)
		}
	}
	live(ids[2], true)
	at(do(url.Values{"at": {ids[0]}, "shown": {"opening"}}), ids[2], "live", "3 more after this one")
	if rec := do(url.Values{"at": {ids[2]}, "shown": {"live"}}); rec.Code != http.StatusNoContent {
		t.Fatalf("the page moves while the user works on it: %d", rec.Code)
	}
	live(ids[2], false)
	at(do(url.Values{"at": {ids[2]}, "shown": {"live"}}), "", "opening", "2 more after this one")
	for i, id := range []string{ids[0], ids[1], ids[3]} {
		rec := do(url.Values{"at": {id}, "shown": {"opening"}, "skip": {"1"}})
		if over := strings.Contains(rec.Body.String(), "That was all."); over != (i == 2) {
			t.Fatalf("after leaving out %d of 3 the round is over: %v", i+1, over)
		}
	}
}

// The site wants an account: one card for all of them, one tap allows it, and what waited is started.
func TestAccountCard(t *testing.T) {
	s := newScenery("account", i18n.EN)
	home := s.get("/", false).Body.String()
	if !strings.Contains(home, "2 applications need an account at the company") || !strings.Contains(home, `action="/settings/accounts/allow"`) {
		t.Fatal("the agent does not ask for the account")
	}
	page := "/applications/" + s.apps.byKey("account").String()
	if body := s.get(page, false).Body.String(); !strings.Contains(body, "Tulpenhain Software wants an account.") || !strings.Contains(body, "Yes, open accounts") {
		t.Error("the application does not say what it needs")
	}
	s.post("/settings/accounts/allow", url.Values{"back": {"/"}}, false)
	if len(s.apps.wait) > 0 || !s.apps.settings.Accounts {
		t.Errorf("%d still wait, allowed %v", len(s.apps.wait), s.apps.settings.Accounts)
	}
}

func TestSiteAccounts(t *testing.T) {
	s := newScenery("week", i18n.EN)
	host := url.Values{"host": {"karriere.seestern.example"}}
	if body := s.get("/settings/mail", false).Body.String(); !strings.Contains(body, "karriere.seestern.example") || strings.Contains(body, "Muster-Wort-7") {
		t.Fatal("the settings lack the account, or show its password unasked")
	}
	if body := s.post("/settings/accounts/password", host, false).Body.String(); !strings.Contains(body, "Muster-Wort-7-Beispiel") {
		t.Error("the password does not show")
	}
	s.post("/settings/accounts/forget", host, false)
	if body := s.get("/settings/mail", false).Body.String(); strings.Contains(body, "karriere.seestern.example") {
		t.Error("the account is not forgotten")
	}
}

// At most twelve things to tap at first, most of them what the jobs ask for; nothing is lost behind "more".
func TestSkillScreenIsShort(t *testing.T) {
	body := newScenery("ask", i18n.EN).get("/setup/skills", false).Body.String()
	head, rest, ok := strings.Cut(body, "data-more-skills")
	if n := strings.Count(head, `name="know"`); !ok || n != views.FirstSkills || strings.Count(rest, `name="know"`) == 0 {
		t.Errorf("%d at first, more: %v", n, ok)
	}
	if asked, know := strings.Count(body, `name="asked"`), strings.Count(body, `name="know"`); asked != know {
		t.Errorf("%d asked, %d to tap", asked, know)
	}
}
