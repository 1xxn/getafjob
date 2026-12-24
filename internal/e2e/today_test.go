//go:build e2e

package e2e

import (
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/go-rod/rod/lib/proto"
)

// Two applications ask the same question: Today shows it once, and one answer lets both go on until they are sent.
func TestQuestionAnsweredOnce(t *testing.T) {
	tab := OpenIn(t, Demo(t), 1440, 900, "light")
	first, second := startRun(t, tab, "question.html"), startRun(t, tab, "question.html")
	tab.Go("/")
	tab.Mark()
	both := `.need-question:has(input[value="` + first + `"]):has(input[value="` + second + `"])`
	tab.WaitWithin(60*time.Second, "document.querySelector(`"+both+"`)")
	if n := tab.Eval("const label = document.querySelector(`" + both + "`).dataset.question; return [...document.querySelectorAll('.need-question')].filter(q => q.dataset.question === label).length"); n != "1" {
		t.Errorf("the question is there %s times", n)
	}
	tab.Same("the live refresh")
	tab.Axe("questions")
	tab.FullShot("question")

	phone := OpenIn(t, Demo(t), 375, 812, "dark")
	phone.Go("/")
	phone.El(both)
	phone.NoOverflow("questions")
	phone.Axe("questions on a phone")
	phone.FullShot("phone")

	tab.Type(both+` input[name^="answer-"]:not([type="hidden"])`, "The one about garbage collection")
	tab.Click(`[data-need="questions"] button[type="submit"]`)
	tab.WaitWithin(15*time.Second, "document.querySelector('.ui-toast') && !document.querySelector(`"+both+"`)")
	waitSent(t, tab, first, 60*time.Second)
	waitSent(t, tab, second, 60*time.Second)
	if sent := tab.Text("return document.querySelector('.sent-fields').innerText"); !strings.Contains(sent, "garbage collection") {
		t.Errorf("the answer was not sent: %s", sent)
	}
}

// A CAPTCHA is solved by the user in the live picture, right on Today; then the application goes out.
func TestCaptchaInTheLiveView(t *testing.T) {
	tab := OpenIn(t, Demo(t), 1440, 900, "light")
	app := startRun(t, tab, "captcha_gate.html")
	tab.Go("/")
	need := `[data-need="check"][data-app="` + app + `"]`
	tab.WaitWithin(60*time.Second, "document.querySelector(`"+need+" details.need-open`)")
	tab.Mark()
	tab.Click(need + ` details.need-open > summary`)
	view := need + ` [data-live-view]`
	tab.WaitWithin(20*time.Second, "document.querySelector(`"+view+"`)?.dataset.mode === 'interactive'")
	// The box of the fixture is 300 by 65 pixels below the heading; wait for a picture before aiming at it.
	tab.WaitWithin(15*time.Second, "document.querySelector(`"+view+" canvas`).getContext('2d').getImageData(150, 110, 1, 1).data[3] > 0")
	tab.Axe("live view")
	tab.FullShot("captcha")
	var at struct{ X, Y float64 }
	must(t, json.Unmarshal([]byte(tab.Eval("const c = document.querySelector(`"+view+" canvas`); c.scrollIntoView({block: 'center'}); const r = c.getBoundingClientRect(); "+
		"return {X: r.left + 150 / c.width * r.width, Y: r.top + 110 / c.height * r.height}")), &at))
	must(t, tab.Page.Mouse.MoveTo(proto.Point{X: at.X, Y: at.Y}))
	must(t, tab.Page.Mouse.Click(proto.InputMouseButtonLeft, 1))
	time.Sleep(2 * time.Second) // the page behind the check loads
	tab.Shot("solved")
	tab.Same("solving the check")
	if tab.Has(view + ` [data-resume]:not([hidden])`) {
		tab.Click(view + ` [data-resume]`)
	}
	waitSent(t, tab, app, 60*time.Second)
}

// The code a company mails is typed on Today, no live picture needed.
func TestCodeTypedOnToday(t *testing.T) {
	tab := OpenIn(t, Demo(t), 1440, 900, "dark")
	app := startRun(t, tab, "security_code.html")
	tab.Go("/")
	code := `[data-app="` + app + `"] .need-code`
	tab.WaitWithin(60*time.Second, "document.querySelector(`"+code+"`)")
	tab.Axe("code")
	tab.Shot("code")
	tab.Type(code+` input[name="code"]`, "482913")
	tab.Click(code + ` button[type="submit"]`)
	tab.WaitWithin(15*time.Second, "!document.querySelector(`"+code+"`)")
	waitSent(t, tab, app, 60*time.Second)
}

// "I check each one": the form is filled in and waits. A value is changed where it comes from, and what goes out has it.
func TestCheckBeforeSending(t *testing.T) {
	tab := OpenIn(t, Demo(t), 1440, 900, "light")
	t.Cleanup(func() {
		setAutopilot(tab, "suggest", false)
		saveFact(tab, "first_name", "Max")
	})
	setAutopilot(tab, "approve", false)
	app := startRun(t, tab, "greenhouse_header_submit.html")
	tab.Go("/")
	need := `[data-need="review"][data-app="` + app + `"]`
	tab.WaitWithin(60*time.Second, "document.querySelector(`"+need+"`)")
	tab.Click(need + ` .need-look > summary`)
	tab.WaitWithin(10*time.Second, "document.querySelector(`"+need+" .sent-fields`)")
	tab.Axe("review on Today")
	tab.FullShot("today")

	field := need + ` .ui-fact:has(input[name="source"][value="profile.personal.first_name"])`
	tab.Click(field + ` .sent-edit > summary`)
	tab.Type(field+` input[name="value"]`, "Maximilian")
	tab.Click(field + ` button[type="submit"]`)
	tab.WaitWithin(10*time.Second, "document.querySelector(`"+field+" .sent-value`)?.innerText === 'Maximilian'")
	tab.Shot("changed")
	tab.Click(need + ` [data-action="send"]`)
	tab.WaitWithin(15*time.Second, "!document.querySelector(`"+need+"`)")
	waitSent(t, tab, app, 60*time.Second)
	if sent := tab.Text("return document.querySelector('.sent-fields').innerText"); !strings.Contains(sent, "Maximilian") {
		t.Errorf("the changed value was not sent: %s", sent)
	}
	tab.FullShot("sent")
}
