//go:build e2e

package e2e

import "testing"

// How the agent applies stays as it was set, one tap pauses it from any page, and taking the permission back stops it.
func TestAgentSettings(t *testing.T) {
	tab := OpenIn(t, Demo(t), 1440, 900, "light")
	t.Cleanup(func() { setAgent(tab, "off") }) // journeys start their own runs
	setAgent(tab, "each")
	tab.Go("/settings/apply")
	if got := tab.Text(`return document.querySelector('#apply input[name="mode"]:checked').value + document.querySelector('#apply input[name="daily_limit"]').value`); got != "each1" {
		t.Errorf("stored %q, want each and 1", got)
	}

	tab.Go("/me")
	tab.Mark()
	tab.Click(`.run-pill[data-mode="on"]`)
	tab.WaitFor(`document.querySelector('.run-pill[data-mode="paused"]') && location.pathname === '/me'`)
	tab.Same("the pause")
	tab.Go("/")
	tab.El(`.say h1`)
	tab.Axe("paused agent")
	tab.Shot("paused")
	tab.Click(`.run-pill[data-mode="paused"]`)
	tab.WaitFor(`document.querySelector('.run-pill[data-mode="on"]')`)

	setAgent(tab, "off")
	tab.Go("/")
	tab.El(`a.run-pill[data-mode="off"][href="/settings/apply"]`)
	if tab.Eval(`return document.querySelectorAll('[data-card]').length <= 1`) != "true" {
		t.Error("the agent asks for more than one thing at once")
	}
	tab.Shot("off")
}

// A sentence changes what the agent looks for; it says what it understood and takes it back.
func TestTellTheAgent(t *testing.T) {
	tab := OpenIn(t, Demo(t), 1440, 900, "light")
	tab.Go("/")
	if !tab.Has(`#tell-text`) {
		t.Skip("this stack takes no wishes in a sentence")
	}
	tab.Mark()
	say := func(text string) {
		tab.Type(`#tell-text`, text)
		tab.Click(`.tell-form button[type="submit"]`)
		tab.WaitFor(`!document.querySelector('.htmx-request') && document.querySelector('.tell-out')`)
	}
	say("At most 1 day in the office")
	tab.El(`.tell-out form[action$="/undo"]`)
	tab.Axe("a wish understood")
	tab.Shot("understood")
	tab.Click(`.tell-out form[action$="/undo"] button`)
	tab.WaitFor(`!document.querySelector('.tell-out form')`)
	say("Purple monkey dishwasher")
	tab.WaitFor(`document.querySelectorAll('.tell-out li').length === 3`)
	tab.Same("telling the agent something")
	tab.Shot("not-understood")
}
