package answers

import (
	"math"
	"regexp"
	"slices"
	"strconv"
	"strings"
)

var (
	salaryRx = regexp.MustCompile(`\b(pretentions? salariales?|expectativas? salariales?|salary|salaries|compensation|remuneration|ctc|gehalt\w*|\w*gehalt|\w*gehalts\w*|gehaelter|\w*lohnvorstellung\w*|bruttolohn\w*|brutto\w*einkommen|(base|annual|yearly|desired|expected|target) pay|(expected|desired|target) (\w+ )?base|pay (are you|expectation\w*|range)|comp expectations|verdienen|(would|want|hope|like|expect) .{0,20}\bearn|\w*einkommen\w*|\w*gehalts?vorstellung\w*|day rate|hourly rate|gehaltsspanne|salaer\w*|jahreslohn\w*|monatslohn\w*|salaris\w*|salario|salaire|remuneracao|retribuzione|stipendio)\b`)
	// notWishRx: not what they want, but what they earn now, how it is put together, or a yes/no about it.
	notWishRx     = regexp.MustCompile(`\bnet (annual |yearly |monthly |base )?(salary|pay|income|compensation|wage)\b|\b(salary|pay) (expectations? )?net\b|\bafter tax(es)?\b|\b((day|daily|hourly) rate|equity (compensation|value|package|expectations?|grant)|stundensatz|per day|tagessatz|pro tag|netto|salary range listed|comfortable with|leaving on the table|other types of|other (compensation|benefits?)|structure|verguetungsmodell|variable salary|fixed and variable|expectations (of|about) (our|the|us)|(was|were) your|last (job|position|role|salary)|you would (offer|pay)|previous\w*|prior|earned|fair|do you think|market rate|both fixed|wochenstunden)\b`)
	currentPayRx  = regexp.MustCompile(`\b(current\w*( \w+){0,3} (salary|pay|ctc|compensation|comp|gehalt)|aktuelle\w* (\w+ )?\w*gehalt|derzeitige\w* (\w+ )?\w*gehalt|bisherige\w* \w*gehalt)\b`)
	hourlyRx      = regexp.MustCompile(`\b(hourly|per hour|an hour|stundenlohn|pro stunde)\b`)
	bonusRx       = regexp.MustCompile(`\b(bonus|bonuses|boni|variable\w*|commission|equity|provision\w*|ote)\b`)
	plainRx       = regexp.MustCompile(`\b(no bonus\w*|not includ\w*|includ\w*|incl|inkl\w*|before (any )?bonus\w*|base|fixed|excl\w*|exkl\w*|without|ohne|gesamt\w*|total)\b`)
	monthlyRx     = regexp.MustCompile(`\b(monthly|per month|month|monatlich\w*|\w*monats\w*|pro monat|monat|mensual|mensile|per maand|al mese|por mes|par mois)\b`)
	yearlyRx      = regexp.MustCompile(`\b(annual\w*|yearly|per year|per annum|p a|year|jaehrlich\w*|jahres\w*|jahr|pro jahr|per jaar|annuel\w*|annuo|anual\w*)\b`)
	digitsRx      = regexp.MustCompile(`\b(numbers? only|only numbers?|in numbers|full numbers?|digits|nur zahlen|(provide|enter) a number|as a number)\b`)
	currencyOptRx = regexp.MustCompile(`^([a-z]{3})( .{0,40})?$`)
)

// amounts reads the stored expectation: yearly gross in EUR, as typed ("75000", "75.000 €", "70-80k").
func amounts(s string) (lo, hi float64, ok bool) {
	ns := amountsIn(s)
	if len(ns) == 0 || len(ns) > 2 {
		return 0, 0, false
	}
	lo, hi = ns[0], ns[len(ns)-1]
	if lo < 1000 && hi >= 10_000 && has(s, `(?i)k\b|tsd`) {
		lo *= 1000
	}
	if lo < 12_000 || hi > 1_000_000 || hi < lo {
		return 0, 0, false // not a yearly salary
	}
	return lo, hi, true
}

var amountRx = regexp.MustCompile(`(?i)(\d{1,3}(?:[.,'’\s]\d{3})+|\d+)(?:[.,]\d{1,2}\b)?\s*(k\b|tsd|t€)?`)

func amountsIn(s string) []float64 {
	var out []float64
	for _, m := range amountRx.FindAllStringSubmatch(s, -1) {
		n, err := strconv.ParseFloat(strings.Map(func(r rune) rune {
			if r >= '0' && r <= '9' {
				return r
			}
			return -1
		}, m[1]), 64)
		if err != nil {
			continue
		}
		if m[2] != "" {
			n *= 1000
		}
		out = append(out, n)
	}
	return out
}

func amountSpan(opt string) (span, bool) {
	ns := amountsIn(opt)
	low := strings.ToLower(opt)
	switch {
	case len(ns) == 2 && ns[0] < ns[1]:
		return span{lo: ns[0], hi: ns[1], loOpen: has(low, `^\W*(over|more than|ueber|über)`)}, true
	case len(ns) != 1:
		return span{}, false
	case belowRx.MatchString(low):
		return span{hi: ns[0], hiOpen: true}, true
	case aboveRx.MatchString(low):
		return span{lo: ns[0], hi: endless}, true
	}
	return span{lo: ns[0], hi: ns[0]}, true
}

var salariesRx = regexp.MustCompile(`\b(12|13|14|x) (x )?(monats(loehne\w*|gehaelter\w*)|monthly (salaries|payments)|salaries|gehaelter\w*|mensualites|mensilita|pagas)\b|\b13 ?(th)? (month|monatslohn|monatsgehalt)\b`)

// inThousands: the field wants 75 for 75000.
var inThousands = regexp.MustCompile(`(?i)\bk ?(€|eur|euros?)|€ ?k\b|\b(in|en) (thousands?|tausend|tsd|milliers|miles)\b|\btsd\.? ?(€|eur)`)

// currency is one a form may ask for, with what one euro is worth in it: reference rates of the European Central Bank
// of 24 December 2026, rounded. They change by a few percent a year, less than a wish for a salary is exact.
type currency struct {
	code  string
	rate  float64
	names *regexp.Regexp
	in    string // countries that use it, where a bare number is read in it
}

var currencies = func() []currency {
	var out []currency
	for _, c := range []struct {
		code  string
		rate  float64
		names string
		in    string
	}{
		{"EUR", 1, `€|\beuros?\b`, ""}, {"GBP", 0.84, `£|\bpounds?\b|\bsterling\b`, "GB"}, {"CHF", 0.92, `\bfranken\b|\bfrancs?\b|\bsfr\b`, "CH LI"}, {"PLN", 4.42, `\bz[lł](oty)?\b`, "PL"},
		{"CZK", 24.5, `\bkč`, "CZ"}, {"SEK", 11.2, ``, "SE"}, {"NOK", 10.7, ``, "NO"}, {"DKK", 7.47, ``, "DK"}, {"HUF", 366, `\bforint\b`, "HU"}, {"RON", 5.35, `\blei\b`, "RO"},
		{"CAD", 1.54, `\bca\$|\bcanadian dollars?\b`, "CA"}, {"AUD", 1.64, `\baustralian dollars?\b`, "AU"}, {"NZD", 1.99, `\bnew zealand dollars?\b`, "NZ"}, {"SGD", 1.39, ``, "SG"}, {"HKD", 8.38, `\bhong kong dollars?\b`, "HK"},
		{"INR", 99.4, `₹|\brupees?\b`, "IN"}, {"JPY", 173, `¥|\byen\b`, "JP"}, {"BRL", 6.04, `r\$|\breais\b`, "BR"}, {"MXN", 21.3, ``, "MX"}, {"ZAR", 19, ``, "ZA"}, {"ILS", 3.53, `₪`, "IL"}, {"TRY", 55.2, `₺|\blira\b`, "TR"},
		{"PHP", 68.6, ``, "PH"}, {"MYR", 4.45, ``, "MY"}, {"THB", 36.3, ``, "TH"}, {"USD", 1.07, `\$|\b(us )?dollars?\b`, "US"}, // last, a dollar sign may belong to another
	} {
		names := `(?i)\b` + c.code + `\b`
		if c.names != "" {
			names += "|" + c.names
		}
		out = append(out, currency{c.code, c.rate, regexp.MustCompile(names), c.in})
	}
	return out
}()

// strangeCurRx are currencies without a rate here.
var strangeCurRx = regexp.MustCompile(`(?i)[₴₦₫₩]|\b(bgn|uah|rub|aed|sar|vnd|krw|idr|cny|rmb|lpa|cop|ars|pen|clp|egp|ngn|kes|pkr|bdt)\b`)

// currencyOf is the only currency a text names.
func currencyOf(text string) (*currency, bool) {
	var found *currency
	n := 0
	for i := range currencies {
		c := &currencies[i]
		if !c.names.MatchString(text) || c.code == "USD" && found != nil && !match(`(?i)\busd\b|\bus ?\$|\bus dollars?\b`).MatchString(text) {
			continue
		}
		if n++; found == nil {
			found = c
		}
	}
	return found, n == 1 && !strangeCurRx.MatchString(text)
}

// jobCurrency is what a bare number is read in: the money of the country of the job.
func (p *person) jobCurrency() (*currency, bool) {
	var found *currency
	for _, a := range p.jobCountries() {
		c := countryByCode(a.code)
		if c == nil {
			continue
		}
		var own int
		if strings.Contains(c.regions, "e") {
			own = 0 // the euro
		} else {
			own = slices.IndexFunc(currencies, func(x currency) bool { return strings.Contains(" "+x.in+" ", " "+a.code+" ") })
		}
		if own < 0 || found != nil && found != &currencies[own] {
			return nil, false
		}
		found = &currencies[own]
	}
	return found, found != nil
}

// rounded keeps two digits of a converted amount, three after a leading one: more would pretend to be exact.
func rounded(v float64) float64 {
	step := math.Pow(10, math.Floor(math.Log10(v))-1)
	if v/step < 20 {
		step /= 10
	}
	return math.Round(v/step) * step
}

// Hours and months of a year of full-time work, to turn a yearly wish into another period.
const (
	hoursAYear  = 52 * 40
	monthsAYear = 12
)

// negotiable is the expectation of a user who names no number (profile.Negotiable).
const negotiable = "negotiable"

// openPay answers a question about the wanted pay without a number; a field that needs one is for the user.
func (p *person) openPay(r *reading, key string) (*Answer, bool) {
	text := r.label + " " + r.hint
	if r.box() || r.q.Input == "date" || r.q.Input == "number" || digitsRx.MatchString(text) || notWishRx.MatchString(r.label) || currentPayRx.MatchString(r.label) ||
		bonusRx.MatchString(r.label) && !plainRx.MatchString(r.label) || r.asks > 0 && has(r.ask, `^(are|is|would|do you (agree|accept)|bist|ist|passt)\b`) {
		return nil, true
	}
	if r.q.Choice() {
		v, ok := r.only(func(_ int, o string) bool {
			return has(o, `\b(negotiable|verhandelbar|verhandlungssache|nach vereinbarung)\b`)
		})
		return derived(v, ok, key)
	}
	return derived(r.say("Negotiable", "Verhandelbar"), r.free(), key)
}

func salary(p *person, r *reading) (*Answer, bool) {
	if has(r.label, `\b(currency|waehrung)\b`) && !salaryRx.MatchString(r.label) {
		if has(r.label, `\b(location|country|local|where)\b`) { // the money of the job, not of the wish
			cur, ok := p.jobCurrency()
			if !ok || !r.q.Choice() {
				return nil, true
			}
			v, okV := r.only(func(_ int, o string) bool { return strings.HasPrefix(o, strings.ToLower(cur.code)) })
			return derived(v, okV, "job:location")
		}
		return r.salaryForm("fact:work.salary_expectation")
	}
	if !salaryRx.MatchString(r.label) {
		return nil, false
	}
	const key = "fact:work.salary_expectation"
	if p.fact("work.salary_expectation") == negotiable {
		return p.openPay(r, key)
	}
	lo, hi, ok := amounts(p.fact("work.salary_expectation"))
	if !ok || r.box() || r.q.Input == "date" {
		return nil, true
	}
	if a, claimed := r.salaryForm(key); claimed {
		return a, true
	}
	text := salariesRx.ReplaceAllString(r.label+" "+r.hint, " year ")                                           // "13 monthly salaries" are a year
	wish := match(`\b(salary|compensation) (or )?(day|daily|hourly) rate$`).ReplaceAllString(r.label, "salary") // one of the two is enough
	wish = match(`\bfor example\b.*$`).ReplaceAllString(wish, "")
	now := currentPayRx.MatchString(wish)
	if n := p.fact("preferences.min_salary"); n != "" && has(wish, `\b(minimum|mindest\w*)\b`) {
		if lo, hi, ok = amounts(n); !ok {
			return nil, true
		}
	}
	if a, claimed := r.offeredPay(lo, key); claimed {
		return a, true
	}
	thousands := inThousands.MatchString(r.q.Label + " " + r.q.Hint)
	if notWishRx.MatchString(wish) || !now && bonusRx.MatchString(wish) && !plainRx.MatchString(r.label) || thousands && !r.q.Choice() {
		return nil, true
	}
	if r.asks > 0 && has(r.ask, `^(are|is|would|do you (agree|accept)|bist|ist|passt)\b`) {
		return nil, true
	}
	money := r.q.Label + " " + r.q.Hint + " " + strings.Join(r.q.Options, " ")
	cur, named := currencyOf(money)
	bare := r.q.Choice() || r.q.Input == "number" || digitsRx.MatchString(text)
	switch {
	case cur != nil && !named || strangeCurRx.MatchString(money):
		return nil, true
	case cur == nil && bare:
		if cur, ok = p.jobCurrency(); !ok {
			return nil, true
		}
	case cur == nil:
		cur = &currencies[0]
	}
	month, year, hour := monthlyRx.MatchString(text), yearlyRx.MatchString(text), hourlyRx.MatchString(text) && wish == r.label
	either := false
	if month && year && !strings.Contains(r.label, "jahr") {
		if bare {
			return nil, true
		}
		month, either = false, true // the answer says which
	}
	parts, unit := 1.0, r.say(" gross per year", " brutto pro Jahr")
	switch {
	case hour:
		parts, unit = hoursAYear, r.say(" gross per hour", " brutto pro Stunde")
	case month && !year:
		parts, unit = monthsAYear, r.say(" gross per month", " brutto pro Monat")
	}
	convert := func(v float64) float64 {
		if v = v / parts * cur.rate; cur.rate == 1 && !hour {
			return math.Round(v)
		}
		return rounded(v)
	}
	if r.q.Choice() {
		if now {
			return nil, true
		}
		if thousands {
			parts *= 1000
		}
		v, ok := r.paySpan(lo / parts * cur.rate)
		if w, okHi := r.paySpan(hi / parts * cur.rate); lo != hi && (!okHi || w != v) {
			return nil, true
		}
		return derived(v, ok, key)
	}
	if !r.free() {
		return nil, true
	}
	v := strconv.Itoa(int(convert(lo)))
	switch {
	case bare: // one number: the upper end of what they named
		v = strconv.Itoa(int(convert(hi)))
	case hi != lo:
		v += "-" + strconv.Itoa(int(convert(hi)))
	}
	if now {
		// What they earn is not in the profile, and what they want says enough.
		if bare || !r.q.Required || r.q.MaxLength > 0 && r.q.MaxLength < 80 {
			return nil, true
		}
		return derived(r.say("Not stated. I expect ", "Keine Angabe. Ich stelle mir ")+v+" "+cur.code+unit+r.say(".", " vor."), true, key)
	}
	said := (month || year || hour) && !either
	local, known := p.jobCurrency()
	switch {
	case bare, named && cur.rate == 1 && said:
	case known && local.rate != 1 && cur.rate == 1 || !said: // a job that pays in another currency: say what the number is
		v += " " + cur.code + unit
	default:
		v += " " + cur.code
	}
	if r.q.MaxLength > 0 && len(v) > r.q.MaxLength {
		v = strings.Fields(v)[0]
	}
	return derived(v, true, key)
}

// offeredPay answers "would you accept 1,800 USD a month?": yes from the lowest wish on, no below it.
func (r *reading) offeredPay(lo float64, key string) (*Answer, bool) {
	if !r.simplePolar() || !r.q.Choice() || !has(r.ask, `\b(accept|work for|agree (to|with)|okay with|ok with|comfortable with)\b`) {
		return nil, false
	}
	ns := slices.DeleteFunc(amountsIn(r.raw), func(n float64) bool { return n < 500 })
	cur, named := currencyOf(r.raw)
	month, year := monthlyRx.MatchString(r.ask), yearlyRx.MatchString(r.ask)
	if len(ns) != 1 || !named || month == year || has(r.ask, `\b(net|netto|up to|bis zu|part time)\b`) {
		return nil, false
	}
	offer := ns[0] / cur.rate
	if month {
		offer *= monthsAYear
	}
	v, ok := r.yesNo(offer >= lo, false)
	return derived(v, ok, key)
}

// salaryForm picks how a salary is written: the currency, and gross or net by year or month.
func (r *reading) salaryForm(key string) (*Answer, bool) {
	coins, forms := 0, 0
	for _, o := range r.opts {
		if m := currencyOptRx.FindStringSubmatch(o); m != nil && len(m[1]) == 3 {
			coins++
		}
		if has(o, `^(gross|net|brutto|netto) (annual|yearly|monthly|jaehrlich|monatlich)$`) {
			forms++
		}
	}
	switch n := len(r.opts); {
	case n > 1 && coins == n:
		v, ok := r.only(func(_ int, o string) bool { return o == "eur" || strings.HasPrefix(o, "eur ") })
		return derived(v, ok, key)
	case n > 1 && forms == n:
		v, ok := r.only(func(_ int, o string) bool { return has(o, `^(gross|brutto) (annual|yearly|jaehrlich)$`) })
		return derived(v, ok, key)
	}
	return nil, false
}

// paySpan picks the range that holds an amount; of single amounts the nearest one within five percent.
func (r *reading) paySpan(v float64) (string, bool) {
	points, near, at := 0, endless, -1
	for i, o := range r.q.Options {
		s, ok := amountSpan(o)
		if !ok || s.lo != s.hi {
			continue
		}
		points++
		if d := math.Abs(s.lo - v); d < near {
			near, at = d, i
		}
	}
	if points > 2 && points >= len(r.opts)-1 {
		if near > v/20 {
			return "", false
		}
		return r.q.Options[at], true
	}
	return r.pickSpan(v, amountSpan)
}
