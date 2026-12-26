package planner

import (
	"cmp"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/1xxn/getafjob/internal/platform/places"
	"github.com/1xxn/getafjob/internal/runner/browser"
	"github.com/1xxn/getafjob/internal/runner/executor"
)

// How facts are written into the fields that ask for them. Every function returns ok false when the fact is unknown or
// does not fit what the field wants; the field then stays open.

// fact returns a profile fact.
func (p *Planner) fact(key string) (string, bool) {
	v := strings.TrimSpace(p.K.Profile[key])
	return v, v != ""
}

func (p *Planner) from(key, text string, alt ...string) (executor.Value, bool) {
	return executor.Value{Text: text, Alt: alt, Source: "profile." + key}, text != ""
}

// name answers "name", which means the last or the first name when the form asks for the other one separately.
func (p *Planner) name(_ browser.Field, q question, pg page) (executor.Value, bool) {
	key := "personal.full_name"
	switch {
	case q.core == "nome" && pg.lastName, strings.Contains(q.label, "first and middle"):
		key = "personal.first_name"
	case (q.core == "name" || q.core == "your name") && pg.firstName && !pg.lastName:
		key = "personal.last_name"
	}
	v, _ := p.fact(key)
	return p.from(key, v)
}

var houseNoRx = regexp.MustCompile(`^(.*\D)\s*(\d+\s*[a-zA-Z]?(?:\s*[-/]\s*\d+\s*[a-zA-Z]?)?)$`)

// street answers the parts of an address and, when the form has no other fields for it, the whole address.
func (p *Planner) street(_ browser.Field, q question, pg page) (executor.Value, bool) {
	street, ok := p.fact("personal.street")
	if !ok {
		return executor.Value{}, false
	}
	m := houseNoRx.FindStringSubmatch(street)
	switch {
	case strings.HasPrefix(q.core, "hausn") || strings.HasPrefix(q.core, "house"):
		if m == nil {
			return executor.Value{}, false
		}
		return p.from("personal.street", m[2])
	case pg.houseNo && m != nil && !strings.Contains(q.core, "nummer") && !strings.Contains(q.core, "number"):
		return p.from("personal.street", strings.TrimSpace(m[1]))
	case !pg.postalCode && !pg.city && !strings.Contains(q.core, "street") && !strings.Contains(q.core, "strasse") && !strings.Contains(q.core, "line"):
		parts := []string{street}
		code, _ := p.fact("personal.postal_code")
		city, _ := p.fact("personal.city")
		if t := strings.TrimSpace(code + " " + city); t != "" {
			parts = append(parts, t)
		}
		if c, ok := p.fact("personal.country"); ok {
			parts = append(parts, c)
		}
		return p.from("personal.street", strings.Join(parts, ", "))
	}
	return p.from("personal.street", street)
}

var onlyCityRx = regexp.MustCompile(`\b(city|town|ort|stadt|wohnort|ciudad|cidade|citta|ville|woonplaats|plaats)\b`)

// location answers where the applicant lives: city with country, or the city alone where only that is asked. Lists may
// offer the city, the country or the region.
func (p *Planner) location(f browser.Field, q question, _ page) (executor.Value, bool) {
	city, _ := p.fact("personal.city")
	country, _ := p.fact("personal.country")
	if city == "" {
		return executor.Value{}, false
	}
	full := city
	if country != "" && !strings.Contains(executor.Normalize(city), executor.Normalize(country)) {
		full = city + ", " + country
	}
	if f.Kind == "text" && onlyCityRx.MatchString(q.core) && !strings.Contains(q.all, "country") && !strings.Contains(q.all, "land") {
		return p.from("personal.city", city)
	}
	alt := []string{city}
	if country != "" {
		alt = append(append(alt, country), places.RegionsOf(places.CountryCode(country))...)
	}
	return p.from("personal.city", full, alt...)
}

func (p *Planner) country(_ browser.Field, _ question, _ page) (executor.Value, bool) {
	c, _ := p.fact("personal.country")
	return p.from("personal.country", c, places.RegionsOf(places.CountryCode(c))...)
}

// station returns a fact, or the same of the newest position when the profile does not have it.
func (p *Planner) station(key string, q question, of func(WorkExperience) string) (executor.Value, bool) {
	if v, ok := p.fact(key); ok {
		return p.from(key, v)
	}
	if len(p.K.WorkExperiences) == 0 {
		return executor.Value{}, false
	}
	w := p.K.WorkExperiences[0]
	if !w.IsCurrent && !lastRx.MatchString(q.all) {
		return executor.Value{}, false // asked for the current one, and there is none
	}
	field := "title"
	if key == "work.current_employer" {
		field = "company"
	}
	return executor.Value{Text: of(w), Source: "profile.work_experience.0." + field}, of(w) != ""
}

var lastRx = regexp.MustCompile(`\b(recent|latest|last|previous|letzte\w*)\b`)

func (p *Planner) currentTitle(_ browser.Field, q question, _ page) (executor.Value, bool) {
	return p.station("work.current_title", q, func(w WorkExperience) string { return w.Title })
}

func (p *Planner) currentEmployer(_ browser.Field, q question, _ page) (executor.Value, bool) {
	return p.station("work.current_employer", q, func(w WorkExperience) string { return w.Company })
}

var digitsRx = regexp.MustCompile(`\d+`)

func (p *Planner) years(f browser.Field, q question, _ page) (executor.Value, bool) {
	key := "work.years_total"
	if strings.Contains(q.core, "relevant") {
		key = "work.years_relevant"
	}
	v, ok := p.fact(key)
	if !ok {
		return executor.Value{}, false
	}
	n := digitsRx.FindString(v)
	if f.InputType == "number" && n == "" {
		return executor.Value{}, false
	}
	if f.InputType == "number" || len(f.Options) > 0 {
		v = strings.TrimSpace(cmp.Or(n, v))
	}
	return p.from(key, v)
}

var (
	durationRx = regexp.MustCompile(`(?i)(\d+)\s*(days?|tage?n?|weeks?|wochen?|months?|monate?n?)`)
	weeksRx    = regexp.MustCompile(`\b(in|number of|anzahl) (weeks|wochen)\b`)
	monthsRx   = regexp.MustCompile(`\b(in|number of|anzahl) (months|monaten|monate)\b`)
	daysRx     = regexp.MustCompile(`\b(in|number of|anzahl) (days|tagen|tage)\b`)
)

// notice answers the notice period, in the unit the field names.
func (p *Planner) notice(f browser.Field, q question, _ page) (executor.Value, bool) {
	v, ok := p.fact("work.notice_period")
	if !ok {
		return executor.Value{}, false
	}
	m := durationRx.FindStringSubmatch(v)
	if m == nil || len(f.Options) > 0 {
		return p.from("work.notice_period", v, noticeWords(v)...)
	}
	n, _ := strconv.Atoi(m[1])
	unit := strings.ToLower(m[2])
	months, weeks, days := strings.HasPrefix(unit, "mon"), strings.HasPrefix(unit, "w"), strings.HasPrefix(unit, "d") || strings.HasPrefix(unit, "t")
	number := f.InputType == "number"
	switch {
	case weeksRx.MatchString(q.all):
		switch {
		case months:
			n = (n*52 + 6) / 12
		case days:
			n = (n + 6) / 7
		}
		return p.from("work.notice_period", strconv.Itoa(n))
	case monthsRx.MatchString(q.all):
		if !months {
			return executor.Value{}, false
		}
		return p.from("work.notice_period", strconv.Itoa(n))
	case daysRx.MatchString(q.all):
		switch {
		case months:
			n *= 30
		case weeks:
			n *= 7
		}
		return p.from("work.notice_period", strconv.Itoa(n))
	case number:
		return executor.Value{}, false // a number without a unit
	}
	if strings.TrimSpace(durationRx.ReplaceAllString(v, "")) == "" { // "3 months" is "3 Monate" on a German form
		units := map[bool][2]string{true: {"month", "Monat"}, false: {"week", "Woche"}}[months]
		if days {
			units = [2]string{"day", "Tag"}
		}
		unit, plural := units[0], "s"
		if p.K.Language == "de" {
			unit, plural = units[1], map[string]string{"Woche": "n"}[units[1]]
			plural = cmp.Or(plural, "e")
		}
		if n == 1 {
			plural = ""
		}
		v = strconv.Itoa(n) + " " + unit + plural
	}
	return p.from("work.notice_period", v)
}

var noticeRx = regexp.MustCompile(`notice period|kuendigungsfrist`)

var nowWordsRx = regexp.MustCompile(`(?i)^(immediate(ly)?|none|no notice( period)?|sofort|ab sofort|keine|asap|0.*)$`)

// noticeWords are other ways lists say that somebody can start at once.
func noticeWords(v string) []string {
	if nowWordsRx.MatchString(strings.TrimSpace(v)) {
		return []string{"immediately", "no notice period"}
	}
	return nil
}

// start answers when the applicant can start; lists of waiting times are answered with the notice period.
func (p *Planner) start(f browser.Field, q question, _ page) (executor.Value, bool) {
	notice, hasNotice := p.fact("work.notice_period")
	v, ok := p.fact("work.earliest_start")
	switch {
	case ok && f.Kind != "date":
		t, isDate := readDate(v)
		if isDate && len(f.Options) == 0 {
			v = formatDate(t, f, q, p.K.Language, v)
		}
		if hasNotice && len(f.Options) == 0 && noticeRx.MatchString(q.label) { // asked for both
			v += map[bool]string{true: ", Kündigungsfrist: ", false: ", notice period: "}[p.K.Language == "de"] + notice
		}
		return p.from("work.earliest_start", v, append([]string{notice}, noticeWords(notice)...)...)
	case ok:
		t, isDate := readDate(v)
		if !isDate {
			return executor.Value{}, false
		}
		return p.from("work.earliest_start", t.Format(time.DateOnly))
	case !hasNotice || f.Kind == "date":
		return executor.Value{}, false
	case len(f.Options) > 0:
		return p.from("work.notice_period", notice, noticeWords(notice)...)
	case p.K.Language == "de":
		return p.from("work.notice_period", "Kündigungsfrist: "+notice)
	}
	return p.from("work.notice_period", "Notice period: "+notice)
}

// dateLayouts are how users and forms write dates; day first, as in Europe.
var dateLayouts = []string{time.DateOnly, "02.01.2006", "2.1.2006", "02/01/2006", "2/1/2006", "2 January 2006", "January 2, 2006", "02-01-2006", "2006/01/02"}

func readDate(s string) (time.Time, bool) {
	for _, l := range dateLayouts {
		if t, err := time.Parse(l, strings.TrimSpace(s)); err == nil {
			return t, true
		}
	}
	return time.Time{}, false
}

// formats are date patterns a label, hint or placeholder names.
var formats = []struct {
	rx     *regexp.Regexp
	layout string
}{
	{regexp.MustCompile(`(?i)(dd|tt)\.mm\.(yyyy|jjjj)`), "02.01.2006"},
	{regexp.MustCompile(`(?i)dd/mm/yyyy`), "02/01/2006"},
	{regexp.MustCompile(`(?i)dd/mm/yy\b`), "02/01/06"},
	{regexp.MustCompile(`(?i)mm/dd/yyyy`), "01/02/2006"},
	{regexp.MustCompile(`(?i)dd-mm-yyyy`), "02-01-2006"},
	{regexp.MustCompile(`(?i)yyyy-mm-dd`), time.DateOnly},
	{regexp.MustCompile(`(?i)mm/yyyy`), "01/2006"},
}

func formatDate(t time.Time, f browser.Field, _ question, language, as string) string {
	for _, x := range formats {
		if x.rx.MatchString(f.Label + " " + f.Hint) {
			return t.Format(x.layout)
		}
	}
	if language == "de" || germanDateRx.MatchString(f.Label) {
		return t.Format("02.01.2006")
	}
	return as
}

// germanDateRx is a German question for a day, on a posting in another language too.
var germanDateRx = regexp.MustCompile(`(?i)(eintritt|einstieg|start)s?(datum|termin)|fr[üu]e?hest|verf[üu]e?gbar|\bab wann\b|\bwann\b|\bbeginn\b|arbeitsbeginn`)

var (
	currentPayRx = regexp.MustCompile(`\b(current|currently|aktuell\w*|derzeit\w*|bisherig\w*|momentan\w*|present|previous|last|gegenwaertig\w*)\b`)
	yearlyRx     = regexp.MustCompile(`\b(annual\w*|year\w*|per annum|annum|p a|jahr\w*|jaehrlich\w*|brutto ?jahr\w*|\w*jahres\w*|yearly)\b`)
	otherPaceRx  = regexp.MustCompile(`\b(month\w*|monat\w*|\w*monats\w*|mensual|mensile|maand|hour\w*|stunden\w*|daily|day|tagessatz|week|weekly)\b`)
	currencyRx   = regexp.MustCompile(`(?i)€|\beuros?\b|\beur\b`)
	foreignRx    = regexp.MustCompile(`(?i)\$|£|\b(usd|gbp|chf|nzd|aud|cad|sek|nok|dkk|pln|huf|czk|ron|inr|sgd|zar|hkd|jpy|brl|mxn|ils|try|php|myr|thb|bgn|uah|aed|sar|egp|ngn|kes|pkr|cop|clp|ars|pen|cny|krw|dollars?|pounds?|franken|local currency|lokale\w* w[äa]hrung)\b`)
	sayMoneyRx   = regexp.MustCompile(`(state|include|specify|mention|indicate|with|and|incl\w*|provide|angabe der|inkl\w*) (the |your |a |die )?(currency|waehrung)`)
	chooseMoney  = regexp.MustCompile(`\b(select|choose|which|what|pick) (the |your |a |right )*currency\b|\bcurrency (for|of)\b`)
	plainRx      = regexp.MustCompile(`\b(numbers? only|only numbers?|full numbers|digits only|nur zahlen|without (any )?(commas|letters|currency|symbols))\b`)
	euroLands    = []string{"DE", "AT", "FR", "NL", "BE", "LU", "ES", "PT", "IT", "IE", "FI", "SK", "GR", "HR", "SI", "EE", "LV", "LT", "MT", "CY"}
)

// salary answers the wanted yearly gross salary, which the profile holds in euros. A question about the current pay, a
// month, an hour or another currency is another question.
func (p *Planner) salary(f browser.Field, q question, _ page) (executor.Value, bool) {
	const key = "work.salary_expectation"
	v, ok := p.fact(key)
	if !ok {
		return executor.Value{}, false
	}
	if v == "negotiable" { // no number: only a line of text can say so
		if f.InputType == "number" || len(f.Options) > 0 || plainRx.MatchString(q.all) || currentPayRx.MatchString(q.all) {
			return executor.Value{}, false
		}
		return p.from(key, map[bool]string{true: "Verhandelbar", false: "Negotiable"}[p.K.Language == "de"])
	}
	raw := f.Label + " " + f.Hint + " " + f.Section
	if chooseMoney.MatchString(q.core) {
		return p.from(key, "EUR", "Euro")
	}
	if currentPayRx.MatchString(q.all) || otherPaceRx.MatchString(q.all) && !yearlyRx.MatchString(q.all) {
		return executor.Value{}, false
	}
	for _, o := range f.Options {
		raw += " " + o.Label
	}
	foreign, euro := foreignRx.MatchString(raw), currencyRx.MatchString(raw)
	named := sayMoneyRx.MatchString(q.all)
	if foreign && !euro && (!named || len(f.Options) > 0) {
		return executor.Value{}, false
	}
	if len(f.Options) > 0 {
		return p.from(key, v)
	}
	if f.InputType != "number" && plainRx.MatchString(q.all) {
		if n := strings.NewReplacer(".", "", ",", "", " ", "").Replace(v); digitsRx.FindString(n) == n {
			return p.from(key, n)
		}
		return executor.Value{}, false
	}
	money := currencyRx.MatchString(v)
	home := p.jobCountries()
	inEuros := euro && !foreign || len(home) > 0 && !slices.ContainsFunc(home, func(c string) bool { return !slices.Contains(euroLands, c) })
	if f.InputType == "number" {
		n := digitsRx.FindString(strings.NewReplacer(".", "", ",", "", " ", "").Replace(v))
		if len(home) > 0 && !inEuros || len(digitsRx.FindAllString(v, -1)) > 1 && !strings.ContainsAny(v, ".,") {
			return executor.Value{}, false
		}
		return p.from(key, n)
	}
	if !money && (named || !inEuros) {
		v += " EUR"
	}
	return p.from(key, v)
}

var noRx = regexp.MustCompile(`(?i)^(no|none|nein|kein\w*|-)$`)

// placedLicenseRx finds a license of one country or state ("a valid CA driver's license"): the profile says nothing about it.
var placedLicenseRx = regexp.MustCompile(`(?:^|[^A-Za-z])(US|USA|U\.S\.?|UK|U\.K\.?|[A-CF-Z][A-Z]|D[A-DF-Z]|E[A-TV-Z]|American|British|Canadian|Australian|Indian|Texas|California|Florida|New York|Illinois|Washington)(?:'s)?\s+(?:[Ss]tate\s+)?(?:issued\s+)?(?i:driv)`)

// license answers a question for the driving licence; a class that is not the user's stays open.
func (p *Planner) license(f browser.Field, q question, _ page) (executor.Value, bool) {
	const key = "work.drivers_license"
	v, ok := p.fact(key)
	if !ok || placedLicenseRx.MatchString(f.Label) {
		return executor.Value{}, false
	}
	if len(f.Options) == 0 && !q.yesNo() {
		return p.from(key, v)
	}
	if noRx.MatchString(v) {
		return p.from(key, "No")
	}
	if m := regexp.MustCompile(`(?i)\b(?:klasse|class|category|type|typ) ([a-z]{1,2}\d?)\b`).FindStringSubmatch(f.Label); m != nil && !slices.Contains(strings.Fields(strings.ToUpper(strings.NewReplacer(",", " ", ";", " ", "/", " ").Replace(v))), strings.ToUpper(m[1])) {
		return executor.Value{}, false
	}
	return p.from(key, "Yes", v)
}

// salutation answers with a form of address; "title" alone may mean an academic one.
func (p *Planner) salutation(f browser.Field, q question, _ page) (executor.Value, bool) {
	const key = "personal.salutation"
	v, ok := p.fact(key)
	if !ok {
		return executor.Value{}, false
	}
	words := map[string][]string{"mr": {"Mr", "Herr", "Mr."}, "ms": {"Ms", "Frau", "Mrs", "Ms."}}[strings.ToLower(v)]
	if words == nil {
		return executor.Value{}, false
	}
	if len(f.Options) == 0 {
		if strings.Contains(q.core, "title") || strings.Contains(q.core, "titel") {
			return executor.Value{}, false
		}
		if strings.Contains(q.core, "anrede") {
			return p.from(key, words[1], words...)
		}
	}
	return p.from(key, words[0], words...)
}

func (p *Planner) birthDate(f browser.Field, q question, _ page) (executor.Value, bool) {
	const key = "personal.birth_date"
	v, ok := p.fact(key)
	t, isDate := readDate(v)
	if !ok || !isDate {
		return executor.Value{}, false
	}
	if f.Kind == "date" {
		return p.from(key, t.Format(time.DateOnly))
	}
	return p.from(key, formatDate(t, f, q, p.K.Language, v))
}

// nationality answers with the word of the user; lists have the country, its people or "EU".
func (p *Planner) nationality(f browser.Field, _ question, _ page) (executor.Value, bool) {
	const key = "personal.nationality"
	v, ok := p.fact(key)
	if !ok {
		return executor.Value{}, false
	}
	names, people := places.Names(places.CountryCode(v))
	if len(f.Options) == 0 && p.K.Language == "de" && len(people) > 1 && executor.Normalize(v) == people[0] {
		v = strings.ToUpper(people[1][:1]) + people[1][1:] // "Deutsch" on a German form
	}
	return p.from(key, v, append(names, people...)...)
}

// jobCountries are the countries the job is in, as far as its location says.
func (p *Planner) jobCountries() []string {
	var out []string
	for _, pl := range places.JobAreas(p.K.Profile["job.location"]) {
		for _, c := range pl.Countries {
			if !slices.Contains(out, c) {
				out = append(out, c)
			}
		}
	}
	return out
}
