//go:build e2e

package e2e

import (
	"encoding/json"
	"testing"
)

// One page per topic; saving one switch leaves the others alone, and leaving with a change asks first.
func TestSettings(t *testing.T) {
	tab := OpenIn(t, Demo(t), 1440, 900, "light")
	tab.Go("/settings")
	tab.Axe("/settings")
	tab.FullShot("settings")
	tab.Click(`.topics a[href="/settings/notify"]`)
	tab.WaitFor("location.pathname === '/settings/notify'")

	box := `input[name="mail_summary"]`
	state := func() string { return tab.Eval("return document.querySelector('" + box + "').checked") }
	others := `return [...document.querySelectorAll('main input[type="checkbox"]:not([name="mail_summary"])')].map(i => i.name + i.checked).join()`
	before, rest := state(), tab.Eval(others)
	for range 2 { // turned over and back
		was := state()
		tab.Click(box)
		save(tab, "/settings/notifications")
		if state() == was {
			t.Fatal("the change was not stored")
		}
	}
	if state() != before || tab.Eval(others) != rest {
		t.Error("saving changed other switches")
	}

	tab.Click(box)
	tab.Click(`.nav a[href="/me"]`)
	tab.WaitFor("document.getElementById('confirm-dialog').open")
	tab.Click(`#confirm-dialog .ui-btn-secondary`)
	tab.WaitFor("!document.getElementById('confirm-dialog').open")
	if got := tab.Text("return location.pathname"); got != "/settings/notify" {
		t.Fatalf("left for %s with unsaved changes without asking", got)
	}
	tab.Eval("for (const f of document.querySelectorAll('form[data-dirty]')) delete f.dataset.dirty; return ''") // or the browser asks at the end

	phone := OpenIn(t, Demo(t), 375, 812, "dark")
	phone.Go("/settings/notify")
	phone.NoOverflow("/settings/notify")
	phone.Axe("/settings/notify on a phone")
	phone.FullShot("phone")
}

// Bookmarks and mails of the earlier pages lead to where their content is now.
func TestOldAddresses(t *testing.T) {
	tab := OpenIn(t, Demo(t), 1440, 900, "light")
	want := map[string]string{
		"/preferences": "/me", "/autopilot": "/settings/apply", "/searches": "/settings/notify", "/account": "/settings/sign-in", "/settings/notifications": "/settings/notify",
		"/profile": "/me", "/documents": "/me", "/answers": "/me", "/texts": "/me", "/tracker": "/applications", "/pipeline": "/applications",
		"/approvals": "/", "/needs-input": "/", "/inbox": "/", "/live": "/", "/activity": "/",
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

	// Earlier notifications name an application; its own page opens.
	tab.Go("/applications")
	if app := tab.Text("return document.querySelector('.app-row[data-app]:not([data-app=\"\"])')?.dataset.app || ''"); app != "" {
		tab.Go("/needs-input?app=" + app)
		tab.WaitFor("location.pathname === '/applications/" + app + "'")
	}
}
