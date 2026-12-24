package answers

import (
	"math"
	"regexp"
	"strconv"
	"strings"
)

var (
	salaryRx = regexp.MustCompile(`\b(salary|salaries|compensation|remuneration|ctc|gehalt\w*|\w*gehalt|\w*gehalts\w*|gehaelter|\w*lohnvorstellung\w*|bruttolohn\w*|brutto\w*einkommen|(base|annual|yearly) pay|(expected|desired|target) (\w+ )?base|pay (are you|expectation\w*|range)|comp expectations|verdienen|(would|want|hope|like|expect) .{0,20}\bearn|\w*einkommen\w*|\w*gehalts?vorstellung\w*|day rate|hourly rate|gehaltsspanne|salaer\w*|jahreslohn\w*|monatslohn\w*|salaris\w*|salario|salaire|remuneracao|retribuzione|stipendio)\b`)
	// notWishRx: not the yearly wish, but what they earn now, another kind of pay, or a yes/no about it.
	notWishRx     = regexp.MustCompile(`\b(current\w*( \w+){0,3} (salary|pay|ctc|compensation|comp|gehalt)|aktuelle\w* (\w+ )?\w*gehalt|derzeitige\w* (\w+ )?\w*gehalt|bisherige\w* \w*gehalt|(day|daily|hourly) rate|per (hour|day)|hourly|stundensatz|tagessatz|pro (stunde|tag)|netto|salary range listed|comfortable with|minimum|mindest\w*|leaving on the table|other types of|structure|verguetungsmodell|variable salary|fixed and variable|expectations (of|about) (our|the|us)|(was|were) your|last (job|position|role|salary)|you would (offer|pay)|previous\w*|earned|fair|do you think|market rate|both fixed|stundenlohn|wochenstunden)\b`)
	bonusRx       = regexp.MustCompile(`\b(bonus|bonuses|boni|variable\w*|commission|equity|provision\w*|ote)\b`)
	plainRx       = regexp.MustCompile(`\b(no bonus\w*|not includ\w*|before (any )?bonus\w*|base|fixed|excl\w*|exkl\w*|without|ohne|gesamt\w*|total)\b`)
	monthlyRx     = regexp.MustCompile(`\b(monthly|per month|month|monatlich\w*|\w*monats\w*|pro monat|monat|mensual|mensile|per maand|al mese|por mes|par mois)\b`)
	yearlyRx      = regexp.MustCompile(`\b(annual\w*|yearly|per year|per annum|p a|year|jaehrlich\w*|jahres\w*|jahr|pro jahr|per jaar|annuel\w*|annuo|anual\w*)\b`)
	digitsRx      = regexp.MustCompile(`\b(numbers? only|only numbers?|in numbers|full numbers?|digits|nur zahlen|(provide|enter) a number|as a number)\b`)
	euroRx        = regexp.MustCompile(`(?i)€|\beuros?\b|\beur\b`)
	otherCurRx    = regexp.MustCompile(`(?i)[$£¥₹₺₴]|\b(usd|dollars?|gbp|pounds?|sterling|chf|franken|francs?|pln|z[lł]oty|czk|sek|nok|dkk|huf|ron|bgn|inr|lpa|cad|aud|nzd|sgd|hkd|jpy|yen|cny|try|brl|mxn|zar|aed|sar|ils|php|myr|idr|thb|vnd|krw|uah|rub)\b`)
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

// euroJob reports a job whose currency is the euro as far as its place says; known is false without a country.
func (p *person) euroJob() (euro, known bool) {
	for _, a := range p.jobCountries() {
		c := countryByCode(a.code)
		if c == nil {
			continue
		}
		known = true
		if strings.Contains(c.regions, "e") {
			return true, true
		}
	}
	return false, known
}

var salariesRx = regexp.MustCompile(`\b(12|13|14|x) (x )?(monats(loehne\w*|gehaelter\w*)|monthly (salaries|payments)|salaries|gehaelter\w*|mensualites|mensilita|pagas)\b|\b13 ?(th)? (month|monatslohn|monatsgehalt)\b`)

// inThousands: the field wants 75 for 75000.
var inThousands = regexp.MustCompile(`(?i)\bk ?(€|eur|euros?)|€ ?k\b|\b(in|en) (thousands?|tausend|tsd|milliers|miles)\b|\btsd\.? ?(€|eur)`)

// elsewhere reports a job in countries without the euro.
func (p *person) elsewhere() bool {
	euro, known := p.euroJob()
	return known && !euro
}

func salary(p *person, r *reading) (*Answer, bool) {
	if !salaryRx.MatchString(r.label) {
		return nil, false
	}
	const key = "fact:work.salary_expectation"
	lo, hi, ok := amounts(p.fact("work.salary_expectation"))
	if !ok || r.box() || r.q.Input == "date" {
		return nil, true
	}
	if r.q.Choice() {
		// "Select the currency", "gross annual or net monthly": the way the expectation is stored.
		currencies, forms := 0, 0
		for _, o := range r.opts {
			if m := currencyOptRx.FindStringSubmatch(o); m != nil && len(m[1]) == 3 {
				currencies++
			}
			if has(o, `^(gross|net|brutto|netto) (annual|yearly|monthly|jaehrlich|monatlich)$`) {
				forms++
			}
		}
		if n := len(r.opts); n > 1 && currencies == n {
			v, ok := r.only(func(_ int, o string) bool { return o == "eur" || strings.HasPrefix(o, "eur ") })
			return derived(v, ok, key)
		} else if n > 1 && forms == n {
			v, ok := r.only(func(_ int, o string) bool {
				return has(o, `^(gross|brutto) (annual|yearly|jaehrlich)$`)
			})
			return derived(v, ok, key)
		}
	}
	text := salariesRx.ReplaceAllString(r.label+" "+r.hint, " year ") // "13 monthly salaries" are a year
	wish := r.label
	if has(wish, `^((what is )?your )?(expected|desired) salary (or )?(day|daily|hourly) rate$`) {
		wish = "expected salary" // one of the two is enough, the answer says which
	}
	if inThousands.MatchString(r.q.Label + " " + r.q.Hint) {
		return nil, true
	}
	if has(r.label+" "+r.hint, `\b(local currency|in (your|the) currency|currency of the)\b`) {
		// Their own currency is the euro; a bare number in the one of another country would be read wrong.
		if local, _ := p.euroJob(); p.home == nil || !strings.Contains(p.home.regions, "e") || !local && digitsRx.MatchString(r.label+" "+r.hint) {
			return nil, true
		}
	}
	if notWishRx.MatchString(wish) || bonusRx.MatchString(r.label) && !plainRx.MatchString(r.label) {
		return nil, true
	}
	money := r.q.Label + " " + r.q.Hint + " " + strings.Join(r.q.Options, " ")
	euro := euroRx.MatchString(money)
	if !euro {
		if otherCurRx.MatchString(money) {
			return nil, true
		}
		if r.q.Choice() {
			if local, _ := p.euroJob(); !local {
				return nil, true
			}
		}
	} else if otherCurRx.MatchString(r.q.Label) {
		return nil, true
	}
	month := monthlyRx.MatchString(text) && !yearlyRx.MatchString(text)
	if monthlyRx.MatchString(text) && yearlyRx.MatchString(text) && !strings.Contains(r.label, "jahr") {
		return nil, true
	}
	if month {
		lo, hi = math.Round(lo/12), math.Round(hi/12)
	}
	if r.q.Choice() {
		v, ok := r.pickSpan(lo, amountSpan)
		if w, okHi := r.pickSpan(hi, amountSpan); lo != hi && (!okHi || w != v) {
			return nil, true
		}
		return derived(v, ok, key)
	}
	if !r.free() {
		return nil, true
	}
	if r.asks > 0 && has(r.ask, `^(are|is|would|do you (agree|accept)|bist|ist|passt)\b`) {
		return nil, true
	}
	v := strconv.Itoa(int(lo))
	if digitsRx.MatchString(text) {
		lo = hi // one number: the upper end of what they named
		v = strconv.Itoa(int(hi))
	}
	if hi != lo {
		v += "-" + strconv.Itoa(int(hi))
	}
	named := monthlyRx.MatchString(text) || yearlyRx.MatchString(text)
	switch {
	case digitsRx.MatchString(text):
		if !euro {
			if local, known := p.euroJob(); !known || !local {
				return nil, true // a bare number would be read in the wrong currency
			}
		}
	case euro && named:
	case p.elsewhere() && named: // a job that pays in another currency: say what the number is
		v += " EUR" + r.say(" gross per year", " brutto pro Jahr")
		if month {
			v = strings.Replace(strings.Replace(v, "year", "month", 1), "Jahr", "Monat", 1)
		}
	default:
		v += " EUR"
		if !named {
			v += r.say(" gross per year", " brutto pro Jahr")
		}
	}
	if r.q.MaxLength > 0 && len(v) > r.q.MaxLength {
		v = strings.Fields(v)[0]
	}
	return derived(v, true, key)
}
