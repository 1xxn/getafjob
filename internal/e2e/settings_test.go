//go:build e2e

package e2e

import (
	"encoding/json"
	"testing"
)

// The three settings pages mark where you are, and saving one switch leaves the others alone.
func TestSettings(t *testing.T) {
	tab := OpenIn(t, Demo(t), 1440, 900, "light")
	sections := []string{"notifications", "connections", "account"}
	for _, s := range sections {
		tab.Go("/settings/" + s)
		tab.El(`main .ui-tab[aria-current][href="/settings/` + s + `"]`)
		tab.Axe("/settings/" + s)
		tab.FullShot(s)
	}

	tab.Go("/settings/notifications")
	box := `input[name="mail_summary"]`
	state := func() string { return tab.Eval("return document.querySelector('" + box + "').checked") }
	others := `return [...document.querySelectorAll('main input[type="checkbox"]:not([name="mail_summary"])')].map(i => i.name + i.checked).join()`
	before, rest := state(), tab.Eval(others)
	for range 2 { // turned over and back
		was := state()
		tab.Click(box)
		tab.Eval("document.querySelector('form[action=\"/settings/notifications\"]').dataset.e2e = 'old'; return true")
		tab.Click(`form[action="/settings/notifications"] [data-save]`)
		tab.WaitFor("document.querySelector('.ui-toast') && !document.querySelector('form[data-e2e]')")
		if state() == was {
			t.Fatal("the change was not stored")
		}
	}
	if state() != before || tab.Eval(others) != rest {
		t.Error("saving changed other switches")
	}

	phone := OpenIn(t, Demo(t), 375, 812, "dark")
	for _, s := range sections {
		phone.Go("/settings/" + s)
		phone.NoOverflow("/settings/" + s)
		phone.Axe("/settings/" + s + " on a phone")
		phone.FullShot("phone-" + s)
	}
}

// Bookmarks and mails of the earlier pages lead to where their content is now.
func TestOldAddresses(t *testing.T) {
	tab := OpenIn(t, Demo(t), 1440, 900, "light")
	want := map[string]string{
		"/preferences": "/autopilot", "/settings/search": "/autopilot", "/settings/automation": "/autopilot",
		"/settings/integrations": "/settings/connections", "/account": "/settings/account", "/searches": "/settings/notifications",
		"/documents": "/profile", "/answers": "/profile", "/texts": "/profile",
		"/tracker": "/applications", "/pipeline": "/applications",
		"/approvals": "/", "/needs-input": "/", "/inbox": "/", "/live": "/", "/activity": "/",
		"/setup/profile": "/setup/check", "/setup/search": "/setup/check", "/setup/matches": "/setup/start", "/setup/automation": "/setup/start",
	}
	paths, err := json.Marshal(want)
	must(t, err)
	tab.Go("/")
	var got map[string]string
	must(t, json.Unmarshal([]byte(tab.EvalAsync("const out = {}; for (const p of Object.keys("+string(paths)+")) { const r = await fetch(p); out[p] = r.status === 200 ? new URL(r.url).pathname : String(r.status); } return out")), &got))
	for p, w := range want {
		if got[p] != w {
			t.Errorf("%s leads to %s, want %s", p, got[p], w)
		}
	}

	// Earlier notifications name an application on Today; its own page opens.
	tab.Go("/applications")
	if app := tab.Text("return document.querySelector('.app-row')?.dataset.app || ''"); app != "" {
		tab.Go("/?app=" + app)
		tab.WaitFor("location.pathname === '/applications/" + app + "'")
	}
}
