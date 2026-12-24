package web_test

import (
	"archive/zip"
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"io"
	"log/slog"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"regexp"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/1xxn/getafjob/internal/application"
	applicationstore "github.com/1xxn/getafjob/internal/application/adapters/pgstore"
	"github.com/1xxn/getafjob/internal/discovery"
	discoverystore "github.com/1xxn/getafjob/internal/discovery/adapters/pgstore"
	"github.com/1xxn/getafjob/internal/discovery/urlimport"
	"github.com/1xxn/getafjob/internal/identity"
	"github.com/1xxn/getafjob/internal/identity/adapters/pgstore"
	"github.com/1xxn/getafjob/internal/identity/softauthn"
	"github.com/1xxn/getafjob/internal/matching"
	matchingstore "github.com/1xxn/getafjob/internal/matching/adapters/pgstore"
	"github.com/1xxn/getafjob/internal/notify"
	notifystore "github.com/1xxn/getafjob/internal/notify/adapters/pgstore"
	"github.com/1xxn/getafjob/internal/platform/blob"
	"github.com/1xxn/getafjob/internal/platform/config"
	"github.com/1xxn/getafjob/internal/platform/crypto"
	"github.com/1xxn/getafjob/internal/platform/db/dbtest"
	"github.com/1xxn/getafjob/internal/platform/httpx"
	"github.com/1xxn/getafjob/internal/privacy"
	"github.com/1xxn/getafjob/internal/profile"
	profilestore "github.com/1xxn/getafjob/internal/profile/adapters/pgstore"
	"github.com/1xxn/getafjob/internal/profile/cvimport"
	"github.com/1xxn/getafjob/internal/web"
	"github.com/1xxn/getafjob/internal/web/views"
)

type mailbox struct {
	mu   sync.Mutex
	last identity.Mail
	n    int
}

func (m *mailbox) Send(_ context.Context, x identity.Mail) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.last, m.n = x, m.n+1
	return nil
}

type testMatchEvaluator struct {
	matching matching.Store
}

func (e *testMatchEvaluator) EvaluateAndSave(ctx context.Context, userID uuid.UUID, jobID int64, p discovery.Posting, at time.Time) error {
	m := matching.NewMatcher(matching.Criteria{Titles: []string{p.Title}}, nil)
	posted, _ := time.Parse(time.DateOnly, p.Posted)
	mj := matching.Job{
		ID:          jobID,
		Company:     p.Company,
		Title:       p.Title,
		Location:    p.Location,
		Workplace:   string(p.Workplace),
		Description: p.Description,
		Posted:      posted,
		FirstSeen:   at,
	}
	res := m.Evaluate(mj, at)
	return e.matching.SaveMatches(ctx, userID, []matching.Result{res}, at)
}

type app struct {
	t    *testing.T
	h    http.Handler
	ids  *identity.Service
	mail *mailbox
	pool *pgxpool.Pool
}

func newApp(t *testing.T, opts ...func(*web.Server)) *app {
	t.Helper()
	pool := dbtest.AppPool(t)
	base, _ := url.Parse("https://jobs.example.org")
	mb := &mailbox{}
	ids := identity.NewService(pgstore.New(pool), mb, base)
	if err := ids.EnablePasskeys(base); err != nil {
		t.Fatal(err)
	}
	mux := http.NewServeMux()
	ring, err := crypto.NewKeyring(config.Secret(base64.RawURLEncoding.EncodeToString(bytes.Repeat([]byte{9}, 32))), "")
	if err != nil {
		t.Fatal(err)
	}
	env := crypto.NewEnvelope(ring, pool)
	dir, err := blob.NewDir(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = dir.Close() })
	pstore := profilestore.New(pool)
	profiles := profile.NewService(pstore, env)
	sealedFiles := blob.NewSealed(dir, env)
	docs := profile.NewDocuments(pstore, sealedFiles, env)
	items := profile.NewItems(pstore, env)
	stations := profile.NewStations(pstore, env)
	listings := matching.NewListings(matchingstore.New(pool))
	apps := application.NewService(applicationstore.New(pool))
	privacySvc := privacy.NewService(ids, profiles, items, docs, apps, listings, env, sealedFiles)
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	importer := cvimport.NewImporter(docs, profiles, stations, cvimport.NewExtractorFor(exe, 20*time.Second))
	dstore := discoverystore.New(pool)
	mstore := matchingstore.New(pool)
	discoverySvc := urlimport.NewService(urlimport.Options{
		Discovery:    dstore,
		Boards:       dstore,
		Matcher:      &testMatchEvaluator{matching: mstore},
		Queue:        testCrawlQueue{},
		Coverage:     dstore,
		Listed:       listings.Listed,
		AllowPrivate: true,
	})
	srv := &web.Server{Identity: ids, Profile: profiles, Documents: docs, Items: items, Stations: stations, Importer: importer,
		Jobs: listings, Discovery: discoverySvc, Apps: apps, Privacy: privacySvc, StyleGuide: true,
		Notify: notify.NewService(notifystore.New(pool), nil, nil, nil, "", nil),
		Logger: slog.New(slog.NewTextHandler(io.Discard, nil)),
		// as the dev stack
		Features: views.Features{Extension: true, HomeRunner: true, Ntfy: true, Mailbox: true}}
	for _, o := range opts {
		o(srv)
	}
	srv.Register(mux)
	return &app{t: t, h: httpx.RequestLog(httpx.Protect(httpx.Routes(mux), 1<<20, true, httpx.Upload{Path: "/documents", Max: web.MaxUpload},
		httpx.Upload{Path: "/setup/cv", Max: web.MaxUpload}), srv.Logger), ids: ids, mail: mb, pool: pool}
}

func (a *app) do(method, path string, form url.Values, cookie string, hdr map[string]string) *httptest.ResponseRecorder {
	a.t.Helper()
	var body io.Reader
	if form != nil {
		body = strings.NewReader(form.Encode())
	}
	req := httptest.NewRequest(method, "https://jobs.example.org"+path, body)
	if form != nil {
		req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	}
	req.Header.Set("Sec-Fetch-Site", "same-origin")
	if cookie != "" {
		req.AddCookie(&http.Cookie{Name: web.SessionCookie, Value: cookie})
	}
	for k, v := range hdr {
		req.Header.Set(k, v)
	}
	rec := httptest.NewRecorder()
	a.h.ServeHTTP(rec, req)
	return rec
}

func sessionFrom(t *testing.T, rec *httptest.ResponseRecorder) string {
	t.Helper()
	for _, c := range rec.Result().Cookies() {
		if c.Name == web.SessionCookie && c.Value != "" {
			if !c.Secure || !c.HttpOnly || c.SameSite != http.SameSiteLaxMode || c.Path != "/" {
				t.Fatalf("cookie flags: %+v", c)
			}
			return c.Value
		}
	}
	t.Fatalf("no session cookie (status %d)", rec.Code)
	return ""
}

func TestInvitationAndSignOut(t *testing.T) {
	a := newApp(t)
	link, _, err := a.ids.Invite(t.Context(), identity.InviteRequest{Email: "max.mustermann@example.com", Role: identity.RoleUser})
	if err != nil {
		t.Fatal(err)
	}
	path := strings.TrimPrefix(link, "https://jobs.example.org")

	rec := a.do(http.MethodGet, path, nil, "", nil)
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), "max.mustermann@example.com") {
		t.Fatalf("invite page %d: %s", rec.Code, rec.Body.String())
	}
	if rec.Header().Get("Cache-Control") != "no-store" {
		t.Errorf("Cache-Control = %q", rec.Header().Get("Cache-Control"))
	}

	// Empty name: form again with an error, no account.
	if rec := a.do(http.MethodPost, path, url.Values{"name": {"  "}, "locale": {"en"}}, "", nil); rec.Code != http.StatusUnprocessableEntity {
		t.Fatalf("empty name: %d", rec.Code)
	}
	rec = a.do(http.MethodPost, path, url.Values{"name": {"<script>alert(1)</script>"}, "locale": {"de"}}, "", nil)
	if rec.Code != http.StatusSeeOther || rec.Header().Get("Location") != "/setup" {
		t.Fatalf("accept: %d %s", rec.Code, rec.Header().Get("Location"))
	}
	session := sessionFrom(t, rec)

	home := a.do(http.MethodGet, "/", nil, session, nil)
	body := home.Body.String()
	if home.Code != http.StatusOK || !strings.Contains(body, "Dein Autopilot ist noch nicht eingerichtet.") || !strings.Contains(body, `lang="de"`) {
		t.Fatalf("home %d: %s", home.Code, body)
	}
	if strings.Contains(body, "<script>alert(1)") || !strings.Contains(body, "&lt;script&gt;") {
		t.Fatal("display name not escaped")
	}

	// The link works once.
	if rec := a.do(http.MethodGet, path, nil, "", nil); rec.Code != http.StatusBadRequest {
		t.Fatalf("reused invitation: %d", rec.Code)
	}

	out := a.do(http.MethodPost, "/logout", url.Values{}, session, nil)
	if out.Code != http.StatusSeeOther || out.Header().Get("Location") != "/login" {
		t.Fatalf("logout: %d", out.Code)
	}
	if rec := a.do(http.MethodGet, "/", nil, session, nil); rec.Code != http.StatusSeeOther {
		t.Fatalf("home after logout: %d", rec.Code)
	}
}

func TestMagicLinkSignIn(t *testing.T) {
	a := newApp(t)
	link, _, _ := a.ids.Invite(t.Context(), identity.InviteRequest{Email: "max@example.com", Role: identity.RoleUser})
	if _, _, err := a.ids.AcceptInvitation(t.Context(), link[strings.LastIndex(link, "/")+1:], "Max", "en"); err != nil {
		t.Fatal(err)
	}

	known := a.do(http.MethodPost, "/login", url.Values{"email": {"max@example.com"}}, "", nil)
	unknown := a.do(http.MethodPost, "/login", url.Values{"email": {"nobody@example.com"}}, "", nil)
	// Equal apart from the per-response nonce, which has a fixed length.
	if known.Code != http.StatusOK || withoutNonces(known.Body.String()) != withoutNonces(unknown.Body.String()) ||
		known.Body.Len() != unknown.Body.Len() {
		t.Fatal("answers for known and unknown addresses differ")
	}
	if a.mail.n != 1 {
		t.Fatalf("mails = %d", a.mail.n)
	}
	var signin string
	for _, f := range strings.Fields(a.mail.last.Text) {
		if strings.HasPrefix(f, "https://jobs.example.org/login/link/") {
			signin = strings.TrimPrefix(f, "https://jobs.example.org")
		}
	}

	// Opening the link only shows a button; mail scanners that GET it cannot use it up.
	if rec := a.do(http.MethodGet, signin, nil, "", nil); rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `method="post"`) {
		t.Fatalf("confirm page: %d", rec.Code)
	}
	rec := a.do(http.MethodPost, signin, url.Values{}, "", nil)
	session := sessionFrom(t, rec)
	if home := a.do(http.MethodGet, "/", nil, session, nil); home.Code != http.StatusOK || !strings.Contains(home.Body.String(), `>Max<`) {
		t.Fatalf("home %d", home.Code)
	}
	if rec := a.do(http.MethodPost, signin, url.Values{}, "", nil); rec.Code != http.StatusBadRequest {
		t.Fatalf("reused link: %d", rec.Code)
	}
	if rec := a.do(http.MethodGet, "/login/link/not-a-token", nil, "", nil); rec.Code != http.StatusBadRequest {
		t.Fatalf("malformed link: %d", rec.Code)
	}
}

func TestCrossSitePostIsRejected(t *testing.T) {
	a := newApp(t)
	rec := a.do(http.MethodPost, "/login", url.Values{"email": {"max@example.com"}}, "", map[string]string{"Sec-Fetch-Site": "cross-site"})
	if rec.Code != http.StatusForbidden {
		t.Fatalf("cross-site POST: %d", rec.Code)
	}
}

func TestSignInIsRateLimited(t *testing.T) {
	a := newApp(t)
	codes := map[int]int{}
	for range 12 {
		rec := a.do(http.MethodPost, "/login", url.Values{"email": {"x@example.com"}}, "", map[string]string{"X-Forwarded-For": "203.0.113.7"})
		codes[rec.Code]++
	}
	if codes[http.StatusOK] != 10 || codes[http.StatusTooManyRequests] != 2 {
		t.Fatalf("codes = %v", codes)
	}
	// Another client is not affected.
	if rec := a.do(http.MethodPost, "/login", url.Values{"email": {"x@example.com"}}, "", map[string]string{"X-Forwarded-For": "203.0.113.8"}); rec.Code != http.StatusOK {
		t.Fatalf("other client: %d", rec.Code)
	}
}

func TestPublicPages(t *testing.T) {
	a := newApp(t)
	if rec := a.do(http.MethodGet, "/", nil, "", nil); rec.Code != http.StatusSeeOther || rec.Header().Get("Location") != "/login" {
		t.Fatalf("home signed out: %d", rec.Code)
	}
	login := a.do(http.MethodGet, "/login", nil, "", map[string]string{"Accept-Language": "de-DE,de;q=0.9"})
	if !strings.Contains(login.Body.String(), "Anmeldelink senden") {
		t.Fatal("login page not German")
	}
	if rec := a.do(http.MethodGet, "/no/such/page", nil, "", nil); rec.Code != http.StatusNotFound {
		t.Fatalf("404: %d", rec.Code)
	}
	css := a.do(http.MethodGet, "/static/ui.css", nil, "", nil)
	if css.Code != http.StatusOK || !strings.HasPrefix(css.Header().Get("Cache-Control"), "public") {
		t.Fatalf("static: %d %q", css.Code, css.Header().Get("Cache-Control"))
	}
	if rec := a.do(http.MethodGet, "/", nil, "garbage", nil); rec.Code != http.StatusSeeOther {
		t.Fatalf("garbage cookie: %d", rec.Code)
	}
}

func TestErrorLogHasNoToken(t *testing.T) {
	pool := dbtest.AppPool(t)
	base, _ := url.Parse("https://jobs.example.org")
	var logs strings.Builder
	mux := http.NewServeMux()
	(&web.Server{Identity: identity.NewService(pgstore.New(pool), &mailbox{}, base),
		Logger: slog.New(slog.NewTextHandler(&logs, nil))}).Register(mux)
	a := &app{t: t, h: httpx.Protect(mux, 1<<20, true)}
	pool.Close() // every query fails from here on

	tok, _ := identity.NewToken()
	token := string(tok)
	rec := a.do(http.MethodPost, "/login/link/"+token, url.Values{}, "", nil)
	if rec.Code != http.StatusInternalServerError {
		t.Fatalf("status %d", rec.Code)
	}
	if out := logs.String(); strings.Contains(out, token) || !strings.Contains(out, "/login/link/{token}") {
		t.Fatalf("log = %q", out)
	}
}

func signedIn(t *testing.T, a *app) string {
	t.Helper()
	link, _, err := a.ids.Invite(t.Context(), identity.InviteRequest{Email: "max.mustermann@example.com", Role: identity.RoleUser})
	if err != nil {
		t.Fatal(err)
	}
	rec := a.do(http.MethodPost, strings.TrimPrefix(link, "https://jobs.example.org"), url.Values{"name": {"Max Mustermann"}, "locale": {"en"}}, "", nil)
	// A new account goes to the setup (#628).
	if loc := rec.Header().Get("Location"); loc != "/setup" {
		t.Fatalf("after the invitation: %d %s", rec.Code, loc)
	}
	return sessionFrom(t, rec)
}

func TestSessionCookieRotates(t *testing.T) {
	a := newApp(t)
	now := time.Now()
	a.ids.WithClock(func() time.Time { return now })
	first := signedIn(t, a)
	if c := a.do(http.MethodGet, "/jobs", nil, first, nil).Result().Cookies(); len(c) != 0 {
		t.Fatalf("fresh session set a cookie: %v", c)
	}
	now = now.Add(identity.SessionRotate)
	rec := a.do(http.MethodGet, "/", nil, first, nil)
	second := sessionFrom(t, rec)
	if rec.Code != http.StatusOK || second == first {
		t.Fatalf("rotation: %d, same token %v", rec.Code, second == first)
	}
	// Signing out with the new cookie ends the old token too.
	if rec := a.do(http.MethodPost, "/logout", url.Values{}, second, nil); rec.Code != http.StatusSeeOther {
		t.Fatalf("logout: %d", rec.Code)
	}
	for _, tok := range []string{first, second} {
		if rec := a.do(http.MethodGet, "/", nil, tok, nil); rec.Code != http.StatusSeeOther {
			t.Errorf("token still signed in after logout: %d", rec.Code)
		}
	}
}

func TestAccountSessions(t *testing.T) {
	a := newApp(t)
	here := signedIn(t, a)
	if err := a.ids.RequestMagicLink(t.Context(), "max.mustermann@example.com"); err != nil {
		t.Fatal(err)
	}
	var link string
	for _, w := range strings.Fields(a.mail.last.Text) {
		if strings.HasPrefix(w, "https://") {
			link = w
		}
	}
	other := sessionFrom(t, a.do(http.MethodPost, strings.TrimPrefix(link, "https://jobs.example.org"), url.Values{}, "", nil))

	page := a.do(http.MethodGet, "/settings/account", nil, here, nil)
	body := page.Body.String()
	if page.Code != http.StatusOK || strings.Count(body, "Signed in ") != 2 || !strings.Contains(body, "This device") ||
		!strings.Contains(body, "Sign-in link") || !strings.Contains(body, "Invitation") {
		t.Fatalf("account %d: %s", page.Code, body)
	}
	rec := a.do(http.MethodPost, "/account/sessions/others", url.Values{}, here, nil)
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), "Other sessions signed out: 1.") {
		t.Fatalf("sign out others %d: %s", rec.Code, rec.Body.String())
	}
	if rec := a.do(http.MethodGet, "/", nil, other, nil); rec.Code != http.StatusSeeOther {
		t.Errorf("other session still signed in: %d", rec.Code)
	}
	if rec := a.do(http.MethodGet, "/settings/account", nil, "", nil); rec.Code != http.StatusSeeOther {
		t.Errorf("account without session: %d", rec.Code)
	}
}

func TestSignOutOthersAsksForFreshSignIn(t *testing.T) {
	a := newApp(t)
	now := time.Now()
	a.ids.WithClock(func() time.Time { return now })
	here := signedIn(t, a)
	now = now.Add(identity.SessionFresh + identity.SessionRotate)
	rec := a.do(http.MethodPost, "/account/sessions/others", url.Values{}, here, nil)
	if rec.Code != http.StatusSeeOther || rec.Header().Get("Location") != "/login?reauth=1" {
		t.Fatalf("stale session: %d %s", rec.Code, rec.Header().Get("Location"))
	}
	if c := sessionFrom(t, rec); c == here {
		t.Error("token not rotated on the way")
	}
	page := a.do(http.MethodGet, "/login?reauth=1", nil, here, nil)
	if page.Code != http.StatusOK || !strings.Contains(page.Body.String(), "Sign in again to confirm") {
		t.Fatalf("reauth page %d", page.Code)
	}
}

func (a *app) json(path string, body any, cookie string) *httptest.ResponseRecorder {
	a.t.Helper()
	b, err := json.Marshal(body)
	if err != nil {
		a.t.Fatal(err)
	}
	req := httptest.NewRequest(http.MethodPost, "https://jobs.example.org"+path, bytes.NewReader(b))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Sec-Fetch-Site", "same-origin")
	if cookie != "" {
		req.AddCookie(&http.Cookie{Name: web.SessionCookie, Value: cookie})
	}
	rec := httptest.NewRecorder()
	a.h.ServeHTTP(rec, req)
	return rec
}

type optionsReply struct {
	Challenge string          `json:"challenge"`
	Options   json.RawMessage `json:"options"`
}

func options(t *testing.T, rec *httptest.ResponseRecorder) optionsReply {
	t.Helper()
	var o optionsReply
	if rec.Code != http.StatusOK || json.Unmarshal(rec.Body.Bytes(), &o) != nil || o.Challenge == "" {
		t.Fatalf("options %d: %s", rec.Code, rec.Body.String())
	}
	return o
}

func TestPasskeyPages(t *testing.T) {
	a := newApp(t)
	session := signedIn(t, a)
	key := softauthn.New("jobs.example.org", "https://jobs.example.org")

	o := options(t, a.json("/account/passkeys/options", map[string]any{}, session))
	cred, err := key.Create(o.Options)
	if err != nil {
		t.Fatal(err)
	}
	if rec := a.json("/account/passkeys", map[string]any{"challenge": o.Challenge, "name": "Laptop", "credential": json.RawMessage(cred)}, session); rec.Code != http.StatusCreated {
		t.Fatalf("register %d: %s", rec.Code, rec.Body.String())
	}
	page := a.do(http.MethodGet, "/settings/account?added=1", nil, session, nil).Body.String()
	if !strings.Contains(page, "Laptop") || !strings.Contains(page, "Passkey added") || !strings.Contains(page, `src="/static/js/passkey.js?v=`) {
		t.Fatalf("account page: %s", page)
	}
	if rec := a.json("/account/passkeys", map[string]any{"challenge": o.Challenge, "credential": json.RawMessage(cred), "extra": 1}, session); rec.Code != http.StatusBadRequest {
		t.Errorf("unknown field: %d", rec.Code)
	}

	login := a.do(http.MethodGet, "/login", nil, "", nil).Body.String()
	if !strings.Contains(login, `data-passkey="sign-in"`) || !strings.Contains(login, "Sign in with a passkey") {
		t.Fatalf("login page: %s", login)
	}
	o = options(t, a.json("/login/passkey/options", map[string]any{}, ""))
	assertion, err := key.Get(o.Options)
	if err != nil {
		t.Fatal(err)
	}
	rec := a.json("/login/passkey", map[string]any{"challenge": o.Challenge, "credential": json.RawMessage(assertion)}, "")
	if rec.Code != http.StatusNoContent {
		t.Fatalf("passkey login %d: %s", rec.Code, rec.Body.String())
	}
	fresh := sessionFrom(t, rec)
	if home := a.do(http.MethodGet, "/", nil, fresh, nil); home.Code != http.StatusOK {
		t.Fatalf("home after passkey login: %d", home.Code)
	}
	// The same answer again: refused, with a translated message.
	rec = a.json("/login/passkey", map[string]any{"challenge": o.Challenge, "credential": json.RawMessage(assertion)}, "")
	if rec.Code != http.StatusBadRequest || !strings.Contains(rec.Body.String(), "did not work") {
		t.Errorf("replay %d: %s", rec.Code, rec.Body.String())
	}

	js := a.do(http.MethodGet, "/static/js/passkey.js", nil, "", nil)
	if js.Code != http.StatusOK || !strings.Contains(js.Header().Get("Content-Type"), "javascript") {
		t.Errorf("script %d %q", js.Code, js.Header().Get("Content-Type"))
	}
	if rec := a.do(http.MethodPost, "/account/passkeys/"+base64.RawURLEncoding.EncodeToString(key.ID)+"/delete", url.Values{}, fresh, nil); rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), "Passkey removed") {
		t.Errorf("remove %d", rec.Code)
	}
}

func TestPasskeyRegistrationNeedsFreshSignIn(t *testing.T) {
	a := newApp(t)
	now := time.Now()
	a.ids.WithClock(func() time.Time { return now })
	session := signedIn(t, a)
	now = now.Add(identity.SessionFresh)
	rec := a.json("/account/passkeys/options", map[string]any{}, session)
	if rec.Code != http.StatusForbidden || !strings.Contains(rec.Body.String(), "sign in again") {
		t.Fatalf("stale session %d: %s", rec.Code, rec.Body.String())
	}
	if rec := a.json("/account/passkeys/options", map[string]any{}, ""); rec.Code != http.StatusForbidden {
		t.Errorf("signed out: %d", rec.Code)
	}
}

func TestPasskeyNudgeAndRecovery(t *testing.T) {
	a := newApp(t)
	session := signedIn(t, a)
	startAutopilot(t, a, session, "approve") // first things first: the hint comes once the autopilot is set up
	if home := a.do(http.MethodGet, "/", nil, session, nil).Body.String(); !strings.Contains(home, "Add a passkey now") {
		t.Fatalf("no nudge without passkey: %s", home)
	}
	recDismiss := a.do(http.MethodPost, "/account/passkeys/nudge/dismiss", nil, session, nil)
	if recDismiss.Code != http.StatusSeeOther {
		t.Fatalf("dismiss nudge %d", recDismiss.Code)
	}
	var dismissedCookie *http.Cookie
	for _, c := range recDismiss.Result().Cookies() {
		if c.Name == "getafjob_passkey_nudge" {
			dismissedCookie = c
		}
	}
	if dismissedCookie == nil || dismissedCookie.Value != "1" || !dismissedCookie.HttpOnly || !dismissedCookie.Secure || dismissedCookie.SameSite != http.SameSiteLaxMode {
		t.Fatalf("unexpected nudge cookie: %+v", dismissedCookie)
	}
	if home := a.do(http.MethodGet, "/", nil, "", map[string]string{
		"Cookie": web.SessionCookie + "=" + session + "; getafjob_passkey_nudge=1",
	}).Body.String(); strings.Contains(home, "Add a passkey now") {
		t.Errorf("nudge still shown after dismiss: %s", home)
	}
	key := softauthn.New("jobs.example.org", "https://jobs.example.org")
	o := options(t, a.json("/account/passkeys/options", map[string]any{}, session))
	cred, _ := key.Create(o.Options)
	if rec := a.json("/account/passkeys", map[string]any{"challenge": o.Challenge, "credential": json.RawMessage(cred)}, session); rec.Code != http.StatusCreated {
		t.Fatalf("register %d", rec.Code)
	}
	if home := a.do(http.MethodGet, "/", nil, session, nil).Body.String(); strings.Contains(home, "Add a passkey now") {
		t.Error("nudge with a passkey")
	}

	// The login form answers as for anyone, but starts a recovery instead of mailing a link.
	if rec := a.do(http.MethodPost, "/login", url.Values{"email": {"max.mustermann@example.com"}}, "", nil); rec.Code != http.StatusOK {
		t.Fatalf("login %d", rec.Code)
	}
	if strings.Contains(a.mail.last.Text, "/login/link/") {
		t.Fatal("a sign-in link was mailed to an account with a passkey")
	}
	page := a.do(http.MethodGet, "/settings/account", nil, session, nil).Body.String()
	if !strings.Contains(page, "without your passkey") || !strings.Contains(page, "Cancel this request") {
		t.Fatalf("account page without the pending recovery: %s", page)
	}
	rec := a.do(http.MethodPost, "/account/recovery/cancel", url.Values{}, session, nil)
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), "The request was canceled") {
		t.Fatalf("cancel %d", rec.Code)
	}
}

func TestProfilePage(t *testing.T) {
	a := newApp(t)
	session := signedIn(t, a)
	if rec := a.do(http.MethodGet, "/profile", nil, "", nil); rec.Code != http.StatusSeeOther {
		t.Fatalf("profile without session: %d", rec.Code)
	}
	get := func() string { return a.do(http.MethodGet, "/profile", nil, session, nil).Body.String() }
	// What forms ask for and the profile lacks stands first and is stored on its own.
	body := get()
	for _, want := range []string{`name="version" value="0"`, `action="/profile/facts"`, `id="gap-phone"`, `name="visa" value="1"`} {
		if !strings.Contains(body, want) {
			t.Fatalf("empty profile lacks %q: %s", want, body)
		}
	}
	if rec := a.do(http.MethodPost, "/profile/facts", url.Values{"phone": {"+49 30 1234567"}, "notice_period": {"3 months"}, "city": {""}, "visa": {"1"}, "work_eu": {"on"}}, session, nil); rec.Code != http.StatusSeeOther {
		t.Fatalf("facts %d", rec.Code)
	}
	body = get()
	if strings.Contains(body, `id="gap-phone"`) || strings.Contains(body, `name="visa"`) || !strings.Contains(body, `id="gap-city"`) || !strings.Contains(body, `value="3 months"`) {
		t.Fatal("answered facts are still missing, or open ones are gone")
	}
	if rec := a.do(http.MethodPost, "/profile/facts", url.Values{"email": {"nonsense"}}, session, nil); rec.Code != http.StatusUnprocessableEntity || !strings.Contains(rec.Body.String(), "Enter a plain e-mail address") {
		t.Fatalf("invalid fact %d", rec.Code)
	}

	form := url.Values{"version": {"1"}, "first_name": {"Max"}, "last_name": {"Mustermann"}, "email": {"max.mustermann@example.org"},
		"phone": {"+49 30 1234567"}, "github": {"github.com/maxmustermann"}, "skills": {"Go, PostgreSQL\nKubernetes"},
		"languages": {"German: native\nEnglish: C1"}, "needs_sponsorship": {"no"}}
	if rec := a.do(http.MethodPost, "/profile", form, session, nil); rec.Code != http.StatusSeeOther || rec.Header().Get("Location") != "/profile" {
		t.Fatalf("save %d", rec.Code)
	}
	body = get()
	for _, want := range []string{`value="Mustermann"`, `value="https://github.com/maxmustermann"`, "Go\nPostgreSQL\nKubernetes",
		"German: native\nEnglish: C1", `<option value="no" selected>No</option>`, `name="version" value="2"`} {
		if !strings.Contains(body, want) {
			t.Errorf("profile page lacks %q", want)
		}
	}
	// The form does not show the visa answer of the autopilot page, so it keeps it.
	if page := a.do(http.MethodGet, "/autopilot", nil, session, nil).Body.String(); !regexp.MustCompile(`name="work_eu"[^>]*checked`).MatchString(page) {
		t.Error("saving the profile dropped an answer of the autopilot page")
	}

	// Errors: the form comes back with the typed values and a message per field.
	form.Set("version", "2")
	form.Set("email", "Max <max@example.org>")
	rec := a.do(http.MethodPost, "/profile", form, session, nil)
	if rec.Code != http.StatusUnprocessableEntity || !strings.Contains(rec.Body.String(), "Enter a plain e-mail address") ||
		!strings.Contains(rec.Body.String(), `aria-invalid="true"`) {
		t.Fatalf("invalid save %d: %s", rec.Code, rec.Body.String())
	}
	// A stale version: conflict with the current data.
	form.Set("email", "max@example.org")
	form.Set("version", "0")
	if rec := a.do(http.MethodPost, "/profile", form, session, nil); rec.Code != http.StatusConflict || !strings.Contains(rec.Body.String(), "another tab") {
		t.Fatalf("stale save %d", rec.Code)
	}
	// Every field has its own id, so each label names its field.
	ids := map[string]int{}
	for _, m := range regexp.MustCompile(` id="([^"]+)"`).FindAllStringSubmatch(get(), -1) {
		if ids[m[1]]++; ids[m[1]] == 2 {
			t.Errorf("duplicate id %q on /profile", m[1])
		}
	}
	// The pages that became sections lead there.
	for old, want := range map[string]string{"/documents": "/profile#documents", "/answers": "/profile#answers", "/texts": "/profile#answers"} {
		if rec := a.do(http.MethodGet, old, nil, session, nil); rec.Code != http.StatusMovedPermanently || rec.Header().Get("Location") != want {
			t.Errorf("%s: %d %s", old, rec.Code, rec.Header().Get("Location"))
		}
	}
}

func TestNotificationSettings(t *testing.T) {
	a := newApp(t)
	session := signedIn(t, a)
	get := func() string {
		return a.do(http.MethodGet, "/settings/notifications", nil, session, nil).Body.String()
	}
	checked := func(body, field string) bool {
		return regexp.MustCompile(`<input[^>]*name="` + field + `"[^>]*checked`).MatchString(body)
	}
	// New jobs that fit are announced unless turned off (#717). Only mails about what needs the user start on. Without a
	// key there is no web push.
	body := get()
	if !checked(body, "push_new_jobs") {
		t.Error("alerts on new jobs are off by default")
	}
	if strings.Contains(body, `name="push"`) {
		t.Error("web push is offered without a key")
	}
	fields := []string{"mail_needs_you", "mail_new_jobs", "mail_summary"}
	for _, f := range fields {
		if !strings.Contains(body, `name="`+f+`"`) || checked(body, f) != (f == "mail_needs_you") {
			t.Errorf("%s: wrong start", f)
		}
	}
	if rec := a.do(http.MethodPost, "/settings/notifications", url.Values{"mail_needs_you": {"on"}}, session, nil); rec.Code != http.StatusSeeOther {
		t.Fatalf("save %d", rec.Code)
	}
	body = get()
	for _, f := range append(fields, "push_new_jobs") {
		if checked(body, f) != (f == "mail_needs_you") {
			t.Errorf("%s: checked %v after saving", f, checked(body, f))
		}
	}
	// Invalid values come back as an error; nothing is saved.
	rec := a.do(http.MethodPost, "/settings/notifications", url.Values{"summary_time": {"25:00"}}, session, nil)
	if rec.Code != http.StatusUnprocessableEntity || !strings.Contains(rec.Body.String(), "This value is not valid.") {
		t.Fatalf("invalid time %d: %s", rec.Code, rec.Body.String())
	}
	if strings.Contains(get(), "25:00") {
		t.Error("an invalid time was saved")
	}
}

func TestProfileStations(t *testing.T) {
	a := newApp(t)
	session := signedIn(t, a)
	get := func() string { return a.do(http.MethodGet, "/profile", nil, session, nil).Body.String() }
	for _, c := range []struct {
		kind, part string
		one, two   url.Values
		change     string
	}{
		{"experiences", "stations", url.Values{"title": {"Junior Dev"}, "company": {"Company 1"}, "start_date": {"2019"}, "end_date": {"2021"}, "workplace_type": {"onsite"}, "bullets": {"Built tools\nRan them"}},
			url.Values{"title": {"Senior Dev"}, "company": {"Company 2"}, "start_date": {"2021"}, "is_current": {"on"}, "workplace_type": {"remote"}}, "title"},
		{"educations", "education", url.Values{"degree": {"B.Sc."}, "institution": {"Uni 1"}, "start_date": {"2015"}, "end_date": {"2018"}, "grade": {"1.7"}},
			url.Values{"degree": {"M.Sc."}, "institution": {"Uni 2"}, "start_date": {"2018"}, "end_date": {"2020"}}, "degree"},
	} {
		path := "/profile/" + c.kind
		post := func(to string, form url.Values) {
			t.Helper()
			if rec := a.do(http.MethodPost, path+to, form, session, nil); rec.Code != http.StatusSeeOther || rec.Header().Get("Location") != "/profile#"+c.part {
				t.Fatalf("%s: %d %s", path+to, rec.Code, rec.Header().Get("Location"))
			}
		}
		order := func() (ids []string) {
			for _, m := range regexp.MustCompile(`action="`+path+`/([0-9a-f-]{36})"`).FindAllStringSubmatch(get(), -1) {
				ids = append(ids, m[1])
			}
			return ids
		}
		post("", c.one)
		post("", c.two)
		ids := order()
		if len(ids) != 2 {
			t.Fatalf("%s: %v", c.kind, ids)
		}
		post("/"+ids[1]+"/up", nil)
		if got := order(); got[0] != ids[1] {
			t.Errorf("%s: not moved up: %v", c.kind, got)
		}
		c.one.Set(c.change, "Changed Entry")
		post("/"+ids[0], c.one)
		if !strings.Contains(get(), "Changed Entry") {
			t.Errorf("%s: change not stored", c.kind)
		}
		post("/"+ids[0]+"/delete", nil)
		if got := order(); len(got) != 1 || got[0] != ids[1] {
			t.Errorf("%s: after delete %v", c.kind, got)
		}
		// An empty entry comes back on the profile page instead of the error page.
		if rec := a.do(http.MethodPost, path, url.Values{c.change: {""}}, session, nil); rec.Code != http.StatusUnprocessableEntity || !strings.Contains(rec.Body.String(), "was not saved") {
			t.Errorf("%s: empty entry %d", c.kind, rec.Code)
		}
		if rec := a.do(http.MethodPost, path+"/"+ids[1]+"/nonsense", nil, session, nil); rec.Code != http.StatusNotFound {
			t.Errorf("%s: unknown step %d", c.kind, rec.Code)
		}
	}
}

func (a *app) upload(kind, name string, data []byte, cookie string) *httptest.ResponseRecorder {
	a.t.Helper()
	var buf bytes.Buffer
	mw := multipart.NewWriter(&buf)
	_ = mw.WriteField("kind", kind)
	fw, err := mw.CreateFormFile("file", name)
	if err != nil {
		a.t.Fatal(err)
	}
	_, _ = fw.Write(data)
	_ = mw.Close()
	req := httptest.NewRequest(http.MethodPost, "https://jobs.example.org/documents", &buf)
	req.Header.Set("Content-Type", mw.FormDataContentType())
	req.Header.Set("Sec-Fetch-Site", "same-origin")
	req.AddCookie(&http.Cookie{Name: web.SessionCookie, Value: cookie})
	rec := httptest.NewRecorder()
	a.h.ServeHTTP(rec, req)
	return rec
}

func TestDocuments(t *testing.T) {
	a := newApp(t)
	session := signedIn(t, a)
	pdf := []byte("%PDF-1.7\nCV of Max Mustermann")
	// A CV whose text cannot be read is stored all the same, and the page says so.
	if rec := a.upload("cv", "CV Max.pdf", pdf, session); rec.Code != http.StatusSeeOther || flashOf(rec) != "flash.documents.unread_failed" {
		t.Fatalf("upload %d %s", rec.Code, flashOf(rec))
	}
	page := a.do(http.MethodGet, "/profile", nil, session, nil).Body.String()
	m := regexp.MustCompile(`data-doc="([0-9a-f-]{36})"`).FindStringSubmatch(page)
	if m == nil || !strings.Contains(page, "CV Max.pdf") || strings.Contains(page, "/variant") {
		t.Fatalf("documents: %s", page) // one CV needs no choice between CVs
	}
	id := m[1]

	dl := a.do(http.MethodGet, "/documents/"+id, nil, session, nil)
	if dl.Code != http.StatusOK || !bytes.Equal(dl.Body.Bytes(), pdf) || dl.Header().Get("Content-Type") != "application/pdf" ||
		!strings.HasPrefix(dl.Header().Get("Content-Disposition"), "attachment") || !strings.HasPrefix(dl.Header().Get("Content-Security-Policy"), "sandbox") {
		t.Fatalf("download %d %v", dl.Code, dl.Header())
	}
	if rec := a.upload("cv", "CV Max DE.pdf", append(pdf, '2'), session); rec.Code != http.StatusSeeOther {
		t.Fatalf("second CV %d", rec.Code)
	}
	if rec := a.do(http.MethodPost, "/documents/"+id+"/variant", url.Values{"label": {"Platform"}, "language": {"en"}, "focus": {"platform, kubernetes"}}, session, nil); rec.Code != http.StatusSeeOther {
		t.Fatalf("variant %d", rec.Code)
	}
	if page := a.do(http.MethodGet, "/profile", nil, session, nil).Body.String(); !strings.Contains(page, `value="platform, kubernetes"`) || !strings.Contains(page, ">Platform</a>") {
		t.Error("the variant is not on the page")
	}

	// A disguised file, an oversized one and a stranger.
	if rec := a.upload("cv", "cv.pdf", []byte("<html><script>alert(1)</script>"), session); rec.Code != http.StatusUnprocessableEntity {
		t.Errorf("html as pdf: %d", rec.Code)
	}
	if rec := a.upload("cv", "big.pdf", append([]byte("%PDF-"), make([]byte, 10<<20)...), session); rec.Code != http.StatusRequestEntityTooLarge {
		t.Errorf("oversized: %d", rec.Code)
	}
	link, _, err := a.ids.Invite(t.Context(), identity.InviteRequest{Email: "erika.mustermann@example.com", Role: identity.RoleUser})
	if err != nil {
		t.Fatal(err)
	}
	erika := sessionFrom(t, a.do(http.MethodPost, strings.TrimPrefix(link, "https://jobs.example.org"), url.Values{"name": {"Erika"}, "locale": {"en"}}, "", nil))
	if rec := a.do(http.MethodGet, "/documents/"+id, nil, erika, nil); rec.Code != http.StatusNotFound {
		t.Errorf("erika downloads max's CV: %d", rec.Code)
	}
	for _, step := range []string{"delete", "variant", "read"} {
		if rec := a.do(http.MethodPost, "/documents/"+id+"/"+step, url.Values{}, erika, nil); rec.Code != http.StatusNotFound {
			t.Errorf("erika posts %s for max's CV: %d", step, rec.Code)
		}
	}
	if rec := a.do(http.MethodPost, "/documents/"+id+"/delete", url.Values{}, session, nil); rec.Code != http.StatusSeeOther || strings.Contains(a.do(http.MethodGet, "/profile", nil, session, nil).Body.String(), id) {
		t.Errorf("delete: %d", rec.Code)
	}
}

func TestAnswersAndCoverLetters(t *testing.T) {
	a := newApp(t)
	session := signedIn(t, a)
	profilePage := func(session string) string {
		return a.do(http.MethodGet, "/profile", nil, session, nil).Body.String()
	}
	if rec := a.do(http.MethodPost, "/answers", url.Values{"question": {"Why us? *"}, "answer": {"Because of the product."}}, session, nil); rec.Code != http.StatusSeeOther {
		t.Fatalf("add answer %d", rec.Code)
	}
	page := profilePage(session)
	m := regexp.MustCompile(`data-answer="([0-9a-f-]{36})"`).FindStringSubmatch(page)
	if m == nil || !strings.Contains(page, "Because of the product.") {
		t.Fatalf("answers: %s", page)
	}
	id := m[1]
	// What was typed is still there when an entry is refused.
	if rec := a.do(http.MethodPost, "/answers", url.Values{"question": {"Why go?"}, "answer": {""}}, session, nil); rec.Code != http.StatusUnprocessableEntity ||
		!strings.Contains(rec.Body.String(), `value="Why go?"`) || !strings.Contains(rec.Body.String(), "This field is required.") {
		t.Fatalf("empty answer %d", rec.Code)
	}
	if rec := a.do(http.MethodPost, "/answers/"+id, url.Values{"question": {"Why us?"}, "answer": {"Changed."}}, session, nil); rec.Code != http.StatusSeeOther {
		t.Fatalf("edit %d", rec.Code)
	}
	if body := profilePage(session); !strings.Contains(body, "Changed.") || strings.Count(body, "data-answer=") != 1 {
		t.Fatalf("after edit: %s", body)
	}

	if rec := a.do(http.MethodPost, "/texts", url.Values{"name": {"Cover letter"}, "language": {"en"}, "body": {"Dear {company} team"}}, session, nil); rec.Code != http.StatusSeeOther {
		t.Fatalf("add cover letter %d", rec.Code)
	}
	rec := a.do(http.MethodPost, "/texts", url.Values{"name": {"Cover letter"}, "body": {"Hi {employer}"}}, session, nil)
	if rec.Code != http.StatusUnprocessableEntity || !strings.Contains(rec.Body.String(), "Unknown placeholder") || !strings.Contains(rec.Body.String(), "Hi {employer}") {
		t.Fatalf("typo %d", rec.Code)
	}
	if body := profilePage(session); !strings.Contains(body, "Dear {company} team") || !strings.Contains(body, "{job_title}") {
		t.Fatalf("cover letters: %s", body)
	}

	link, _, _ := a.ids.Invite(t.Context(), identity.InviteRequest{Email: "erika.mustermann@example.com", Role: identity.RoleUser})
	erika := sessionFrom(t, a.do(http.MethodPost, strings.TrimPrefix(link, "https://jobs.example.org"), url.Values{"name": {"Erika"}, "locale": {"en"}}, "", nil))
	if rec := a.do(http.MethodPost, "/answers/"+id+"/delete", url.Values{}, erika, nil); rec.Code != http.StatusNotFound {
		t.Errorf("erika deletes max's answer: %d", rec.Code)
	}
	if strings.Contains(profilePage(erika), "Changed.") {
		t.Error("erika sees max's answers")
	}
	if rec := a.do(http.MethodPost, "/answers/"+id+"/delete", url.Values{}, session, nil); rec.Code != http.StatusSeeOther || strings.Contains(profilePage(session), id) {
		t.Errorf("delete %d", rec.Code)
	}
}

// TestMain lets the test binary act as the CV text child process.
func TestMain(m *testing.M) {
	if len(os.Args) > 1 && os.Args[1] == cvimport.ChildCommand {
		os.Exit(cvimport.RunChild(os.Args[2:], os.Stdin, os.Stdout))
	}
	os.Exit(m.Run())
}

func cvDocx(t *testing.T, lines ...string) []byte {
	t.Helper()
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	w, _ := zw.Create("[Content_Types].xml")
	_, _ = w.Write([]byte("<Types/>"))
	w, _ = zw.Create("word/document.xml")
	_, _ = w.Write([]byte(`<w:document xmlns:w="http://schemas.openxmlformats.org/wordprocessingml/2006/main"><w:body>`))
	for _, l := range lines {
		_, _ = w.Write([]byte("<w:p><w:r><w:t>" + l + "</w:t></w:r></w:p>"))
	}
	_, _ = w.Write([]byte("</w:body></w:document>"))
	_ = zw.Close()
	return buf.Bytes()
}

func TestCVFillsTheProfile(t *testing.T) {
	a := newApp(t)
	session := signedIn(t, a)
	if rec := a.do(http.MethodPost, "/profile", url.Values{"version": {"0"}, "first_name": {"Maximilian"}}, session, nil); rec.Code != http.StatusSeeOther {
		t.Fatalf("profile %d", rec.Code)
	}
	cv := cvDocx(t, "Max Mustermann", "10115 Berlin", "max.mustermann@example.org | +49 30 1234567",
		"Summary", "Platform engineer with eight years of experience in Go, Kubernetes and PostgreSQL in production.",
		"Experience", "Senior Platform Engineer at Muster GmbH 01/2021 - present", "• Built cloud developer platform",
		"Education", "M.Sc. Computer Science, TU Berlin 2016 - 2018", "Skills", "Go, Kubernetes, PostgreSQL",
		"Languages", "German: native", "English: C1")
	if rec := a.upload("cv", "cv.docx", cv, session); rec.Code != http.StatusSeeOther || flashOf(rec) != "flash.documents.read" {
		t.Fatalf("upload %d %s", rec.Code, flashOf(rec))
	}
	body := a.do(http.MethodGet, "/profile", nil, session, nil).Body.String()
	// What was entered before stays; the years in total come from the stations (#631).
	years := profile.YearsOfExperience([]profile.WorkExperience{{StartDate: "2021-01", IsCurrent: true}}, time.Now())
	for _, want := range []string{`value="Maximilian"`, `value="Mustermann"`, `value="max.mustermann@example.org"`, `value="Berlin"`,
		"Go\nKubernetes\nPostgreSQL", "German: native", `value="Senior Platform Engineer"`, "Built cloud developer platform", "TU Berlin", `value="` + years + `"`} {
		if !strings.Contains(body, want) {
			t.Errorf("profile lacks %q", want)
		}
	}
	// Reading it again adds nothing.
	id := regexp.MustCompile(`data-doc="([0-9a-f-]{36})"`).FindStringSubmatch(body)
	if id == nil {
		t.Fatal("the CV is not on the page")
	}
	if rec := a.do(http.MethodPost, "/documents/"+id[1]+"/read", nil, session, nil); rec.Code != http.StatusSeeOther || flashOf(rec) != "flash.documents.known" {
		t.Errorf("read again: %d %s", rec.Code, flashOf(rec))
	}
}

func (a *app) uploadTo(path, name string, data []byte, cookie string) *httptest.ResponseRecorder {
	a.t.Helper()
	var buf bytes.Buffer
	mw := multipart.NewWriter(&buf)
	_ = mw.WriteField("kind", "cv")
	fw, _ := mw.CreateFormFile("file", name)
	_, _ = fw.Write(data)
	_ = mw.Close()
	req := httptest.NewRequest(http.MethodPost, "https://jobs.example.org"+path, &buf)
	req.Header.Set("Content-Type", mw.FormDataContentType())
	req.Header.Set("Sec-Fetch-Site", "same-origin")
	req.AddCookie(&http.Cookie{Name: web.SessionCookie, Value: cookie})
	rec := httptest.NewRecorder()
	a.h.ServeHTTP(rec, req)
	return rec
}

// About six clicks from the invitation to the first application: the CV, a look at what is missing, start.
func TestSetup(t *testing.T) {
	a := newApp(t)
	session := signedIn(t, a)
	get := func(path string) string { return a.do(http.MethodGet, path, nil, session, nil).Body.String() }
	resume := func(want string) {
		t.Helper()
		if rec := a.do(http.MethodGet, "/setup", nil, session, nil); rec.Header().Get("Location") != want {
			t.Fatalf("resume at %s, want %s", rec.Header().Get("Location"), want)
		}
	}
	resume("/setup/cv")
	// The setup has no navigation, only the brand and a way out (#641).
	page := get("/setup/cv")
	for _, want := range []string{"data-setup-later", `data-setup-step="cv"`, `href="/setup/check"`} {
		if !strings.Contains(page, want) {
			t.Errorf("cv step lacks %q", want)
		}
	}
	if strings.Contains(page, `class="shell-side"`) {
		t.Error("cv step shows the navigation")
	}
	cv := cvDocx(t, "Max Mustermann", "10115 Berlin", "max.mustermann@example.org | +49 30 1234567",
		"Summary", "Platform engineer with eight years of experience in Go, Kubernetes and PostgreSQL in production.",
		"Experience", "Senior Platform Engineer at Muster GmbH 01/2021 - present", "Backend Developer, Beispiel AG 2017 - 2020",
		"Skills", "Go, Kubernetes")
	if rec := a.uploadTo("/setup/cv", "cv.docx", cv, session); rec.Code != http.StatusSeeOther || rec.Header().Get("Location") != "/setup/check" {
		t.Fatalf("cv step %d %s: %s", rec.Code, rec.Header().Get("Location"), rec.Body.String())
	}

	// What the CV says is filled in and folded; the search starts from its job title, and what is missing is asked.
	page = get("/setup/check")
	for _, want := range []string{`value="Mustermann"`, "Senior Platform Engineer", "Berlin", `name="work_eu"`, `data-gap=`, `data-known=`} {
		if !strings.Contains(page, want) {
			t.Errorf("check step lacks %q", want)
		}
	}
	form := url.Values{"first_name": {"Max"}, "last_name": {"Mustermann"}, "email": {"bad"}, "phone": {"+49 30 1234567"}, "city": {"Berlin"}, "country": {"Germany"},
		"notice_period": {"3 months"}, "salary_expectation": {"80000"}, "titles": {"Platform Engineer"}, "locations": {"Berlin"}, "remote": {"on"}, "work_eu": {"on"}}
	if rec := a.do(http.MethodPost, "/setup/check", form, session, nil); rec.Code != http.StatusUnprocessableEntity || !strings.Contains(rec.Body.String(), `value="bad"`) {
		t.Fatalf("invalid mail %d", rec.Code)
	}
	form.Set("email", "max.mustermann@example.org")
	titles := form.Get("titles")
	form.Set("titles", "")
	if rec := a.do(http.MethodPost, "/setup/check", form, session, nil); rec.Code != http.StatusUnprocessableEntity {
		t.Fatalf("without a job title %d", rec.Code)
	}
	form.Set("titles", titles)
	if rec := a.do(http.MethodPost, "/setup/check", form, session, nil); rec.Header().Get("Location") != "/setup/start" {
		t.Fatalf("check %d: %s", rec.Code, rec.Body.String())
	}
	resume("/setup/start")

	// Sending by itself is the proposal; the user starts it, with or without the mandate.
	page = get("/setup/start")
	for _, want := range []string{`value="autonomous" checked`, `name="mandate"`, "Start the autopilot"} {
		if !strings.Contains(page, want) {
			t.Errorf("start step lacks %q", want)
		}
	}
	if strings.Contains(page, `name="mandate" checked`) {
		t.Error("the mandate is ticked before the user gave it")
	}
	if rec := a.do(http.MethodPost, "/setup/start", url.Values{"mode": {"autonomous"}, "daily_limit": {"8"}, "mandate": {"on"}, "mail_needs_you": {"on"}}, session, nil); rec.Code != http.StatusSeeOther || rec.Header().Get("Location") != "/" {
		t.Fatalf("start %d %s", rec.Code, rec.Header().Get("Location"))
	}
	u, err := a.ids.UserByEmail(t.Context(), "max.mustermann@example.com")
	if err != nil {
		t.Fatal(err)
	}
	if st, err := application.NewService(applicationstore.New(a.pool)).Settings(t.Context(), u.ID); err != nil || st.Level != application.LevelAutonomous || st.DailyLimit != 8 || st.Mandate == nil {
		t.Fatalf("settings = %+v %v", st, err)
	}
	if home := get("/"); !strings.Contains(home, "0 of 8 sent") || strings.Contains(home, `data-autopilot="setup"`) {
		t.Fatalf("Today after the start: %s", home)
	}
	if !regexp.MustCompile(`name="mail_needs_you"[^>]*checked`).MatchString(get("/settings/notifications")) {
		t.Error("the mail when something needs the user is off")
	}

	// Bookmarks of the earlier assistants lead to the step that holds their fields now.
	for old, want := range map[string]string{"/setup/history": "/setup/check", "/setup/profile": "/setup/check", "/setup/search": "/setup/check", "/setup/automation": "/setup/start", "/setup/matches": "/setup/start"} {
		if rec := a.do(http.MethodGet, old, nil, session, nil); rec.Code != http.StatusMovedPermanently || rec.Header().Get("Location") != want {
			t.Errorf("old step %s: %d %s", old, rec.Code, rec.Header().Get("Location"))
		}
	}
	if rec := a.do(http.MethodGet, "/setup/nonsense", nil, session, nil); rec.Code != http.StatusNotFound {
		t.Errorf("unknown step %d", rec.Code)
	}
}

func TestPrivacyExportAndDelete(t *testing.T) {
	a := newApp(t)

	// 1. GET /privacy is public and rendered in German and English
	enPage := a.do(http.MethodGet, "/privacy", nil, "", map[string]string{"Accept-Language": "en"}).Body.String()
	if !strings.Contains(enPage, "Privacy notice") || !strings.Contains(enPage, "envelope encryption") {
		t.Errorf("privacy page EN missing expected headings: %s", enPage)
	}
	dePage := a.do(http.MethodGet, "/privacy", nil, "", map[string]string{"Accept-Language": "de"}).Body.String()
	if !strings.Contains(dePage, "Datenschutzerklärung") || !strings.Contains(dePage, "Envelope-Verschlüsselung") {
		t.Errorf("privacy page DE missing expected headings: %s", dePage)
	}

	// 2. Unauthenticated access to /account/export and /account/delete redirects to login
	if rec := a.do(http.MethodGet, "/account/export", nil, "", nil); rec.Code != http.StatusSeeOther || rec.Header().Get("Location") != "/login" {
		t.Fatalf("export unauthenticated = %d, want 303 to /login", rec.Code)
	}
	if rec := a.do(http.MethodPost, "/account/delete", nil, "", nil); rec.Code != http.StatusSeeOther || rec.Header().Get("Location") != "/login" {
		t.Fatalf("delete unauthenticated = %d, want 303 to /login", rec.Code)
	}

	// 3. Sign in a user via invitation
	link, _, err := a.ids.Invite(t.Context(), identity.InviteRequest{Email: "privacy-user@example.com", Role: identity.RoleUser})
	if err != nil {
		t.Fatal(err)
	}
	path := strings.TrimPrefix(link, "https://jobs.example.org")
	rec := a.do(http.MethodPost, path, url.Values{"name": {"Privacy Tester"}, "locale": {"en"}}, "", nil)
	if rec.Code != http.StatusSeeOther {
		t.Fatalf("invite accept: %d", rec.Code)
	}
	session := sessionFrom(t, rec)

	// 4. View account page and verify privacy section is present
	accPage := a.do(http.MethodGet, "/settings/account", nil, session, nil).Body.String()
	if !strings.Contains(accPage, "Privacy and your data") {
		t.Errorf("account page lacks privacy section: %s", accPage)
	}

	// 5. GET /account/export returns a valid ZIP archive
	exportRec := a.do(http.MethodGet, "/account/export", nil, session, nil)
	if exportRec.Code != http.StatusOK {
		t.Fatalf("export = %d, want 200", exportRec.Code)
	}
	if ct := exportRec.Header().Get("Content-Type"); ct != "application/zip" {
		t.Errorf("export Content-Type = %q, want application/zip", ct)
	}
	bodyBytes := exportRec.Body.Bytes()
	zr, err := zip.NewReader(bytes.NewReader(bodyBytes), int64(len(bodyBytes)))
	if err != nil {
		t.Fatalf("zip reader failed: %v", err)
	}
	foundFiles := map[string]bool{}
	for _, f := range zr.File {
		foundFiles[f.Name] = true
	}
	for _, expected := range []string{"profile.json", "applications.json", "matches.json", "settings.json", "audit_events.json"} {
		if !foundFiles[expected] {
			t.Errorf("export archive missing expected file: %s", expected)
		}
	}

	// 6. A session older than SessionFresh must sign in again first
	a.ids.WithClock(func() time.Time { return time.Now().Add(identity.SessionFresh) })
	if rec := a.do(http.MethodPost, "/account/delete", nil, session, nil); rec.Header().Get("Location") != "/login?reauth=1" {
		t.Fatalf("stale delete = %d, loc = %q", rec.Code, rec.Header().Get("Location"))
	}
	a.ids.WithClock(time.Now)

	// 7. POST /account/delete removes user, clears cookie, redirects to /login?deleted=1
	delRec := a.do(http.MethodPost, "/account/delete", nil, session, nil)
	if delRec.Code != http.StatusSeeOther || delRec.Header().Get("Location") != "/login?deleted=1" {
		t.Fatalf("delete account = %d, loc = %q", delRec.Code, delRec.Header().Get("Location"))
	}
	var cleared bool
	for _, c := range delRec.Result().Cookies() {
		if c.Name == web.SessionCookie && c.MaxAge < 0 {
			cleared = true
		}
	}
	if !cleared {
		t.Errorf("session cookie was not cleared on deletion")
	}

	// 8. Login page with ?deleted=1 shows deletion notice
	loginPage := a.do(http.MethodGet, "/login?deleted=1", nil, "", nil).Body.String()
	if !strings.Contains(loginPage, "permanently deleted") {
		t.Errorf("login page lacks deletion notice: %s", loginPage)
	}
}

// testCrawlQueue accepts every manual crawl.
type testCrawlQueue struct{}

func (testCrawlQueue) QueueCrawl(context.Context) (bool, error) { return true, nil }
func (testCrawlQueue) IsQueued(context.Context) (bool, error)   { return false, nil }

func TestRequestLogOmitsTokens(t *testing.T) {
	var buf bytes.Buffer
	logger := slog.New(slog.NewTextHandler(&buf, &slog.HandlerOptions{Level: slog.LevelDebug}))
	a := newApp(t, func(s *web.Server) { s.Logger = logger })

	link, _, err := a.ids.Invite(t.Context(), identity.InviteRequest{Email: "log-test@example.com", Role: identity.RoleUser})
	if err != nil {
		t.Fatal(err)
	}
	invitePath := strings.TrimPrefix(link, "https://jobs.example.org")
	inviteToken := invitePath[strings.LastIndex(invitePath, "/")+1:]

	if rec := a.do(http.MethodGet, invitePath+"?unused=secret-invite-q", nil, "", nil); rec.Code != http.StatusOK {
		t.Fatalf("GET invite: %d", rec.Code)
	}
	if _, _, err := a.ids.AcceptInvitation(t.Context(), inviteToken, "LogTester", "en"); err != nil {
		t.Fatal(err)
	}

	if rec := a.do(http.MethodPost, "/login", url.Values{"email": {"log-test@example.com"}}, "", nil); rec.Code != http.StatusOK {
		t.Fatalf("POST /login: %d", rec.Code)
	}
	var loginPath string
	for _, f := range strings.Fields(a.mail.last.Text) {
		if strings.HasPrefix(f, "https://jobs.example.org/login/link/") {
			loginPath = strings.TrimPrefix(f, "https://jobs.example.org")
		}
	}
	if loginPath == "" {
		t.Fatal("missing sign-in link in mail")
	}
	loginToken := loginPath[strings.LastIndex(loginPath, "/")+1:]
	if rec := a.do(http.MethodGet, loginPath+"?next=secret-login-q", nil, "", nil); rec.Code != http.StatusOK {
		t.Fatalf("GET login link: %d", rec.Code)
	}
	if rec := a.do(http.MethodGet, "/static/js/shell.js", nil, "", nil); rec.Code != http.StatusOK {
		t.Fatalf("GET /static/js/shell.js: %d", rec.Code)
	}

	out := buf.String()
	for _, secret := range []string{inviteToken, loginToken, "secret-invite-q", "secret-login-q", "log-test@example.com"} {
		if strings.Contains(out, secret) {
			t.Fatalf("request log leaked %q:\n%s", secret, out)
		}
	}
	for _, want := range []string{
		`level=INFO msg="http request" route="GET /invite/{token}" status=200`,
		`level=INFO msg="http request" route="GET /login/link/{token}" status=200`,
		`level=DEBUG msg="http request" route="GET /static/" status=200`,
	} {
		if !strings.Contains(out, want) {
			t.Errorf("request log missing %q in:\n%s", want, out)
		}
	}
}

// A CV line that holds a company is no job title to search for.
func TestSetupProposesNoCompanyAsTitle(t *testing.T) {
	a := newApp(t)
	session := signedIn(t, a)
	form := url.Values{"version": {"0"}, "first_name": {"Max"}, "last_name": {"Mustermann"}, "email": {"max@example.org"}, "city": {"Berlin"}, "current_title": {"Muster Cloud GmbH"}}
	if rec := a.do(http.MethodPost, "/profile", form, session, nil); rec.Code != http.StatusSeeOther {
		t.Fatalf("profile %d", rec.Code)
	}
	page := a.do(http.MethodGet, "/setup/check", nil, session, nil).Body.String()
	if strings.Contains(page, "Muster Cloud GmbH</textarea>") || !strings.Contains(page, "Berlin</textarea>") {
		t.Fatalf("proposed search: %s", page)
	}
}

// Without anything to do Today is calm; new strong jobs come best first, others stay in Jobs.
func TestTodayCalm(t *testing.T) {
	a := newApp(t, func(s *web.Server) { s.VAPIDPublicKey = "key" })
	session := signedIn(t, a)
	u, err := a.ids.UserByEmail(t.Context(), "max.mustermann@example.com")
	if err != nil {
		t.Fatal(err)
	}
	ds, now := discoverystore.New(a.pool), time.Now()
	var rated []matching.Result
	for title, score := range map[string]int{"Go Developer": 84, "Principal Go Developer": 91, "Platform Engineer": 65} {
		id, _, err := ds.UpsertPosting(t.Context(), discovery.Posting{Source: "greenhouse:alpha", ExternalID: title, Company: "Alpha AG", Title: title, URL: "https://boards.greenhouse.io/alpha/jobs/1", Description: "Go"}, now)
		if err != nil {
			t.Fatal(err)
		}
		rated = append(rated, matching.Result{JobID: id, Score: score, Decision: matching.Match})
	}
	if err := matchingstore.New(a.pool).SaveMatches(t.Context(), u.ID, rated, now); err != nil {
		t.Fatal(err)
	}
	startAutopilot(t, a, session, "approve")
	home := a.do(http.MethodGet, "/", nil, session, nil).Body.String()
	for _, want := range []string{"Nothing needs you right now.", "Principal Go Developer", "New strong fits", "data-push-offer"} {
		if !strings.Contains(home, want) {
			t.Errorf("Today lacks %q in:\n%s", want, home)
		}
	}
	if strings.Contains(home, "Platform Engineer") {
		t.Error("a job that fits less is among the strong ones")
	}
	if strings.Index(home, "Principal Go Developer") > strings.Index(home, ">Go Developer<") {
		t.Error("the best job does not come first")
	}
}
