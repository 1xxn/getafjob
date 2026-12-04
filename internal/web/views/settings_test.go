package views

import (
	"strings"
	"testing"
)

// Optional features show only when the operator switched them on (ADR 0034, #633, #703).
func TestSettingsBehindSwitches(t *testing.T) {
	render := func(feat Features, section string, values map[string]string) string {
		t.Helper()
		f := Form{Values: values, Checks: map[string]bool{}, Errors: map[string]string{}}
		var b strings.Builder
		if err := PreferencesPage("Max", f, section).Render(WithFeatures(t.Context(), feat), &b); err != nil {
			t.Fatal(err)
		}
		return b.String()
	}
	all := Features{Extension: true, HomeRunner: true, Ntfy: true, Mailbox: true}
	for _, c := range []struct {
		name, section, mark string
		on                  Features
	}{
		{"pairing", "integrations", `formaction="/preferences/assist/pair"`, Features{Extension: true}},
		{"home runner key", "integrations", `formaction="/preferences/runner/token"`, Features{HomeRunner: true}},
		{"mailbox", "integrations", `name="mailbox_host"`, Features{Mailbox: true}},
		{"ntfy", "notifications", `name="notify_ntfy_topic"`, Features{Ntfy: true}},
		{"runner choice", "automation", `name="runner_choice"`, Features{HomeRunner: true}},
		{"integrations entry", "search", `href="/settings/integrations"`, Features{Mailbox: true}},
	} {
		if strings.Contains(render(Features{}, c.section, map[string]string{}), c.mark) {
			t.Errorf("%s shown with every switch off", c.name)
		}
		if !strings.Contains(render(c.on, c.section, map[string]string{}), c.mark) {
			t.Errorf("%s missing with its switch on", c.name)
		}
		if !strings.Contains(render(all, c.section, map[string]string{}), c.mark) {
			t.Errorf("%s missing with every switch on", c.name)
		}
	}
	// A user whose runner was switched off is told why their applications wait.
	page := render(Features{}, "automation", map[string]string{"runner_off": "home_runner", "runner_choice": "server"})
	if !strings.Contains(page, T(t.Context(), "profile.runner.off.home_runner")) {
		t.Error("no notice for a switched-off runner")
	}
}
