package tracking

import (
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"
)

// maxAhead is how far in the future a proposed time or a deadline may lie; more is a misread number.
const maxAhead = 200 * 24 * time.Hour

var months = map[string]time.Month{"januar": 1, "january": 1, "jan": 1, "februar": 2, "february": 2, "feb": 2, "maerz": 3,
	"march": 3, "mar": 3, "mrz": 3, "april": 4, "apr": 4, "mai": 5, "may": 5, "juni": 6, "june": 6, "jun": 6, "juli": 7,
	"july": 7, "jul": 7, "august": 8, "aug": 8, "september": 9, "sept": 9, "sep": 9, "oktober": 10, "october": 10, "okt": 10,
	"oct": 10, "november": 11, "nov": 11, "dezember": 12, "december": 12, "dez": 12, "dec": 12}

var weekdays = map[string]time.Weekday{"montag": 1, "monday": 1, "mo": 1, "mon": 1, "dienstag": 2, "tuesday": 2, "di": 2,
	"tue": 2, "tues": 2, "mittwoch": 3, "wednesday": 3, "mi": 3, "wed": 3, "donnerstag": 4, "thursday": 4, "do": 4, "thu": 4,
	"thurs": 4, "freitag": 5, "friday": 5, "fr": 5, "fri": 5, "samstag": 6, "saturday": 6, "sa": 6, "sat": 6, "sonntag": 0,
	"sunday": 0, "sun": 0}

const (
	monthNames = `januar|january|jan|februar|february|feb|maerz|march|mar|mrz|april|apr|mai|may|juni|june|jun|juli|july|jul|august|aug|september|sept|sep|oktober|october|okt|oct|november|nov|dezember|december|dez|dec`
	dayNames   = `montag|monday|dienstag|tuesday|mittwoch|wednesday|donnerstag|thursday|freitag|friday|samstag|saturday|sonntag|sunday`
	zoneNames  = `cet|cest|mez|mesz|gmt|utc|bst|est|edt|et|cst|cdt|ct|pst|pdt|pt`
)

// zones are the abbreviations senders write behind a time.
var zones = map[string]string{"cet": "Europe/Berlin", "cest": "Europe/Berlin", "mez": "Europe/Berlin", "mesz": "Europe/Berlin",
	"berlin": "Europe/Berlin", "gmt": "UTC", "utc": "UTC", "bst": "Europe/London", "london": "Europe/London", "uk": "Europe/London",
	"est": "America/New_York", "edt": "America/New_York", "et": "America/New_York", "eastern": "America/New_York",
	"cst": "America/Chicago", "cdt": "America/Chicago", "ct": "America/Chicago", "pst": "America/Los_Angeles",
	"pdt": "America/Los_Angeles", "pt": "America/Los_Angeles", "pacific": "America/Los_Angeles"}

// dateRx finds, in this order: ISO dates, German numeric dates, day and month name, month name and day, dates with
// slashes, weekdays, days counted from today, and times.
var dateRx = regexp.MustCompile(`(?:` +
	`\b(\d{4})-(\d{2})-(\d{2})\b` + // 1 2 3
	`|\b(\d{1,2})\. ?(\d{1,2})\.(?: ?(\d{4}|\d{2})\b)?` + // 4 5 6
	`|\b(\d{1,2})(?:\.|st|nd|rd|th)?(?: of)? (` + monthNames + `)\b\.?(?:,? (\d{4})\b)?` + // 7 8 9
	`|\b(` + monthNames + `)\b\.? (\d{1,2})(?:st|nd|rd|th)?\b(?:,? (\d{4})\b)?` + // 10 11 12
	`|\b(\d{1,2})/(\d{1,2})(?:/(\d{4}|\d{2}))?\b` + // 13 14 15
	`|\b(` + dayNames + `)\b|\b(mo|di|mi|do|fr|sa|mon|tue|tues|wed|thu|thurs|fri|sat|sun)(?:\.,?|,) ` + // 16 17
	`|\b(heute|today|morgen|tomorrow|uebermorgen)\b` + // 18
	`|\b(\d{1,2}):(\d{2})(?: ?(uhr\b|h\b|am\b|pm\b|a\.m\.|p\.m\.)|\b)` + // 19 20 21
	`|\b(\d{1,2})\.(\d{2}) ?(uhr)\b` + // 22 23 24
	`|\b(\d{1,2}) ?(uhr\b|am\b|pm\b|a\.m\.|p\.m\.|o'clock\b)` + // 25 26
	`|\b(um|gegen|ab|at|von|zwischen|between|from) (\d{1,2})\b` + // 27 28
	`|\b(\d{1,2}) (?:oder|or|und|and|bis|to) (\d{1,2})(?:[:.](\d{2}))? ?(uhr\b|am\b|pm\b|a\.m\.|p\.m\.)` + // 29 30 31 32
	`)`)

// found is a date or a time in a sentence.
type found struct {
	at, end int
	day     time.Time // midnight; zero: a time
	weekday bool      // only a weekday was named
	h, m    int
	pm      int // 1 am, 2 pm, 0 not said
}

type dates struct {
	slots    []time.Time
	deadline *time.Time
}

var (
	untilRx = pattern(`\b(bis|spaetestens|until|by|no later than|before|vor dem|deadline|frist)\b[ :,]*((zum|zu|am|den|dem|the|on|is|ist|endet|einschliesslich|latest|spaetestens|end of|ende|` + dayNames + `)[ .,:]*)*$`)
	// monthDay is the day of the month behind a weekday: "friday the 15th".
	monthDay = regexp.MustCompile(`^,? (?:the|den|dem|der) (\d{1,2})(?:st|nd|rd|th|\.)(?: ([a-z]+))?`)
	// oursRx speaks about what the company does until then.
	oursRx    = pattern(`\b(we will|we'll|expect|you will (hear|receive|get)|hear from us|wir (melden|senden|schicken|geben|kommen|entscheiden)|(erhalten|hören|bekommen) sie|(erhältst|hörst|bekommst) du)\b`)
	leadRx    = regexp.MustCompile(`^\W{0,3}(den|dem|der|the|on|am)?\W{0,3}$`)
	inDaysRx  = regexp.MustCompile(`\b(?:innerhalb von|innerhalb der naechsten|in den naechsten|within|within the next|expires in|gueltig fuer|valid for) (\d{1,2}) (?:tagen?|days?)\b|\b(\d{1,2}) (?:tage zeit|days (?:to|left))\b`)
	expiryRx  = pattern(`\b(expires?|gültig|läuft ab|valid)\b`)
	rangeRx   = regexp.MustCompile(`^( ?uhr)? ?(-|–|—|bis|to|until|till)( ca\.?| approx\.?| etwa)? ?$`)
	betweenRx = regexp.MustCompile(`\b(zwischen|between)\b[^,]*$`)
	andRx     = regexp.MustCompile(`^( ?uhr)? (und|and) ?$`)
	zoneRx    = regexp.MustCompile(`^[ (]{0,2}(` + zoneNames + `|berlin|london|uk|eastern|pacific)\b`)
	allZoneRx = regexp.MustCompile(`\b(berlin|london|uk|eastern|pacific) time\b`)
	greeting  = regexp.MustCompile(`(guten |good |schoenen |am |jeden |this |every )$`)
)

// findDates reads the proposed times and the deadline of a mail. A time belongs to the last date before it, or to the
// next one of its sentence when none came before.
func findDates(sentences []string, now time.Time, loc *time.Location) (d dates) {
	now = now.In(loc)
	var day time.Time
	zone := loc
	if m := allZoneRx.FindStringSubmatch(strings.Join(sentences, "\n")); m != nil {
		zone = zoneOf(m[1], loc)
	}
	for _, s := range sentences {
		list := findIn(s, now)
		skip := moved.MatchString(s)
		var open []found // times that wait for a date behind them
		add := func(on time.Time, t found) {
			z := zone
			if m := zoneRx.FindStringSubmatch(s[t.end:]); m != nil {
				z = zoneOf(m[1], loc)
			}
			at := time.Date(on.Year(), on.Month(), on.Day(), t.h, t.m, 0, 0, z).In(loc)
			if at.After(now) && at.Before(now.Add(maxAhead)) {
				d.slots = mergeSlots(d.slots, at)
			}
		}
		here := false // the sentence named a date already
		for i, f := range list {
			if f.day.IsZero() {
				if i > 0 && list[i-1].day.IsZero() {
					between := s[list[i-1].end:f.at]
					if rangeRx.MatchString(between) || andRx.MatchString(between) && betweenRx.MatchString(s[:list[i-1].at]) {
						continue // the end of a span
					}
				}
				switch {
				case skip || expiryRx.MatchString(s):
				case !day.IsZero() && (here || !dateFollows(list[i:])):
					add(day, f)
				default:
					open = append(open, f)
				}
				continue
			}
			if m := untilRx.FindString(s[:f.at]); m != "" && !strings.Contains(m, "uhr") && !rangeBefore(list, i, s) {
				due := f.day
				if d.deadline == nil && !oursRx.MatchString(s[:f.at]) && !due.Before(midnight(now)) && due.Before(now.Add(maxAhead)) {
					d.deadline = &due
				}
				continue
			}
			day, here = f.day, true
			for _, t := range open {
				add(day, t)
			}
			open = nil
		}
		if m := inDaysRx.FindStringSubmatch(s); m != nil && d.deadline == nil {
			n, _ := strconv.Atoi(m[1] + m[2])
			due := midnight(now).AddDate(0, 0, n)
			d.deadline = &due
		}
	}
	return d
}

// rangeBefore reports that date i is the end of a span of dates, not a deadline.
func rangeBefore(list []found, i int, s string) bool {
	return i > 0 && !list[i-1].day.IsZero() && rangeRx.MatchString(s[list[i-1].end:list[i].at])
}

func dateFollows(list []found) bool {
	return slices.ContainsFunc(list, func(f found) bool { return !f.day.IsZero() })
}

func midnight(t time.Time) time.Time {
	return time.Date(t.Year(), t.Month(), t.Day(), 0, 0, 0, 0, t.Location())
}

func zoneOf(name string, def *time.Location) *time.Location {
	if l, err := time.LoadLocation(zones[name]); err == nil && zones[name] != "" {
		return l
	}
	return def
}

func mergeSlots(list []time.Time, at time.Time) []time.Time {
	if len(list) >= 20 || slices.ContainsFunc(list, at.Equal) {
		return list
	}
	return append(list, at)
}

// findIn lists the dates and times of a sentence in their order.
func findIn(s string, now time.Time) (out []found) {
	num := func(v string) int { n, _ := strconv.Atoi(v); return n }
	pos := 0
	for pos < len(s) {
		m := dateRx.FindStringSubmatchIndex(s[pos:])
		if m == nil {
			break
		}
		g := func(i int) string {
			if m[2*i] < 0 {
				return ""
			}
			return s[pos+m[2*i] : pos+m[2*i+1]]
		}
		f := found{at: pos + m[0], end: pos + m[1]}
		ok := true
		switch {
		case g(1) != "":
			f.day, ok = date(num(g(3)), num(g(2)), g(1), now)
		case g(4) != "":
			year := g(6)
			if len(year) == 2 && s[f.end-3] == ' ' { // "20.01. 13:00": an hour
				year, f.end = "", f.end-3
			}
			f.day, ok = date(num(g(4)), num(g(5)), year, now)
		case g(7) != "":
			f.day, ok = date(num(g(7)), int(months[g(8)]), g(9), now)
		case g(10) != "":
			f.day, ok = date(num(g(11)), int(months[g(10)]), g(12), now)
		case g(13) != "":
			a, b := num(g(13)), num(g(14))
			switch {
			case b > 12:
				f.day, ok = date(b, a, g(15), now) // 1/14 is American
			case a > 12 || a == b:
				f.day, ok = date(a, b, g(15), now)
			default:
				ok = false // 1/2 may be two days
			}
		case g(16) != "" || g(17) != "":
			f.day, f.weekday = nextDay(weekdays[g(16)+g(17)], s, now), true
			if d := monthDay.FindStringSubmatchIndex(s[f.end:]); d != nil && (d[4] < 0 || months[s[f.end+d[4]:f.end+d[5]]] == 0) {
				n := num(s[f.end+d[2] : f.end+d[3]])
				for i := 0; i < 62 && f.day.Day() != n; i++ {
					f.day = f.day.AddDate(0, 0, 1)
				}
				f.end += d[3]
			}
		case g(18) != "":
			n := map[string]int{"heute": 0, "today": 0, "morgen": 1, "tomorrow": 1, "uebermorgen": 2}[g(18)]
			f.day = midnight(now).AddDate(0, 0, n)
			ok = g(18) != "morgen" || !greeting.MatchString(s[:f.at])
		case g(19) != "":
			f.h, f.m, f.pm = num(g(19)), num(g(20)), half(g(21))
		case g(22) != "":
			f.h, f.m = num(g(22)), num(g(23))
		case g(25) != "":
			f.h, f.pm = num(g(25)), half(g(26))
		case g(27) != "":
			f.h, f.at = num(g(28)), pos+m[2*28]
			if ok = bareTime(s[f.end:]); !ok {
				f.end = f.at // "um 10:00 uhr" is read on its own next
			}
		case g(29) != "":
			// "15 oder 17 uhr": the unit counts for both. The second one is read on its own next.
			f.h, f.pm = num(g(29)), half(g(32))
			f.end = f.at + len(g(29))
		}
		if ok && f.day.IsZero() {
			if f.pm == 2 && f.h < 12 {
				f.h += 12
			} else if f.pm == 1 && f.h == 12 {
				f.h = 0
			}
			ok = f.h < 24 && f.m < 60
		}
		if ok {
			// "Dienstag, 12.01.": the date says it better than the weekday before it.
			if n := len(out); n > 0 && out[n-1].weekday && !f.day.IsZero() && !f.weekday && leadRx.MatchString(s[out[n-1].end:f.at]) {
				f.at = out[n-1].at
				out = out[:n-1]
			}
			out = append(out, f)
		}
		pos = max(f.end, pos+m[0]+1)
	}
	return out
}

// bareTime reports that the number before rest ("um 10") is a time and not a count, a date or a percentage.
func bareTime(rest string) bool { return behindTime.MatchString(rest) }

var behindTime = regexp.MustCompile(`^($|[?!.,;)]( |$)| (-|–) ?\d| (oder|or|und|and|bis|to|am|on|bei|geht|passt|passen|` + dayNames + `)\b)`)

func half(s string) int {
	switch strings.ReplaceAll(s, ".", "") {
	case "am":
		return 1
	case "pm":
		return 2
	}
	return 0
}

// date returns a day; without a year the next one that fits.
func date(d, m int, year string, now time.Time) (time.Time, bool) {
	if d < 1 || d > 31 || m < 1 || m > 12 {
		return time.Time{}, false
	}
	y, _ := strconv.Atoi(year)
	switch {
	case year == "":
		y = now.Year()
	case y < 100:
		y += 2000
	}
	t := time.Date(y, time.Month(m), d, 0, 0, 0, 0, now.Location())
	if year == "" && t.Before(now.AddDate(0, -6, 0)) {
		t = t.AddDate(1, 0, 0)
	}
	return t, t.Day() == d
}

var nextWeek = regexp.MustCompile(`\b(naechste|kommende|naechster|kommender)[nr]? woche\b|\bnext week\b`)

// nextDay is the next such weekday after now; "next week" adds one when it would still be this week.
func nextDay(w time.Weekday, s string, now time.Time) time.Time {
	n := (int(w) - int(now.Weekday()) + 7) % 7
	if n == 0 {
		n = 7
	}
	if nextWeek.MatchString(s) {
		monday := (8 - int(now.Weekday())) % 7 // days until next Monday
		if monday == 0 {
			monday = 7
		}
		n = monday + (int(w)+6)%7
	}
	return midnight(now).AddDate(0, 0, n)
}

var icsStart = regexp.MustCompile(`(?m)^DTSTART(;[^:\r\n]*)?:(\d{8})T(\d{6})(Z?)`)

// calendarStart reads when the first event of a calendar file begins.
func calendarStart(ics string, loc *time.Location) (time.Time, bool) {
	if i := strings.Index(ics, "BEGIN:VEVENT"); i >= 0 {
		ics = ics[i:]
	}
	m := icsStart.FindStringSubmatch(ics)
	if m == nil {
		return time.Time{}, false
	}
	z := loc
	if _, id, ok := strings.Cut(m[1], "TZID="); ok {
		id, _, _ = strings.Cut(id, ";")
		if l, err := time.LoadLocation(strings.Trim(id, `"`)); err == nil {
			z = l
		}
	}
	if m[4] == "Z" {
		z = time.UTC
	}
	t, err := time.ParseInLocation("20060102150405", m[2]+m[3], z)
	return t.In(loc), err == nil
}
