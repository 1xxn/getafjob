package web_test

import (
	"context"
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/1xxn/getafjob/internal/discovery"
	"github.com/1xxn/getafjob/internal/identity"
	"github.com/1xxn/getafjob/internal/platform/db"
	"github.com/1xxn/getafjob/internal/support"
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

// fakeOps knows one source; everything else is empty.
type fakeOps struct {
	enabled bool
	next    int
	retried []int64
	planned int
}

func (f *fakeOps) Sources(_ context.Context, x web.SourceFilter) (web.SourcePage, error) {
	company := strings.ToLower("Beispiel AG")
	if x.View == web.SourcesFailing || strings.Contains(company, strings.ToLower(x.Query)) {
		return web.SourcePage{Rows: []web.SourceStat{{ID: 7, ATS: "lever", Slug: "beispiel", Company: "Beispiel AG", Enabled: f.enabled, State: "it", LastError: "http_429", Jobs: 4}}, Total: 1}, nil
	}
	return web.SourcePage{}, nil
}

func (f *fakeOps) Source(ctx context.Context, id int64, now time.Time) (d web.SourceDetail, ok bool, err error) {
	p, _ := f.Sources(ctx, web.SourceFilter{})
	d.SourceStat, d.Added, d.Failures = p.Rows[0], now, 3
	for i := range 3 {
		d.Days = append(d.Days, web.SourceDay{Day: now.AddDate(0, 0, i-2), Reads: 10, Failed: i, Jobs: 4, Error: "http_429"})
	}
	return d, id == 7, nil
}

func (f *fakeOps) SourceCounts(context.Context) (map[string]int, error) {
	return map[string]int{web.SourcesAll: 1, web.SourcesActive: 1, web.SourcesFailing: 1}, nil
}
func (f *fakeOps) Systems(context.Context) ([]string, error) { return []string{"lever"}, nil }
func (f *fakeOps) SetSourceEnabled(_ context.Context, id int64, on bool) (bool, error) {
	f.enabled = on
	return id == 7, nil
}

func (f *fakeOps) ReadNext(_ context.Context, id int64, _ time.Time) (bool, error) {
	f.next++
	return id == 7, nil
}
func (f *fakeOps) FixedSources(context.Context) ([]web.FixedSource, error) {
	return []web.FixedSource{{Name: "eightfold", Error: "http_503"}}, nil
}
func (f *fakeOps) Tenants(context.Context) (web.TenantCensus, error) {
	return web.TenantCensus{Crawl: "CC-MAIN-2026-47", At: time.Now(), Systems: []web.TenantStat{{System: "greenhouse", Supported: true, Tenants: 60}, {System: "bamboohr", Tenants: 40}}}, nil
}

func (f *fakeOps) Lag(context.Context, time.Time) (systems, slowest []web.SourceLag, err error) {
	return []web.SourceLag{{Source: "lever", Jobs: 4, Median: 25 * time.Minute}}, []web.SourceLag{{Source: "lever:beispiel", Jobs: 4, Median: time.Hour}}, nil
}

func (f *fakeOps) CrawlActivity(_ context.Context, now time.Time) (web.CrawlActivity, error) {
	return web.CrawlActivity{Jobs: []web.CrawlJob{{Kind: "crawl", Running: true, Since: now}}, Runs: []discovery.Progress{{Run: 1, Kind: "crawl", Sources: 640, Read: 120, Started: now, At: now}},
		Lanes: []web.CrawlLane{{LaneState: discovery.LaneState{Lane: "wd5", RestUntil: now.Add(time.Hour)}, Boards: 29}}}, nil
}

func (f *fakeOps) Work(_ context.Context, now time.Time) ([]web.Work, error) {
	return []web.Work{{Kind: "match", Waiting: 389, Oldest: now.Add(-41 * time.Minute), Done: 5}, {Kind: "mail_send", Failed: 2, Done: 5}}, nil
}

func (f *fakeOps) Failures(context.Context, int) ([]web.WorkFailure, error) {
	return []web.WorkFailure{{ID: 42, Kind: "match", GivenUp: true, Attempt: 3, Error: "boom", At: time.Now()}}, nil
}
func (f *fakeOps) Retry(_ context.Context, id int64) error {
	f.retried = append(f.retried, id)
	return nil
}
func (f *fakeOps) PlanNow(context.Context) error { f.planned++; return nil }
func (f *fakeOps) Parts(context.Context) (map[string]int, error) {
	return map[string]int{"serve": 1, "worker": 2}, nil
}
func (f *fakeOps) Load(context.Context, time.Time) (web.RunLoad, error) { return web.RunLoad{}, nil }

// console is an operator in front of the console.
type console struct {
	*app
	cookie string
}

func openConsole(t *testing.T, role identity.Role, opts ...func(*web.Server)) console {
	t.Helper()
	a := newApp(t, append(opts, func(s *web.Server) { s.Public.SignUp = "closed" })...)
	return console{a, signedInAs(t, a, "operator@example.org", role)}
}

func (c console) page(path string) string {
	c.t.Helper()
	rec := c.do(http.MethodGet, path, nil, c.cookie, nil)
	if rec.Code != http.StatusOK {
		c.t.Fatalf("%s: %d %s", path, rec.Code, rec.Body.String())
	}
	return rec.Body.String()
}

// post sends a form; to is where it has to lead and flash the message, both empty: only the answer counts.
func (c console) post(path string, form url.Values, to, flash string) string {
	c.t.Helper()
	rec := c.do(http.MethodPost, path, form, c.cookie, nil)
	if to != "" && (rec.Code != http.StatusSeeOther || rec.Header().Get("Location") != to) {
		c.t.Errorf("POST %s: %d to %q, not %q", path, rec.Code, rec.Header().Get("Location"), to)
	}
	if got := flashOf(rec); flash != "" && got != flash {
		c.t.Errorf("POST %s says %q, not %q", path, got, flash)
	}
	return rec.Body.String()
}

func has(t *testing.T, what, body string, want ...string) {
	t.Helper()
	for _, w := range want {
		if !strings.Contains(body, w) {
			t.Errorf("%s lacks %q", what, w)
		}
	}
}

func hasNot(t *testing.T, what, body string, want ...string) {
	t.Helper()
	for _, w := range want {
		if strings.Contains(body, w) {
			t.Errorf("%s has %q", what, w)
		}
	}
}

// Every page opens on an instance nobody uses yet, and the addresses of the old panel lead to the new ones.
func TestConsoleOpensEmpty(t *testing.T) {
	c := openConsole(t, identity.RoleOwner, func(s *web.Server) { s.Ops, s.Maintenance = &fakeOps{enabled: true}, &fakeMaintenance{} })
	for path, want := range map[string]string{"/admin": "", "/admin/customers": "operator@example.org", "/admin/customers?state=waitlist": "Nothing found", "/admin/customers/invite": "None is open.", "/admin/messages": "All answered",
		"/admin/messages/answers": "Answers you need often", "/admin/messages/announcements": "Nothing is announced", "/admin/applications": "No applications in this time.", "/admin/applications?system=workday": "No applications through Workday",
		"/admin/jobs": "Eightfold", "/admin/jobs/sources": "Beispiel AG", "/admin/jobs/sources?state=failing": "holds us back (429)", "/admin/jobs/sources/7": "Beispiel AG cannot be read.", "/admin/jobs/crawler": "120 of 640",
		"/admin/money": "Nothing is sold here.", "/admin/operation": "389, for 41 min", "/admin/operation/errors": "No open errors.", "/admin/operation/mails": "Sign-in link", "/admin/settings": "Only people you invite", "/admin/log": "Nobody has changed anything yet."} {
		if path == "/admin/operation/mails" {
			want = "No mails here"
		}
		has(t, path, c.page(path), want, `aria-current="page"`)
	}
	for old, now := range map[string]string{"/admin/users": "/admin/customers", "/admin/system": "/admin/operation", "/admin/sources": "/admin/jobs/sources", "/admin/business": "/admin/money"} {
		if rec := c.do(http.MethodGet, old, nil, c.cookie, nil); rec.Header().Get("Location") != now {
			t.Errorf("%s leads to %q", old, rec.Header().Get("Location"))
		}
	}
	for _, gone := range []string{"/admin/customers/00000000-0000-4000-8000-000000000009", "/admin/customers/x", "/admin/jobs/sources/8", "/admin/jobs/sources?state=nonsense", "/admin/applications/00000000-0000-4000-8000-000000000009", "/admin/messages/00000000-0000-4000-8000-000000000009"} {
		if rec := c.do(http.MethodGet, gone, nil, c.cookie, nil); rec.Code != http.StatusNotFound || !strings.Contains(rec.Body.String(), "con-side") {
			t.Errorf("%s: %d", gone, rec.Code)
		}
	}
}

// An owner invites, gives, blocks and deletes; each action is in the log, and what cannot be is said.
func TestConsoleCustomer(t *testing.T) {
	c := openConsole(t, identity.RoleOwner)
	user := signedIn(t, c.app)
	max, err := c.ids.UserByEmail(t.Context(), "max.mustermann@example.com")
	if err != nil {
		t.Fatal(err)
	}
	me, _ := c.ids.UserByEmail(t.Context(), "operator@example.org")
	at := "/admin/customers/" + max.ID.String()

	// An invitation: the link shows once and works for the person, not beside it.
	body := c.post("/admin/customers/invite", url.Values{"email": {"erika.beispiel@example.org"}, "role": {"user"}, "send": {"on"}, "locale": {"de"}}, "", "")
	has(t, "invitation", body, "https://jobs.example.org/invite/", "The mail is on its way", `data-invite-row="erika.beispiel@example.org"`)
	link := regexp.MustCompile(`/invite/[A-Za-z0-9_-]+`).FindString(body)
	has(t, "the invitation of somebody signed in", c.page(link), "You are signed in as operator@example.org")
	for _, want := range []string{"operator hat dich zu getafjob eingeladen", "https://jobs.example.org/invite/"} {
		has(t, "mail", c.mail.last.Text, want)
	}
	has(t, "a taken address", c.post("/admin/customers/invite", url.Values{"email": {"max.mustermann@example.com"}, "role": {"user"}}, "", ""), "has an account already")
	open, _ := c.ids.PendingInvites(t.Context())
	c.post("/admin/customers/invite/"+open[0].ID.String()+"/revoke", nil, "/admin/customers/invite", "flash.console.invite_revoked")
	hasNot(t, "invitations", c.page("/admin/customers/invite"), "erika.beispiel@example.org")

	// The list and the search lead to one customer.
	has(t, "customers", c.page("/admin/customers?q=mustermann"), "Max Mustermann", at)
	if rec := c.do(http.MethodGet, "/admin/search?q=max.muster", nil, c.cookie, nil); rec.Header().Get("Location") != at {
		t.Errorf("a single hit leads to %q", rec.Header().Get("Location"))
	}
	has(t, "customer", c.page(at), "Max Mustermann has not started the agent yet.", "max.mustermann@example.com", "Delete for good")

	// Another allowance needs a reason; it holds until it ends.
	has(t, "allowance without a reason", c.post(at+"/allowance", url.Values{"per_month": {"40"}}, "", ""), "This must not be empty.", `value="40"`)
	has(t, "allowance that is no number", c.post(at+"/allowance", url.Values{"per_month": {"many"}, "reason": {"x"}}, "", ""), "too large or too small")
	c.post(at+"/allowance", url.Values{"per_month": {"40"}, "reason": {"Two applications went out twice"}, "until": {time.Now().AddDate(0, 1, 0).Format(time.DateOnly)}}, at, "flash.console.allowance")
	has(t, "customer with a gift", c.page(at), "Two applications went out twice", "End it")
	c.post(at+"/allowance/end", nil, at, "flash.console.allowance_ended")

	// Roles: a passkey first, an operator is not deleted, nobody does it to themselves.
	c.post(at+"/role", url.Values{"role": {"owner"}}, at, "flash.console.no_passkey_failed")
	if err := db.InSystemTx(t.Context(), c.pool, func(tx pgx.Tx) error {
		_, err := tx.Exec(t.Context(), "INSERT INTO passkeys (id, user_id, name, credential) VALUES ('0123456789abcdef', $1, 'Laptop', '{}')", max.ID)
		return err
	}); err != nil {
		t.Fatal(err)
	}
	c.post(at+"/role", url.Values{"role": {"support"}}, at, "flash.console.role")
	c.post(at+"/delete", url.Values{"confirm": {"max.mustermann@example.com"}}, at, "flash.console.delete_operator_failed")
	c.post(at+"/role", url.Values{"role": {"user"}}, at, "flash.console.role")
	own := "/admin/customers/" + me.ID.String()
	c.post(own+"/role", url.Values{"role": {"user"}}, own, "flash.console.self_failed")
	hasNot(t, "the own account", c.page(own), "Block the account", "Delete for good")

	// Blocked is signed out; let in again, sessions end; deleted is gone.
	c.post(at+"/block", nil, at, "flash.console.blocked")
	if rec := c.do(http.MethodGet, "/me", nil, user, nil); rec.Code != http.StatusSeeOther {
		t.Errorf("a blocked account is still signed in: %d", rec.Code)
	}
	has(t, "a blocked customer", c.page(at), "Max Mustermann is blocked.", "Let the account in again")
	c.post(at+"/queue/empty", nil, at, "flash.console.queue_emptied")
	c.post(at+"/unblock", nil, at, "flash.console.unblocked")
	c.post(at+"/sign-out", nil, at, "flash.console.signed_out")
	c.post(at+"/delete", url.Values{"confirm": {"max@example.com"}}, at, "flash.console.delete_confirm_failed")
	c.post(at+"/delete", url.Values{"confirm": {"max.mustermann@example.com"}}, "/admin/customers", "flash.console.deleted")
	hasNot(t, "customers", c.page("/admin/customers"), "max.mustermann@example.com")

	log := c.page("/admin/log")
	has(t, "log", log, "Invitation created, role: User", "Invitation taken back", "Other allowance given: 40 in 30 days", "Role changed to Support", "Account blocked", "Account let in again", "All sessions ended", "Account deleted", "(deleted account)")
	if n := strings.Count(log, "<p>Account deleted"); n != 1 {
		t.Errorf("%d deletions in the log, one was done", n)
	}
	csv := c.do(http.MethodGet, "/admin/log/export?code=admin.user_blocked", nil, c.cookie, nil)
	if csv.Header().Get("Content-Type") != "text/csv; charset=utf-8" || !strings.Contains(csv.Header().Get("Content-Disposition"), "attachment") {
		t.Errorf("export: %v", csv.Header())
	}
}

// Support answers customers and sees their state, but neither money, settings nor what cannot be taken back.
func TestConsoleMessages(t *testing.T) {
	c := openConsole(t, identity.RoleSupport)
	user := signedIn(t, c.app)
	max, _ := c.ids.UserByEmail(t.Context(), "max.mustermann@example.com")
	talk, err := c.support.Open(t.Context(), support.NewRequest{User: max.ID, Topic: support.TopicBilling, Text: "Where is my invoice?"})
	if err != nil {
		t.Fatal(err)
	}
	at := "/admin/messages/" + talk.ID.String()
	has(t, "inbox", c.page("/admin/messages"), "1 person waits for an answer.", "Max Mustermann", at)
	nav := c.page(at)
	has(t, "thread", nav, "Where is my invoice?", "has not started the agent yet", `data-chat-side="desk"`)
	hasNot(t, "the navigation of support", nav, `href="/admin/settings"`, `href="/admin/money"`, `href="/admin/log"`, `href="/admin/operation"`)

	c.post("/admin/messages/send", url.Values{"to": {talk.ID.String()}, "text": {" "}}, "", "")
	c.post("/admin/messages/send", url.Values{"to": {talk.ID.String()}, "text": {"It is under Plan."}}, at, "")
	c.post(at+"/note", url.Values{"text": {"Asked twice already."}}, at, "")
	has(t, "thread", c.page(at), "It is under Plan.", "Asked twice already.", "Note by operator")
	theirs := c.do(http.MethodGet, "/help/messages/"+talk.ID.String(), nil, user, nil).Body.String()
	has(t, "the customer's side", theirs, "It is under Plan.")
	hasNot(t, "the customer's side", theirs, "Asked twice already.")
	c.post(at+"/close", nil, at, "flash.console.closed")
	has(t, "inbox", c.page("/admin/messages"), "Nobody is waiting for an answer.")

	// Writing first.
	customer := "/admin/customers/" + max.ID.String()
	has(t, "an empty message", c.post(customer+"/message", url.Values{"text": {""}}, "", ""), "Write something first.")
	c.post(customer+"/message", url.Values{"text": {"Your refund is on its way."}}, "", "flash.console.answered")
	list, err := c.support.Conversations(t.Context(), support.Filter{User: max.ID})
	if err != nil || len(list.List) != 2 {
		t.Fatalf("conversations %+v, %v", list, err)
	}
	mine, err := c.support.Mine(t.Context(), max.ID)
	if err != nil || mine[0].Unread != 1 {
		t.Errorf("the customer does not see the message: %+v, %v", mine, err)
	}

	page := c.page(customer)
	has(t, "customer", page, "Plan", "End all sessions")
	hasNot(t, "customer", page, "Payments", "Delete for good", "Give more applications")
	for _, path := range []string{customer + "/allowance", customer + "/block", customer + "/delete", "/admin/settings/free"} {
		if rec := c.do(http.MethodPost, path, url.Values{}, c.cookie, nil); rec.Code != http.StatusNotFound {
			t.Errorf("support may post to %s: %d", path, rec.Code)
		}
	}
}

// Settings hold at once, say who changed them, and go back to their default.
func TestConsoleSettings(t *testing.T) {
	c := openConsole(t, identity.RoleOwner)
	c.post("/admin/settings/free", url.Values{"free_per_month": {"7"}, "first_month": {""}}, "/admin/settings#free", "flash.console.saved")
	has(t, "settings", c.page("/admin/settings"), `value="7"`, "operator, ", "Back to the default")
	has(t, "the log", c.page("/admin/log"), "Settings changed", "In 30 days: no limit, now 7")
	has(t, "a number that is none", c.post("/admin/settings/free", url.Values{"free_per_month": {"seven"}}, "", ""), "too large or too small")
	has(t, "an unknown way to sign up", c.post("/admin/settings/sign-up", url.Values{"sign_up": {"maybe"}}, "", ""), "choose one of the options")
	c.post("/admin/settings/sign-up", url.Values{"sign_up": {"waitlist"}, "max_accounts": {"500"}}, "/admin/settings#sign-up", "flash.console.saved")
	has(t, "settings", c.page("/admin/settings"), "New people join the waitlist.", `value="500"`)
	c.post("/admin/settings/operator", url.Values{"operator.name": {"Max Mustermann"}, "operator.address": {"Musterweg 1\r\n12345 Berlin\r\n"}, "operator.email": {"ops@example.org"}}, "/admin/settings#operator", "")
	has(t, "settings", c.page("/admin/settings"), "Musterweg 1\n12345 Berlin</textarea>")
	c.post("/admin/settings/reset", url.Values{"key": {"free_per_month"}}, "/admin/settings", "flash.console.saved")
	hasNot(t, "settings", c.page("/admin/settings"), `value="7"`)
	c.post("/admin/messages/announcements", url.Values{"title.en": {"Back on Monday"}, "banner": {"on"}}, "", "")
	c.post("/admin/messages/announcements", url.Values{"title.en": {"Back on Monday"}, "title.de": {"Montag zurück"}, "text.en": {"We are."}, "text.de": {"Wir sind."}, "banner": {"on"}, "audience": {"all"}}, "/admin/messages/announcements", "flash.console.announced")
	has(t, "announcements", c.page("/admin/messages/announcements"), "1 announcement is out right now.", "Back on Monday")
}

// A source is added, read next and paused; failed work runs again.
func TestConsoleWork(t *testing.T) {
	ops := &fakeOps{enabled: true}
	c := openConsole(t, identity.RoleOwner, func(s *web.Server) { s.Ops = ops })
	c.post("/admin/jobs/sources/7/read", nil, "/admin/jobs/sources/7", "flash.console.source_next")
	c.post("/admin/jobs/sources/7/off", nil, "/admin/jobs/sources/7", "flash.console.source_off")
	has(t, "a paused source", c.page("/admin/jobs/sources/7"), "Beispiel AG is paused.", "Switch on")
	c.post("/admin/jobs/sources", url.Values{"url": {"no address"}}, "/admin/jobs/sources", "flash.board.fetch_failed")
	c.post("/admin/operation/work/42/retry", nil, "/admin/operation#failed", "flash.console.retried")
	c.post("/admin/operation/plan", nil, "/admin/operation", "flash.console.planned")
	if ops.next != 1 || ops.enabled || len(ops.retried) != 1 || ops.planned != 1 {
		t.Errorf("done: %+v", ops)
	}
	log := c.page("/admin/log")
	has(t, "log", log, "Source put first", "Source paused", "Failed work started again", "Work started by hand")
	hasNot(t, "log", log, "<p>Source added")
}
