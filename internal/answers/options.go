package answers

import (
	"regexp"
	"slices"
	"strings"
)

// Options that describe a situation ("No, I need sponsorship now", "Outside the UK, would relocate") are read one by one
// for what they claim, negations inside them included. An option fits when all it claims is true of the user.

const permitNoun = `(sponsor\w*|visas?|visum|(work |working |residence )?permits?|work authori[sz]ation|immigration (support|help)|support|assistance|arbeitserlaubnis|arbeitsgenehmigung|aufenthalts\w*)`

var (
	// noNeedRx is a need the option denies, with all its nouns: "don't need a visa nor a work permit".
	noNeedRx = regexp.MustCompile(`\b(do not|don t|does not|will not|won t|never|not|nor|neither|nicht)( \w+){0,4}? (need|needing|require|requiring|benoetig\w*|brauch\w*)( \w+){0,8}? ` + permitNoun + `( (nor|or|and|oder|noch|und) (a |an |any |eine? )?(\w+ )?` + permitNoun + `)*\b|` +
		`\b(no|without|ohne|kein\w*) (the |need (for|of|to have) |further |any |additional |a |an |visa |company |employer |immigration |eine? )*` + permitNoun + `\b|\bneed (no|neither) (\w+ )?` + permitNoun + `\b|\b(benoetige|brauche) keine? \w+|` +
		`\b(no|without( any)?|ohne|keine?) (restrictions?|limitations?|einschraenkung\w*)\b|\b(unrestricted|uneingeschraenkt\w*|unlimited)\b`)
	needOptRx     = regexp.MustCompile(`\b(need|needs|require|requires|requiring|seeking|benoetig\w*|brauch\w*)\b( \w+){0,8}? ` + permitNoun + `\b|\b` + permitNoun + ` (is )?(required|needed|erforderlich)\b|\b(sponsor me|be sponsored|with (visa )?sponsorship|sponsored by)\b`)
	laterOptRx    = regexp.MustCompile(`\b(future|later|at some point|down the line|zukunft|spaeter|eventually|renew\w*|exten\w+|expir\w*|if i|if you|once i|until|bis zum|when my)\b`)
	nowOptRx      = regexp.MustCompile(`\b(now|immediately|right away|jetzt|sofort|today)\b`)
	notYetOptRx   = regexp.MustCompile(`^not (right )?(now|yet|currently|at the moment|today)\b|\bnicht (jetzt|sofort)\b`)
	noRightRx     = regexp.MustCompile(`\b(not|do not|don t|no|nicht|kein\w*)( \w+){0,5}? (authori[sz]\w*|eligible|entitled|allowed|permitted|right to work|permission|berechtigt)\b`)
	rightOptRx    = regexp.MustCompile(`\b(authori[sz]ed|right to (live and )?work|eligible|entitled|legally|any employer|free to work|allowed to work|permission to work|berechtigt)\b`)
	holderOptRx   = regexp.MustCompile(`\b(valid|current|existing|temporary|dependent|dependant|student|spouse|partner|family|graduate|skilled worker|tier \d|post study|work|residence|arbeits|based on an?) (work |residence |working )*(visas?|permits?|status)\b|^(visa|permit)$|\b((pre )?settled status|blue card|leave to remain|permanent(ly)? resid\w+|green card|niederlassung\w*|aufenthaltstitel|refugee|asylum|asylee|ancestry|youth mobility)\b|\b(have|hold|holding|on) (a |an |my )?(\w+ )?(visa|permit)\b`)
	conditionalRx = regexp.MustCompile(`\b(but|aber|however|until|expir\w*|limited|restricted|only|unless|as long as|bis)\b`)
)

// permitOption is what an option says about the right to work in a place.
type permitOption struct {
	needs, later bool // help with a visa: now, or only later or under a condition
	free         bool // the right, with nothing attached
	none         bool // no right
	holder       bool // works on a visa or permit of their own
	citizen      bool // by citizenship
}

func (o permitOption) says() bool {
	return o.needs || o.later || o.free || o.none || o.holder || o.citizen
}

// readPermit reads an option. asks is what a bare yes means: 1 the user may work there, -1 they need help, 0 unknown.
func readPermit(o string, asks int) permitOption {
	var out permitOption
	denied := noNeedRx.MatchString(o)
	rest := noNeedRx.ReplaceAllString(o, " ")
	out.citizen = optCitizenRx.MatchString(o) || has(o, `\bmy nationality\b`)
	switch need := needOptRx.MatchString(rest); {
	case need && laterOptRx.MatchString(rest) && !nowOptRx.MatchString(rest), need && denied:
		out.later = true
	case need:
		out.needs = true
	case noRightRx.MatchString(rest) && !out.citizen:
		out.none = true
	case denied || rightOptRx.MatchString(rest):
		out.free = !conditionalRx.MatchString(rest)
		out.later = !out.free
	}
	if holderOptRx.MatchString(rest) && !out.needs && !out.later && !out.none {
		out.holder, out.free = true, false
	}
	if out.says() || asks == 0 {
		return out
	}
	// A yes or no with little behind it: "Yes, immediately", "Not now, but in the future".
	switch s := stance(o); {
	case notYetOptRx.MatchString(o), s > 0 && asks < 0 && laterOptRx.MatchString(o) && !nowOptRx.MatchString(o):
		out.later = true
	case s > 0 && asks < 0:
		out.needs = true
	case s < 0 && asks < 0, s > 0 && !conditionalRx.MatchString(o):
		out.free = true
	case s < 0:
		out.none = true
	}
	return out
}

// permitChoice picks the option that is true of the user in the areas asked about.
func (p *person) permitChoice(r *reading, may tri, areas []area) (string, bool) {
	asks := 0
	switch needs := needsRx.MatchString(r.ask) && (!withoutRx.MatchString(r.ask) || !mayRx.MatchString(r.ask)); {
	case needs:
		asks = -1
	case mayRx.MatchString(r.ask):
		asks = 1
	}
	all := make([]permitOption, len(r.opts))
	citizens := false
	for i, o := range r.opts {
		all[i] = readPermit(o, asks)
		citizens = citizens || all[i].citizen
	}
	if may == yes {
		if citizens {
			if v, ok := p.citizenOption(r, areas); ok {
				return v, true
			}
		}
		return r.only(func(i int, _ string) bool { return all[i].free && !all[i].citizen })
	}
	if v, ok := r.only(func(i int, _ string) bool { return all[i].needs }); ok {
		return v, true
	}
	if slices.ContainsFunc(all, func(o permitOption) bool { return o.needs }) {
		return "", false
	}
	return r.only(func(i int, _ string) bool { return all[i].none })
}

// describesPermit reports options that say more about a permit than yes and no.
func (r *reading) describesPermit() bool {
	if !r.q.Choice() {
		return false
	}
	n := 0
	for _, o := range r.opts {
		if len(strings.Fields(o)) > 1 && (optNeedRx.MatchString(o) || rightOptRx.MatchString(o) || holderOptRx.MatchString(o) || laterOptRx.MatchString(o) || noNeedRx.MatchString(o) || optCitizenRx.MatchString(o)) {
			n++
		}
	}
	return n > 0
}

// Claims about where somebody is.
var (
	outsideRx    = regexp.MustCompile(`\b(outside( of)?|not (currently )?(based|living|located|resid\w+) in|abroad|ausserhalb)\b`)
	elsewhereIn  = regexp.MustCompile(`\belsewhere in\b`)
	couldBeRx    = regexp.MustCompile(`\b(can|could|able to|happy to|would) be (based|located)\b`)
	wishRx       = regexp.MustCompile(`\b(i want to|i would like to|i d like to|i prefer)\b`)
	moveOptRx    = regexp.MustCompile(`\b(relocat\w*|move|umzieh\w*|umzug\w*|commut\w*)\b`)
	unwillingRx  = regexp.MustCompile(`\b(not (willing|able|open|prepared|interested|looking)|unwilling|unable|no plans?|cannot|can not|nicht bereit)\b`)
	jobSeatRx    = regexp.MustCompile(`\b(job|role|position|office)s? (is|are|was) (currently )?(located|based|listed)\b`)
	placeClaimRx = regexp.MustCompile(`\bbased (in|there|here|near|at|within|outside|elsewhere)\b|\b\w+ based\b( |$)(with|and|in|or|$)|\b(live|living|located|reside|residing|outside|elsewhere|wohne|lebe)\b`)
)

// situation answers a choice whose options each tell where somebody is and what else is true there: the right to work, a
// move, the way to the office.
func situation(p *person, r *reading) (*Answer, bool) {
	if !r.q.Choice() || len(r.opts) < 2 {
		return nil, false
	}
	places, rights := 0, 0
	for _, o := range r.opts {
		if placeClaimRx.MatchString(jobSeatRx.ReplaceAllString(o, " ")) {
			places++
		}
		if readPermit(o, 0).says() {
			rights++
		}
	}
	if places < 2 || rights < 2 {
		return nil, false
	}
	basis := []string{"fact:personal.country", "fact:work.work_countries"}
	type fit struct{ i, claims int }
	var fits []fit
	for i, o := range r.opts {
		claims, truth := p.situationOf(r, i, o)
		if truth == unknown && r.q.Input != "checkbox_group" && !unwillingRx.MatchString(o) {
			return nil, true
		}
		if truth == yes && claims > 0 {
			fits = append(fits, fit{i, claims})
		}
		if moveOptRx.MatchString(o) && truth == yes {
			basis = append(basis, "fact:work.willing_to_relocate")
		}
	}
	if len(fits) == 0 {
		return nil, true
	}
	if r.q.Input == "checkbox_group" {
		var vs []string
		for _, f := range fits {
			vs = append(vs, r.q.Options[f.i])
		}
		return derived(strings.Join(vs, "; "), true, basis...)
	}
	slices.SortStableFunc(fits, func(a, b fit) int { return b.claims - a.claims })
	if len(fits) > 1 && fits[0].claims == fits[1].claims {
		return nil, true
	}
	return derived(r.q.Options[fits[0].i], true, basis...)
}

// situationOf counts the claims of an option and says whether all of them hold.
func (p *person) situationOf(r *reading, i int, o string) (claims int, truth tri) {
	truth = yes
	claim := func(t tri) { claims++; truth = both(truth, t) }
	raw := r.q.Options[i]
	spots, areas := spotsIn(raw, false), areasIn(raw)
	if len(spots) == 0 && len(areas) == 0 {
		spots, areas, _ = p.target(r)
		if len(spots) == 0 && len(areas) == 0 && p.worksFromHome() {
			areas = []area{{code: p.home.code}} // "the country where I plan to work from"
		}
	}
	if wishRx.MatchString(o) {
		return 1, no // what they would like is theirs to say; it is never picked
	}
	where := areas
	for _, s := range spots {
		if a := (area{code: s.code}); !slices.Contains(where, a) {
			where = append(where, a)
		}
	}
	if len(spots) > 0 && len(where) > 1 {
		where = []area{{code: spots[0].code}}
	}
	country := p.atHome(nil, where, false)
	may, _ := p.rightsIn(where)
	switch {
	case couldBeRx.MatchString(o):
		claim(both(may, either(country, p.factTri("work.willing_to_relocate"))))
	case outsideRx.MatchString(o):
		claim(country.not())
	case elsewhereIn.MatchString(o):
		claim(country)
	case placeClaimRx.MatchString(o):
		if len(spots) > 0 {
			claim(p.atHome(spots, nil, true))
		} else {
			claim(country)
		}
	}
	switch s := readPermit(o, 0); {
	case s.needs:
		claim(may.not())
	case s.citizen && p.nationalityOf() != nil:
		claim(triOf(p.citizenIn(where)))
	case s.none:
		claim(may.not())
	case s.free:
		claim(may)
	case s.later, s.holder:
		claim(no)
	}
	switch {
	case unwillingRx.MatchString(o):
		claim(p.factTri("work.willing_to_relocate").not())
	case moveOptRx.MatchString(o):
		claim(p.factTri("work.willing_to_relocate"))
	}
	return claims, truth
}
