package i18n

import (
	"os"
	"regexp"
	"slices"
	"sort"
	"strings"
	"testing"
)

// retired are words the UI no longer uses (ADR 0036), compared as whole words in lower case.
var retired = map[Locale][]string{
	EN: {"inbox", "run", "runs", "queue", "queued", "parked", "runner", "runners", "crawl", "crawled", "crawling",
		"token", "tokens", "approve", "approval", "approvals", "approved", "match", "matches", "score", "pipeline",
		"tracker", "autonomous", "getafjob"},
	DE: {"stelle", "stellen", "treffer", "match", "matches", "score", "punktzahl", "bewertung", "eingang",
		"rückfrage", "rückfragen", "freigabe", "freigaben", "freigeben", "freigegeben", "lauf", "läufe", "laufs",
		"warteschlange", "geparkt", "parken", "runner", "crawlen", "gecrawlt", "synchronisiert", "token", "tracker",
		"pipeline", "antwortbank", "autonom", "getafjob"},
}

// Operator and developer pages keep their technical words; public pages and mails may name the product.
var (
	glossaryExempt = []string{"admin.", "maintenance.", "styleguide."}
	nameAllowed    = []string{"privacy.", "mail.", "login.", "invite.", "notify."}
	letters        = regexp.MustCompile(`\p{L}+`)
)

const knownFile = "testdata/glossary_known.txt"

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

// TestCatalogUsesTheGlossary: no new text uses a retired word. The strings that still do are listed in
// testdata/glossary_known.txt; the list only shrinks (GETAFJOB_UPDATE_GLOSSARY=1 rewrites it after a cleanup).
func TestCatalogUsesTheGlossary(t *testing.T) {
	offending := map[string][]string{}
	for _, l := range Locales {
		for k, msg := range catalogs[l] {
			if w := retiredWords(k, l, msg); len(w) > 0 {
				offending[k] = append(offending[k], string(l)+": "+strings.Join(w, ", "))
			}
		}
	}
	keys := make([]string, 0, len(offending))
	for k := range offending {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	if os.Getenv("GETAFJOB_UPDATE_GLOSSARY") == "1" {
		if err := os.WriteFile(knownFile, []byte(strings.Join(keys, "\n")+"\n"), 0o644); err != nil {
			t.Fatal(err)
		}
		return
	}
	raw, err := os.ReadFile(knownFile)
	if err != nil {
		t.Fatal(err)
	}
	known := map[string]bool{}
	for _, k := range strings.Fields(string(raw)) {
		known[k] = true
	}
	for _, k := range keys {
		if !known[k] {
			t.Errorf("%s uses a retired word (%s); use the glossary of ADR 0036", k, strings.Join(offending[k], "; "))
		}
	}
	for k := range known {
		if _, ok := offending[k]; !ok {
			t.Errorf("%s no longer uses a retired word: remove it from %s", k, knownFile)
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
		{"jobs.lead", DE, "Neue Stellen für dich", []string{"stellen"}},
		{"jobs.lead", DE, "Die Bewerbung läuft", nil},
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
