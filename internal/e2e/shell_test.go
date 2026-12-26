//go:build e2e

package e2e

import (
	"testing"

	"github.com/go-rod/rod/lib/input"
)

// setLanguage switches the signed-in user's language.
func setLanguage(tab *Tab, locale string) {
	tab.t.Helper()
	tab.Go("/settings/look")
	tab.Click(`main button[name="locale"][value="` + locale + `"]`)
	tab.WaitFor("document.documentElement.lang === '" + locale + "' && document.readyState === 'complete'")
}

// follow clicks through the three places: every link opens its page and is marked as the current one.
func follow(tab *Tab) {
	tab.t.Helper()
	tab.Go("/")
	tab.Mark()
	for _, p := range []string{"/applications", "/me", "/"} {
		tab.Click(`.nav a[href="` + p + `"]`)
		tab.WaitFor("location.pathname === '" + p + "' && document.querySelector('.nav [aria-current=\"page\"]')?.getAttribute('href') === '" + p + "'")
		tab.WaitFor("document.activeElement?.tagName === 'H1'")
		tab.NoOverflow(p)
	}
	tab.Same("a link")
}

const menuOpen = "document.getElementById('user-menu').matches(':popover-open')"

// Links swap the page without a reload, move focus to the heading and mark where you are; the rest is in a menu.
func TestNavigation(t *testing.T) {
	tab := OpenIn(t, Demo(t), 1440, 900, "light")
	follow(tab)
	menu := `[popovertarget="user-menu"], [commandfor="user-menu"]`
	for _, p := range []string{"/results", "/settings"} {
		tab.Click(menu)
		tab.WaitFor(menuOpen)
		tab.Axe("menu")
		tab.Click(`#user-menu a[href="` + p + `"]`)
		tab.WaitFor("location.pathname === '" + p + "' && document.querySelector('main h1')")
	}
	tab.Go("/settings/look")
	tab.Click(`main button[name="theme"][value="dark"]`)
	tab.WaitFor("document.documentElement.dataset.theme === 'dark'")
	tab.Shot("dark")
	tab.Click(`main button[name="theme"][value=""]`)
	tab.WaitFor("!document.documentElement.dataset.theme")

	before := tab.Text("return document.documentElement.lang")
	setLanguage(tab, map[string]string{"en": "de", "de": "en"}[before])
	setLanguage(tab, before)
}

// On a phone the navigation is a bar at the bottom edge with every place in reach.
func TestNavigationOnAPhone(t *testing.T) {
	tab := OpenIn(t, Demo(t), 375, 812, "dark")
	follow(tab)
	if tab.Eval("const r = document.querySelector('.nav').getBoundingClientRect(); return r.bottom > innerHeight - 40 && r.bottom <= innerHeight && r.width > 300") != "true" {
		t.Error("the navigation is not at the bottom edge")
	}
	tab.Shot("bottom")
}

// Something new shows without a reload: a live event refreshes the state in the top bar and the page in place.
func TestLiveRefresh(t *testing.T) {
	tab := OpenIn(t, Demo(t), 1440, 900, "light")
	tab.Go("/")
	tab.Mark()
	tab.Eval("document.getElementById('run').dataset.e2e = 'old'; document.body.dispatchEvent(new CustomEvent('getafjob:app', {detail: {}})); return true")
	tab.WaitFor("!document.getElementById('run').dataset.e2e")
	tab.Same("the live refresh")
}

// The weekly report counts what was sent and says how the saved time is counted.
func TestReport(t *testing.T) {
	tab := OpenIn(t, Demo(t), 1440, 900, "light")
	tab.Go("/report")
	tab.El(`[data-number="sent"]`)
	tab.Axe("/report")
	tab.FullShot("report")
}

// Everything can be reached with the Tab key, in sight and with a visible focus; the first stop skips the navigation.
func TestKeyboard(t *testing.T) {
	tab := OpenIn(t, Demo(t), 1440, 900, "light")
	for _, p := range []string{"/", "/applications", "/me", "/jobs", "/settings", "/setup/look"} {
		tab.Go(p)
		for i := range 25 {
			must(t, tab.Page.Keyboard.Type(input.Tab))
			at := tab.Text(`const a = document.activeElement, r = a.getBoundingClientRect(), s = getComputedStyle(a);
				if (a === document.body) return '';
				const around = [a, a.parentElement, a.nextElementSibling, a.closest('.search, .tell-form, .drop, .ui-pick')].filter(Boolean).map(e => getComputedStyle(e));
				const seen = around.some(c => c.outlineStyle !== 'none' && parseFloat(c.outlineWidth) > 0 || c.boxShadow !== 'none');
				const inSight = r.width > 0 && r.bottom > 0 && r.top < innerHeight;
				return seen && inSight ? 'ok' : (a.outerHTML.slice(0, 160).replaceAll('"', "'") + (inSight ? ' has no visible focus' : ' is out of sight'))`)
			if at == "" {
				break
			}
			if at != "ok" {
				t.Errorf("%s, stop %d: %s", p, i+1, at)
			}
			if i == 0 && tab.Text(`return document.activeElement.getAttribute('href') ?? ''`) != "#main" {
				t.Errorf("%s: the first stop does not skip the navigation", p)
			}
		}
	}
}
