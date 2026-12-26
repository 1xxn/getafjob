package mail_test

import (
	"os"
	"regexp"
	"slices"
	"testing"
)

// The colors of the mails are the tokens of the app; a mail cannot load them, so they stand in notice.go again.
func TestNoticeHasTheColorsOfTheApp(t *testing.T) {
	color := regexp.MustCompile(`#[0-9a-f]{6}\b`)
	read := func(name string) []string {
		b, err := os.ReadFile(name)
		if err != nil {
			t.Fatal(err)
		}
		return color.FindAllString(string(b), -1)
	}
	tokens := read("../../web/static/ui.css")
	for _, c := range read("notice.go") {
		if !slices.Contains(tokens, c) {
			t.Errorf("%s is no color of the app", c)
		}
	}
}
