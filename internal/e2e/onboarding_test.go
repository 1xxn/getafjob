//go:build e2e

package e2e

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/go-rod/rod/lib/input"

	"github.com/1xxn/getafjob/internal/demo"
)

// From the invitation to the first application nobody touched: the CV fills the profile, one look at what is missing,
// start. The autopilot then picks the job with the wanted title (admin demo -fresh adds one), accepts the privacy notice under the mandate,
// sends the form, and the application shows what was sent, from where, with pictures as proof.
func TestOnboarding(t *testing.T) {
	tab := Open(t, 1440, 900, "light")
	tab.Go("/")
	tab.Click(`[data-autopilot="setup"] a[href="/setup"]`)
	tab.WaitFor("document.querySelector('.setup[data-setup-step=\"cv\"]')")
	tab.El(`[data-setup-later]`)
	if tab.Has(`.shell-side`) {
		t.Error("the onboarding shows the navigation")
	}
	tab.Axe("cv step")
	tab.Shot("1-cv")

	// Choosing the file is enough, the form sends itself.
	cv := filepath.Join(t.TempDir(), "Max_Mustermann_CV.pdf")
	must(t, os.WriteFile(cv, demo.CV(demo.People()[0]), 0o600))
	must(t, tab.El(`#f-file`).SetFiles([]string{cv}))
	tab.WaitWithin(30*time.Second, "document.querySelector('.setup[data-setup-step=\"check\"]')")
	if got := tab.Text(`return document.getElementById('f-last_name').value`); got != "Mustermann" {
		t.Errorf("last name from the CV: %q", got)
	}

	// Look for one title only, and answer the visa question.
	for _, group := range []string{"titles", "places"} {
		if tab.Has(`[data-known="` + group + `"]:not([open])`) {
			tab.Click(`[data-known="` + group + `"] summary`)
		}
	}
	tab.Eval(`document.querySelectorAll('[data-tags-box="titles"] .ui-tag-remove').forEach(b => b.click()); return true`)
	titles := tab.El(`[data-tags-input="titles"]`)
	must(t, titles.Input("Haskell Developer"))
	must(t, titles.Type(input.Enter))
	tab.WaitFor(`document.querySelector('textarea[name="titles"]').value === 'Haskell Developer'`)
	for _, box := range []string{"remote", "work_eu"} {
		if tab.Eval(`return document.querySelector('input[name="`+box+`"]').checked`) != "true" {
			tab.Click(`input[name="` + box + `"]`)
		}
	}
	tab.NoOverflow("check step")
	tab.Axe("check step")
	tab.FullShot("2-check")
	tab.Click(`[data-setup-next]`)
	tab.WaitWithin(15*time.Second, "document.querySelector('.setup[data-setup-step=\"start\"]')")

	// Sending by itself is preselected, the permission is not.
	if tab.Eval(`return document.querySelector('input[name="mode"][value="autonomous"]').checked && !document.querySelector('input[name="mandate"]').checked`) != "true" {
		t.Error("wrong start values")
	}
	tab.Type(`input[name="daily_limit"]`, "1")
	tab.Click(`input[name="mandate"]`)
	tab.Axe("start step")
	tab.FullShot("3-start")
	tab.Click(`[data-setup-next]`)
	tab.WaitWithin(15*time.Second, "location.pathname === '/' && document.querySelector('[data-autopilot=\"on\"]')")
	tab.Shot("4-today")

	// Nobody presses anything from here on: the application joins the list and moves to "sent" while the page is open.
	tab.Go("/applications")
	tab.Mark()
	sentRow := `.app-row[data-phase="sent"]`
	tab.WaitWithin(75*time.Second, "document.querySelector('"+sentRow+"')")
	tab.Same("the live refresh")
	if title := tab.Text("return document.querySelector('" + sentRow + " .ui-row-title').innerText"); title != "Haskell Developer" {
		t.Errorf("the autopilot picked %q, not the job with the wanted title", title)
	}
	tab.Shot("5-applications")
	app := tab.Text("return document.querySelector('" + sentRow + "').dataset.app")
	waitSent(t, tab, app, 20*time.Second)
	tab.Eval("document.getElementById('proof').scrollIntoView(); return true")
	tab.WaitFor("[...document.querySelectorAll('#proof img')].length === 2 && [...document.querySelectorAll('#proof img')].every(i => i.complete && i.naturalWidth > 0)")
	sent := tab.Text("return document.querySelector('.sent-fields').innerText")
	for _, want := range []string{"Mustermann", "From your profile", "From your documents", "Allowed by you"} {
		if !strings.Contains(sent, want) {
			t.Errorf("what was sent lacks %q: %s", want, sent)
		}
	}
	tab.Axe("sent application")
	tab.FullShot("6-sent")
	tab.Go("/")
	if got := tab.Text("return document.querySelector('.ap-line-count').innerText"); !strings.HasPrefix(got, "1 of 1 ") {
		t.Errorf("Today counts %q", got)
	}

	phone := Open(t, 375, 812, "dark")
	for _, p := range []string{"/setup/cv", "/setup/check", "/setup/start", "/", "/applications/" + app} {
		phone.Go(p)
		phone.El("main h1")
		phone.NoOverflow(p)
		phone.Axe(p)
		phone.Shot(p)
	}
}
