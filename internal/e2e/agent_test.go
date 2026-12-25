//go:build e2e

package e2e

import (
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/go-rod/rod/lib/proto"
)

// Two applications ask the same question: one answer lets both go on until they are sent.
func TestQuestionAnsweredOnce(t *testing.T) {
	tab := OpenIn(t, Demo(t), 1440, 900, "light")
	first, second := startRun(t, tab, "question.html"), startRun(t, tab, "question.html")
	asked := "document.querySelector('#app .question')"
	onApp(tab, second, 60*time.Second, asked)
	onApp(tab, first, 60*time.Second, asked)
	tab.Axe("question")
	tab.FullShot("question")
	tab.Go("/")
	if n := tab.Eval("return document.querySelectorAll('[data-card]').length"); n != "1" {
		t.Errorf("the agent asks for %s things at once", n)
	}
	tab.Axe("agent with a question")
	tab.FullShot("agent")

	phone := OpenIn(t, Demo(t), 375, 812, "dark")
	phone.Go("/applications/" + first)
	phone.El(`#app .question`)
	phone.NoOverflow("question")
	phone.Axe("question on a phone")
	phone.FullShot("phone")

	tab.Go("/applications/" + first)
	tab.Type(`#app .question input[name="answer-0"]`, "The one about garbage collection")
	if tab.Has(`#everywhere-0:not(:checked)`) {
		tab.Click(`#everywhere-0`)
	}
	tab.Click(`form[action="/answers"] button[type="submit"]`)
	tab.WaitWithin(15*time.Second, "document.querySelector('.ui-toast') && !"+asked)
	waitSent(t, tab, first, 60*time.Second)
	waitSent(t, tab, second, 60*time.Second)
	if sent := sentValues(tab); !strings.Contains(sent, "garbage collection") {
		t.Errorf("the answer was not sent: %s", sent)
	}
}

// A CAPTCHA is solved by the user in the round, one window after the other; then the application goes out.
func TestCaptchaRound(t *testing.T) {
	tab := OpenIn(t, Demo(t), 1440, 900, "light")
	app := startRun(t, tab, "captcha_gate.html")
	onApp(tab, app, 60*time.Second, "['check', 'waiting'].includes(document.getElementById('app')?.dataset.key)")
	tab.Go("/round")
	for n := 0; tab.Text("return document.getElementById('round').dataset.round ?? ''") != app; n++ {
		if n > 10 || !tab.Has(`#round button[name="skip"]`) {
			t.Fatal("the round does not reach the application")
		}
		at := tab.Text("return document.getElementById('round').dataset.round")
		tab.Click(`#round button[name="skip"]`)
		tab.WaitFor("document.getElementById('round').dataset.round !== '" + at + "'")
	}
	tab.Mark()
	if tab.Has(`#round button[name="open"]`) {
		tab.Click(`#round button[name="open"]`)
	}
	view := `#round [data-live-view]`
	tab.WaitWithin(60*time.Second, "document.querySelector('"+view+"')?.dataset.mode === 'interactive'")
	// The box of the fixture is 300 by 65 pixels below the heading; wait for a picture before aiming at it.
	tab.WaitWithin(15*time.Second, "document.querySelector('"+view+" canvas').getContext('2d').getImageData(150, 110, 1, 1).data[3] > 0")
	tab.Axe("round")
	tab.FullShot("captcha")
	var at struct{ X, Y float64 }
	must(t, json.Unmarshal([]byte(tab.Eval("const c = document.querySelector('"+view+" canvas'); c.scrollIntoView({block: 'center'}); const r = c.getBoundingClientRect(); "+
		"return {X: r.left + 150 / c.width * r.width, Y: r.top + 110 / c.height * r.height}")), &at))
	must(t, tab.Page.Mouse.MoveTo(proto.Point{X: at.X, Y: at.Y}))
	must(t, tab.Page.Mouse.Click(proto.InputMouseButtonLeft, 1))
	tab.WaitWithin(30*time.Second, "document.getElementById('round')?.dataset.round !== '"+app+"' || !document.querySelector('"+view+" [data-resume]').hidden")
	if tab.Text("return document.getElementById('round').dataset.round ?? ''") == app {
		tab.Click(view + ` [data-resume]`)
		tab.WaitWithin(30*time.Second, "document.getElementById('round')?.dataset.round !== '"+app+"'")
	}
	tab.Same("the round")
	tab.Shot("next")
	waitSent(t, tab, app, 60*time.Second)
}

// The code a company mails is typed on the page of the application, no live picture needed.
func TestCodeTyped(t *testing.T) {
	tab := OpenIn(t, Demo(t), 1440, 900, "dark")
	app := startRun(t, tab, "security_code.html")
	code := `form[action="/applications/` + app + `/code"]`
	onApp(tab, app, 60*time.Second, "document.querySelector('"+strings.ReplaceAll(code, `"`, `\"`)+"')")
	tab.Axe("code")
	tab.Shot("code")
	tab.Type(code+` input[name="code"]`, "482913")
	tab.Click(code + ` button[type="submit"]`)
	waitSent(t, tab, app, 60*time.Second)
}

// "Show me every application": the form is filled in and waits. A value is changed where it comes from, and what goes
// out has it.
func TestCheckBeforeSending(t *testing.T) {
	tab := OpenIn(t, Demo(t), 1440, 900, "light")
	name := func(v string) {
		editFact(tab, "contact", func(fact string) { tab.Type(fact+` input[name="first_name"]`, v) })
	}
	t.Cleanup(func() {
		setAgent(tab, "off")
		name("Max")
	})
	setAgent(tab, "each")
	app := startRun(t, tab, "greenhouse_header_submit.html")
	onApp(tab, app, 60*time.Second, "document.querySelector('[data-next=\"review\"] .sent')")
	tab.Axe("review")
	tab.FullShot("review")
	field := `[data-next="review"] .sent dl > div:has(input[name="source"][value="profile.personal.first_name"])`
	tab.Click(`[data-next="review"] [data-own-answers] > summary`)
	tab.Click(field + ` .sent-edit > summary`)
	tab.Type(field+` input[name="value"]`, "Maximilian")
	tab.Click(field + ` button[type="submit"]`)
	tab.WaitWithin(10*time.Second, "document.querySelector(`"+field+" .sent-value`)?.innerText === 'Maximilian'")
	tab.Shot("changed")
	tab.Click(`[data-action="send"]`)
	tab.WaitWithin(15*time.Second, "!document.querySelector('[data-next=\"review\"]')")
	waitSent(t, tab, app, 60*time.Second)
	if sent := sentValues(tab); !strings.Contains(sent, "Maximilian") {
		t.Errorf("the changed value was not sent: %s", sent)
	}
	tab.FullShot("sent")
}

// The agent offers messages once per browser. "Not now" takes the offer away for good; a browser that cannot take them
// never shows it.
func TestPushOffer(t *testing.T) {
	tab := OpenIn(t, Demo(t), 1440, 900, "light")
	visible := `document.querySelector('[data-card="push"]')?.checkVisibility() === true`
	tab.Go("/")
	if tab.Eval("return 'serviceWorker' in navigator && 'PushManager' in window && 'Notification' in window && Notification.permission === 'default'") != "true" {
		if tab.Eval("return "+visible) == "true" {
			t.Error("the offer is there although this browser cannot take push messages")
		}
		return
	}
	if tab.Eval("return "+visible) != "true" {
		t.Skip("something else matters more right now")
	}
	tab.Axe("push offer")
	tab.Click(`[data-push-later]`)
	tab.WaitFor("!(" + visible + ")")
	tab.Go("/")
	if tab.Eval("return "+visible) == "true" {
		t.Error("the offer is back after a reload")
	}
}
