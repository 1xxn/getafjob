//go:build e2e

package e2e

import (
	"testing"
)

// A new user starts at the CV without the navigation, can go on without one and comes back to the matches with
// their checklist; the demo user resumes at the matches, sees ranked jobs and reaches the job list, where the
// navigation is back. Both sizes, no horizontal scroll (#641).
func TestSetup(t *testing.T) {
	fresh := Open(t, 1440, 900, "light")
	fresh.Go("/setup/cv")
	fresh.El(`.shell-top-focus [data-setup-later]`)
	fresh.WaitFor("!document.querySelector('.shell-side, .shell-bottom')")
	fresh.Click(`[data-setup-skip]`)
	fresh.WaitFor("location.pathname === '/setup/search'")
	fresh.El(`.wiz[data-setup-step="search"] [data-setup-next]`)
	fresh.Click(`.wiz-actions a[href="/setup/matches"]`)
	fresh.WaitFor("location.pathname === '/setup/matches'")
	fresh.El(`#setup-matches`)
	for _, step := range []string{"cv", "profile", "search"} {
		fresh.El(`[data-setup-check="` + step + `"] a[href="/setup/` + step + `"]`)
	}
	fresh.El(`[data-setup-after] a[href="/settings/automation"]`)
	fresh.Shot("fresh-matches")

	for _, v := range []struct {
		name          string
		width, height int
		scheme        string
	}{{"desktop-dark", 1440, 900, "dark"}, {"phone-light", 375, 812, "light"}} {
		t.Run(v.name, func(t *testing.T) {
			tab := OpenIn(t, Demo(t), v.width, v.height, v.scheme)
			tab.Go("/setup/profile")
			tab.El(`.wiz[data-setup-step="profile"] [data-setup-next]`)
			tab.NoOverflow("profile")
			tab.Go("/setup")
			tab.WaitFor("location.pathname === '/setup/matches'")
			tab.El(`#setup-matches [data-setup-match]`)
			tab.El(`[data-setup-check="search"][data-done="true"]`)
			tab.NoOverflow("matches")
			tab.Shot("matches")
			tab.Click(`[data-setup-jobs]`)
			tab.WaitFor("location.pathname === '/jobs' && !!document.querySelector('.shell-side .shell-nav')")
		})
	}
}
