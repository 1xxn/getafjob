package answers

import (
	"regexp"
	"slices"
	"strconv"
	"strings"
)

// Questions about the user's positions and degrees beyond employer, title and years: whether they worked for a named
// company, have a job now, at what level, from home, with which grades, and a short text about themselves. The
// positions and degrees of the profile are the user's whole history; without any, nothing is said.

var (
	namedEmployerRx = regexp.MustCompile(`(?:[Ee]mployed (?:by|at|with)|[Ww]ork(?:ed|ing)? (?:for|at))\s+(?:the\s+)?([A-Z][\w&.'’-]*(?:\s+(?:[A-Z&(][\w&.'’)-]*|and|or|of|und|oder))*)`)
	// aKindRx: a kind of company, not one company.
	aKindRx         = regexp.MustCompile(`\b(fortune|big (four|4|tech)|faang|maang|start ?ups?|scale ?ups?|series [a-e]|compan(y|ies)|industry|sector|enterprises?|agenc\w*|remote\w*|saas|b2b|us|u s|eu|european|english|german|google cloud|home)\b`)
	aroundWorkRx    = regexp.MustCompile(`\b(customers?|partners?|suppliers?|competitors?|vendors?|clients?|anyone|someone|friends?|relatives?|family|how long|how many|when|why|refer\w*|experience|product|products|government|union|authori[sz]\w*|visa|sponsor\w*|reason)\b`)
	timeFrameRx     = regexp.MustCompile(`\b(within|last|past|since|over the) .{0,20}\b(months?|years?|\d+)\b`)
	internalRx      = regexp.MustCompile(`^(are you (an? )?((current|currently|former|previous|existing|an|or|a) )*(internal (applicant|candidate|employee)|associate|employee|team member)|intern (ansoger|sokande|soker)|internal (applicant|candidate)|interne[rs]? bewerb\w+|current employee)( (of|at|with) (.*))?$`)
	employedNowRx   = regexp.MustCompile(`^((are you|bist du|sind sie) (currently |derzeit |aktuell |at the moment )?(employed|angestellt|berufstaetig|in employment|in beschaeftigung)( at the moment| currently)?|currently employed)$`)
	situationRx     = regexp.MustCompile(`\b((arbeits|beschaeftigungs|berufs)situation|beschaeftigungsstatus|(berufliche|aktuelle) situation|(current )?employment (status|situation))\b`)
	employedOptRx   = regexp.MustCompile(`^(festangestellt\w*|angestellt\w*|in (fester |permanent |full time )?(anstellung|employment)|(currently |permanently |full time )?employed( full time| permanently)?|employee|unbefristet angestellt)$`)
	notPermanentRx  = regexp.MustCompile(`\b(intern|internship|praktik\w*|werkstud\w*|working student|freelanc\w*|freiberuf\w*|contractor|self employed|selbststaendig\w*|student assistant|founder|gruender\w*|owner)\b`)
	currentLevelRx  = regexp.MustCompile(`\b(current|most recent|present|aktuell\w*) (or most recent )?((job|career|seniority|professional) )?(level|seniority)\b|\bseniority level\b|\bkarrierestufe\b`)
	yearsAtLevelRx  = regexp.MustCompile(`^how many years .{0,60}\b(senior|staff|principal|lead)\b.{0,40}\blevel\b`)
	remoteWorkRx    = regexp.MustCompile(`\bremote(ly)? (work(ing)? )?experience\b|\bexperience (with |in )?(remote work\w*|working remote\w*)\b|\bworked (\w+ )?remotely\b|\bworked in an? (\w+ ){0,3}remote\b|\berfahrung (mit|im) (remote\w*|home ?office)\b`)
	allRemoteRx     = regexp.MustCompile(`\b(all|fully|full|100|remote first|completely|entirely) ?(remote\w*)?\b`)
	gradeRx         = regexp.MustCompile(`\b(grades?|gpa|abschlussnoten?|notendurchschnitt|endnote|gesamtnote)\b|^(deine |ihre )?note\b|\bnote (im|des|deines|ihres|in deinem) \w+`)
	notGradeRx      = regexp.MustCompile(`\b(note that|please note|take note|enterprise|high|school|abitur|transcript|pay|salary|grade level|commercial|production)\b`)
	germanSchoolRx  = regexp.MustCompile(`\b(universitaet|hochschule|fachhochschule|technische universitaet|tu|th|fh|dhbw|duale hochschule|berufsakademie|humboldt|ludwig maximilians)\b`)
	universityRx    = regexp.MustCompile(`^(what|which) (is your )?(university|school|college)\b|^(university|school name|universitaet|hochschule|your university)$`)
	aboutYouRx      = regexp.MustCompile(`^(summary|profile summary|professional summary|short summary|personal summary|zusammenfassung|kurzprofil|(please )?(provide|give|write)( us)? a (short|brief) summary of your (\w+ )?(experience|background|profile|career)|(short|brief) summary of your (\w+ )?(experience|background|profile|career))$`)
	introduceRx     = regexp.MustCompile(`^((can|could) you )?(please )?(briefly )?introduce yourself( briefly| shortly| in (a few|one or two|two|a couple of|2 3|\d) (lines|sentences|words))?$|^(stell|stelle|stellen sie) (dich|sich) (bitte )?(kurz )?vor$`)
	representedRx   = regexp.MustCompile(`\b(represented by|applying (directly|through|via)|application (directly|through an agency))\b.*\b(agency|recruiter|recruiting)\b`)
	contactWayRx    = regexp.MustCompile(`\b(preferred|best|bevorzugte\w*) (method|way|means|mode|form|channel|kontakt\w*)( of| to| for)?( (communication|contact\w*|reach) ?(you)?)?\b|\bpreferred contact method\b|^how (should|can|may) we (communicate with|contact|reach) you$`)
	programLangRx   = regexp.MustCompile(`^(in |mit )?(what|which|welche\w*) (programming |coding |scripting |programmier)?(languages?|sprachen?)\b.*\b(cod(e|ing)|program\w*|script\w*|develop\w*|programmier\w*)\b|^(which|what|welche\w*) (programming languages?|programmiersprachen?)\b`)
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
			return nil, true
		}
		if len(p.work) == 0 || companyKey(p.k.Job.Company) == "" {
			return nil, true
		}
		if slices.ContainsFunc(p.work, func(s stint) bool { return companyKey(s.Name) == companyKey(p.k.Job.Company) }) {
			return nil, true // now or then, and in which way, is theirs to say
		}
		v, ok := r.yesNo(false, false)
		return derived(v, ok, "work")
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
	case remoteWorkRx.MatchString(r.ask) && r.simplePolar():
		full := allRemoteRx.MatchString(r.ask)
		for _, s := range p.work {
			if s.Workplace == "remote" || s.Workplace == "hybrid" && !full {
				v, ok := r.yesNo(true, false)
				return derived(v, ok && r.q.Input != "textarea", "work:"+s.Name)
			}
		}
		return nil, true
	case gradeRx.MatchString(r.ask) && !notGradeRx.MatchString(r.ask) && r.free() && len(strings.Fields(r.ask)) <= maxPlainAsk:
		return p.grade(r)
	case universityRx.MatchString(r.ask) && r.q.Choice() && len(r.opts) > 4:
		return p.university(r)
	case representedRx.MatchString(r.ask) && r.q.Choice():
		v, ok := r.only(func(_ int, o string) bool {
			return has(o, `\b(myself|directly|direkt|selbst|self)\b`) && !has(o, `\b(agency|recruiter|recruiting)\b`)
		})
		return derived(v, ok, "job:source")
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
	case r.free() && !aiAddressedRx.MatchString(r.label) && (aboutYouRx.MatchString(r.ask) || introduceRx.MatchString(r.ask)):
		return p.inShort(r)
	}
	return p.namedEmployer(r)
}

// namedEmployer answers whether the user worked for a company the question names, other than the employer itself.
func (p *person) namedEmployer(r *reading) (*Answer, bool) {
	m := namedEmployerRx.FindStringSubmatch(r.raw)
	if m == nil || !pastWorkRx.MatchString(r.ask) || !r.q.Choice() && !has(r.ask, `^(have|has|are|were|do|did|hast|haben|warst|waren|bist|sind)\b`) {
		return nil, false
	}
	name := words(m[1])
	if aKindRx.MatchString(name) || aroundWorkRx.MatchString(strings.ReplaceAll(r.ask, name, " ")) || isTech(name) || len(languagesIn(name)) > 0 {
		return nil, false
	}
	for _, s := range p.work {
		if companyKey(s.Name) == "" || !namesCompany(r.label, s.Name) {
			continue
		}
		if timeFrameRx.MatchString(r.ask) || !has(r.ask, `\b(ever|before|previously|past)\b`) {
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
		if len(p.usedAt(k.key)) > 0 {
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
		v += r.say(", mainly with ", ", vor allem mit ") + enumerate(top, r.say("and", "und"))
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

func enumerate(vs []string, and string) string {
	if len(vs) < 2 {
		return strings.Join(vs, "")
	}
	return strings.Join(vs[:len(vs)-1], ", ") + " " + and + " " + vs[len(vs)-1]
}
