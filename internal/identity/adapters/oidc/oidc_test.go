package oidc_test

import (
	"errors"
	"net/http"
	"net/http/httptest"
	"net/url"
	"testing"
	"time"

	"github.com/1xxn/getafjob/internal/identity"
	"github.com/1xxn/getafjob/internal/identity/adapters/oidc"
	"github.com/1xxn/getafjob/internal/identity/adapters/oidc/fakeoidc"
)

func provider(t *testing.T) (*oidc.Provider, *fakeoidc.Server) {
	t.Helper()
	var fake *fakeoidc.Server
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { fake.ServeHTTP(w, r) }))
	t.Cleanup(srv.Close)
	fake, err := fakeoidc.New(srv.URL, "client", "secret")
	if err != nil {
		t.Fatal(err)
	}
	return &oidc.Provider{Name: "google", Issuer: srv.URL, ClientID: "client", Secret: "secret", Redirect: "https://jobs.example.org/login/google/callback",
		HTTP: http.DefaultClient}, fake
}

// begin goes through the provider's page and returns what the browser brings back.
func begin(t *testing.T, p *oidc.Provider, fake *fakeoidc.Server, a fakeoidc.Account) (keep, state, code string) {
	t.Helper()
	addr, keep, err := p.Start(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	next, err := fake.Choose(addr, a)
	if err != nil {
		t.Fatal(err)
	}
	u, _ := url.Parse(next)
	return keep, u.Query().Get("state"), u.Query().Get("code")
}

func TestSignIn(t *testing.T) {
	p, fake := provider(t)
	for _, c := range []struct {
		a               fakeoidc.Account
		verified, owner bool
	}{
		{fakeoidc.Account{Subject: "1", Email: "max@gmail.com", Name: "Max"}, true, true},
		{fakeoidc.Account{Subject: "2", Email: "max@example.org", Domain: "example.org"}, true, true},
		{fakeoidc.Account{Subject: "3", Email: "max@example.org"}, true, false}, // an address Google checked once
		{fakeoidc.Account{Subject: "4", Email: "max@gmail.com", Unverified: true}, false, false},
	} {
		keep, state, code := begin(t, p, fake, c.a)
		x, err := p.Finish(t.Context(), keep, state, code)
		if err != nil || x.Subject != c.a.Subject || x.Email != c.a.Email || x.Verified != c.verified || x.Owner != c.owner || x.Provider != "google" {
			t.Errorf("%+v: %+v, %v", c.a, x, err)
		}
		if _, err := p.Finish(t.Context(), keep, state, code); err == nil {
			t.Error("a code worked twice")
		}
	}
}

// A token that is not made for this sign-in is refused, whoever signed it.
func TestRefused(t *testing.T) {
	p, fake := provider(t)
	max := fakeoidc.Account{Subject: "1", Email: "max@gmail.com"}
	keep, state, code := begin(t, p, fake, max)
	other, _, _ := begin(t, p, fake, max)
	for name, x := range map[string][3]string{"another browser": {other, state, code}, "no cookie": {"", state, code}, "empty state": {"..", "", code}, "no code": {keep, state, ""}} {
		if _, err := p.Finish(t.Context(), x[0], x[1], x[2]); !errors.Is(err, oidc.ErrRefused) {
			t.Errorf("%s: %v", name, err)
		}
	}
	for name, change := range map[string]func(map[string]any){
		"audience": func(c map[string]any) { c["aud"] = "someone else" }, "two audiences": func(c map[string]any) { c["aud"] = []string{"client", "other"} },
		"issuer": func(c map[string]any) { c["iss"] = "https://example.org" }, "nonce": func(c map[string]any) { c["nonce"] = "x" },
		"expired": func(c map[string]any) { c["exp"] = time.Now().Add(-time.Hour).Unix() }, "subject": func(c map[string]any) { c["sub"] = "" },
	} {
		fake.Change = change
		keep, state, code := begin(t, p, fake, max)
		if x, err := p.Finish(t.Context(), keep, state, code); !errors.Is(err, oidc.ErrRefused) || x != (identity.External{}) {
			t.Errorf("%s: %+v, %v", name, x, err)
		}
	}
	fake.Change = nil
	// Signed with a key the provider does not list.
	forged, err := fakeoidc.New(p.Issuer, "client", "secret")
	if err != nil {
		t.Fatal(err)
	}
	if _, _, err := p.Start(t.Context()); err != nil {
		t.Fatal(err)
	}
	keep, state, code = begin(t, p, fake, max)
	if _, err := p.Finish(t.Context(), keep, state, code); err != nil { // reads the keys
		t.Fatal(err)
	}
	fake.TakeKey(forged)
	keep, state, code = begin(t, p, fake, max)
	if _, err := p.Finish(t.Context(), keep, state, code); !errors.Is(err, oidc.ErrRefused) {
		t.Errorf("forged signature: %v", err)
	}
}
