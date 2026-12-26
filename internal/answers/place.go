package answers

import (
	"regexp"
	"slices"
	"strconv"
	"strings"

	"github.com/1xxn/getafjob/internal/platform/places"
)

var (
	relocateRx  = regexp.MustCompile(`\b(relocat\w*|umzieh\w*|umzuzieh\w*|umzug\w*|uebersiedel\w*|uebersiedlung|mobility relocation|move (to|there|here)|moving to|locate to|zu ziehen)\b`)
	helpRx      = regexp.MustCompile(`\b(paid|entitled to|cover\w*) .{0,20}\brelocation\b|\brelocation (assistance|support|package|sponsorship|budget|bonus|allowance)|support with relocation\b`)
	commuteRx   = regexp.MustCompile(`\b(commut\w*|pendel\w*|reachable|daily distance)\b`)
	officeRx    = regexp.MustCompile(`\b(offices?|on ?site|on site|in person|vor ort|buero\w*|hybrid\w*|in office|headquarters|hq|praesenz\w*|studio|hubs?|com(e|ing) in(to)?)\b`)
	daysRx      = regexp.MustCompile(`\b(\d(?: \d)?|one|two|three|four|five|once|twice|ein(?:en|e|mal)?|zwei|drei|vier|fuenf|zweimal|dreimal) (?:\d )?(?:full |x )?(days?|tage?n?|times?|x|mal)?\s?(?:in the office |in person |onsite |on site |in office |vor ort |im office |im buero )?(a|per|each|every|pro|die|x)? ?(week|woche|w)\b`)
	homeDaysRx  = regexp.MustCompile(`\b(home ?office|from home|remote(ly)?|homeoffice)\b`)
	dailyRx     = regexp.MustCompile(`\b(every (week)?day|daily|taeglich|full time on ?site|vollzeit vor ort|five days|5 days|(fully|entirely|completely|always) (on ?site|in ?person)|full time in ?person|based in .{0,40}in person|on ?site setting|office based (role|position|job)|(regular|all) working days|(vollstaendig|komplett|ausschliesslich|taeglich|immer) vor ort|on ?site position|jeden tag)\b`)
	officeDayRx = regexp.MustCompile(`\b(?:(\d|one|two|three|four|five|ein|zwei|drei|vier|fuenf) (?:days?|tage?n?) (?:a week |per week |pro woche )?(?:in|from|at|im|on) (?:the |our |dem |unserem )?(?:\w+ )?(?:offices?|buero|site)|(\d)x)\b`)
	mostlyRx    = regexp.MustCompile(`\b(majority|most of (the|your) (time|week)|grossteil|ueberwiegend\w*|mehrheit)\b`)
	weekdayRx   = regexp.MustCompile(`\b(mon|tue|tues|wed|thu|thur|thurs|fri|monday|tuesday|wednesday|thursday|friday|montag|dienstag|mittwoch|donnerstag|freitag)s?\b`)
	fewRx       = regexp.MustCompile(`\b(a )?couple of times a week\b|\bregular(ly)?( \w+)? (in person|in office|on ?site)\b|\bregelmaessig\w* (vor ort|im buero)\b`)
	noOfficeRx  = regexp.MustCompile(`\b(no|without( an?)?|(do not|don t) have (an|any)) (physical )?offices?\b`)
	radiusRx    = regexp.MustCompile(`\b(?:within|in|binnen|innerhalb|umkreis|straal|radius|inom|indenfor|innenfor)\b.{0,30}?(\d{1,3}) ?(km|kilometers?|kilometres?|kilometern?|miles|meilen)\b`)
	// patternsRx lists ways to work without saying which one it is.
	patternsRx   = regexp.MustCompile(`\b(on ?site|hybrid|remote)( working| work)?( and| or)* (on ?site|hybrid|remote)( working| work)? or (on ?site|hybrid|remote)\b`)
	officeDaysRx = regexp.MustCompile(`\b(\d|one|two|three|four|five|ein\w*|zwei|drei|vier|fuenf) (\w+ )?(office|in office|on ?site|buero|praesenz) ?(days?|tage\w*)\b`)
	weekdaysRx   = regexp.MustCompile(`\b(mon|tue|wed|thu|fri|die|mit|don|fre)\w* (?:to|through|thru|until|till|bis) (mon|tue|wed|thu|fri|die|mit|don|fre)\w*\b`)
	sometimesRx  = regexp.MustCompile(`\b(?:sometimes|occasionally|up to|at times|manchmal|gelegentlich|bis zu) (four|five|4|5|vier|fuenf)\b`)
	rarelyRx     = regexp.MustCompile(`\b((once|twice|one|two|\d|\d x|1 2|2 3) ?(day|days|time|times|x)? ?(a|per|each|every|pro|im) (month|quarter|monat|quartal)|monthly|quarterly|einmal im monat)\b`)
	manyDaysRx   = regexp.MustCompile(`\b(how many days|wie viele tage|how often)\b`)
	shareRx      = regexp.MustCompile(`(\d{1,3}) ?%`)
	liveRx       = regexp.MustCompile(`^are you (currently|now|presently) in\b|\b((are|is|bist|sind|wer) (you |du |sie )?.{0,30}(based|located|living|residing|resident|wohnhaft|local|ansaessig)|(do|does) you .{0,20}(live|reside)|wohnst|wohnen|lebst|leben|reside in|live in|based in|located in|residing in|residents? (in|of)|aktuell wohnhaft|woon je|woont u|bor du|risiedi|habites tu|habitez vous|vives en)\b`)
	nearRx       = regexp.MustCompile(`\b(near|around|area|within|commut\w*|umgebung|naehe|region|metro|greater|raum|or around)\b`)
	thereRx      = regexp.MustCompile(`\b((this|the|our|that) (job s |company s |designated |advertised |posted |specified )?(job )?(location|office|offices|city|studio|position|role|site)|(city|country|location) (where|in which|for) .{0,20}(role|job|position)|required location|job location|for this (role|position|job)|to (the|our) office)\b`)
	stateRx      = regexp.MustCompile(`\b(following states|which state|us state|what state)\b`)
)

// hereaboutsRx points to the place of the job without naming it.
var hereaboutsRx = regexp.MustCompile(`\b(here|the area|local|locally|nearby|close by|this (city|country|region|area|location|state)|(the|our) (city|country|region|area|state)|same (city|country)|in der (naehe|region|stadt|umgebung)|vor ort|hier)\b`)

// unknownPlaceRx finds a place a question names.
var unknownPlaceRx = regexp.MustCompile(`\b(?:in|im|i|en|à|near|bei|around)\s+(?:der |the |de |het )?[A-ZÄÖÜ][a-zäöüß]{2,}`)

// atHome says whether the user lives in one of the places a question names (near: or close to one).
func (p *person) atHome(spots []spot, areas []area, near bool) tri {
	if len(spots) > 0 {
		if p.city.name == "" {
			if p.home == nil {
				return unknown
			}
			for _, s := range spots {
				if s.code == p.home.code {
					return unknown
				}
			}
			return no
		}
		out := no
		for _, s := range spots {
			switch reach(p.city, s) {
			case sameTown:
				return yes
			case commutable:
				if near {
					return yes
				}
			case unknownReach:
				if s.code == p.city.code || near {
					out = unknown
				}
			default: // too far
			}
		}
		return out
	}
	if p.home == nil || len(areas) == 0 {
		return unknown
	}
	for _, a := range areas {
		if a.holds(p.home) {
			return yes
		}
	}
	return no
}

// inReach says whether the user can get to one of the towns every day.
func (p *person) inReach(spots []spot) tri { return p.atHome(spots, nil, true) }

// wouldMove says whether the user would move for a job. Whether they need a permit there is asked on its own.
func (p *person) wouldMove() tri { return p.factTri("work.willing_to_relocate") }

// target returns the places a question is about: those it names, else the job's.
func (p *person) target(r *reading) (spots []spot, areas []area, named bool) {
	for _, text := range []string{r.raw, r.q.Label} {
		spots, areas = spotsIn(text, true), areasIn(text)
		if len(spots) > 0 || len(areas) > 0 {
			return spots, areas, true
		}
	}
	return p.jobSpots, p.jobAreas, false
}

// Kinds of options about living near, commuting or moving.
type placeOption int

const (
	optUnclear placeOption = iota
	optHere
	optCommute
	optMove
	optNeither
)

func placeOptionOf(o string) placeOption {
	o = noConcernRx.ReplaceAllString(o, "")
	negated := has(o, `\b(not|no|neither|nicht|nein|kein\w*|unable|don t)\b`)
	moves := relocateRx.MatchString(o) || has(o, `\b(will move|move to|open to moving)\b`)
	unwilling := has(o, `\b(not (willing|open|able|planning|looking|considering)|(don t|do not) (want|wish|plan)|no plans?|won t|will not|not relocat\w*|prefer not|nicht bereit|plane aktuell (kein\w*|nicht)|cannot|can not|neither|not comfortable|require a remote|only interested in remote|looking for (a )?(fully )?remote)\b`)
	switch {
	case unwilling:
		return optNeither
	case moves:
		return optMove
	case has(o, `\b(commut\w*|pendel\w*)\b`) && !has(o, `\b(live|based|located|local|within (a )?(reasonable )?commut\w*)\b`):
		if negated {
			return optNeither
		}
		return optCommute
	case has(o, `\b(based|live|located|local|reside|wohne|already|within|am in|lebe)\b`) && !has(o, `\b(not|nicht)\b`):
		return optHere
	case stance(o) < 0:
		return optNeither
	}
	return optUnclear
}

// noConcernRx: "No concerns, I can commute" is a yes.
var noConcernRx = regexp.MustCompile(`^no (concerns?|problems?|issues?|objections?)\b ?`)

// describesPlace reports options that tell living near from moving there or living elsewhere.
func describesPlace(r *reading) bool {
	here, other := false, false
	for _, o := range r.opts {
		k := placeOptionOf(o)
		if k == optCommute && len(r.opts) == 2 && placeOptionOf(r.opts[0])+placeOptionOf(r.opts[1]) == optCommute+optNeither {
			return true // "I can commute" or "I need an exception"
		}
		here, other = here || k == optHere, other || k == optMove || notLocalRx.MatchString(o)
	}
	return here && other
}

// notLocalRx: an option for people who live elsewhere.
var notLocalRx = regexp.MustCompile(`\b(not (currently )?(local|located|based|living|within|in (a )?commut\w*)|do not (currently )?(live|reside)|don t (currently )?(live|reside))\b`)

// relocationAndOffice answers whether the user lives where the job is, can come in, or would move.
func relocationAndOffice(p *person, r *reading) (*Answer, bool) {
	if t, ok := p.withinReach(r); ok {
		if t == unknown {
			return nil, true
		}
		v, ok := r.yesNo(t == yes, true)
		return derived(v, ok, "fact:personal.city")
	}
	if describesPlace(r) && !relocateRx.MatchString(r.ask) && !liveRx.MatchString(r.ask) {
		whole := *r // "This role is based in Berlin. Which applies to you?"
		whole.ask, whole.raw = r.label, r.q.Label
		r = &whole
	}
	moves, commutes := relocateRx.MatchString(r.ask) || has(r.ask, `\b(able|willing|prepared|open|happy) to\b.{0,40}\b(reside|live|be based)\b`), commuteRx.MatchString(r.ask)
	lives := liveRx.MatchString(r.ask)
	office := officeRx.MatchString(r.ask) && (r.officeDays() > 0 || consentRx.MatchString(r.ask) || has(r.ask, `\b(able|willing|available|comfortable|open|accommodate|can you|okay|ok with|join us|bereit|kannst|koennen|moeglich|feasible|adhere|agree|happy|work|arbeiten|commut\w*|acknowledge)\b`))
	if !office && !moves && !lives && officeRx.MatchString(r.label) && r.officeDays() > 0 && r.polar() {
		office = true // "Our hybrid model asks for 3 days in the office. Is that fine with you?"
	}
	if !moves && !commutes && !lives && !office && !describesPlace(r) {
		return nil, false
	}
	if has(r.ask, `^i (understand|confirm|certify|have read)\b`) && !office {
		return nil, true
	}
	if manyDaysRx.MatchString(r.ask) && officeRx.MatchString(r.label) && !homeDaysRx.MatchString(r.ask) {
		// "How many days can you come in?" is the most they said, not what they would like.
		most, ok := leadingNumber(p.fact("work.office_days"))
		if !ok || !has(r.ask, `\b(can|able|could|willing|available|max\w*|kannst|koennen|koenntest|bereit)\b`) {
			return nil, true
		}
		if !r.q.Choice() {
			return derived(whole(most), r.free(), "fact:work.office_days")
		}
		v, ok := r.pickSpan(most, parseSpan)
		return derived(v, ok, "fact:work.office_days")
	}
	if r.q.Choice() && !r.polar() && !describesPlace(r) && (!office || len(r.opts) != 1) {
		return nil, false // a list of places
	}
	if !r.q.Choice() && has(r.label, `\b(looking for|prefer\w*|specify which|which)\b`) && has(r.ask, `\bor\b`) && !moves {
		return nil, true // "a hybrid or an office role?" is no yes or no
	}
	if has(r.ask, `\b(reliable|own|personal) (way|means|transport\w*|car|vehicle)\b|\btransportation\b`) {
		return nil, true // whether they would move says nothing about a car
	}
	if noOfficeRx.MatchString(r.label) {
		return nil, false // "We have no office"
	}
	if stateRx.MatchString(r.label) || has(r.ask, `\b(work visa|experience (in|with)|office products|microsoft office|ms office|office 365|back office|legal)\b`) {
		return nil, true
	}
	if !r.q.Choice() && r.free() && !has(r.ask, `^(are|is|do|does|can|could|would|will|have|bist|sind|bin|kannst|koennen|koenntest|wuerdest|wohnst|hast|waerst|this|if|willing)\b`) {
		return nil, false // "Where are you located?" is not a yes/no
	}
	if !r.q.Choice() && !r.free() {
		return nil, true
	}
	if office && travelRx.MatchString(r.label) || helpRx.MatchString(r.ask) || has(r.label, `\b(timeline|relocat\w* (with)?in (\w+ )?\w+ (days|weeks|months)|(your )?own (expense|cost)s?|eigene\w* kosten|with your \w+|family|your (partner|spouse|children|kids)|without (any )?(relocation )?(support|assistance|help))\b`) {
		return nil, true
	}
	spots, areas, named := p.target(r)
	basis := []string{"fact:personal.city"}
	if len(spots) == 0 {
		basis = []string{"fact:personal.country"}
	}
	if !named {
		basis = append(basis, "job:location")
		if len(spots) == 0 && len(areas) == 0 && !office {
			// "Are you willing to relocate?" without any place: the user's general answer, if it is a no or a yes in words.
			if t := p.factTri("work.willing_to_relocate"); moves && !lives && t != unknown && r.simplePolar() && len(p.jobWords) == 0 {
				v, ok := r.yesNo(t == yes, false)
				return derived(v, ok, "fact:work.willing_to_relocate")
			}
			return nil, true
		}
	}
	if lives && !named && !moves && !office && !commutes && !thereRx.MatchString(r.ask) && !hereaboutsRx.MatchString(r.ask) && !unknownPlaceRx.MatchString(r.raw) && !describesPlace(r) {
		return nil, true // "Do you live in a flat share?" is not about the place of the job
	}
	if lives && !named && unknownPlaceRx.MatchString(r.raw) && p.home != nil &&
		(slices.ContainsFunc(spots, func(s spot) bool { return s.code == p.home.code }) || slices.ContainsFunc(areas, func(a area) bool { return a.holds(p.home) })) {
		return nil, true // "Do you live in Lower Franconia?": the job's town does not settle that
	}
	near := nearRx.MatchString(r.ask) || office || commutes
	here := p.atHome(spots, areas, near)
	move := p.wouldMove()

	if !office && has(r.ask, `\b(need to|have to|need|require) (to )?relocat`) {
		already := p.atHome(spots, areas, true)
		if len(spots) == 0 && already != no || remoteRx.MatchString(p.jobWords) {
			return nil, true // the same country is not the same town
		}
		switch already {
		case yes:
			v, ok := r.yesNo(false, true)
			return derived(v, ok, basis...)
		case no:
			if r.simplePolar() {
				v, ok := r.yesNo(true, false)
				return derived(v, ok, basis...)
			}
			if t := p.factTri("work.willing_to_relocate"); t != unknown { // "Yes, and I am willing to" or "..., but not"
				v, ok := r.only(func(_ int, o string) bool {
					return stance(o) > 0 && has(o, `\b(willing|open|happy|prepared|ready)\b`) && has(o, `\b(not|unwilling)\b`) == (t == no)
				})
				return derived(v, ok, append(basis, "fact:work.willing_to_relocate")...)
			}
		default:
		}
		return nil, true
	}
	if r.q.Choice() && r.polar() && here != yes && move == yes && (office || lives) && !describesPlace(r) {
		// Beside yes and no: "Open to relocation".
		if v, ok := r.only(func(_ int, o string) bool { return stance(o) == 0 && placeOptionOf(o) == optMove }); ok {
			if office && p.officeFits(r) == no {
				return nil, true
			}
			return derived(v, true, append(basis, "fact:work.willing_to_relocate")...)
		}
	}
	// Options that describe the situation.
	if !r.simplePolar() && r.q.Choice() && len(r.opts) > 1 {
		want := optUnclear
		switch {
		case p.atHome(spots, areas, true) == yes:
			want = optHere
		case here == unknown:
			return nil, true
		case move == yes:
			want = optMove
			basis = append(basis, "fact:work.willing_to_relocate")
		case move == no:
			want = optNeither
			basis = append(basis, "fact:work.willing_to_relocate")
		}
		if want == optHere && lives && !office && !slices.ContainsFunc(r.opts, func(o string) bool { return placeOptionOf(o) == optHere }) {
			if v, ok := r.yesNo(true, false); ok { // "Yes", "No" and "No, but I would move"
				return derived(v, true, basis...)
			}
		}
		if want == optUnclear && p.atHome(spots, areas, true) == no {
			// They live far away, and one option says just that.
			v, ok := r.only(func(_ int, o string) bool {
				return notLocalRx.MatchString(o) && placeOptionOf(o) != optMove && len(strings.Fields(o)) < 12
			})
			return derived(v, ok, basis...)
		}
		if want == optUnclear {
			return nil, true
		}
		if want == optMove && !slices.ContainsFunc(r.opts, func(o string) bool { k := placeOptionOf(o); return k == optMove || k == optCommute }) {
			if v, ok := r.only(func(_ int, o string) bool { return notLocalRx.MatchString(o) && len(strings.Fields(o)) < 12 }); ok {
				return derived(v, true, basis...) // moving is no choice there, living elsewhere is
			}
		}
		if want == optMove && moves && !lives && !office && !describesPlace(r) {
			v, ok := r.yesNo(true, false)
			return derived(v, ok, basis...)
		}
		if (office || r.officeDays() > 0) && want != optNeither {
			switch p.officeFits(r) {
			case no: // more days than they said they would come in
				v, ok := r.only(func(_ int, o string) bool {
					return stance(noConcernRx.ReplaceAllString(o, "")) < 0 && !has(o, `\b(remote\w*|based|live|located)\b`)
				})
				return derived(v, ok, append(basis, "fact:work.office_days")...)
			case unknown:
				return nil, true
			default:
			}
			basis = append(basis, "fact:work.office_days")
		}
		if (want == optMove || want == optHere) && !slices.ContainsFunc(r.opts, func(o string) bool { return placeOptionOf(o) == want }) {
			want = optCommute // who lives there or moves there can commute
		}
		v, ok := r.only(func(_ int, o string) bool { return placeOptionOf(o) == want })
		if !ok && want == optMove { // "Yes, I would move" beside "Yes, with a relocation package"
			v, ok = r.only(func(_ int, o string) bool {
				return placeOptionOf(o) == want && !has(o, `\b(package|support|assistance|sponsor\w*|help|unterstuetzung)\b`)
			})
		}
		if ok && want == optNeither && has(words(v), `\b(remote\w*|only)\b`) {
			return nil, true // "I only want to work remotely" says more than no
		}
		return derived(v, ok, basis...)
	}

	var out tri
	switch {
	case commutes && moves && r.officeDays() < 0 && !has(r.label, `\b(on ?site|in person|hybrid|vor ort)\b`):
		out = either(here, move) // whether they could get there, not how often
		if here != yes {
			basis = append(basis, "fact:work.willing_to_relocate")
		}
	case office && lives && !moves && has(r.ask, `^(are|do|bist|wohnst|sind|lebst) (you |du |sie )?(currently |aktuell |already )?(based|residing|living|located|live|reside|in|wohnhaft)\b`):
		out = here // where they live now, whatever they would do
	case office:
		place := here
		if moves || place != yes {
			place = either(here, move)
			if move != unknown {
				basis = append(basis, "fact:work.willing_to_relocate")
			}
		}
		days := p.officeFits(r)
		if place == no && days != no && !named && !moves && !commutes {
			place = unknown // the model of work suits them, the town does not: theirs to say
		}
		out = both(place, days)
		basis = append(basis, "fact:work.office_days")
	case commutes && !moves && r.officeDays() > 0:
		out = both(here, p.officeFits(r))
		basis = append(basis, "fact:work.office_days")
	case lives && moves, commutes && moves:
		out = either(here, move)
		if here != yes {
			basis = append(basis, "fact:work.willing_to_relocate")
		}
	case moves:
		if p.atHome(spots, areas, true) == yes && len(spots) > 0 && move != yes {
			return nil, true // they are there already: neither yes nor no says so
		}
		out, basis = move, append(basis, "fact:work.willing_to_relocate")
	default:
		out = here
	}
	if out == unknown {
		return nil, true
	}
	if len(r.opts) == 1 { // "Yes, I acknowledge"
		v, ok := r.tick()
		return derived(v, ok && out == yes, basis...)
	}
	v, ok := r.yesNo(out == yes, false)
	return derived(v, ok, basis...)
}

// simplePolar reports options that are only yes, no and perhaps a way out, or a text field for a yes/no question.
func (r *reading) simplePolar() bool {
	if !r.q.Choice() {
		return true
	}
	if !r.polar() {
		return false
	}
	if r.twoSided() {
		return true
	}
	n := 0
	for _, o := range r.opts {
		if stance(o) == 0 {
			continue
		}
		if n++; n > 2 || len(strings.Fields(o)) > 4 {
			return false
		}
	}
	return true
}

// twoSided reports two options that only say yes and no, however many words they take.
func (r *reading) twoSided() bool {
	return len(r.opts) == 2 && r.polar() && !slices.ContainsFunc(r.opts, func(o string) bool {
		return has(o, `\b(but|aber|willing|would|will|relocat\w*|alternativ\w*|unless|except|only|already|require|future)\b`)
	})
}

// officeDays reads how many days a week the form wants in the office; -1 when it only says hybrid or on site.
func (r *reading) officeDays() float64 {
	for _, text := range []string{r.ask, r.label} {
		if m := shareRx.FindStringSubmatch(r.q.Label); m != nil && officeRx.MatchString(text) {
			n, _ := strconv.ParseFloat(m[1], 64)
			return max(1, n/20)
		}
		for _, m := range daysRx.FindAllStringSubmatchIndex(text, -1) {
			rest := text[m[1]:min(len(text), m[1]+16)]
			rest, _, _ = strings.Cut(rest, " and ") // "4 days a week and remotely on Fridays"
			if homeDaysRx.MatchString(rest) {
				continue
			}
			if whole := text[m[0]:m[1]]; !has(whole, `day|tag|time|once|twice|mal|x|\b(a|per|each|every|pro|die)\b`) {
				continue // "for one week"
			}
			got := strings.Fields(text[m[2]:m[3]])
			if n, ok := number(got[len(got)-1]); ok && n >= 1 && n <= 7 {
				return min(n, 5)
			}
		}
		if m := officeDaysRx.FindStringSubmatch(text); m != nil {
			if n, ok := number(m[1]); ok && n >= 1 {
				return min(n, 5)
			}
		}
		if m := officeDayRx.FindStringSubmatch(text); m != nil {
			if n, ok := number(m[1] + m[2]); ok && n >= 1 {
				return min(n, 5)
			}
		}
		if dailyRx.MatchString(text) {
			return 5
		}
		if mostlyRx.MatchString(text) {
			return 3
		}
		if m := weekdaysRx.FindStringSubmatch(text); m != nil {
			if from, to := weekday(m[1]), weekday(m[2]); from < to {
				return float64(to - from + 1)
			}
		}
		if n := len(weekdayRx.FindAllString(text, -1)); n > 0 {
			return float64(min(n, 5))
		}
		if fewRx.MatchString(text) {
			return 2
		}
		if rarelyRx.MatchString(text) {
			return 0.5
		}
	}
	return -1
}

// officeFits compares the days the form wants with the most the user would come in.
func (p *person) officeFits(r *reading) tri {
	most, ok := leadingNumber(p.fact("work.office_days"))
	if !ok || patternsRx.MatchString(r.label) {
		return unknown
	}
	days := r.officeDays()
	if m := sometimesRx.FindStringSubmatch(r.label); m != nil && days > 0 && days <= most {
		if n, ok := number(m[1]); ok && n > most {
			return unknown // "three days, sometimes four"
		}
	}
	switch {
	case days > 0 && days <= most:
		return yes
	case days > 0:
		return no
	case most == 0:
		return no
	case most >= 5, most >= 2 && (strings.Contains(r.label, "hybrid") || strings.Contains(p.jobWords, "hybrid")):
		return yes
	}
	return unknown // "on site" can mean every day
}

var (
	whereRx = regexp.MustCompile(`\b(where .{0,40}(based|located|live|living|reside|residing|residence|be working|will you work|you work from)|(current|your|home|present|actual) (\w+ )?(location|city|country|address|residence|based)|^(location|city|country|town|ort|wohnort|stadt|land|wohnsitz|standort|residence)$|^location (city|country)|country .{0,20}(residence|reside|live|based|located|located in)|city .{0,20}(residence|reside|live|based|located)|place of residence|` +
		`wo (wohnst|wohnen|lebst|leben|bist|sind|befind\w*)|in welche[rmn] (stadt|land|ort) .{0,20}(lebst|leben|wohnst|wohnen|bist|sind)|aktueller (wohnort|standort)|(which|what) (of (the following|these) )?(country|countries|city|cities) .{0,40}(are|do|will) you|city and country|^(current )?city (state|country)( region)?$|(based|located|resid\w*|live) in (any|one) of|(from|what) (which )?country will you|your (location|region)|provide your location|locate you|^based in$|^(current |home )?base$|region of residence|(which|what) region|what is the (region|country|city|town|location|place) .{0,20}\byou\b.{0,20}\b(live|based|located|reside|in|from)|where in \w+ are you|(from )?(which|what) (country|city) (would|will|do|are) you .{0,30}\b(live|living|based|located|reside|residing|work|working|join|joining|be in|in)$)\b`)
	notHomeRx  = regexp.MustCompile(`\b(favou?rite|dream|visit|holiday|grew up|hometown|best|next|birth|born|geboren|citizen\w*|citizenship|nationalit\w*|time zone$|office location|applying for|preferred|prefer|relocat\w*|company|employer|intend\w*|like to work|see yourself|hear|visa|tax|taxes|steuer\w*|second line|line 2|states?$|us state|ip address|e ?mail)\b`)
	futureRx   = regexp.MustCompile(`\b(will you|planning to|going to|would you)\b`)
	streetRx   = regexp.MustCompile(`\b(street|address|adresse|anschrift|zip|postal|postleitzahl|first line)\b`)
	zoneRx     = regexp.MustCompile(`\btime ?zone|zeitzone\b`)
	cityWordRx = regexp.MustCompile(`\b(city|town|stadt|ort|wohnort)\b`)
	landWordRx = regexp.MustCompile(`\b(country|land)\b`)
	restRx     = regexp.MustCompile(`^(rest of (the )?world|location not listed|not listed|other|other country|none of the above|andere\w*|sonstige\w*|outside of these)$`)
)

// livingPlace answers where the user lives.
// livedThereRx asks about years up to today.
var livedThereRx = regexp.MustCompile(`^have you .{0,30}\b(lived|resided|been (living|resident|based))\b.{0,60}\b(for|over|during|in) (at least )?the (last|past) (\d+|\w+) years\b|^have you (continuously|been continuously) `)

func livingPlace(p *person, r *reading) (*Answer, bool) {
	if has(r.ask, `\b(will|do|are|can) you\b.{0,20}\b(work|working|live|living|be based|reside|residing)\b.{0,12}\b(in|within)\b`) && !has(r.ask, `\brelocat\w*|\bwilling\b`) && r.simplePolar() && p.livesOutside(r) {
		if may, why := p.rightsIn(areasIn(r.q.Label)); may == no { // neither there nor allowed to be
			v, ok := r.yesNo(false, false)
			return derived(v, ok, "fact:personal.country", why)
		}
	}
	if zoneRx.MatchString(r.label) && !landWordRx.MatchString(r.label) {
		return p.timeZone(r)
	}
	if livedThereRx.MatchString(r.ask) && r.polar() && p.livesOutside(r) {
		v, ok := r.yesNo(false, false) // "Have you lived in the UK for the last five years?"
		return derived(v, ok, "fact:personal.country")
	}
	if !whereRx.MatchString(r.ask) && (!has(r.ask, `\bstate of residence\b`) || !r.q.Choice()) || notHomeRx.MatchString(r.ask) {
		return nil, false
	}
	if m := match(`\bwhere in (\w+)\b`).FindStringSubmatch(r.ask); m != nil && r.free() {
		if as := areasIn(r.raw); len(as) != 1 || !as[0].holds(p.home) || p.fact("personal.city") == "" {
			return nil, true
		}
		return derived(p.fact("personal.city"), true, "fact:personal.city")
	}
	remote := strings.Contains(r.label, "remote") || strings.Contains(p.jobWords, "remote")
	if futureRx.MatchString(r.ask) && !remote && p.inReach(p.jobSpots) != yes {
		return nil, true // where they will work from depends on the job
	}
	if r.q.Choice() {
		return p.homeOption(r)
	}
	if !r.free() || r.q.Input == "date" {
		return nil, true
	}
	city, land := p.fact("personal.city"), p.fact("personal.country")
	if p.home != nil {
		land = r.say(p.home.en, p.home.de)
	}
	if streetRx.MatchString(r.ask) {
		return p.address(r)
	}
	wantCity, wantLand := cityWordRx.MatchString(r.ask), landWordRx.MatchString(r.ask)
	zone := ""
	if zoneRx.MatchString(r.label) {
		z, ok := zones[p.homeCode()]
		if !ok {
			return nil, true
		}
		zone = ", " + z.name
	}
	switch {
	case wantLand && !wantCity:
		return derived(land+zone, land != "", "fact:personal.country")
	case wantCity && !wantLand && !strings.Contains(r.ask, "state") && !strings.Contains(r.ask, "region"):
		return derived(city, city != "", "fact:personal.city")
	case city == "" || land == "":
		return nil, true
	}
	return derived(city+", "+land+zone, true, "fact:personal.city", "fact:personal.country")
}

func (p *person) homeCode() string {
	if p.home == nil {
		return ""
	}
	return p.home.code
}

// homeOption picks the option that holds the user's home: the town, the country, the region, else "not listed".
func (p *person) homeOption(r *reading) (*Answer, bool) {
	if p.home == nil {
		return nil, true
	}
	towns, lands := 0, 0
	town, land, region := []int{}, []int{}, []int{}
	for i, o := range r.q.Options {
		if c := countryByName(o, false); c != nil {
			lands++
			if c.code == p.home.code {
				land = append(land, i)
			}
			continue
		}
		if spots := spotsIn(o, false); len(spots) > 0 {
			towns++
			if p.city.name != "" && reach(p.city, spots[0]) == sameTown {
				town = append(town, i)
			}
			continue
		}
		for _, a := range areasIn(o) {
			lands++
			if a.holds(p.home) && !optRefuseRx.MatchString(r.opts[i]) && !strings.Contains(r.opts[i], "outside") && !strings.Contains(r.opts[i], "ausserhalb") {
				region = append(region, i)
			}
			break
		}
	}
	for _, hits := range [][]int{town, land, region} {
		if len(hits) == 1 {
			basis := "fact:personal.country"
			if len(town) == 1 {
				basis = "fact:personal.city"
			}
			return derived(r.q.Options[hits[0]], true, basis)
		}
		if len(hits) > 1 {
			return nil, true
		}
	}
	states := 0
	for _, o := range r.q.Options {
		if stateOptRx.MatchString(strings.TrimSpace(o)) {
			states++
		}
	}
	if lands >= 2 && towns == 0 || states >= 5 && p.home.code != "US" {
		v, ok := r.only(func(_ int, o string) bool { return restRx.MatchString(o) })
		return derived(v, ok, "fact:personal.country")
	}
	return nil, true
}

var zones = map[string]struct {
	name string
	rx   *regexp.Regexp
}{}

func init() {
	cet := regexp.MustCompile(`\b(cet|cest|utc 1|utc 01 00|gmt 1|central european|berlin|mitteleuropaeische\w*)\b`)
	for _, c := range []string{"DE", "AT", "CH", "FR", "IT", "NL", "BE", "LU", "DK", "SE", "NO", "PL", "CZ", "SK", "HU", "SI", "HR", "LI", "MT"} {
		zones[c] = struct {
			name string
			rx   *regexp.Regexp
		}{"CET (UTC+1)", cet}
	}
	eet := regexp.MustCompile(`\b(eet|eest|utc 2|gmt 2|eastern european)\b`)
	for _, c := range []string{"FI", "EE", "LV", "LT", "GR", "RO", "BG", "UA", "CY"} {
		zones[c] = struct {
			name string
			rx   *regexp.Regexp
		}{"EET (UTC+2)", eet}
	}
	for _, c := range []string{"GB", "IE"} {
		zones[c] = struct {
			name string
			rx   *regexp.Regexp
		}{"GMT (UTC+0)", regexp.MustCompile(`\b(gmt|utc 0|western european|london)\b`)}
	}
}

func (p *person) timeZone(r *reading) (*Answer, bool) {
	z, ok := zones[p.homeCode()]
	if !ok || !has(r.ask, `\b(what|which|your|welche\w*|deine\w*)\b.{0,20}\b(time ?zone|zeitzone)\b|^(time zone|zeitzone)$`) || strings.Contains(r.ask, "work") {
		return nil, true
	}
	if !r.q.Choice() {
		return derived(z.name, r.free(), "fact:personal.country")
	}
	v, ok := r.only(func(i int, o string) bool {
		return z.rx.MatchString(o) && !strings.Contains(r.q.Options[i], "UTC-") && !strings.Contains(r.q.Options[i], "UTC−")
	})
	return derived(v, ok, "fact:personal.country")
}

var (
	offeredRx  = regexp.MustCompile(`\b(locations?|standorte?\w*|office\w*|einsatzort|arbeitsort|wunschort|where would you|where do you (want|prefer)|wo moechtest|based in|einsatzorte|preferred work location|entities|travailler|localisations?|steder|sijainnit|orter|platser|lokalizacje|localizaciones|ubicaciones|locaties|werklocatie\w*|lieux? de travail|sede di lavoro|lugar de trabajo|willing to relocate)\b`)
	applyingRx = regexp.MustCompile(`\b(applying (for|to)|apply for|bewirbst|bewerben|advertised|selected)\b`)
	remoteRx   = regexp.MustCompile(`\b(remote|home ?office|homeoffice|telearbeit|telework\w*|remotely|work(s|ing)? from home|anywhere)\b`)
)

// jobOwn reports a list that holds the places of the job and little else.
func (p *person) jobOwn(opts []string) bool {
	n := 0
	for _, o := range opts {
		if p.codeOf(o) != "" {
			n++
		}
	}
	return n > 1 && n*2 >= len(opts)
}

// codeOf is the country of a place the job's location names, such as "Troms, NO".
func (p *person) codeOf(option string) string {
	for part := range strings.FieldsFuncSeq(p.k.Job.Location, func(r rune) bool { return r == ';' || r == '|' }) {
		name, rest, _ := strings.Cut(part, ",")
		if n := words(name); n == "" || !strings.HasPrefix(option+" ", n+" ") {
			continue
		}
		code := strings.ToUpper(strings.TrimSpace(rest[strings.LastIndex(rest, ",")+1:]))
		if countryByCode(code) != nil {
			return code
		}
		if as := areasIn(rest); len(as) == 1 {
			return as[0].code
		}
	}
	return ""
}

// maxPlaces is how many places a list may offer and still be the job's own, not a list of the world.
const maxPlaces = 6

// offeredLocation picks from the places a job is offered in.
func offeredLocation(p *person, r *reading) (*Answer, bool) {
	if !offeredRx.MatchString(r.label) || r.q.Input == "date" {
		return nil, false
	}
	if !r.q.Choice() {
		return p.wantedLocation(r)
	}
	type opt struct {
		i     int
		spots []spot
		areas []area
	}
	var os []opt
	places := 0
	for i, o := range r.q.Options {
		x := opt{i: i, spots: spotsIn(o, false), areas: areasIn(o)}
		if c := countryByName(o, false); c != nil {
			x.areas = append(x.areas, area{code: c.code})
		}
		if has(r.opts[i], `^(i|neither|yes|no|ich)\b`) {
			return nil, false // sentences, not places
		}
		if len(x.spots) > 0 || len(x.areas) > 0 || remoteRx.MatchString(r.opts[i]) {
			places++
		}
		os = append(os, x)
	}
	if n := len(slices.DeleteFunc(slices.Clone(r.opts), func(o string) bool { return !has(o, `^(on ?site|on site|hybrid|remote|vor ort)\b`) })); n > 2 {
		return nil, true // how they want to work, not where
	}
	own := p.jobOwn(r.opts) // the list of a job in several places
	if places*2 < len(os) && !own || len(os) < 2 {
		return nil, false
	}
	pick := func(pass func(opt) bool, basis ...string) (*Answer, bool) {
		found := -1
		for _, o := range os {
			if pass(o) {
				if found >= 0 {
					return nil, false
				}
				found = o.i
			}
		}
		if found < 0 {
			return nil, false
		}
		return derived(r.q.Options[found], true, basis...)
	}
	home := func() (*Answer, bool) {
		if p.city.name == "" {
			return nil, false
		}
		if a, ok := pick(func(o opt) bool { return len(o.spots) > 0 && reach(p.city, o.spots[0]) == sameTown }, "fact:personal.city"); ok {
			return a, true
		}
		return pick(func(o opt) bool { return len(o.spots) > 0 && reach(p.city, o.spots[0]) == commutable }, "fact:personal.city")
	}
	job := func() (*Answer, bool) {
		if len(p.jobSpots) != 1 {
			return nil, false
		}
		return pick(func(o opt) bool { return len(o.spots) > 0 && reach(p.jobSpots[0], o.spots[0]) == sameTown }, "job:location")
	}
	order := []func() (*Answer, bool){home, job}
	if applyingRx.MatchString(r.label) {
		order = []func() (*Answer, bool){job, home}
	}
	for _, f := range order {
		if a, ok := f(); ok {
			return a, true
		}
	}
	// Among places far away: the only one the user may work in and would move to; in a list to tick, each such place
	// of the job.
	for i, o := range os {
		if own && len(o.spots) == 0 && len(o.areas) == 0 {
			code := p.codeOf(r.opts[o.i])
			if all := p.jobCountries(); code == "" && len(all) == 1 {
				code = all[0].code // a job in one country only
			}
			os[i].areas = []area{{code: code}}
		}
	}
	if p.factTri("work.willing_to_relocate") == yes && !slices.ContainsFunc(os, func(o opt) bool { return len(o.spots) == 0 && len(o.areas) == 0 }) {
		var vs []string
		sure := true
		for _, o := range os {
			may := unknown
			switch {
			case len(o.spots) > 0:
				may, _ = p.mayWorkIn(countryByCode(o.spots[0].code))
			case o.areas[0].code != "":
				may, _ = p.mayWorkIn(countryByCode(o.areas[0].code))
			}
			if may == yes {
				vs = append(vs, r.q.Options[o.i])
			}
			sure = sure && may != unknown
		}
		if sure && (len(vs) == 1 || r.q.Input == "checkbox_group" && (len(os) <= maxPlaces || own)) {
			return derived(strings.Join(vs, "; "), len(vs) > 0, "fact:work.willing_to_relocate", "fact:work.work_countries")
		}
	}
	if p.fact("preferences.remote") == "true" {
		if a, ok := pick(func(o opt) bool {
			return remoteRx.MatchString(r.opts[o.i]) && len(o.spots) == 0 && (len(o.areas) == 0 || p.home != nil && o.areas[0].holds(p.home))
		}, "fact:preferences.remote"); ok {
			return a, true
		}
	}
	if p.home != nil {
		if a, ok := pick(func(o opt) bool { return len(o.spots) == 0 && len(o.areas) > 0 && o.areas[0].holds(p.home) }, "fact:personal.country"); ok {
			return a, true
		}
	}
	return nil, true
}

// wantedLocation writes the preferred place of work: the user's own town when the job is there, else the only place
// the job has.
func (p *person) wantedLocation(r *reading) (*Answer, bool) {
	if !has(r.label, `\b(preferred|desired|gewuenschte\w*|bevorzugte\w*|which|what|welche\w*)\b.{0,30}\b(location|locations|standort|arbeitsort|einsatzort|office)\b`) || !r.free() {
		return nil, false
	}
	name := func(s spot) string {
		if s.place != nil {
			return s.place.Label(r.say("en", "de"))
		}
		return ""
	}
	for _, s := range p.jobSpots {
		if n := reach(p.city, s); n == sameTown || n == commutable {
			return derived(name(s), true, "fact:personal.city", "job:location")
		}
	}
	if len(p.jobSpots) == 1 && p.wouldMove() == yes {
		return derived(name(p.jobSpots[0]), true, "job:location", "fact:work.willing_to_relocate")
	}
	return nil, true
}

var (
	travelRx    = regexp.MustCompile(`\b(travel\w*|reisebereit\w*|reisen|dienstreisen?|geschaeftsreisen?|reisetaetigkeit)\b`)
	notTravelRx = regexp.MustCompile(`\b(will you be travell?ing|next (week|month|weeks|months|year)|planned|holidays?|vacation|urlaub|passport|industry|experience|agency|documents?|travel preferences|kundentermine|visa)\b`)
)

func travel(p *person, r *reading) (*Answer, bool) {
	if !travelRx.MatchString(r.label) || notTravelRx.MatchString(r.label) {
		return nil, false
	}
	most, ok := leadingNumber(p.fact("work.travel"))
	const key = "fact:work.travel"
	if !ok {
		return nil, true
	}
	asked := -1.0
	if m := shareRx.FindStringSubmatch(r.q.Label); m != nil {
		asked, _ = strconv.ParseFloat(m[1], 64)
	} else if strings.Contains(r.label, "quarter of your time") {
		asked = 25
	}
	if r.simplePolar() && (consentRx.MatchString(r.label) || has(r.label, `\breisebereit\w*\b`)) && (r.q.Choice() || r.free()) {
		if !r.q.Choice() && !has(r.ask, `^(are|is|do|can|would|bist|sind|waerst|kannst)\b`) {
			return nil, true
		}
		if spots, areas := spotsIn(r.raw, true), areasIn(r.raw); asked < 0 && most > 0 && (len(spots) > 0 || len(areas) > 0) && most < 25 {
			return nil, true
		}
		v, ok := r.yesNo(most > 0 && most >= asked, false)
		return derived(v, ok, key)
	}
	if !r.q.Choice() {
		return derived(p.fact("work.travel")+" %", r.free() && has(r.label, `\b(how much|how often|percent\w*|wie viel|wie oft|reisebereitschaft)\b`), key)
	}
	if most == 0 {
		v, ok := r.only(func(_ int, o string) bool {
			return has(o, `\b(not (willing|able)|no travel|none|never|keine?|nicht)\b`) || o == "0"
		})
		return derived(v, ok, key)
	}
	if upTo := r.upToOptions(); len(upTo) > 1 { // "Up to 25%, up to 50%": the highest they would do
		best, at := -1.0, -1
		for i, n := range upTo {
			if n <= most && n > best {
				best, at = n, i
			}
		}
		if at < 0 {
			return nil, true
		}
		return derived(r.q.Options[at], true, key)
	}
	v, ok := r.pickSpan(most, func(o string) (span, bool) {
		if !strings.ContainsAny(o, "0123456789") {
			return span{}, false
		}
		return parseSpan(o)
	})
	return derived(v, ok, key)
}

// nearCountries are the countries around Germany, Austria and Switzerland as circles: center and radius in kilometers.
// They tell that a town nobody here knows is far away.
var nearCountries = map[string]struct{ lat, lon, radius float64 }{
	"NL": {52.2, 5.4, 190}, "BE": {50.6, 4.6, 160}, "LU": {49.8, 6.1, 50}, "FR": {46.6, 2.4, 560}, "PL": {52.1, 19.4, 400}, "CZ": {49.8, 15.4, 260},
	"DK": {56.0, 10.5, 260}, "IT": {42.8, 12.2, 700}, "SK": {48.7, 19.6, 230}, "HU": {47.2, 19.4, 270}, "SI": {46.1, 14.8, 140}, "LI": {47.2, 9.5, 20}, "SE": {62.0, 16.0, 850},
}

// withinReach answers "do you live within 60 km of ...", in a straight line.
func (p *person) withinReach(r *reading) (tri, bool) {
	m := radiusRx.FindStringSubmatch(r.label)
	if m == nil || !liveRx.MatchString(r.label) && !has(r.label, `\b(live|located|based|woonachtig|wohnhaft|commut\w*)\b`) || !r.simplePolar() {
		return unknown, false
	}
	km, _ := number(m[1])
	if strings.HasPrefix(m[2], "mi") || strings.HasPrefix(m[2], "me") {
		km *= 1.609
	}
	if p.city.place == nil {
		return unknown, true
	}
	spots, areas := spotsIn(r.raw, true), areasIn(r.raw)
	if len(spots) == 0 && len(areas) == 0 {
		spots, areas = p.jobSpots, p.jobAreas
	}
	codes := map[string]bool{}
	for _, s := range spots {
		if s.place != nil {
			if places.Distance(*p.city.place, *s.place) <= km {
				return yes, true
			}
			continue
		}
		codes[s.code] = true
	}
	if len(spots) == 0 {
		for _, a := range areas {
			codes[a.code] = true
		}
	}
	for code := range codes {
		c, near := nearCountries[code]
		if code == "" || code == p.city.code || code == "DE" || code == "AT" || code == "CH" ||
			near && places.Distance(*p.city.place, places.Place{Lat: c.lat, Lon: c.lon})-c.radius < km {
			return unknown, true
		}
	}
	return no, len(spots)+len(areas) > 0
}

// upToOptions are the options that name an upper limit in percent, by index.
func (r *reading) upToOptions() map[int]float64 {
	out := map[int]float64{}
	for i, o := range r.q.Options {
		if m := match(`(?i)^\W*(?:up to|bis zu|max\w*\.?|<=?|less than)\s*(\d{1,3})\s*%?`).FindStringSubmatch(o); m != nil {
			out[i], _ = number(m[1])
		}
	}
	return out
}

// weekday is 0 for Monday, by the first letters of its name in English or German.
func weekday(s string) int {
	return map[string]int{"mon": 0, "tue": 1, "die": 1, "wed": 2, "mit": 2, "thu": 3, "don": 3, "fri": 4, "fre": 4}[s]
}
