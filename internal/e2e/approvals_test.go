//go:build e2e

package e2e

import (
	"testing"
	"time"
)

// ensureApproval makes sure an application waits for approval: if none does, it runs one on the fixture site and
// answers its questions until it asks.
func ensureApproval(t *testing.T, tab *Tab) {
	t.Helper()
	tab.Go("/")
	if tab.Eval("return !!document.querySelector(`"+reviewItem+"`)") == "true" {
		return
	}
	app := startRun(t, tab)
	deadline := time.Now().Add(90 * time.Second)
	for time.Now().Before(deadline) {
		tab.Go("/")
		if tab.Eval("return !!document.querySelector(`"+reviewItem+"`)") == "true" {
			return
		}
		tab.Go("/?app=" + app)
		if tab.Eval("return document.querySelectorAll('.ni-panel .ni-question').length > 0") == "true" {
			tab.Eval(fillQuestions)
			tab.Click(`.ni-questions button[type="submit"]`)
			tab.WaitWithin(15*time.Second, "document.querySelector('[data-answered]')")
		}
		time.Sleep(2 * time.Second)
	}
	tab.Shot("no-approval")
	t.Fatal("the fixture run did not ask for approval")
}

// reviewItem is an application on Start that waits for review and send.
const reviewItem = `[data-need][data-kind="review"]`

// An application waiting for review opens beside the list on Start with the source of every value; sending it
// takes it off the list (ADR 0036).
func TestApprovals(t *testing.T) {
	tab := OpenIn(t, Demo(t), 1440, 900, "light")
	ensureApproval(t, tab)
	tab.Go("/")
	tab.Shot("list")
	before := tab.Eval("return document.querySelectorAll(`" + reviewItem + "`).length")

	tab.Click(reviewItem + " a")
	tab.WaitFor("location.search.startsWith('?app=') && document.querySelector('[data-review]')")
	tab.Shot("review")
	// A value is changed where it comes from, right in the review (#624); the same value again keeps the run.
	if tab.Eval("return !!document.querySelector('.jd-field-box input[name=value]')") == "true" {
		tab.Eval("const d = document.querySelector('.jd-field-box:has(input[name=value])'); d.open = true; d.querySelector('button[type=submit]').click()")
		tab.WaitWithin(15*time.Second, "document.querySelector('[data-review] [data-saved]')")
		tab.Shot("review-saved")
	}
	tab.Click(`[data-action="review-approve"]`)
	tab.WaitWithin(15*time.Second, "document.querySelector('.ui-toast')")
	tab.WaitWithin(30*time.Second, "document.querySelectorAll(`"+reviewItem+"`).length < "+before)
	tab.Shot("sent")

	phone := OpenIn(t, Demo(t), 375, 812, "dark")
	phone.Go("/")
	phone.El("main h1")
	phone.NoOverflow("page")
}
