//go:build e2e

package e2e

import (
	"os"
	"path/filepath"
	"strconv"
	"testing"
	"time"

	"github.com/go-rod/rod/lib/input"

	"github.com/1xxn/getafjob/internal/demo"
)

// addTag enters one entry into a list field.
func (tab *Tab) addTag(field, value string) {
	tab.t.Helper()
	in := tab.El(`[data-tags-input="` + field + `"]`)
	must(tab.t, in.Input(value))
	must(tab.t, in.Type(input.Enter))
	tab.WaitFor(`document.querySelector('textarea[name="` + field + `"]').value.split('\n').includes('` + value + `')`)
}

// editFact opens a statement on "About me", fills its form and saves it where it stands.
func editFact(tab *Tab, key string, fill func(fact string)) {
	tab.t.Helper()
	fact := `[data-fact="` + key + `"]`
	tab.Go("/me")
	tab.Mark()
	tab.Click(fact + ` .value`)
	tab.WaitFor("document.querySelector('" + fact + " form') && !document.querySelector('.htmx-request')")
	fill(fact)
	tab.Click(fact + ` form button[type="submit"]`)
	tab.WaitFor("!document.querySelector('" + fact + " form') && document.querySelector('" + fact + " .fact-saved')")
	tab.Same("saving a statement")
}

// A statement is changed where it stands and is there after leaving the page; the search finds it.
func TestAboutMe(t *testing.T) {
	tab := OpenIn(t, Demo(t), 1440, 900, "light")
	tab.Go("/me")
	tab.Axe("/me")
	tab.FullShot("me")
	city := "Berlin " + strconv.FormatInt(time.Now().Unix()%1000, 10)
	set := func(v string) func(string) {
		return func(fact string) {
			tab.Axe("a statement with its form")
			tab.Type(fact+` input[name="city"]`, v)
		}
	}
	editFact(tab, "contact", func(fact string) {
		before := tab.Text("return document.querySelector('" + fact + " input[name=\"city\"]').value")
		t.Cleanup(func() { editFact(tab, "contact", set(before)) })
		set(city)(fact)
	})
	tab.Shot("saved")
	tab.Go("/me")
	tab.Type(`#me-q`, city)
	tab.WaitFor("location.search.includes('q=') && !document.querySelector('.htmx-request') && document.querySelectorAll('[data-fact]').length === 1")
	if got := tab.Text("return document.querySelector('[data-fact]').dataset.fact"); got != "contact" {
		t.Errorf("the search for the city finds %q", got)
	}

	// A skill with its years is added and removed.
	skill := "Zig" + strconv.FormatInt(time.Now().UnixNano()%100000, 10)
	edit := func() {
		tab.Go("/me")
		tab.Click(`#skills .card-foot a`)
		tab.WaitFor("document.querySelector('#skills form') && !document.querySelector('.htmx-request')")
	}
	named := "[...document.querySelectorAll('#skills .chips li')].some(e => e.innerText.includes('" + skill + "'))"
	edit()
	tab.addTag("new_skills", skill)
	tab.Click(`#skills button[type="submit"]`)
	tab.WaitFor("!document.querySelector('#skills form') && " + named)
	edit()
	tab.Click(`#skills li:has(input[value="` + skill + `"]) .skill-out input`)
	tab.Click(`#skills button[type="submit"]`)
	tab.WaitFor("!document.querySelector('#skills form') && !(" + named + ")")

	phone := OpenIn(t, Demo(t), 375, 812, "dark")
	for _, p := range []string{"/me", "/me?edit=place", "/me?edit=skills"} {
		phone.Go(p)
		phone.NoOverflow(p)
		phone.Axe(p + " on a phone")
	}
	phone.FullShot("phone")
}

// Positions are added and removed on the CV; a file is uploaded, downloaded and removed.
func TestStationsAndDocuments(t *testing.T) {
	tab := OpenIn(t, Demo(t), 1440, 900, "light")
	run := strconv.FormatInt(time.Now().UnixNano(), 36)
	mine := "[...document.querySelectorAll('#cv [data-station]')].find(e => e.innerText.includes('" + run + "'))"
	tab.Go("/me")
	tab.Click(`#cv [data-station="new"] a`) // the first one adds a position, the second a degree
	tab.WaitFor("document.querySelector('#title-new')")
	tab.Type(`#title-new`, "Engineer "+run)
	tab.Type(`#company-new`, "Muster GmbH")
	tab.Type(`#start_date-new`, "03/2015")
	tab.Type(`#end_date-new`, "04/2016")
	tab.Axe("a new position")
	tab.Click(`#cv li:has(#title-new) form button.ui-btn-primary`)
	tab.WaitWithin(15*time.Second, mine)
	tab.Shot("position")
	station := `[data-station="` + tab.Text("return "+mine+".dataset.station") + `"]`
	tab.Go("/me")
	tab.Click(`#cv ` + station + ` a`)
	tab.WaitFor("document.querySelector('" + station + " form')")
	if got := tab.Text("return document.querySelector('" + station + " input[name=\"start_date\"]').value"); got != "03/2015" {
		t.Errorf("start of the position: %q", got)
	}
	tab.Click(station + ` button[data-confirm]`)
	tab.WaitFor("document.getElementById('confirm-dialog').open")
	tab.Click("[data-confirm-ok]")
	tab.WaitFor("!(" + mine + ")")

	file := filepath.Join(t.TempDir(), "Certificate_"+run+".pdf")
	must(t, os.WriteFile(file, demo.CV(demo.People()[0]), 0o600))
	tab.Go("/me")
	must(t, tab.El(`.upload:has(input[name="kind"][value="certificate"]) input[type="file"]`).SetFiles([]string{file}))
	uploaded := "[...document.querySelectorAll('#documents [data-doc]')].find(e => e.innerText.includes('" + run + "'))"
	tab.WaitWithin(20*time.Second, "document.querySelector('.ui-toast') && "+uploaded)
	tab.Shot("document")
	if got := tab.EvalAsync("const r = await fetch('/documents/' + " + uploaded + ".dataset.doc); return r.status + ' ' + r.headers.get('Content-Type')"); got != `"200 application/pdf"` {
		t.Errorf("download: %s", got)
	}
	doc := `[data-doc="` + tab.Text("return "+uploaded+".dataset.doc") + `"]`
	tab.Click(doc + ` > summary`)
	tab.Click(doc + ` form[action$="/delete"] button`)
	tab.WaitFor("document.getElementById('confirm-dialog').open")
	tab.Axe("the question before deleting")
	tab.Click("[data-confirm-ok]")
	tab.WaitFor("document.querySelector('.ui-toast') && !document.querySelector('" + doc + "')")
}
