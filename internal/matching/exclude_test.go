package matching

import (
	"testing"
)

// TestLeftOut: sorts of employers and languages the user does not want decide on their own.
func TestLeftOut(t *testing.T) {
	c := Criteria{Titles: []string{"Backend Engineer"}, Locations: []string{"Berlin"}, Skills: []string{"Go", "PostgreSQL"}, Languages: []Language{{"German", "native"}, {"English", "C1"}}}
	jobs := map[string]Job{
		"consulting": {Title: "Backend Engineer", Company: "Beispiel Consulting GmbH", Location: "Berlin", Description: "Go and PostgreSQL. We work with you for our clients."},
		"product":    {Title: "Backend Engineer", Company: "Muster Software GmbH", Location: "Berlin", Description: "Go and PostgreSQL. We build one product with you."},
		"german":     {Title: "Backend Engineer", Company: "Muster Software GmbH", Location: "Berlin", Description: "Wir suchen dich für die Entwicklung mit Go und PostgreSQL. Englisch reicht."},
	}
	for _, tt := range []struct {
		kinds       []string
		lang, job   string
		code        string
		wantMatched bool
	}{
		{nil, "", "consulting", "", true},
		{[]string{"consulting", "gambling"}, "", "consulting", "kind.consulting", false},
		{[]string{"consulting"}, "", "product", "", true},
		{nil, "de", "product", "language.only", false},
		{nil, "en", "product", "", true},
		{nil, "en", "german", "language.only", false}, // works in English, but the posting is German
		{nil, "de", "german", "", true},
	} {
		c.ExcludeKinds, c.Language = tt.kinds, tt.lang
		r := NewMatcher(c, nil).Evaluate(jobs[tt.job], now)
		if (r.Decision == Match) != tt.wantMatched || tt.code != "" && (len(r.Reasons) != 1 || r.Reasons[0].Code != tt.code || !r.Reasons[0].Hard) {
			t.Errorf("%v %q %s: %+v", tt.kinds, tt.lang, tt.job, r)
		}
	}
}
