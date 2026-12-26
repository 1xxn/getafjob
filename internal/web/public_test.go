package web_test

import (
	"bytes"
	"context"
	"encoding/json"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/1xxn/getafjob/internal/demo"
	discoverystore "github.com/1xxn/getafjob/internal/discovery/adapters/pgstore"
	"github.com/1xxn/getafjob/internal/identity"
	"github.com/1xxn/getafjob/internal/identity/adapters/oidc"
	"github.com/1xxn/getafjob/internal/identity/adapters/oidc/fakeoidc"
	"github.com/1xxn/getafjob/internal/legal"
	"github.com/1xxn/getafjob/internal/web"
)

func public(signUp string) func(*web.Server) {
	return func(s *web.Server) {
		s.Public = web.Public{SignUp: signUp, Legal: legal.Facts{Operator: legal.Operator{Name: "Max Mustermann", Email: "kontakt@example.org",
			Address: []string{"Musterstraße 1", "10115 Berlin"}}}, Base: &url.URL{Scheme: "https", Host: "jobs.example.org"}}
	}
}

// visitor is a browser that keeps its cookies.
type visitor struct {
	a       *app
	cookies map[string]string
}

func (a *app) visitor() *visitor { return &visitor{a, map[string]string{}} }

func (v *visitor) send(req *http.Request) *httptest.ResponseRecorder {
	req.Header.Set("Sec-Fetch-Site", "same-origin")
	for k, c := range v.cookies {
		req.AddCookie(&http.Cookie{Name: k, Value: c})
	}
	rec := httptest.NewRecorder()
	v.a.h.ServeHTTP(rec, req)
	for _, c := range rec.Result().Cookies() {
		if c.MaxAge < 0 {
			delete(v.cookies, c.Name)
		} else {
			v.cookies[c.Name] = c.Value
		}
	}
	return rec
}

func (v *visitor) get(path string) *httptest.ResponseRecorder {
	return v.send(httptest.NewRequest(http.MethodGet, "https://jobs.example.org"+path, nil))
}

func (v *visitor) post(path string, form url.Values) *httptest.ResponseRecorder {
	req := httptest.NewRequest(http.MethodPost, "https://jobs.example.org"+path, strings.NewReader(form.Encode()))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	return v.send(req)
}

func (v *visitor) drop(name string, data []byte) *httptest.ResponseRecorder {
	var buf bytes.Buffer
	mw := multipart.NewWriter(&buf)
	fw, _ := mw.CreateFormFile("file", name)
	_, _ = fw.Write(data)
	_ = mw.Close()
	req := httptest.NewRequest(http.MethodPost, "https://jobs.example.org/preview", &buf)
	req.Header.Set("Content-Type", mw.FormDataContentType())
	return v.send(req)
}

// want checks the status and that the page holds the words.
func want(t *testing.T, rec *httptest.ResponseRecorder, status int, words ...string) string {
	t.Helper()
	body := rec.Body.String()
	if rec.Code != status {
		t.Fatalf("status %d, want %d: %s", rec.Code, status, body)
	}
	for _, w := range words {
		if !strings.Contains(body, w) {
			t.Fatalf("the page misses %q: %s", w, body)
		}
	}
	return body
}

func goes(t *testing.T, rec *httptest.ResponseRecorder, to string) {
	t.Helper()
	if loc := rec.Header().Get("Location"); rec.Code != http.StatusSeeOther || loc != to {
		t.Fatalf("%d to %q, want %q: %s", rec.Code, loc, to, rec.Body)
	}
}

func (a *app) demoJobs(n int) {
	a.t.Helper()
	ctx, now := a.t.Context(), time.Now()
	ds := discoverystore.New(a.pool)
	run, err := ds.StartRun(ctx, []string{demo.Source}, now)
	if err != nil {
		a.t.Fatal(err)
	}
	for _, p := range demo.Postings(n, 1, now) {
		if _, _, err := ds.Upsert(ctx, run, p, now); err != nil {
			a.t.Fatal(err)
		}
	}
}

// signUpLink is the link in the last mail.
func (a *app) signUpLink() string {
	a.t.Helper()
	link := regexp.MustCompile(`https://jobs\.example\.org(/\S+)`).FindStringSubmatch(a.mail.last.Text)
	if link == nil {
		a.t.Fatalf("no link in %q", a.mail.last.Text)
	}
	return link[1]
}

// A visitor drops a CV, sees what fits, signs up by mail and finds the CV in the account.
func TestVisitorBringsTheirCV(t *testing.T) {
	a := newApp(t, public("open"))
	a.demoJobs(300)
	v := a.visitor()
	want(t, v.get("/?lang=de"), http.StatusOK, `<html lang="de"`, `action="/preview"`, "Lebenslauf hier ablegen", `application/ld+json`)
	want(t, v.get("/"), http.StatusOK, `<html lang="de"`) // the choice stays
	want(t, v.get("/?lang=en"), http.StatusOK, `<html lang="en"`)

	want(t, v.drop("cv.pdf", nil), http.StatusUnprocessableEntity, "Please choose a file first", `aria-invalid="true"`)
	want(t, v.drop("cv.txt", []byte("no document")), http.StatusUnprocessableEntity, "cannot be read")
	cv, err := os.ReadFile("../profile/cvimport/testdata/cvs/h01-tabelle-de.pdf")
	if err != nil {
		t.Fatal(err)
	}
	goes(t, v.drop("lebenslauf.pdf", cv), "/preview")
	page := want(t, v.get("/preview"), http.StatusOK, "fit you", "DevOps Engineer", `action="/signup"`, "encrypted until")
	email := regexp.MustCompile(`name="email" value="([^"]+)"`).FindStringSubmatch(page)
	if email == nil {
		t.Fatal("the address of the CV is not suggested")
	}
	goes(t, v.post("/preview/search", url.Values{"titles": {"Site Reliability Engineer, DevOps Engineer"}, "place": {"Berlin"}, "remote": {"on"}}), "/preview")
	want(t, v.get("/preview"), http.StatusOK, `value="Site Reliability Engineer, DevOps Engineer"`, `value="Berlin"`)

	// A mistyped address must not get the key to the CV.
	want(t, v.post("/signup", url.Values{"email": {"somebody@example.org"}}), http.StatusOK, "within the hour")
	stranger := a.visitor()
	want(t, stranger.get(a.signUpLink()), http.StatusOK, "somebody@example.org")
	if _, ok := stranger.cookies["__Host-gaj_cv"]; ok {
		t.Fatal("the link to another address opens the CV")
	}
	want(t, v.post("/signup", url.Values{"email": {email[1]}}), http.StatusOK)
	link := a.signUpLink()
	if strings.Contains(link, "?") {
		t.Fatalf("the link carries more than the invitation: %s", link)
	}
	phone := a.visitor() // the mail is opened on another device
	form := want(t, phone.get(link), http.StatusOK, email[1], `href="/terms"`, `href="/privacy"`)
	name := regexp.MustCompile(`name="name"[^>]*value="([^"]+)"`).FindStringSubmatch(form)
	if name == nil {
		t.Fatalf("the name of the CV is not suggested: %s", form)
	}
	goes(t, phone.post(link, url.Values{"name": {name[1]}}), "/setup/found") // the CV is not asked for again
	want(t, phone.get("/setup/found"), http.StatusOK, "Frankenwerk Digital GmbH")
	if _, ok := phone.cookies["__Host-gaj_cv"]; ok {
		t.Error("the key to the preview is kept")
	}
	want(t, v.get("/preview"), http.StatusGone, "the hour is over") // moved, so nothing is left for the first browser
}

// about makes a CV long enough to be one.
const about = "I like calm systems and clear texts, I work well with others and I have done so for many years in small and large teams, near and far. What I start I also finish, and I write down why."

func TestPreviewLeavesNothing(t *testing.T) {
	a := newApp(t, public("open"))
	v := a.visitor()
	goes(t, v.get("/preview"), "/")
	goes(t, v.drop("cv.docx", cvDocx(t, "Max Mustermann", "Summary", about, "Skills", "Go, Kubernetes")), "/preview")
	want(t, v.get("/preview"), http.StatusOK, "What are you looking for?") // no position in it
	want(t, v.post("/preview/forget", nil), http.StatusOK, "Your CV is deleted.")
	goes(t, v.get("/preview"), "/")
	for range 6 {
		v.drop("cv.txt", []byte("x"))
	}
	want(t, v.drop("cv.txt", []byte("x")), http.StatusTooManyRequests, "a lot of files")
}

// Where the operator takes new users, a visitor signs up by mail and lands in the setup.
func TestVisitorSignsUp(t *testing.T) {
	a := newApp(t, public("open"))
	v := a.visitor()
	want(t, v.post("/signup", url.Values{"email": {"max"}}), http.StatusUnprocessableEntity, `aria-invalid="true"`)
	sent := want(t, v.post("/signup", url.Values{"email": {"max@example.org"}}), http.StatusOK)
	if a.mail.n != 1 {
		t.Fatalf("%d mails", a.mail.n)
	}
	path := a.signUpLink()
	want(t, v.get(path), http.StatusOK, `href="/terms"`, `href="/privacy"`)
	goes(t, v.post(path, url.Values{"name": {""}}), "/setup") // a name is not needed
	if again := a.visitor().post("/signup", url.Values{"email": {"max@example.org"}}); again.Body.String() != sent {
		t.Fatal("the answer tells that the address has an account")
	}
	want(t, v.get("/?lang=de"), http.StatusOK)
	if _, ok := v.cookies["lang"]; ok {
		t.Error("a signed-in user got the language cookie")
	}
}

func TestWaitlistAndLegalPages(t *testing.T) {
	a := newApp(t, public("waitlist"))
	v := a.visitor()
	want(t, v.post("/signup", url.Values{"email": {"max@example.org"}}), http.StatusOK)
	if list, err := a.ids.Waitlist(t.Context()); err != nil || len(list) != 1 || a.mail.n != 0 {
		t.Fatalf("waitlist = %v, %v, %d mails", list, err, a.mail.n)
	}
	for _, path := range []string{"/imprint", "/terms", "/privacy"} {
		for _, l := range []string{"en", "de"} {
			want(t, v.get(path+"?lang="+l), http.StatusOK, "Musterstraße 1", `<html lang="`+l+`"`)
		}
	}
	// Without plans nothing talks about money.
	body := v.get("/").Body.String() + v.get("/terms").Body.String() + v.get("/privacy").Body.String()
	for _, w := range []string{"€", "Stripe", "/plans", "/withdraw"} {
		if strings.Contains(body, w) {
			t.Errorf("an instance without plans mentions %q", w)
		}
	}
	for _, path := range []string{"/plans", "/plan", "/cancel", "/withdraw", "/withdrawal"} {
		want(t, v.get(path), http.StatusNotFound)
	}
}

// By default nobody signs up: visitors get the sign-in, there are no legal pages without an operator, and search
// engines stay out.
func TestClosedInstance(t *testing.T) {
	a := newApp(t)
	for path, code := range map[string]int{"/": http.StatusSeeOther, "/signup": http.StatusSeeOther, "/imprint": http.StatusNotFound,
		"/terms": http.StatusNotFound, "/privacy": http.StatusOK, "/sitemap.xml": http.StatusNotFound, "/preview": http.StatusNotFound, "/login/google": http.StatusNotFound} {
		if rec := a.do(http.MethodGet, path, nil, "", nil); rec.Code != code {
			t.Errorf("%s: %d, want %d", path, rec.Code, code)
		}
	}
	want(t, a.do(http.MethodGet, "/robots.txt", nil, "", nil), http.StatusOK, "Disallow: /\n")
	if rec := a.do(http.MethodPost, "/signup", url.Values{"email": {"max@example.org"}}, "", nil); rec.Code != http.StatusSeeOther || a.mail.n != 0 {
		t.Fatalf("sign-up on a closed instance: %d, %d mails", rec.Code, a.mail.n)
	}
}

func TestSearchEngines(t *testing.T) {
	a := newApp(t, public("open"))
	v := a.visitor()
	want(t, v.get("/sitemap.xml"), http.StatusOK, "<loc>https://jobs.example.org/</loc>", `hreflang="de" href="https://jobs.example.org/terms?lang=de"`)
	want(t, v.get("/robots.txt"), http.StatusOK, "Allow: /$", "Sitemap: https://jobs.example.org/sitemap.xml")
	page := want(t, v.get("/?lang=de"), http.StatusOK, `rel="canonical" href="https://jobs.example.org/?lang=de"`, `property="og:image"`, `name="description"`)
	data := regexp.MustCompile(`(?s)<script type="application/ld\+json"[^>]*>(.*?)</script>`).FindStringSubmatch(page)
	if data == nil || !json.Valid([]byte(data[1])) || !strings.Contains(data[1], "FAQPage") {
		t.Fatalf("structured data: %v", data)
	}
	img := regexp.MustCompile(`property="og:image" content="https://jobs\.example\.org([^"]+)"`).FindStringSubmatch(page)
	if img == nil {
		t.Fatal("no picture for links")
	}
	if rec := v.get(img[1]); rec.Code != http.StatusOK || rec.Header().Get("Content-Type") != "image/png" {
		t.Fatalf("%s: %d %s", img[1], rec.Code, rec.Header().Get("Content-Type"))
	}
	want(t, v.get("/login"), http.StatusOK, `href="/signup"`)
}

// google signs in with the stand-in; pick chooses the account.
type google struct {
	*oidc.Provider
	fake *fakeoidc.Server
}

func (g *google) Start(ctx context.Context) (string, string, error) { return g.Provider.Start(ctx) }

func withGoogle(t *testing.T, signUp string) (*app, *google) {
	t.Helper()
	g := &google{}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { g.fake.ServeHTTP(w, r) }))
	t.Cleanup(srv.Close)
	fake, err := fakeoidc.New(srv.URL, "client", "secret")
	if err != nil {
		t.Fatal(err)
	}
	g.fake = fake
	g.Provider = &oidc.Provider{Name: "google", Issuer: srv.URL, ClientID: "client", Secret: "secret", Redirect: "https://jobs.example.org/login/google/callback",
		HTTP: http.DefaultClient}
	a := newApp(t, public(signUp), func(s *web.Server) { s.Public.Google = g })
	return a, g
}

func (g *google) pick(t *testing.T, v *visitor, x fakeoidc.Account) *httptest.ResponseRecorder {
	t.Helper()
	rec := v.get("/login/google")
	if rec.Code != http.StatusSeeOther {
		t.Fatalf("start %d", rec.Code)
	}
	next, err := g.fake.Choose(rec.Header().Get("Location"), x)
	if err != nil {
		t.Fatal(err)
	}
	return v.get(strings.TrimPrefix(next, "https://jobs.example.org"))
}

func TestGoogleSignIn(t *testing.T) {
	a, g := withGoogle(t, "open")
	v := a.visitor()
	want(t, v.get("/login"), http.StatusOK, `href="/login/google"`)
	max := fakeoidc.Account{Subject: "1", Email: "max.mustermann@gmail.com", Name: "Max Mustermann"}
	goes(t, v.drop("cv.docx", cvDocx(t, "Max Mustermann", "Summary", about, "Experience", "DevOps Engineer at Muster GmbH 01/2021 - present", "Skills", "Go, Kubernetes")), "/preview")
	goes(t, g.pick(t, v, max), "/setup/found")
	want(t, v.get("/setup/found"), http.StatusOK, "Muster GmbH")
	goes(t, g.pick(t, a.visitor(), max), "/")

	// An address Google only checked once gets a link by mail, like one that is typed.
	n := a.mail.n
	want(t, g.pick(t, a.visitor(), fakeoidc.Account{Subject: "2", Email: "erika@example.org"}), http.StatusOK, "Look in your mailbox")
	if a.mail.n != n+1 || a.mail.last.To != "erika@example.org" {
		t.Fatalf("mail to %s", a.mail.last.To)
	}
	stolen := a.visitor() // a callback this browser did not begin
	want(t, stolen.get("/login/google/callback?state=x&code=y"), http.StatusBadGateway, "did not work")
	goes(t, a.visitor().get("/login/google/callback?error=access_denied"), "/login")

	closed, g := withGoogle(t, "closed")
	want(t, g.pick(t, closed.visitor(), max), http.StatusForbidden, "invitation only")
	if _, _, err := closed.ids.Invite(t.Context(), identity.InviteRequest{Email: max.Email, Role: identity.RoleUser}); err != nil {
		t.Fatalf("an account was made: %v", err)
	}
}
