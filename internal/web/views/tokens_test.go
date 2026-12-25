package views

import (
	"os"
	"regexp"
	"slices"
	"testing"
)

// The start page has a stylesheet of its own, so that a visitor loads little; its colours are those of the app.
func TestTokensOfTheStartPage(t *testing.T) {
	block, token := regexp.MustCompile(`[^{}]*\{([^{}]*)\}`), regexp.MustCompile(`(--[\w-]+)\s*:\s*([^;]+);`)
	read := func(name string) map[string][]string {
		css, err := os.ReadFile("../static/" + name)
		if err != nil {
			t.Fatal(err)
		}
		out := map[string][]string{}
		for _, b := range block.FindAllStringSubmatch(string(css), -1) {
			for _, m := range token.FindAllStringSubmatch(b[1], -1) {
				out[m[1]] = append(out[m[1]], m[2])
			}
		}
		return out
	}
	app, public := read("ui.css"), read("public.css")
	same := 0
	for name, values := range public {
		if want, ok := app[name]; ok {
			same++
			if !slices.Equal(values, want) {
				t.Errorf("%s: %v on the start page, %v in the app", name, values, want)
			}
		}
	}
	if same < 10 {
		t.Errorf("only %d tokens in common", same)
	}
}
