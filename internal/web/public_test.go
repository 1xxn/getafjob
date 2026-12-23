package web_test

import (
	"net/http"
	"net/url"
	"strings"
	"testing"

	"github.com/1xxn/getafjob/internal/web"
	"github.com/1xxn/getafjob/internal/web/views"
)

func public(signUp string) func(*web.Server) {
	return func(s *web.Server) {
		s.Public = web.Public{SignUp: signUp, Operator: views.Operator{Name: "Max Mustermann", Email: "kontakt@example.org",
			Address: []string{"Musterstraße 1", "10115 Berlin"}}}
	}
}

// Where the operator takes new users, a visitor reads what getafjob does, signs up by mail and lands in the setup.
func TestVisitorSignsUp(t *testing.T) {
	a := newApp(t, public("open"))
	home := a.do(http.MethodGet, "/", nil, "", nil)
	if home.Code != http.StatusOK || !strings.Contains(home.Body.String(), `action="/signup?lang=en"`) || strings.Contains(home.Body.String(), "<script") {
		t.Fatalf("product page %d: %s", home.Code, home.Body)
	}
	if de := a.do(http.MethodGet, "/?lang=de", nil, "", nil).Body.String(); !strings.Contains(de, `<html lang="de">`) || !strings.Contains(de, "Lebenslauf") {
		t.Fatal("no German product page")
	}
	bad := a.do(http.MethodPost, "/signup?lang=en", url.Values{"email": {"max"}}, "", nil)
	if bad.Code != http.StatusUnprocessableEntity || !strings.Contains(bad.Body.String(), `aria-invalid="true"`) {
		t.Fatalf("invalid address %d", bad.Code)
	}
	sent := a.do(http.MethodPost, "/signup?lang=en", url.Values{"email": {"max@example.org"}}, "", nil)
	if sent.Code != http.StatusOK || a.mail.n != 1 {
		t.Fatalf("sign-up %d, %d mails", sent.Code, a.mail.n)
	}
	_, token, _ := strings.Cut(a.mail.last.Text, "/invite/")
	path := "/invite/" + token[:43]
	if form := a.do(http.MethodGet, path, nil, "", nil).Body.String(); !strings.Contains(form, `href="/terms"`) || !strings.Contains(form, `href="/privacy"`) {
		t.Fatal("the account page does not name the terms")
	}
	done := a.do(http.MethodPost, path, url.Values{"name": {"Max"}, "locale": {"en"}}, "", nil)
	if done.Code != http.StatusSeeOther || done.Header().Get("Location") != "/setup" {
		t.Fatalf("account %d -> %s", done.Code, done.Header().Get("Location"))
	}
	again := a.do(http.MethodPost, "/signup?lang=en", url.Values{"email": {"max@example.org"}}, "", nil)
	if again.Body.String() != sent.Body.String() {
		t.Fatal("the answer tells that the address has an account")
	}
}

func TestWaitlistAndLegalPages(t *testing.T) {
	a := newApp(t, public("waitlist"))
	if rec := a.do(http.MethodPost, "/signup", url.Values{"email": {"max@example.org"}}, "", nil); rec.Code != http.StatusOK || a.mail.n != 0 {
		t.Fatalf("waitlist %d, %d mails", rec.Code, a.mail.n)
	}
	if list, err := a.ids.Waitlist(t.Context()); err != nil || len(list) != 1 {
		t.Fatalf("waitlist = %v, %v", list, err)
	}
	for _, path := range []string{"/imprint", "/terms", "/privacy"} {
		rec := a.do(http.MethodGet, path, nil, "", nil)
		if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), "Musterstraße 1") {
			t.Errorf("%s: %d, without the operator", path, rec.Code)
		}
	}
}

// By default nobody signs up: visitors get the sign-in, and there are no legal pages without an operator.
func TestClosedInstance(t *testing.T) {
	a := newApp(t)
	for path, want := range map[string]int{"/": http.StatusSeeOther, "/signup": http.StatusSeeOther, "/imprint": http.StatusNotFound,
		"/terms": http.StatusNotFound, "/privacy": http.StatusOK} {
		if rec := a.do(http.MethodGet, path, nil, "", nil); rec.Code != want {
			t.Errorf("%s: %d, want %d", path, rec.Code, want)
		}
	}
	if rec := a.do(http.MethodPost, "/signup", url.Values{"email": {"max@example.org"}}, "", nil); rec.Code != http.StatusSeeOther || a.mail.n != 0 {
		t.Fatalf("sign-up on a closed instance: %d, %d mails", rec.Code, a.mail.n)
	}
}
