package csstokens

import (
	"os"
	"strings"
	"testing"
)

func TestDeclarations(t *testing.T) {
	tokens := []string{"bg", "surface", "border", "text", "text-2", "accent", "font"}
	css, err := os.ReadFile("../static/ui.css") // the test runs in its own directory
	if err != nil {
		t.Fatal(err)
	}
	light, dark, err := Declarations(string(css), tokens...)
	if err != nil {
		t.Fatal(err)
	}
	for _, name := range tokens {
		if !strings.Contains(light, "--"+name+":") {
			t.Errorf("light lacks --%s", name)
		}
	}
	if !strings.Contains(dark, "--bg:") || strings.Contains(dark, "--font:") {
		t.Errorf("dark = %q", dark)
	}
	if _, _, err := Declarations(":root{--bg:#fff;}", "bg"); err == nil {
		t.Error("css without a dark scheme accepted")
	}
}
