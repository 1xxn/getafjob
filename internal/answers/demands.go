package answers

import (
	"regexp"
	"slices"
	"strings"
)

// A yes to "this role is full time and three days in the office, is that fine?" is a yes to both. The demands of a
// question are read apart, each is checked against the facts, and one that is not known, or not even recognized,
// leaves the whole question to the user.

// demand is one thing a job wants of somebody.
type demand struct {
	name  string
	rx    *regexp.Regexp
	holds func(p *person, r *reading) (tri, string)
}

const (
	freelanceWords = `(freelanc\w*|1099|(independent )?contractors?|b2b|self employed|contract (role|position|basis|work|assignment|job)|contracting|freiberuf\w*|selbststaendig\w*|freie\w* mitarbeit\w*)`
	permanentWords = `(permanent( (employment|contract|position|role|job))?|permanently employed|employment contract|(on|via|through) (our|the|a) (local )?payroll|arbeitsvertrag|festanstellung|unbefristet\w*|direct employment|employee contract)`
)

var (
	demands = []demand{
		{"hours", regexp.MustCompile(`\b(full time|vollzeit\w*|part time|teilzeit\w*|(at least |min(imum|destens)?( of)? )?(\d{1,2} ?(h|hrs|hours?|stunden)( of work| of \w+ availability)? ?(a|per|each|every|pro|die|in der)? ?(week|weekly|woche)|[234]\d ?(h|hrs|hours?|stunden))|hours of weekly)\b`), hoursHold},
		{"contract", regexp.MustCompile(`\b(` + freelanceWords + `|` + permanentWords + `)\b`), contractHolds},
		{"presence", regexp.MustCompile(`\b(offices?|on ?site|in person|in office|vor ort|buero\w*|hybrid\w*|headquarters|hq|hub|studio|praesenz\w*|commut\w*|relocat\w*|umzieh\w*|(based|located|live|living|reside|residing|resident) (with)?in)\b`), presenceHolds},
		{"travel", regexp.MustCompile(`\b(travel\w*( to)?( (our|the))?( customers?| clients?)?( sites?| offices?)?|reisebereit\w*|dienstreisen?|reisen|reisetaetigkeit)\b`), travelHolds},
		{"language", regexp.MustCompile(`\b(fluent\w*|speak|proficien\w*|native|fliessend\w*|sprich\w*|sprech\w*|\w*kenntnisse|command of)\b`), languageHolds},
		{"rights", regexp.MustCompile(`\b(authori[sz]ed|right|eligible|entitled|allowed|legally) (to |able to )?(legally )?(live and )?work\b|\bwork (permit|authori[sz]ation)\b|\barbeitserlaubnis\b`), rightsHold},
		{"remote", regexp.MustCompile(`\b(fully |100 |completely |vollstaendig )?(remote\w*|from home|home ?office)\b`), func(p *person, _ *reading) (tri, string) {
			if p.fact("preferences.remote") == "true" {
				return yes, "fact:preferences.remote"
			}
			return unknown, ""
		}},
		// What nobody here knows.
		{"other", regexp.MustCompile(`\b(salary|budget|compensation|pay|gehalt\w*|rate|euros?|eur|usd|shifts?|nights?|weekends?|on ?call|overtime|schicht\w*|wochenende\w*|rufbereitschaft|start(ing)? (in|on|by|from)|january|february|march|april|may|june|july|august|september|october|november|december|immediately|clearance|vetting|physical\w*|lift\w*|time ?zones?|hours overlap|core hours|experience|years|degree|certifi\w*|licen[cs]e|equipment|probation|unpaid|assignment|coding (test|challenge)|vaccin\w*|temporary|fixed term|befristet\w*|internship|maternity|later on|at some point|in the long run|spaeter|irgendwann|employer of record|eor|agency|umbrella)\b`),
			func(*person, *reading) (tri, string) { return unknown, "" }},
	}
	// consentRx: the question wants to know whether something suits the user.
	consentRx = regexp.MustCompile(`\b(comfortable|amenable|willing|able|available|availability|ok|okay|open to|interested|happy|agree|accept\w*|acceptable|suits?|suitable|works? for you|fine|confirm|can you|could you|would you|will you|looking|seek|seeking|ready|prepared|possible|feasible|meet|commit|eligible|passt|moeglich|bereit|kannst|koennen|koenntest|einverstanden|suchst|waere|in ordnung|vorstellen|arrangement|alright|good with|desired|what you (want|need|are after)|interessier\w*|moechtest|moechten sie|willst|wuerdest|infrage|in frage|denkbar|vorstellbar)\b`)
	// insteadRx: what the job is not.
	insteadRx = regexp.MustCompile(`\b(instead of|rather than|statt|anstatt|not|no|nicht|keine?) ((a|an|as|considering|accepting|offering|looking|for|open|to|candidates|applicants|any|eine?r?|als) )*` + freelanceWords + `( \w+)?\b`)
	// aboutPast: a question about what somebody has done.
	aboutPast = regexp.MustCompile(`^(have you|do you have .{0,60}\bexperience|did you|hast du|haben sie)\b`)
	// demandFiller are words that ask for nothing.
	demandFiller = wordSet(`a an the this that these those is are be being been you your yourself we our ours us i im it its they them role roles position positions job jobs opportunity vacancy employment employed employee work working worker basis only just open thus therefore
		please note confirm candidate candidates applicant applicants looking interested interest eligible willing able comfortable happy okay ok fine acceptable accept agree available suit suits suitable for as on in at with of to and or also but will would can could may might do does did have has having if whether
		arrangement setup set up requirement requirements require requires required requiring currently now offer offers offered offering consider considering under type kind model team company contract contracts would like want wish seek seeking being direct directly local here there so then hence such what which how about
		day provide such days week weeks per each every weekly daily times time x once twice one two three four five full part minimum min least most more than up approximately around usually typically normally expected expect need needs needed able come attend join meet meeting commit commitment able feasible possible hiring hire desired ready prepared commute commuting
		occasional occasionally frequently regular regularly some sometimes when where from by our colleagues months month monthly year yearly quarter quarterly percent sure well very good both all any other within country countries city location locations area region place home house base based located living live reside residing resident europe
		sound sounds right hello hi during period entire duration long term ongoing availability alright way yes no not without instead rather via through between monday tuesday wednesday thursday friday office offices hub hubs headquarters headquarter site sites onsite person hybrid schedule policy pattern model flexible flexibility
		ich du sie wir uns unser unsere unserem dir dich ihnen ist sind bist waere ein eine einen einem einer der die das den dem des es fuer in im an am auf mit und oder zu zum zur als bei von diese dieser dieses stelle rolle position job arbeit arbeiten arbeitest kannst koennen koenntest moechtest passt das okay bereit suchst suche moeglich vorstellen tage tag woche pro monat stelle taetigkeit einverstanden ordnung nur bitte interessiert infrage frage kommt auch dich an nach bestaetige dass hier vor ort buero`)
)

// laterOnRx: some day, which nobody has said anything about.
var laterOnRx = regexp.MustCompile(`\b(later( on)?|at some point|in the long run|in (a few|the coming) years|spaeter|irgendwann)\b`)

func hoursHold(p *person, r *reading) (tri, string) {
	said, basis := p.fact("statement.working_time"), "fact:statement.working_time"
	full, part := said == "full_time" || said == "either", said == "part_time" || said == "either"
	label := match(`\b(for|within|in|after|fuer|innerhalb von|nach) \d{1,2} (hours|stunden)\b( (and|of|or|und|after|then|to)\b|$)`).ReplaceAllString(r.label, " ") // "kept for 24 hours"
	m := match(`\b(at least |min\w* (of )?|mindestens )?(\d{1,2}) ?(h|hrs|hours?|stunden)\b`).FindStringSubmatch(label)
	f, h := fullRx.MatchString(r.label), partRx.MatchString(r.label)
	switch {
	case said == "" || f && h || laterOnRx.MatchString(r.label):
		return unknown, ""
	case h:
		return triOf(part), basis
	case f:
		return triOf(full), basis
	case m != nil:
		n, _ := number(m[3])
		if n < 20 && !has(r.label, `\b(week|weekly|woche|woechentlich)\b`) {
			return unknown, "" // hours of something else
		}
		switch {
		case n >= 35 && n <= fullWeek, m[1] != "" && n < 35 && full:
			return triOf(full), basis
		case n < 30 && m[1] == "":
			return triOf(part), basis
		}
	}
	return unknown, ""
}

func triOf(b bool) tri {
	if b {
		return yes
	}
	return no
}

func contractHolds(p *person, r *reading) (tri, string) {
	said, basis := p.fact("statement.contract"), "fact:statement.contract"
	label := insteadRx.ReplaceAllString(r.label, " ")
	free, perm := has(label, `\b`+freelanceWords+`\b`), has(label, `\b`+permanentWords+`\b`)
	switch {
	case said == "" || free == perm || laterOnRx.MatchString(r.label):
		return unknown, ""
	case free:
		return triOf(said != "permanent"), basis
	}
	return triOf(said != "freelance"), basis
}

func rightsHold(p *person, r *reading) (tri, string) {
	areas := areasIn(r.q.Label)
	if len(areas) == 0 {
		areas = p.jobCountries()
	}
	return p.rightsIn(areas)
}

func travelHolds(p *person, r *reading) (tri, string) {
	most, ok := leadingNumber(p.fact("work.travel"))
	if !ok {
		return unknown, ""
	}
	want := 0.0
	if m := shareRx.FindStringSubmatch(r.q.Label); m != nil && !officeRx.MatchString(r.label) {
		want, _ = number(m[1])
	} else if !has(r.label, `\b(occasional\w*|sometimes|from time to time|gelegentlich\w*|few times a year|quarterly)\b`) && most < 25 {
		return unknown, ""
	}
	return triOf(most > 0 && most >= want), "fact:work.travel"
}

func languageHolds(p *person, r *reading) (tri, string) {
	out, basis := yes, "languages"
	langs := languagesIn(r.label)
	if len(langs) == 0 {
		return unknown, ""
	}
	need, sure := r.levelAsked()
	for _, k := range langs {
		out = both(out, p.reaches(k, need, sure))
		if l, _, _, ok := p.speaks(k); ok {
			basis += "\nlanguage:" + l.Name
		}
	}
	return out, basis
}

// presenceHolds says whether the user can be where the job wants them, as often as it does.
func presenceHolds(p *person, r *reading) (tri, string) {
	spots, areas, _ := p.target(r)
	if len(spots) == 0 && len(areas) == 0 {
		return unknown, ""
	}
	basis := "fact:personal.city"
	place := p.atHome(spots, areas, true)
	if place != yes && (relocateRx.MatchString(r.label) || !has(r.label, `\b(are|do) you (currently |already |now )*(based|located|living|live|residing|reside|resident)\b`)) {
		move := p.wouldMove()
		place = either(place, move)
		basis += "\nfact:work.willing_to_relocate"
	}
	days := yes
	if officeRx.MatchString(r.label) && !travelRx.MatchString(r.label) || r.officeDays() > 0 {
		days = p.officeFits(r)
		basis += "\nfact:work.office_days"
	}
	return both(place, days), basis
}

// demandsOf finds what a yes/no question says the job asks for; claimed is false when a rule for one matter alone knows
// it better.
func (r *reading) demandsOf() (found []demand, claimed bool) {
	label := insteadRx.ReplaceAllString(r.label, " ")
	for _, d := range demands {
		if d.rx.MatchString(label) {
			found = append(found, d)
		}
	}
	names := func(n string) bool { return slices.ContainsFunc(found, func(d demand) bool { return d.name == n }) }
	if names("rights") && has(label, `\b(authori[sz]ed|eligible|entitled|allowed|legally|right) .{0,30}\b(full time|vollzeit)\b`) {
		found = slices.DeleteFunc(found, func(d demand) bool { return d.name == "hours" }) // a permit for full-time work
	}
	if names("presence") && names("remote") { // "2 days from home" is part of how often one is in the office
		found = slices.DeleteFunc(found, func(d demand) bool { return d.name == "remote" })
	}
	if names("rights") && !names("contract") && !names("hours") || len(found) < 2 && !names("hours") && !names("contract") {
		return found, false
	}
	either := fullRx.MatchString(label) && partRx.MatchString(label) || has(label, `\b`+freelanceWords+`\b.*\bor\b.*\b`+permanentWords+`\b|\b`+permanentWords+`\b.*\bor\b.*\b`+freelanceWords+`\b`)
	return found, !either // which of the two
}

// refused is the first demand the user does not meet.
func (p *person) refused(r *reading, found []demand) (name, basis string) {
	for _, d := range found {
		if t, b := d.holds(p, r.clauseOf(d, len(found) > 1)); t == no {
			return d.name, b
		}
	}
	return "", ""
}

// demanded answers a yes/no question about what a job asks for.
func demanded(p *person, r *reading) (*Answer, bool) {
	if !r.q.Choice() && (!r.free() || r.asks == 0) || r.q.Choice() && !r.simplePolar() || !consentRx.MatchString(r.label) || aboutPast.MatchString(r.ask) || needsRx.MatchString(r.label) || helpRx.MatchString(r.label) {
		return nil, false
	}
	found, claimed := r.demandsOf()
	if !claimed {
		return nil, false
	}
	if name, basis := p.refused(r, found); name != "" { // one no is enough; its reason is all that counts
		v, ok := r.yesNo(false, false)
		return derived(v, ok, basis)
	}
	var bs []string
	for _, d := range found {
		t, b := d.holds(p, r.clauseOf(d, len(found) > 1))
		if t != yes {
			return nil, true
		}
		bs = append(bs, b)
	}
	if p.unread(r, insteadRx.ReplaceAllString(r.label, " ")) > 0 {
		return nil, true
	}
	v, ok := r.yesNo(true, false)
	return derived(v, ok, bs...)
}

// clauseOf narrows a question to the part a demand stands in, so that "based in Europe and available to travel to Rome"
// does not ask for a home in Rome.
func (r *reading) clauseOf(d demand, several bool) *reading {
	if !several || d.name != "presence" && d.name != "travel" && d.name != "language" {
		return r
	}
	var parts []string
	for _, s := range sentences(r.q.Label) {
		for _, c := range match(`(?i)\s+(?:and|und|as well as|sowie)\s+|;\s+`).Split(s, -1) {
			if t := words(c); d.rx.MatchString(t) && (d.name != "presence" || !travelRx.MatchString(t)) {
				parts = append(parts, c)
			}
		}
	}
	if len(parts) == 0 {
		return r
	}
	c := *r
	c.q.Label = strings.Join(parts, ", ")
	c.label = spelled(words(c.q.Label))
	c.ask, c.raw = c.label, c.q.Label
	return &c
}

// unread counts the words of a question that belong to no demand, to no place and no name, and ask for something
// nobody here has understood.
func (p *person) unread(r *reading, label string) int {
	for _, d := range demands {
		label = d.rx.ReplaceAllString(label, " ")
	}
	names := map[string]bool{}
	for _, w := range strings.FieldsFunc(r.q.Label, func(c rune) bool { return strings.ContainsRune(" ,.;:()/?!'’\"-", c) }) {
		if w != "" && w[:1] != strings.ToLower(w[:1]) {
			names[words(w)] = true
		}
	}
	for w := range strings.FieldsSeq(words(p.k.Job.Company)) {
		names[w] = true
	}
	n := 0
	for w := range strings.FieldsSeq(label) {
		if _, isNumber := number(w); !demandFiller[w] && !names[w] && !isNumber && len(languagesIn(w)) == 0 && len(w) > 1 {
			n++
		}
	}
	return n
}
