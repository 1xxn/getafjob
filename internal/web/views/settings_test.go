package views

import (
	"strings"
	"testing"
)

// Pairing the browser extension shows only when the operator switched it on (ADR 0034, #703).
func TestIntegrationsPairingBehindSwitch(t *testing.T) {
	for _, on := range []bool{false, true} {
		f := Form{Values: map[string]string{}, Errors: map[string]string{}}
		if on {
			f.Values["extension_enabled"] = "true"
		}
		var b strings.Builder
		if err := PreferencesPage("Max", f, "integrations").Render(t.Context(), &b); err != nil {
			t.Fatal(err)
		}
		if got := strings.Contains(b.String(), `formaction="/preferences/assist/pair"`); got != on {
			t.Errorf("switch %v: pairing shown = %v", on, got)
		}
	}
}
