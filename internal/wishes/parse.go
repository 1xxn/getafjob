package wishes

import (
	"regexp"
	"strconv"
	"strings"
	"time"
	"unicode"

	"golang.org/x/text/unicode/norm"
)

// maxText bounds a wish; people write a line or two.
const maxText = 1000

// Options for Parse.
type Options struct {
	Now time.Time // in the user's time zone, for "until Monday"
	// Fresh: the text describes the whole search (setup), so titles and places replace what is there.
	Fresh bool
}

// text is a wish in its folded form with the way back to what the user wrote.
type text struct {
	raw    string
	folded string
	at     []int // for each byte of folded the offset in raw
}

var foldRunes = map[rune]string{'ä': "ae", 'ö': "oe", 'ü': "ue", 'ß': "ss", '’': "'", '‘': "'", '“': `"`, '”': `"`, '„': `"`, '–': "-", '—': "-", '\u00a0': " "}

func read(s string) text {
	if len(s) > maxText {
		s = strings.ToValidUTF8(s[:maxText], "")
	}
	t := text{raw: s}
	var b strings.Builder
	for i, r := range s {
		r = unicode.ToLower(r)
		f, ok := foldRunes[r]
		if !ok {
			f = strings.Map(func(r rune) rune {
				if unicode.Is(unicode.Mn, r) || r > unicode.MaxASCII && r != '€' {
					return -1
				}
				return r
			}, norm.NFKD.String(string(r)))
		}
		b.WriteString(f)
		for range len(f) {
			t.at = append(t.at, i)
		}
	}
	t.folded, t.at = b.String(), append(t.at, len(s))
	return t
}

func fold(s string) string { return read(s).folded }

// part is a stretch of the text by its folded offsets.
type part struct{ from, to int }

func (t text) of(p part) string { return t.folded[p.from:p.to] }

// said is a stretch as the user wrote it.
func (t text) said(p part) string {
	return strings.TrimRight(strings.TrimLeft(t.raw[t.at[p.from]:t.at[p.to]], " \t\n,;:!?-–\"'()"), " \t\n.,;:!?-–\"'()")
}

// blank takes a stretch out, so that later rules do not see it. It leaves a border behind.
func (t *text) blank(p part) {
	t.folded = t.folded[:p.from] + "|" + strings.Repeat(" ", max(0, p.to-p.from-1)) + t.folded[p.to:]
}

const (
	atMost  = `(?:(?:hoechstens|maximal|max\.?|bis zu|nicht mehr als|nur|at most|up to|no more than|not more than|maximum(?: of)?|only|lieber nur) )?`
	numWord = `(\d{1,3}|kein\w{0,2}|null|ein\w{0,2}|zwei|drei|vier|fuenf|sechs|zehn|zwanzig|zero|no|one|two|three|four|five|six|ten|twenty)`
)

var numbers = map[string]int{"null": 0, "zero": 0, "no": 0, "ein": 1, "eine": 1, "einen": 1, "einem": 1, "one": 1, "zwei": 2, "two": 2, "drei": 3, "three": 3,
	"vier": 4, "four": 4, "fuenf": 5, "five": 5, "sechs": 6, "six": 6, "zehn": 10, "ten": 10, "zwanzig": 20, "twenty": 20}

func count(s string) (int, bool) {
	if strings.HasPrefix(s, "kein") {
		return 0, true
	}
	if n, ok := numbers[s]; ok {
		return n, true
	}
	n, err := strconv.Atoi(s)
	return n, err == nil
}

// Whole phrases that hold a number come first: what they say is taken out of the text before the rest is read.
var (
	salaryRx = regexp.MustCompile(`((?:\b(?:ab|mindestens|mind\.?|min\.?|wenigstens|nichts unter|nothing (?:below|under)|nicht unter|nicht weniger als|ueber|mehr als|at least|minimum|from|over|above|more than|not below|not under|not less than|no less than|mindestgehalt|wunschgehalt|gehalt|salary|pay|verdienst|von|of|is|sind)[ :]*)*)` +
		`(eur ?|euro ?|€ ?|\$ ?)?(\d{1,3}(?:[.,' ]\d{3})+|\d{4,6}|\d{2,3})(?:,-)? ?(k|t€|tsd\.?|tausend|thousand|teur)?( ?(?:-|bis|to) ?\d{2,3}(?:[., ]?\d{3})? ?(?:k|t€|tsd\.?|tausend)?)? ?(€|euro?s?|\$|usd)?\b? ?((?:brutto|gross|gehalt|salary)? ?(?:im jahr|pro jahr|per year|a year|an? annum|per annum|jaehrlich|yearly|jahresgehalt|p\.? ?a\.?|im monat|pro monat|monatlich|per month|a month|monthly|brutto|gross)?)`)
	anySalaryRx = regexp.MustCompile(`\b(?:gehalt|salary|pay|verdienst)[^,.;]{0,12}\b(?:egal|does ?n.?t matter|not important|unwichtig|any)\b|\b(?:any|egal welches) (?:salary|gehalt)\b|\b(?:kein\w*|no|cancel|remove|without|ohne) (?:the |a |das )?(?:gehaltslimit|mindestgehalt|gehaltsgrenze|salary limit|minimum salary|salary minimum)\b`)
	homeRx      = regexp.MustCompile(`\b(?:home ?-?office|remote):? (?:mindestens |at least |min\.? )?` + numWord + ` ?(?:tage?n?|days?)(?: (?:pro|die|in der|a|per) (?:woche|week))?|\b(?:mindestens |at least )?` + numWord + ` ?(?:tage?n?|days?)(?: (?:pro|die|in der|a|per) (?:woche|week))? (?:home ?-?office|remote|from home)\b`)
	travelOkRx  = regexp.MustCompile(`\b(?:reisen|travel\w*) (?:ist |sind |is |are )?(?:auch )?(?:ok|okay|fine|egal|kein problem|no problem)\b`)
	officeRx    = regexp.MustCompile(atMost + numWord + ` ?(?:-?mal|x|tage?n?|days?)?(?: (?:pro|die|in der|a|per|each) (?:woche|week))? (?:im |in the |in |at the |ins? |vor )?(?:buero|office|ort|on[ -]?site|praesenz)\b(?: (?:pro|die|in der|a|per|each) (?:woche|week))?(?: (?:at most|maximum|max|hoechstens|maximal))?`)
	office2Rx   = regexp.MustCompile(`\b(?:buero|office|praesenz|vor ort|on-?site):? ` + atMost + numWord + ` ?(?:-?mal|x|tage?n?|days?)(?: (?:pro|die|in der|a|per|each) (?:woche|week))?`)
	travelRx    = regexp.MustCompile(atMost + `(\d{1,3}) ?(?:%|prozent|percent) ?(?:an |of |the )?(?:dienst|geschaefts|business )?(?:reise\w*|travel\w*|time travel\w*)|\b(?:reise\w*|travel\w*):? ` + atMost + `(\d{1,3}) ?(?:%|prozent|percent)`)
	noTravelRx  = regexp.MustCompile(`\b(?:keine?n?|ohne|no|without|not?|nicht) (?:viele? |much |business )?(?:dienst|geschaefts)?(?:reise\w*|reisen|travel\w*)\b`)
	perDayRx    = regexp.MustCompile(atMost + numWord + ` ?(?:bewerbungen|bewerbung|applications?|stueck|jobs|stellen)? ?(?:am tag|pro tag|per day|a day|each day|every day|taeglich|daily|jeden tag)\b`)
	radiusRx    = regexp.MustCompile(`\b(?:im |in |within |bis zu |up to |max\.? )?(?:umkreis (?:von )?|einem umkreis von |a radius of )?(\d{1,3}) ?(?:km|kilometers?|kilometern?)(?: (?:umkreis|radius))? ?(?:rund um|um|around|of|from|von|near)? ?`)
	pauseRx     = regexp.MustCompile(`^(?:bitte |please |jetzt |now )*(?:(?:mach|mache|make|take|have)? ?(?:mal )?(?:eine |a |an )?(?:pause|break)|pausier\w*|stopp?\w*|anhalten|halt(?:e)? an|hoer auf|hold(?: on)?|warte|wait)(?: (?:everything|alles|bitte|applying|bewerben|dich zu bewerben|mit (?:den |allen )?bewerbungen|(?:all )?applications|for now|erstmal|vorerst|machen))*(?: (?:bis|until|till|fuer|for) (.+))?$`)
	resumeRx    = regexp.MustCompile(`^(?:bitte |please )*(?:(?:mach|mache|geh)? ?weiter(?:machen)?|resume|continue|go on|keep going|unpause|start(?:e)?(?: again| wieder)?|wieder (?:anfangen|starten|bewerben)|leg wieder los|(?:pause|break) (?:beenden|over|vorbei))(?: (?:please|bitte|applying|bewerben))*$`)
)

var weekdays = map[string]time.Weekday{"montag": 1, "monday": 1, "dienstag": 2, "tuesday": 2, "mittwoch": 3, "wednesday": 3, "donnerstag": 4, "thursday": 4,
	"freitag": 5, "friday": 5, "samstag": 6, "sonnabend": 6, "saturday": 6, "sonntag": 0, "sunday": 0}

var months = map[string]time.Month{"januar": 1, "january": 1, "februar": 2, "february": 2, "maerz": 3, "march": 3, "april": 4, "mai": 5, "may": 5, "juni": 6, "june": 6,
	"juli": 7, "july": 7, "august": 8, "september": 9, "oktober": 10, "october": 10, "november": 11, "dezember": 12, "december": 12}

var (
	spanRx = regexp.MustCompile(`^(\d{1,2}|ein\w{0,2}|an?|one|zwei|two|drei|three|vier|four) (tage?n?|days?|wochen?|weeks?|monate?n?|months?)$`)
	isoRx  = regexp.MustCompile(`^(\d{4})-(\d{1,2})-(\d{1,2})$`)
	deRx   = regexp.MustCompile(`^(\d{1,2})\. ?(\d{1,2})\.? ?(\d{4})?$`)
	dayRx  = regexp.MustCompile(`^(?:zum |the )?(\d{1,2})(?:\.|st|nd|rd|th)? (?:of )?([a-z]+)$|^(?:zum )?([a-z]+) (\d{1,2})(?:st|nd|rd|th)?$`)
)

// until reads the end of a pause: the morning of a day.
func until(s string, now time.Time) (time.Time, bool) {
	s = strings.TrimSpace(strings.TrimPrefix(strings.TrimPrefix(strings.Trim(s, " .!"), "naechsten "), "next "))
	day := time.Date(now.Year(), now.Month(), now.Day(), 6, 0, 0, 0, now.Location())
	if wd, ok := weekdays[s]; ok {
		n := (int(wd) - int(day.Weekday()) + 7) % 7
		if n == 0 {
			n = 7
		}
		return day.AddDate(0, 0, n), true
	}
	date := func(y, m, d int) (time.Time, bool) {
		if y == 0 {
			y = now.Year()
		}
		t := time.Date(y, time.Month(m), d, 6, 0, 0, 0, now.Location())
		if t.Day() != d || m < 1 || m > 12 {
			return time.Time{}, false
		}
		if t.Before(now) {
			t = t.AddDate(1, 0, 0)
		}
		return t, true
	}
	num := func(s string) int { n, _ := strconv.Atoi(s); return n }
	switch s {
	case "morgen", "tomorrow":
		return day.AddDate(0, 0, 1), true
	case "uebermorgen":
		return day.AddDate(0, 0, 2), true
	case "naechste woche", "week":
		return until("montag", now)
	case "naechsten monat", "naechster monat", "month":
		return time.Date(now.Year(), now.Month()+1, 1, 6, 0, 0, 0, now.Location()), true
	}
	if m, ok := months[s]; ok {
		return date(0, int(m), 1)
	}
	if m := spanRx.FindStringSubmatch(s); m != nil {
		n, ok := count(m[1])
		if m[1] == "a" || m[1] == "an" {
			n, ok = 1, true
		}
		switch {
		case !ok:
			return time.Time{}, false
		case strings.HasPrefix(m[2], "t"), strings.HasPrefix(m[2], "d"):
			return day.AddDate(0, 0, n), true
		case strings.HasPrefix(m[2], "w"):
			return day.AddDate(0, 0, 7*n), true
		}
		return day.AddDate(0, n, 0), true
	}
	if m := isoRx.FindStringSubmatch(s); m != nil {
		return date(num(m[1]), num(m[2]), num(m[3]))
	}
	if m := deRx.FindStringSubmatch(s); m != nil {
		return date(num(m[3]), num(m[2]), num(m[1]))
	}
	if m := dayRx.FindStringSubmatch(s); m != nil {
		if mo, ok := months[m[2]]; ok {
			return date(0, int(mo), num(m[1]))
		}
		if mo, ok := months[m[3]]; ok {
			return date(0, int(mo), num(m[4]))
		}
	}
	return time.Time{}, false
}

// numbersIn takes the phrases with numbers out of the text.
func numbersIn(t *text) []Change {
	var out []Change
	each := func(rx *regexp.Regexp, f func(m []string) bool) {
		for {
			ok := false
			for _, at := range rx.FindAllStringSubmatchIndex(t.folded, -1) {
				m := make([]string, len(at)/2)
				for i := range m {
					if at[2*i] >= 0 {
						m[i] = t.folded[at[2*i]:at[2*i+1]]
					}
				}
				if f(m) {
					t.blank(part{at[0], at[1]})
					ok = true
					break
				}
			}
			if !ok {
				return
			}
		}
	}
	each(anySalaryRx, func([]string) bool { out = append(out, Change{Field: MinSalary, Op: Off}); return true })
	days := func(m []string) bool {
		n, ok := count(m[1])
		if !ok || n > 5 {
			return false
		}
		out = append(out, Change{Field: OfficeDays, Op: Set, N: n})
		return true
	}
	each(homeRx, func(m []string) bool {
		n, ok := count(m[1] + m[2])
		if !ok || n < 1 || n > 5 {
			return false
		}
		out = append(out, Change{Field: OfficeDays, Op: Set, N: 5 - n}, Change{Field: Remote, Op: Set})
		return true
	})
	each(travelOkRx, func([]string) bool { out = append(out, Change{Field: Travel, Op: Off}); return true })
	each(officeRx, days)
	each(office2Rx, days)
	each(noTravelRx, func([]string) bool { out = append(out, Change{Field: Travel, Op: Set}); return true })
	each(travelRx, func(m []string) bool {
		n, _ := strconv.Atoi(m[1] + m[2])
		if n > 100 {
			return false
		}
		out = append(out, Change{Field: Travel, Op: Set, N: n})
		return true
	})
	each(perDayRx, func(m []string) bool {
		n, ok := count(m[1])
		if !ok || n < 1 {
			return false
		}
		out = append(out, Change{Field: PerDay, Op: Set, N: n})
		return true
	})
	each(salaryRx, func(m []string) bool {
		n, ok := salary(m)
		if ok {
			out = append(out, Change{Field: MinSalary, Op: Set, N: n})
		}
		return ok
	})
	return out
}

// salary turns a match of salaryRx into a yearly amount. A bare number needs something that makes it money.
func salary(m []string) (int, bool) {
	digits := strings.Map(func(r rune) rune {
		if r < '0' || r > '9' {
			return -1
		}
		return r
	}, m[3])
	n, err := strconv.Atoi(digits)
	if err != nil {
		return 0, false
	}
	money := m[2] != "" || m[6] != "" || strings.ContainsAny(m[1], "gsv") && regexp.MustCompile(`gehalt|salary|pay|verdienst`).MatchString(m[1])
	thousands := m[4] != "" || len(digits) < 4 && regexp.MustCompile(`k|t€|tsd|tausend`).MatchString(m[5])
	switch {
	case thousands && n < 1000:
		n, money = n*1000, true
	case len(digits) >= 5:
		money = true
	}
	if regexp.MustCompile(`monat|month`).MatchString(m[7]) {
		n, money = n*12, true
	}
	return n, money && n >= 10_000 && n <= 1_000_000
}
