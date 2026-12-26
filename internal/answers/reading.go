package answers

import (
	"regexp"
	"slices"
	"strconv"
	"strings"

	"github.com/1xxn/getafjob/internal/platform/vocab"
)

// reading is a question taken apart once: every solver looks at the same normalized words.
type reading struct {
	q     Question
	label string   // words of the label: lower case, "ä" as "ae", single spaces
	ask   string   // words of the sentence that asks, without the explanations around it
	raw   string   // that sentence as written
	hint  string   // words of the hint
	opts  []string // words of the options
	asks  int      // number of sentences with a question mark
	de    bool     // written in German
}

// words normalizes a text for matching whole words with plain patterns.
func words(s string) string { return strings.TrimSpace(vocab.Normalize(foreign.Replace(s))) }

// foreign are letters the shared normalizer drops because they are no letter with an accent.
var foreign = strings.NewReplacer("ø", "o", "Ø", "o", "æ", "ae", "Æ", "ae", "ł", "l", "Ł", "l", "đ", "d", "ı", "i")

func read(q Question, language string) *reading {
	r := &reading{q: q, label: spelled(words(q.Label)), hint: spelled(words(q.Hint))}
	numbered := len(q.Options) > 1 && !slices.ContainsFunc(q.Options, func(o string) bool { return !listedRx.MatchString(o) })
	for _, o := range q.Options {
		if numbered { // "1. I am a citizen"
			o = listedRx.ReplaceAllString(o, "$1")
		}
		r.opts = append(r.opts, spelled(words(o)))
	}
	r.raw = q.Label
	for _, s := range sentences(q.Label) {
		if strings.Contains(s, "?") {
			r.asks++
			r.raw = s
		}
	}
	r.ask = spelled(words(r.raw))
	r.de = german(r.label+" "+r.hint, language)
	return r
}

// listedRx is an option with a number or letter in front.
var listedRx = regexp.MustCompile(`^\s*(?:\d|[A-Za-z])[.)]\s+(\S+\s+\S.*)$`)

// typos of words that decide what a question is about.
var typos = map[string]string{"locted": "located", "sposorship": "sponsorship", "sponsership": "sponsorship", "sponsorhip": "sponsorship", "sponsorhsip": "sponsorship",
	"autorisation": "authorisation", "autorization": "authorization", "authorizations": "authorization", "authorisations": "authorisation", "elegible": "eligible", "eligable": "eligible",
	"expierence": "experience", "experiance": "experience", "expirience": "experience", "experince": "experience", "availible": "available", "availabe": "available",
	"clearence": "clearance", "relocte": "relocate", "satus": "status", "sallary": "salary", "recieve": "receive", "compagny": "company", "posession": "possession", "deutschkentnisse": "deutschkenntnisse", "englischkentnisse": "englischkenntnisse", "deutschkenntnise": "deutschkenntnisse"}

func spelled(s string) string {
	ws := strings.Fields(s)
	changed := false
	for i, w := range ws {
		if t, ok := typos[w]; ok {
			ws[i], changed = t, true
		}
	}
	if !changed {
		return s
	}
	return strings.Join(ws, " ")
}

var (
	sentenceRx = regexp.MustCompile(`[.!:]\s+|[?\n]+\s*`)
	// abbrevRx: a full stop after these ends no sentence.
	abbrevRx = regexp.MustCompile(`(?i)(\b(e\.g|i\.e|z\.b|u\.s|u\.k|etc|incl|inkl|ca|bzw|min|max|mind|approx|no|nr|st|d\.h|vs|inc|ltd|co)|\b[a-z])$`)
)

// sentences splits a label where a sentence ends; the question mark stays with its sentence.
func sentences(s string) []string {
	var out []string
	from := 0
	for _, m := range sentenceRx.FindAllStringIndex(s, -1) {
		if s[m[0]] == '.' && abbrevRx.MatchString(s[from:m[0]]) {
			continue
		}
		if s[m[0]] != '?' && s[m[0]] != '\n' && strings.Count(s[from:m[0]], "(") > strings.Count(s[from:m[0]], ")") {
			continue // "(ie: employee or contractor)"
		}
		if t := strings.TrimSpace(s[from:m[1]]); t != "" {
			out = append(out, t)
		}
		from = m[1]
	}
	if t := strings.TrimSpace(s[from:]); t != "" {
		out = append(out, t)
	}
	return out
}

var (
	germanRx  = regexp.MustCompile(`\b(ich|du|falls|von|vom|wem|wurde\w*|dein\w*|dich|dir|sie|ihre?[nrms]?|ihnen|wir|uns|unser\w*|wie|wann|welche\w*|wo|woher|hast|haben|bist|sind|ist|und|oder|fuer|mit|der|die|das|den|dem|ein|eine[nrms]?|zum|zur|ab|bitte|nicht|\w+kenntnisse|\w+vorstellung(en)?|\w+frist|\w+erfahrung|verfuegbar\w*|standorte?|bundesland|kanton|wohnort|geburtsdatum|staatsangehoerigkeit|anrede|gehalt\w*|gehaelter|strasse|hausnummer|plz|postleitzahl|sprachlevel|gewuenscht\w*|bevorzugt\w*|umzugsbereitschaft|bruttojahresgehalt|abschluss|bildungsabschluss|reisebereitschaft|vorname|nachname|geschlecht|telefon\w*|fruehst\w*|fuehrerschein|arbeitserlaubnis)\b`)
	englishRx = regexp.MustCompile(`\b(the|you|your|what|when|which|where|how|do|does|are|is|have|has|will|would|can|please|and|or|for|with|from|to|of|in the|location|salary|notice|start|date|name|level|years?|experience|current|expected|desired|earliest|available|availability|preferred|gender|country)\b`)
)

// german reports whether a question is written in German; with no sign either way the application's language counts.
func german(text, language string) bool {
	de, en := len(germanRx.FindAllString(text, -1)), len(englishRx.FindAllString(text, -1))
	if de == en {
		return language == "de"
	}
	return de > en
}

// say picks the wording in the language of the question.
func (r *reading) say(en, de string) string {
	if r.de {
		return de
	}
	return en
}

// free reports a field that takes any text.
func (r *reading) free() bool {
	return !r.q.Choice() && !r.box()
}

// box reports a single checkbox.
func (r *reading) box() bool {
	return r.q.Input == "checkbox" || r.q.Input == "aria_checkbox" || r.q.Input == "aria_radio"
}

// Yes and no in the languages forms use, as the first words of an option.
var (
	yesOptRx = regexp.MustCompile(`^(yes|yep|yeah|ya+s+|ja|kyllae|tak|si|sim|oui|da|indeed|true|wahr|i do|i am|i have|i will|i can|absolutely|definitely|sure|required|needed|necessary|erforderlich|noetig)\b`)
	noOptRx  = regexp.MustCompile(`^(no|nope|nein|nee|nej|nei|ei|nao|non|not|never|false|falsch|nie|noch nicht|noch nie|unfortunately no|leider nein|nu|please no|i do not|i am not|i have not|i have never|i will not|i can not|i cannot|i was never|i don t|i have no|neither|nicht|bisher (noch )?nicht|ich habe keine?|ich bin nicht|kein\w*)\b`)
	// openOptRx marks options that say neither: not applicable, undecided, no statement.
	openOptRx = regexp.MustCompile(`^(n a|na|none|not (applicable|sure|listed)|no (selection|answer|preference|statement)|prefer not.*|not to (say|disclose).*|i (don t|do not) (wish|want) to .*|i prefer .*|i m not sure.*|i am (not sure|unsure).*|nicht zutreffend|keine angabe|unsure|other.*|sonstige.*|andere.*)$`)
)

// stance is what an option says to a yes/no question: 1 yes, -1 no, 0 neither.
func stance(opt string) int {
	switch {
	case openOptRx.MatchString(opt):
		return 0
	case noOptRx.MatchString(opt):
		return -1
	case yesOptRx.MatchString(opt):
		return 1
	}
	return 0
}

// polar reports a question whose options say yes and no.
func (r *reading) polar() bool {
	yes, no := false, false
	for _, o := range r.opts {
		yes, no = yes || stance(o) > 0, no || stance(o) < 0
	}
	return yes && no
}

// openAskRx starts a question that yes and no do not answer.
var openAskRx = regexp.MustCompile(`^(how|what|which|where|when|who|whom|why|since when|until when|wie|was (ist|sind|war|hast|hat|kannst|koennen|moechtest|willst|macht|sollen|muss)|welche\w*|wo|wann|wer|warum|wieso|seit wann|bis wann)\b`)

// yesNo writes yes or no the way the question takes it: the only option that says it, or the word itself. An option
// that says more than that ("No, but I will relocate") counts only where the caller can vouch for the rest (long).
func (r *reading) yesNo(yes, long bool) (string, bool) {
	switch {
	case r.box():
		return "Yes", yes // an unticked box is no answer
	case !r.q.Choice():
		if r.q.Input == "date" || r.q.Input == "file" || openAskRx.MatchString(r.ask) {
			return "", false
		}
		if yes {
			return r.say("Yes", "Ja"), true
		}
		return r.say("No", "Nein"), true
	}
	want, found := -1, -1
	if yes {
		want = 1
	}
	if !r.polar() {
		return "", false
	}
	for i, o := range r.opts {
		if stance(o) != want {
			continue
		}
		if found >= 0 && r.opts[found] != o { // some forms list an option twice
			return "", false
		}
		found = i
	}
	if found < 0 || !long && len(strings.Fields(r.opts[found])) > 4 && !r.twoSided() {
		return "", false
	}
	return r.q.Options[found], true
}

// only returns the single option that passes, if there is exactly one.
func (r *reading) only(match func(i int, opt string) bool) (string, bool) {
	found := -1
	for i, o := range r.opts {
		if !match(i, o) {
			continue
		}
		if found >= 0 && r.opts[found] != o {
			return "", false
		}
		found = i
	}
	if found < 0 {
		return "", false
	}
	return r.q.Options[found], true
}

// other returns the option for everything that is not listed.
func (r *reading) other() (string, bool) {
	return r.only(func(_ int, o string) bool { return otherRx.MatchString(o) })
}

var otherRx = regexp.MustCompile(`^(others?|other (please specify|channel|source|online source)|others? .{0,30}|not listed|none of the (above|listed)|sonstige\w*|sonstiger? .{0,20}|andere\w*|anders|autres?( \w+)?|altr[oi]|otr[oa]s?|outr[oa]s?|andet|annet|annat|inn[ey]|altele|altul|rest of world|anderer kanal|keine?s? der genannten.*)$`)

var numberWords = map[string]float64{"one": 1, "two": 2, "three": 3, "four": 4, "five": 5, "six": 6, "seven": 7,
	"eight": 8, "nine": 9, "ten": 10, "ein": 1, "einen": 1, "eine": 1, "einem": 1, "zwei": 2, "drei": 3, "vier": 4, "fuenf": 5,
	"sechs": 6, "sieben": 7, "acht": 8, "neun": 9, "zehn": 10, "once": 1, "twice": 2, "einmal": 1, "zweimal": 2, "dreimal": 3}

// number reads a number in digits or as a word.
func number(s string) (float64, bool) {
	s = strings.ToLower(strings.TrimSpace(s))
	if n, ok := numberWords[s]; ok {
		return n, true
	}
	n, err := strconv.ParseFloat(strings.ReplaceAll(s, ",", "."), 64)
	return n, err == nil
}

// span is a range of numbers; hiOpen excludes the upper end, loOpen the lower one.
type span struct {
	lo, hi         float64
	loOpen, hiOpen bool
}

const endless = 1e12

func (s span) has(v float64) bool {
	return (v > s.lo || !s.loOpen && v == s.lo) && (v < s.hi || !s.hiOpen && v == s.hi)
}

var (
	rangeRx = regexp.MustCompile(`^\D*?(\d+(?:[.,]\d+)?)\s*%?\s*(?:-|–|—|to|bis|and|und|a)\s*\D{0,3}?(\d+(?:[.,]\d+)?)`)
	belowRx = regexp.MustCompile(`(?i)(<|less than|under|below|up to|unter|weniger als|bis zu|fewer than|at most|or less|or fewer|oder weniger|und weniger)`)
	aboveRx = regexp.MustCompile(`(?i)(>|\+|more than|over|above|mehr als|ueber|über|at least|mindestens|or more|or over|and more|oder mehr|und mehr|or above|or higher|ab )`)
	digitRx = regexp.MustCompile(`\d+(?:[.,]\d+)?`)
)

// parseSpan reads the numbers of an option: "3-5 years", "less than 2", "10+", "5 years or more", "2".
func parseSpan(opt string) (span, bool) {
	if m := rangeRx.FindStringSubmatch(opt); m != nil {
		lo, _ := number(m[1])
		hi, _ := number(m[2])
		if lo > hi {
			return span{}, false
		}
		return span{lo: lo, hi: hi}, true
	}
	ns := digitRx.FindAllString(opt, -1)
	if len(ns) != 1 {
		return span{}, false
	}
	n, _ := number(ns[0])
	low := strings.ToLower(opt)
	switch {
	case belowRx.MatchString(low):
		inclusive := strings.Contains(low, "or ") || strings.Contains(low, "oder ") || strings.Contains(low, "up to") ||
			strings.Contains(low, "bis zu") || strings.Contains(low, "at most")
		return span{lo: 0, hi: n, hiOpen: !inclusive}, true
	case aboveRx.MatchString(low):
		strict := strings.Contains(low, ">") || strings.Contains(low, "more than") || strings.Contains(low, "over ") ||
			strings.Contains(low, "mehr als") || strings.Contains(low, "über") || strings.Contains(low, "above ")
		if strings.Contains(low, "or more") || strings.Contains(low, "or over") || strings.Contains(low, "oder mehr") {
			strict = false
		}
		return span{lo: n, hi: endless, loOpen: strict}, true
	}
	return span{lo: n, hi: n}, true
}

// pickSpan returns the one option whose range holds v. Ranges that share an end ("1-3", "3-5") give it to the upper
// one; whole-number ranges with a gap ("2-4", "5-7") reach up to the next.
func (r *reading) pickSpan(v float64, parse func(string) (span, bool)) (string, bool) {
	type at struct {
		span
		i int
	}
	var all []at
	for i, o := range r.q.Options {
		if s, ok := parse(o); ok {
			all = append(all, at{s, i})
		}
	}
	if len(all) < 2 {
		return "", false
	}
	slices.SortStableFunc(all, func(a, b at) int {
		if a.lo != b.lo {
			if a.lo < b.lo {
				return -1
			}
			return 1
		}
		if a.hi < b.hi {
			return -1
		}
		return 1
	})
	for i := range all[:len(all)-1] {
		next := all[i+1]
		if gap := next.lo - all[i].hi; gap >= 0 && gap <= 1 && !next.loOpen {
			all[i].hi, all[i].hiOpen = next.lo, true
		}
	}
	found := -1
	for _, a := range all {
		if a.has(v) {
			if found >= 0 {
				return "", false
			}
			found = a.i
		}
	}
	if found < 0 {
		return "", false
	}
	return r.q.Options[found], true
}
