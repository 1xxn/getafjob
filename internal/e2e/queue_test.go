//go:build e2e

package e2e

import (
	"testing"
	"time"

	"github.com/go-rod/rod/lib/input"
)

// setRunnerChoice saves the execution environment on the automation settings and waits for the saved page.
func setRunnerChoice(t *testing.T, tab *Tab, v string) {
	t.Helper()
	tab.Go("/settings/automation")
	tab.Eval("const s = document.getElementById('f-runner_choice'); s.value = '" + v + "'; s.dispatchEvent(new Event('input', {bubbles: true})); s.form.dataset.e2e = 'old'; return true")
	tab.Click(`.set-form button[data-save]`)
	tab.WaitWithin(10*time.Second, "location.search.includes('saved=1') && !document.querySelector('.set-form[data-e2e]') && document.getElementById('f-runner_choice')?.value === '"+v+"'")
}

// Planned applications wait in the first column of the board: they move up, pause and resume with the keyboard,
// and leave the plan with "Don't apply"; a change in one tab reaches another without a reload (ADR 0036).
func TestQueuePanel(t *testing.T) {
	tab := OpenIn(t, Demo(t), 1440, 900, "light")
	// No home runner is connected: the runs stay planned for as long as the journey needs them.
	setRunnerChoice(t, tab, "home_runner")
	t.Cleanup(func() { setRunnerChoice(t, tab, "server") })
	first := startRun(t, tab)
	second := startRun(t, tab)
	item := func(id string) string { return `[data-phase="planned"][data-id="` + id + `"]` }
	order := `[...document.querySelectorAll('[data-phase="planned"]')].map(li => li.dataset.id).filter(id => id === '` + first + `' || id === '` + second + `').join(',')`

	tab.Go("/applications")
	tab.WaitWithin(15*time.Second, "document.querySelector('"+item(second)+"')")
	if tab.Eval("return !!document.querySelector('#col-in_progress [data-id=\""+first+"\"]')") == "true" {
		t.Error("a planned application shows in progress as well")
	}
	tab.Axe("/applications board")
	tab.Shot("planned")
	tab.Eval("window.__e2e = 1; return true")

	other := OpenIn(t, Demo(t), 375, 812, "dark")
	other.Go("/applications")
	other.El(item(second))
	other.NoOverflow("board on a phone")
	other.Eval("window.__e2e = 1; return true")

	// Move the second one up: the order changes here and in the other tab.
	tab.Click(item(second) + ` [data-plan-action="up"]`)
	want := second + "," + first
	tab.WaitFor(order + " === '" + want + "'")
	other.WaitWithin(15*time.Second, order+" === '"+want+"'")

	// Pause with the keyboard; the other tab shows it.
	must(t, tab.El(item(second)+` [data-plan-action="pause"]`).Focus())
	must(t, tab.Page.Keyboard.Type(input.Enter))
	tab.WaitFor("document.querySelector('" + item(second) + "')?.hasAttribute('data-paused')")
	other.WaitWithin(15*time.Second, "document.querySelector('"+item(second)+"')?.hasAttribute('data-paused')")
	tab.Click(item(second) + ` [data-plan-action="resume"]`)
	tab.WaitFor("!document.querySelector('" + item(second) + "')?.hasAttribute('data-paused')")

	// "Don't apply" takes it out of the plan.
	tab.Click(item(first) + ` [data-plan-action="skip"]`)
	tab.WaitFor("!document.querySelector('" + item(first) + "')")
	other.WaitWithin(15*time.Second, "!document.querySelector('"+item(first)+"')")

	for _, p := range []*Tab{tab, other} {
		if p.Eval("return window.__e2e") != "1" {
			t.Fatal("a plan change reloaded the page")
		}
	}
}
