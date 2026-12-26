package i18n

import (
	"reflect"
	"regexp"
	"strings"
	"testing"
)

// TestCatalogsAreComplete: every key exists in every locale, with the same placeholders and a non-empty text.
func TestCatalogsAreComplete(t *testing.T) {
	en := catalogs[EN]
	for _, l := range Locales {
		c := catalogs[l]
		for k, msg := range en {
			other, ok := c[k]
			if !ok {
				t.Errorf("%s: missing key %q", l, k)
				continue
			}
			if strings.TrimSpace(other) == "" {
				t.Errorf("%s: empty text for %q", l, k)
			}
			if !reflect.DeepEqual(placeholders(msg), placeholders(other)) {
				t.Errorf("%s: placeholders of %q differ: %v vs %v", l, k, placeholders(other), placeholders(msg))
			}
		}
		for k := range c {
			if _, ok := en[k]; !ok {
				t.Errorf("%s: key %q not in the English catalog", l, k)
			}
		}
	}
}

func TestT(t *testing.T) {
	if got := T(DE, "msg.identity.user_disabled", nil); got != "Dieses Konto ist deaktiviert." {
		t.Errorf("de = %q", got)
	}
	if got := T(EN, "notify.search_alert.body", map[string]any{"count": 2, "name": "Go remote"}); !strings.Contains(got, "2 new jobs fit your saved search “Go remote”") {
		t.Errorf("params not filled: %q", got)
	}
	if got := T(EN, "no.such.key", nil); got != "no.such.key" {
		t.Errorf("missing key = %q", got)
	}
	if got := T(Locale("fr"), "msg.identity.user_disabled", nil); got != "This account is disabled." {
		t.Errorf("fallback = %q", got)
	}
	if got := fill("{a} and {b}", map[string]any{"a": 1}); got != "1 and {b}" {
		t.Errorf("fill = %q", got)
	}
	for n, want := range map[int]string{0: "0 runs", 1: "1 run", 2: "2 runs"} {
		if got := fill("{n} {n|run|runs}", map[string]any{"n": n}); got != want {
			t.Errorf("plural %d = %q, want %q", n, got, want)
		}
	}
	if got := (Msg{Code: "identity.session_expired"}).Render(DE); !strings.HasPrefix(got, "Deine Sitzung") {
		t.Errorf("Msg.Render = %q", got)
	}
}

func TestLocaleSelection(t *testing.T) {
	cases := map[string]Locale{
		"":                        EN,
		"de-DE,de;q=0.9,en;q=0.8": DE,
		"en-US,en;q=0.9,de;q=0.8": EN,
		"fr-FR,de;q=0.5,en;q=0.4": DE,
		"fr":                      EN,
		"de;q=0.1, en;q=0.2":      EN,
		"de;q=bogus":              EN,
	}
	for header, want := range cases {
		if got := FromAcceptLanguage(header); got != want {
			t.Errorf("FromAcceptLanguage(%q) = %s, want %s", header, got, want)
		}
	}
	if Parse("de-AT") != DE || Parse("xx") != EN {
		t.Error("Parse")
	}
}

func FuzzFromAcceptLanguage(f *testing.F) {
	f.Add("de-DE,de;q=0.9,en;q=0.8")
	f.Fuzz(func(t *testing.T, h string) {
		l := FromAcceptLanguage(h)
		if l != EN && l != DE {
			t.Fatalf("unsupported locale %q", l)
		}
	})
}

// TestGermanSaysDu: the German catalog speaks to the reader with "du". "Sie" stays only where it means "they" or
// "it" (files, a page), listed here.
func TestGermanSaysDu(t *testing.T) {
	formal := regexp.MustCompile(`\b(Sie|Ihnen|Ihr|Ihre|Ihren|Ihrem|Ihrer|Ihres)\b`)
	third := map[string]bool{"public.prices.text": true, "billing.lead": true, "legal.privacy.recipients.text": true, "legal.privacy.inbox.text": true,
		"documents.text": true, "jobs.import_error.fetch": true}
	for k, msg := range catalogs[DE] {
		if formal.MatchString(msg) && !third[k] {
			t.Errorf("de: %q uses the formal address: %s", k, msg)
		}
	}
}

// English labels use sentence case: after the first word only names and acronyms start with a capital letter.
func TestEnglishLabelsUseSentenceCase(t *testing.T) {
	names := map[string]bool{"CV": true, "EU": true, "LinkedIn": true, "Indeed": true, "GitHub": true, "GDPR": true,
		"Greenhouse": true, "Lever": true, "Ashby": true, "Workday": true, "Personio": true, "SmartRecruiters": true,
		"Recruitee": true, "Workable": true, "Teamtailor": true, "I": true, "Europe": true, "Germany": true,
		"German": true, "English": true, "Chromium": true, "Web": true, "Push": true, "Easy": true, "Apply": true,
		"Assist": true, "Enter": true, "Max": true, "Mustermann": true, "Berlin": true, "Acme": true, "GmbH": true,
		"Backend": true, "Engineer": true, "Switzerland": true, "Word": true, "Monday": true, "Today": true,
		"CAPTCHAs": true, "Beispiel": true, "Cloud": true, "Nordlicht": true, "Systems": true, "Google": true, "Plus": true, "Kingdom": true, "Windows": true, "Mac": true, "Linux": true, "Intel": true}
	for k, msg := range catalogs[EN] {
		// Sentences and texts with parameters are prose; this test looks at short labels.
		if strings.ContainsAny(msg, "{.?!") || len(msg) > 60 {
			continue
		}
		words := strings.Fields(msg)
		for _, w := range words[min(1, len(words)):] {
			core := strings.Trim(w, `()&/,:;*"'`)
			if core == "" || core == strings.ToUpper(core) || names[core] {
				continue
			}
			if r := []rune(core)[0]; r >= 'A' && r <= 'Z' {
				t.Errorf("en: %q is not in sentence case: %q (%s)", k, msg, core)
				break
			}
		}
	}
}
