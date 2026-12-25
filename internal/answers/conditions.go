package answers

import (
	"regexp"
	"slices"
	"strings"
)

// Questions that hang on a condition: "If you are based in the US, ...", "US applicants: ...", "If you hold a visa,
// ...". When the facts say that the condition does not hold, the question is not applicable; when it holds, what is
// left of the question is asked on its own.

var (
	// condRx cuts the condition about a place off a question.
	condRx = regexp.MustCompile(`(?i)^\W*((?:if|for|falls|wenn)\b[^:?]{3,90}?|(?:non[- ]?)?(?:U\.?S\.?A?|U\.?K\.?|EU|[A-Z][a-z]+)(?:[- ]based)?\s(?:applicants|candidates|residents)(?:\sonly)?)\s*(?:[,:]|\bplease\b|\bare you\b|\bdo you\b|\bin (?:what|which)\b|\bwhat\b|\s[-–]\s)(.+)$`)
	// condLivesRx: the condition is about where the applicant lives, not about the place of the job.
	condLivesRx = regexp.MustCompile(`\b(based|located|live|living|reside|residing|residents?|applicants|candidates|wohnst|wohnen|lebst|ansaessig)\b`)
	condOtherRx = regexp.MustCompile(`\b(office|position|role|job|apply|applying|willing|near|commut\w*|require|need)\b`)
	condOutRx   = regexp.MustCompile(`^non\b|\b(outside|not (based|located|living|residing)|ausserhalb)\b`)

	condRemoteRx = regexp.MustCompile(`(?i)^\W*(?:if|for)\b[^,:?]{0,40}\bremote(?:ly)?\b[^,:?]{0,25}[,:]\s*(.+)$`)

	// condDoneRx: "If you are already part of the gaming industry, ..."
	condDoneRx = regexp.MustCompile(`(?i)^\W*if you (?:are already|have (?:already )?(?:worked|used|built|led)|already|work)\b([^,?]{3,90}),`)

	condDegreeRx = regexp.MustCompile(`(?i)^\W*if you\b[^,:?]{0,20}\b(?:graduated?|university|college|degree)\b[^,:?]{0,40}[,:]\s*(.+)$`)

	condWorkedRx    = regexp.MustCompile(`^if you (have )?(previously |already |ever |currently )?(been employed|worked|work|were employed) (by|for|at|with|here)\b`)
	condClearanceRx = regexp.MustCompile(`^if you (currently |already )?(hold|have|possess) .{0,20}\bclearance\b`)
	condVisaRx      = regexp.MustCompile(`^if you (currently |already )?(hold|have|are on|possess) (a |an )?(valid )?(work )?(visa|permit)\b|\b(visa (are you|do you) (currently )?(on|hold)|until when is your current (visa|permit)|your current (visa|permit) (valid|expir\w*))\b`)
	condReferredRx  = regexp.MustCompile(`^(if (you (were|have been|are|got) (referred|recommended)|(an?|one of our) .{0,30}(referred|recommended) you)|(falls|wenn|sofern) (du|sie|dich|jemand)\b.{0,60}\b(empfohlen|geworben)\b)`)
)

func conditional(p *person, r *reading) (*Answer, bool) {
	if m := condRx.FindStringSubmatch(r.q.Label); m != nil {
		if cond := words(m[1]); condLivesRx.MatchString(cond) && !condOtherRx.MatchString(cond) {
			spots, areas := spotsIn(m[1], true), areasIn(m[1])
			if len(spots) == 0 && len(areas) == 0 {
				return nil, false
			}
			holds := p.atHome(spots, areas, false)
			if condOutRx.MatchString(cond) {
				holds = holds.not()
			}
			switch holds {
			case yes:
				q := r.q
				q.Label = m[2]
				return p.one(read(q, p.k.Job.Language)), true
			case no:
				return r.notApplicable("fact:personal.country")
			default:
				return nil, true
			}
		}
	}
	if m := condRemoteRx.FindStringSubmatch(r.q.Label); m != nil && remoteRx.MatchString(p.jobWords) && p.fact("preferences.remote") == "true" {
		q := r.q // "If applying for remote work, where will you live?"
		q.Label = m[1]
		return p.one(read(q, p.k.Job.Language)), true
	}
	if m := condDegreeRx.FindStringSubmatch(r.q.Label); m != nil {
		if _, rank, ok := p.finished(); !ok || rank < degreeBachelor {
			return nil, true
		}
		q := r.q
		q.Label = m[1]
		return p.one(read(q, p.k.Job.Language)), true
	}
	if m := condDoneRx.FindStringSubmatch(r.q.Label); m != nil && !inwardRx.MatchString(words(m[1])) {
		if q := p.inquire(m[1]); q.known() && !q.employer && p.look(q).holds == no {
			return r.notApplicable(settledBasis)
		}
	}
	switch {
	case condWorkedRx.MatchString(r.label):
		if p.workedFor(r.label) == no {
			return r.notApplicable("work")
		}
		return nil, true
	case condClearanceRx.MatchString(r.label):
		if p.fact("statement.clearance") == "none" {
			return r.notApplicable("fact:statement.clearance")
		}
		return nil, true
	case condVisaRx.MatchString(r.label):
		// Nobody needs a visa for the country they are a citizen of, or as an EU citizen for one in the EU.
		if own := p.nationalityOf(); own != nil && p.home != nil && (own.code == p.home.code || strings.ContainsAny(own.regions, "EAS") && strings.ContainsAny(p.home.regions, "EAS")) {
			return r.notApplicable("fact:personal.nationality", "fact:personal.country")
		}
		return nil, true
	case condReferredRx.MatchString(r.label):
		if t, basis := p.wasReferred(); t == no {
			return r.notApplicable(basis)
		}
		return nil, true
	}
	return nil, false
}

// notApplicable writes that a question does not concern the user, where the field takes that.
func (r *reading) notApplicable(basis ...string) (*Answer, bool) {
	if r.free() {
		return derived(r.say("N/A", "Nicht zutreffend"), r.q.Input != "date" && r.q.Required, basis...)
	}
	v, ok := r.only(func(_ int, o string) bool { return notApplicableRx.MatchString(o) })
	return derived(v, ok, basis...)
}

// nationalityOf is the user's only citizenship; nil when they named none or several.
func (p *person) nationalityOf() *country {
	raw := p.fact("personal.nationality")
	if strings.ContainsAny(raw, ",;/&") || has(words(raw), `\b(and|und|dual)\b`) {
		return nil
	}
	return countryByName(raw, true)
}

// workedFor says whether one of the user's positions was with the company a text names.
func (p *person) workedFor(text string) tri {
	if len(p.work) == 0 {
		return unknown
	}
	if slices.ContainsFunc(p.work, func(s stint) bool {
		k := companyKey(s.Name)
		return len(k) >= 3 && strings.Contains(" "+text+" ", " "+k+" ") || k != "" && namesCompany(text, p.k.Job.Company) && k == companyKey(p.k.Job.Company)
	}) {
		return yes
	}
	return no
}

// detailRx starts a sentence that asks for more after a yes.
var detailRx = regexp.MustCompile(`^(if (so|yes|you (answered |selected |said )?yes|applicable)|when so|falls ja|wenn ja|please (specify|list|name|describe|explain|provide|elaborate|share|give|include))\b`)

// beforeDetails returns a label without the sentences that only ask for details of a yes, and whether there were any.
func beforeDetails(label string) (string, bool) {
	ss := sentences(label)
	n := len(ss)
	for n > 1 && detailRx.MatchString(words(ss[n-1])) {
		n--
	}
	if n == len(ss) || !strings.Contains(ss[n-1], "?") {
		return label, false
	}
	return strings.Join(ss[:n], " "), true
}

// usPersonRx: who counts as a U.S. person (citizen, permanent resident, refugee) may work there.
var usPersonRx = regexp.MustCompile(`^are you an? (us|u s) person\b`)

// citizenAskRx asks whether the user is a citizen; permits are a matter of workRights.
var (
	citizenAskRx  = regexp.MustCompile(`^(are|bist|sind|do|hast|haben|besitzt|besitzen|is) .{0,60}\b(citizens?|nationals?|(eu )?buerger\w*|staats(buerger|angehoerig)\w*|passport|(hold|have) \w+ citizenship)\b`)
	citizenOptRx  = regexp.MustCompile(`^(i am an? |i m an? )?(non |not an? )?[a-z ]{2,40} (citizens?|nationals?)$`)
	residentAskRx = regexp.MustCompile(`\b(residents?|resident|refugee|asylee|green card|niederlassung\w*)\b`)
)

var nato = []string{"AL", "BE", "BG", "CA", "HR", "CZ", "DK", "EE", "FI", "FR", "DE", "GR", "HU", "IS", "IT", "LV", "LT", "LU", "ME", "NL", "MK", "NO", "PL", "PT", "RO", "SK", "SI", "ES", "SE", "TR", "GB", "US"}

// citizenship answers "are you a citizen of ...", which a work permit does not make true.
func citizenship(p *person, r *reading) (*Answer, bool) {
	const key = "fact:personal.nationality"
	if v, basis, ok := p.tiedToVisa(r); ok {
		return derived(v, true, basis...)
	}
	if (usPersonRx.MatchString(r.ask) || has(r.label, `\bprotected individual\b.*\bu s citizen\b`)) && r.simplePolar() {
		if may, why := p.mayWorkIn(countryByCode("US")); may == no {
			v, ok := r.yesNo(false, false)
			return derived(v, ok, why)
		}
		return nil, true
	}
	if own := p.nationalityOf(); own != nil && r.q.Choice() && !slices.ContainsFunc(r.opts, func(o string) bool { return !citizenOptRx.MatchString(o) }) {
		// "EU national" or "non-EU national"
		v, ok := r.only(func(i int, o string) bool {
			inside := slices.ContainsFunc(areasIn(r.q.Options[i]), func(a area) bool { return a.holds(own) })
			return len(areasIn(r.q.Options[i])) > 0 && inside != has(o, `\b(non|not|outside|other)\b`)
		})
		return derived(v, ok, key)
	}
	if !citizenAskRx.MatchString(r.ask) || sensitiveRx.MatchString(r.label) ||
		has(r.ask, `\b(permit|authori[sz]\w*|visa|visum|right|legally|\w*erlaubnis|sponsor\w*|berechtigt|eligible|welche|what|which|opt|additional|other)\b`) {
		return nil, false
	}
	own := p.nationalityOf()
	if own == nil || !r.simplePolar() {
		return nil, true
	}
	if has(r.ask, `\bnato\b`) {
		v, ok := r.yesNo(slices.Contains(nato, own.code), false)
		return derived(v, ok, key)
	}
	areas := areasIn(r.raw)
	if m := match(`\b(\w+) (citizen|national|citizenship|staatsbuerger\w*)\b`).FindStringSubmatch(r.ask); m != nil && len(areas) == 0 {
		if c := countryByName(m[1], true); c != nil { // "a German citizen"
			areas = []area{{code: c.code}}
		}
	}
	if len(areas) > 1 && !residentAskRx.MatchString(r.ask) && !slices.ContainsFunc(areas, func(a area) bool { return a.code != "" }) {
		v, ok := r.yesNo(slices.ContainsFunc(areas, func(a area) bool { return a.holds(own) }), false) // "EU/EEA national"
		return derived(v, ok, key)
	}
	if len(areas) > 1 && has(r.ask, `\b(national|citizen) of\b.*\b(one|any) of\b|\b(national|citizen) of\b.*\bor (of )?(an?|another) \w+ member state\b`) {
		v, ok := r.yesNo(slices.ContainsFunc(areas, func(a area) bool { return a.holds(own) }), false)
		return derived(v, ok, key)
	}
	if len(areas) != 1 || residentAskRx.MatchString(r.ask) && areas[0].code == "" {
		return nil, true
	}
	citizen, basis := areas[0].holds(own), []string{key}
	if !citizen && areas[0].code != "" {
		may, why := p.mayWorkIn(countryByCode(areas[0].code))
		if residentAskRx.MatchString(r.ask) && may != no {
			return nil, true // a permanent resident is no citizen, but the question takes both
		}
		if may == no {
			basis = append(basis, why)
		}
	}
	v, ok := r.yesNo(citizen, false)
	return derived(v, ok, basis...)
}
