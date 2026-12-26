package profile

import (
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/1xxn/getafjob/internal/platform/places"
)

// Negotiable is a salary expectation without a number.
const Negotiable = "negotiable"

var (
	negotiableRx = regexp.MustCompile(`(?i)^(negotiable|open to negotiation|verhandelbar|verhandlungssache|verhandlungsbasis|nach vereinbarung|vhb|vb)\.?$`)
	// aroundPayRx are the words around a yearly gross salary in euros.
	aroundPayRx = regexp.MustCompile(`(?i)€|\beuros?\b|\beur\b|\bbrutto\b|\bgross\b|\b(pro|im|per|a) (jahr|year|annum)\b|\bp\. ?a\.|\byearly\b|\bjährlich\b|\bca\.|\bab\b`)
	payRangeRx  = regexp.MustCompile(`(?i)\s*(?:-|–|\bbis\b|\bto\b)\s*`)
	payRx       = regexp.MustCompile(`(?i)^(\d{1,3}(?:[., '’]\d{3})+|\d+)(?:[.,]00?)?\s?(k|tsd\.?)?$`)
)

// A yearly salary, not one of a month or an hour.
const leastSalary, mostSalary = 12_000, 1_000_000

// ReadSalary brings a salary expectation, yearly gross in euros, into the form it is stored in: "75000", "70000-80000" or
// Negotiable. Empty stays empty; ok is false for anything else.
func ReadSalary(v string) (stored string, ok bool) {
	v = strings.Join(strings.Fields(strings.ReplaceAll(v, "\u00a0", " ")), " ")
	switch {
	case v == "":
		return "", true
	case negotiableRx.MatchString(v):
		return Negotiable, true
	}
	parts := payRangeRx.Split(strings.TrimSpace(aroundPayRx.ReplaceAllString(v, " ")), -1)
	if len(parts) > 2 {
		return "", false
	}
	var ns []int
	thousands := false
	for i := len(parts) - 1; i >= 0; i-- { // "70-80k": the k is for both
		m := payRx.FindStringSubmatch(strings.TrimSpace(parts[i]))
		if m == nil {
			return "", false
		}
		n, err := strconv.Atoi(strings.NewReplacer(".", "", ",", "", " ", "", "'", "", "’", "").Replace(m[1]))
		if err != nil {
			return "", false
		}
		if thousands = thousands || m[2] != ""; thousands && n < 1000 {
			n *= 1000
		}
		if n < leastSalary || n > mostSalary {
			return "", false
		}
		ns = append([]int{n}, ns...)
	}
	if len(ns) == 2 && ns[0] < ns[1] {
		return strconv.Itoa(ns[0]) + "-" + strconv.Itoa(ns[1]), true
	}
	return strconv.Itoa(ns[0]), len(ns) == 1 || ns[0] == ns[1]
}

var noticeRx = regexp.MustCompile(`(?i)^(ab )?(sofort|now|immediately|none|keine?|no notice)( verfügbar| available| period)?$|` +
	`(\d+|\b(ein|eine|einen|einem|einer|zwei|drei|vier|fünf|sechs|sieben|acht|neun|zehn|zwölf|a|one|two|three|four|five|six|seven|eight|nine|ten|twelve)\b)[ -]*(calendar |working |full |volle |ganze )?(days?|tage?n?|weeks?|wochen?|months?|monate?n?|quarters?|quartale?n?)`)

// ValidNotice accepts a notice period people write: "6 weeks", "drei Monate zum Quartalsende", "sofort", or nothing.
func ValidNotice(v string) bool {
	v = strings.TrimSpace(v)
	return v == "" || noticeRx.MatchString(v)
}

// ValidDate accepts a date as a date field sends it, or nothing.
func ValidDate(v string) bool {
	_, err := time.Parse(time.DateOnly, v)
	return v == "" || err == nil
}

// yearsRx are full years: "7" or "10+".
var yearsRx = regexp.MustCompile(`^(\d{1,2}\+?)?$`)

// ValidYears accepts full years, "10+" or nothing.
func ValidYears(v string) bool { return yearsRx.MatchString(v) }

// ReadFact brings what a user typed for a fact into the form it is stored in. code is the message for a value the fact
// cannot have, "" when it is fine.
func ReadFact(key, v string) (stored, code string) {
	v = strings.TrimSpace(v)
	switch key {
	case "work.salary_expectation":
		if s, ok := ReadSalary(v); ok {
			return s, ""
		}
		return v, "profile.error.salary"
	case "work.notice_period":
		if !ValidNotice(v) {
			return v, "profile.error.notice"
		}
	case "work.earliest_start":
		if !ValidDate(v) {
			return v, "profile.error.date"
		}
	case "work.years_total", "work.years_relevant":
		if !ValidYears(v) {
			return v, "profile.error.years"
		}
	case "personal.country":
		if v != "" && places.CountryCode(v) == "" {
			return v, "profile.error.country"
		}
	}
	return v, ""
}

// UnknownPlace is the first entry that names no country or region, "" when all do.
func UnknownPlace(list []string) string {
	for _, v := range list {
		if places.CountryCode(v) == "" && len(places.AreasIn(v)) == 0 {
			return v
		}
	}
	return ""
}
