package answers

import (
	"regexp"
	"slices"
)

// Export control: employers ask whether somebody is a citizen or resident of a country under sanctions, or a "U.S.
// person". The only citizenship of the user and the country they live in settle it; who named two stays to be asked.

var (
	sanctionedRx = regexp.MustCompile(`\b(cuba|iran|north korea|dprk|syria|crimea|donetsk|luhansk|embargoed countr\w*|sanctioned (nations?|countr\w*)|deemed export rule)\b`)
	sanctioned   = []string{"CU", "IR", "KP", "SY", "RU", "BY", "UA"}
	noneOfRx     = regexp.MustCompile(`^none\b|^not applicable\b|^n a$`)
	usPersonOpt  = regexp.MustCompile(`\bi am (not )?a u s person\b`)
	inThoseRx    = regexp.MustCompile(`\bi am (a|an|a current) (current )?(citizen|national|resident)`)
	additionalRx = regexp.MustCompile(`\b(additional|another|other|alternative|first)\b`)
)

func exportControl(p *person, r *reading) (*Answer, bool) {
	subject := r.label
	if r.q.Choice() && !sanctionedRx.MatchString(subject) { // "Please confirm whether any of the below applies"
		n := 0
		for _, o := range r.opts {
			if sanctionedRx.MatchString(o) {
				n++
			}
		}
		if n == 0 || len(r.opts) > 10 || !slices.ContainsFunc(r.opts, noneOfRx.MatchString) && !slices.ContainsFunc(r.opts, usPersonOpt.MatchString) {
			return nil, false
		}
	} else if !sanctionedRx.MatchString(subject) || !has(subject, `\b(citizen\w*|nationals?|nationality|residen\w*|foreign person|deemed export)\b`) {
		return nil, false
	}
	own := p.nationalityOf()
	if own == nil || p.home == nil || slices.Contains(sanctioned, own.code) || slices.Contains(sanctioned, p.home.code) || additionalRx.MatchString(r.ask) && !slices.ContainsFunc(r.opts, usPersonOpt.MatchString) || followUpRx.MatchString(r.label) {
		return nil, true
	}
	const nationality, country = "fact:personal.nationality", "fact:personal.country"
	may, why := p.mayWorkIn(countryByCode("US"))
	if v, ok := r.only(func(_ int, o string) bool {
		m := usPersonOpt.FindStringSubmatch(o)
		return m != nil && m[1] != "" && !inThoseRx.MatchString(o) && has(o, `\bnot a (current )?(citizen|national)`)
	}); ok && may == no {
		return derived(v, true, nationality, country, why)
	}
	if r.polar() || r.free() {
		v, ok := r.yesNo(false, true)
		return derived(v, ok, nationality, country)
	}
	v, ok := r.only(func(_ int, o string) bool { return noneOfRx.MatchString(o) })
	return derived(v, ok, nationality, country)
}
