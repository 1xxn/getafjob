package answers

import (
	"regexp"
	"slices"
	"strconv"
	"strings"

	"github.com/1xxn/getafjob/internal/platform/prose"
)

// Questions about the user's positions and degrees beyond employer, title and years: whether they worked for a named
// company, have a job now, at what level, from home, with which grades, and a short text about themselves. The
// positions and degrees of the profile are the user's whole history; without any, nothing is said.

var (
	namedEmployerRx = regexp.MustCompile(`(?:[Ee]mployed (?:by|at|with|within|in)|[Ee]mployee (?:of|at|with|within|in)|[Ww]ork(?:ed|ing)?(?: as an? \w+)? (?:for|at|within)|[Pp]art of),?\s+(?:(?:any|an?|one)\s+(?:company|entity|subsidiary|member|part|affiliate|business)\s+(?:of|in|within)\s+)?(?:the\s+)?([A-Z][\w&.'’-]*(?:\s+(?:[A-Z&(][\w&.'’)-]*|and|or|of|und|oder))*)`)
	// aKindRx: a kind of company, not one company.
	aKindRx         = regexp.MustCompile(`\b(fortune|big (four|4|tech)|faang|maang|start ?ups?|scale ?ups?|series [a-e]|compan(y|ies)|industry|sector|enterprises?|agenc\w*|remote\w*|saas|b2b|us|u s|eu|european|english|german|google cloud|home)\b`)
	aroundWorkRx    = regexp.MustCompile(`\b(customers?|partners?|suppliers?|competitors?|vendors?|clients?|anyone|someone|friends?|relatives?|family|how long|how many|when|why|refer\w*|experience|product|products|government|union|authori[sz]\w*|visa|sponsor\w*|reason)\b`)
	timeFrameRx     = regexp.MustCompile(`\b(within|last|past|since|over the) .{0,20}\b(months?|years?|\d+)\b`)
	internalRx      = regexp.MustCompile(`^(are you (an? )?((current|currently|former|previous|existing|returning|ex|an|or|a) )*(applying as an )?(internal (applicant|candidate|employee)|associate|employee|team member|boomerang|rehire|contractor)( boomerang| rehire)?|intern (ansoger|sokande|soker)|internal (applicant|candidate)|interne[rs]? bewerb\w+|current employee)( (of|at|with) (.*))?$`)
	employedNowRx   = regexp.MustCompile(`^((are you|bist du|sind sie) (currently |derzeit |aktuell |at the moment )?(employed|angestellt|berufstaetig|in employment|in beschaeftigung|in einem (beschaeftigungs|arbeits|anstellungs)verhaeltnis|in (einer )?anstellung)( at the moment| currently)?|currently employed)$`)
	situationRx     = regexp.MustCompile(`\b((arbeits|beschaeftigungs|berufs)situation|beschaeftigungsstatus|(berufliche|aktuelle) situation|(current )?employment (status|situation))\b`)
	employedOptRx   = regexp.MustCompile(`^(festangestellt\w*|angestellt\w*|in (fester |permanent |full time )?(anstellung|employment)|(currently |permanently |full time )?employed( full time| permanently)?|employee|unbefristet angestellt|en (poste|activite)|salariee?|empleado|trabajando|occupato|in loondienst|anstalld|ansat|ansatt|zatrudniony|angajat)$`)
	notPermanentRx  = regexp.MustCompile(`\b(intern|internship|praktik\w*|werkstud\w*|working student|freelanc\w*|freiberuf\w*|contractor|self employed|selbststaendig\w*|student assistant|founder|gruender\w*|owner)\b`)
	currentLevelRx  = regexp.MustCompile(`\b(current|most recent|present|aktuell\w*) (or most recent )?((job|career|seniority|professional) )?(level|seniority)\b|\bseniority level\b|\bkarrierestufe\b`)
	yearsAtLevelRx  = regexp.MustCompile(`^how many years .{0,60}\b(senior|staff|principal|lead)\b.{0,40}\blevel\b`)
	firmsRx         = regexp.MustCompile(`(?i)\b(?:work(?:ed|ing)?|employed)\b.{0,40}\b(?:following|these) (?:firms|companies|organi[sz]ations|employers|entities)\b[^:]{0,60}:\s*(\S.+)$`)
	lastJobsRx      = regexp.MustCompile(`\b(last|most recent|previous|past|recent|former|prior|letzte\w*|bisherige\w*|vorherige\w*) (\w+ )?(employers|companies|jobs|arbeitgeber|firmen|stellen)\b|\bemployment history\b`)
	formerRx        = regexp.MustCompile(`^((what|who) (is|was) )?(your |the name of your )?(previous|former|prior) (employer|company|job title|position|role|title)( name)?$`)
	inRoleRx        = regexp.MustCompile(`^how long have you (been|worked) (in|at|for|with) your (current|present) (\w+ )?(role|position|job|employer|company)$|^(time|years) in (your )?current (role|position|job|company)$`)
	remoteWorkRx    = regexp.MustCompile(`\bremote(ly)? (work(ing)? )?experience\b|\bexperience (with |in )?(remote work\w*|working remote\w*)\b|\bworked (\w+ )?remotely\b|\bworked in an? (\w+ ){0,3}remote\b|\bexperience working in an? (\w+ ){0,4}remote\b|\berfahrung (mit|im) (remote\w*|home ?office)\b`)
	wayOfWorkRx     = regexp.MustCompile(`\b(preferred|preference|prefer|ideal|bevorzugte\w*)\b.{0,40}\b(way of working|work(place|ing)? (model|mode|arrangement|style|type|setup|setting|location type)|arbeitsmodell)\b|\b(work(place|ing)?) (preference|type preference)\b|^do you prefer .{0,30}\b(remote\w*|on ?site|office|hybrid)\b`)
	allRemoteRx     = regexp.MustCompile(`\b(all|fully|full|100|remote first|completely|entirely) ?(remote\w*)?\b`)
	gradeRx         = regexp.MustCompile(`\b(grades?|gpa|abschlussnoten?|notendurchschnitt|endnote|gesamtnote)\b|^(deine |ihre )?note\b|\bnote (im|des|deines|ihres|in deinem) \w+`)
	notGradeRx      = regexp.MustCompile(`\b(note that|please note|take note|enterprise|high|school|abitur|transcript|pay|salary|grade level|commercial|production)\b`)
	germanSchoolRx  = regexp.MustCompile(`\b(universitaet|hochschule|fachhochschule|technische universitaet|tu|th|fh|dhbw|duale hochschule|berufsakademie|humboldt|ludwig maximilians)\b`)
	universityRx    = regexp.MustCompile(`^(what|which) (is your )?(university|school|college)\b|^(university|school|college|school name|universitaet|hochschule|your university)( attended)?$|\bquelle (ecole|universite)\b`)
	aboutYouRx      = regexp.MustCompile(`^(summary|profile summary|professional summary|short summary|personal summary|zusammenfassung|kurzprofil|(please )?(provide|give|write)( us)? a (short|brief) summary of your (\w+ )?(experience|background|profile|career)|(short|brief) summary of your (\w+ )?(experience|background|profile|career))$`)
	introduceRx     = regexp.MustCompile(`^((can|could) you )?(please )?(briefly )?introduce yourself( briefly| shortly| in (a few|one or two|two|a couple of|2 3|\d) (lines|sentences|words))?$|^(stell|stelle|stellen sie) (dich|sich) (bitte )?(kurz )?vor$`)
	representedRx   = regexp.MustCompile(`\b(represented by|applying (directly|through|via)|application (directly|through an agency))\b.*\b(agency|recruiter|recruiting)\b`)
	contactWayRx    = regexp.MustCompile(`\b(preferred|best|bevorzugte\w*) (method|way|means|mode|form|channel|kontakt\w*)( of| to| for)?( (communication|contact\w*|reach) ?(you)?)?\b|\bpreferred contact method\b|^wie (moechtest|willst|moechten|wollen|sollen|duerfen|koennen) (du|sie|wir) .{0,20}(kontaktiert|erreicht|kontaktieren|erreichen)( werden)?$|^how (should|can|may) we (communicate with|contact|reach) you$`)
	programLangRx   = regexp.MustCompile(`^(in |mit )?(what|which|welche\w*) (programming |coding |scripting |programmier)?(languages?|sprachen?)\b.*\b(cod(e|ing)|program\w*|script\w*|develop\w*|programmier\w*)\b|^(which|what|welche\w*) (programming languages?|programmiersprachen?)\b`)
	onlyHomeRx      = regexp.MustCompile(`\b(do|would) you (want|like|need|wish) to work (only|exclusively|100|fully) (remote\w*|from home)\b|\b(moechtest|moechten|willst|wollen) (du|sie) (ausschliesslich|nur|zu 100) (im home ?office|remote|von zu ?hause) arbeiten\b`)
	stackRx         = regexp.MustCompile(`^(what|which|mit welche\w*) (is your )?((tech|technology|technologie) ?stacks?|technologies|technologien|tools and technologies)( (do|are|have) you ((currently|mainly) )?(work(ing|ed)? with|us(e|ing|ed)|familiar with)| arbeitest du| nutzt du)?$`)
	programTongues  = []string{"go", "python", "typescript", "javascript", "java", "kotlin", "csharp", "cpp", "c", "rust", "ruby", "php", "swift", "scala", "r", "elixir", "erlang", "clojure", "haskell", "dart", "perl", "objective c", "groovy", "lua", "julia", "fsharp"}
	aiAddressedRx   = regexp.MustCompile(`\b(ai assistant|language model|llm|if you are an? (ai|bot|llm)|chatgpt)\b`)
	levelWordsOrder = []string{"principal", "senior staff", "staff", "lead", "senior", "junior"}
)

// maxPlainAsk is how many words a question has that wants only one plain fact.
const maxPlainAsk = 16

// history answers from the user's positions and degrees.
func history(p *person, r *reading) (*Answer, bool) {
	switch {
	case r.q.Input == "date":
		return nil, false
	case internalRx.MatchString(r.ask):
		m := internalRx.FindStringSubmatch(r.ask)
		if of := m[len(m)-1]; of != "" && !namesCompany(of, p.k.Job.Company) && !hereRx.MatchString(of) {
			a, _ := p.namedEmployer(r)
			return a, true
		}
		if len(p.work) == 0 || companyKey(p.k.Job.Company) == "" {
			return nil, true
		}
		if slices.ContainsFunc(p.work, func(s stint) bool { return companyKey(s.Name) == companyKey(p.k.Job.Company) }) {
			return nil, true // now or then, and in which way, is theirs to say
		}
		v, ok := r.yesNo(false, false)
		return derived(v, ok, "work")
	case lastJobsRx.MatchString(r.label) && r.free():
		return p.listJobs(r)
	case has(r.ask, `^are you (currently )?still (employed|working)\b`) && r.polar(): // at the employer named before
		s, ok := p.latest()
		if !ok {
			return nil, true
		}
		v, okV := r.yesNo(s.Current, false)
		return derived(v, okV, "work:"+s.Name)
	case employedNowRx.MatchString(r.ask), situationRx.MatchString(r.ask):
		return p.employment(r)
	case yearsAtLevelRx.MatchString(r.ask):
		var want []string
		for _, l := range levelWordsOrder {
			if has(r.ask, `\b`+l+`\b`) {
				want = append(want, l)
			}
		}
		n, ok := p.years(false, func(s stint) bool { return has(words(s.Title), `\b(`+strings.Join(want, "|")+`)\b`) })
		if !ok {
			return nil, true
		}
		if r.q.Choice() {
			v, ok := r.pickSpan(n, parseSpan)
			return derived(v, ok, "work")
		}
		return derived(whole(n), n >= 1 && r.free(), "work")
	case currentLevelRx.MatchString(r.ask) && r.q.Choice() && !strings.Contains(r.ask, "level of"):
		s, ok := p.latest()
		if !ok {
			return nil, true
		}
		title := words(s.Title)
		for _, l := range levelWordsOrder {
			if has(title, `\b`+l+`\b`) {
				v, ok := r.only(func(_ int, o string) bool { return o == l || has(o, `^`+l+` (level|engineer|developer|ic)$`) })
				return derived(v, ok, "work:"+s.Name)
			}
		}
		return nil, true // a title without a level says nothing about it
	case formerRx.MatchString(r.ask) && r.free():
		for _, s := range p.byDate() {
			if !s.Current {
				if has(r.ask, `\b(title|position|role)\b`) {
					return derived(s.Title, true, "work:"+s.Name)
				}
				return derived(s.Name, true, "work:"+s.Name)
			}
		}
		return nil, true
	case inRoleRx.MatchString(r.ask):
		s, ok := p.current()
		if !ok || !s.dated {
			return nil, true
		}
		n := s.to.Sub(s.from).Hours() / 24 / 365.25
		if r.q.Choice() {
			v, ok := r.pickSpan(n, parseSpan)
			return derived(v, ok, "work:"+s.Name)
		}
		return derived(whole(n)+r.say(" years", " Jahre"), n >= 2 && r.free(), "work:"+s.Name)
	case onlyHomeRx.MatchString(r.ask) && r.simplePolar():
		most, ok := leadingNumber(p.fact("work.office_days"))
		if !ok || most == 0 {
			return nil, true
		}
		v, okV := r.yesNo(false, false)
		return derived(v, okV, "fact:work.office_days")
	case wayOfWorkRx.MatchString(r.ask) && r.q.Choice():
		// What they wrote as the workplace they prefer, when it names just one way.
		var said []string
		for _, w := range []string{"remote", "hybrid", "on ?site|office|vor ort|buero"} {
			if has(words(p.fact("work.workplace_preferred")), `\b(`+w+`)\b`) {
				said = append(said, w)
			}
		}
		if len(said) != 1 {
			return nil, true
		}
		v, ok := r.only(func(_ int, o string) bool {
			return has(o, `^(fully |100 |full )?(`+said[0]+`)(ly)?\b`) && len(strings.Fields(o)) <= 3
		})
		return derived(v, ok, "fact:work.workplace_preferred")
	case remoteWorkRx.MatchString(r.ask) && (r.simplePolar() || r.free() && has(r.ask, `^(have|do|did|tell|describe|share|please describe|hast|haben|beschreib\w*)\b`)):
		return p.remoteWork(r)
	case gradeRx.MatchString(r.ask) && !notGradeRx.MatchString(r.ask) && r.free() && len(strings.Fields(r.ask)) <= maxPlainAsk:
		return p.grade(r)
	case universityRx.MatchString(r.ask) && r.q.Choice() && len(r.opts) > 3:
		return p.university(r)
	case has(r.ask, `^are you applying (directly|on your own behalf|yourself)\b`) && r.simplePolar():
		v, ok := r.yesNo(true, false)
		return derived(v, ok, "job:source")
	case representedRx.MatchString(r.ask) && r.q.Choice():
		v, ok := r.only(func(_ int, o string) bool {
			return has(o, `\b(myself|directly|direkt|selbst|self)\b`) && !has(o, `\b(agency|recruiter|recruiting)\b`)
		})
		return derived(v, ok, "job:source")
	case has(r.label, `^contact preferences? e ?mail$`) && r.q.Choice():
		v, ok := r.yesNo(true, false)
		return derived(v, ok && p.fact("personal.email") != "", "fact:personal.email")
	case contactWayRx.MatchString(r.ask) && p.fact("personal.email") != "" && len(strings.Fields(r.ask)) <= 10:
		if !r.q.Choice() {
			return nil, true
		}
		v, ok := r.only(func(_ int, o string) bool { return has(o, `^(by |via |per )?e ?mail$`) })
		return derived(v, ok, "fact:personal.email")
	case programLangRx.MatchString(r.ask) && r.free() && len(strings.Fields(r.ask)) <= maxPlainAsk:
		var vs, bs []string
		for _, s := range p.skills {
			if slices.Contains(programTongues, s.key) {
				vs, bs = append(vs, s.name), append(bs, "skill:"+s.name)
			}
		}
		return derived(strings.Join(vs, ", "), len(vs) > 0 && !has(r.ask, `\b(most|primar\w*|best|main|favou?rite|years|why|extent)\b`), bs...)
	case stackRx.MatchString(r.ask) && r.free():
		var vs, bs []string
		for _, s := range p.skills {
			if isTech(s.key) {
				vs, bs = append(vs, s.name), append(bs, "skill:"+s.name)
			}
		}
		return derived(strings.Join(vs, ", "), len(vs) > 0, bs...)
	case r.free() && !aiAddressedRx.MatchString(r.label) && (aboutYouRx.MatchString(r.ask) || introduceRx.MatchString(r.ask)):
		return p.inShort(r)
	}
	return p.namedEmployer(r)
}

// byDate returns the positions, newest first.
func (p *person) byDate() []stint {
	jobs := slices.Clone(p.work)
	slices.SortStableFunc(jobs, func(a, b stint) int { return b.to.Compare(a.to) })
	return jobs
}

// listJobs writes the user's positions, newest first: as many as the form asks for, with title and dates where it wants
// more than names.
func (p *person) listJobs(r *reading) (*Answer, bool) {
	if len(p.work) == 0 || has(r.label, `\b(why|reason|reference\w*|contact|salary|supervisor|manager|describe|how|did you)\b`) {
		return nil, true
	}
	jobs := p.byDate()
	if has(r.label, `\b(previous|past|former|prior|vorherige\w*)\b`) && !has(r.label, `\b(current|recent|last)\b`) {
		jobs = slices.DeleteFunc(jobs, func(s stint) bool { return s.Current })
	}
	if m := match(`\b(\d|two|three|four|five|zwei|drei|vier|fuenf)\b`).FindString(r.label); m != "" {
		n, _ := number(m)
		jobs = jobs[:min(len(jobs), max(1, int(n)))]
	}
	more := has(r.label, `\b(titles?|dates?|positions?|roles?|history|years|period|zeitraum)\b`)
	var vs, bs []string
	for _, s := range jobs {
		v := s.Name
		if more {
			to := r.say("today", "heute")
			if !s.Current {
				to = s.End
			}
			v += ", " + s.Title + ", " + s.Start + r.say(" to ", " bis ") + to
		}
		vs, bs = append(vs, v), append(bs, "work:"+s.Name)
	}
	sep := ", "
	if more {
		sep = "; "
	}
	return derived(strings.Join(vs, sep), len(vs) > 0, bs...)
}

// namedEmployer answers whether the user worked for a company the question names, other than the employer itself.
func (p *person) namedEmployer(r *reading) (*Answer, bool) {
	if m := firmsRx.FindStringSubmatch(r.q.Label); m != nil && len(p.work) > 0 && r.simplePolar() && !has(words(strings.TrimSuffix(r.q.Label, m[1])), `\b(customers?|clients?|partners?|products?)\b`) {
		for _, s := range p.work { // "any of the following firms: ..."
			if namesCompany(words(m[1]), s.Name) {
				return nil, true
			}
		}
		v, ok := r.yesNo(false, true)
		return derived(v, ok, "work")
	}
	m := namedEmployerRx.FindStringSubmatch(r.raw)
	if m == nil || !pastWorkRx.MatchString(r.ask) && !has(r.ask, `^(have|were|did) you\b`) || !r.q.Choice() && !has(r.ask, `^(have|has|are|were|do|did|hast|haben|warst|waren|bist|sind)\b`) {
		return nil, false
	}
	name := words(m[1])
	if len(areasIn(m[1])) > 0 || len(spotsIn(m[1], true)) > 0 || aKindRx.MatchString(name) || aroundWorkRx.MatchString(strings.ReplaceAll(r.ask, name, " ")) || isTech(name) || len(languagesIn(name)) > 0 {
		return nil, false
	}
	for _, s := range p.work {
		if companyKey(s.Name) == "" || !namesCompany(r.label, s.Name) {
			continue
		}
		if timeFrameRx.MatchString(r.ask) || has(r.ask, `\b(currently|now|at the moment)\b`) && !has(r.ask, `\b(ever|before|previously|past)\b`) {
			return nil, true
		}
		v, ok := r.yesNo(true, true)
		return derived(v, ok, "work:"+s.Name)
	}
	if len(p.work) == 0 {
		return nil, true
	}
	if r.q.Choice() {
		v, ok := r.only(func(_ int, o string) bool { return stance(o) < 0 })
		return derived(v, ok, "work")
	}
	v, ok := r.yesNo(false, true)
	return derived(v, ok, "work")
}

// employment answers whether and how the user is employed at the moment.
func (p *person) employment(r *reading) (*Answer, bool) {
	s, now := p.current()
	switch {
	case !now && (len(p.work) == 0 || slices.ContainsFunc(p.work, func(s stint) bool { return !s.dated })):
		return nil, true
	case now && notPermanentRx.MatchString(words(s.Title+" "+s.Name)):
		return nil, true
	case employedNowRx.MatchString(r.ask) && r.simplePolar():
		v, ok := r.yesNo(now, false)
		return derived(v, ok, "work")
	case !now || !r.q.Choice():
		return nil, true
	}
	v, ok := r.only(func(_ int, o string) bool { return employedOptRx.MatchString(o) })
	return derived(v, ok, "work:"+s.Name)
}

// grade gives the final grade of the degree a question names, else of the highest one.
func (p *person) grade(r *reading) (*Answer, bool) {
	var ranks []int
	for _, d := range degreeRxs {
		if d.rx.MatchString(strings.ReplaceAll(r.ask, "bachelors", "bachelor")) {
			ranks = append(ranks, d.rank)
		}
	}
	if len(ranks) > 1 || r.q.Input == "number" && !has(r.ask, `\bnote`) {
		return nil, true
	}
	best, rank, ok := p.finished()
	if len(ranks) == 1 && ranks[0] != rank {
		ok = false
		for _, e := range p.k.Education {
			if !e.Current && degreeRank(words(e.degree())) == ranks[0] {
				if ok {
					return nil, true // two of a kind
				}
				best, ok = e, true
			}
		}
	}
	g := strings.TrimSpace(best.Grade)
	if !ok || g == "" {
		return nil, true
	}
	// 1.7 is excellent in Germany and poor on a scale up to 4.
	if n, err := strconv.ParseFloat(strings.ReplaceAll(g, ",", "."), 64); err == nil && n >= 1 && n <= 4 && germanSchoolRx.MatchString(words(best.Name)) && !r.de {
		g += " (German scale, 1.0 is the best grade)"
	}
	return derived(g, r.free(), "education:"+best.Name)
}

// university picks the user's from a list, or what stands for the ones it lacks.
func (p *person) university(r *reading) (*Answer, bool) {
	if has(r.ask, `\b(do you|are you) (currently |now )?(attend\w*|study\w*|enrolled)\b`) && !has(r.label, `\b(last|did you)\b`) {
		return nil, true // who studies nowhere attends none, and no list says that
	}
	best, _, ok := p.finished()
	if !ok || slices.ContainsFunc(p.k.Education, func(e Station) bool { return e.Current }) {
		return nil, true
	}
	basis := "education:" + best.Name
	name := words(best.Name)
	if v, ok := r.only(func(_ int, o string) bool { return o == name }); ok {
		return derived(v, true, basis)
	}
	if slices.ContainsFunc(r.opts, func(o string) bool { return strings.Contains(o, name) || len(o) > 5 && strings.Contains(name, o) }) {
		return nil, true // perhaps the same under another name
	}
	v, ok := r.other()
	return derived(v, ok, basis)
}

// remoteWork says whether a position was remote; days at home count unless all of it is asked for.
func (p *person) remoteWork(r *reading) (*Answer, bool) {
	full, partly, said := allRemoteRx.MatchString(r.ask), stint{}, len(p.work) > 0
	for _, s := range p.work {
		if s.Workplace == "remote" || s.Workplace == "hybrid" && !full {
			if r.q.Input != "textarea" {
				v, ok := r.yesNo(true, false)
				return derived(v, ok, "work:"+s.Name)
			}
			if text, ok := p.story(storyTeam, r); ok {
				return r.prose([]string{text}, "story:team")
			}
			return nil, true
		}
		if s.Workplace == "hybrid" && partly.Name == "" {
			partly = s
		}
		said = said && s.Workplace != ""
	}
	switch {
	case !said || !p.k.Settled:
		return nil, true
	case r.q.Input == "textarea" && partly.Name != "":
		return r.prose([]string{r.say("Not fully remote so far. At "+partly.Name+" I worked partly from home and partly in the office.",
			"Bisher nicht komplett remote. Bei "+partly.Name+" habe ich teils von zu Hause und teils im Büro gearbeitet.")}, "work:"+partly.Name)
	}
	v, ok := r.yesNo(false, false)
	return derived(v, ok, "work", settledBasis)
}

// Limits of a text about the user: how many skills it names, and when their own summary is too long for it.
const (
	shortSkills  = 5
	shortSummary = 1000
)

// inShort introduces the user: in their own words where the profile has them, else in one sentence of facts.
func (p *person) inShort(r *reading) (*Answer, bool) {
	if own := p.fact("profile.summary"); own != "" && len(own) <= shortSummary && (r.q.MaxLength == 0 || len([]rune(own)) <= r.q.MaxLength) && german(words(own), "en") == r.de {
		return derived(own, true, "fact:profile.summary")
	}
	s, ok := p.latest()
	n, basis, okYears := p.totalYears()
	if !ok || s.Title == "" || !okYears || n < 1 {
		return nil, true
	}
	var used, rest []string
	for _, k := range p.skills {
		if len(p.prove(term{tech: k.key}).at) > 0 {
			used = append(used, k.name)
		} else {
			rest = append(rest, k.name)
		}
	}
	top := slices.Concat(used, rest)
	top = top[:min(shortSkills, len(top))]
	basisSkills := []string{}
	for _, name := range top {
		basisSkills = append(basisSkills, "skill:"+name)
	}
	years := whole(n) + " " + r.say("years", "Jahren")
	if n < 2 {
		years = r.say("one year", "einem Jahr")
	}
	v := s.Title + r.say(" with ", " mit ") + years + r.say(" of professional experience", " Berufserfahrung")
	if len(top) > 0 {
		v += r.say(", mainly with ", ", vor allem mit ") + prose.List(top, r.language())
	}
	if introduceRx.MatchString(r.ask) {
		article := "a "
		if strings.ContainsAny(strings.ToLower(v[:1]), "aeio") {
			article = "an "
		}
		v = r.say("My name is "+p.fact("personal.full_name")+". I am "+article, "Mein Name ist "+p.fact("personal.full_name")+". Ich bin ") + v
		if c := p.fact("personal.city"); c != "" {
			v += r.say(". I live in ", ". Ich wohne in ") + c
		}
	}
	return derived(v+".", r.q.MaxLength == 0 || len([]rune(v)) < r.q.MaxLength, append([]string{"work:" + s.Name, basis}, basisSkills...)...)
}
