package views

import (
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/1xxn/getafjob/internal/platform/i18n"
)

func TestAmount(t *testing.T) {
	en, de := WithLocale(t.Context(), i18n.Locale("en")), WithLocale(t.Context(), i18n.Locale("de"))
	for _, tc := range []struct{ in, en, de string }{
		{"90000", "90,000", "90.000"}, {"1250000", "1,250,000", "1.250.000"}, {"500", "500", "500"}, {"", "", ""}, {"9x", "9x", "9x"},
	} {
		if got := Amount(en, tc.in); got != tc.en {
			t.Errorf("en %q = %q", tc.in, got)
		}
		if got := Amount(de, tc.in); got != tc.de {
			t.Errorf("de %q = %q", tc.in, got)
		}
	}
}

// Inline event handlers never run under the nonce CSP; every interaction goes through htmx or plain links.
func TestWhenUsesTheInstanceZone(t *testing.T) {
	berlin, err := time.LoadLocation("Europe/Berlin")
	if err != nil {
		t.Skip("no tzdata:", err)
	}
	at := time.Date(2026, 11, 13, 22, 0, 0, 0, time.UTC)
	de := WithLocale(t.Context(), i18n.Locale("de"))
	if got := When(de, at); got != "13.11.2026 22:00 UTC" {
		t.Errorf("without zone = %q", got)
	}
	if got := When(WithZone(de, berlin), at); got != "13.11.2026 23:00 CET" {
		t.Errorf("de = %q", got)
	}
	if got := When(WithZone(WithLocale(t.Context(), i18n.Locale("en")), berlin), at); got != "Nov 13, 2026 23:00 CET" {
		t.Errorf("en = %q", got)
	}
}

// Running text says recent times relative and older ones as a date, never with a zone (docs/content-style.md).
func TestSinceAndDate(t *testing.T) {
	en, de := WithLocale(t.Context(), i18n.Locale("en")), WithLocale(t.Context(), i18n.Locale("de"))
	now := time.Now()
	if got := Since(de, now.Add(-2*time.Hour)); got != "vor 2 Std." {
		t.Errorf("de 2 h = %q", got)
	}
	if got := Since(en, now.Add(-3*24*time.Hour)); got != "3 days ago" {
		t.Errorf("en 3 days = %q", got)
	}
	old := time.Date(now.Year()-1, 11, 23, 15, 4, 0, 0, time.UTC)
	year := strconv.Itoa(now.Year() - 1)
	if got := Since(de, old); got != "23. Nov. "+year {
		t.Errorf("de last year = %q", got)
	}
	if got := Since(en, old); got != "Nov 23, "+year {
		t.Errorf("en last year = %q", got)
	}
	this := time.Date(now.Year(), 3, 5, 9, 30, 0, 0, time.UTC)
	if got := Date(de, this); got != "5. März" {
		t.Errorf("de this year = %q", got)
	}
	if got := DateTime(en, this); got != "Mar 5, 09:30" {
		t.Errorf("en date time = %q", got)
	}
}

// Short times and day labels follow the instance zone: 23:30 UTC is already the next day in Berlin.
func TestShortTimesUseTheInstanceZone(t *testing.T) {
	berlin, err := time.LoadLocation("Europe/Berlin")
	if err != nil {
		t.Skip("no tzdata:", err)
	}
	ctx := WithZone(WithLocale(t.Context(), i18n.Locale("de")), berlin)
	at := time.Date(2026, 11, 13, 22, 23, 0, 0, time.UTC)
	if got := DateTime(ctx, at); !strings.HasSuffix(got, "23:23") {
		t.Errorf("DateTime = %q, want 23:23 at the end", got)
	}
	if got := dayLabel(ctx, time.Date(2026, 11, 13, 23, 30, 0, 0, time.UTC)); got != "14.11." {
		t.Errorf("dayLabel = %q, want 14.11.", got)
	}
}

func TestTemplatesHaveNoInlineHandlers(t *testing.T) {
	files, err := filepath.Glob("*.templ")
	more, _ := filepath.Glob("ui/*.templ")
	files = append(files, more...)
	if err != nil || len(files) == 0 {
		t.Fatalf("templates: %v", err)
	}
	rx := regexp.MustCompile(`\son[a-z]+=`)
	for _, f := range files {
		b, err := os.ReadFile(f)
		if err != nil {
			t.Fatal(err)
		}
		if loc := rx.FindIndex(b); loc != nil {
			t.Errorf("%s: inline handler near %q", f, b[loc[0]:min(loc[1]+30, len(b))])
		}
	}
}

// Inline styles are blocked by the CSP (style-src 'self'); use classes or native elements (meter, progress).
func TestTemplatesHaveNoInlineStyles(t *testing.T) {
	files, _ := filepath.Glob("*.templ")
	more, _ := filepath.Glob("ui/*.templ")
	rx := regexp.MustCompile(`\sstyle=`)
	for _, f := range append(files, more...) {
		b, err := os.ReadFile(f)
		if err != nil {
			t.Fatal(err)
		}
		if loc := rx.FindIndex(b); loc != nil {
			t.Errorf("%s: inline style near %q", f, b[loc[0]:min(loc[1]+30, len(b))])
		}
	}
}

// A submit button that overrides the form's action needs a nonce, or htmx's CSP extension blocks the boosted form.
func TestFormactionButtonsHaveNonce(t *testing.T) {
	files, _ := filepath.Glob("*.templ")
	rx := regexp.MustCompile(`<button\b[^>]*formaction=[^>]*>`)
	for _, f := range files {
		b, err := os.ReadFile(f)
		if err != nil {
			t.Fatal(err)
		}
		for _, m := range rx.FindAll(b, -1) {
			if !strings.Contains(string(m), "HX(ctx") {
				t.Errorf("%s: button with formaction and no nonce: %.80s", f, m)
			}
		}
	}
}

// A filled checkbox reads as yes or no, not as the browser's "checked"; a changed value reads as it will be sent.
func TestSentValueInWords(t *testing.T) {
	de := WithLocale(t.Context(), i18n.Locale("de"))
	for _, c := range []struct {
		row  SentField
		want string
	}{
		{SentField{Kind: "checkbox", Value: "checked"}, "Ja"},
		{SentField{Kind: "checkbox", Value: ""}, "Nein"},
		{SentField{Kind: "text", Value: "checked"}, "checked"},
		{SentField{Value: "Max"}, "Max"},
		{SentField{Value: "Berlin", Current: "Hamburg", Changed: true}, "Hamburg"},
		{SentField{Kind: "checkbox", Value: "checked", Edit: "yesno", Current: "false", Changed: true}, "Nein"},
	} {
		if got := c.row.Shown(de); got != c.want {
			t.Errorf("%+v: %q, want %q", c.row, got, c.want)
		}
	}
}

// Any limit has words and stays selected in the form, also one the usual choices do not name.
func TestTravelLimit(t *testing.T) {
	en := WithLocale(t.Context(), i18n.Locale("en"))
	for _, c := range []struct {
		have, words string
		options     int
	}{{"", "", 5}, {"0", "none", 5}, {"25", "up to 25 percent", 5}, {"30", "up to 30 percent", 6}, {"99", "up to 99 percent", 6}, {"100", "any amount", 5}} {
		p := Form{Values: map[string]string{"travel": c.have}}.travel(en)
		var chosen []string
		for _, o := range p.Options {
			if o.Selected {
				chosen = append(chosen, o.Value+": "+o.Label)
			}
		}
		if want := c.have + ": " + c.words; len(p.Options) != c.options || c.have != "" && (len(chosen) != 1 || chosen[0] != want) || c.have == "" && len(chosen) > 0 {
			t.Errorf("%q: %d options, chosen %v", c.have, len(p.Options), chosen)
		}
	}
}

func TestShortLocation(t *testing.T) {
	de := WithLocale(t.Context(), i18n.Locale("de"))
	for in, want := range map[string]string{
		"Remote (Afghanistan, Albania, Algeria, Andorra, Angola, Antarctica)": "Remote · 6 Länder",
		"Germany, France, Spain, Italy, Austria":                              "5 Länder",
		"Remote - Germany":                                                    "Remote - Germany",
		"Munich, Germany; Remote Sweden":                                      "Munich, Deutschland; Remote Sweden",
		"Remote (EU, UK)":                                                     "Remote (EU, UK)",
	} {
		if got := ShortLocation(de, in); got != want {
			t.Errorf("%q = %q, want %q", in, got, want)
		}
	}
}

func TestCountriesInTheReadersLanguage(t *testing.T) {
	de := WithLocale(t.Context(), i18n.DE)
	for in, want := range map[string]string{"Remote (Germany)": "Remote (Deutschland)", "Berlin, Germany": "Berlin, Deutschland", "Munich": "Munich", "Indianapolis, IN": "Indianapolis, IN", "Vienna / Austria": "Vienna / Österreich"} {
		if got := ShortLocation(de, in); got != want {
			t.Errorf("%q: got %q, want %q", in, got, want)
		}
	}
}
