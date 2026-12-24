//go:build e2e

package e2e

import (
	"encoding/json"
	"testing"
	"time"
)

// Filter, open a job beside the list, go back and forward, save it and hide it, all without a reload.
func TestJobs(t *testing.T) {
	tab := OpenIn(t, Demo(t), 1440, 900, "light")
	tab.Go("/jobs")
	tab.El(".job-row")
	tab.Mark()

	tab.Type(`.jobs-search input[name="q"]`, "engineer")
	tab.WaitFor("location.search.includes('q=engineer') && !document.querySelector('.htmx-request')")
	tab.Click(`.jobs-filters a[href*="remote=1"]`)
	tab.WaitFor("location.search.includes('remote=1') && location.search.includes('q=engineer') && document.querySelector('.jobs-filters [aria-current]')")
	tab.Same("filtering")
	tab.Axe("/jobs filtered")
	tab.Shot("filtered")

	var ids []string
	must(t, json.Unmarshal([]byte(tab.Eval(`return [...document.querySelectorAll('.job-row[data-phase=""]')].map(r => r.dataset.job)`)), &ids))
	if len(ids) < 3 {
		t.Fatalf("too few untouched jobs in the list: %v", ids)
	}
	id := ids[2]
	open := `document.querySelector('#job-panel [data-job-id="` + id + `"]')`
	tab.Click(`.job-row[data-job="` + id + `"] .ui-row-title`)
	tab.WaitFor("location.search.includes('job=" + id + "') && " + open)
	tab.Same("opening a job")

	// Back and forward restore the page with a request of their own; wait until the network is quiet.
	for _, step := range []struct {
		move func() error
		want string
	}{{tab.Page.NavigateBack, "!location.search.includes('job=" + id + "')"}, {tab.Page.NavigateForward, "location.search.includes('job=" + id + "') && " + open}} {
		idle := tab.Page.WaitRequestIdle(500*time.Millisecond, nil, []string{"/events"}, nil)
		must(t, step.move())
		idle()
		tab.WaitFor(step.want)
	}

	tab.Click(`#job-panel [data-action="save"]`)
	tab.WaitFor("document.querySelector('.ui-toast') && " + open + " && !document.querySelector('#job-panel [data-action=\"save\"]')")
	tab.Go("/jobs?saved=1&job=" + id)
	tab.El(`.job-row[data-job="` + id + `"]`)
	tab.Click(`#job-panel [data-action="hide"]`)
	tab.WaitFor("document.querySelector('.ui-toast') && !document.querySelector('.job-row[data-job=\"" + id + "\"]')")
	tab.Go("/jobs?q=engineer&remote=1")
	if tab.Has(`.job-row[data-job="` + id + `"]`) {
		t.Error("the hidden job is still in the list")
	}
}

// "Apply now" starts at once: the application's page shows the live picture, and it can be given up.
func TestApplyNowAndWatch(t *testing.T) {
	tab := OpenIn(t, Demo(t), 1440, 900, "dark")
	app := startRun(t, tab, "posting.html")
	tab.Go("/applications/" + app)
	tab.WaitWithin(60*time.Second, "['running', 'needs_input'].includes(document.getElementById('app')?.dataset.state) && document.querySelector('[data-watch]')")
	tab.Click(`[data-watch] > summary`)
	tab.WaitWithin(30*time.Second, "['view', 'interactive', 'answers'].includes(document.querySelector('[data-watch] [data-live-view]')?.dataset.mode)")
	tab.WaitWithin(15*time.Second, "document.querySelector('[data-watch] canvas').getContext('2d').getImageData(20, 20, 1, 1).data[3] > 0")
	tab.Axe("live picture")
	tab.Shot("live")

	// The demo user gave no permission for consents, so the privacy notice comes back as a question.
	tab.Go("/")
	tab.WaitWithin(60*time.Second, "document.querySelector('.need-question input[value=\""+app+"\"]')")
	tab.Go("/applications/" + app)
	tab.Click(`.app-now form[action$="/skip"] button`)
	tab.WaitWithin(15*time.Second, "document.getElementById('app')?.dataset.state === 'skipped'")
	tab.Go("/")
	if tab.Has(`input[value="` + app + `"]`) {
		t.Error("Today still asks for the application that was given up")
	}
}

// On a phone there is no room for the panel: a job opens on its page and leads back to the list.
func TestJobsOnAPhone(t *testing.T) {
	tab := OpenIn(t, Demo(t), 375, 812, "dark")
	tab.Go("/jobs")
	tab.NoOverflow("/jobs")
	tab.Axe("/jobs on a phone")
	tab.Shot("list")
	tab.Click(".job-row .ui-row-title")
	tab.WaitFor(`/^\/jobs\/\d+$/.test(location.pathname) && document.querySelector('article[data-job-id] .actions')`)
	tab.NoOverflow("job")
	tab.Axe("job on a phone")
	tab.Shot("job")
	tab.Click(".ui-back")
	tab.WaitFor("location.pathname === '/jobs' && document.querySelector('.job-row')")
}
