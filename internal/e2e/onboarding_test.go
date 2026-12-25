//go:build e2e

package e2e

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/1xxn/getafjob/internal/demo"
)

// setupStep waits until a step of the setup is on the page.
func setupStep(tab *Tab, step string) {
	tab.t.Helper()
	tab.WaitWithin(20*time.Second, `document.querySelector('.setup[data-setup-step="`+step+`"]')`)
}

// next goes on from a step and returns the one that follows, "" when the setup is over.
func next(tab *Tab, step string) string {
	tab.t.Helper()
	tab.Click(`[data-setup-next]`)
	tab.WaitWithin(20*time.Second, `document.querySelector('.setup')?.dataset.setupStep !== '`+step+`' && document.querySelector('main h1')`)
	return tab.Text(`return document.querySelector('.setup')?.dataset.setupStep ?? ''`)
}

// From the invitation to the first application nobody touched: the CV, what fits, one question per screen, start. The
// agent then picks the job with the wanted title (admin demo -fresh adds one), accepts the privacy notice under the
// mandate and sends the form; the application shows what was sent, from where, with pictures as proof.
func TestOnboarding(t *testing.T) {
	tab := Open(t, 1440, 900, "light")
	tab.Go("/")
	tab.Click(`[data-card="setup"] a[href="/setup"]`)
	setupStep(tab, "cv")
	if tab.Has(`.nav`) {
		t.Error("the setup shows the navigation")
	}
	tab.Axe("cv step")
	tab.Shot("1-cv")

	// Choosing the file is enough, the form sends itself and says how far it is.
	cv := filepath.Join(t.TempDir(), "Max_Mustermann_CV.pdf")
	must(t, os.WriteFile(cv, demo.CV(demo.People()[0]), 0o600))
	must(t, tab.El(`#f-file`).SetFiles([]string{cv}))
	setupStep(tab, "found")
	tab.WaitWithin(30*time.Second, "document.querySelector('#found .found h1')")
	tab.Axe("found step")
	tab.FullShot("2-found")

	// Every question has a default. Only what the journey needs is said: one title, and where the user may work.
	seen := []string{}
	for step := next(tab, "found"); step != "apply"; step = next(tab, step) {
		seen = append(seen, step)
		if len(seen) > 8 {
			t.Fatalf("the setup does not end: %v", seen)
		}
		switch step {
		case "look":
			if tab.Has(`textarea[name="text"]`) {
				tab.Type(`textarea[name="text"]`, "Haskell Developer, remote")
				tab.WaitFor(`[...document.querySelectorAll('#understood .chips li')].some(e => e.innerText.includes('Haskell'))`)
			} else {
				tab.Eval(`document.querySelectorAll('[data-tags-box="titles"] .ui-tag-remove').forEach(b => b.click()); return true`)
				tab.addTag("titles", "Haskell Developer")
			}
		case "permit":
			if tab.Eval(`return document.querySelector('input[name="work_eu"]').checked`) != "true" {
				tab.Click(`input[name="work_eu"]`)
			}
		}
		tab.NoOverflow(step)
		tab.Axe(step + " step")
		tab.FullShot("3-" + step)
	}
	if got := strings.Join(seen, " "); !strings.HasPrefix(got, "look pay start permit") {
		t.Errorf("questions in the order %s", got)
	}

	// Seeing the first ones is preselected, the permission is not: without it the agent does not start.
	if tab.Eval(`return document.querySelector('input[name="mode"][value="first"]').checked && !document.querySelector('input[name="mandate"]').checked`) != "true" {
		t.Error("wrong start values")
	}
	tab.Axe("apply step")
	tab.FullShot("4-apply")
	tab.Click(`.ui-pick:has(input[name="mode"][value="alone"])`)
	tab.Click(`input[name="mandate"]`)
	tab.Click(`[data-setup-next]`)
	tab.WaitWithin(15*time.Second, "location.pathname === '/' && document.querySelector('.run-pill[data-mode=\"on\"]')")
	tab.Shot("5-agent")

	// Nobody presses anything from here on: the application moves to "waiting for the company" while the page is open.
	tab.Go("/applications")
	tab.Mark()
	sent := `[data-group="waiting"] .app-row`
	tab.WaitWithin(90*time.Second, "document.querySelector('"+sent+"')")
	tab.Same("the live refresh")
	if title := tab.Text("return document.querySelector('" + sent + " .app-row-who span').innerText"); title != "Haskell Developer" {
		t.Errorf("the agent picked %q, not the job with the wanted title", title)
	}
	tab.Shot("6-applications")
	app := tab.Text("return document.querySelector('" + sent + "').dataset.app")
	waitSent(t, tab, app, 20*time.Second)
	tab.Click(`#proof > summary`)
	tab.WaitFor("[...document.querySelectorAll('#proof img')].length === 2 && [...document.querySelectorAll('#proof img')].every(i => i.complete && i.naturalWidth > 0)")
	if got := sentValues(tab); !strings.Contains(got, "Mustermann") || !strings.Contains(got, "From your profile") || !strings.Contains(got, "From your documents") {
		t.Errorf("what was sent lacks a value or its source: %s", got)
	}
	tab.Axe("sent application")
	tab.FullShot("7-sent")
	tab.Go("/")
	if got := tab.Text("return document.querySelector('.say h1').innerText"); !strings.Contains(got, "1 application") {
		t.Errorf("the agent says %q", got)
	}

	phone := Open(t, 375, 812, "dark")
	for _, p := range []string{"/setup/cv", "/setup/found", "/setup/look", "/setup/skills", "/setup/papers", "/setup/apply", "/", "/applications/" + app} {
		phone.Go(p)
		phone.El("main h1")
		phone.NoOverflow(p)
		phone.Axe(p)
		phone.Shot(p)
	}
}
