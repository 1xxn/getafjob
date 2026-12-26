package web

import (
	"net/url"
	"strings"
	"testing"

	"github.com/1xxn/getafjob/internal/platform/i18n"
)

// A question about numbers gets numbers, a wish nobody can fulfil a reason, and neither changes what is looked for.
func TestTellAnswers(t *testing.T) {
	for text, want := range map[string]string{
		"How many applications did you send today?":       "in all: 420",
		"no companies from the USA":                       "Where a company has its seat",
		"no American companies":                           "Where a company has its seat",
		"Wie viele Bewerbungen hast du heute verschickt?": "in all: 420",
	} {
		s := newScenery("week", i18n.EN)
		body := s.post("/tell", url.Values{"text": {text}}, true).Body.String()
		if !strings.Contains(body, want) || strings.Contains(body, "/undo") {
			t.Errorf("%q: %s", text, body)
		}
	}
}
