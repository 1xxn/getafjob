package web_test

import (
	"encoding/json"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/1xxn/getafjob/internal/identity"
	"github.com/1xxn/getafjob/internal/identity/softauthn"
	"github.com/1xxn/getafjob/internal/legal"
	"github.com/1xxn/getafjob/internal/operator"
	"github.com/1xxn/getafjob/internal/platform/db"
	"github.com/1xxn/getafjob/internal/web"
)

var pathPart = regexp.MustCompile(`\{[a-z]+\}`)

// Every address of the console is closed to users, to support where it is not meant for them, and to an operator who did
// not sign in with a passkey; every action has a code of the log.
func TestEveryConsoleRouteIsGuarded(t *testing.T) {
	var srv *web.Server
	a := newApp(t, func(s *web.Server) { srv = s })
	owner := signedInAs(t, a, "owner@example.org", identity.RoleOwner)
	support := signedInAs(t, a, "support@example.org", identity.RoleSupport)
	user := signedIn(t, a)
	mail := signedInByMail(t, a, "second@example.org", identity.RoleOwner)
	calls := 0
	for _, o := range srv.ConsoleRoutes() {
		method, path, _ := strings.Cut(o.Pattern, " ")
		path = pathPart.ReplaceAllString(path, "00000000-0000-4000-8000-000000000009")
		if method != http.MethodGet && !strings.HasPrefix(o.Code, "admin.") && !strings.HasPrefix(o.Code, "support.") {
			t.Errorf("%s has no code", o.Pattern)
		}
		calls++
		from := map[string]string{"X-Forwarded-For": "192.0.2." + strconv.Itoa(calls)} // some routes slow down one address
		if rec := a.do(method, path, url.Values{}, user, from); rec.Code != http.StatusNotFound {
			t.Errorf("a user gets %d from %s", rec.Code, o.Pattern)
		}
		if rec := a.do(method, path, url.Values{}, "", from); rec.Header().Get("Location") != "/login" {
			t.Errorf("a visitor gets %d from %s", rec.Code, o.Pattern)
		}
		if rec := a.do(method, path, url.Values{}, mail, from); (rec.Code == http.StatusOK) != (method == http.MethodGet) || !strings.Contains(rec.Body.String(), "data-gate") {
			t.Errorf("an operator without a passkey gets %d from %s", rec.Code, o.Pattern)
		}
		// What support may open answers in the frame of the console, also that there is no such customer.
		if rec := a.do(method, path, url.Values{}, support, from); (rec.Code == http.StatusNotFound && !strings.Contains(rec.Body.String(), "con-side")) == o.Support {
			t.Errorf("support gets %d from %s", rec.Code, o.Pattern)
		}
	}
	if log, _, err := srv.Operator.Entries(t.Context(), operator.EntryFilter{}); err != nil || len(log) != 0 {
		t.Errorf("refused actions are in the log: %+v, %v", log, err)
	}
	if rec := a.do(http.MethodGet, "/admin/customers", nil, owner, nil); rec.Code != http.StatusOK {
		t.Errorf("the owner gets %d", rec.Code)
	}

	// Nobody goes around the wrapper.
	files, err := filepath.Glob("*.go")
	if err != nil {
		t.Fatal(err)
	}
	direct := regexp.MustCompile(`mux\.Handle(Func)?\("[A-Z]+ /admin`)
	for _, f := range files {
		if b, err := os.ReadFile(f); err != nil || !strings.HasSuffix(f, "_test.go") && direct.Match(b) {
			t.Errorf("%s registers an address of the console directly (%v)", f, err)
		}
	}
	defer func() {
		if recover() == nil {
			t.Error("an action without a code was registered")
		}
	}()
	srv.Operate(http.NewServeMux(), "POST /admin/anything", "")
}

// signedInByMail is an operator whose session did not begin with a passkey.
func signedInByMail(t *testing.T, a *app, email string, role identity.Role) string {
	t.Helper()
	cookie := signedInAs(t, a, email, role)
	setMethod(t, a, email, "magic_link", "0 minutes")
	return cookie
}

func setMethod(t *testing.T, a *app, email, method, age string) {
	t.Helper()
	if err := db.InSystemTx(t.Context(), a.pool, func(tx pgx.Tx) error {
		_, err := tx.Exec(t.Context(), "UPDATE sessions SET method = $2, created_at = created_at - $3::text::interval WHERE user_id = (SELECT id FROM users WHERE email = $1)", email, method, age)
		return err
	}); err != nil {
		t.Fatal(err)
	}
}

// The first owner comes with a mail link, sets up a passkey and signs in with it. After that their mailbox opens nothing.
func TestConsoleNeedsAPasskey(t *testing.T) {
	a := newApp(t)
	cookie := signedInByMail(t, a, "owner@example.org", identity.RoleOwner)
	gate := a.do(http.MethodGet, "/admin/customers", nil, cookie, nil)
	if body := gate.Body.String(); gate.Code != http.StatusOK || !strings.Contains(body, `data-passkey="register"`) || !strings.Contains(body, "Set up a passkey first") ||
		!strings.Contains(body, "/static/js/passkey.js") || !strings.Contains(body, `data-next="/admin/customers"`) {
		t.Fatalf("first visit %d: %s", gate.Code, body)
	}
	key := softauthn.New("jobs.example.org", "https://jobs.example.org")
	o := options(t, a.json("/account/passkeys/options", map[string]any{}, cookie))
	cred, err := key.Create(o.Options)
	if err != nil {
		t.Fatal(err)
	}
	if rec := a.json("/account/passkeys", map[string]any{"challenge": o.Challenge, "name": "Laptop", "credential": json.RawMessage(cred)}, cookie); rec.Code != http.StatusCreated {
		t.Fatalf("register %d: %s", rec.Code, rec.Body.String())
	}
	if body := a.do(http.MethodGet, "/admin/customers", nil, cookie, nil).Body.String(); !strings.Contains(body, `data-passkey="sign-in"`) {
		t.Fatalf("the session from the mail opens the console: %s", body)
	}
	// Whoever holds the mailbox cannot add a passkey of their own.
	if rec := a.json("/account/passkeys/options", map[string]any{}, cookie); rec.Code != http.StatusForbidden {
		t.Errorf("a second passkey from a mail session: %d", rec.Code)
	}
	o = options(t, a.json("/login/passkey/options", map[string]any{}, ""))
	assertion, err := key.Get(o.Options)
	if err != nil {
		t.Fatal(err)
	}
	rec := a.json("/login/passkey", map[string]any{"challenge": o.Challenge, "credential": json.RawMessage(assertion)}, "")
	strong := sessionFrom(t, rec)
	if rec := a.do(http.MethodGet, "/admin/customers", nil, strong, nil); rec.Code != http.StatusOK {
		t.Fatalf("with the passkey: %d", rec.Code)
	}

	// After a quarter of an hour the console still opens, but what has consequences asks again and does nothing.
	max := signedInAs(t, a, "max@example.org", identity.RoleUser)
	u, err := a.ids.UserByEmail(t.Context(), "max@example.org")
	if err != nil {
		t.Fatal(err)
	}
	disable := func() (int, string) {
		rec := a.do(http.MethodPost, "/admin/customers/"+u.ID.String()+"/block", url.Values{}, strong, map[string]string{"Referer": "https://jobs.example.org/admin/customers"})
		return rec.Code, rec.Body.String()
	}
	setMethod(t, a, "owner@example.org", "passkey", "20 minutes")
	if code, body := disable(); code != http.StatusForbidden || !strings.Contains(body, "Please confirm that it is you") || !strings.Contains(body, `data-next="/admin/customers"`) {
		t.Fatalf("an old sign-in: %d %s", code, body)
	}
	if rec := a.do(http.MethodGet, "/", nil, max, nil); rec.Code == http.StatusSeeOther {
		t.Error("the account was disabled")
	}
	setMethod(t, a, "owner@example.org", "passkey", "-20 minutes")
	if code, _ := disable(); code != http.StatusSeeOther {
		t.Errorf("a fresh sign-in: %d", code)
	}
	if body := a.do(http.MethodGet, "/admin/customers", nil, strong, nil).Body.String(); !strings.Contains(body, "max@example.org") {
		t.Errorf("the log does not name whom it was about: %s", body)
	}
}

// What the operator switches holds for the next visitor, without a restart.
func TestSettingsHoldAtOnce(t *testing.T) {
	var srv *web.Server
	a := newApp(t, func(s *web.Server) {
		srv = s
		s.Public.SignUp = "open"
		s.Public.Legal.Operator = legal.Operator{Name: "Max Mustermann", Email: "ops@example.org", Address: []string{"Musterweg 1"}}
	})
	change := func(f func(*operator.Settings)) {
		t.Helper()
		if err := srv.Operator.Change(t.Context(), uuid.Nil, func(x *operator.Settings) error { f(x); return nil }); err != nil {
			t.Fatal(err)
		}
	}
	page := func(path, cookie string) string { return a.do(http.MethodGet, path, nil, cookie, nil).Body.String() }
	user := signedIn(t, a)
	if !strings.Contains(page("/signup", ""), `action="/signup"`) || !strings.Contains(page("/settings/advanced", user), "home_runner") {
		t.Fatal("not open to begin with")
	}
	change(func(x *operator.Settings) {
		x.SignUp, x.Features[operator.FeatureHomeRunner] = operator.SignUpClosed, false
	})
	if rec := a.do(http.MethodGet, "/signup", nil, "", nil); rec.Header().Get("Location") != "/login" {
		t.Errorf("closed sign-up answers %d", rec.Code)
	}
	if strings.Contains(page("/settings/advanced", user), "home_runner") {
		t.Error("the settings still offer a home runner")
	}
	change(func(x *operator.Settings) { x.SignUp, x.MaxAccounts = operator.SignUpOpen, 1 })
	if body := page("/signup", ""); !strings.Contains(body, "waitlist") && !strings.Contains(body, "Waitlist") {
		t.Errorf("a full instance offers no waitlist: %s", body)
	}
}

// The number on the error page leads the operator to the error; an announcement stays until its reader closes it.
func TestErrorNumberAndAnnouncement(t *testing.T) {
	var srv *web.Server
	a := newApp(t, func(s *web.Server) { srv = s; s.Public.SignUp = "open" })
	user := signedIn(t, a)
	srv.Profile = nil // a mistake in the program: the page panics
	rec := a.do(http.MethodGet, "/me", nil, user, nil)
	number := regexp.MustCompile(`[A-Z0-9]{4}-[A-Z0-9]{4}`).FindString(rec.Body.String())
	if rec.Code != http.StatusInternalServerError || number == "" {
		t.Fatalf("a broken page: %d %s", rec.Code, rec.Body.String())
	}
	list, _, err := srv.Operator.Faults(t.Context(), operator.FaultFilter{Query: strings.ToLower(number)})
	if err != nil || len(list) != 1 || list[0].Place != "GET /me" || list[0].People != 1 || list[0].Numbers[0] != number {
		t.Fatalf("faults %+v, %v", list, err)
	}

	if err := srv.Operator.Announce(t.Context(), uuid.Nil, operator.Announcement{Banner: true, Title: map[string]string{"en": "New on Monday", "de": "Neu am Montag"},
		Text: map[string]string{"en": "More systems.", "de": "Mehr Systeme."}}); err != nil {
		t.Fatal(err)
	}
	home := a.do(http.MethodGet, "/", nil, user, nil).Body.String()
	id := regexp.MustCompile(`data-announcement="([^"]+)"`).FindStringSubmatch(home)
	if len(id) != 2 || !strings.Contains(home, "New on Monday") {
		t.Fatalf("no announcement: %s", home)
	}
	if rec := a.do(http.MethodPost, "/announcements/"+id[1]+"/close", url.Values{"back": {"//evil.example"}}, user, nil); rec.Header().Get("Location") != "/" {
		t.Errorf("close leads to %q", rec.Header().Get("Location"))
	}
	if strings.Contains(a.do(http.MethodGet, "/", nil, user, nil).Body.String(), "New on Monday") {
		t.Error("the announcement came back")
	}

	browser := map[string]string{"User-Agent": "Mozilla/5.0 (X11; Linux x86_64) Firefox/150.0"}
	a.do(http.MethodGet, "/", nil, "", browser)
	a.do(http.MethodGet, "/", nil, "", map[string]string{"User-Agent": "Mozilla/5.0 (compatible; Googlebot/2.1)"})
	a.do(http.MethodGet, "/", nil, user, browser)
	if err := srv.Operator.FlushCounts(t.Context()); err != nil {
		t.Fatal(err)
	}
	if days, err := srv.Operator.Days(t.Context(), time.Now(), time.Now()); err != nil || days[0].Figures[operator.FigureVisits] != 1 {
		t.Errorf("visits %+v, %v", days, err)
	}
}
