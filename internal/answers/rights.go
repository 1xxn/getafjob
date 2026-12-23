package answers

import (
	"regexp"
	"slices"
	"strings"
)

// Work permits and sponsorship. The user says once where they may work without a visa; after that every other
// country means no. The question decides which country counts and which way round it is asked.

var (
	rightsRx = regexp.MustCompile(`\b(sponsor\w*|visa|visum|work (permit|authori[sz]ation\w*|autorisation)|working (permit|rights)|permit to work|permission to work|right to work|right of work|legal(ly)? .{0,40}work|authori[sz](ed|ation) .{0,40}work|eligible to (legally )?(work|be employed)|eligibility to work|eligibility .{0,20}permit|entitled to work|allowed to work|permitted to work|able to legally work|immigration|` +
		`arbeitserlaubnis|arbeitsgenehmigung|arbeitsberechtigung|aufenthalts\w*|berechtigt .{0,60}(arbeiten|arbeit)|arbeiten .{0,20}berechtigt|zugang zum .{0,20}arbeitsmarkt|(eu|deutsche) staats(buerger|angehoerig)\w*|work auth\w*|(eu|eea|efta) (passport|citizen\w*|work permit))\b`)
	// needsRx: the question asks whether they need help; everything else asks whether they may work.
	needsRx = regexp.MustCompile(`\b((require|need|requires?|needing|benoetig\w*|brauch\w*) .{0,140}\b(sponsor\w*|visa|visum|immigration|work permit|permit|work authori[sz]ation|assistance|support|unterstuetzung|arbeitserlaubnis)|sponsor you|special work authori[sz]ation|commence .{0,30}immigration|on a visa|(sponsorship|visa) (required|needed))\b`)
	// mayRx: words that ask for the right itself.
	mayRx = regexp.MustCompile(`\b(authori[sz]ed|authori[sz]ation to work|legally|legal right|right to work|eligible|eligibility|entitled|allowed to work|permitted|permission|able to .{0,10}work|valid .{0,20}(permit|visa)|have .{0,20}(work|working) (permit|authori[sz]ation\w*|rights)|working permit|berechtigt|arbeitserlaubnis|arbeitsberechtigung|arbeitsgenehmigung|zugang zum|staats(buerger|angehoerig)\w*|passport|citizen\w*)\b`)
	// withoutRx: "authorized to work without sponsorship" and "and do not require a visa" still ask for the right.
	withoutRx = regexp.MustCompile(`\b(without .{0,60}(sponsor\w*|visa|permit|restriction\w*)|(do not|don t|not) (require|need) .{0,40}(sponsor\w*|visa)|ohne .{0,40}(visum|sponsor\w*|visa))\b`)
	// kindRx: the type of a permit, its end or its papers; only the user knows.
	kindRx      = regexp.MustCompile(`\b(what|which) (type|kind|visa)|until when|expir\w*|linked to|h 1b? (visa|status)$|specify|elaborate|please (explain|provide)|immigration timelines|c permit|relocation sponsorship|security sponsorship|proof of\b`)
	residenceRx = regexp.MustCompile(`\b(country (of|where you|in which you|with which you|you) (residence|currently |reside|live)\w*|country .{0,12}(reside|live)|your (current )?(country of residence|location)|current location|where you (live|reside)|in dem du derzeit wohnst|wohnsitzland)\b`)
	choseRx     = regexp.MustCompile(`\b(you selected|selected|you chose|intend to|plan\w* to work|wish to work|want to work from)\b`)
)

// mayWorkIn says whether the user may work in a country without a visa.
func (p *person) mayWorkIn(c *country) (tri, string) {
	if c == nil {
		return unknown, ""
	}
	inside := strings.ContainsAny(c.regions, "EAS")
	if places := p.fact("work.work_countries"); places != "" {
		for part := range strings.SplitSeq(places, ";") {
			if own := countryByName(part, false); own != nil && own.code == c.code || inside && isEU(part) {
				return yes, "fact:work.work_countries"
			}
		}
		return no, "fact:work.work_countries"
	}
	if inside {
		for part := range strings.FieldsFuncSeq(p.fact("personal.nationality"), func(r rune) bool { return strings.ContainsRune(",;/", r) }) {
			if own := countryByName(part, true); own != nil && strings.ContainsAny(own.regions, "EAS") {
				return yes, "fact:personal.nationality"
			}
		}
		if p.factTri("work.work_authorized_eu") == no {
			return no, "fact:work.work_authorized_eu"
		}
	}
	return unknown, ""
}

func isEU(s string) bool {
	switch words(s) {
	case "eu", "european union", "europaeische union", "eea", "eu eea", "eu eea ch", "ewr":
		return true
	}
	return false
}

// rightsIn says whether the user may work in all or none of the areas; mixed answers stay unknown.
func (p *person) rightsIn(areas []area) (tri, string) {
	out, basis := unknown, ""
	for i, a := range areas {
		var t tri
		var b string
		switch {
		case a.code != "":
			t, b = p.mayWorkIn(countryByCode(a.code))
		case strings.Contains(a.letters, "E") && !strings.ContainsAny(a.letters, "Bx"), a.dach:
			t, b = p.mayWorkIn(countryByCode("BE")) // any EU country stands for all of them
			if t == yes && !p.hasEU() {
				t = unknown
			}
		default:
			return unknown, ""
		}
		if t == unknown || i > 0 && t != out {
			return unknown, ""
		}
		out, basis = t, b
	}
	return out, basis
}

func (p *person) hasEU() bool {
	for part := range strings.SplitSeq(p.fact("work.work_countries"), ";") {
		if isEU(part) {
			return true
		}
	}
	return p.fact("work.work_countries") == ""
}

// jobCountries are the countries of the job. When the job is offered in the country the user lives in, only that one
// counts: they would work there.
func (p *person) jobCountries() []area {
	var out []area
	for _, a := range p.jobAreas {
		if a.code != "" {
			out = append(out, a)
		}
	}
	for _, s := range p.jobSpots {
		if a := (area{code: s.code}); s.code != "" && !slices.Contains(out, a) {
			out = append(out, a)
		}
	}
	if len(out) == 0 {
		out = p.jobAreas // "Remote, Europe"
	}
	if p.home != nil {
		if own := (area{code: p.home.code}); slices.Contains(out, own) || len(out) == 1 && out[0].code == "" && out[0].holds(p.home) {
			return []area{own}
		}
	}
	return out
}

func workRights(p *person, r *reading) (*Answer, bool) {
	if !rightsRx.MatchString(r.ask) && !rightsRx.MatchString(r.label) {
		return nil, false
	}
	ask := r.ask
	if !rightsRx.MatchString(ask) {
		// The sentence that asks is about something else; the permit is only mentioned around it.
		if r.asks > 0 {
			return nil, false
		}
		ask = r.label
	}
	if strings.Contains(ask, "nationalit") || kindRx.MatchString(ask) || has(ask, `\b(citizen|national) of\b|\bu s citizen\b`) {
		return nil, true
	}
	areas := areasIn(r.raw)
	if len(areas) == 0 {
		areas = areasIn(r.q.Label)
	}
	if len(areas) == 0 {
		for _, s := range spotsIn(r.raw, true) {
			areas = append(areas, area{code: s.code})
		}
	}
	basis := []string{}
	switch {
	case len(areas) > 0:
		if strings.Contains(ask, " or the specific country") {
			areas, basis = p.jobCountries(), []string{"job:location"}
		}
	case residenceRx.MatchString(ask):
		if p.home == nil {
			return nil, true
		}
		areas, basis = []area{{code: p.home.code}}, []string{"fact:personal.country"}
	case choseRx.MatchString(ask):
		return nil, true
	default:
		areas, basis = p.jobCountries(), []string{"job:location"}
	}
	may, why := p.rightsIn(areas)
	if len(areas) == 0 || may == unknown {
		return nil, true
	}
	basis = append([]string{why}, basis...)

	needs := needsRx.MatchString(ask) && !(withoutRx.MatchString(ask) && mayRx.MatchString(ask))
	if v, ok := p.rightsOption(r, may, areas); ok {
		return derived(v, true, basis...)
	}
	if r.q.Choice() && !r.polar() {
		return nil, true
	}
	if !needs && !mayRx.MatchString(ask) && !withoutRx.MatchString(ask) {
		// "Visa" or "Work authorization" alone: text would have to name a status.
		return nil, true
	}
	answer := may
	if needs {
		answer = may.not()
	}
	v, ok := r.yesNo(answer == yes, true)
	return derived(v, ok, basis...)
}

var (
	optNeedRx    = regexp.MustCompile(`\b(sponsor\w*|visa|visum|permit|support|assistance|erlaubnis|genehmigung)\b`)
	optRefuseRx  = regexp.MustCompile(`\b(not|no|don t|without|never|nein|nicht|kein\w*|ohne|neither)\b`)
	optLaterRx   = regexp.MustCompile(`\b(future|later|zukunft|spaeter|temporary|renew\w*|extend|expire\w*|befristet)\b`)
	optCitizenRx = regexp.MustCompile(`\b(citizen\w*|national|nationals|nationality|passport|staats(buerger|angehoerig)\w*|swiss nationals?)\b`)
	optMayRx     = regexp.MustCompile(`\b(authori[sz]ed|unrestricted|entitled|right to work|eligible|legally|any employer|berechtigt)\b`)
)

// rightsOption picks from options that describe a status instead of yes or no.
func (p *person) rightsOption(r *reading, may tri, areas []area) (string, bool) {
	if !r.q.Choice() {
		return "", false
	}
	long := 0
	for _, o := range r.opts {
		if len(strings.Fields(o)) > 3 {
			long++
		}
	}
	if long < 2 && len(r.opts) < 3 {
		return "", false
	}
	// Options by citizenship need the nationality.
	citizens := 0
	for _, o := range r.opts {
		if optCitizenRx.MatchString(o) {
			citizens++
		}
	}
	if citizens > 0 {
		own := countryByName(p.fact("personal.nationality"), true)
		if own == nil {
			return "", false
		}
		if v, ok := r.only(func(i int, o string) bool {
			if !optCitizenRx.MatchString(o) || has(o, `\b(non|not|family|spouse)\b`) {
				return false
			}
			for _, w := range append([]string{words(own.en), words(own.de)}, own.people...) {
				if strings.Contains(" "+o+" ", " "+w+" ") {
					return true
				}
			}
			return false
		}); ok {
			return v, true
		}
		if !strings.ContainsAny(own.regions, "EAS") {
			return "", false
		}
		return r.only(func(i int, o string) bool {
			return optCitizenRx.MatchString(o) && !has(o, `\b(non|not|family|spouse)\b`) &&
				has(o, `\b(eu|eea|ewr|efta)\b`)
		})
	}
	if may != yes {
		return "", false // what kind of help they need is theirs to say
	}
	// Free to work: the option that states the right, or no need, with no condition attached.
	return r.only(func(_ int, o string) bool {
		if optLaterRx.MatchString(o) && !optRefuseRx.MatchString(o) || openOptRx.MatchString(o) {
			return false
		}
		need, refuse := optNeedRx.MatchString(o), optRefuseRx.MatchString(o)
		switch {
		case need:
			return refuse && !has(o, `\b(i have|holding|hold) (a|an)\b|not (currently )?(authori[sz]ed|have)|do not have|n t have|status to work`)
		case refuse:
			return stance(o) < 0 && needsRx.MatchString(r.ask) && !has(o, `\b(not (currently )?(legally )?(authori[sz]ed|eligible)|do not have)\b`)
		}
		return optMayRx.MatchString(o)
	})
}
