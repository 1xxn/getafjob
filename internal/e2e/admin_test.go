//go:build e2e

package e2e

import (
	"fmt"
	"os"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/go-rod/rod"
	"github.com/go-rod/rod/lib/proto"
)

var (
	adminOnce    sync.Once
	adminBrowser *rod.Browser
	adminErr     error
)

// Admin is a browser signed in as an invited admin of the stack.
func Admin(t *testing.T) *rod.Browser {
	t.Helper()
	invite := os.Getenv("GETAFJOB_E2E_ADMIN_INVITE")
	if invite == "" {
		t.Skip("GETAFJOB_E2E_ADMIN_INVITE not set: no admin")
	}
	adminOnce.Do(func() {
		adminBrowser, adminErr = shared.Incognito()
		if adminErr == nil {
			adminErr = signIn(adminBrowser, invite)
		}
		if adminErr == nil {
			adminErr = setUpPasskey(adminBrowser)
		}
	})
	if adminErr != nil {
		t.Fatalf("admin sign in: %v", adminErr)
	}
	return adminBrowser
}

// setUpPasskey goes through the gate of the console as an owner does on the first visit: make a passkey, sign in with it.
func setUpPasskey(b *rod.Browser) error {
	p, err := b.Page(proto.TargetCreateTarget{})
	if err != nil {
		return err
	}
	defer func() { _ = p.Close() }()
	p = p.Timeout(30 * time.Second)
	if err := (proto.WebAuthnEnable{}).Call(p); err != nil {
		return err
	}
	if _, err := (proto.WebAuthnAddVirtualAuthenticator{Options: &proto.WebAuthnVirtualAuthenticatorOptions{Protocol: proto.WebAuthnAuthenticatorProtocolCtap2,
		Transport: proto.WebAuthnAuthenticatorTransportInternal, HasResidentKey: true, HasUserVerification: true, IsUserVerified: true,
		AutomaticPresenceSimulation: true}}).Call(p); err != nil {
		return err
	}
	if err := p.Navigate(base + "/admin/customers/invite"); err != nil {
		return err
	}
	for _, step := range []string{"register", "sign-in"} {
		btn, err := p.Element(`button[data-passkey="` + step + `"]:not([hidden])`)
		if err != nil {
			return fmt.Errorf("passkey %s: %w", step, err)
		}
		if err := btn.Click(proto.InputMouseButtonLeft, 1); err != nil {
			return err
		}
	}
	_, err = p.Element("[data-invite]")
	return err
}

// An owner invites without the CLI, sees the link once and takes it back.
func TestConsoleInvites(t *testing.T) {
	tab := OpenIn(t, Admin(t), 1440, 900, "dark")
	tab.Go("/admin/customers/invite")
	tab.El(`.con-side a[aria-current="page"][href="/admin/customers"]`)
	email := "e2e-invitee-" + strconv.FormatInt(time.Now().UnixNano(), 36) + "@example.org"
	tab.Type("#f-email", email)
	tab.Click(`[data-invite] button[type="submit"]`)
	tab.WaitWithin(10*time.Second, "!!document.querySelector('[data-invite-link] input')")
	if link := tab.Eval("return document.querySelector('[data-invite-link] input').value"); !strings.Contains(link, "/invite/") {
		t.Fatalf("invitation link %s", link)
	}
	// Copy: the button confirms, or (no clipboard permission) selects the link for Ctrl+C.
	tab.Click(`[data-copy="invite-link"]`)
	tab.WaitWithin(5*time.Second, `(() => { const b = document.querySelector('[data-copy="invite-link"]');
		return b.querySelector('span').textContent === b.dataset.copied || document.activeElement.id === 'invite-link' })()`)
	tab.Axe("/admin/customers/invite")
	tab.Shot("invited")
	tab.Click(`[data-invite-row="` + email + `"] button[type="submit"]`)
	tab.WaitFor("document.getElementById('confirm-dialog').open")
	tab.Click("[data-confirm-ok]")
	tab.WaitWithin(10*time.Second, "!document.querySelector('[data-invite-link]') && !document.querySelector('[data-invite-row=\""+email+"\"]')")
}

// consolePages are all places of the console.
var consolePages = []string{"/admin", "/admin/customers", "/admin/messages", "/admin/messages/answers", "/admin/messages/announcements", "/admin/applications", "/admin/jobs", "/admin/jobs/sources",
	"/admin/jobs/crawler", "/admin/money", "/admin/operation", "/admin/operation/errors", "/admin/operation/mails", "/admin/settings", "/admin/log"}

// Every place opens on the real stack, reads well for a screen reader and fits on a phone.
func TestConsolePages(t *testing.T) {
	tab, phone := OpenIn(t, Admin(t), 1440, 900, "dark"), OpenIn(t, Admin(t), 375, 812, "light")
	for _, p := range consolePages {
		tab.Go(p)
		tab.El(`.con-side a[aria-current="page"][href="` + p + `"]`)
		tab.Axe(p)
		phone.Go(p)
		phone.El(".con-main h1")
		phone.NoOverflow(p)
	}
	// The parts that run in containers of their own are seen: the worker and the way to the internet.
	tab.Go("/admin/operation")
	if n := tab.Eval("return document.querySelectorAll('.con-parts .con-down').length"); n != "0" {
		t.Errorf("%s parts of the running stack count as down", n)
	}
	// The maintenance switch is there and off; a journey must not close the shared stack for the others.
	tab.El(`[data-maintenance="off"] [data-maintenance-start]`)
	tab.Shot("operation")
}

// A source is paused and switched on again, a limit on accounts set and taken back, an announcement for next week made
// and ended: nothing of it reaches the other journeys.
func TestConsoleActions(t *testing.T) {
	tab := OpenIn(t, Admin(t), 1440, 900, "light")
	ok := func() {
		tab.WaitFor("document.getElementById('confirm-dialog').open")
		tab.Click("[data-confirm-ok]")
	}
	tab.Go("/admin/jobs/sources?state=all")
	tab.Click(".con-table tbody a")
	tab.WaitWithin(10*time.Second, "/^\\/admin\\/jobs\\/sources\\/\\d+$/.test(location.pathname)")
	tab.Click(`form[action$="/off"] button`)
	ok()
	tab.WaitWithin(10*time.Second, `!!document.querySelector('form[action$="/on"]')`)
	tab.Click(`form[action$="/on"] button`)
	tab.WaitWithin(10*time.Second, `!!document.querySelector('form[action$="/off"]')`)

	tab.Go("/admin/settings")
	tab.Eval("document.querySelector('#s-max_accounts').value = '100000'; return true")
	tab.Click(`#sign-up form button[type="submit"]`)
	tab.WaitWithin(10*time.Second, `!!document.querySelector('#sign-up button[value="max_accounts"]')`)
	tab.Click(`#sign-up button[value="max_accounts"]`)
	tab.WaitWithin(10*time.Second, `!document.querySelector('#sign-up button[value="max_accounts"]')`)

	tab.Go("/admin/messages/announcements")
	title := "e2e " + strconv.FormatInt(time.Now().UnixNano(), 36)
	from := time.Now().AddDate(0, 0, 7).Format("2006-01-02T15:04")
	tab.Eval(`const open = document.querySelector('.con-unfold'); open.open = true;
		for (const [id, v] of [['title-en', '` + title + `'], ['title-de', '` + title + `'], ['text-en', 'Text'], ['text-de', 'Text'], ['f-from', '` + from + `']]) document.getElementById(id).value = v; return true`)
	tab.Click(`.con-unfold form button[type="submit"]`)
	ok()
	tab.WaitWithin(10*time.Second, "document.querySelector('.con-told')?.textContent.includes('"+title+"')")
	tab.Click(`.con-told li:first-child form button`)
	ok()
	tab.WaitWithin(10*time.Second, "!document.querySelector('.con-told li:first-child form')")
	tab.Go("/admin/log")
	tab.WaitFor("document.querySelector('.con-log').textContent.includes('" + title + "')")
}
