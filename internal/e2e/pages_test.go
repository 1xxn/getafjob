//go:build e2e

package e2e

import (
	"slices"
	"testing"
)

var pages = []string{"/", "/jobs", "/applications", "/me", "/report", "/results", "/history", "/round", "/help", "/help/all", "/help/why-stopped", "/help/write", "/settings", "/settings/apply", "/settings/notify", "/settings/mail", "/settings/sign-in", "/settings/look", "/settings/data", "/settings/advanced", "/setup/cv", "/setup/found", "/setup/look", "/setup/pay",
	"/setup/start", "/setup/permit", "/setup/skills", "/setup/papers", "/setup/apply"}

// Every page renders for someone new with a heading, without console errors, horizontal scrolling or WCAG A/AA
// violations found by axe, in light and dark.
func TestPagesRender(t *testing.T) {
	t.Parallel()
	for _, v := range sizes {
		t.Run(v.name, func(t *testing.T) {
			t.Parallel()
			tab := Open(t, v.width, v.height, v.scheme)
			for _, p := range pages {
				tab.Go(p)
				tab.El("main h1")
				tab.NoOverflow(p)
				tab.Axe(p)
				tab.Shot(p)
			}
		})
	}
}

// demoPages are the pages with the data of the demo user, one job and one application included.
func demoPages(tab *Tab) []string {
	paths := slices.Clone(pages)
	tab.Go("/jobs")
	if job := tab.Text("return document.querySelector('.job-list li')?.dataset.job || ''"); job != "" {
		paths = append(paths, "/jobs/"+job)
	}
	tab.Go("/applications")
	if app := tab.Text(`return document.querySelector('.app-row[data-app]:not([data-app=""])')?.dataset.app || ''`); app != "" {
		paths = append(paths, "/applications/"+app)
	}
	return paths
}

// The pages with data fit a tablet and pass axe there, light and dark.
func TestPagesOnATablet(t *testing.T) {
	for _, scheme := range []string{"light", "dark"} {
		t.Run(scheme, func(t *testing.T) {
			tab := OpenIn(t, Demo(t), 768, 1024, scheme)
			for _, p := range demoPages(tab) {
				tab.Go(p)
				tab.El("main h1")
				tab.NoOverflow(p)
				tab.Axe(p)
			}
		})
	}
}

// Every page with data in full length, on a desktop in light and dark and on a phone: the e2e-screenshots artifact
// shows them side by side for review (#642).
func TestTour(t *testing.T) {
	t.Parallel()
	for _, v := range []struct {
		name          string
		width, height int
		scheme        string
	}{{"desktop-light", 1440, 900, "light"}, {"desktop-dark", 1440, 900, "dark"}, {"phone-light", 390, 844, "light"}} {
		t.Run(v.name, func(t *testing.T) {
			t.Parallel()
			tab := OpenIn(t, Demo(t), v.width, v.height, v.scheme)
			for _, p := range demoPages(tab) {
				tab.Go(p)
				tab.El("main h1")
				tab.NoOverflow(p)
				tab.FullShot(p)
			}
		})
	}
}
