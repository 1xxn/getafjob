package planner

import (
	"regexp"
	"slices"
	"strings"

	"github.com/1xxn/getafjob/internal/platform/places"
	"github.com/1xxn/getafjob/internal/runner/browser"
	"github.com/1xxn/getafjob/internal/runner/executor"
)

// Questions about the right to work are read for three things: what a yes means (may work, or needs a visa), which
// country they are about, and whether the applicant may work there. A question where one of them is unclear stays open.

var (
	selfEmployedRx = regexp.MustCompile(`\b(contractors?|freelanc\w*|self employed|freiberuf\w*|selbststaendig\w*)\b`)
	// aboutPermitRx asks how long or for what a permit is good.
	aboutPermitRx = regexp.MustCompile(`^(is|are|does|do|will|can|could|has|when|how long|until when|ist|laeuft|wie lange) (your|the|my|deine?|ihre?)?\b.{0,30}\b(visa|visum|permit|authori[sz]ation|status|\w*erlaubnis)\b.*\b(limited|temporary|permanent|expir\w*|valid|tied|linked|bound|until|befristet|gueltig|laeuft)\b`)
	fromAbroadRx  = regexp.MustCompile(`\b(from|outside) (abroad|another country|other countries|the country|home)\b|\baus dem ausland\b`)
	withMoveRx    = regexp.MustCompile(`\brelocation (and|or|support|assistance|package|help)\b|\b(and|or) relocation\b`)
	rightToLiveRx = regexp.MustCompile(`\bto (legally )?(live|reside|stay)( (and|or) work)?\b|\bto work (and|or) (live|reside)\b`)
	tripRx        = regexp.MustCompile(`\b(business )?(trips?|travels?|travell?ing|visits?|dienstreisen?|interviews?|to enter|work(ing)? (with|on|under) an? (\w+ )?(permit|visa))\b`)
	// tiedRx: an option that ties its yes or no to a condition, looseRx the words that untie it again.
	tiedRx  = regexp.MustCompile(`\b(but|only|until|expir\w*|renew\w*|future|later|temporar\w*|student|if|when|restrict\w*|limit\w*|with)\b`)
	looseRx = regexp.MustCompile(`\b(no|without|not|any) (any )?(restrict\w*|limit\w*)|\b(now (or|and)|or) (in the )?(future|later)\b|\bnow or in the future\b`)
	mayRx   = regexp.MustCompile(`\b(authori[sz]ed|eligible|permitted|allowed|entitled|lawful\w*|legally|berechtigt)\b.*\b(work\w*|employ\w*|arbeiten)\b|\b(right|rights|permission|authori[sz]ation|eligibility|eligible|entitlement) to (live and )?(work|be employed)\b|` +
		`\b(work|working|employment) (permit|permits|rights|authori[sz]ation|authori[sz]ations|visa|eligibility)\b|\bworking permit\b|\b(arbeits|beschaeftigungs)(erlaubnis|genehmigung|berechtigung|bewilligung)\b|\baufenthalts (und )?arbeitserlaubnis\b|\blegally (work|employed)\b|\bberechtigt\b.*\b(arbeiten|beschaeftigung)\b`)
	needRx = regexp.MustCompile(`\b(need|needs|require|requires|requiring|required|benoetig\w*|brauch\w*|erforderlich)\b.*\b(sponsor\w*|visas?|visum|work permit|work authori[sz]ation|immigration|right to work support|support|arbeitserlaubnis|arbeitsgenehmigung|aufenthaltstitel|transfer)\b|\b(need|require)s? (an? )?(\w+ )?authori[sz]ation to work\b|` +
		`\bsponsor(ship)? (you|required|needed|is required)\b|\b(immigration|visa|work permit) (case|sponsorship)\b`)
	withoutRx = regexp.MustCompile(`\b(without|ohne|not (need|require)|do not require|dont (need|require))\b.*\b(sponsor\w*|visas?|visum|work permit|employment pass|permit|arbeitserlaubnis)\b`)
	permitRx  = regexp.MustCompile(`sponsor|\b(allowed|entitled|permitted) to work\b|\bvisas?\b|\bvisum\b|permit|authori[sz]|right to|rights\b|legally|eligib|erlaubnis|genehmigung|berechtig|immigration|bewilligung`)
	// eitherRx: one yes for two opposite things.
	eitherRx = regexp.MustCompile(`\b(have|hold|on|got) (a |an )?(\w+ )?(or|and or|oder) (need|require\w*|benoetig\w*)\b|\b(authori[sz]ed|eligible|right to work)\b.*\bor (do|will|would) you\b`)
	// passportRx asks for the citizenship itself.
	citizenRx = regexp.MustCompile(`\b(citizens?|citizenship|passport|staatsangehoerig\w*|staatsbuerger\w*|national)\b`)
	// liveRx: where the applicant lives, moveRx: an alternative to living there.
	liveRx = regexp.MustCompile(`\b(are|do|bist|sind|bin) (you|du|sie|ich|currently|presently)\b.*\b(live|living|reside|residing|located|based|lebst|leben|wohnst|wohnen|wohnhaft|ansaessig)\b|\b(wohnst|lebst) du\b|\bi (am )?(currently )?(live|reside|based|located)\b`)
	moveRx = regexp.MustCompile(`\b(relocat\w*|move|moving|umzieh\w*|umzuziehen|umzug|ziehen|willing|open to|plan\w*|bereit|alternativ\w*)\b`)
	// reachRx asks for more than an address.
	reachRx = regexp.MustCompile(`\b(citizen\w*|right to|national|permanent|nationality|passport|time ?zone|our (\w+ )?(offices?|hubs?|studios?)|(mountain|eastern|central|pacific|european|standard) time|between|continuously|years|export|clearance|equivalent|location that|\d+ (miles|km|minutes|kilometers))\b`)
	// homeRx points to the country the applicant lives in, there to the one of the job.
	homeRx   = regexp.MustCompile(`country of residence|your (current )?residence|where you (currently |are currently |are )?(live|reside|resid\w*|located|based|domiciled)|(current|present) (location|country)|you (currently )?(live|reside) in|with which you reside|in which you (currently )?(live|reside)|land in dem du (derzeit |aktuell )?(wohnst|lebst)|you are currently (in|resid\w*|located|based|domiciled)|that you are located`)
	targetRx = regexp.MustCompile(`target relocation|or your target`)
	allRx    = regexp.MustCompile(`\b(any|every|all) (country|countries)\b|\bworldwide\b`)
	// chosenRx: the country is an answer elsewhere on the form, which its examples may name.
	chosenRx   = regexp.MustCompile(`\b(selected|desired|wish|choose|chosen|previous (question|response|answer))\b`)
	usVisaRx   = regexp.MustCompile(`\b(h ?1 ?b|opt|cpt|f ?1|j ?1|tn|green card)\b`)
	notForMeRx = regexp.MustCompile(`(?i)^\W*(n/?a|not applicable|nicht zutreffend|entf[äa]llt)\b`)
	ifYesRx    = regexp.MustCompile(`\b(if (yes|so|you do)|falls ja|wenn ja)\b`)
	ifNoRx     = regexp.MustCompile(`\b(if (no|not)|falls nein|wenn nein)\b`)
	andRx      = regexp.MustCompile(`\b(and|und)\b`)
	orRx       = regexp.MustCompile(`\b(or|oder)\b`)
)

type tri int

const (
	unknown tri = iota
	yes
	no
)

func triOf(b bool) tri {
	if b {
		return yes
	}
	return no
}

// workplaces are the countries where the user may work without a visa; known is false when they never said.
func (p *Planner) workplaces() (codes []string, known bool) {
	list, ok := p.fact("work.work_countries")
	if !ok {
		if p.K.Profile["work.work_authorized_eu"] == "true" {
			return places.FreeMovement, true
		}
		return nil, false
	}
	for entry := range strings.SplitSeq(list, ";") {
		entry = strings.TrimSpace(entry)
		if strings.EqualFold(entry, "EU") {
			codes = append(codes, places.FreeMovement...)
		} else if c := places.CountryCode(entry); c != "" {
			codes = append(codes, c)
		} else if ps := places.AreasIn(entry); len(ps) > 0 {
			codes = append(codes, ps[0].Countries...)
		} else if entry != "" {
			return nil, false // a place we cannot read: no answer about any country
		}
	}
	return codes, len(codes) > 0
}

// mayWork reports whether the user may work in a country.
func (p *Planner) mayWork(code string) tri {
	codes, known := p.workplaces()
	if known {
		return triOf(slices.Contains(codes, code))
	}
	if p.K.Profile["work.work_authorized_eu"] == "false" && slices.Contains(places.FreeMovement, code) {
		return no
	}
	return unknown
}

// mayWorkIn answers for a place. A region counts as a whole when the user may work in all or none of it; for a job
// open to a region it counts whether they may work where they live.
func (p *Planner) mayWorkIn(pl places.Area, job bool) tri {
	home := places.CountryCode(p.K.Profile["personal.country"])
	var sum []tri
	for _, c := range pl.Countries {
		if m := p.mayWork(c); !slices.Contains(sum, m) {
			sum = append(sum, m)
		}
		if job && len(pl.Countries) > 1 && c == home && p.mayWork(home) == yes {
			return yes
		}
	}
	if len(sum) != 1 {
		return unknown
	}
	return sum[0]
}

// agree is the answer several places share.
func agree(ts []tri) tri {
	if len(ts) == 0 {
		return unknown
	}
	for _, t := range ts {
		if t != ts[0] {
			return unknown
		}
	}
	return ts[0]
}

// permit answers questions about the right to work and visa sponsorship. asked is true for every question about them,
// so that no other rule takes one that stays open.
func (p *Planner) permit(f browser.Field, q question) (v executor.Value, ok, asked bool) {
	if !permitRx.MatchString(q.core) {
		return v, false, false
	}
	if tripRx.MatchString(q.core) {
		return v, false, true // a visa for a journey
	}
	may, need, without := mayRx.MatchString(q.core), needRx.MatchString(q.core), withoutRx.MatchString(q.core)
	if !may && !need || !need && selfEmployedRx.MatchString(q.core) && len(places.AreasIn(q.raw)) == 0 {
		return v, false, false // "eligible to work as a contractor" is about the contract
	}
	if fromAbroadRx.MatchString(q.core) || withMoveRx.MatchString(q.core) && need || aboutPermitRx.MatchString(q.core) {
		return v, false, true // help with two things, or what kind of permit it is
	}
	if q.followUp() || q.essay() || !fits("bool", f.Kind) || eitherRx.MatchString(q.core) && !without {
		return v, false, true
	}
	if !q.yesNo() && (len(f.Options) == 0 || !yesNoOptions(f)) {
		return v, false, true // "what is your work permit status"
	}
	allowed := p.allowed(q)
	if citizenRx.MatchString(q.core) && !may && !need {
		return v, false, true
	}
	answer := allowed
	if need && !without {
		switch allowed {
		case yes:
			if p.K.Profile["work.needs_sponsorship"] == "true" {
				return v, false, true // the user's own answers do not fit together
			}
			answer = no
		case no:
			answer = yes
		default:
			// The user's own answer to the same question, unless it names a country it was not meant for.
			if fact := p.K.Profile["work.needs_sponsorship"]; fact != "" && p.K.Profile["job.location"] == "" && len(places.AreasIn(q.raw)) == 0 && !usVisaRx.MatchString(q.all) {
				return executor.Value{Text: yesNo(f, fact == "true"), Source: "profile.work.needs_sponsorship"}, true, true
			}
		}
	}
	// "Are you living in Sweden, and do you hold a work permit": both have to be true.
	if !need && liveRx.MatchString(rightToLiveRx.ReplaceAllString(q.core, " ")) && andRx.MatchString(q.core) && !homeRx.MatchString(q.core) {
		switch lives := p.livesIn(q); {
		case lives == no || answer == no:
			answer = no
		case lives == unknown:
			answer = unknown
		}
	}
	if answer == unknown {
		return v, false, true
	}
	if slices.ContainsFunc(optionLabels(f), notForMeRx.MatchString) {
		return v, false, true // "not applicable" may be the better answer
	}
	if len(f.Options) == 0 && (answer == yes && ifYesRx.MatchString(q.label) || answer == no && ifNoRx.MatchString(q.label)) {
		return v, false, true // the form wants more than yes or no then
	}
	if i, picked := executor.Match(yesNo(f, answer == yes), optionLabels(f)); picked {
		if n := executor.Normalize(f.Options[i].Label); tiedRx.MatchString(looseRx.ReplaceAllString(n, " ")) {
			return v, false, true // "Yes, with sponsorship": the server reads what each option says
		}
	}
	source := "profile.work.work_countries"
	if _, ok := p.fact("work.work_countries"); !ok {
		source = "profile.work.work_authorized_eu"
	}
	return executor.Value{Text: yesNo(f, answer == yes), Source: source}, true, true
}

// allowed reports whether the user may work in the country the question is about.
func (p *Planner) allowed(q question) tri {
	home := places.CountryCode(p.K.Profile["personal.country"])
	if homeRx.MatchString(q.core) {
		if home == "" {
			return unknown
		}
		t := p.mayWork(home)
		if targetRx.MatchString(q.core) {
			return agree([]tri{t, p.allowedForJob(q)})
		}
		return t
	}
	if allRx.MatchString(q.core) {
		return unknown
	}
	named := places.AreasIn(q.raw + " " + q.list)
	if len(named) == 0 && chosenRx.MatchString(q.core) && strings.Contains(q.cleaned, "(") {
		return unknown
	}
	// "EU or the country where the role is based": the named place is enough.
	var ts []tri
	for _, pl := range named {
		ts = append(ts, p.mayWorkIn(pl, false))
	}
	if len(named) == 0 {
		return p.allowedForJob(q)
	}
	if (orRx.MatchString(q.core) || q.list != "") && slices.Contains(ts, yes) && !slices.Contains(ts, unknown) && !needRx.MatchString(q.core) {
		return yes // one of them is asked for
	}
	return agree(ts)
}

func (p *Planner) allowedForJob(q question) tri {
	if p.named != nil && len(places.JobAreas(p.K.Profile["job.location"])) == 0 {
		return p.mayWorkIn(*p.named, false) // another question of the page says which country it is
	}
	if home := places.CountryCode(p.K.Profile["personal.country"]); home != "" && !p.abroad && !seatRx.MatchString(q.core) && anywhereRx.MatchString(p.K.Profile["job.location"]) {
		return p.mayWork(home) // a remote job is done where the applicant lives
	}
	var ts []tri
	for _, pl := range places.JobAreas(p.K.Profile["job.location"]) {
		ts = append(ts, p.mayWorkIn(pl, true))
	}
	return agree(ts)
}

var (
	// seatRx asks about the country the job belongs to, which "Remote" does not name.
	seatRx = regexp.MustCompile(`\b(job|role|position|opening|vacancy|office)\b.*\b(located|based|listed|advertised|is in)\b|\b(being hired|hired in)\b`)
	// anywhereRx is a job location without any place.
	anywhereRx = regexp.MustCompile(`(?i)^\W*((fully|100 ?%|full|remote|anywhere|worldwide|global(ly)?|international|home ?office|work|from|home|job|position|first|in|the|world)\W*)+$`)
	// abroadRx are the marks of a form made for applicants in the United States.
	abroadRx = regexp.MustCompile(`\b(h ?1 ?b|employment visa status|green card|protected veteran|veteran ?status|veterans?|hispanic|eeo\w*|equal employment opportunity|social security number|401 ?k|e ?verify|state of residence|which (us )?state|what (us )?state|us person|w ?2|1099)\b`)
)

// permitCountry is the one country the page asks about when it asks for a permit; nil when it names none or several.
func permitCountry(fs []browser.Field) *places.Area {
	var out *places.Area
	for _, f := range fs {
		q := readQuestion(f)
		if !mayRx.MatchString(q.core) && !needRx.MatchString(q.core) || q.followUp() || len(f.Options) > 5 {
			continue
		}
		for _, pl := range places.AreasIn(q.raw) {
			if len(pl.Countries) != 1 || out != nil && out.Countries[0] != pl.Countries[0] {
				return nil
			}
			out = &pl
		}
	}
	return out
}

// pointsAbroad reports a page that names another country than the user's in its questions, or is made for one.
func (p *Planner) pointsAbroad(fs []browser.Field) bool {
	home := places.CountryCode(p.K.Profile["personal.country"])
	for _, f := range fs {
		text := f.Label + " " + f.Hint
		if len(f.Options) <= 5 {
			text += " " + strings.Join(optionLabels(f), " ")
		}
		if abroadRx.MatchString(executor.Normalize(text)) {
			return true
		}
		if len(f.Options) > 5 || !permitRx.MatchString(executor.Normalize(text)) && !strings.Contains(strings.ToLower(text), "located") {
			continue // a list of countries or a talk in Paris says nothing about the job
		}
		if slices.ContainsFunc(places.AreasIn(text), func(pl places.Area) bool { return !slices.Contains(pl.Countries, home) }) {
			return true
		}
	}
	return false
}

// yesNoOptions reports a list that has exactly one yes and one no.
func yesNoOptions(f browser.Field) bool {
	labels := optionLabels(f)
	_, y := executor.Match("Yes", labels)
	_, n := executor.Match("No", labels)
	return y && n
}

// livesIn reports whether the user lives in one of the places of the question.
func (p *Planner) livesIn(q question) tri {
	home, city := places.CountryCode(p.K.Profile["personal.country"]), p.K.Profile["personal.city"]
	named := places.AreasIn(q.raw + " " + q.list)
	if home == "" || len(named) == 0 {
		return unknown
	}
	var ts []tri
	for _, pl := range named {
		switch {
		case !slices.Contains(pl.Countries, home):
			ts = append(ts, no)
		case !pl.City, places.SameCity(pl.Name, city):
			ts = append(ts, yes)
		default:
			ts = append(ts, unknown) // another city of the same country: perhaps close enough
		}
	}
	if slices.Contains(ts, yes) {
		return yes
	}
	return agree(ts)
}

// residence answers "do you live in ..." for a place it names.
func (p *Planner) residence(f browser.Field, q question) (v executor.Value, ok bool) {
	if !liveRx.MatchString(q.core) || q.followUp() || q.essay() || q.words > 32 || !q.yesNo() && !yesNoOptions(f) || !fits("bool", f.Kind) || someoneRx.MatchString(q.core) || reachRx.MatchString(q.core) {
		return v, false
	}
	if canRx.MatchString(q.core) && !moveRx.MatchString(q.core) {
		return v, false // "Are you able to work in a hybrid setup based in Stockholm?" is not about the address
	}
	lives := p.livesIn(q)
	if outsideRx.MatchString(q.core) { // "Do you live outside of Germany?"
		switch lives {
		case yes:
			lives = no
		case no:
			lives = yes
		case unknown:
		}
	}
	move, and := moveRx.MatchString(q.label), andRx.MatchString(q.core)
	switch {
	case lives == unknown, lives == no && move && !and, lives == yes && and:
		return v, false // "or willing to move there" and "and able to commute" ask for more than the address
	}
	return executor.Value{Text: yesNo(f, lives == yes), Source: "profile.personal.country"}, true
}

var (
	canRx      = regexp.MustCompile(`\b(able|willing|comfortable|open|happy) to (work|commute|come)\b`)
	outsideRx  = regexp.MustCompile(`\boutside( of)?\b|\bausserhalb\b`)
	relocateRx = regexp.MustCompile(`\brelocat\w*|\bumzug\w*|\bumzuziehen|\bumziehen|umzugsbereit\w*`)
	willingRx  = regexp.MustCompile(`\b(willing\w*|open|ready|prepared|happy|able|comfortable|consider|bereit\w*|moeglich|can you|umzugsbereit\w*|would you relocate)\b`)
	moreRx     = regexp.MustCompile(`\b(own (cost|expense)|independently|timeline|assistance|support|package|need to relocate|to which|to where|which (country|city|location|of)|eigene kosten|(within|in) (\w+ )?(\w+) (days|weeks|months|tagen|wochen|monaten)|immediately|by (january|february|march|april|may|june|july|august|september|october|november|december|\d+))\b`)
)

// relocation answers whether the user would move for the job.
func (p *Planner) relocation(f browser.Field, q question) (v executor.Value, ok, asked bool) {
	if !relocateRx.MatchString(q.core) && (!liveRx.MatchString(q.core) || !relocateRx.MatchString(q.label) || q.others) {
		return v, false, false
	}
	fact := p.K.Profile["work.willing_to_relocate"]
	short := q.words <= 3 // "Relocation", "Umzugsbereitschaft"
	if fact == "" || !short && !willingRx.MatchString(q.label) || moreRx.MatchString(q.core) || q.essay() || q.others || !fits("bool", f.Kind) ||
		len(f.Options) == 0 && !q.yesNo() || q.words > 32 {
		return v, false, true
	}
	// Somebody who lives there already has another answer than no.
	if fact == "false" && len(places.AreasIn(q.raw)) > 0 && p.livesIn(q) != no {
		return v, false, true
	}
	return executor.Value{Text: yesNo(f, fact == "true"), Source: "profile.work.willing_to_relocate"}, true, true
}
