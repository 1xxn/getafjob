//go:build e2e

package e2e

import (
	"encoding/json"
	"strings"
	"testing"
	"time"
)

// Search, filter, open a job and come back, say no to one and take it back, all without a reload.
func TestJobs(t *testing.T) {
	tab := OpenIn(t, Demo(t), 1440, 900, "light")
	tab.Go("/jobs")
	tab.El(".job-list li")
	tab.Mark()
	tab.Type(`#jobs-q`, "engineer")
	tab.WaitFor("location.search.includes('q=engineer') && !document.querySelector('.htmx-request')")
	tab.Click(`.job-filters .ui-chip[href*="workplace=remote"]`)
	tab.WaitFor("location.search.includes('workplace=remote') && location.search.includes('q=engineer') && !document.querySelector('.htmx-request')")
	tab.Axe("/jobs filtered")
	tab.Shot("filtered")

	var ids []string
	must(t, json.Unmarshal([]byte(tab.Eval(`return [...document.querySelectorAll('.job-list li')].filter(r => r.querySelector('.job-pick input')).map(r => r.dataset.job)`)), &ids))
	if len(ids) < 2 {
		t.Fatalf("too few untouched jobs in the list: %v", ids)
	}
	row := `.job-list li[data-job="` + ids[1] + `"]`
	tab.Click(row + ` a`)
	tab.WaitFor("location.pathname === '/jobs/" + ids[1] + "' && document.querySelector('[data-job-now]')")
	tab.Same("opening a job")
	tab.Axe("job")
	tab.FullShot("job")

	// Back restores the list with a request of its own; wait until the network is quiet.
	idle := tab.Page.WaitRequestIdle(500*time.Millisecond, nil, []string{"/events"}, nil)
	must(t, tab.Page.NavigateBack())
	idle()
	tab.WaitFor("location.pathname === '/jobs' && location.search.includes('q=engineer') && document.querySelector('" + row + "')")

	tab.Click(row + ` .job-pick input`)
	tab.Click(`.job-bar [value="leave"]`)
	tab.WaitFor(`!document.querySelector('` + row + `') && document.querySelector('#jobs .ui-alert button')`)
	tab.Click(`#jobs .ui-alert button`)
	tab.WaitFor(`document.querySelector('` + row + `')`)
}

// "Apply now" starts at once and the page of the application follows. What no profile knows is asked there in words,
// without a browser to steer, and giving the application up takes the question away.
func TestApplyNowAndWatch(t *testing.T) {
	tab := OpenIn(t, Demo(t), 1440, 900, "dark")
	app := startRun(t, tab, "question.html")
	onApp(tab, app, 60*time.Second, "document.querySelector('#app .question')")
	if h := tab.Text("return document.querySelector('h1').innerText"); !strings.Contains(h, "asks something only you know") {
		t.Errorf("a plain question is announced as %q", h)
	}
	tab.Axe("question")
	tab.Shot("question")
	tab.Click(`#app form[action$="/skip"] button`)
	tab.WaitWithin(15*time.Second, "document.getElementById('app')?.dataset.state === 'skipped'")
	tab.Go("/applications")
	if tab.Has(`[data-group="you"] [data-app="` + app + `"]`) {
		t.Error("the application that was given up still waits for the user")
	}
}

// All jobs, page by page and filtered in the panel, without a reload; back finds the page again.
func TestJobListPagesAndFilters(t *testing.T) {
	tab := OpenIn(t, Demo(t), 1280, 900, "light")
	quiet := "!document.querySelector('.htmx-request')"
	tab.Go("/jobs?show=all")
	tab.Mark()
	tab.Click(`.ui-pager a[rel="next"]`)
	tab.WaitFor("location.search.includes('page=2') && document.querySelector('.ui-page[aria-current]').textContent === '2' && " + quiet)
	tab.WaitFor("Math.abs(document.querySelector('#jobs').getBoundingClientRect().top) < 200") // at the top of the list
	tab.Click(`.ui-pager a[rel="next"]`)                                                       // below the list, so the page is scrolled down
	tab.WaitFor("location.search.includes('page=3') && scrollY < 400 && " + quiet)
	must(t, tab.Page.NavigateBack())
	tab.WaitFor("location.search.includes('page=2') && document.querySelector('.ui-page[aria-current]').textContent === '2' && scrollY > 400 && " + quiet)

	tab.Go("/jobs?show=all")
	tab.Mark()
	tab.Click(`#jobs-filter-open`)
	tab.WaitFor("document.querySelector('#jobs-panel').open && document.querySelector('#jobs-panel .ui-pick .ui-count')")
	tab.Axe("panel")
	tab.Shot("panel")
	before := tab.Text("return document.querySelector('#jobs-panel footer [type=submit]').innerText")
	tab.Click(`#jobs-panel .ui-pick:has([name="workplace"][value="remote"])`)
	tab.WaitFor("document.querySelector('#jobs-panel footer [type=submit]').innerText !== '" + before + "' && " + quiet)
	said := tab.Text("return document.querySelector('#jobs-panel footer [type=submit]').innerText.replace(/\\D/g, '')")
	tab.Click(`#jobs-panel footer [type="submit"]`)
	tab.WaitFor("location.search === '?show=all&workplace=remote' && !document.querySelector('#jobs-panel').open && " + quiet)
	if got := tab.Text("return document.querySelector('.job-views [aria-current] .ui-count').innerText.replace(/\\D/g, '')"); got != said {
		t.Errorf("the button promised %s jobs, the list has %s", said, got)
	}
	tab.Eval(`const s = document.querySelector('select[name=sort]'); s.value = 'company'; s.dispatchEvent(new Event('change', {bubbles: true})); return ''`)
	tab.WaitFor("location.search.includes('sort=company') && location.search.includes('workplace=remote') && location.search.includes('show=all') && " + quiet)
	tab.Same("filtering and sorting")
}

// The list and a job on a phone.
func TestJobsOnAPhone(t *testing.T) {
	tab := OpenIn(t, Demo(t), 375, 812, "dark")
	tab.Go("/jobs")
	tab.NoOverflow("/jobs")
	tab.Axe("/jobs on a phone")
	tab.Click("#jobs-filter-open")
	tab.WaitFor("document.querySelector('#jobs-panel').open && document.querySelector('#jobs-panel .ui-pick .ui-count')")
	tab.NoOverflow("panel")
	tab.Shot("panel")
	tab.Click("#jobs-panel header button")
	tab.Shot("list")
	tab.Click(".job-list li a")
	tab.WaitFor(`/^\/jobs\/\d+$/.test(location.pathname) && document.querySelector('[data-job-now]')`)
	tab.NoOverflow("job")
	tab.Axe("job on a phone")
	tab.Shot("job")
	tab.Click(".say-back")
	tab.WaitFor("location.pathname === '/jobs' && document.querySelector('.job-list li')")
}
