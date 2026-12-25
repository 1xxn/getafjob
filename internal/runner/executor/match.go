// Package executor fills a planned set of values into a form, field by field, and verifies each one. It refuses
// values without provenance (ADR 0013), fields that changed since planning and frames of foreign origins.
package executor

import (
	"regexp"
	"slices"
	"strings"
	"unicode"

	"golang.org/x/text/unicode/norm"
)

// sourceRx is the provenance of a value (ADR 0013): a profile field, an answer, a text block, a document or input the
// user typed during the run without keeping it in the answer bank.
var sourceRx = regexp.MustCompile(`^(profile\.[a-z][a-z0-9_.]{0,60}|(answer|textblock)#(` + idRx + `)|(document|resolved)#` + uuidRx + `|input)$`)

// Stored IDs: UUIDs (answers, text blocks, documents) or numbers.
const (
	uuidRx = `[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}`
	idRx   = uuidRx + `|[0-9]{1,18}`
)

// Normalize lowercases, folds umlauts and accents and keeps words separated by single spaces.
func Normalize(s string) string { return normalize(s) }

// ValidSource reports whether s names where a value comes from.
func ValidSource(s string) bool { return sourceRx.MatchString(s) }

// synonyms are answers that mean the same across languages and forms: yes/no, gender answers and the countries
// and languages forms ask about most.
var synonyms = [][]string{
	{"yes", "ja", "y", "true", "oui", "si"},
	{"no", "nein", "n", "false", "non"},
	{"male", "mann", "maennlich", "man", "herr", "mr"},
	{"female", "frau", "weiblich", "woman", "ms", "mrs"},
	{"diverse", "divers", "non binary", "nonbinary", "nicht binaer"},
	{"prefer not to say", "keine angabe"},
	{"germany", "deutschland", "de", "deu"},
	{"austria", "oesterreich", "at", "aut"},
	{"switzerland", "schweiz", "ch", "che"},
	{"netherlands", "niederlande", "the netherlands", "holland", "nl"},
	{"belgium", "belgien", "be"},
	{"luxembourg", "luxemburg", "lu"},
	{"france", "frankreich", "fr"},
	{"italy", "italien", "it"},
	{"spain", "spanien", "es"},
	{"portugal", "pt"},
	{"poland", "polen", "pl"},
	{"czech republic", "czechia", "tschechien", "tschechische republik", "cz"},
	{"denmark", "daenemark", "dk"},
	{"sweden", "schweden", "se"},
	{"norway", "norwegen"},
	{"finland", "finnland", "fi"},
	{"ireland", "irland", "ie"},
	{"united kingdom", "uk", "great britain", "vereinigtes koenigreich", "grossbritannien", "gb"},
	{"united states", "usa", "us", "united states of america", "vereinigte staaten", "vereinigte staaten von amerika"},
	{"german", "deutsch"},
	{"english", "englisch"},
	{"french", "franzoesisch"},
	{"spanish", "spanisch"},
	{"italian", "italienisch"},
	{"dutch", "niederlaendisch"},
	{"polish", "polnisch"},
	{"turkish", "tuerkisch"},
	{"russian", "russisch"},
	{"arabic", "arabisch"},
	{"chinese", "chinesisch"},
}

// Places in synonyms: yes, no, "prefer not to say" and the first country; the countries end before the languages.
const (
	groupYes, groupNo, groupDecline, groupCountries, groupLanguages = 0, 1, 5, 6, 25
)

// declineRx finds the many ways a form words "prefer not to say".
var declineRx = regexp.MustCompile(`\b(prefer|rather|wish|want|choose|chose|like|moechte|will)( \w+)? (not|nicht|keine)\b.*\b(say|answer|disclose|disclos|share|state|identify|specify|respond|provide|angeben|angabe|sagen|beantworten|antworten)\b|` +
	`\bdo?n?t? ?(not )?(wish|want) to (say|answer|disclose|share|identify|specify|respond)|\bdecline to\b|^prefer not say$|\bkeine angabe`)

var umlauts = strings.NewReplacer("ä", "ae", "ö", "oe", "ü", "ue", "ß", "ss", "Ä", "ae", "Ö", "oe", "Ü", "ue")

// normalize lowercases, folds umlauts and accents and keeps letters and digits separated by single spaces.
func normalize(s string) string {
	s = umlauts.Replace(strings.ToLower(s))
	var b strings.Builder
	space := false
	for _, r := range norm.NFKD.String(s) {
		switch {
		case unicode.Is(unicode.Mn, r), r == 0x27, r == 0x2019: // accents and apostrophes ("don't" is "dont")
		case unicode.IsLetter(r) || unicode.IsDigit(r):
			if space && b.Len() > 0 {
				b.WriteByte(' ')
			}
			b.WriteRune(r)
			space = false
		default:
			space = true
		}
	}
	return b.String()
}

func synonymGroup(s string) int {
	if declineRx.MatchString(s) {
		return groupDecline
	}
	for i, g := range synonyms {
		for _, w := range g {
			if s == w {
				return i
			}
		}
	}
	return -1
}

// Match finds the option that means want: equal after normalization, the same answer in another language (yes/ja) or as
// a sentence ("Yes, I am authorized"), the range that contains a number ("8" in "5-10 years"), the language level that
// includes one (C1 in "fluent"), a unique option that starts with want or that want starts with, or nearly the same
// words. It never guesses between close candidates: ok is false then.
func Match(want string, options []string) (int, bool) {
	w := normalize(want)
	if w == "" {
		return -1, false
	}
	norms := make([]string, len(options))
	for i, o := range options {
		norms[i] = normalize(o)
	}
	if i, ok := unique(norms, func(o string) bool { return o == w }); ok {
		return i, true
	}
	if i := slices.IndexFunc(options, func(o string) bool { return strings.EqualFold(strings.TrimSpace(o), strings.TrimSpace(want)) }); i >= 0 {
		return i, true // options that differ only in signs, such as "C" and "C++", or one that is listed twice
	}
	g := synonymGroup(w)
	if g >= 0 {
		if i, ok := unique(norms, func(o string) bool { return synonymGroup(o) == g }); ok {
			return i, true
		}
	}
	if g == groupYes || g == groupNo {
		return unique(norms, func(o string) bool { return polarity(o) == g })
	}
	if g >= groupCountries && g < groupLanguages { // "Germany" for "Deutschland +49" or "Remote - Germany"
		if i, ok := unique(norms, func(o string) bool { return names(o, synonyms[g]) }); ok {
			return i, true
		}
	}
	if i, ok := place(want, norms); ok {
		return i, true
	}
	if i, ok, handled := quantity(want, options); handled {
		return i, ok
	}
	if i, ok, handled := level(want, options); handled {
		return i, ok
	}
	if len(w) >= 3 {
		if i, ok := unique(norms, func(o string) bool {
			return len(o) >= 3 && (strings.HasPrefix(o, w+" ") || strings.HasPrefix(w, o+" ")) && negated(o) == negated(w)
		}); ok {
			return i, true
		}
	}
	best, second, at := 0.0, 0.0, -1
	for i, o := range norms {
		sc := overlap(w, o)
		switch {
		case sc > best:
			best, second, at = sc, best, i
		case sc > second:
			second = sc
		}
	}
	if best >= 0.75 && best-second >= 0.2 && negated(norms[at]) == negated(w) {
		return at, true
	}
	return -1, false
}

// place finds "Berlin, Germany" among suggestions such as "Berlin, State of Berlin, Germany": they start with the city and
// name the country; of several the shortest is the city itself.
func place(want string, norms []string) (int, bool) {
	city, country, ok := strings.Cut(want, ",")
	city = normalize(city)
	g := synonymGroup(normalize(country))
	if !ok || city == "" || g < groupCountries || g >= groupLanguages {
		return -1, false
	}
	at, best, tie := -1, 0, false
	for i, o := range norms {
		if !strings.HasPrefix(o+" ", city+" ") {
			continue
		}
		rest := " " + strings.TrimPrefix(o, city) + " "
		if !slices.ContainsFunc(synonyms[g], func(s string) bool { return strings.Contains(rest, " "+s+" ") }) {
			continue
		}
		switch n := len(strings.Fields(o)); {
		case at < 0 || n < best:
			at, best, tie = i, n, false
		case n == best:
			tie = true
		}
	}
	return at, at >= 0 && !tie
}

var (
	negatedRx = regexp.MustCompile(`\b(no|not|dont|doesnt|cannot|cant|never|none|without|nein|nicht|kein\w*|nie|ohne|outside|ausserhalb|except|ausser)\b`)
	butRx     = regexp.MustCompile(`\b(but|however|although|aber|jedoch|allerdings)\b`)
)

func negated(n string) bool { return negatedRx.MatchString(n) }

// polarity is groupYes or groupNo for an option that starts with yes or no, also as a sentence or in two languages, -1
// for others. "Yes, but ..." says more than yes and is not one.
func polarity(o string) int {
	first, rest, _ := strings.Cut(o, " ")
	g := synonymGroup(first)
	if g != groupYes && g != groupNo || butRx.MatchString(rest) {
		return -1
	}
	return g
}

// names reports a short option that contains one of the words as a whole ("Remote - Germany").
func names(o string, words []string) bool {
	if len(strings.Fields(o)) > 5 || negated(o) {
		return false
	}
	for _, w := range words {
		if len(w) >= 3 && strings.Contains(" "+o+" ", " "+w+" ") {
			return true
		}
	}
	return false
}

func unique(norms []string, ok func(string) bool) (int, bool) {
	at := -1
	for i, o := range norms {
		if ok(o) {
			if at >= 0 {
				return -1, false
			}
			at = i
		}
	}
	return at, at >= 0
}

// overlap is the Jaccard similarity of the word sets of a and b.
func overlap(a, b string) float64 {
	wa, wb := strings.Fields(a), strings.Fields(b)
	if len(wa) == 0 || len(wb) == 0 {
		return 0
	}
	set := map[string]int{}
	for _, w := range wa {
		set[w] |= 1
	}
	for _, w := range wb {
		set[w] |= 2
	}
	both := 0
	for _, v := range set {
		if v == 3 {
			both++
		}
	}
	return float64(both) / float64(len(set))
}
