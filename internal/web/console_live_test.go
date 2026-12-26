package web_test

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/go-rod/rod"
	"github.com/go-rod/rod/lib/launcher"
	"github.com/go-rod/rod/lib/proto"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/1xxn/getafjob/internal/identity"
	"github.com/1xxn/getafjob/internal/platform/db"
	"github.com/1xxn/getafjob/internal/platform/events"
	"github.com/1xxn/getafjob/internal/support"
	"github.com/1xxn/getafjob/internal/web"
)

// failedApplication is one of the user that stopped in the form of Eichenhof.
func (a *app) failedApplication(user uuid.UUID) (id uuid.UUID) {
	a.t.Helper()
	now := time.Now()
	if err := db.InSystemTx(a.t.Context(), a.pool, func(tx pgx.Tx) error {
		var job int64
		if err := tx.QueryRow(a.t.Context(), `INSERT INTO jobs (fingerprint, match_key, source, external_id, company, title, url, content_hash, first_seen, last_seen)
			VALUES ('fp-live', 'k-live', 'demo', 'fp-live', 'Eichenhof Versicherung', 'Go Developer', 'https://jobs.example.org/1', 'h', $1, $1) RETURNING id`, now).Scan(&job); err != nil {
			return err
		}
		if err := tx.QueryRow(a.t.Context(), "INSERT INTO applications (user_id, job_id, state, created_at, updated_at) VALUES ($1, $2, 'failed', $3, $3) RETURNING id", user, job, now).Scan(&id); err != nil {
			return err
		}
		if _, err := tx.Exec(a.t.Context(), `INSERT INTO application_events (application_id, user_id, at, event, from_state, to_state, actor, detail) VALUES ($1, $2, $3, 'fail', 'running', 'failed', 'runner', '{"reason": "the form did not move on"}')`, id, user, now); err != nil {
			return err
		}
		_, err := tx.Exec(a.t.Context(), `INSERT INTO runs (application_id, user_id, runner_id, host, token_hash, leased_at, expires_at, finished_at, outcome, adapter)
			VALUES ($1, $2, 'runner-a', 'eichenhof.example.org', decode(repeat('ab', 32), 'hex'), $3::timestamptz - interval '2 minutes', $3, $3, 'parked', 'workday')`, id, user, now)
		return err
	}); err != nil {
		a.t.Fatal(err)
	}
	return id
}

// TestConsoleLive goes through an operator's day in a browser against the real database: answer a customer live, find out
// why an application failed, give more applications, pause a source, change the sign-up, announce something. It needs
// GETAFJOB_BROWSER_BIN.
func TestConsoleLive(t *testing.T) {
	bin := os.Getenv("GETAFJOB_BROWSER_BIN")
	if bin == "" || testing.Short() {
		t.Skip("set GETAFJOB_BROWSER_BIN")
	}
	hub := events.NewHub()
	ops := &fakeOps{enabled: true}
	c := openConsole(t, identity.RoleOwner, func(s *web.Server) { s.Events, s.Ops = hub, ops })
	ctx, stop := context.WithCancel(t.Context())
	go events.Listen(ctx, c.pool, hub, slog.New(slog.DiscardHandler))
	customer := signedIn(t, c.app)
	user := c.userID("max.mustermann@example.com")
	app := c.failedApplication(user)

	serve := func(session string) (string, func()) {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			r.AddCookie(&http.Cookie{Name: web.SessionCookie, Value: session})
			c.h.ServeHTTP(w, r)
		}))
		return strings.Replace(srv.URL, "127.0.0.1", "localhost", 1), func() { srv.CloseClientConnections(); srv.Close() }
	}
	theirs, closeTheirs := serve(customer)
	ours, closeOurs := serve(c.cookie)
	defer func() { stop(); closeTheirs(); closeOurs() }()

	u, err := launcher.New().Bin(bin).Headless(true).Launch()
	if err != nil {
		t.Fatal(err)
	}
	b := rod.New().ControlURL(u)
	if err := b.Connect(); err != nil {
		t.Fatal(err)
	}
	defer func() { _ = b.Close() }()
	open := func(url string, width int) *rod.Page {
		t.Helper()
		p, err := b.Page(proto.TargetCreateTarget{URL: url})
		if err != nil {
			t.Fatal(err)
		}
		if err := errors.Join(p.WaitLoad(), p.SetViewport(&proto.EmulationSetDeviceMetricsOverride{Width: width, Height: 900, DeviceScaleFactor: 1})); err != nil {
			t.Fatal(err)
		}
		return p
	}
	do := func(p *rod.Page, js string) {
		t.Helper()
		if _, err := p.Eval("() => {" + js + "}"); err != nil {
			t.Fatalf("%s: %v", js, err)
		}
	}
	wait := func(p *rod.Page, cond string) {
		t.Helper()
		if err := p.Timeout(8 * time.Second).Wait(rod.Eval("() => !!(" + cond + ")")); err != nil {
			text, _ := p.Eval("() => location.href + ' | ' + document.querySelector('main')?.innerText.slice(0, 600)")
			t.Fatalf("%s: %v\n%s", cond, err, text.Value.Str())
		}
	}
	h1 := func(text string) string { return `document.querySelector('h1')?.textContent.includes('` + text + `')` }

	// A customer writes; the message shows up in the open inbox by itself, and the answer in the customer's open page.
	desk := open(ours+"/admin/messages", 1280)
	wait(desk, h1("Nobody is waiting"))
	talk, err := c.support.Open(ctx, support.NewRequest{User: user, Topic: support.TopicApplication, Application: app, Text: "Why did Eichenhof stop?"})
	if err != nil {
		t.Fatal(err)
	}
	wait(desk, `document.querySelector('[data-inbox] .con-unread')?.textContent.includes('Max Mustermann')`)
	page := open(theirs+"/help/messages/"+talk.ID.String(), 1280)
	do(desk, `document.querySelector('[data-inbox] .con-unread').click()`)
	wait(desk, `document.querySelector('.chat-log')?.textContent.includes('Why did Eichenhof stop?')`)
	if err := c.support.Typing(ctx, support.Who{User: user}, talk.ID); err != nil {
		t.Fatal(err)
	}
	wait(desk, `!document.querySelector('[data-chat-typing]').hidden`)
	do(desk, `document.querySelector('#chat-text').value = 'The form wants a certificate.'; document.querySelector('.chat-form button[type=submit]').click()`)
	wait(desk, `document.querySelector('.chat-log').textContent.includes('The form wants a certificate.') && document.querySelector('#chat-text').value === ''`)
	wait(page, `document.querySelector('.chat-log')?.textContent.includes('The form wants a certificate.')`)

	// From the conversation to the application, which says where it stopped.
	do(desk, `document.querySelector('.con-facts a[href^="/admin/applications/"]').click()`)
	wait(desk, h1("The form of Eichenhof Versicherung did not go on."))
	do(desk, `document.querySelector('.con-facts a[href^="/admin/customers/"]').click()`)
	wait(desk, `location.pathname === '/admin/customers/`+user.String()+`'`)

	// More applications: a form that opens, a value that is not taken, one that is.
	do(desk, `[...document.querySelectorAll('.con-acts summary')].find(x => x.textContent.includes('more applications')).click(); document.querySelector('#f-per_month').value = '40'; document.querySelector('#f-reason').value = 'The form was at fault'; document.querySelector('.con-unfold[open] form').requestSubmit()`)
	wait(desk, `document.querySelector('.con-gift')?.textContent.includes('The form was at fault') && document.querySelector('.ui-toast')`)

	// The search opens with a key; the source it finds is paused after a question.
	do(desk, `document.body.dispatchEvent(new KeyboardEvent('keydown', {key: '/', bubbles: true, cancelable: true}))`)
	wait(desk, `document.activeElement?.matches('.con-side [data-search-key]')`)
	do(desk, `document.activeElement.value = 'beispiel'; document.activeElement.form.requestSubmit()`)
	wait(desk, h1("Beispiel AG cannot be read."))
	do(desk, `document.querySelector('form[action$="/off"] button').click()`)
	wait(desk, `document.querySelector('#confirm-dialog').open`)
	do(desk, `document.querySelector('[data-confirm-ok]').click()`)
	wait(desk, h1("Beispiel AG is paused."))
	if ops.enabled {
		t.Error("the source is still read")
	}

	// The sign-up on a phone, through the menu.
	phone := open(ours+"/admin", 375)
	wait(phone, `getComputedStyle(document.querySelector('#con-side')).display === 'none'`)
	do(phone, `document.querySelector('.con-menu').click()`)
	wait(phone, `document.querySelector('#con-side').matches(':popover-open')`)
	do(phone, `document.querySelector('#con-side a[href="/admin/settings"]').click()`)
	wait(phone, h1("Only people you invite")+` && !document.querySelector('#con-side').matches(':popover-open')`)
	do(phone, `document.querySelector('input[name="sign_up"][value="waitlist"]').click(); document.querySelector('#sign-up form').requestSubmit()`)
	wait(phone, h1("New people join the waitlist."))

	// An announcement reaches the customer at the top of the app.
	do(desk, `document.querySelector('.con-side a[href="/admin/messages"]').click()`)
	wait(desk, `document.querySelector('.con-side a[href="/admin/messages/announcements"]')`)
	do(desk, `document.querySelector('.con-side a[href="/admin/messages/announcements"]').click()`)
	wait(desk, h1("Nothing is announced"))
	do(desk, `for (const [id, v] of [['title-en', 'Back on Monday'], ['title-de', 'Montag zurück'], ['text-en', 'We are closed until then.'], ['text-de', 'Bis dahin ist zu.']]) document.getElementById(id).value = v; document.querySelector('.con-unfold[open] form').requestSubmit()`)
	wait(desk, `document.querySelector('#confirm-dialog').open`)
	do(desk, `document.querySelector('[data-confirm-ok]').click()`)
	wait(desk, h1("1 announcement is out right now."))
	home := open(theirs+"/", 1280)
	wait(home, `document.querySelector('main').textContent.includes('Back on Monday')`)

	// All of it is in the log.
	do(desk, `document.querySelector('.con-side a[href="/admin/log"]').click()`)
	wait(desk, h1("Last change"))
	has(t, "log", c.page("/admin/log"), "Announcement: Back on Monday", "Settings changed", "Source paused", "Other allowance given: 40", "Answered in conversation")
}
