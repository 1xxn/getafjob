//go:build e2e

package e2e

import (
	"testing"
	"time"
)

// A new user is led to the setup; the demo user sees what needs them and new jobs that fit, at both sizes, and a
// live event refreshes the list in place (ADR 0036).
func TestDashboard(t *testing.T) {
	fresh := Open(t, 1440, 900, "light")
	fresh.Go("/")
	fresh.El(`main .ui-empty a[href="/setup"]`)
	fresh.Shot("fresh")

	for _, v := range []struct {
		name          string
		width, height int
		scheme        string
	}{{"desktop-dark", 1440, 900, "dark"}, {"phone-light", 375, 812, "light"}} {
		t.Run(v.name, func(t *testing.T) {
			tab := OpenIn(t, Demo(t), v.width, v.height, v.scheme)
			tab.Go("/")
			tab.El("#start-list #start-needs")
			tab.El("#start-jobs-title")
			tab.NoOverflow("page")
			tab.Shot("demo")

			// A live event refreshes the list by morphing it: the page stays, the server's markup wins.
			tab.Eval("window.__e2e = 1; document.getElementById('start-list').dataset.e2e = 'old'; return true")
			tab.Eval("document.body.dispatchEvent(new CustomEvent('getafjob:app', {detail: {}})); return true")
			tab.WaitWithin(10*time.Second, "!document.getElementById('start-list').dataset.e2e")
			if tab.Eval("return window.__e2e") != "1" {
				t.Fatal("the live refresh reloaded the page")
			}
		})
	}
}
