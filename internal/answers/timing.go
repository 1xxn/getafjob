package answers

import (
	"math"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"
)

var (
	noticeRx = regexp.MustCompile(`\b(notice( period)?|kuendigungsfrist\w*)\b`)
	startRx  = regexp.MustCompile(`\b((earliest|preferred|desired|possible|available|expected|planned) .{0,30}(start\w*|join\w*|availability|date|month)|start(ing)? date|earliest (availability|date|month)|available (from|to start|to begin|start)|date available|` +
		`(when|how soon) .{0,60}\b(start|begin|join|available|availability|commence)|availability( to start)?$|^availability|what s? ?(is )?your availability|first (possible )?(working )?day|erster arbeitstag|^(are you )?(immediately available|available (immediately|now|right away))|sofort verfuegbar|date .{0,30}\b(join|start|begin)|starttermin\w*|startdatum|eintritt\w*|verfuegbar ab|verfuegbarkeit|(fruehest|ehest)\w* .{0,30}(start\w*|eintritt\w*|termin|datum)|fruehst\w* .{0,30}(start\w*|eintritt\w*|termin|datum)|(ab )?wann .{0,60}\b(starten|anfangen|beginnen|antreten|verfuegbar|eintreten)|moeglicher start|start a new|(can|could|able to|available to)( you)? (start|begin|join)( work| working)?( with us)? (on|by|in|within|immediately|before|as soon|right away|at once)|(kannst|koenntest) du .{0,40}\b(anfangen|starten|beginnen))\b`)
	// notStartRx: internships, working hours, time zones and the past are other matters.
	notStartRx = regexp.MustCompile(`\b(of your (current|last|previous|first)|internship|praktikum|enrolled|semester|hours|stunden|full time|vollzeit|time zone|coursework|classes|teaching|lessons?|training|length of (the )?internship|how long .{0,20}(work|intern)|graduat\w*|did you|start ups?|startups?|relocat\w*|interview)\b`)
	durationRx = regexp.MustCompile(`(\d+(?:[.,]\d+)?|\b(?:one|two|three|four|five|six|ein(?:en|e|em)?|zwei|drei|vier|fuenf|sechs)\b)\s*\+?\s*(days?|weeks?|months?|tage?n?|wochen?|monate?n?|mo|jours?|semaines?|mois|dias?|semanas?|mes(?:es)?|giorn[io]|settiman[ae]|mes[ei]|dagen|weken|maand(?:en)?|dag(?:ar|e|er)?|veck(?:a|or)|manad(?:er)?|uger?|maned(?:er)?|uker?|dni|tygodni\w*|miesi\w+|zile|saptaman\w*|lun[ai])\b`)
	nowRx      = regexp.MustCompile(`\b(immediate(ly)?|right away|asap|as soon as possible|now|none|no notice( period)?|sofort\w*|ab sofort|keine?|available immediately|at once|0)\b`)
	fixedEndRx = regexp.MustCompile(`\b(quartal\w*|quarter|monatsende|monatsletzten|end of (the )?month|ende des monats|zum ende|zum 15|to the end|halbjahr\w*)\b`)
	inMonthsRx = regexp.MustCompile(`\b(in months|in monaten|number of months)\b`)
	inWeeksRx  = regexp.MustCompile(`\b(in weeks|in wochen|number of weeks)\b`)
)

// duration is a notice period in days (a month counts 30) with the number and unit it was given in.
type duration struct {
	days  float64
	n     float64
	unit  string // day, week, month
	fixed bool   // to the end of a month or quarter: no exact day follows from it
}

func parseDuration(s string) (duration, bool) {
	t := strings.Join(strings.Fields(strings.ToLower(umlautWords(s))), " ")
	m := durationRx.FindAllStringSubmatch(t, -1)
	if len(m) == 0 {
		if w := words(s); len(strings.Fields(w)) <= 6 && nowRx.MatchString(w) {
			return duration{unit: "day"}, true
		}
		return duration{}, false
	}
	if len(m) > 1 {
		return duration{}, false
	}
	n, ok := number(m[0][1])
	if !ok {
		return duration{}, false
	}
	d := duration{n: n, fixed: fixedEndRx.MatchString(t)}
	switch unit := m[0][2]; {
	case has(unit, `^(d|jour|giorn|tag|zil)`):
		d.unit, d.days = "day", n
	case has(unit, `^(w|sem|sett|veck|ug|uk|tyg|sapt)`):
		d.unit, d.days = "week", n*7
	default:
		d.unit, d.days = "month", n*30
	}
	return d, true
}

func umlautWords(s string) string {
	s = strings.NewReplacer("å", "a", "ă", "a", "â", "a", "í", "i", "ê", "e", "ą", "a", "ń", "n", "ê", "e").Replace(s)
	return strings.NewReplacer("ä", "ae", "ö", "oe", "ü", "ue", "ß", "ss", "Ü", "Ue").Replace(s)
}

func (d duration) text(de bool) string {
	if d.days == 0 {
		if de {
			return "sofort"
		}
		return "immediately"
	}
	units := map[string][4]string{"day": {"day", "days", "Tag", "Tage"}, "week": {"week", "weeks", "Woche", "Wochen"},
		"month": {"month", "months", "Monat", "Monate"}}[d.unit]
	i := 1
	if d.n == 1 {
		i = 0
	}
	if de {
		i += 2
	}
	return strconv.FormatFloat(d.n, 'f', -1, 64) + " " + units[i]
}

// durationSpan reads an option of a notice question in days.
func durationSpan(opt string) (span, bool) {
	w := words(opt)
	low := strings.ToLower(umlautWords(opt))
	ds := durationRx.FindAllStringSubmatch(low, -1)
	if len(ds) == 0 {
		if s, ok := bareDays(low); ok {
			return s, true
		}
		if nowRx.MatchString(w) {
			return span{}, true
		}
		return span{}, false
	}
	// "0 to 1 month", "3-4 weeks": the unit stands once.
	d, ok := parseDuration(ds[len(ds)-1][0])
	if !ok {
		return span{}, false
	}
	unit := d.days / math.Max(d.n, 1)
	if s, ok := parseSpan(opt); ok && len(digitRx.FindAllString(opt, -1)) == 2 && rangeRx.MatchString(opt) {
		return span{lo: s.lo * unit, hi: s.hi * unit}, true
	}
	nowToo := has(w, `\b(immediate(ly)?|sofort)\b`)
	switch {
	case belowRx.MatchString(low):
		return span{hi: d.days}, true
	case aboveRx.MatchString(low):
		strict := !strings.Contains(low, "or more") && !strings.Contains(low, "+") && !strings.Contains(low, "oder mehr")
		return span{lo: d.days, hi: endless, loOpen: strict}, true
	case nowToo:
		return span{hi: d.days}, true
	}
	return span{lo: d.days, hi: d.days}, true
}

// bareDays reads "90" and "More than 90" in a list of days.
func bareDays(low string) (span, bool) {
	if !has(low, `^\W*(more than |less than )?\d+\+?\W*$`) {
		return span{}, false
	}
	return parseSpan(low)
}

// pickDuration returns the only option that means the period. A month and four weeks are the same to a form.
func (r *reading) pickDuration(d duration) (string, bool) {
	found, exact := -1, false
	for i, o := range r.q.Options {
		s, ok := durationSpan(o)
		if !ok {
			continue
		}
		isExact := s.lo == s.hi && math.Abs(s.lo-d.days) <= tolerance(d.days)
		if !isExact && !s.has(d.days) {
			continue
		}
		switch {
		case found < 0, isExact && !exact:
			found, exact = i, isExact
		case isExact == exact:
			return "", false
		}
	}
	if found < 0 {
		return "", false
	}
	return r.q.Options[found], true
}

func tolerance(days float64) float64 {
	switch {
	case days >= 28 && days <= 31, days >= 56 && days <= 62, days >= 84 && days <= 93:
		return 6
	}
	return 0.5
}

// start is the earliest day the user can start: what they said, else the first of the month after their notice.
func (p *person) start() (day time.Time, now bool, basis string, ok bool) {
	today := time.Date(p.now.Year(), p.now.Month(), p.now.Day(), 0, 0, 0, 0, time.UTC)
	const key = "fact:work.earliest_start"
	if s := p.fact("work.earliest_start"); s != "" {
		if t, isDate := parseDay(s); isDate {
			if t.After(today) {
				return t, false, key, true
			}
			// A date gone by says nothing about today unless nothing holds them.
		} else if d, isDur := parseDuration(s); isDur && d.days == 0 {
			return today, true, key, true
		}
	}
	d, isDur := parseDuration(p.fact("work.notice_period"))
	if !isDur || d.fixed {
		return time.Time{}, false, "", false
	}
	const notice = "fact:work.notice_period"
	if d.days == 0 {
		return today, true, notice, true
	}
	var t time.Time
	if d.unit == "month" {
		t = today.AddDate(0, int(math.Ceil(d.n)), 0)
	} else {
		t = today.AddDate(0, 0, int(d.days))
	}
	if t.Day() > 1 {
		t = time.Date(t.Year(), t.Month()+1, 1, 0, 0, 0, 0, time.UTC)
	}
	return t, false, notice, true
}

func parseDay(s string) (time.Time, bool) {
	s = strings.TrimSpace(s)
	for _, f := range []string{time.DateOnly, "02.01.2006", "2.1.2006", "02/01/2006", "2 January 2006", "January 2, 2006", "January 2006", "2006-01", "01/2006"} {
		if t, err := time.Parse(f, s); err == nil {
			return t, true
		}
	}
	return time.Time{}, false
}

// date writes a day the way the field asks for it.
func (r *reading) date(t time.Time) string {
	raw := strings.ToUpper(r.q.Label + " " + r.q.Hint)
	switch {
	case r.q.Input == "date":
		return t.Format(time.DateOnly)
	case strings.Contains(raw, "DD/MM/YY"), strings.Contains(raw, "TT/MM/JJ"):
		return t.Format("02/01/2006")
	case strings.Contains(raw, "MM/DD/YY"):
		return t.Format("01/02/2006")
	case strings.Contains(raw, "YYYY-MM-DD"), strings.Contains(raw, "JJJJ-MM-TT"):
		return t.Format(time.DateOnly)
	case strings.Contains(raw, "DD.MM.YY"), strings.Contains(raw, "TT.MM.JJ"):
		return t.Format("02.01.2006")
	case strings.Contains(raw, "DD-MM-YY"):
		return t.Format("02-01-2006")
	case strings.Contains(r.ask, "month") && !strings.Contains(r.ask, "months"):
		return t.Format("January 2006")
	case r.de:
		return t.Format("02.01.2006")
	}
	return t.Format("2 January 2006")
}

func startAndNotice(p *person, r *reading) (*Answer, bool) {
	notice, start := noticeRx.MatchString(r.label), startRx.MatchString(r.label)
	if !notice && !start || r.q.Choice() && (r.polar() && has(r.ask, `\bresidents? (in|of)\b`) || r.polar() && officeRx.MatchString(r.label) && !notice || describesPlace(r)) {
		return nil, false // "Will you be resident in Germany by the start date?" is about the place
	}
	if r.box() || notStartRx.MatchString(r.label) && !has(r.label, `including any relocation`) || strings.Contains(r.label, "salary") || strings.Contains(r.label, "privacy") {
		return nil, notice || !strings.Contains(r.label, "relocat")
	}
	d, hasNotice := parseDuration(p.fact("work.notice_period"))
	const key = "fact:work.notice_period"
	day, now, basis, hasDay := p.start()
	if r.simplePolar() && (r.q.Choice() || has(r.ask, `^(can|could|are|is|do|will|kannst|bist|hast|ist|available|immediately)\b`)) {
		if a, claimed := p.startsBy(r, d, hasNotice, day, hasDay, basis); claimed {
			return a, true
		}
	}
	if r.q.Choice() {
		if start && hasDay && !now {
			// "January, February, ...": the month they can start in.
			month := day.Month()
			if v, ok := r.only(func(_ int, o string) bool {
				m, ok := monthNames[(o + "   ")[:3]]
				return ok && m == month && len(strings.Fields(o)) <= 2
			}); ok && len(r.opts) >= 6 {
				return derived(v, true, basis)
			}
		}
		if !notice && hasDay && basis == "fact:work.earliest_start" && durations(r.q.Options) > 1 { // how long until then
			days := day.Sub(p.now).Hours() / 24
			v, ok := r.pickDuration(duration{days: math.Max(0, math.Round(days)), unit: "day"})
			if !ok && hasNotice && math.Abs(d.days-days) <= 14 && !slices.ContainsFunc(r.opts, func(o string) bool { return has(o, `\b(later|spaeter|more than|mehr als)\b`) }) { // no option for 98 days, but one for the three months of notice
				v, ok = r.pickDuration(d)
			}
			return derived(v, ok, basis)
		}
		if hasNotice && (notice || durations(r.q.Options) > 1) {
			v, ok := r.pickDuration(d)
			return derived(v, ok, key)
		}
		return nil, true
	}
	if r.q.Input == "date" {
		return derived(r.date(day), hasDay, basis)
	}
	if r.asks > 0 && has(r.ask, `^(are|is|do|does|can you confirm|koennen|kannst|bist)\b`) && !start {
		return nil, true
	}
	when := ""
	if hasDay {
		when = r.date(day)
		if now {
			when = r.say("immediately", "sofort")
		}
	}
	switch {
	case notice && start:
		if !hasNotice {
			return derived(when, hasDay, basis)
		}
		if hasDay && !now && basis != key {
			return derived(d.text(r.de)+r.say(", available from ", ", verfügbar ab ")+when, true, key, basis)
		}
		return derived(p.noticeText(d, r.de), true, key)
	case notice:
		if !hasNotice {
			return nil, true
		}
		if inMonthsRx.MatchString(r.label) {
			if d.unit != "month" && d.days != 0 {
				return nil, true
			}
			return derived(strconv.FormatFloat(d.n, 'f', -1, 64), true, key)
		}
		if inWeeksRx.MatchString(r.label) {
			return derived(strconv.FormatFloat(d.days/7, 'f', -1, 64), d.unit == "week" || d.days == 0, key)
		}
		return derived(p.noticeText(d, r.de), true, key)
	}
	if !hasDay && hasNotice {
		return derived(p.noticeText(d, r.de)+r.say(" notice period", " Kündigungsfrist"), true, key)
	}
	return derived(when, hasDay, basis)
}

var (
	limitRx  = regexp.MustCompile(`\b(more|longer|less|shorter|mehr|laenger|weniger|kuerzer) (than|als) (\S+ \S+)`)
	withinRx = regexp.MustCompile(`\b(within|in|innerhalb von|binnen) (the next )?(\S+ (?:days?|weeks?|months?|tagen?|wochen|monaten?))\b`)
	byDateRx = regexp.MustCompile(`(?i)\b(\d{1,2}(?:st|nd|rd|th)? (?:of )?(?:January|February|March|April|May|June|July|August|September|October|November|December),? \d{4}|(?:January|February|March|April|May|June|July|August|September|October|November|December) \d{1,2}(?:st|nd|rd|th)?,? \d{4}|(?:January|February|March|April|May|June|July|August|September|October|November|December) \d{4}|\d{1,2}\.\d{1,2}\.\d{4}|\d{4}-\d{2}-\d{2})\b`)
	atOnceRx = regexp.MustCompile(`\b(immediately|right away|asap|as soon as possible|at once|straight away|sofort|ab sofort)\b`)
)

// startsBy answers "can you start on 1 May?", "... immediately?" and "is your notice longer than two months?".
func (p *person) startsBy(r *reading, d duration, hasNotice bool, day time.Time, hasDay bool, basis string) (*Answer, bool) {
	if m := limitRx.FindStringSubmatch(r.ask); m != nil && noticeRx.MatchString(r.ask) {
		limit, ok := parseDuration(m[3])
		if !ok || !hasNotice {
			return nil, true
		}
		longer := has(m[1], `^(more|longer|mehr|laenger)$`)
		v, ok := r.yesNo(longer && d.days > limit.days || !longer && d.days < limit.days, false)
		return derived(v, ok, "fact:work.notice_period")
	}
	var by time.Time
	switch m, within := byDateRx.FindString(r.raw), withinRx.FindStringSubmatch(r.ask); {
	case m != "":
		m = match(`(?i)(\d)(st|nd|rd|th)\b`).ReplaceAllString(strings.ReplaceAll(strings.ReplaceAll(m, ",", ""), " of ", " "), "$1")
		for _, layout := range []string{"2 January 2006", "January 2 2006", "January 2006", "2.1.2006", time.DateOnly} {
			if t, err := time.Parse(layout, m); err == nil {
				if by = t; layout == "January 2006" {
					by = t.AddDate(0, 1, -1) // some day of that month
				}
				break
			}
		}
	case within != nil:
		if limit, ok := parseDuration(within[3]); ok {
			by = p.now.AddDate(0, 0, int(limit.days)+int(tolerance(limit.days)))
		}
	case atOnceRx.MatchString(r.ask):
		by = p.now.AddDate(0, 0, 3)
	}
	if by.IsZero() {
		return nil, false
	}
	if !hasDay || demandsMore(r) {
		return nil, true
	}
	v, ok := r.yesNo(!day.After(by), false)
	return derived(v, ok, basis)
}

// demandsMore reports a question that also wants something else than a start.
func demandsMore(r *reading) bool {
	return slices.ContainsFunc(demands, func(d demand) bool { return d.name != "other" && d.rx.MatchString(r.label) })
}

// noticeText is the notice period in the language of the question; one bound to the end of a quarter stays as the
// user wrote it.
func (p *person) noticeText(d duration, de bool) string {
	if d.fixed {
		return p.fact("work.notice_period")
	}
	return d.text(de)
}

func durations(options []string) int {
	n := 0
	for _, o := range options {
		if _, ok := durationSpan(o); ok {
			n++
		}
	}
	return n
}
