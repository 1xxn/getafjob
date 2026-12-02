//go:build e2e

package e2e

import (
	"os"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/go-rod/rod"
	"github.com/go-rod/rod/lib/input"
)

// WaitWithin polls a JavaScript condition for up to d.
func (tab *Tab) WaitWithin(d time.Duration, cond string) {
	tab.t.Helper()
	deadline := time.Now().Add(d)
	for time.Now().Before(deadline) {
		if tab.Eval("return Boolean("+cond+")") == "true" {
			return
		}
		time.Sleep(200 * time.Millisecond)
	}
	tab.Shot("timeout")
	tab.t.Fatalf("timed out after %s waiting for %s", d, cond)
}

// freshJobs are fixture jobs of their own for the journeys that start a run (admin demo -fresh, see test:e2e):
// each at a new company, so neither the company window nor another journey's application stands in the way.
var (
	freshMu   sync.Mutex
	freshJobs = strings.FieldsFunc(os.Getenv("GETAFJOB_E2E_JOBS"), func(r rune) bool { return r == ',' })
)

// startRun applies to a fixture job of its own through the job page and its preview drawer and returns the
// application id. The run is parked when the test ends, so it does not hold a browser slot for the next journey.
func startRun(t *testing.T, tab *Tab) string {
	t.Helper()
	freshMu.Lock()
	if len(freshJobs) == 0 {
		freshMu.Unlock()
		t.Fatal("no fixture job left: GETAFJOB_E2E_JOBS lists too few (admin demo -fresh, see test:e2e)")
	}
	id := freshJobs[0]
	freshJobs = freshJobs[1:]
	freshMu.Unlock()

	tab.Go("/jobs/" + id)
	tab.Click(`.jd-actions [data-action="apply"]`)
	tab.WaitFor("document.getElementById('dlg-apply').open && document.querySelector('#apply-body [data-action=\"apply-confirm\"]')")
	if tab.Eval(`return document.querySelector('#apply-body [data-action="apply-confirm"]').disabled`) == "true" {
		tab.Shot("apply-blocked")
		t.Fatalf("a guard stops the application to fixture job %s", id)
	}
	tab.Click(`#apply-body [data-action="apply-confirm"]`)
	tab.WaitWithin(15*time.Second, "location.pathname.startsWith('/applications/') && location.search === '?tab=live'")
	app := strings.TrimPrefix(strings.Trim(tab.Eval("return location.pathname"), `"`), "/applications/")
	t.Cleanup(func() {
		// Parking an application that is already done is refused; that is fine here.
		_, _ = tab.Page.Timeout(10 * time.Second).Evaluate(rod.Eval(
			`id => fetch('/applications/' + id + '/park', {method: 'POST'}).then(r => r.status)`, app).ByPromise())
	})
	return app
}

// A run started on the fixture site shows on Start, opens its live picture beside the list without a reload, plays
// in the dock across navigation and can be paused from its application page.
func TestLiveCenter(t *testing.T) {
	tab := OpenIn(t, Demo(t), 1440, 900, "light")
	app := startRun(t, tab)
	live := `['view', 'interactive', 'answers'].includes(document.querySelector('%s')?.dataset.mode)`

	tab.Go("/")
	item := `#start-list [data-id="` + app + `"]`
	tab.WaitWithin(60*time.Second, "document.querySelector('"+item+"')")
	tab.Shot("start")
	tab.Eval("window.__e2e = 1; return true")

	tab.Click(item + " a")
	tab.WaitFor("location.search === '?app=" + app + "'")
	tab.WaitWithin(30*time.Second, strings.Replace(live, "%s", ".ni-live [data-live-view]", 1))
	if tab.Eval("return window.__e2e") != "1" {
		t.Fatal("opening the run reloaded the page")
	}
	tab.Shot("focus")

	// Start shows the run itself: no floating dock on top of it.
	if tab.Eval("return getComputedStyle(document.getElementById('live-dock')).display") != `"none"` {
		t.Fatal("the dock floats over the open run")
	}

	// Dock: open, pick the run, keep the same live view across a page change.
	tab.Click(`.shell-side a[href="/jobs"]`)
	tab.WaitFor("location.pathname === '/jobs'")
	tab.Click("[data-dock-toggle]")
	tab.WaitFor(`document.querySelector('[data-dock-run="` + app + `"]')`)
	tab.Click(`[data-dock-run="` + app + `"]`)
	// Whether the picture is live right now depends on the run (its browser closes between steps); the dock must
	// connect, and keep the same view and connection state across a page change.
	tab.WaitWithin(30*time.Second, "(document.querySelector('.dock-screen [data-live-view]')?.dataset.mode || 'connecting') !== 'connecting'")
	tab.Eval("document.querySelector('.dock-screen [data-live-view]').dataset.e2e = 'kept'; return true")
	before := tab.Eval("return document.querySelector('.dock-screen [data-live-view]').dataset.mode")
	tab.Click(`.shell-side a[href="/"]`)
	tab.WaitFor("location.pathname === '/'")
	if tab.Eval("return document.querySelector('.dock-screen [data-live-view]')?.dataset.e2e") != `"kept"` {
		t.Fatal("the dock's live view did not survive navigation")
	}
	if after := tab.Eval("return document.querySelector('.dock-screen [data-live-view]').dataset.mode"); after == `"connecting"` {
		t.Fatalf("the dock reconnected after navigation (mode %s before)", before)
	}
	tab.Shot("dock")

	// Layout: large and on the left, with the keyboard; it is saved for the user and comes back after a reload.
	must(t, tab.El(`[data-dock-size-set="lg"]`).Focus())
	must(t, tab.Page.Keyboard.Type(input.Enter))
	must(t, tab.El(`[data-dock-side-toggle]`).Focus())
	must(t, tab.Page.Keyboard.Type(input.Enter))
	tab.WaitFor("document.getElementById('live-dock').dataset.dockSide === 'left' && document.getElementById('live-dock').dataset.dockSize === 'lg'")
	// A timing entry appears once a save has finished.
	tab.WaitFor("performance.getEntriesByName(location.origin + '/live/dock/layout').length >= 2")
	tab.Go("/applications")
	tab.WaitFor("document.getElementById('live-dock').dataset.dockSide === 'left' && document.getElementById('live-dock').dataset.dockSize === 'lg' && " +
		"document.querySelector('[data-dock-size-set=\"lg\"]')?.getAttribute('aria-pressed') === 'true'")
	tab.Shot("dock-left")
	// Back to the default for the other journeys.
	tab.Eval("document.querySelector('[data-dock-size-set=\"md\"]').click(); document.querySelector('[data-dock-side-toggle]').click(); return true")
	tab.WaitFor("document.getElementById('live-dock').dataset.dockSide === 'right' && " +
		"performance.getEntriesByName(location.origin + '/live/dock/layout').length >= 2")
	if tab.Eval("return document.querySelector('[data-dock-toggle]').getAttribute('aria-expanded')") == `"true"` {
		tab.Click("[data-dock-toggle]")
	}

	// Pause the run from its application page; the confirm dialog guards it.
	tab.Go("/applications/" + app)
	if tab.Eval(`return !!document.querySelector('#app-head [data-action="apps.action.park"]')`) == "true" {
		tab.Click(`#app-head [data-action="apps.action.park"]`)
		if tab.Eval("return document.getElementById('confirm-dialog').open") == "true" {
			tab.Click("[data-confirm-ok]")
		}
		tab.WaitWithin(30*time.Second, "!['running', 'needs_input', 'queued'].includes(document.getElementById('app-head')?.dataset.state)")
	}
}
