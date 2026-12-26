package discovery

import (
	"regexp"
	"strconv"
	"strings"
)

const (
	payCurrency = `(€|\$|£|EUR|USD|GBP|CHF|Euro)`
	payAmount   = `([0-9]{1,3}(?:[.,' ][0-9]{3})+|[0-9]{2,3}\s?k|[0-9]{5,6})`
	payTo       = `\s*(?:-|–|—|to|bis|and|und)\s*`
	payYear     = `[^.\n]{0,25}?(?:/\s?ye?a?r|p\.\s?a\.|per (?:year|annum)|a year|annual|jährlich|pro jahr|im jahr|jahresgehalt|brutto)`
)

var (
	// The currency stands before the amount or behind it; a range counts anywhere, one amount only as a yearly one.
	payPatterns = []struct {
		rx          *regexp.Regexp
		cur, lo, hi int
	}{
		{regexp.MustCompile(`(?i)` + payCurrency + `\s*` + payAmount + payTo + `(?:` + payCurrency + `\s*)?` + payAmount), 1, 2, 4},
		{regexp.MustCompile(`(?i)` + payAmount + `\s*(?:€|EUR|Euro)?` + payTo + payAmount + `\s*` + payCurrency), 3, 1, 2},
		{regexp.MustCompile(`(?i)` + payCurrency + `\s*` + payAmount + payYear), 1, 2, 2},
		{regexp.MustCompile(`(?i)` + payAmount + `\s*` + payCurrency + payYear), 2, 1, 1},
	}
	// notPay are words before an amount that is money of another kind.
	notPay = regexp.MustCompile(`(?i)(revenue|umsatz|funding|finanzierung|budget|invest|bonus|prämie|prize|preisgeld|customers|kunden|raised)[^.\n]{0,40}$`)
)

// PayInText reads a yearly pay range such as "€60k to €75k" or "65.000 bis 80.000 Euro" from the text of a posting. Only
// sizes a yearly salary has count: a monthly or hourly amount or a stray "€5" is none.
func PayInText(text string) (lo, hi int, currency string) {
	for _, p := range payPatterns {
		for _, m := range p.rx.FindAllStringSubmatchIndex(text, 5) {
			part := func(i int) string { return text[m[2*i]:m[2*i+1]] }
			if notPay.MatchString(text[max(0, m[0]-60):m[0]]) {
				continue
			}
			lo, hi = payNumber(part(p.lo)), payNumber(part(p.hi))
			if lo > hi {
				lo, hi = hi, lo
			}
			if lo < 20_000 || hi > 600_000 || hi > 4*lo {
				continue
			}
			currency = strings.ToUpper(part(p.cur))
			if c := map[string]string{"€": "EUR", "$": "USD", "£": "GBP", "EURO": "EUR"}[currency]; c != "" {
				currency = c
			}
			return lo, hi, currency
		}
	}
	return 0, 0, ""
}

func payNumber(s string) int {
	s = strings.ToLower(s)
	thousands := strings.HasSuffix(s, "k")
	v, _ := strconv.ParseInt(strings.Map(func(r rune) rune {
		if r < '0' || r > '9' {
			return -1
		}
		return r
	}, s), 10, 32)
	n := int(v)
	if thousands {
		n *= 1000
	}
	return n
}

// withPay fills the pay from the text where the source names none.
func (p Posting) withPay() Posting {
	if p.SalaryMin == 0 && p.SalaryMax == 0 {
		p.SalaryMin, p.SalaryMax, p.SalaryCurrency = PayInText(p.Description)
	}
	return p
}
