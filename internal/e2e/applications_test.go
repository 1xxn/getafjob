//go:build e2e

package e2e

import (
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/go-rod/rod/lib/input"
)

// A job whose site only lets people in: everything is ready to copy, the user says it is out, and from then on it is
// found by search, moves on when the company answers, in a second tab too, and keeps notes and the interview.
func TestApplications(t *testing.T) {
	tab := OpenIn(t, Demo(t), 1440, 900, "light")
	app := byHand(t, tab)
	title := tab.Text("return document.querySelector('main h1').innerText")
	tab.El(`.kit [data-copy]`)
	tab.Axe("by hand")
	tab.FullShot("by-hand")
	tab.Click(`[data-action="applied"]`)
	tab.WaitWithin(15*time.Second, "document.getElementById('app')?.dataset.key === 'submitted'")
	if got := tab.Text("return document.querySelector('main h1').innerText"); got == title {
		t.Errorf("the page still says %q", got)
	}
	company := tab.Text("return document.title.split(' · ')[0]")
	row := func(group string) string { return `[data-group="` + group + `"] .app-row[data-app="` + app + `"]` }

	tab.Go("/applications?group=waiting")
	tab.El(row("waiting"))
	tab.Go("/applications")
	tab.Axe("/applications")
	tab.FullShot("list")
	tab.Mark()
	tab.Type(`#apps-q`, company)
	tab.WaitFor("location.search.includes('q=') && !document.querySelector('.htmx-request') && document.querySelector('" + row("waiting") + "')")
	tab.Same("searching")

	// The company invites: the user reports it with the keyboard; the other tab follows without a reload.
	other := OpenIn(t, Demo(t), 375, 812, "dark")
	other.Go("/applications")
	other.NoOverflow("/applications")
	other.Axe("/applications on a phone")
	other.Mark()
	_, err := tab.Page.Activate() // a tab in the background takes no keys
	must(t, err)
	tab.Go("/applications/" + app)
	must(t, tab.El(`[popovertarget="app-moves"], [commandfor="app-moves"]`).Focus())
	must(t, tab.Page.Keyboard.Type(input.Enter))
	tab.WaitFor("document.querySelector('#app-moves button[value=\"interview\"]').checkVisibility()")
	tab.Click(`#app-moves button[value="interview"]`)
	tab.WaitFor("document.querySelector('.ui-toast') && document.getElementById('app')?.dataset.key === 'interview'")
	other.WaitWithin(15*time.Second, "document.querySelector('"+row("you")+"')")
	other.Same("the live refresh")
	other.Shot("phone")

	// The date of the interview, with a calendar entry; notes stay.
	tab.Eval("document.getElementById('interview-at').value = '2027-01-15T10:00'; return true")
	tab.Click(`form[action$="/interview"] button[type="submit"]`)
	tab.WaitFor("document.querySelector('[data-next] a[href$=\"/interview.ics\"]')")
	// The form takes local time in the instance's zone (Europe/Berlin on the stack): 10:00 in January is 09:00 UTC.
	if ics := tab.EvalAsync("return (await fetch('/applications/" + app + "/interview.ics')).text()"); !strings.Contains(ics, "DTSTART:20270115T090000Z") {
		t.Fatalf("calendar entry: %s", ics)
	}
	if !tab.Has(`details[open] > [data-notes-form]`) {
		tab.Click(`details:has([data-notes-form]) > summary`)
	}
	tab.Type(`#app-notes`, "Asked about the on-call rota.")
	tab.Click(`[data-notes-form] button[type="submit"]`)
	tab.WaitFor("document.querySelector('.ui-toast') && document.getElementById('app-notes').defaultValue === 'Asked about the on-call rota.'")
	tab.Axe("application")
	tab.FullShot("interview")
	tab.Go("/applications")
	tab.El(row("talk"))
	other.Go("/applications/" + app)
	other.NoOverflow("application")
	other.FullShot("detail")
}

// byHand opens the folder for the first untouched job that only people may apply to, and returns the application.
func byHand(t *testing.T, tab *Tab) string {
	t.Helper()
	for page := 1; page <= 20; page++ {
		tab.Go("/jobs?page=" + strconv.Itoa(page))
		// Such a row offers "do not apply" and nothing else.
		job := tab.Text(`return [...document.querySelectorAll('.job-list li:not(.job-left)')].find(r => r.querySelector('form') && !r.querySelector('button[name="now"]'))?.dataset.job ?? ''`)
		if job == "" {
			continue
		}
		tab.Go("/jobs/" + job)
		tab.Click(`[data-action="hand"]`)
		tab.WaitWithin(15*time.Second, "document.querySelector('#app .kit')")
		return tab.Text("return location.pathname.split('/').pop()")
	}
	t.Fatal("no job for people only among the demo jobs")
	return ""
}
