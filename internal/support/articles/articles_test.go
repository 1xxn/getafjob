package articles

import (
	"regexp"
	"slices"
	"strings"
	"testing"

	"github.com/1xxn/getafjob/internal/platform/i18n"
)

var everything = Has{Billing: true, Inbox: true}

// TestArticles: both languages answer the same questions, in the voice of docs/content-style.md.
func TestArticles(t *testing.T) {
	en, de := List(i18n.EN, everything), List(i18n.DE, everything)
	if len(en) < 25 || len(en) != len(de) {
		t.Fatalf("%d questions in English, %d in German", len(en), len(de))
	}
	slug := regexp.MustCompile(`^[a-z]+(-[a-z]+)*$`)
	formal := regexp.MustCompile(`\b(Ihnen|Ihre?[mnrs]?)\b`)
	topics := []string{"application", "agent", "account", "billing", "privacy", "other"}
	seen := map[string]bool{}
	hrefs := func(a Article) (out []string) {
		for _, p := range a.Text {
			for _, s := range p {
				if s.Href != "" {
					out = append(out, s.Href)
				}
			}
		}
		return out
	}
	for i, a := range en {
		b := de[i]
		if a.Slug != b.Slug || !slug.MatchString(a.Slug) || seen[a.Slug] {
			t.Errorf("address %q and %q", a.Slug, b.Slug)
		}
		seen[a.Slug] = true
		if !slices.Contains(topics, a.Topic) || a.Topic != b.Topic || !slices.Contains([]string{"", "billing", "inbox"}, a.Needs) {
			t.Errorf("%s: topic %q, needs %q", a.Slug, a.Topic, a.Needs)
		}
		if !slices.Equal(hrefs(a), hrefs(b)) {
			t.Errorf("%s: links %v and %v", a.Slug, hrefs(a), hrefs(b))
		}
		for _, x := range []Article{a, b} {
			text := x.Question + " " + x.Plain()
			if strings.ContainsAny(text, ";!–—[]") || formal.MatchString(text) || len(x.Plain()) < 80 || len(x.words) < 3 || x.Question == "" {
				t.Errorf("%s: %q", x.Slug, text)
			}
			for _, s := range regexp.MustCompile(`[.?:] `).Split(text, -1) {
				if len([]rune(s)) > 200 {
					t.Errorf("%s: long sentence %q", x.Slug, s)
				}
			}
		}
	}
	if n := len(List(i18n.EN, Has{})); n >= len(en) {
		t.Error("questions about plans on an instance without plans")
	}
	if _, ok := Get(i18n.EN, Has{}, "invoices"); ok {
		t.Error("invoices without plans")
	}
}

func TestSearch(t *testing.T) {
	for _, c := range []struct {
		l           i18n.Locale
		query, want string // want: the first answer; empty: none
	}{
		{i18n.EN, "refund", "money-back"},
		{i18n.EN, "how do I delete my account?", "delete-account"},
		{i18n.EN, "cancle subscription", "cancel-plan"},
		{i18n.EN, "captcha", "captcha"},
		{i18n.EN, "invoice", "invoices"},
		{i18n.EN, "my agent sends nothing", "nothing-goes-out"},
		{i18n.EN, "change my CV", "change-cv"},
		{i18n.EN, "is my cv tailored", "tailored-cv"},
		{i18n.DE, "kündigen", "cancel-plan"},
		{i18n.DE, "kuendigung", "cancel-plan"},
		{i18n.DE, "Geld zurück", "money-back"},
		{i18n.DE, "Konto löschen", "delete-account"},
		{i18n.DE, "Rechnungen", "invoices"},
		{i18n.DE, "Lebenslauf ersetzen", "change-cv"},
		{i18n.DE, "Pasword vergessen login", "sign-in-link"},
		{i18n.DE, "warum hängt der agent", "nothing-goes-out"},
		{i18n.DE, "Firma sperren", "exclude-company"},
		{i18n.EN, "quantum giraffe", ""},
		{i18n.EN, "the of and", ""},
		{i18n.EN, "", ""},
	} {
		got := ""
		if list := Search(c.l, everything, c.query); len(list) > 0 {
			got = list[0].Slug
		}
		if got != c.want {
			t.Errorf("%q: %q first, want %q", c.query, got, c.want)
		}
	}
}
