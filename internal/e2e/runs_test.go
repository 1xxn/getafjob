//go:build e2e

package e2e

import (
	"os"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/go-rod/rod"
)

// freshJobs are fixture jobs of their own for the journeys that start a run ("<id> <page>", printed by admin demo
// -fresh, see test:e2e): each at a new company, so no company window or earlier application stands in the way.
var (
	freshMu   sync.Mutex
	freshJobs = strings.FieldsFunc(os.Getenv("GETAFJOB_E2E_JOBS"), func(r rune) bool { return r == ',' })
)

// freshJob takes the next fixture job whose posting is on the page.
func freshJob(t *testing.T, page string) string {
	t.Helper()
	freshMu.Lock()
	defer freshMu.Unlock()
	i := slices.IndexFunc(freshJobs, func(s string) bool { return strings.HasSuffix(s, " "+page) })
	if i < 0 {
		t.Fatalf("no fixture job left on %s: GETAFJOB_E2E_JOBS lists %q (admin demo -fresh, see test:e2e)", page, freshJobs)
	}
	id, _, _ := strings.Cut(freshJobs[i], " ")
	freshJobs = slices.Delete(freshJobs, i, i+1)
	return id
}

// applicationLink is the application a job page leads to once the job has one.
const applicationLink = `[data-job-id] .actions a[href^="/applications/"]`

// linkedApplication is the application the open job page leads to.
func linkedApplication(tab *Tab) string {
	tab.t.Helper()
	return strings.TrimPrefix(tab.Text("return document.querySelector(`"+applicationLink+"`).getAttribute('href')"), "/applications/")
}

// startRun presses "Apply now" on a fixture job and returns the application. What is still open at the end of the
// journey is given up, so it holds no browser and no place on Today.
func startRun(t *testing.T, tab *Tab, page string) string {
	t.Helper()
	tab.Go("/jobs/" + freshJob(t, page))
	for tab.Has(applicationLink) { // an earlier journey's autopilot was faster
		tab.Go("/jobs/" + freshJob(t, page))
	}
	tab.Click(`.actions [data-action="apply"]`)
	tab.WaitWithin(15*time.Second, "document.querySelector(`"+applicationLink+"`)")
	app := linkedApplication(tab)
	t.Cleanup(func() { giveUp(tab, app) })
	return app
}

func giveUp(tab *Tab, app string) {
	_, _ = tab.Page.Timeout(20 * time.Second).Evaluate(rod.Eval(`async id => {
		const page = await (await fetch('/applications/' + id)).text();
		const state = page.match(/id="app"[^>]*data-state="(\w+)"/)?.[1];
		if (state === 'running') await fetch('/applications/' + id + '/stop', {method: 'POST'});
		if (['queued', 'running', 'needs_input', 'parked'].includes(state)) await fetch('/applications/' + id + '/skip', {method: 'POST'});
	}`, app).ByPromise())
}

// waitSent opens an application and follows it, without a reload, until the company's page confirmed it.
func waitSent(t *testing.T, tab *Tab, app string, within time.Duration) {
	t.Helper()
	tab.Go("/applications/" + app)
	deadline := time.Now().Add(within)
	for {
		state := tab.Text("return document.getElementById('app')?.dataset.state")
		switch {
		case state == "confirmed":
			return
		case state == "parked" || state == "failed" || state == "submit_unknown" || time.Now().After(deadline):
			tab.FullShot("not-sent")
			t.Fatalf("application %s is %s, not confirmed: %s", app, state, tab.Text("return document.querySelector('.app-now')?.innerText"))
		}
		time.Sleep(300 * time.Millisecond)
	}
}

// setAutopilot stores mode, mandate and a limit of one application a day on the autopilot page; "suggest" is off.
func setAutopilot(tab *Tab, mode string, mandate bool) {
	tab.t.Helper()
	tab.Go("/autopilot")
	tab.Click(`.ui-choice:has(input[name="mode"][value="` + mode + `"])`) // anywhere on the card
	tab.Type(`input[name="daily_limit"]`, "1")
	if (tab.Eval(`return document.querySelector('input[name="mandate"]').checked`) == "true") != mandate {
		tab.Click(`input[name="mandate"]`)
	}
	saveAutopilot(tab)
	tab.WaitFor("document.querySelector('input[name=\"mode\"]:checked')?.value === '" + mode + "'")
}

// saveAutopilot presses Save and waits for the server's answer.
func saveAutopilot(tab *Tab) {
	tab.t.Helper()
	tab.Eval("document.querySelector('.ap-form').dataset.e2e = 'old'; return true")
	tab.Click(`.ap-form [data-save]`)
	tab.WaitWithin(15*time.Second, "!document.querySelector('.ap-form[data-e2e]') && document.querySelector('.ui-toast')")
}
