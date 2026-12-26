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

// Deliver takes the mails of support.
func (*mailbox) Deliver(context.Context, string, string, []byte) error { return nil }

func (a *app) userID(email string) (id uuid.UUID) {
	a.t.Helper()
	if err := db.InSystemTx(a.t.Context(), a.pool, func(tx pgx.Tx) error {
		return tx.QueryRow(a.t.Context(), "SELECT id FROM users WHERE email = $1", email).Scan(&id)
	}); err != nil {
		a.t.Fatal(err)
	}
	return id
}

// TestSupportLive drives the panel in a browser against the real database and its notifications: two tabs of a customer
// and an operator who writes. It needs GETAFJOB_BROWSER_BIN.
func TestSupportLive(t *testing.T) {
	bin := os.Getenv("GETAFJOB_BROWSER_BIN")
	if bin == "" || testing.Short() {
		t.Skip("set GETAFJOB_BROWSER_BIN")
	}
	hub := events.NewHub()
	a := newApp(t, func(s *web.Server) { s.Events = hub })
	ctx, stop := context.WithCancel(t.Context())
	go events.Listen(ctx, a.pool, hub, slog.New(slog.DiscardHandler))
	session := signedIn(t, a)
	signedInAs(t, a, "olga@example.com", identity.RoleSupport)
	user, op := a.userID("max.mustermann@example.com"), a.userID("olga@example.com")

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		r.AddCookie(&http.Cookie{Name: web.SessionCookie, Value: session})
		a.h.ServeHTTP(w, r)
	}))
	defer func() { stop(); srv.CloseClientConnections(); srv.Close() }()
	base := strings.Replace(srv.URL, "127.0.0.1", "localhost", 1)

	u, err := launcher.New().Bin(bin).Headless(true).Launch()
	if err != nil {
		t.Fatal(err)
	}
	b := rod.New().ControlURL(u)
	if err := b.Connect(); err != nil {
		t.Fatal(err)
	}
	defer func() { _ = b.Close() }()
	open := func(path string) *rod.Page {
		p, err := b.Page(proto.TargetCreateTarget{URL: base + path})
		if err != nil {
			t.Fatal(err)
		}
		if err := errors.Join(p.WaitLoad(), p.SetViewport(&proto.EmulationSetDeviceMetricsOverride{Width: 1280, Height: 860, DeviceScaleFactor: 1})); err != nil {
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
			text, _ := p.Eval("() => document.querySelector('dialog#help')?.innerText + ' | ' + location.href")
			t.Fatalf("%s: %v\n%s", cond, err, text.Value.Str())
		}
	}
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}

	// The panel opens beside the page and searches while somebody types.
	one := open("/")
	do(one, `document.querySelector('.help-open').click()`)
	wait(one, `document.querySelector('dialog#help[open] .help-list')`)
	do(one, `const f = document.querySelector('[data-help-search]'); f.value = 'captcha'; f.dispatchEvent(new Event('input', {bubbles: true}))`)
	wait(one, `document.querySelectorAll('.help-list summary').length < 4 && document.querySelector('.help-list summary').textContent.includes('see a person')`)
	do(one, `document.querySelector('.help-write a').click()`)
	wait(one, `document.querySelector('.help-form textarea')`)
	do(one, `document.querySelector('.help-form textarea').value = 'Why does nothing go out?'; document.querySelector('.help-form button[type=submit]').click()`)
	wait(one, `document.querySelector('dialog#help .chat-own')?.textContent.includes('Why does nothing go out?')`)
	if n, _ := one.Eval("() => location.pathname"); n.Value.Str() != "/" {
		t.Errorf("the page changed to %s", n.Value.Str())
	}
	list, err := a.support.Mine(ctx, user)
	must(err)
	if len(list) != 1 {
		t.Fatalf("%d conversations", len(list))
	}
	id := list[0].ID

	// The answer comes by itself to both tabs; what is being written stays.
	two := open("/applications")
	do(one, `document.querySelector('#chat-text').value = 'half a sen'`)
	must(a.support.AnswerTyping(ctx, id))
	wait(one, `!document.querySelector('[data-chat-typing]').hidden`)
	must(a.support.Answer(ctx, op, id, "Your plan is used up."))
	wait(one, `document.querySelector('.chat-log').textContent.includes('Your plan is used up.')`)
	wait(one, `document.querySelector('#chat-text').value === 'half a sen' && document.querySelector('[data-chat-typing]').hidden`)
	wait(two, `document.querySelector('.help-open')`)

	// The tab was behind the other one: only when somebody looks at it, the operator reads that it was read. The customer
	// reads that the operator is here.
	if th, err := a.support.Thread(ctx, id); err != nil || th.CustomerReadAt.After(th.Messages[len(th.Messages)-1].At) {
		t.Errorf("read in a tab nobody sees: %v", err)
	}
	if _, err := one.Activate(); err != nil {
		t.Fatal(err)
	}
	deadline := time.Now().Add(8 * time.Second)
	for {
		th, err := a.support.Thread(ctx, id)
		must(err)
		if th.CustomerReadAt.After(th.Messages[len(th.Messages)-1].At) {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("the answer was not marked as read")
		}
		time.Sleep(50 * time.Millisecond)
	}
	must(a.support.Here(ctx, op, true))
	wait(one, `document.querySelector('.chat-here')?.textContent.includes('Somebody is here')`)

	// Enter sends, and the other side has it once.
	do(one, `const f = document.querySelector('#chat-text'); f.value = 'Thanks'; f.focus(); f.dispatchEvent(new KeyboardEvent('keydown', {key: 'Enter', bubbles: true, cancelable: true}))`)
	wait(one, `[...document.querySelectorAll('.chat-own')].filter(x => x.textContent.includes('Thanks')).length === 1 && document.querySelector('#chat-text').value === ''`)

	// Another page by a boosted link: the panel comes back with the conversation.
	do(one, `document.querySelector('.nav a[href="/me"]').click()`)
	wait(one, `location.pathname === '/me' && document.querySelector('dialog#help[open] .chat-log')?.textContent.includes('Thanks')`)

	// A tab without the panel shows that an answer waits, and opens the messages.
	must(a.support.Answer(ctx, op, id, "You are welcome."))
	wait(two, `!document.querySelector('[data-help-new]').hidden`)
	must(a.support.Close(ctx, op, id))
	wait(one, `document.querySelector('dialog#help .chat-done')`)
	do(one, `document.querySelector('.chat-done button[value="1"]').click()`)
	wait(one, `document.querySelector('.chat-done')?.textContent.includes('Good to hear')`)
	th, err := a.support.Thread(ctx, id)
	must(err)
	if th.State != support.Done || th.Helpful == nil || !*th.Helpful || len(th.Messages) != 5 {
		t.Errorf("at the end %+v with %d messages", th.Conversation, len(th.Messages))
	}
	do(one, `document.querySelector('[data-help-close]').click()`)
	wait(one, `!document.querySelector('dialog#help').open && !sessionStorage.getItem('help')`)
}

// Operators hear on their stream what customers write; customers hear nothing of others.
func TestOperatorsFollowTheDesk(t *testing.T) {
	if testing.Short() {
		t.Skip("integration")
	}
	hub := events.NewHub()
	a := newApp(t, func(s *web.Server) { s.Events = hub })
	session := signedInAs(t, a, "olga@example.com", identity.RoleSupport)
	other := signedIn(t, a)
	hear := func(cookie string) string {
		ctx, cancel := context.WithTimeout(t.Context(), 1500*time.Millisecond)
		defer cancel()
		r := httptest.NewRequestWithContext(ctx, http.MethodGet, "https://jobs.example.org/events", nil)
		r.AddCookie(&http.Cookie{Name: web.SessionCookie, Value: cookie})
		w := httptest.NewRecorder()
		go func() {
			time.Sleep(700 * time.Millisecond)
			hub.Publish(events.Event{User: events.Desk, Topic: events.TopicSupport, Event: support.EventMessage, From: "customer"})
		}()
		a.h.ServeHTTP(w, r)
		return w.Body.String()
	}
	if got := hear(session); !strings.Contains(got, "event: support") {
		t.Errorf("the operator hears %q", got)
	}
	if got := hear(other); strings.Contains(got, "event: support") {
		t.Errorf("a customer hears %q", got)
	}
}
