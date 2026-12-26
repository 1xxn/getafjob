// Package articles holds the answers to common questions: what customers find before they write to support, and what
// visitors read under /help.
package articles

import (
	"embed"
	"regexp"
	"slices"
	"strings"
	"unicode"

	"github.com/1xxn/getafjob/internal/platform/i18n"
)

//go:embed en.md de.md
var files embed.FS

// Article is one question with its answer.
type Article struct {
	Slug     string // the part of its address, the same in every language
	Topic    string // a support.Topic
	Needs    string // the part of the instance it is about: billing or inbox; empty: always there
	Question string
	Text     []Paragraph
	words    []string // what people type who mean this
	plain    []string // words of the answer
}

// Paragraph is a part of an answer, cut at its links.
type Paragraph []Span

// Span is text, or a link when it has an address.
type Span struct{ Text, Href string }

// String is the paragraph without its links.
func (p Paragraph) String() string {
	var b strings.Builder
	for _, s := range p {
		b.WriteString(s.Text)
	}
	return b.String()
}

// Plain is the whole answer as text.
func (a Article) Plain() string {
	parts := make([]string, len(a.Text))
	for i, p := range a.Text {
		parts[i] = p.String()
	}
	return strings.Join(parts, " ")
}

var all = load()

func load() map[i18n.Locale][]Article {
	out := map[i18n.Locale][]Article{}
	for _, l := range i18n.Locales {
		raw, err := files.ReadFile(string(l) + ".md")
		if err != nil {
			panic(err)
		}
		out[l] = parse(string(raw))
	}
	// Topic and Needs stand in the English file only.
	for l, list := range out {
		for i := range list {
			if j := slices.IndexFunc(out[i18n.EN], func(a Article) bool { return a.Slug == list[i].Slug }); l != i18n.EN && j >= 0 {
				list[i].Topic, list[i].Needs = out[i18n.EN][j].Topic, out[i18n.EN][j].Needs
			}
		}
	}
	return out
}

var linkRx = regexp.MustCompile(`\[([^\]]+)\]\((/[^)]*)\)`)

func parse(raw string) (out []Article) {
	for _, part := range strings.Split("\n"+strings.ReplaceAll(raw, "\r", ""), "\n== ")[1:] {
		slug, rest, _ := strings.Cut(part, "\n")
		head, body, _ := strings.Cut(rest, "\n? ")
		if strings.HasPrefix(rest, "? ") {
			head, body = "", rest[2:]
		}
		a := Article{Slug: strings.TrimSpace(slug)}
		for _, line := range strings.Split(head, "\n") {
			key, value, _ := strings.Cut(line, ": ")
			switch key {
			case "topic":
				a.Topic = value
			case "needs":
				a.Needs = value
			case "words":
				a.words = tokens(value)
			}
		}
		question, text, _ := strings.Cut(body, "\n")
		a.Question = strings.TrimSpace(question)
		for _, p := range strings.Split(strings.TrimSpace(text), "\n\n") {
			a.Text = append(a.Text, spans(strings.ReplaceAll(p, "\n", " ")))
		}
		a.plain = tokens(a.Plain())
		out = append(out, a)
	}
	return out
}

func spans(s string) (out Paragraph) {
	at := 0
	for _, m := range linkRx.FindAllStringSubmatchIndex(s, -1) {
		if m[0] > at {
			out = append(out, Span{Text: s[at:m[0]]})
		}
		out = append(out, Span{Text: s[m[2]:m[3]], Href: s[m[4]:m[5]]})
		at = m[1]
	}
	if at < len(s) {
		out = append(out, Span{Text: s[at:]})
	}
	return out
}

// Has says which parts the instance offers.
type Has struct{ Billing, Inbox bool }

func (h Has) fits(a Article) bool {
	return a.Needs == "" || a.Needs == "billing" && h.Billing || a.Needs == "inbox" && h.Inbox
}

// List returns the questions in a language, the most common first.
func List(l i18n.Locale, h Has) (out []Article) {
	for _, a := range all[i18n.Parse(string(l))] {
		if h.fits(a) {
			out = append(out, a)
		}
	}
	return out
}

// Get returns one question; false when there is none with this address.
func Get(l i18n.Locale, h Has, slug string) (Article, bool) {
	list := List(l, h)
	i := slices.IndexFunc(list, func(a Article) bool { return a.Slug == slug })
	if i < 0 {
		return Article{}, false
	}
	return list[i], true
}

var fold = strings.NewReplacer("ä", "ae", "ö", "oe", "ü", "ue", "ß", "ss", "-", "")

// tokens are the words of a text in lower case without umlauts.
func tokens(s string) []string {
	return strings.FieldsFunc(fold.Replace(strings.ToLower(s)), func(r rune) bool { return !unicode.IsLetter(r) && !unicode.IsDigit(r) })
}

// fillers say nothing about what somebody looks for.
var fillers = func() map[string]bool {
	m := map[string]bool{}
	for _, w := range tokens(`a an and are can do does for from get how i in is it me my not of on or the there to what when where which why will with you your
		aber alle als am an auf aus bei bin das dass dem den der des die dies ein eine einen er es für geht gibt habe hat ich ihr im in ist kann kein keine man mein meine meinen mir mit nicht noch oder
		sein sich sie sind so um und uns von warum was wenn wer werden wie wieder will wird wo woher zu zum zur`) {
		m[w] = true
	}
	return m
}()

// Search returns the questions that fit what somebody typed, the best first. Every word that says something has to
// appear somewhere, at least as the beginning of a word or with one letter wrong.
func Search(l i18n.Locale, h Has, query string) []Article {
	var want []string
	for _, w := range tokens(query) {
		if !fillers[w] && len(w) > 1 && len(want) < 12 {
			want = append(want, w)
		}
	}
	if len(want) == 0 {
		return nil
	}
	type hit struct {
		a      Article
		points int
	}
	var hits []hit
	for _, a := range List(l, h) {
		points, found := 0, 0
		question := tokens(a.Question)
		for _, w := range want {
			p := max(3*near(w, question), 3*near(w, a.words), near(w, a.plain))
			if p > 0 {
				found++
			}
			points += p
		}
		if found == len(want) || found >= 2 && found*3 >= len(want)*2 {
			hits = append(hits, hit{a, points})
		}
	}
	slices.SortStableFunc(hits, func(a, b hit) int { return b.points - a.points })
	var out []Article
	for _, x := range hits[:min(len(hits), 8)] {
		out = append(out, x.a)
	}
	return out
}

// near says how well a word is among others: 3 the same, 2 the beginning of one or its stem, 1 with a typing error.
func near(w string, words []string) (best int) {
	for _, x := range words {
		switch {
		case x == w:
			return 3
		case len(w) >= 3 && strings.HasPrefix(x, w), len(x) >= 4 && len(w) >= 4 && stem(x) == stem(w):
			best = max(best, 2)
		case len(w) >= 5 && len(x) >= 5 && oneOff(w, x):
			best = max(best, 1)
		}
	}
	return best
}

// stem cuts the endings both languages put behind the same word.
func stem(w string) string {
	for _, end := range []string{"ungen", "ings", "ung", "ing", "ern", "est", "ed", "en", "er", "es", "et", "e", "n", "s", "t"} {
		if s, ok := strings.CutSuffix(w, end); ok && len(s) >= 4 {
			return s
		}
	}
	return w
}

// oneOff reports words that differ by one letter: another, a missing or an additional one, or two swapped.
func oneOff(a, b string) bool {
	if len(a) > len(b) {
		a, b = b, a
	}
	if len(b)-len(a) > 1 {
		return false
	}
	i := 0
	for i < len(a) && a[i] == b[i] {
		i++
	}
	if len(a) != len(b) {
		return a[i:] == b[i+1:]
	}
	return i == len(a) || a[i+1:] == b[i+1:] || i+1 < len(a) && a[i] == b[i+1] && a[i+1] == b[i] && a[i+2:] == b[i+2:]
}
