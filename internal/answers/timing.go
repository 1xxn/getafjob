package answers

import (
	"math"
	"regexp"
	"strconv"
	"strings"
	"time"
)

var (
	noticeRx = regexp.MustCompile(`\b(notice( period)?|kuendigungsfrist\w*)\b`)
	startRx  = regexp.MustCompile(`\b((earliest|preferred|desired|possible|available|expected|planned) .{0,30}(start\w*|join\w*|availability|date|month)|start(ing)? date|earliest (availability|date|month)|available (from|to start|to begin|start)|date available|` +
		`(when|how soon) .{0,60}\b(start|begin|join|available|availability|commence)|availability( to start)?$|^availability|what s? ?(is )?your availability|starttermin\w*|startdatum|eintritt\w*|verfuegbar ab|verfuegbarkeit|(fruehest|ehest)\w* .{0,30}(start\w*|eintritt\w*|termin|datum)|fruehst\w* .{0,30}(start\w*|eintritt\w*|termin|datum)|(ab )?wann .{0,60}\b(starten|anfangen|beginnen|antreten|verfuegbar|eintreten)|moeglicher start|start a new)\b`)
	// notStartRx: internships, working hours, time zones and the past are other matters.
	notStartRx = regexp.MustCompile(`\b(internship|praktikum|enrolled|semester|hours|stunden|full time|vollzeit|time zone|coursework|classes|teaching|lessons?|training|length of (the )?internship|how long .{0,20}(work|intern)|did you|start ups?|startups?|relocat\w*|interview)\b`)
	durationRx = regexp.MustCompile(`(\d+(?:[.,]\d+)?|\b(?:one|two|three|four|five|six|ein(?:en|e|em)?|zwei|drei|vier|fuenf|sechs)\b)\s*\+?\s*(days?|weeks?|months?|tage?n?|wochen?|monate?n?|mo)\b`)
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
	switch m[0][2][0] {
	case 'd', 't':
		d.unit, d.days = "day", n
	case 'w':
		d.unit, d.days = "week", n*7
	default:
		d.unit, d.days = "month", n*30
	}
	return d, true
}

func umlautWords(s string) string {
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
	if !notice && !start || r.q.Choice() && (r.polar() && has(r.ask, `\bresidents? (in|of)\b`) || describesPlace(r)) {
		return nil, false // "Will you be resident in Germany by the start date?" is about the place
	}
	if r.box() || notStartRx.MatchString(r.label) && !has(r.label, `including any relocation`) || strings.Contains(r.label, "salary") || strings.Contains(r.label, "privacy") {
		return nil, notice || !strings.Contains(r.label, "relocat")
	}
	d, hasNotice := parseDuration(p.fact("work.notice_period"))
	const key = "fact:work.notice_period"
	day, now, basis, hasDay := p.start()
	if r.q.Choice() {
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
