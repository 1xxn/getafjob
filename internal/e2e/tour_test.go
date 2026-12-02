//go:build e2e

package e2e

import (
	"slices"
	"strings"
	"testing"
)

// Every page with the demo user's data, full length, on a desktop in light and dark and on a phone, plus the
// sign-in page: the e2e-screenshots artifact shows them side by side for review (#642). Each page has its heading
// and no horizontal scroll, and console errors fail the journey as everywhere.
func TestTour(t *testing.T) {
	t.Parallel()
	for _, v := range []struct {
		name          string
		width, height int
		scheme        string
	}{{"desktop-light", 1440, 900, "light"}, {"desktop-dark", 1440, 900, "dark"}, {"phone-light", 390, 844, "light"}} {
		t.Run(v.name, func(t *testing.T) {
			t.Parallel()
			out, err := shared.Incognito()
			must(t, err)
			pub := OpenIn(t, out, v.width, v.height, v.scheme)
			pub.Go("/login")
			pub.El("main h1")
			pub.FullShot("/login")

			tab := OpenIn(t, Demo(t), v.width, v.height, v.scheme)
			paths := append(slices.Clone(pages), "/setup/cv", "/setup/search", "/searches", "/jobs?decision=saved")
			tab.Go("/jobs?source=demo")
			if job := strings.Trim(tab.Eval("return document.querySelector('.job-row')?.dataset.id || ''"), `"`); job != "" {
				paths = append(paths, "/jobs/"+job)
			}
			tab.Go("/applications")
			if app := strings.Trim(tab.Eval("return document.querySelector('[data-card]')?.dataset.id || ''"), `"`); app != "" {
				paths = append(paths, "/applications/"+app, "/?app="+app)
			}
			for _, p := range paths {
				tab.Go(p)
				tab.El("body.shell main h1")
				tab.NoOverflow(p)
				tab.FullShot(p)
			}
		})
	}
}
