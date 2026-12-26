package web_test

import (
	"context"
	"errors"
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/1xxn/getafjob/internal/identity"
	"github.com/1xxn/getafjob/internal/platform/db"
	"github.com/1xxn/getafjob/internal/web"
)

func signedInAs(t *testing.T, a *app, email string, role identity.Role) string {
	t.Helper()
	link, _, err := a.ids.Invite(t.Context(), identity.InviteRequest{Email: email, Role: role})
	if err != nil {
		t.Fatal(err)
	}
	rec := a.do(http.MethodPost, strings.TrimPrefix(link, "https://jobs.example.org"), url.Values{"name": {strings.Split(email, "@")[0]}, "locale": {"en"}}, "", nil)
	cookie := sessionFrom(t, rec)
	if role.Operator() {
		a.passkeySession(t, email)
	}
	return cookie
}

// passkeySession makes the sessions of an account look as if they began with a passkey; TestConsoleNeedsAPasskey goes
// the real way.
func (a *app) passkeySession(t *testing.T, email string) {
	t.Helper()
	if err := db.InSystemTx(t.Context(), a.pool, func(tx pgx.Tx) error {
		_, err := tx.Exec(t.Context(), "UPDATE sessions SET method = 'passkey' WHERE user_id = (SELECT id FROM users WHERE email = $1)", email)
		return err
	}); err != nil {
		t.Fatal(err)
	}
}

// Only admins see the console; an admin invites without the CLI, changes roles, signs out and deletes accounts,
// never their own, and every action shows in the log.
func TestAdminConsole(t *testing.T) {
	a := newApp(t)
	admin := signedInAs(t, a, "admin@example.org", identity.RoleOwner)
	user := signedIn(t, a)

	for _, p := range []string{"/admin/users", "/admin/system"} {
		if rec := a.do(http.MethodGet, p, nil, user, nil); rec.Code != http.StatusNotFound {
			t.Errorf("user sees %s: %d", p, rec.Code)
		}
	}
	if rec := a.do(http.MethodPost, "/admin/invites", url.Values{"email": {"x@example.org"}}, user, nil); rec.Code != http.StatusNotFound {
		t.Errorf("user invites: %d", rec.Code)
	}
	if home := a.do(http.MethodGet, "/", nil, user, nil).Body.String(); strings.Contains(home, `href="/admin"`) {
		t.Error("user sees the admin navigation")
	}
	if home := a.do(http.MethodGet, "/", nil, admin, nil).Body.String(); !strings.Contains(home, `href="/admin"`) {
		t.Error("admin lacks the admin navigation")
	}

	// Invite: the link shows once; a taken address is refused.
	rec := a.do(http.MethodPost, "/admin/invites", url.Values{"email": {"erika.musterfrau@example.org"}, "role": {"user"}}, admin, nil)
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), "https://jobs.example.org/invite/") || !strings.Contains(rec.Body.String(), "data-invite-row=\"erika.musterfrau@example.org\"") ||
		rec.Header().Get("HX-Replace-Url") != "/admin/users" {
		t.Fatalf("invite %d: %s", rec.Code, rec.Body.String())
	}
	// Opening the link while signed in names the open session, which the new account replaces.
	link := regexp.MustCompile(`/invite/[A-Za-z0-9_-]+`).FindString(rec.Body.String())
	if body := a.do(http.MethodGet, link, nil, admin, nil).Body.String(); !strings.Contains(body, "You are signed in as admin@example.org") {
		t.Errorf("invite page while signed in: %s", body)
	}
	if body := a.do(http.MethodGet, link, nil, "", nil).Body.String(); strings.Contains(body, "You are signed in") {
		t.Error("invite page warns without a session")
	}
	if rec := a.do(http.MethodPost, "/admin/invites", url.Values{"email": {"max.mustermann@example.com"}, "role": {"user"}}, admin, nil); rec.Code != http.StatusUnprocessableEntity || !strings.Contains(rec.Body.String(), "exists already") {
		t.Errorf("taken address %d", rec.Code)
	}
	invites, _ := a.ids.PendingInvites(t.Context())
	if len(invites) != 1 {
		t.Fatalf("invites %v", invites)
	}
	if rec := a.do(http.MethodPost, "/admin/invites/"+invites[0].ID.String()+"/revoke", nil, admin, nil); rec.Header().Get("Location") != "/admin/users?done=revoked" {
		t.Errorf("revoke %d", rec.Code)
	}

	// With "send" the link also goes out by mail, in the chosen language, naming the admin (#630).
	if body := a.do(http.MethodGet, "/admin/users", nil, admin, nil).Body.String(); !strings.Contains(body, "data-invite-send") {
		t.Error("no mail option although mail works")
	}
	sent := a.mail.n
	rec = a.do(http.MethodPost, "/admin/invites", url.Values{"email": {"erika.beispiel@example.org"}, "role": {"user"}, "send": {"on"}, "locale": {"de"}}, admin, nil)
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), "The invitation was mailed to erika.beispiel@example.org") || a.mail.n != sent+1 {
		t.Fatalf("invite by mail %d, %d mails: %s", rec.Code, a.mail.n-sent, rec.Body.String())
	}
	m := a.mail.last
	for _, want := range []string{"admin hat dich zu getafjob eingeladen", "füllt die Bewerbungsformulare aus und sendet sie ab", "Uhr UTC", "https://jobs.example.org/invite/"} {
		if !strings.Contains(m.Text, want) {
			t.Errorf("invitation mail lacks %q: %s", want, m.Text)
		}
	}
	if m.To != "erika.beispiel@example.org" || m.Subject != "Deine Einladung zu getafjob" {
		t.Errorf("invitation mail to %s: %s", m.To, m.Subject)
	}

	maxUser, _ := a.ids.UserByEmail(t.Context(), "max.mustermann@example.com")
	adm, _ := a.ids.UserByEmail(t.Context(), "admin@example.org")
	post := func(path string, form url.Values) *http.Response {
		return a.do(http.MethodPost, path, form, admin, nil).Result()
	}
	if r := post("/admin/users/"+maxUser.ID.String()+"/role", url.Values{"role": {"owner"}}); r.StatusCode != http.StatusConflict {
		t.Fatalf("an owner without a passkey: %d", r.StatusCode)
	}
	if err := db.InSystemTx(t.Context(), a.pool, func(tx pgx.Tx) error {
		_, err := tx.Exec(t.Context(), "INSERT INTO passkeys (id, user_id, name, credential) VALUES ('0123456789abcdef', $1, 'Laptop', '{}')", maxUser.ID)
		return err
	}); err != nil {
		t.Fatal(err)
	}
	if r := post("/admin/users/"+maxUser.ID.String()+"/role", url.Values{"role": {"owner"}}); r.Header.Get("Location") != "/admin/users?done=role" {
		t.Fatalf("make admin %d", r.StatusCode)
	}
	if r := post("/admin/users/"+maxUser.ID.String()+"/delete", nil); r.StatusCode != http.StatusConflict {
		t.Errorf("deleted an admin: %d", r.StatusCode)
	}
	_ = post("/admin/users/"+maxUser.ID.String()+"/role", url.Values{"role": {"user"}})
	if r := post("/admin/users/"+adm.ID.String()+"/role", url.Values{"role": {"user"}}); r.StatusCode != http.StatusConflict {
		t.Errorf("changed the own role: %d", r.StatusCode)
	}
	if err := a.ids.SetRole(t.Context(), uuid.New(), adm.ID, identity.RoleUser); !errors.Is(err, identity.ErrLastAdmin) {
		t.Errorf("last admin demoted: %v", err)
	}

	// Disable ends the sessions and shows the account as disabled; enable lets it sign in again.
	if r := post("/admin/users/"+adm.ID.String()+"/disable", nil); r.StatusCode != http.StatusConflict {
		t.Errorf("disabled the own account: %d", r.StatusCode)
	}
	if r := post("/admin/users/"+maxUser.ID.String()+"/disable", nil); r.Header.Get("Location") != "/admin/users?done=disabled" {
		t.Fatalf("disable %d", r.StatusCode)
	}
	if rec := a.do(http.MethodGet, "/me", nil, user, nil); rec.Code != http.StatusSeeOther {
		t.Errorf("disabled session still valid: %d", rec.Code)
	}
	if page := a.do(http.MethodGet, "/admin/users", nil, admin, nil).Body.String(); !strings.Contains(page, "data-enable") || !strings.Contains(page, "max.mustermann@example.com disabled") {
		t.Errorf("users page lacks the disabled account")
	}
	if r := post("/admin/users/"+maxUser.ID.String()+"/enable", nil); r.Header.Get("Location") != "/admin/users?done=enabled" {
		t.Fatalf("enable %d", r.StatusCode)
	}
	if u, _ := a.ids.UserByID(t.Context(), maxUser.ID); u.Disabled {
		t.Error("account still disabled")
	}

	// Sign out ends the user's session; delete removes the account.
	if r := post("/admin/users/"+maxUser.ID.String()+"/sign-out", nil); r.Header.Get("Location") != "/admin/users?done=signed_out" {
		t.Fatalf("sign out %d", r.StatusCode)
	}
	if rec := a.do(http.MethodGet, "/me", nil, user, nil); rec.Code != http.StatusSeeOther {
		t.Errorf("session still valid: %d", rec.Code)
	}
	if r := post("/admin/users/"+maxUser.ID.String()+"/delete", nil); r.Header.Get("Location") != "/admin/users?done=deleted" {
		t.Fatalf("delete %d", r.StatusCode)
	}
	page := a.do(http.MethodGet, "/admin/users?done=deleted", nil, admin, nil).Body.String()
	for _, want := range []string{"The account and all its data are deleted.", "An account was deleted", "Invitation created (role User)",
		"Invitation revoked", "a deleted account signed out everywhere", "That is you"} {
		if !strings.Contains(page, want) {
			t.Errorf("users page lacks %q", want)
		}
	}
	if strings.Contains(page, "max.mustermann@example.com") {
		t.Error("deleted account still listed")
	}
	if sys := a.do(http.MethodGet, "/admin/system", nil, admin, nil).Body.String(); !strings.Contains(sys, "Passkeys") {
		t.Errorf("system page: %s", sys)
	}
}

type facts struct{ f web.SystemFacts }

func (f facts) Facts(context.Context) (web.SystemFacts, error) { return f.f, nil }

// The system page says whether the egress proxy answers and warns when the last backup is old or missing.
func TestAdminSystemBackupAndProxy(t *testing.T) {
	down := false
	cases := []struct {
		name  string
		facts web.SystemFacts
		want  []string
	}{
		{"nothing yet", web.SystemFacts{EgressProxy: true, EgressReachable: &down},
			[]string{"Not reachable", "None recorded"}},
		{"old backup", web.SystemFacts{LastBackup: time.Now().Add(-48 * time.Hour), LastBackupBytes: 3 << 30},
			[]string{"Last backup", "3.0 GB"}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			a := newApp(t, func(s *web.Server) { s.System = facts{tc.facts} })
			admin := signedInAs(t, a, "admin@example.org", identity.RoleOwner)
			body := a.do(http.MethodGet, "/admin/system", nil, admin, nil).Body.String()
			for _, w := range tc.want {
				if !strings.Contains(body, w) {
					t.Errorf("page lacks %q", w)
				}
			}
		})
	}
}
