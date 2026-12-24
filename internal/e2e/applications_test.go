//go:build e2e

package e2e

import (
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/go-rod/rod/lib/input"
)

// A job the user applied to by hand joins the list, is found by phase and search, moves on when the company answers, in
// a second tab too, and keeps notes and the interview as a calendar entry.
func TestApplications(t *testing.T) {
	tab := OpenIn(t, Demo(t), 1440, 900, "light")
	job := ""
	for page := 1; job == "" && page <= 20; page++ {
		tab.Go("/jobs?page=" + strconv.Itoa(page))
		job = tab.Text(`return document.querySelector('.job-row[data-mode="portal"][data-phase=""]')?.dataset.job || ''`)
	}
	if job == "" {
		t.Fatal("no job on a job board among the demo jobs")
	}
	tab.Go("/jobs/" + job)
	title := tab.Text("return document.querySelector('main h1').innerText")
	if tab.Has(`.actions [data-action="apply"]`) {
		t.Error("a job on a job board offers to apply on its own")
	}
	tab.Click(`.actions [data-action="applied"]`)
	tab.WaitWithin(15*time.Second, "document.querySelector(`"+applicationLink+"`)")
	app := linkedApplication(tab)
	row := func(phase string) string { return `.app-row[data-app="` + app + `"][data-phase="` + phase + `"]` }

	tab.Go("/applications")
	tab.Axe("/applications")
	tab.Shot("list")
	tab.Click(`#apps .ui-tab[href*="phase=sent"]`)
	tab.WaitFor("location.search.includes('phase=sent') && document.querySelector('" + row("sent") + "') && !document.querySelector('.app-row:not([data-phase=\"sent\"])')")
	tab.Go("/applications")
	tab.Mark()
	tab.Type(`main input[name="q"]`, title)
	tab.WaitFor("location.search.includes('q=') && !document.querySelector('.htmx-request') && document.querySelector('" + row("sent") + "')")
	tab.Same("searching")

	// The company invites: report it from the row with the keyboard; the other tab follows without a reload.
	other := OpenIn(t, Demo(t), 375, 812, "dark")
	other.Go("/applications?phase=interview")
	other.NoOverflow("/applications")
	other.Axe("/applications on a phone")
	other.Mark()
	must(t, tab.El(row("sent")+` .ui-menu > button`).Focus())
	must(t, tab.Page.Keyboard.Type(input.Enter))
	tab.WaitFor("document.querySelector('" + row("sent") + " button[value=\"interview\"]').checkVisibility()")
	tab.Click(row("sent") + ` button[value="interview"]`)
	tab.WaitFor("document.querySelector('.ui-toast') && document.querySelector('" + row("interview") + "')")
	other.WaitWithin(15*time.Second, "document.querySelector('"+row("interview")+"')")
	other.Same("the live refresh")
	other.Shot("phone")

	tab.Go("/applications/" + app)
	must(t, tab.El(`#app-notes`).Input("Asked about the on-call rota."))
	tab.Eval("document.getElementById('app-interview').value = '2027-01-15T10:00'; return true")
	tab.Click(`[data-notes-form] button[type="submit"]`)
	tab.WaitFor("document.querySelector('.app-now a[href$=\"/interview.ics\"]')")
	// The form takes local time in the instance's zone (Europe/Berlin on the stack): 10:00 in January is 09:00 UTC.
	if ics := tab.EvalAsync("return (await fetch('/applications/" + app + "/interview.ics')).text()"); !strings.Contains(ics, "DTSTART:20270115T090000Z") {
		t.Fatalf("calendar entry: %s", ics)
	}
	if got := tab.Text("return document.getElementById('app-notes').value"); got != "Asked about the on-call rota." {
		t.Errorf("notes = %q", got)
	}
	tab.Click(`.app-history > summary`)
	tab.Axe("application")
	tab.FullShot("interview")
	other.Go("/applications/" + app)
	other.NoOverflow("application")
	other.FullShot("detail")
}
