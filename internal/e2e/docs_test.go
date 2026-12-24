//go:build e2e

package e2e

import (
	"encoding/json"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/1xxn/getafjob/internal/demo"
)

// onlyDemo fails when an entry of the list names no invented company: a development stack also crawls real
// sources, and the README shows demo data only.
func onlyDemo(t *testing.T, tab *Tab, selector string) {
	t.Helper()
	var texts []string
	if err := json.Unmarshal([]byte(tab.Eval(`return [...document.querySelectorAll('`+selector+`')].map(e => e.innerText)`)), &texts); err != nil {
		t.Fatal(err)
	}
	for _, text := range texts {
		ok := false
		for _, c := range demo.Companies() {
			ok = ok || strings.Contains(text, c)
		}
		if !ok {
			t.Errorf("%s: an entry names no demo company: %q", selector, text)
		}
	}
}

// TestDocsScreenshots takes the README screenshots from the demo user's data in English (go tool task
// docs:screenshots copies them to docs/images). Only pages that show demo data alone are taken. Ordinary runs skip
// it.
func TestDocsScreenshots(t *testing.T) {
	if os.Getenv("GETAFJOB_E2E_DOCS") == "" {
		t.Skip("GETAFJOB_E2E_DOCS not set: run go tool task docs:screenshots")
	}
	tab := OpenIn(t, Demo(t), 1280, 800, "light")
	tab.Go("/")
	before := tab.Text("return document.documentElement.lang")
	t.Cleanup(func() {
		setAutopilot(tab, "suggest", false)
		setLanguage(tab, before)
	})
	setLanguage(tab, "en")

	tab.Go(demoList)
	tab.El(".job-row")
	onlyDemo(t, tab, ".job-row")
	tab.Shot("job-list")
	tab.Go("/jobs/" + tab.Text("return document.querySelector('.job-row').dataset.job"))
	tab.El("#job-fit")
	tab.Shot("job-detail")
	tab.Go("/autopilot")
	tab.El(".ap-form")
	tab.Shot("settings")

	// A form asks for the privacy consent the demo user gave no permission for; then one that waits to be checked.
	startListed(t, tab)
	tab.Go("/")
	tab.WaitWithin(90*time.Second, "document.querySelector('[data-need=\"questions\"]')")
	onlyDemo(t, tab, "[data-need]")
	tab.Shot("needs-input")
	setAutopilot(tab, "approve", true)
	startListed(t, tab)
	tab.Go("/")
	tab.WaitWithin(120*time.Second, "document.querySelector('[data-need=\"review\"]')")
	tab.Click(`[data-need="review"] .need-look > summary`)
	tab.WaitFor("document.querySelector('[data-need=\"review\"] .sent-fields')")
	onlyDemo(t, tab, "[data-need]")
	tab.Shot("approvals")
}

// demoList leaves out the fixture jobs of the journeys, which are no engineers.
const demoList = "/jobs?q=engineer"

// startListed applies to the first listed demo job that takes an application: two at one company are the limit.
func startListed(t *testing.T, tab *Tab) {
	t.Helper()
	tab.Go(demoList)
	var ids []string
	must(t, json.Unmarshal([]byte(tab.Eval(`return [...document.querySelectorAll('.job-row[data-mode="form"][data-phase=""]')].map(r => r.dataset.job)`)), &ids))
	for _, id := range ids {
		tab.Go("/jobs/" + id)
		tab.Click(`.actions [data-action="apply"]`)
		tab.WaitWithin(15*time.Second, "document.querySelector('.ui-toast')")
		if tab.Has(applicationLink) {
			app := linkedApplication(tab)
			t.Cleanup(func() { giveUp(tab, app) })
			return
		}
	}
	t.Fatal("no listed demo job takes an application; reset the dev database")
}
