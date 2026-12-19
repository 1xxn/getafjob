package reader

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

// The reader asks only Workday's job API of a board, from its career page: a tenant's own host under its site, a
// shared host under /recruiting/<tenant>/<site>.
func TestCheck(t *testing.T) {
	s := &Server{}
	for _, tc := range []struct {
		method, url, page string
	}{
		{"POST", "https://acme.wd1.myworkdayjobs.com/wday/cxs/acme/External/jobs", "https://acme.wd1.myworkdayjobs.com/External"},
		{"GET", "https://acme.wd5.myworkdayjobs.com/wday/cxs/acme/External/job/Berlin/X_R-1", "https://acme.wd5.myworkdayjobs.com/External"},
		{"POST", "https://wd1.myworkdaysite.com/wday/cxs/snap/Snap/jobs", "https://wd1.myworkdaysite.com/recruiting/snap/Snap"},
	} {
		page, _, err := s.check(Request{Method: tc.method, URL: tc.url})
		if err != nil || page.String() != tc.page {
			t.Errorf("%s: page %v, %v", tc.url, page, err)
		}
	}
	for _, req := range []Request{
		{Method: "POST", URL: "https://evil.example/wday/cxs/a/b/jobs"},
		{Method: "POST", URL: "http://acme.wd1.myworkdayjobs.com/wday/cxs/a/b/jobs"},
		{Method: "POST", URL: "https://acme.wd1.myworkdayjobs.com/admin"},
		{Method: "DELETE", URL: "https://acme.wd1.myworkdayjobs.com/wday/cxs/a/b/jobs"},
		{Method: "POST", URL: "https://user@acme.wd1.myworkdayjobs.com/wday/cxs/a/b/jobs"},
		{Method: "POST", URL: "https://acme.wd1.myworkdayjobs.com.evil.example/wday/cxs/a/b/jobs"},
	} {
		if _, _, err := s.check(req); err == nil {
			t.Errorf("%s %s accepted", req.Method, req.URL)
		}
	}
}

// Without the secret, or with a request it does not take, the reader answers before it starts a browser.
func TestServeRejects(t *testing.T) {
	s := &Server{Secret: strings.Repeat("s", 32)}
	for _, tc := range []struct {
		method, path, token, body string
		want                      int
	}{
		{"GET", "/fetch", "", "", http.StatusNotFound},
		{"POST", "/fetch", "", `{}`, http.StatusUnauthorized},
		{"POST", "/fetch", strings.Repeat("x", 32), `{}`, http.StatusUnauthorized},
		{"POST", "/fetch", strings.Repeat("s", 32), `{`, http.StatusBadRequest},
		{"POST", "/fetch", strings.Repeat("s", 32), `{"method":"POST","url":"https://evil.example/wday/cxs/a/b/jobs"}`, http.StatusBadRequest},
	} {
		req := httptest.NewRequest(tc.method, tc.path, strings.NewReader(tc.body))
		if tc.token != "" {
			req.Header.Set("Authorization", "Bearer "+tc.token)
		}
		rec := httptest.NewRecorder()
		s.ServeHTTP(rec, req)
		if rec.Code != tc.want {
			t.Errorf("%s %s %q: %d, want %d", tc.method, tc.path, tc.body, rec.Code, tc.want)
		}
	}
	if s.b != nil {
		t.Error("a rejected request started the browser")
	}
	rec := httptest.NewRecorder() // a reader without a secret takes nothing
	(&Server{}).ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "/fetch", strings.NewReader(`{}`)))
	if rec.Code != http.StatusUnauthorized {
		t.Errorf("no secret: %d", rec.Code)
	}
}

// A challenge page counts as a bot check; a career page that only loads Cloudflare's detection script does not.
func TestChallenged(t *testing.T) {
	for html, want := range map[string]bool{
		`<title>Just a moment...</title><script>window._cf_chl_opt={cZone:'x'}</script>`:                      true,
		`<script src="/cdn-cgi/challenge-platform/h/b/orchestrate/chl_page/v1?ray=1"></script>`:               true,
		`<div id="cf-chl-widget-x"></div>`:                                                                    true,
		`<div id="root"></div><script>var u='/cdn-cgi/challenge-platform/scripts/jsd/main.js?ray=1'</script>`: false,
		`<div id="root"></div>`: false,
	} {
		if got := challenged(html); got != want {
			t.Errorf("challenged(%q) = %v, want %v", html, got, want)
		}
	}
}
