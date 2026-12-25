package cvimport

import (
	"fmt"
	"regexp"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"
)

// Dates as CVs write them, German and English: 03/2021, 3.2021, 04/22, 01.03.2021, 2021-03, März 2021, Feb. 23,
// Summer 2016, 2019; and ranges of them, open ends and "since".
const (
	months   = `jan(?:uary|uar)?|jän(?:ner)?|feb(?:ruary|ruar)?|mar(?:ch)?|märz?|mrz|apr(?:il)?|may|mai|jun[ei]?|jul[yi]?|aug(?:ust)?|sept?(?:ember)?|oct(?:ober)?|okt(?:ober)?|nov(?:ember)?|dec(?:ember)?|dez(?:ember)?`
	seasons  = `spring|summer|fall|autumn|winter|frühjahr|frühling|sommer|herbst|ws|ss|wise|sose|wintersemester|sommersemester`
	yearPat  = `(?:19[5-9]\d|20[0-4]\d)`
	monthPat = `(?:` + months + `)\.?`
	datePat  = `(?:` +
		`(?:0?[1-9]|[12]\d|3[01])\s?[./-]\s?(?:0?[1-9]|1[0-2]|[12]\d|3[01])\s?[./-]\s?` + yearPat + // day, month, year
		`|(?:(?:0?[1-9]|[12]\d|3[01])\.?\s+)?` + monthPat + `,?\s*[/-]?\s*(?:` + yearPat + `|['\x{2019}]?\d\d)` + // month name
		`|(?:` + seasons + `)\s+` + yearPat + `(?:/\d\d)?` +
		`|(?:0?[1-9]|1[0-2])\s?[./-]\s?` + yearPat + // month and year
		`|` + yearPat + `[./-](?:0[1-9]|1[0-2])(?:-(?:0[1-9]|[12]\d|3[01]))?` + // year first
		`|(?:0[1-9]|1[0-2])[./]\d\d` + // 04/22
		`|` + yearPat + `)`
	openPat   = `(?:present|current|currently|now|today|ongoing|(?:up )?to\s?date|till\s(?:date|now|today)|until now|bis heute|heute|aktuell|jetzt|dato|laufend|andauernd|gegenwart|gegenwärtig)`
	expectPat = `(?:(?:voraussichtlich|vsl\.|vorauss\.|expected|exp\.|anticipated|geplant)\s*)?`
	dashPat   = `\s*(?:-|\x{2010}|\x{2011}|\x{2012}|\x{2013}|\x{2014}|\x{2212}|>|\bto\b|\buntil\b|\btill\b|\bbis(?:\s+zum|\s+voraussichtlich)?\b)\s*`
	sincePat  = `(?:seit|since|ab|from|started)`
)

var (
	// 1 since, 2 start, 3 open or end, 4 single
	dateExprRx = regexp.MustCompile(`(?i)(?:(` + datePat + `)` + dashPat + expectPat + `(` + openPat + `|` + datePat + `|\d\d\b)` +
		`|\b` + sincePat + `\s+(?:dem\s+)?(` + datePat + `)(?:\s*(?:-|\x{2013})\s*` + openPat + `)?|(` + datePat + `))`)
	isoRx       = regexp.MustCompile(`^(` + yearPat + `)[./-](\d\d)`)
	dayRx       = regexp.MustCompile(`^(\d{1,2})\s?[./-]\s?(\d{1,2})\s?[./-]\s?(\d{4})$`)
	monthYearRx = regexp.MustCompile(`^(\d{1,2})\s?[./-]\s?(\d{4}|\d\d)$`)
	namedRx     = regexp.MustCompile(`(?i)^(?:(\d{1,2})\.?\s+)?(` + months + `)\.?,?\s*[/-]?\s*['\x{2019}]?(\d{4}|\d\d)$`)
	yearRx      = regexp.MustCompile(`^` + yearPat + `$`)
	anyYearRx   = regexp.MustCompile(yearPat)
	openRx      = regexp.MustCompile(`(?i)^` + openPat + `$`)
	digitRx     = regexp.MustCompile(`\d+`)
	pageNoRx    = regexp.MustCompile(`(?i)^(?:page|seite|p\.|s\.)?\s*[-\x{2013}]?\s*#\s*[-\x{2013}]?\s*(?:(?:of|von|/)\s*#)?$`)
	// durations are notes behind a date: (2 Wochen), 3 yrs 2 mos.
	durationRx = regexp.MustCompile(`(?i)[(,·]?\s*\b\d+\s*\+?\s*(?:years?|yrs?|jahre?n?|months?|mos?|monate?n?|weeks?|wochen?)\b\.?(?:\s*(?:,|and|und)?\s*\d+\s*(?:months?|mos?|monate?n?))?\s*\)?`)
)

// dateExpr is a date or a range in a text, normalized to YYYY-MM or YYYY.
type dateExpr struct {
	from, to   int // place in the text
	start, end string
	current    bool
	open       bool // "since" or "until today": the end is open, not missing
	single     bool // one date only: start and end are the same
}

// normDate reads one date as YYYY-MM, or as YYYY when it names no month.
func normDate(s string) string {
	s = strings.TrimSpace(s)
	if m := isoRx.FindStringSubmatch(s); m != nil {
		return m[1] + "-" + m[2]
	}
	if m := dayRx.FindStringSubmatch(s); m != nil {
		month, _ := strconv.Atoi(m[2])
		if month > 12 { // month first
			month, _ = strconv.Atoi(m[1])
		}
		if month < 1 || month > 12 {
			return m[3]
		}
		return fmt.Sprintf("%s-%02d", m[3], month)
	}
	if m := namedRx.FindStringSubmatch(s); m != nil {
		return fmt.Sprintf("%s-%02d", fullYear(m[3]), monthNumber(m[2]))
	}
	if m := monthYearRx.FindStringSubmatch(s); m != nil {
		month, _ := strconv.Atoi(m[1])
		if month >= 1 && month <= 12 {
			return fmt.Sprintf("%s-%02d", fullYear(m[2]), month)
		}
	}
	return anyYearRx.FindString(s)
}

func monthNumber(name string) int {
	r := []rune(strings.ToLower(name))
	switch string(r[:3]) {
	case "jan", "jän":
		return 1
	case "feb":
		return 2
	case "mar", "mär", "mrz":
		return 3
	case "apr":
		return 4
	case "may", "mai":
		return 5
	case "jun":
		return 6
	case "jul":
		return 7
	case "aug":
		return 8
	case "sep":
		return 9
	case "oct", "okt":
		return 10
	case "nov":
		return 11
	}
	return 12
}

// fullYear completes a year of two digits; what would lie far ahead is of the last century.
func fullYear(s string) string {
	if len(s) != 2 {
		return s
	}
	if s > "45" {
		return "19" + s
	}
	return "20" + s
}

// findDates lists the dates and ranges of a text from left to right.
func findDates(s string) []dateExpr {
	var out []dateExpr
	for at := 0; len(out) < 20 && strings.ContainsAny(s[at:], "0123456789"); { // no date without a digit
		m := dateExprRx.FindStringSubmatchIndex(s[at:])
		if m == nil {
			break
		}
		for i := range m {
			if m[i] >= 0 {
				m[i] += at
			}
		}
		if inNumber(s, m[0], m[1]) {
			_, n := utf8.DecodeRuneInString(s[m[0]:])
			at = m[0] + n
			for at < len(s) && s[at] >= '0' && s[at] <= '9' {
				at++
			}
			continue
		}
		at = m[1]
		d := dateExpr{from: m[0], to: m[1]}
		part := func(i int) string {
			if m[2*i] < 0 {
				return ""
			}
			return s[m[2*i]:m[2*i+1]]
		}
		switch {
		case part(1) != "":
			d.start = normDate(part(1))
			switch end := part(2); {
			case openRx.MatchString(end):
				d.current, d.open = true, true
			case len(end) == 2: // 2019-21
				d.end = d.start[:2] + end
			default:
				d.end = normDate(end)
			}
			// "10 - 12/2021" and "Jun - Aug 2019" are not split; a short start takes the end's year.
			if d.end != "" && d.end[:4] < d.start[:4] {
				d.end = ""
				d.single = true
			}
		case part(3) != "":
			d.start, d.current, d.open = normDate(part(3)), true, true
			if low := strings.ToLower(s[m[0]:m[1]]); strings.HasPrefix(low, "ab ") || strings.HasPrefix(low, "from ") {
				d.current, d.open = false, false
			}
		default:
			d.start = normDate(part(4))
			d.end, d.single = d.start, true
		}
		if d.start == "" {
			continue
		}
		out = append(out, d)
	}
	return out
}

// inNumber reports whether the match is part of a longer number, such as a phone number, or of a word.
func inNumber(s string, from, to int) bool {
	before, _ := utf8.DecodeLastRuneInString(s[:from])
	after, _ := utf8.DecodeRuneInString(s[to:])
	if from > 0 && (unicode.IsDigit(before) || unicode.IsLetter(before) || strings.ContainsRune("+/@_", before)) {
		return true
	}
	if to < len(s) && (unicode.IsDigit(after) || unicode.IsLetter(after) || strings.ContainsRune("@_%€$", after)) {
		return true
	}
	// 0351 555 0166 or 1.200: more digits right beside it.
	left, right := strings.TrimRight(s[:from], " "), strings.TrimLeft(s[to:], " ")
	single := yearRx.MatchString(s[from:to]) || len(s[from:to]) <= 5
	return single && (left != "" && left[len(left)-1] >= '0' && left[len(left)-1] <= '9' && from-len(left) <= 1 ||
		right != "" && right[0] >= '0' && right[0] <= '9' && len(s)-to-len(right) <= 1 ||
		len(right) > 1 && (right[0] == '.' || right[0] == ',') && right[1] >= '0' && right[1] <= '9')
}

const dateTrim = " \t|,;:()[]{}·•-/\u2013\u2014"

// isDateText reports whether a text is nothing but a date, a range or the beginning of one.
func isDateText(s string) bool { return datesAlone(s) != nil }

// datesAlone returns the one or two dates of a text that holds nothing else.
func datesAlone(s string) []dateExpr {
	if len(s) > 120 {
		return nil
	}
	s = strings.Trim(durationRx.ReplaceAllString(s, " "), dateTrim)
	if s == "" || len(s) > 60 {
		return nil
	}
	ds := findDates(s)
	if len(ds) == 0 || len(ds) > 2 {
		return nil
	}
	rest := s[:ds[0].from]
	last := ds[0].to
	for _, d := range ds[1:] {
		rest += s[last:d.from]
		last = d.to
	}
	rest = strings.ToLower(strings.Trim(rest+" "+s[last:], dateTrim))
	if rest != "" && !partDateRx.MatchString(rest) {
		return nil
	}
	return ds
}

var partDateRx = regexp.MustCompile(`(?i)^(?:(?:` + monthPat + `|` + openPat + `|seit|since|ab|bis|to|until|vsl\.|voraussichtlich|expected|uhr|\d{1,2}[./]?)\s*)+$`)

// dateTextComplete reports whether a date text needs nothing more: a single date does not, a range has both ends.
func dateTextComplete(s string) bool {
	ds := findDates(s)
	return len(ds) == 1 && !ds[0].single && strings.Trim(s[ds[0].to:], dateTrim) == "" ||
		len(ds) == 1 && ds[0].single && strings.Trim(s[:ds[0].from]+s[ds[0].to:], " ") == ""
}

func firstRune(s string) rune {
	r, _ := utf8.DecodeRuneInString(s)
	return r
}

// lowerStart reports whether a text goes on in the middle of a sentence; iSAQB and iOS do not.
func lowerStart(s string) bool {
	r, n := utf8.DecodeRuneInString(s)
	return unicode.IsLower(r) && !unicode.IsUpper(firstRune(s[n:]))
}
