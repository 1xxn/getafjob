package executor

import (
	"math"
	"regexp"
	"strconv"
	"strings"
)

// span is a number or a range of numbers with a unit, as "5-10 years", "80k" or "less than 2 weeks" state it.
type span struct {
	lo, hi float64
	// kind: "time" (in days), "money" (per currency unit), "percent" or "" for a bare number.
	kind string
	// years: the time was given in years, which a bare number of years may meet.
	years bool
	// openLo, openHi: the bound itself does not belong to the range ("under 2").
	openLo, openHi bool
}

var (
	bracketRx = regexp.MustCompile(`\([^()]*\)|\[[^\[\]]*\]`)
	numberRx  = regexp.MustCompile(`\d+(?:[.,\x{00a0}\x{202f}' ]\d{3})+(?:[.,]\d{1,2})?|\d+(?:[.,]\d+)?`)
	thousands = regexp.MustCompile(`[.,\x{00a0}\x{202f}' ](\d{3})`)
	kiloRx    = regexp.MustCompile(`^\s*(k|tsd|t€|tausend)\b`)
	moneyRx   = regexp.MustCompile(`[€$£]|\b(eur|euros?|usd|gbp|chf|dollars?|franken|pln|sek|nok|dkk)\b`)
	yearRx    = regexp.MustCompile(`\b(years?|yrs?|jahre?n?|yoe)\b`)
	monthRx   = regexp.MustCompile(`\b(months?|monate?n?)\b`)
	weekRx    = regexp.MustCompile(`\b(weeks?|wochen?)\b`)
	dayRx     = regexp.MustCompile(`\b(days?|tage?n?)\b`)
	belowRx   = regexp.MustCompile(`<|\b(less than|under|below|fewer than|weniger als|unter)\b`)
	upToRx    = regexp.MustCompile(`≤|\b(up to|at most|maximum|max|bis zu|bis|hoechstens|or less|or fewer|oder weniger|and below)\b`)
	aboveRx   = regexp.MustCompile(`>|\b(more than|over|above|greater than|mehr als|ueber|laenger als|longer than)\b`)
	fromRx    = regexp.MustCompile(`≥|\+|\b(at least|minimum|min|from|ab|mindestens|or more|oder mehr|and more|und mehr|and above|plus|or longer|and over)\b`)
	nowRx     = regexp.MustCompile(`^(no notice( period)?|none|immediate(ly)?|available immediately|immediately available|immediate availability|keine|keine kuendigungsfrist|sofort|ab sofort|asap)$`)
	// spanWords are the words that may stand next to the numbers; any other word makes it no plain quantity.
	spanWords = regexp.MustCompile(`^(k|tsd|t|tausend|eur|euros?|usd|gbp|chf|dollars?|franken|pln|sek|nok|dkk|years?|yrs?|jahre?n?|yoe|months?|monate?n?|weeks?|wochen?|days?|tage?n?|less|than|under|below|fewer|weniger|als|unter|` +
		`up|to|at|most|maximum|max|bis|zu|hoechstens|or|oder|and|und|more|over|above|greater|mehr|ueber|laenger|longer|least|minimum|min|from|ab|mindestens|plus|between|zwischen|of|von|experience|erfahrung|berufserfahrung|notice|period|` +
		`kuendigungsfrist|per|pro|year|annum|p|a|jahr|gross|brutto|annual|annually|percent|prozent|the|time|zum|monatsende|quartalsende|ende|end|month)$`)
)

// readSpan reads a quantity; ok is false for anything that says more than a quantity.
func readSpan(s string) (span, bool) {
	low := strings.ToLower(umlauts.Replace(bracketRx.ReplaceAllString(s, " ")))
	if nowRx.MatchString(normalize(low)) {
		return span{kind: "time"}, true
	}
	var nums []float64
	kilo := false
	for _, m := range numberRx.FindAllStringIndex(low, 3) {
		n, err := strconv.ParseFloat(strings.ReplaceAll(thousands.ReplaceAllString(low[m[0]:m[1]], "$1"), ",", "."), 64)
		if err != nil {
			return span{}, false
		}
		if kiloRx.MatchString(low[m[1]:]) {
			n, kilo = n*1000, true
		}
		nums = append(nums, n)
	}
	if len(nums) == 0 || len(nums) > 2 {
		return span{}, false
	}
	if len(nums) == 2 && kilo && nums[0] < 1000 && nums[1] >= 1000 { // "70-80k"
		nums[0] *= 1000
	}
	for _, w := range strings.Fields(normalize(numberRx.ReplaceAllString(low, " "))) {
		if !spanWords.MatchString(w) {
			return span{}, false
		}
	}
	out := span{lo: nums[0], hi: nums[len(nums)-1]}
	if out.hi < out.lo {
		return span{}, false
	}
	words := normalizeKeep(low)
	if len(nums) == 1 {
		switch {
		case belowRx.MatchString(words):
			out.lo, out.openHi = 0, true
		case upToRx.MatchString(words):
			out.lo = 0
		case aboveRx.MatchString(words):
			out.hi, out.openLo = math.Inf(1), true
		case fromRx.MatchString(words):
			out.hi = math.Inf(1)
		}
	} else if aboveRx.MatchString(words) { // "over 90,000 to 100,000"
		out.openLo = true
	}
	unit := 0.0
	switch {
	case moneyRx.MatchString(low):
		out.kind = "money"
	case strings.Contains(low, "%") || strings.Contains(low, "percent") || strings.Contains(low, "prozent"):
		out.kind = "percent"
	case dayRx.MatchString(low):
		out.kind, unit = "time", 1
	case weekRx.MatchString(low):
		out.kind, unit = "time", 7
	case monthRx.MatchString(low):
		out.kind, unit = "time", 30
	case yearRx.MatchString(low):
		out.kind, unit, out.years = "time", 365, true
	}
	if unit > 0 {
		out.lo, out.hi = out.lo*unit, out.hi*unit
	}
	return out, true
}

// normalizeKeep folds umlauts but keeps the signs that bound a range.
func normalizeKeep(s string) string { return strings.Join(strings.Fields(s), " ") }

// holds reports whether the option's range contains the wanted quantity.
func (o span) holds(w span) bool {
	if w.kind != o.kind {
		switch {
		case w.kind == "" && o.years: // "8" for "5-10 years"
			w.lo, w.hi = w.lo*365, w.hi*365
		case w.kind == "" && o.kind == "money" && w.lo >= 1000, w.kind == "money" && o.kind == "" && o.hi >= 1000,
			w.kind == "" && o.kind == "percent":
		case w.years && o.kind == "":
			o.lo, o.hi = o.lo*365, o.hi*365
		default:
			return false
		}
	}
	return (w.lo > o.lo || w.lo == o.lo && !o.openLo) && (w.hi < o.hi || w.hi == o.hi && (!o.openHi || math.IsInf(o.hi, 1)))
}

// quantity finds the only option whose range contains a wanted number. handled is true when the value is a quantity,
// so that no comparison by words takes "5 years" for "5 weeks".
func quantity(want string, options []string) (at int, ok, handled bool) {
	w, isSpan := readSpan(want)
	if !isSpan {
		return -1, false, false
	}
	at = -1
	for i, o := range options {
		s, isSpan := readSpan(o)
		if !isSpan || !s.holds(w) {
			continue
		}
		if at >= 0 { // two ranges share the bound
			return -1, false, true
		}
		at = i
	}
	return at, at >= 0, true
}

// Language levels from A1 (1) to C2 (6); 7 is a native speaker.
var (
	atLeastRx  = regexp.MustCompile(`\b(or (higher|above|better)|and above|oder (hoeher|besser)|mindestens|at least)\b|[abc][12]\+`)
	atMostRx   = regexp.MustCompile(`\b(or (lower|below|less)|below|oder (niedriger|weniger|schlechter)|unter)\b`)
	cefrRx     = regexp.MustCompile(`\b([abc][12])\b`)
	levelWords = []struct {
		rx     *regexp.Regexp
		lo, hi int
	}{
		{regexp.MustCompile(`\b(near native|native like|annaehernd muttersprach\w*)\b`), 6, 6},
		{regexp.MustCompile(`\b(native|muttersprach\w*|mother tongue|bilingual|zweisprachig|first language)\b`), 7, 7},
		{regexp.MustCompile(`\b(upper intermediate)\b`), 4, 4},
		{regexp.MustCompile(`\b(lower intermediate|pre intermediate)\b`), 3, 3},
		{regexp.MustCompile(`\b(fluent\w*|fliessend\w*|proficient|proficiency|verhandlungssicher\w*|business fluent|full professional|advanced|fortgeschritten\w*|sehr gut\w*|expert)\b`), 5, 6},
		{regexp.MustCompile(`\b(intermediate|conversational|mittel\w*|konversations\w*|gute kenntnisse|gut|good|limited working)\b`), 3, 4},
		{regexp.MustCompile(`\b(basic\w*|beginner|elementary|grundkenntnisse|anfaenger\w*|grundlagen)\b`), 1, 2},
		{regexp.MustCompile(`^(none|no knowledge|keine|keine kenntnisse|not at all)$`), 0, 0},
	}
)

func readLevel(s string) (lo, hi int, ok bool) {
	n := normalize(s)
	if codes := cefrRx.FindAllString(n, -1); len(codes) > 0 {
		lo, hi = 9, 0
		for _, c := range codes {
			v := int(c[0]-'a')*2 + int(c[1]-'0')
			lo, hi = min(lo, v), max(hi, v)
		}
		low := strings.ToLower(s)
		if levelWords[1].rx.MatchString(n) || atLeastRx.MatchString(n) || atLeastRx.MatchString(low) { // "C2 / native", "C1 or higher"
			hi = 7
		}
		if atMostRx.MatchString(n) {
			lo = 0
		}
		return lo, hi, true
	}
	if len(strings.Fields(n)) > 8 {
		return 0, 0, false
	}
	for _, l := range levelWords {
		if l.rx.MatchString(n) {
			return l.lo, l.hi, true
		}
	}
	return 0, 0, false
}

// level finds the only option whose language level includes the wanted one.
func level(want string, options []string) (at int, ok, handled bool) {
	lo, hi, isLevel := readLevel(want)
	if !isLevel || len(strings.Fields(want)) > 4 {
		return -1, false, false
	}
	at = -1
	levels := 0
	for i, o := range options {
		l, h, isLevel := readLevel(o)
		if !isLevel {
			continue
		}
		levels++
		if l > lo || h < hi {
			continue
		}
		if at >= 0 {
			return -1, false, true
		}
		at = i
	}
	if levels < 2 {
		return -1, false, false
	}
	return at, at >= 0, true
}
