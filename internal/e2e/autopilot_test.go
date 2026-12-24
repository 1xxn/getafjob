//go:build e2e

package e2e

import (
	"testing"
	"time"
)

// The mode, the permission, the pause and the statements: what is set stays set, Today shows it, and it can be taken back.
func TestAutopilot(t *testing.T) {
	tab := OpenIn(t, Demo(t), 1440, 900, "light")
	t.Cleanup(func() { setAutopilot(tab, "suggest", false) }) // journeys start their own runs
	setAutopilot(tab, "approve", true)
	tab.Go("/autopilot")
	tab.El(`[data-autopilot="on"]`)
	tab.El(`[data-since="mandate"]`)
	tab.Axe("/autopilot")
	tab.FullShot("on")

	tab.Click(`[data-autopilot="on"] button[name="on"][value="1"]`)
	tab.WaitFor("document.querySelector('[data-autopilot=\"paused\"]')")
	tab.Go("/")
	tab.El(`[data-autopilot="paused"]`)
	tab.Axe("paused Today")
	tab.Shot("paused")
	tab.Click(`[data-autopilot="paused"] button[name="on"][value="0"]`)
	tab.WaitFor("location.pathname === '/' && document.querySelector('[data-autopilot=\"on\"]')")

	setAutopilot(tab, "approve", false)
	if tab.Has(`[data-since="mandate"]`) {
		t.Error("the permission is still there after it was taken back")
	}
	setAutopilot(tab, "suggest", false)
	tab.WaitWithin(10*time.Second, "document.querySelector('[data-autopilot=\"off\"]')")

	// A statement for all employers holds until its tick goes.
	name := tab.Text(`return document.querySelector('#statements input[type="checkbox"]').name`)
	tick := `#statements input[name="` + name + `"]`
	ticked := func() bool { return tab.Eval("return document.querySelector('"+tick+"').checked") == "true" }
	was := ticked()
	for _, want := range []bool{!was, was} {
		tab.Click(tick)
		saveAutopilot(tab)
		tab.Go("/autopilot")
		if ticked() != want {
			t.Fatalf("statement %s after a reload: %v, want %v", name, ticked(), want)
		}
		tab.Shot("statements")
	}

	phone := OpenIn(t, Demo(t), 375, 812, "dark")
	phone.Go("/autopilot")
	phone.NoOverflow("/autopilot")
	phone.Axe("/autopilot on a phone")
	phone.FullShot("phone")
}
