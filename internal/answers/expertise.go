package answers

import (
	"math"
	"regexp"
	"slices"
	"strings"
)

// Questions about experience, skills and activities. A yes needs something in the profile that shows it; a no needs a
// settled profile and a question that is about nothing else. "Have you shipped mobile apps and led a team?" is a yes
// only when both are shown.

const (
	doneWords = `(authored|co authored|advised|consulted|presented|facilitated|built|build|developed|designed|implemented|deployed|shipped|led|managed|owned|worked|used|created|written|run|operated|maintained|supported|integrated|set up|configured|migrated|launched|delivered|tested|automated|investigated|handled|conducted|performed|contributed|coached|mentored|taught|trained|sold|published|scaled|administered|secured|coordinated|driven|architected|programmed|coded|participated|served|introduced|established|optimi[sz]ed|improved|analy[sz]ed|modelled|modeled|debugged|done|prepared|evaluated|validated|hired|recruited|recorded|received|completed)`
	knowNouns = `(experience\w*|expertise|knowledge|skills?|background|familiarity|proficiency|understanding|exposure|track record|speciali[sz]ation|command|certifi\w*)`
	knowDe    = `(\w*erfahrung\w*|\w*kenntnisse|kenntnis|gearbeitet|aufgebaut|gebaut|entwickelt|weiterentwickelt|eingesetzt|verkauft|gewonnen|verantwortet|geleitet|gefuehrt|vertraut|genutzt|umgesetzt|betreut|programmiert|umgang|zertifi\w*|know how|kennst|kennen)`
)

var (
	// didRx asks whether somebody has done or knows something.
	didRx = regexp.MustCompile(`^have you (\w+ )?been in an? .{3,80} role\b|^(has|avez vous|as tu) (deja |ya )?(trabajado|travaille)\b.*\b(con|en|avec|sur)\b|^(har du|har du tidigare) (\w+ )?(erfarenhet|erfaring) (av|med|fra|av att)\b|^(avez vous|justifiez vous|disposez vous|as tu|hai|possiede|tienes|cuentas con)\b.*\b(experience|esperienza|experiencia)\b|^(and |also )?(do|did) you (\w+ ){0,5}?(have|possess|bring|got)\b.{0,140}\b` + knowNouns + `\b|^do you have (over |more than |at least )?(\d+|two|three|five|ten)( \d+)? (or more |plus )?years\b|^(do|did) you (currently |actively |regularly |already |ever )*(use|write|code|program|work with|know (how to )?(use|write|code|program))\b|` +
		`^have you (got\b.{0,60}\b` + knowNouns + `|(\w+ly |ever |already |also |yourself |personally or professionally )*` + doneWords + `\b)|` +
		`^are you (\w+ly |also |very |highly |well )*(proficient|experienced|familiar|skilled|versed|knowledgeable|fluent) (in|with|at|using|working|coding|writing)\b|` +
		`^(hast|haben|verfuegst|verfuegen|besitzt|besitzen|bringst|bringen|kennst|kennen|konntest|konnten|bist|sind) (du|sie)\b.*\b` + knowDe + `\b|^(does|do) your (cv|resume|experience|background) (highlight|include|show)\b`)
	// canRx is about knowing a technology only when it names one.
	canRx = regexp.MustCompile(`^(can|could|would) you (be able to )?(interview|code|program|develop|troubleshoot|write|debug|evaluate|work (in|with))\b|^are (you )?(you )?(comfortable|confident|strong|hands on)\b|^(do you know|kennst du|kennen sie|beherrschst du)\b`)
	// askRx asks for experience in words; countRx for how often somebody did something.
	askRx   = regexp.MustCompile(`^(what|which|welche\w*|was fuer) .{0,60}\b(experience|erfahrung\w*|background|knowledge|kenntnisse)\b|^(please |briefly |can you |could you |bitte )*(describe|tell (us|me)|share|outline|summari[sz]e|specify|give|provide|explain|beschreib\w*|erzaehl\w*|schilder\w*) .{0,60}\b(experience|erfahrung\w*|background|knowledge|expertise)\b|^(what|which) .{0,80} have you ` + doneWords + `\b|^(what|which) .{0,40} are you strongest in\b|^(bitte )?beschreib\w* .{0,80}\b(gearbeitet|genutzt|eingesetzt|beitrag (zu|bei|an|in))\b|^(please )?(briefly )?describe your .{0,40}\b(contributions? to|work (with|on)|involvement in)\b`)
	countRx = regexp.MustCompile(`^how many (?:\w+ ){1,8}?have you (?:\w+ )?` + doneWords + `\b`)
	// lineRx is a line of a list of requirements, with yes and no as its answers.
	lineRx = regexp.MustCompile(`^((\d+|five|three|two|ten)( \d+)? (or more )?(plus )?(years|jahre)|(proven|demonstrated|strong|deep|solid|extensive|hands on|current|practical|professional|working|relevant)( \w+){0,3} (experience|expertise|knowledge|understanding|skills|background|with|record)|experience (in|with|of|as|using|working|building)|has (\w+ )?` + doneWords + `\b|familiarity with|knowledge of|expertise (in|with)|certifications? (such|like|in)|proficien\w+ (in|with)|writes |ich habe (bereits|schon|mehrere jahre|langjaehrige)\b)`)
	// inwardRx is about the person, a relationship or the hiring, whatever else stands there.
	inwardRx = regexp.MustCompile(`\b(convicted|arrested|charged|dismissed|fired|terminated|sued|sue|refused|denied|disabilit\w*|disabled|illness|sick|medical condition|pregnan\w*|clearance|vetted|sanction\w*|bankrupt\w*|driving|driver s|military|armed forces|visas?|sponsor\w*|work permits?|relocat\w*|salary|notice|resign\w*|interview(ed)? (with|at|for|here)|appl(y|ied) (for|to|at|with)|refer(red|ral)\w*|relatives|non compete|background checks?|privacy|nda|name|allerg\w*|vaccin\w*|birth|good conduct|fuehrungszeugnis|dbs|age|gender|marital|crypto wallet)\b`)
	// workedForRx asks about an employer.
	workedForRx = regexp.MustCompile(`\b(worked|working|work|employed) (for|at|within|here|by)\b|\b(worked|working) with (us|our)\b|\bbei uns\b`)
	negatedRx   = regexp.MustCompile(`\b(never|not|without|ausser|nie|nicht|noch nie|excluding|except|lack|dislike)\b`)
	degreeAsk   = regexp.MustCompile(`\b(degree|diploma|bachelor\w*|master s|phd|abschluss|studium|graduated?|enrolled|student|thesis|license|licence|licensed)\b`)
)

// aboutSkills reports a yes/no question about experience and nothing else.
func (r *reading) aboutSkills(q inquiry) bool {
	switch {
	case inwardRx.MatchString(r.ask), len(q.parts) == 0, len(languagesIn(r.ask)) > 0 && speakRx.MatchString(r.ask) && !has(r.ask, `\bexperience\b`), degreeAsk.MatchString(r.ask):
		return false
	case workedForRx.MatchString(r.ask) && (!q.known() || q.named), q.employer:
		return false
	case didRx.MatchString(r.ask):
		return true
	case canRx.MatchString(r.ask):
		return slices.ContainsFunc(q.parts, func(ts []term) bool { return ts[0].tech != "" })
	}
	return r.asks == 0 && r.polar() && lineRx.MatchString(r.ask)
}

var (
	yearsRx      = regexp.MustCompile(`\b(how many years|years of .{0,60}\bexperience|years .{0,40}experience|wie viele jahre|jahre\w* .{0,30}erfahrung|(berufs|arbeits)erfahrung in jahren|number of .{0,30}experience|how much .{0,40}experience|years have you|years (worked|working)|how long have you (\w+ )?(been )?work(ed|ing)|years in \w+|(overall|total|number of) years|cuantos anos|quanti anni)\b`)
	yearsFloorRx = regexp.MustCompile(`\b(?:at least|minimum(?: of)?|min|mindestens|more than|mehr als|over|have|with)? ?(\d{1,2}|one|two|three|four|five|six|seven|eight|nine|ten|zwei|drei|vier|fuenf) ?(?:to \d{1,2} |\d{1,2} )?(?:or more |more )?(?:plus )?(?:years|year|jahre\w*)\b`)
	relevantRx   = regexp.MustCompile(`\b(relevant\w*|similar role|this role|this field|in this position|this position|applicable to|vergleichbare\w*|einschlaegig\w*)\b`)
	// otherYearsRx counts something else than work.
	otherYearsRx = regexp.MustCompile(`\b(ago|last|warranty|plan|stay|should|expect\w*|driving|residency|lived|living|authori[sz]ed|people under|current role|aktuelle\w* (rolle|position)|old)\b`)
	tenureRx     = regexp.MustCompile(`^how long have you (been|worked) in your (current|present) (role|position|job)\b`)
)

// known reports whether something of an inquiry is a technology, a kind of work or an industry.
func (q inquiry) known() bool {
	return slices.ContainsFunc(q.parts, func(ts []term) bool {
		return slices.ContainsFunc(ts, func(t term) bool { return t.tech != "" || t.field != nil })
	})
}

// onlyAI reports an inquiry about AI in general, where the use of AI tools counts too.
func (q inquiry) onlyAI() bool {
	return len(q.parts) > 0 && !slices.ContainsFunc(q.parts, func(ts []term) bool {
		return slices.ContainsFunc(ts, func(t term) bool { return !isAITool(t) })
	})
}

// expertise answers questions about technologies, kinds of work and industries. It stands before the rules that know a
// subject by a few words; experience, at the end, takes what else asks for something the user has done.
func expertise(p *person, r *reading) (*Answer, bool) {
	if a, _ := experience(p, r); a != nil && p.inquire(r.raw+" "+strings.Join(r.q.Options, ", ")).known() {
		return a, true
	}
	return nil, false
}

// experience answers whether, how long and how well the user has done something.
func experience(p *person, r *reading) (*Answer, bool) {
	if r.q.Input == "date" || r.q.Input == "file" {
		return nil, false
	}
	if m := headingRx.FindStringSubmatch(r.raw); m != nil { // "Stack: Describe your ...", "In the last two years, have you ..."
		c := *r
		c.raw = m[1]
		c.ask = spelled(words(c.raw))
		r = &c
	}
	if has(r.ask, `\b(languages?|sprachen?)\b`) && !has(r.ask, `\b(program\w*|script\w*|coding)\b`) || slices.ContainsFunc(r.opts, func(o string) bool { return len(languagesIn(o)) > 0 }) {
		return nil, false // of people, not of programs
	}
	if remoteWorkRx.MatchString(r.ask) {
		return nil, false // the positions tell where the work was done
	}
	if tenureRx.MatchString(r.ask) {
		cur, ok := p.current()
		if !ok || !cur.dated {
			return nil, true
		}
		return r.years(p.now.Sub(cur.from).Hours()/24/365.25, "work:"+cur.Name)
	}
	if a, claimed := p.whichOnes(r); claimed {
		return a, true
	}
	if yearsRx.MatchString(r.ask) && !r.polar() && !r.box() && (!r.q.Choice() || !r.ranked() || r.counted()) {
		return p.howLong(r)
	}
	if countRx.MatchString(r.ask) && !inwardRx.MatchString(r.ask) {
		q := p.inquire(r.raw)
		if len(q.parts) == 0 || q.employer || p.look(q).holds != no {
			return nil, true // which of them count, only the user knows
		}
		return r.years(0, settledBasis)
	}
	if a, claimed := p.howFar(r); claimed {
		return a, true
	}
	if a, claimed := p.howWell(r); claimed {
		return a, true
	}
	if r.free() && r.q.Input != "number" && (askRx.MatchString(r.ask) || theseRx.MatchString(r.ask)) {
		return p.inWords(r)
	}
	if !r.polar() && !r.free() && !p.varied(r) {
		return nil, false
	}
	return p.whether(r)
}

// inWords answers "What experience do you have with ...?".
func (p *person) inWords(r *reading) (*Answer, bool) {
	if fitRx.MatchString(r.label) || whyRx.MatchString(r.label) || proudRx.MatchString(r.label) || nextRx.MatchString(r.label) {
		return nil, false // a text of their own
	}
	raw := r.raw
	if theseRx.MatchString(r.ask) {
		raw = r.q.Label // the sentence before names them
	}
	q := p.inquire(asideRx.ReplaceAllString(raw, " "))
	if len(q.parts) == 0 || q.employer || inwardRx.MatchString(r.ask) || degreeAsk.MatchString(r.ask) || negatedRx.MatchString(r.ask) || moreRx.MatchString(r.label) || len(languagesIn(r.ask)) > 0 {
		return nil, false
	}
	q.strong, q.murky = false, false
	f := p.look(q)
	if f.holds == unknown && len(f.shown) == 0 {
		return nil, true
	}
	return p.tell(r, q, f, false)
}

// theseRx asks about what the sentence before names.
var theseRx = regexp.MustCompile(`^which of (these|the following|them) .*\b(have|do) you\b`)

// asideRx is an exception in brackets that changes nothing about the subject.
var asideRx = regexp.MustCompile(`(?i)\((?:excluding|without|not (?:including|counting)|ohne|exkl)[^)]*\)`)

var headingRx = regexp.MustCompile(`(?i)^\W*(?:[^:?.]{3,45}:|(?:in|over|during) the (?:last|past) [^,?]{3,20},)\s*((?:describe|tell|have you|how|which|please)\b.*)$`)

// whether answers yes or no.
func (p *person) whether(r *reading) (*Answer, bool) {
	floor := 0.0
	if m := yearsFloorRx.FindStringSubmatch(r.ask); m != nil && has(r.ask, `\b(experience|experienced|erfahrung|berufserfahrung|working|worked|years (in|as))\b`) && !otherYearsRx.MatchString(r.ask) {
		floor, _ = number(m[1])
	}
	raw := r.raw
	if m := match(`(?i)^(.*?\?)\s*\(?((?:e\.g\.|such as|for example|z\.\s?b\.|for )\b.*)$`).FindStringSubmatch(r.q.Label); m != nil && strings.HasPrefix(m[1], raw) {
		raw += " " + m[2] // what follows the question names examples of it
	}
	if head, _, ok := strings.Cut(raw, ":"); ok && r.asks == 0 && r.q.Choice() && lineRx.MatchString(words(head)) {
		raw = head // "Writes code: scripts, tooling"; the rest explains
	}
	q := p.inquire(raw)
	if floor > 0 && len(q.parts) == 0 && !inwardRx.MatchString(r.ask) && !degreeAsk.MatchString(r.ask) && !q.murky {
		n, basis, ok := p.totalYears()
		if relevantRx.MatchString(r.ask) {
			n, ok = leadingNumber(p.fact("work.years_relevant"))
			basis = "fact:work.years_relevant"
		}
		if !ok {
			return nil, true
		}
		v, okV := r.yesNo(n >= floor, false)
		return derived(v, okV, basis)
	}
	if !r.aboutSkills(q) {
		return nil, false
	}
	if negatedRx.MatchString(r.ask) && !has(r.ask, `\bnot only\b`) {
		return nil, true
	}
	f := p.look(q)
	if floor > 0 {
		if most, basis, ok := p.mostYears(); ok && most < floor {
			f.holds, f.basis = no, []string{basis} // nobody has more years with one thing than they have worked at all
		} else if f.holds == yes {
			switch {
			case !f.dated:
				f.holds = unknown
			case f.years < floor:
				f.holds = unknown
				if p.k.Settled {
					f.holds = no
				}
			}
		}
	}
	if f.holds == no && floor == 0 && p.usesAI() && q.onlyAI() && slices.ContainsFunc(q.parts, func(ts []term) bool { return kindsOf[ts[0].tech] != nil || ts[0].field != nil }) {
		f.holds, f.basis = yes, []string{"fact:work.ai_use"} // "AI tools such as Gemini", whichever they use
	}
	if f.holds == unknown {
		return nil, true
	}
	if v, ok := r.bothOrOne(f, q); ok {
		return derived(v, true, f.basis...)
	}
	if v, ok := r.only(func(_ int, o string) bool {
		return has(o, `^(partially|partly|in part|some of (them|these)|teilweise|zum teil)\b`)
	}); ok && f.holds == no && len(f.shown) > 0 {
		return derived(v, true, "skills")
	}
	if !r.q.Choice() && (r.q.Input == "textarea" || detailsRx.MatchString(r.label) || f.holds == no) {
		return p.tell(r, q, f, true)
	}
	if !r.polar() && f.holds == no {
		v, ok := p.denied(r)
		return derived(v, ok, f.basis...)
	}
	v, ok := r.yesNo(f.holds == yes, true)
	return derived(v, ok, f.basis...)
}

var detailsRx = regexp.MustCompile(`\b(if (so|yes)|please|briefly|describe|explain|overview|how long|falls ja|wenn ja|bitte|kurz)\b`)

// varied reports a choice between more than yes and no whose options still say whether.
func (p *person) varied(r *reading) bool {
	_, ok := p.denied(r)
	return r.q.Choice() && ok
}

var bothRx = regexp.MustCompile(`^(yes )?(both|beide\w*)\b`)

// bothOrOne answers "Linux and Docker?" with "Both", "Linux only", "Docker only" and "Neither".
func (r *reading) bothOrOne(f finding, q inquiry) (string, bool) {
	if len(q.parts) != 2 || !slices.ContainsFunc(r.opts, bothRx.MatchString) {
		return "", false
	}
	switch {
	case len(f.lacks) == 0:
		return r.only(func(_ int, o string) bool { return bothRx.MatchString(o) })
	case len(f.shown) == 0:
		return r.none()
	}
	return r.only(func(_ int, o string) bool {
		return !bothRx.MatchString(o) && f.shown[0].tech != "" && slices.Contains(techsIn(o), f.shown[0].tech) && !slices.ContainsFunc(f.lacks, func(t term) bool { return slices.Contains(techsIn(o), t.tech) })
	})
}

// years writes a number of years the way the question takes it.
func (r *reading) years(n float64, basis ...string) (*Answer, bool) {
	if !r.q.Choice() {
		return derived(whole(n), r.free(), basis...)
	}
	if n == 0 {
		if v, ok := r.none(); ok {
			return derived(v, true, basis...)
		}
	}
	v, ok := r.pickSpan(n, func(o string) (span, bool) {
		if noneOptRx.MatchString(words(o)) {
			return span{}, true
		}
		return parseSpan(match(`^[A-Za-z][.)]\s+`).ReplaceAllString(o, ""))
	})
	return derived(v, ok, basis...)
}

// counted reports options that are mostly numbers.
func (r *reading) counted() bool {
	n := 0
	for _, o := range r.opts {
		if digitRx.MatchString(o) {
			n++
		}
	}
	return n*2 >= len(r.opts) && n > 1
}

// howLong answers years of experience: the full time in positions that show all of it.
func (p *person) howLong(r *reading) (*Answer, bool) {
	ask := words(asideRx.ReplaceAllString(r.raw, " "))
	if otherYearsRx.MatchString(ask) || inwardRx.MatchString(ask) || degreeAsk.MatchString(ask) {
		return nil, true
	}
	q := p.inquire(asideRx.ReplaceAllString(r.raw, " "))
	if len(q.parts) == 0 {
		if q.murky && !has(r.ask, `\b(full time|internships?)\b`) {
			return nil, true
		}
		if relevantRx.MatchString(r.label) {
			n, ok := leadingNumber(p.fact("work.years_relevant"))
			if !ok {
				return nil, true
			}
			return r.years(n, "fact:work.years_relevant")
		}
		n, basis, ok := p.totalYears()
		if !ok {
			return nil, true
		}
		return r.years(n, basis)
	}
	q.strong = false // the time counts positions anyway
	f := p.look(q)
	if f.holds == no && q.onlyAI() && slices.Index(aiUses, p.fact("work.ai_use")) > 0 {
		return nil, true // they work with it, and nothing says for how long
	}
	if f.holds == unknown || !f.dated {
		return nil, true
	}
	return r.years(f.years, f.basis...)
}

// Levels, from nothing to expert. Where a form asks how well somebody knows something, the time with it decides: under a year is
// basic, under four intermediate, under eight advanced, more is expert. A skill without a time is intermediate: the user named it, and nothing says more. Nothing at all is the lowest level.
const (
	levelNone = iota
	levelBasic
	levelIntermediate
	levelAdvanced
	levelExpert
)

func (f finding) level() int {
	switch {
	case f.holds == no:
		return levelNone
	case !f.dated:
		return levelIntermediate
	case f.years < 1:
		return levelBasic
	case f.years < 4:
		return levelIntermediate
	case f.years < 8:
		return levelAdvanced
	}
	return levelExpert
}

var (
	howWellRx = regexp.MustCompile(`\b(how (would|do|can) you (rate|describe|classify|assess|rank|grade)|(would|do) you rate (yourself|your)|how (familiar|proficient|experienced|confident|skilled|strong|comfortable|much (\w+ ){0,3}experience|good)|^rate (yourself|your)|(proficiency|experience|skill|knowledge|competence|expertise) level|level (of|in) (\w+ )?(experience|knowledge|proficiency|expertise|skill|competence|understanding|ownership)|(what|which) level|which (of these |one )?describes (your|how)|best (describes?|reflects?|matches|suits) (your|how|the)|(knowledge|experience).{0,40}\bdo you have (with|of|in)|your (current |own )?(\w+ )?(proficiency|skills?|knowledge|expertise)\b|` +
		`wie (sicher|gut|erfahren|vertraut|schaetzt|bewertest|wuerdest)|kenntnisstand|niveau de (pratique|maitrise)|nivel de|describe your .{0,40}(experience|level|skills?))\b`)
	noneOptRx = regexp.MustCompile(`^([a-f0-9] )?(none|no|not yet|not at all|never|zero|neither|nothing|keine?\w*|nie|noch nicht|bisher (noch )?nicht|aucune?|nessun\w*|nenhum\w*|ningun\w*|little to no|i (currently )?(do not|don t|have not|haven t|have no|have never|had no|am not|did not|never)( really| yet)?( \w+){0,2}?( (have|had|used?|worked|any|professional|experience|led|been))*|i have little to no|ich habe (noch )?(nie|keine\w*|nicht))\b`)
	levelRxs  = []struct {
		level int
		rx    *regexp.Regexp
	}{
		{levelExpert, regexp.MustCompile(`\b(expert\w*|extensive|deep|especialista|specialist|master|principal)\b`)},
		{levelAdvanced, regexp.MustCompile(`\b(advance[ds]|strong|senior|sehr gut\w*|avancee?|avanzad[oa]|avancad[oa]|very good|highly|proficient|fortgeschritten\w*|excellent)\b`)},
		{levelIntermediate, regexp.MustCompile(`\b(intermediate|working knowledge|competent|good|solid|moderate|medium|gute?|intermediaire|regulier\w*|intermedi[oa]|pleno)\b`)},
		{levelBasic, regexp.MustCompile(`\b(beginner|basics?|limited|novice|junior|trainee|entry|elementary|some|little|tried|occasional\w*|hobby|grundkenntnis\w*|anfaenger\w*|debutant\w*|principiante|basic[oa]|occasionnelle|fundamentals?|a few)\b`)},
	}
	theoryRx = regexp.MustCompile(`\b(theoretical|theory|studied|read about|reading|academic|heard|academique)\b`)
	scaleRx  = regexp.MustCompile(`\b(?:from|of|scale) (?:of )?(?:0|1) (?:to|bis|-)? ?(5|10)\b|\b1 (5|10)\b`)
)

// levelOf reads the level an option claims, from what stands before its explanation.
func levelOf(opt string) (int, bool) {
	head, _, _ := strings.Cut(match(`\s[-–—]\s|\s?[:–(,]`).ReplaceAllString(opt, "\x00"), "\x00")
	for _, s := range []string{head, opt} {
		w := words(s)
		switch {
		case w == "" || theoryRx.MatchString(w) || len(strings.Fields(w)) > 9:
			continue
		case noneOptRx.MatchString(w):
			return levelNone, true
		}
		for _, l := range levelRxs {
			if l.rx.MatchString(w) {
				return l.level, true
			}
		}
	}
	return 0, noneOptRx.MatchString(words(opt)) && !theoryRx.MatchString(words(opt))
}

// ranked reports options that are levels.
func (r *reading) ranked() bool {
	n := 0
	for _, o := range r.q.Options {
		if _, ok := levelOf(o); ok {
			n++
		}
	}
	return n >= 2 && n*2 >= len(r.opts)
}

// none is the one option that denies all of it.
func (r *reading) none() (string, bool) {
	return r.only(func(_ int, o string) bool { return noneOptRx.MatchString(o) && !has(o, `\bnot applicable\b|\bheard\b`) })
}

// denied is that option when it does not deny more than is true: "I have not led a team" is none for somebody who has,
// even where the question is about a certain kind of team.
func (p *person) denied(r *reading) (string, bool) {
	v, ok := r.none()
	if !ok { // "Yes, both", "Yes, the first", "Not applicable"
		yeses := 0
		for _, o := range r.opts {
			if stance(o) > 0 {
				yeses++
			}
		}
		if yeses > 0 && yeses == len(r.opts)-1 {
			return r.only(func(_ int, o string) bool { return o == "not applicable" || o == "n a" })
		}
		return "", false
	}
	return v, len(strings.Fields(v)) < 4 || p.look(p.inquire(v)).holds != yes
}

// howWell answers a level. The highest option that claims no more than the user's level counts.
func (p *person) howWell(r *reading) (*Answer, bool) {
	scale := scaleRx.FindStringSubmatch(r.label)
	numeric := r.q.Choice() && r.counted() && !slices.ContainsFunc(r.opts, func(o string) bool { return !match(`^\d+$`).MatchString(o) })
	if !howWellRx.MatchString(r.label) && scale == nil || r.polar() && !r.ranked() && !r.counted() || !r.q.Choice() && scale == nil && !has(r.label, `\b(rate|level|none|beginner|how (familiar|proficient|experienced))\b`) {
		return nil, false
	}
	if inwardRx.MatchString(r.ask) || otherYearsRx.MatchString(r.ask) || len(languagesIn(r.label)) > 0 && speakRx.MatchString(r.label) {
		return nil, false
	}
	raw := r.raw
	if r.asks == 0 {
		raw = r.q.Label
	}
	raw = match(`(?i)\b(on a )?scale (of|from) \d+ ?(to|-|–) ?\d+,?|\([^)]*(highest|lowest|best)[^)]*\)|\b\d+ (being|is) .*$`).ReplaceAllString(raw, "")
	q := p.inquire(raw)
	if len(q.parts) == 0 {
		if r.counted() && !numeric && has(r.label, `\bexperience\b`) {
			return p.howLong(r)
		}
		return nil, false
	}
	q.strong, q.murky = false, q.murky && !r.ranked()
	f := p.look(q)
	if f.holds == unknown || f.holds == no && slices.ContainsFunc(f.shown, func(t term) bool { return t.tech != "" }) && !slices.ContainsFunc(f.lacks, func(t term) bool { return t.words == nil }) {
		return nil, true // a tool they know with words nothing here understands is no "never"
	}
	level := f.level()
	if use := slices.Index(aiUses, p.fact("work.ai_use")); f.holds == no && use > 0 && q.onlyAI() {
		level, f.basis = use, []string{"fact:work.ai_use"} // now and then is basic, every day intermediate, building advanced
	}
	switch {
	case numeric || scale != nil && !r.q.Choice():
		if has(r.label, `\b1 (being|is|as) (the )?(highest|best|expert)\b`) {
			return nil, true
		}
		top := 5
		if numeric {
			top = len(r.opts)
		} else if slices.Contains(scale[1:], "10") {
			top = 10
		}
		v := int(math.Ceil(float64(level+1) * float64(top) / 5))
		if level == levelNone {
			v = 1
			if has(r.label, `\b(0 (to|bis)? ?\d+|0 (being|is|means))\b`) {
				v = 0
			}
		}
		if !r.q.Choice() {
			return derived(whole(float64(v)), r.free(), f.basis...)
		}
		s, ok := r.only(func(_ int, o string) bool { return o == whole(float64(v)) })
		return derived(s, ok, f.basis...)
	case !r.q.Choice():
		return p.tell(r, q, f, false)
	case r.counted() && f.dated:
		if a, _ := r.years(f.years, f.basis...); a != nil {
			return a, true
		}
	}
	if level == levelNone {
		if v, ok := p.denied(r); ok {
			return derived(v, true, f.basis...)
		} else if v != "" {
			return nil, true
		}
	}
	if slices.ContainsFunc(r.opts, func(o string) bool { return has(o, `\b(beiden|both)\b`) }) {
		return nil, true // each of two at its own level
	}
	nowRx, inUse := match(`\b(daily|every day|taeglich|primary|main)\b`), slices.ContainsFunc(f.shown, func(t term) bool {
		return slices.ContainsFunc(p.prove(t).at, func(s stint) bool { return s.Current })
	})
	between := slices.ContainsFunc(r.q.Options, func(o string) bool { l, ok := levelOf(o); return ok && l == levelIntermediate })
	best, bestAt, n := -1, -1, 0
	for i, o := range r.q.Options {
		l, ok := levelOf(o)
		if l == levelAdvanced && !between && has(r.opts[i], `\bproficient\b`) {
			l = levelIntermediate // nothing stands between it and a beginner
		}
		switch {
		case !ok:
			continue
		case !inUse && nowRx.MatchString(r.opts[i]): // more than the time with it shows
			n++
			continue
		case level == levelNone && l > levelBasic, level > levelNone && (l > level || l == levelNone):
			n++
			continue
		}
		n++
		if l == best {
			return nil, true // two options for one level
		}
		if l > best {
			best, bestAt = l, i
		}
	}
	if bestAt < 0 || n < 2 || n < len(r.opts)-1 {
		return nil, true
	}
	return derived(r.q.Options[bestAt], true, f.basis...)
}

// How far somebody got with something, where options tell it in sentences: "I have read about it", "I have used it in
// side projects", "I have run it in production".
const (
	stageNone = iota + 1
	stageTheory
	stageAside // side projects, prototypes
	stageUsed  // not said where
	stageWork
	stageLead // what a CV does not settle
)

var (
	asideOptRx = regexp.MustCompile(`\b(personal|side|hobby|private\w*|own) (projects?|use|time)\b|\b(proofs? of concept|pocs?|prototypes?|pilots?|tutorials?|courses?|experiment\w*|tried|dabbled|privat|nebenprojekt\w*)\b`)
	workOptRx  = regexp.MustCompile(`\b(production|professional(ly)?|commercial(ly)?|at work|in a (previous |past |current )?(job|role)|on the job|produktion|produktiv\w*|beruflich\w*)\b`)
	leadOptRx  = regexp.MustCompile(`\b(led|lead\w*|architect\w*|designed|defined|introduced|expert\w*|deep\w*|extensive\w*|mentor\w*|taught|core|at scale|large scale|several|multiple|many|independently|end to end|geleitet|aufgebaut)\b`)
	usedOptRx  = regexp.MustCompile(`^(yes )?(i (have |ve )?(\w+ )?(used|worked|built|done|written|run|use|work)|ich habe .{0,40}(genutzt|gearbeitet|benutzt|verwendet))\b`)
)

func stageOf(o string) int {
	if _, rest, ok := strings.Cut(o, " but "); ok && noneOptRx.MatchString(o) {
		o = rest // "Not in production, but in side projects"
	}
	switch {
	case has(o, `\b(except|unless|only) \w+ (production|professional)`):
		return 0
	case noneOptRx.MatchString(o):
		return stageNone
	case leadOptRx.MatchString(o):
		return stageLead
	case workOptRx.MatchString(o) && !asideOptRx.MatchString(o):
		return stageWork
	case asideOptRx.MatchString(o):
		return stageAside
	case theoryRx.MatchString(o):
		return stageTheory
	case usedOptRx.MatchString(o):
		return stageUsed
	}
	return 0
}

// howFar picks the stage the positions show. A lead stays open to nobody: who has used it at work has done no less, so
// the option for that is true even where the user has done more.
func (p *person) howFar(r *reading) (*Answer, bool) {
	if !r.q.Choice() || r.q.Input == "checkbox_group" || len(r.opts) < 3 || r.counted() || inwardRx.MatchString(r.ask) || negatedRx.MatchString(r.ask) {
		return nil, false
	}
	stages, told := map[int]int{}, 0
	for _, o := range r.opts {
		if s := stageOf(o); s > 0 {
			told++
			stages[s]++
		}
	}
	if told < len(r.opts)-1 || len(stages) < 3 && stages[stageNone] == 0 || stages[stageWork]+stages[stageUsed]+stages[stageAside] == 0 {
		return nil, false
	}
	q := p.inquire(r.raw)
	if len(q.parts) == 0 {
		return nil, false
	}
	q.strong, q.murky = false, false
	f := p.look(q)
	at := func(stage int) (string, bool) {
		if stages[stage] != 1 {
			return "", false
		}
		return r.only(func(_ int, o string) bool { return stageOf(o) == stage && !p.claimsMore(o) })
	}
	switch f.holds {
	case no:
		v, ok := at(stageNone)
		return derived(v, ok && !has(words(v), `\bheard\b`), f.basis...)
	case yes:
		inJobs := !slices.ContainsFunc(f.shown, func(t term) bool { return len(p.prove(t).at) == 0 })
		if v, ok := at(stageWork); ok && inJobs {
			return derived(v, true, f.basis...)
		}
		if v, ok := at(stageUsed); ok && stages[stageWork]+stages[stageAside] == 0 {
			return derived(v, true, f.basis...)
		}
	default:
	}
	return nil, true
}

// claimsMore reports an option that names something the profile does not show.
func (p *person) claimsMore(o string) bool {
	if noneOptRx.MatchString(o) {
		return false
	}
	q := p.inquire(o)
	for _, part := range q.parts {
		if !slices.ContainsFunc(part, func(t term) bool { return p.prove(t).shown }) {
			return true
		}
	}
	return false
}

var (
	whichRx  = regexp.MustCompile(`\b(select|tick|choose|mark|check) (all )?(of )?(the )?.{0,40}\b(languages?|technologies|tools?|frameworks?|platforms?|databases?|skills)\b.{0,20}\byou\b|\b(which|what|mit welchen|welche\w*)\b.*\b(have you|do you|hast du|haben sie|nutzt du|nutzen sie|you|have formed part)\b.*\b(used?|using|worked|work|experience|erfahrung\w*|gearbeitet|eingesetzt|nutz\w*|know|program|code|run|operated?|deployed|administered|familiar|developed|built|led|done|role)\b|\bexperience with (any of )?the following\b|\bwhich (tools|technologies)\b`)
	wishesRx = regexp.MustCompile(`\b(like|want|love|prefer\w*|interested|focus|willing|moechtest|language .{0,20}prefer)\b`)
	mostRx   = regexp.MustCompile(`\b(most|mainly|primarily|best|strongest)\b`)
)

// whichOnes ticks the options of a list that the profile shows.
func (p *person) whichOnes(r *reading) (*Answer, bool) {
	many := r.q.Input == "checkbox_group"
	if !r.q.Choice() || !whichRx.MatchString(r.label) || wishesRx.MatchString(r.ask) || inwardRx.MatchString(r.ask) || !many && !has(r.label, `\bmost (experience|familiar|worked)\b`) {
		return nil, false
	}
	if negatedRx.MatchString(r.ask) || otherYearsRx.MatchString(r.ask) && !p.k.Settled {
		return nil, true
	}
	about := p.inquire(r.raw) // "Which GCP services ..." asks for experience with GCP as well
	about.murky = false
	about.parts = slices.DeleteFunc(about.parts, func(ts []term) bool { return ts[0].words != nil })
	whole := p.look(about)
	switch {
	case len(about.parts) == 0:
		whole = finding{holds: yes}
	case whole.holds == yes && slices.ContainsFunc(about.parts, func(ts []term) bool { return ts[0].field != nil }):
		return nil, true // "for which of these have you written tests?": the profile does not tie the two together
	}
	strong := about.strong || has(r.label, `\b(personally|customer project)\b`)
	var hits []string
	var bs []string
	known, longest := 0, 0.0
	for i, o := range r.q.Options {
		if noneOptRx.MatchString(r.opts[i]) || openOptRx.MatchString(r.opts[i]) || bothRx.MatchString(r.opts[i]) || has(r.opts[i], `^(mainly|mostly|only) `) {
			known++
			continue
		}
		q := p.inquire(o)
		if len(q.parts) == 1 || match(`^[^(]{2,40}\([^)]*\)$`).MatchString(strings.TrimSpace(o)) { // "Git (GitHub, GitLab)"
			q.parts = q.parts[:min(1, len(q.parts))]
		}
		if slices.ContainsFunc(q.parts, func(ts []term) bool { return ts[0].tech != "" || ts[0].field != nil }) {
			known++
		}
		q.strong, q.murky = strong, false
		f := p.look(q)
		if f.holds == unknown && p.k.Settled && len(q.parts) > 0 && !many {
			return nil, true
		}
		if f.holds != yes || strings.Contains(o, ";") {
			continue
		}
		if head := p.termsIn(match(`[(,]`).Split(o, 2)[0]); len(strings.Fields(o)) > 7 && len(head) > 0 && !p.prove(head[0]).shown {
			continue // a sentence is not true because of one of its examples
		}
		if many || f.years > longest || len(hits) == 0 {
			if !many {
				hits, bs = nil, nil
			}
			hits, bs, longest = append(hits, o), append(bs, f.basis...), f.years
		}
	}
	if known*2 < len(r.opts)-1 && !p.k.Settled || whole.holds == unknown && p.k.Settled {
		return nil, true
	}
	if whole.holds == no || len(hits) == 0 {
		if !p.k.Settled {
			return nil, true
		}
		if use := slices.Index(aiUses, p.fact("work.ai_use")); use > 0 && slices.ContainsFunc(r.opts, aiRx.MatchString) {
			return nil, true // whoever works with AI tools has built something with them; what, only they know
		}
		v, ok := p.denied(r)
		return derived(v, ok, settledBasis)
	}
	if !many && !p.k.Settled || many && mostRx.MatchString(r.ask) && len(hits) > 1 {
		return nil, true
	}
	return derived(strings.Join(hits, "; "), true, bs...)
}
