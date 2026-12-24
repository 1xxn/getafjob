//go:build e2e

package e2e

import (
	"os"
	"path/filepath"
	"strconv"
	"testing"
	"time"

	"github.com/go-rod/rod"
	"github.com/go-rod/rod/lib/input"

	"github.com/1xxn/getafjob/internal/demo"
)

const profileSaved = "document.getElementById('save-profile')?.dataset.saveState === 'saved'"

// saveFact types a value into the profile, which saves itself.
func saveFact(tab *Tab, name, value string) {
	tab.t.Helper()
	tab.Go("/profile")
	if tab.Text("return document.getElementById('f-"+name+"').value") == value {
		return
	}
	tab.Type("#f-"+name, value)
	tab.WaitFor(profileSaved)
}

// The facts save themselves and are there after leaving the page; a list field takes one entry at a time.
func TestProfileSavesItself(t *testing.T) {
	tab := OpenIn(t, Demo(t), 1440, 900, "light")
	tab.Go("/profile")
	before := tab.Text("return document.getElementById('f-city').value")
	city := "Berlin " + strconv.FormatInt(time.Now().Unix()%1000, 10)
	saveFact(tab, "city", city)
	tab.Shot("saved")
	tab.Go("/jobs")
	tab.Go("/profile")
	if got := tab.Text("return document.getElementById('f-city').value"); got != city {
		t.Fatalf("city after leaving: %q, want %q", got, city)
	}
	saveFact(tab, "city", before)

	tab.Go("/profile")
	box, skill := `[data-tags-box="skills"]`, "Zig"+strconv.FormatInt(time.Now().UnixNano()%100000, 10)
	stored := `document.querySelector('textarea[name="skills"]').value.split('\n').includes('` + skill + `')`
	field := tab.El(`[data-tags-input="skills"]`)
	must(t, field.Input(skill))
	must(t, field.Type(input.Enter))
	tab.WaitFor(stored + " && " + profileSaved)
	tab.Axe("/profile")
	tab.Click(box + ` .ui-tag[data-tag="` + skill + `"] .ui-tag-remove`)
	tab.WaitFor("!" + stored)
	tab.Go("/jobs") // leaving stores what was just changed
	tab.Go("/profile")
	if tab.Eval("return "+stored) == "true" {
		t.Error("the removed skill is back")
	}

	phone := OpenIn(t, Demo(t), 375, 812, "dark")
	phone.Go("/profile")
	phone.NoOverflow("/profile")
	phone.Axe("/profile on a phone")
	phone.FullShot("phone")
}

// Positions are added, moved and removed; a file is uploaded, downloaded and removed.
func TestProfilePositionsAndDocuments(t *testing.T) {
	tab := OpenIn(t, Demo(t), 1440, 900, "light")
	run := strconv.FormatInt(time.Now().UnixNano(), 36)
	mine := "[...document.querySelectorAll('#stations [data-station]')].filter(e => e.querySelector('summary').textContent.includes('" + run + "'))"
	names := mine + ".map(e => e.querySelector('.ui-row-title').textContent.split(' ')[0]).join()"
	add := `#stations .folds-add`
	for _, title := range []string{"Junior", "Senior"} {
		tab.Go("/profile")
		tab.Click(add + ` > summary`)
		must(t, tab.El(add+` input[name="title"]`).Input(title+" "+run))
		must(t, tab.El(add+` input[name="company"]`).Input("Muster GmbH"))
		tab.Click(add + ` button[type="submit"]`)
		tab.WaitFor("document.querySelector('.ui-toast') && (" + names + ").includes('" + title + "')")
	}
	step := func(i, name string) {
		tab.Go("/profile")
		station := `[data-station="` + tab.Text("return "+mine+".at("+i+").dataset.station") + `"]`
		tab.Click(station + ` summary`)
		tab.Shot("position-" + name)
		tab.Click(station + ` button[formaction$="/` + name + `"]`)
	}
	before := tab.Text("return " + names)
	step("-1", "up")
	tab.WaitFor("(" + names + ").length === " + strconv.Itoa(len(before)) + " && (" + names + ") !== '" + before + "'")
	for _, left := range []string{"1", "0"} {
		step("0", "delete")
		tab.WaitFor("document.getElementById('confirm-dialog').open")
		tab.Click("[data-confirm-ok]")
		tab.WaitFor(mine + ".length === " + left)
	}

	file := filepath.Join(t.TempDir(), "Certificate_"+run+".pdf")
	must(t, os.WriteFile(file, demo.CV(demo.People()[0]), 0o600))
	tab.Go("/profile")
	must(t, tab.El(`#f-kind`).Select([]string{`[value="certificate"]`}, true, rod.SelectorTypeCSSSector))
	must(t, tab.El(`.doc-upload input[type="file"]`).SetFiles([]string{file}))
	uploaded := "[...document.querySelectorAll('#documents [data-doc]')].find(e => e.textContent.includes('" + run + "'))"
	tab.WaitWithin(20*time.Second, "document.querySelector('.ui-toast') && "+uploaded+"?.dataset.kind === 'certificate'")
	tab.Shot("document")
	if got := tab.EvalAsync("const r = await fetch(" + uploaded + ".querySelector('a').href); return r.status + ' ' + r.headers.get('Content-Type')"); got != `"200 application/pdf"` {
		t.Errorf("download: %s", got)
	}
	doc := `[data-doc="` + tab.Text("return "+uploaded+".dataset.doc") + `"]`
	tab.Click(doc + ` form[action$="/delete"] button`)
	tab.WaitFor("document.getElementById('confirm-dialog').open")
	tab.Click("[data-confirm-ok]")
	tab.WaitFor("document.querySelector('.ui-toast') && !document.querySelector('" + doc + "')")
}

// An answer is added in the dialog, edited and removed; leaving with unsaved changes asks first.
func TestProfileAnswers(t *testing.T) {
	tab := OpenIn(t, Demo(t), 1440, 900, "light")
	tab.Go("/profile")
	question := "E2E question " + strconv.FormatInt(time.Now().UnixNano(), 36)
	tab.Click(`#answers button[commandfor="dlg-answer"]`)
	tab.WaitFor("document.getElementById('dlg-answer').open")
	tab.Axe("answer dialog")
	must(t, tab.El(`#dlg-answer input[name="question"]`).Input(question))
	must(t, tab.El(`#dlg-answer textarea[name="answer"]`).Input("Yes"))
	tab.Click(`#dlg-answer button[type="submit"]`)
	find := "[...document.querySelectorAll('#answers [data-answer]')].find(e => e.querySelector('summary').textContent.includes('" + question + "'))"
	tab.WaitFor("!document.getElementById('dlg-answer').open && " + find)
	item := `[data-answer="` + tab.Text("return "+find+".dataset.answer") + `"]`
	unfold := "const more = document.querySelector('" + item + "').closest('.answers-more'); if (more) more.open = true; return true"

	tab.Eval(unfold)
	tab.Click(item + ` summary`)
	must(t, tab.El(item+` textarea[name="answer"]`).Input(" and more"))
	tab.Click(`.shell-side a[href="/jobs"]`)
	tab.WaitFor("document.getElementById('confirm-dialog').open")
	tab.Click(`#confirm-dialog [command="close"]`)
	tab.WaitFor("!document.getElementById('confirm-dialog').open")
	if got := tab.Text("return location.pathname"); got != "/profile" {
		t.Fatalf("left for %s with unsaved changes without asking", got)
	}
	tab.Click(item + ` button[type="submit"]:not([formaction])`)
	tab.WaitFor("document.querySelector('.ui-toast') && document.querySelector('" + item + " .answer-preview')?.textContent.includes('and more')")
	tab.Eval(unfold)
	tab.Click(item + ` summary`)
	tab.Click(item + ` button[formaction$="/delete"]`)
	tab.WaitFor("document.getElementById('confirm-dialog').open")
	tab.Click("[data-confirm-ok]")
	tab.WaitFor("!document.querySelector('" + item + "')")
}
