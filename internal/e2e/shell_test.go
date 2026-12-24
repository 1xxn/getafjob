//go:build e2e

package e2e

import (
	"strings"
	"testing"
)

// setLanguage switches the signed-in user's language in the account menu.
func setLanguage(tab *Tab, locale string) {
	tab.t.Helper()
	tab.Go("/")
	tab.Click(`.shell-user`)
	tab.WaitFor("document.getElementById('user-menu').matches(':popover-open')")
	tab.Click(`#user-menu button[name="locale"][value="` + locale + `"]`)
	tab.WaitFor("document.documentElement.lang === '" + locale + "'")
}

// follow clicks through the navigation: every link opens its page and is marked as the current one.
func follow(tab *Tab) {
	tab.t.Helper()
	tab.Go("/")
	tab.Mark()
	for _, p := range []string{"/jobs", "/applications", "/profile", "/autopilot", "/"} {
		tab.Click(`.shell-nav a[href="` + p + `"]`)
		tab.WaitFor("location.pathname === '" + p + "' && document.querySelector('.shell-nav [aria-current=\"page\"]')?.getAttribute('href') === '" + p + "'")
		tab.WaitFor("document.activeElement?.tagName === 'H1'")
		tab.NoOverflow(p)
	}
	tab.Same("a link")
}

// Links swap the page without a reload, move focus to the heading and mark where you are; theme and language are in the
// account menu.
func TestNavigation(t *testing.T) {
	tab := OpenIn(t, Demo(t), 1440, 900, "light")
	follow(tab)
	tab.Click(".shell-user")
	tab.WaitFor("document.getElementById('user-menu').matches(':popover-open')")
	tab.Axe("account menu")
	tab.Click(`#user-menu button[name="theme"][value="dark"]`)
	tab.WaitFor("document.documentElement.dataset.theme === 'dark'")
	tab.Shot("dark")
	tab.Click(".shell-user")
	tab.Click(`#user-menu button[name="theme"][value=""]`)
	tab.WaitFor("!document.documentElement.dataset.theme")

	before := tab.Text("return document.documentElement.lang")
	setLanguage(tab, map[string]string{"en": "de", "de": "en"}[before])
	setLanguage(tab, before)
}

// On a phone the navigation is a bar at the bottom edge with every page in reach.
func TestNavigationOnAPhone(t *testing.T) {
	tab := OpenIn(t, Demo(t), 375, 812, "dark")
	follow(tab)
	if tab.Eval("const r = document.querySelector('.shell-nav').getBoundingClientRect(); return r.bottom > innerHeight - 40 && r.bottom <= innerHeight && r.width > 300") != "true" {
		t.Error("the navigation is not at the bottom edge")
	}
	tab.Shot("bottom")
	tab.Click(".shell-user")
	tab.Click(`#user-menu a[href="/settings"]`)
	tab.WaitFor("location.pathname === '/settings/notifications'")
}

// The bell opens the newest entries, each a link to its application; a live event refreshes it in place and marking
// read clears the count.
func TestBell(t *testing.T) {
	tab := OpenIn(t, Demo(t), 1440, 900, "light")
	tab.Go("/")
	tab.El(`#bell[data-unread] .shell-bell-btn`)
	tab.Click(`#bell .shell-bell-btn`)
	tab.WaitFor("document.getElementById('bell-menu').matches(':popover-open')")
	if tab.Has(`#bell-menu .act-item`) {
		if href := tab.Text(`return document.querySelector('#bell-menu .act-item').getAttribute('href')`); !strings.HasPrefix(href, "/applications/") {
			t.Errorf("bell entry links to %s", href)
		}
	}
	tab.Axe("bell menu")
	tab.Shot("bell")

	tab.Mark()
	tab.Eval("document.getElementById('bell').dataset.e2e = 'old'; document.body.dispatchEvent(new CustomEvent('getafjob:app', {detail: {}})); return true")
	tab.WaitFor("!document.getElementById('bell').dataset.e2e")
	tab.Same("the live refresh")
	if tab.Has(`#bell [data-mark-read]`) {
		tab.Click(`#bell [data-mark-read]`)
		tab.WaitFor("document.getElementById('bell').dataset.unread === '0'")
	}
}

// Today offers push messages once per browser. "Not now" takes the offer away for good; a browser that cannot take them
// never shows it.
func TestPushOffer(t *testing.T) {
	tab := OpenIn(t, Demo(t), 1440, 900, "light")
	visible := `document.querySelector('[data-push-offer]')?.checkVisibility() === true`
	tab.Go("/")
	tab.Eval("localStorage.removeItem('push-later'); return true")
	tab.Go("/")
	if tab.Eval("return 'serviceWorker' in navigator && 'PushManager' in window && 'Notification' in window && Notification.permission === 'default'") != "true" {
		if tab.Eval("return "+visible) == "true" {
			t.Error("the offer is there although this browser cannot take push messages")
		}
		t.Log("this browser takes no push messages")
		return
	}
	tab.WaitFor(visible)
	tab.Axe("push offer")
	tab.Shot("offer")
	tab.Click(`[data-push-later]`)
	tab.WaitFor("!(" + visible + ")")
	tab.Go("/")
	if tab.Eval("return "+visible) == "true" {
		t.Error("the offer is back after a reload")
	}
}
