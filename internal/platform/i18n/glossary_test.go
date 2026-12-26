package i18n

import (
	"regexp"
	"slices"
	"strings"
	"testing"
)

// retired are words the UI no longer uses (ADR 0036), compared as whole words in lower case.
var retired = map[Locale][]string{
	EN: {"inbox", "run", "runs", "queue", "queued", "parked", "runner", "runners", "crawl", "crawled", "crawling",
		"token", "tokens", "approve", "approval", "approvals", "approved", "match", "matches", "score", "pipeline",
		"tracker", "autonomous", "getafjob", "blocklist", "vapid"},
	DE: {"treffer", "match", "matches", "score", "punktzahl", "bewertung", "eingang",
		"rückfrage", "rückfragen", "freigabe", "freigaben", "freigeben", "freigegeben", "lauf", "läufe", "laufs",
		"warteschlange", "geparkt", "parken", "runner", "crawlen", "gecrawlt", "synchronisiert", "token", "tracker",
		"pipeline", "antwortbank", "autonom", "getafjob", "blockliste", "sperrliste", "übersprungen", "vapid"},
}

// Operator and developer pages keep their technical words; public pages and mails may name the product.
var (
	glossaryExempt = []string{"admin.", "maintenance.", "legal."} // legal texts keep the words of the law
	nameAllowed    = []string{"privacy.", "mail.", "login.", "invite.", "notify.", "public.", "signup.", "billing."}
	letters        = regexp.MustCompile(`\p{L}+`)
)

func retiredWords(key string, l Locale, msg string) []string {
	if slices.ContainsFunc(glossaryExempt, func(p string) bool { return strings.HasPrefix(key, p) }) {
		return nil
	}
	var found []string
	for _, w := range letters.FindAllString(strings.ToLower(msg), -1) {
		if !slices.Contains(retired[l], w) || slices.Contains(found, w) {
			continue
		}
		if w == "getafjob" && slices.ContainsFunc(nameAllowed, func(p string) bool { return strings.HasPrefix(key, p) }) {
			continue
		}
		found = append(found, w)
	}
	return found
}

// TestCatalogUsesTheGlossary: no text uses a retired word.
func TestCatalogUsesTheGlossary(t *testing.T) {
	for _, l := range Locales {
		for k, msg := range catalogs[l] {
			if w := retiredWords(k, l, msg); len(w) > 0 {
				t.Errorf("%s %s uses a retired word (%s); use the glossary of ADR 0036", l, k, strings.Join(w, ", "))
			}
		}
	}
}

// TestCatalogHasNoSemicolons: job seekers read short sentences; a semicolon joins two that should stand apart.
func TestCatalogHasNoSemicolons(t *testing.T) {
	for _, l := range Locales {
		for k, msg := range catalogs[l] {
			if strings.Contains(msg, ";") && !slices.ContainsFunc(glossaryExempt, func(p string) bool { return strings.HasPrefix(k, p) }) {
				t.Errorf("%s %s: %q has a semicolon; split the sentence", l, k, msg)
			}
		}
	}
}

func TestRetiredWords(t *testing.T) {
	for _, c := range []struct {
		key  string
		l    Locale
		msg  string
		want []string
	}{
		{"jobs.market", DE, "Neue Treffer für dich", []string{"treffer"}},
		{"jobs.market", DE, "Die Bewerbung läuft", nil},
		{"apps.next", EN, "The run is parked", []string{"run", "parked"}},
		{"apps.next", EN, "Running checks", nil},
		{"admin.runners", EN, "Runner token", nil},
		{"login.lead", EN, "getafjob is invite-only", nil},
		{"jobs.hint", EN, "getafjob fills it in", []string{"getafjob"}},
	} {
		if got := retiredWords(c.key, c.l, c.msg); !slices.Equal(got, c.want) {
			t.Errorf("%s %q: %v, want %v", c.l, c.msg, got, c.want)
		}
	}
}
