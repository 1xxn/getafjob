package answers

import (
	"regexp"
	"slices"
	"strings"
)

// Work permits and sponsorship. The user says once where they may work without a visa; after that every other
// country means no. The question decides which country counts and which way round it is asked.

var (
	rightsRx = regexp.MustCompile(`\b(sponsor\w*|visa|visums?|work (permit|authori[sz]ation\w*|autorisation)|working (permit|rights)|permit to work|permission to work|right to work|right of work|legal(ly)? .{0,40}work|authori[sz](ed|ation) .{0,40}work|eligible to (legally )?(work|be employed)|eligibility to work|(employment|work) eligibility|eligibility .{0,20}permit|entitled to work|allowed to work|permitted to work|able to legally work|immigration|` +
		`arbeitserlaubnis|arbeitsgenehmigung|arbeitsberechtigung|aufenthalts\w*|(berechtigt|befugt) .{0,60}(arbeiten|arbeit)|darf\w* (du |sie |ich )?.{0,50}\b(arbeiten|arbeit)|arbeitsbewilligung|arbeiten .{0,20}berechtigt|zugang zum .{0,20}arbeitsmarkt|(eu|deutsche) staats(buerger|angehoerig)\w*|work auth\w*|(eu|eea|efta) (passport|citizen\w*|work permit))\b`)
	// needsRx: the question asks whether they need help; everything else asks whether they may work.
	needsRx = regexp.MustCompile(`\b((require|need|requires?|needing|benoetig\w*|brauch\w*) .{0,140}\b(sponsor\w*|visa|visums?|immigration|work permit|permit|work authori[sz]ation|authori[sz]ation to work|assistance|support|unterstuetzung|arbeitserlaubnis)|sponsor you|(visa|sponsorship|work permit) requirement|special work authori[sz]ation|commence .{0,30}immigration|on a visa|(sponsorship|visa) (required|needed))\b`)
	// mayRx: words that ask for the right itself.
	mayRx = regexp.MustCompile(`\b(authori[sz]ed|authori[sz]ation to work|legally|legal right|right to work|eligible|eligibility|entitled|allowed to work|permitted|permission|able to .{0,10}work|valid .{0,20}(permit|visa)|have .{0,20}(work|working) (permit|authori[sz]ation\w*|rights)|working permit|berechtigt|befugt|darf\w* (du |sie )?.{0,50}arbeiten|arbeitsbewilligung|aufenthalts\w*|arbeitserlaubnis|arbeitsberechtigung|arbeitsgenehmigung|zugang zum|staats(buerger|angehoerig)\w*|passport|citizen\w*)\b`)
	// withoutRx: "authorized to work without sponsorship" and "and do not require a visa" still ask for the right.
	withoutRx = regexp.MustCompile(`\b(without .{0,60}(sponsor\w*|visa|permit|restriction\w*)|(do not|don t|not) (require|need) .{0,40}(sponsor\w*|visa)|ohne .{0,40}(visum|sponsor\w*|visa))\b`)
	// kindRx: the type of a permit, its end or its papers; only the user knows.
	kindRx      = regexp.MustCompile(`\b(what|which) (type|kind|visa)|until when|expir\w*|linked to|h 1b? (visa|status)$|specify|elaborate|please (explain|provide)|c permit|relocation sponsorship|security sponsorship|proof of\b`)
	residenceRx = regexp.MustCompile(`\b(country (of|where you|in which you|with which you|you) (are )?(residence|currently |reside|live)\w*|country .{0,12}(reside|live)|your (current )?(country of residence|location)|current location|where you (live|reside)|in dem du derzeit wohnst|wohnsitzland)\b`)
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
			if t == yes && !p.hasEU() || t == no && p.somewhereInEU() {
				t = unknown // a permit for one EU country is neither a yes nor a no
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

// somewhereInEU reports a right to work in single EU countries.
func (p *person) somewhereInEU() bool {
	for part := range strings.SplitSeq(p.fact("work.work_countries"), ";") {
		if c := countryByName(part, false); c != nil && strings.Contains(c.regions, "E") {
			return true
		}
	}
	return false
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
		if a.code == "" && a.holds(p.home) {
			return []area{{code: p.home.code}} // "US or EU, remote"
		}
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
	if len(out) == 0 && p.worksFromHome() && !p.tiedAbroad() {
		return []area{{code: p.home.code}} // "Remote": they work from where they live
	}
	if p.home != nil {
		if own := (area{code: p.home.code}); slices.Contains(out, own) || len(out) == 1 && out[0].code == "" && out[0].holds(p.home) {
			return []area{own}
		}
	}
	return out
}

func workRights(p *person, r *reading) (*Answer, bool) {
	described := !rightsRx.MatchString(r.ask) && !rightsRx.MatchString(r.label)
	if described {
		n := 0 // "Which applies to you?", and the options tell about permits
		for _, o := range r.opts {
			if s := readPermit(o, 0); s.needs || s.none || s.free && has(o, `\b(right to|authori[sz]ed|visa|sponsor\w*|permit)\b`) {
				n++
			}
		}
		if n < 2 {
			return nil, false
		}
	}
	ask := r.ask
	if !rightsRx.MatchString(ask) && has(ask, `\b(need|require|benoetig\w*) (one|it|this|that|this support|eines?)\b`) {
		ask = match(`\b(one|it|this support|this|that|eines?)\b`).ReplaceAllString(ask, "visa sponsorship") // what the sentence before names
	}
	if !described && !rightsRx.MatchString(ask) {
		// The sentence that asks is about something else; the permit is only mentioned around it.
		if r.asks > 0 {
			return nil, false
		}
		ask = r.label
	}
	if tripRx.MatchString(ask) || aboutPermitRx.MatchString(ask) || helpRx.MatchString(ask) || has(ask, `\brelocation\b.*\b(or|and)\b.*\bvisa\b|\bvisa\b.*\b(or|and)\b.*\brelocation\b`) && needsRx.MatchString(ask) {
		return nil, true // how long a permit is good, or help with more than the visa
	}
	if v, basis, ok := p.rightsInWords(r); ok {
		return derived(v, true, basis...)
	}
	if strings.Contains(ask, "nationalit") && !r.q.Choice() || kindRx.MatchString(ask) && !r.q.Choice() || has(ask, `\b(citizen|national) of\b|\bu s citizen\b`) && r.simplePolar() {
		return nil, true
	}
	raw := match(`\((Skip|skip|e\.g|E\.G|For example|for example)[^)]*\)?`).ReplaceAllString(r.raw, "")
	// "An EU passport or a valid permit": the permit is for the country of the job.
	if has(ask, `\b(eu|eea|efta) (\w+ )?(passport|citizen\w*|staats\w*)\b.*\b(or|oder)\b.*\b(permit|visa|\w*erlaubnis|authori[sz]ation)\b`) {
		raw = match(`(?i)\b(EU|EEA|EFTA)\b[- ]?`).ReplaceAllString(raw, "")
	}
	areas := areasIn(raw)
	residence := residenceRx.MatchString(ask) || has(ask, `\bthat location\b`) || workFromRx.MatchString(ask) && p.worksFromHome()
	if len(areas) == 0 && !residence && raw == r.raw {
		if areas = areasIn(r.q.Label); r.asks > 0 && has(r.label, `^(non )?us applicants`) {
			return nil, true
		}
	}
	if len(areas) == 0 && described {
		areas = areasIn(strings.Join(r.q.Options, " "))
	}
	if len(areas) == 0 && !residence {
		for _, s := range spotsIn(raw, true) {
			areas = append(areas, area{code: s.code})
		}
	}
	basis := []string{}
	switch {
	case has(ask, `\b(are|do) you (currently |already |all )?(located|based|living|residing|live|reside)\b`) && len(areas) > 0 && !has(ask, `\brelocat\w*`):
		// "Are you based in Ireland and do you have the right to work there?" wants both.
		here := p.atHome(nil, areas, false)
		may, why := p.mayWorkIn(p.home)
		out := both(here, may)
		if out == unknown || !r.simplePolar() {
			return nil, true
		}
		v, ok := r.yesNo(out == yes, true)
		return derived(v, ok, "fact:personal.country", why)
	case len(areas) > 0:
		if strings.Contains(ask, " or the specific country") {
			areas, basis = p.jobCountries(), []string{"job:location"}
		}
	case residence:
		if p.home == nil {
			return nil, true
		}
		areas, basis = []area{{code: p.home.code}}, []string{"fact:personal.country"}
	case choseRx.MatchString(ask) && len(p.jobCountries()) != 1, has(ask, `\bh 1b\b`) && p.worksFromHome() && len(p.jobAreas) == 0:
		return nil, true
	default:
		areas, basis = p.jobCountries(), []string{"job:location"}
	}
	if r.q.Choice() && !r.polar() && has(ask, `\b(one|any) of\b`) && p.home != nil {
		if may, why := p.mayWorkIn(p.home); may == yes {
			a, _ := p.homeOption(r)
			if a != nil {
				a.Basis = Basis(a.Basis, why)
			}
			return a, true
		}
		return nil, true
	}
	may, why := p.rightsIn(areas)
	if len(areas) == 0 || may == unknown {
		return nil, true
	}
	basis = append([]string{why}, basis...)

	if has(ask, `^(in )?(what|which|please|share|describe)\b`) && !r.q.Choice() {
		if !has(ask, `\b(countr\w*|where)\b.*\b(right to work|authori[sz]ed|work permit)\b`) || p.fact("work.work_countries") == "" {
			return nil, true // a status in words
		}
		places := strings.ReplaceAll(p.fact("work.work_countries"), ";", ",")
		if isEU(places) {
			places = r.say("EU, EEA and Switzerland", "EU, EWR und Schweiz")
		}
		return derived(places, r.free(), "fact:work.work_countries")
	}
	if r.free() && r.asks == 0 && len(strings.Fields(ask)) > 3 && !has(ask, `^(do|are|will|would|have|can|bist|sind|hast|haben)\b`) {
		return nil, true
	}
	if has(strings.ReplaceAll(ask, "permanent resident", ""), `\b(permanent|indefinite|unlimited|dauerhaft\w*|unbefristet\w*)\b`) && !p.citizenIn(areas) {
		return nil, true // the user said that they may work there, not for how long
	}
	needs := needsRx.MatchString(ask) && (!withoutRx.MatchString(ask) || !mayRx.MatchString(ask))
	if v, ok := p.rightsOption(r, may, areas); ok {
		if optCitizenRx.MatchString(words(v)) || has(words(v), `\bmy nationality\b`) {
			basis = append(basis, "fact:personal.nationality")
		}
		return derived(v, true, basis...)
	}
	if r.q.Choice() && (!r.polar() || r.describesPermit()) {
		return nil, true // no option says what is true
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
	optNeedRx      = regexp.MustCompile(`\b(sponsor\w*|visa|visum|permit|support|assistance|erlaubnis|genehmigung)\b`)
	optRefuseRx    = regexp.MustCompile(`\b(not|no|don t|without|never|nein|nicht|kein\w*|ohne|neither)\b`)
	optCitizenRx   = regexp.MustCompile(`\b(citizen\w*|national|nationals|nationality|passport|(\w+ )?buerger\w*|staats(buerger|angehoerig)\w*|swiss nationals?)\b`)
	optNoCitizenRx = regexp.MustCompile(`\b(non|not|family|spouse|partner|former|another|different)\b`)
)

// rightsOption picks from options that describe a status instead of a plain yes or no.
func (p *person) rightsOption(r *reading, may tri, areas []area) (string, bool) {
	if !r.describesPermit() && (len(r.opts) < 3 || !slices.ContainsFunc(r.opts, func(o string) bool {
		return laterOptRx.MatchString(o) || notYetOptRx.MatchString(o) || nowOptRx.MatchString(o)
	})) {
		return "", false
	}
	return p.permitChoice(r, may, areas)
}

// citizenOption picks the option that names the user's citizenship, or the one for citizens of the country asked about.
func (p *person) citizenOption(r *reading, areas []area) (string, bool) {
	own := p.nationalityOf()
	if own == nil {
		return "", false
	}
	named := func(o string) (mine, others bool) {
		for i := range countries {
			c := &countries[i]
			for _, w := range append([]string{words(c.en), words(c.de)}, c.people...) {
				if w != "" && strings.Contains(" "+o+" ", " "+w+" ") || c.code == "US" && has(o, `\b(us|u s) citizen`) {
					mine, others = mine || c.code == own.code, others || c.code != own.code
				}
			}
		}
		return mine, others
	}
	citizen := func(o string) bool { return optCitizenRx.MatchString(o) && !optNoCitizenRx.MatchString(o) }
	if v, ok := r.only(func(_ int, o string) bool { mine, _ := named(o); return mine && citizen(o) }); ok {
		return v, true
	}
	if !p.citizenIn(areas) {
		return "", false
	}
	home := len(areas) > 0 && areas[0].code == own.code
	return r.only(func(_ int, o string) bool {
		if !citizen(o) {
			return false
		}
		if elsewhereCitizenRx.MatchString(o) {
			return !home
		}
		if has(o, `\b(eu|eea|ewr|efta)\b|\bmy nationality\b`) {
			return true
		}
		_, others := named(o)
		return home && !others
	})
}

// tripRx is a journey, for which somebody may need a visa without working there.
var tripRx = regexp.MustCompile(`\b(business )?(trips?|travels?|travelling|traveling|visits?|dienstreisen?|interviews?|to enter|work(ing)? (with|on|under) an? (\w+ )?(permit|visa)|from (abroad|another country|other countries|outside)|aus dem ausland)\b`)

// aboutPermitRx asks how long or for what a permit is good.
var aboutPermitRx = regexp.MustCompile(`^(is|are|does|do|will|can|could|has|when|how long|until when|ist|laeuft|wie lange) (your|the|my|deine?|ihre?)?\b.{0,30}\b(visa|visum|permit|authori[sz]ation|status|\w*erlaubnis)\b.*\b(limited|temporary|expir\w*|valid|bound|until|befristet|gueltig|laeuft)\b`)

// elsewhereCitizenRx: a citizen of another country who may work in this one all the same.
var elsewhereCitizenRx = regexp.MustCompile(`\bcitizen of (a|an|another|any) (\w+ )?country (with|that|whose)\b|\bfreedom of movement\b|\bfree movement\b`)

// citizenIn reports areas the user may work in for good, as a citizen of them or of the EU.
func (p *person) citizenIn(areas []area) bool {
	own := p.nationalityOf()
	if own == nil || len(areas) == 0 {
		return false
	}
	for _, a := range areas {
		c := countryByCode(a.code)
		free := strings.ContainsAny(own.regions, "EAS") && (c != nil && strings.ContainsAny(c.regions, "EAS") || c == nil && !strings.ContainsAny(a.letters, "Bx") && strings.Contains(a.letters, "E"))
		if a.code != own.code && !free {
			return false
		}
	}
	return true
}

var (
	workFromRx     = regexp.MustCompile(`\b(country|location|place) (where|in which|from which|you) .{0,12}(intend|plan\w*|want|will|would)\b`)
	rightsStatusRx = regexp.MustCompile(`^((please )?(specify|state|describe|what is) )?(your )?(work eligibility|eligibility to work)\b|\b(work authori[sz]ation|right to work|visa|immigration|work permit|residency) status\b|\bstatus of your (work permit|visa|right to work)\b|\b(type|kind) of (a )?(work|working|residence) (permit|authori[sz]ation)\b|\bbasis .{0,30}\b(right to work|authori[sz]ed)\b`)
)

// tiedAbroad reports a posting or a form that wants people in places the user does not live in.
func (p *person) tiedAbroad() bool {
	if match(`\b(amer|americas?|latam|latin america|north america|apac|asia)\b`).MatchString(p.jobWords) {
		return true
	}
	if slices.ContainsFunc(p.page, func(q Question) bool { return p.offersOnlyElsewhere(read(q, p.k.Job.Language)) }) {
		return true
	}
	if slices.ContainsFunc(p.page, func(q Question) bool { // a form made for people in the USA
		return americanRx.MatchString(words(q.Label)) || len(q.Options) > 2 && !slices.ContainsFunc(q.Options[:3], func(o string) bool { return !strings.HasPrefix(strings.TrimSpace(o), "$") })
	}) {
		return true
	}
	for _, s := range sentences(p.k.Job.Title + "\n" + p.k.Job.Description) {
		if !match(`(?i)\b(only|must|need to|required to|eligible|authori[sz]ed|based in|reside|located in|within|nur|muss|wohnhaft)\b`).MatchString(s) {
			continue
		}
		if areas := areasIn(s); len(areas) > 0 && !slices.ContainsFunc(areas, func(a area) bool { return a.holds(p.home) }) {
			return true
		}
	}
	return false
}

var americanRx = regexp.MustCompile(`\b(what|which) (us )?state (do|are|did) you\b|\bsocial security number\b|\bstate of residence\b`)

// worksFromHome reports a remote job that names no town: the user would do it from where they live.
func (p *person) worksFromHome() bool {
	return remoteRx.MatchString(p.jobWords) && len(p.jobSpots) == 0 && p.home != nil &&
		(len(p.jobAreas) > 0 || strings.TrimSpace(anywhereWords.ReplaceAllString(p.jobWords, "")) == "")
}

// anywhereWords name no place; what else stands in "Maryland Remote" does.
var anywhereWords = regexp.MustCompile(`\b(fully|100|hybrid|remote\w*|anywhere|home|office|homeoffice|telearbeit|telework|or|oder|and|und|work|from|in|within|the|global|globally|worldwide|weltweit|other|eligible|locations?|standort|standorte|position|only|moeglich|possible|bundesweit|deutschlandweit)\b`)

// rightsInWords describes the right to work where a form wants the status in words. Only a citizen's needs no papers.
func (p *person) rightsInWords(r *reading) (string, []string, bool) {
	if !r.free() || r.q.Input == "date" || !rightsStatusRx.MatchString(r.label) || has(r.label, `\b(proof|number)\b`) {
		return "", nil, false
	}
	areas := areasIn(r.q.Label)
	if len(areas) == 0 {
		if areas = p.jobCountries(); (residenceRx.MatchString(r.label) || workFromRx.MatchString(r.label) && p.worksFromHome()) && p.home != nil {
			areas = []area{{code: p.home.code}}
		}
	}
	if may, why := p.rightsIn(areas); may == yes && p.citizenIn(areas) {
		own := p.nationalityOf()
		v := r.say("Citizen of "+own.en+", no visa or sponsorship needed", "Staatsangehörigkeit "+own.de+", kein Visum nötig")
		if areas[0].code != own.code {
			v = r.say("EU citizen ("+own.en+"), no visa or sponsorship needed", "EU-Staatsangehörigkeit ("+own.de+"), kein Visum nötig")
		}
		return v, []string{"fact:personal.nationality", why}, true
	}
	return "", nil, false
}

// tiedToVisa answers "is your work authorization linked to a work visa": a citizen's is not, and who has none has no
// linked one either.
func (p *person) tiedToVisa(r *reading) (string, []string, bool) {
	if !r.simplePolar() || !r.q.Choice() || !has(r.ask, `\b(work authori[sz]ation|right to work|permission to work) (linked|tied|based|dependent) (to|on)\b.*\b(visa|permit)\b`) {
		return "", nil, false
	}
	areas := p.jobCountries()
	if len(areas) == 0 && has(r.ask, `\b(h ?1 ?b?|stem opt|opt|tn)\b`) {
		areas = []area{{code: "US"}} // visas of the United States
	}
	may, why := p.rightsIn(areas)
	if may == unknown || may == yes && !p.citizenIn(areas) {
		return "", nil, false
	}
	v, ok := r.yesNo(false, false)
	return v, []string{why, "job:location"}, ok
}
