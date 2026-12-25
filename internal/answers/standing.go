package answers

import (
	"regexp"
	"slices"
	"strconv"
	"strings"
)

// Standing answers: general statements the user gave once for all employers (profile.Statements). A question is
// answered only when the statement covers all it asks; without the statement it stays open, whatever it is about.

const (
	// kinWords are the people the statement about relatives covers: relatives, partner and close friends, in one's own
	// household too.
	kinWords = `(relatives?|related (by .{0,30}?)?to|family( members?)?|members? of (your |the |my )?(own |immediate )?(family|household)|household members?|domestic partners?|spouse|(close |personal )+(friends?|relationships?)|friends|verwandte?\w*|verwandtschaft\w*|angehoerige\w*|familienmitglied\w*|lebenspartner\w*)`
	// staffWords tie them to the employer.
	staffWords = `(works?|working|worked|employ\w*|at (our|this|the) (company|organi[sz]ation|firm)|at [a-z0-9]+|staff|colleagues?|with us|here|arbeite\w*|beschaeftig\w*|taetig|mitarbeite\w*|bei uns|in unserem)`
)

// matter is one statement with the questions it answers.
type matter struct {
	key string
	rx  *regexp.Regexp // what the question is about
	not *regexp.Regexp // more than the statement says, or another matter
	// answer writes the statement the way the question takes it.
	answer func(p *person, r *reading, said string) (string, bool)
}

var matters = []matter{
	{"public_office",
		regexp.MustCompile(`\b(government (official|employee)|(work\w*|employed|serv\w*) (for|by|in|at) (an? |the )?(\w+ )?(government|public authority|state owned \w+|ministry|behoerde\w*)|public official|public (office|administration)|politically exposed|amtstraeger\w*|oeffentliche\w* (amt|aemter|verwaltung)|politisch exponiert\w*)\b`),
		regexp.MustCompile(`\b(procurement|contract award|experience|erfahrung|clients?|customers?|project\w*|financial interest)\b`), denied},
	{"relatives",
		regexp.MustCompile(`\b` + kinWords + `\b.*\b` + staffWords + `\b|\b` + staffWords + `\b.*\b` + kinWords + `\b`),
		regexp.MustCompile(`\b(financial|shares?|stocks?|invest\w*|own|owns|owned|customers?|names? of|visa|sponsor\w*|permit|emergency|relocat\w*|support\w*|professional (connections?|relationships?)|acquaintances?|do you know|kennst du|kennen sie|jemanden|if you (work|join|are)|move|moving|hold a role|senior leaders?|competitors?|government|recommend\w*|refer|invite|hire|would you|ever|used to|formerly|frueher)\b`), denied},
	{"restrictions",
		regexp.MustCompile(`\b(non ?compet\w*|non ?solicit\w*|restrictive covenants?|post employment restrictions?|contractual (restrictions?|obligations?|limitations?)|restrictions? .{0,40}\b(joining|working|accepting|starting)|wettbewerbs(verbot|klausel)\w*|vertragliche\w* (be|ein)schraenkung\w*|vertragliche\w* (verpflichtung|bindung)\w*|konkurrenzklausel|(agreements?|obligations?|contracts?|clauses?|vereinbarung\w*) .{0,80}\b(restrict|limit|prevent|prohibit|keep|stop|bar|conflict|einschraenk)\w*|(restrict|limit|conflict|einschraenk)\w* .{0,80}\b(agreements?|covenants?|vereinbarung\w*))\b`),
		regexp.MustCompile(`\b(i (agree|accept|will|understand|acknowledge|sign)|(do|would|will|are) you (willing to )?(agree|accept|sign)|agree to (a|an|our|the|sign)|our (non|own)|not (bound|subject|restricted)|free (of|from)|visa|sponsor\w*|does your|do your|contain\w*)\b`), denied},
	{"side_jobs",
		regexp.MustCompile(`\b(outside (business )?(activit\w*|employment)|side (business\w*|jobs?)|secondary employment|second job|nebenbeschaeftigung\w*|nebentaetigkeit\w*|other professional commitments|employment exclusivity|(another|other|additional|second|further) (paid )?(jobs?|employment|occupation)|moonlight\w*|on the side|nebenbei|nebenher|(serve|sit|seat|member) (on|of) .{0,20}\bboards?|board seats?|aufsichtsrat\w*|(own|current|existing) (business|company) (running|alongside|next to|besides?|going)|(run|keep|continue) .{0,20}\b(own|current|existing|side) (business|company)|weitere\w* (job|beschaeftigung|taetigkeit)\w*)\b`),
		regexp.MustCompile(`\b(suchst|moechtest du eine? neben|looking for|minijob|previous\w*|openings?|offers?|interviews?|opportunit\w*|interested|considered|contact\w*|apply|applied|applying|invest\w*|shares?)\b`), exclusive},
	{"recording",
		regexp.MustCompile(`\b(record(ing|ings|s|ed)?|transcri(be|bes|bed|ption|ptions|bing)|note ?tak(er|ers|ing)|tak(e|ing) notes|mitschreiben|mitschneiden|mitschnitt|aufnehmen|protokollier\w*|aufzeichn\w*|aufgezeichnet|transkri\w*)\b.*\b(interview\w*|calls?|conversations?|gespraech\w*|meetings?)\b|\b(interview\w*|calls?|conversations?|gespraech\w*|vorstellungsgespraech\w*)\b.*\b(record(ing|ings|s|ed)?|transcri(be|bes|bed|ption|ptions|bing)|note ?tak(er|ers|ing)|aufzeichn\w*|aufgezeichnet|transkri\w*|mitschreiben|mitschneiden|mitschnitt|aufnehmen|protokollier\w*)\b`),
		regexp.MustCompile(`\b((do|did|can|have) you (take|record|transcribe|use)|permission|integrity|fraud|deepfake|record a|please record|loom|marketing|criminal|experience (in|with|recording)|did you|have you|i will not|prohibit\w*)\b`), agreed},
	{"checks",
		regexp.MustCompile(`\b(background (checks?|screening|investigations?)|reference checks?|(provid\w+|give|share|supply|name) .{0,20}\breferences?|(pre )?(employment|pre ?employment) (screening|checks?)|criminal (records?|background) checks?|references and criminal|zuverlaessigkeitsueberpruefung|hintergrund(ueber)?pruefung|hintergrundcheck|referenzpruefung|referenzcheck|fuehrungszeugnis .{0,40}(vorleg|einreich)\w*)\b`),
		regexp.MustCompile(`\b(credit|financ\w*|drugs?|alcohol|medical|health|clearance|federal|obtain|convicted|have you (ever )?(been|had)|fingerprint\w*|polygraph)\b`), agreed},
	{"clearance",
		regexp.MustCompile(`\b(clearances?|clearence|security cleared|(have|hold) .{0,40}security (checks?|vetting)|(sc|dv|bpss|ctc|ts sci) (cleared|or|and)|sicherheitsueberpruef\w*|sicherheitsueberpruefung|sicherheitsfreigabe|ue ?[123])\b`),
		regexp.MustCompile(`\b(customs?|willing|bereit|failed|denied|refused|revoked|lost|sales|or are eligible|or eligible|able to obtain|eligibility requirements|if you|do you meet|undergo|agree\w*|consent\w*|requires?|subject to|process|obtain\w*|get)\b`), noClearance},
	{"military",
		regexp.MustCompile(`\b(military (obligations?|service|duty)|wehrdienst|wehrpflicht|national service)\b`),
		regexp.MustCompile(`\b(veteran\w*|branch|rank|disab\w*)\b`), served},
	{"contract",
		regexp.MustCompile(`\b((kind|type) of (employment|contract|engagement)|employment contract or|(employment|contract|engagement) (type|preference)|preferred (contract|employment)|anstellungsart|beschaeftigungsart|vertragsart|art der (anstellung|beschaeftigung)|(contract|freelance\w*|permanent|perm|employee|employed) or (as )?(an? )?(contract\w*|freelance\w*|perm|permanent|employee|employed)|preferencia de contratacao|tipo di contratto|(b2b|freelance|contractor|contract) .{0,40}(contract|basis|agreement|arrangement)|freiberuflich\w*|auf freelance basis|festanstellung)\b`),
		regexp.MustCompile(`\b(experience|erfahrung|visa|sponsor\w*|current\w*|aktuell\w*|derzeit\w*|years?|clients?|negotiat\w*|when|notice|salary|rate|authori[sz]\w*|invoice|award|ever|previously|been|former)\b`), contracted},
	{"working_time",
		regexp.MustCompile(`\b(full time|part time|vollzeit\w*|teilzeit\w*|40 ?h(ours?)?|wochenstunden|(stunden|hours) (pro|per|a|each) (woche|week)|how many hours .{0,30}\b(per|a|each) week|weekly availability|uur per week|(arbeits|stellen)?pensum|beschaeftigungsgrad|stellenprozent\w*|^availability$|^verfuegbarkeit$|working time model|arbeitszeitmodell)\b`),
		regexp.MustCompile(`\b(experience|erfahrung|authori[sz]\w*|visa|sponsor\w*|permit|erlaubnis|worked|employed|employee|internship|praktikum|coursework|student|semester|us|u s|business hours|time ?zone|kundentermine|vor ort|on ?site|office|remote|hourly|salary|gehalt\w*|lohn\w*|freelance\w*|core hours|years?|overtime|weekends?|shifts?|later( on)?|at some point|in the long run|spaeter|irgendwann|current\w*|currently|derzeit\w*|aktuell\w*|momentan\w*|last|previous|appl(y|ying) (for|to)|conflicts?|prevent\w*|hinder\w*|verhinder\w*)\b`), hours},
}

// stated reports a question about a matter the user can settle with a statement.
func stated(text string) bool {
	return slices.ContainsFunc(matters, func(m matter) bool { return m.rx.MatchString(text) && !m.not.MatchString(text) })
}

// standing answers from what the user stated once.
func standing(p *person, r *reading) (*Answer, bool) {
	text := r.label
	if len(strings.Fields(text)) <= 6 && r.asks == 0 { // "Interview Recording Consent": the hint says what is asked
		text = strings.TrimSpace(text + " " + r.hint)
	}
	for _, m := range matters {
		said := p.fact("statement." + m.key)
		if (m.key == "contract" || m.key == "working_time") && (r.simplePolar() && r.q.Choice() || r.box()) {
			continue // demanded reads what else the question wants
		}
		if said == "" || !m.rx.MatchString(text) || m.not.MatchString(r.label) && (m.key != "clearance" || !r.q.Choice() || r.polar()) || r.q.Input == "date" || salaryRx.MatchString(r.label) {
			continue
		}
		v, ok := m.answer(p, r, said)
		return derived(v, ok, "fact:statement."+m.key)
	}
	return nil, false
}

// yesNoAsk are the openings of a question that wants yes or no.
const yesNoAsk = `(^|\b(and|or|knowledge|please confirm|let us know) )(do|does|did|are|is|am|will|would|can|could|have|has|may|if (any|you)|whether|hast|haben|hat|bist|sind|ist|gibt|arbeite\w*|kannst|koennen|besteht|bestehen|unterliegst|unterliegen|stimmst|willst|moechtest|waerst|waeren|darf|duerfen|gaat|ga je)\b`

// denied says that nothing of the kind exists.
func denied(_ *person, r *reading, _ string) (string, bool) {
	if r.free() && !has(r.label, yesNoAsk) {
		return "", false
	}
	if r.q.Choice() && !r.polar() {
		return r.only(func(_ int, o string) bool { return stance(o) < 0 })
	}
	return r.yesNo(false, true)
}

// exclusive denies side jobs, or confirms that there are none.
func exclusive(p *person, r *reading, said string) (string, bool) {
	if len(r.opts) == 1 || r.box() {
		if !has(r.label+" "+r.hint, `\b(no other|no further|keine (andere|weitere)\w*) (professional |paid |berufliche\w* )?(commitments?|employment|jobs?|activit\w*|taetigkeit\w*|beschaeftigung\w*)\b`) {
			return "", false
		}
		return r.tick()
	}
	return denied(p, r, said)
}

// tick accepts the only thing a field offers.
func (r *reading) tick() (string, bool) {
	switch {
	case r.box():
		return "Yes", true
	case len(r.q.Options) == 1 && !optRefuseRx.MatchString(r.opts[0]):
		return r.q.Options[0], true
	}
	return "", false
}

var (
	acceptOptRx = regexp.MustCompile(`^(yes|ja|i (consent|agree|accept|acknowledge)|agree\w*|accept\w*|acknowledge\w*|ich (stimme|willige|bin einverstanden)|einverstanden|opt in)\b`)
	refuseOptRx = regexp.MustCompile(`^(no|nein|opt out|decline|i (do not|don t|decline|would prefer not|prefer not)|ich (stimme nicht|willige nicht|moechte nicht)|nicht einverstanden)\b`)
)

// agreed says yes, or no where the user refuses, to something the employer wants to do.
func agreed(_ *person, r *reading, said string) (string, bool) {
	yes := said != "no"
	switch {
	case r.box(), len(r.q.Options) == 1:
		if !yes {
			return "", false
		}
		return r.tick()
	case r.q.Choice():
		want, other := acceptOptRx, refuseOptRx
		if !yes {
			want, other = refuseOptRx, acceptOptRx
		}
		return r.only(func(_ int, o string) bool { return want.MatchString(o) && !other.MatchString(o) })
	case !r.free() || !has(r.ask, yesNoAsk):
		return "", false
	}
	return r.yesNo(yes, true)
}

func noClearance(p *person, r *reading, _ string) (string, bool) {
	switch {
	case r.q.Choice() && r.simplePolar():
		return r.yesNo(false, true)
	case r.q.Choice():
		// "Never held one, but I would be eligible" says more than the user did.
		if v, ok := r.only(func(_ int, o string) bool {
			return has(o, `\b(do not|don t|never) (currently )?(hold|held|have)\b.*\bwilling\b|\bnever held\b.*\bwilling\b`) && !has(o, `\b(believe|eligib\w*|meet)\b`)
		}); ok && p.fact("statement.checks") == "agree" { // they said that they agree to be checked
			return v, true
		}
		return r.only(func(_ int, o string) bool {
			return (stance(o) < 0 || has(o, `\b(never held|do not (currently )?hold|no clearance|none|keine)\b`)) &&
				!has(o, `\b(but|eligible|eligibility|believe|willing|would|aber|sure)\b`)
		})
	case !r.free():
		return "", false
	case has(r.ask, `^(what|which|welche\w*|if)\b`):
		return r.say("None", "Keine"), true
	case !has(r.ask, yesNoAsk):
		return "", false
	}
	return r.yesNo(false, true)
}

func served(_ *person, r *reading, said string) (string, bool) {
	if said == "not_applicable" {
		if r.free() {
			return r.say("Not applicable", "Nicht zutreffend"), true
		}
		return r.only(func(_ int, o string) bool { return notApplicableRx.MatchString(o) })
	}
	if !has(r.label, `\b(complet\w*|fulfil\w*|done|finished|geleistet|abgeleistet|absolviert|erfuellt|status)\b`) {
		return "", false
	}
	if r.q.Choice() && !r.polar() {
		return r.only(func(_ int, o string) bool {
			return has(o, `^(completed|done|fulfilled|geleistet|abgeleistet|absolviert)\b`)
		})
	}
	return r.yesNo(true, false)
}

var notApplicableRx = regexp.MustCompile(`^(n a|na|not applicable|does not apply|nicht zutreffend|entfaellt|trifft nicht zu|exempt\w*|befreit)\b`)

var (
	permanentRx = regexp.MustCompile(`\b(permanent|perm|employee|employment contract|payroll|festanstellung|festangestellt|unbefristet\w*|angestellt\w*|clt|cdi|indeterminato|indefinido|vast|vaste|fast|fastanstallning|tillsvidare\w*|fastansettelse|umowa o prace|nedeterminata?|sem termo|efetivo)\b`)
	freelanceRx = regexp.MustCompile(`\b(freelanc\w*|contract|contractor|contracting|b2b|self employed|selbststaendig\w*|freiberufl\w*|pj|prestador|partita iva|autonomo|zzp|zelfstandige|independant)\b`)
	eitherRx    = regexp.MustCompile(`\b(both|either|beides?|egal|indiferente|no preference|keine praeferenz|open to both)\b`)
	otherWorkRx = regexp.MustCompile(`\b(minijob\w*|nebenjob\w*|werkstud\w*|working student|intern|internship|praktik\w*|temporary|fixed term|befristet\w*|apprentice\w*|ausbildung|cdd|temporal|determinato|tijdelijk|stage|stagiaire|tirocinio|alternance|interim|practicas|a termo)\b`)
)

func contracted(_ *person, r *reading, said string) (string, bool) {
	permanent, freelance := said != "freelance", said != "permanent"
	if r.free() || r.polar() {
		if r.free() && !has(r.ask, yesNoAsk) {
			switch said {
			case "permanent":
				return r.say("Permanent employment", "Festanstellung"), true
			case "freelance":
				return r.say("Freelance", "Freiberuflich"), true
			}
			return r.say("Permanent or freelance", "Festanstellung oder freiberuflich"), true
		}
		perm, free := permanentRx.MatchString(r.ask), freelanceRx.MatchString(strings.ReplaceAll(r.ask, "permanent contract", ""))
		if perm == free || !has(r.ask, yesNoAsk) {
			return "", false
		}
		return r.yesNo(perm && permanent || free && freelance, false)
	}
	if !r.q.Choice() {
		return "", false
	}
	kind := func(o string) (perm, free bool) {
		if otherWorkRx.MatchString(o) {
			return false, false
		}
		perm = permanentRx.MatchString(o)
		return perm, freelanceRx.MatchString(o) && !perm
	}
	if permanent && freelance {
		if v, ok := r.only(func(_ int, o string) bool { return eitherRx.MatchString(o) }); ok {
			return v, true
		}
		if r.q.Input != "checkbox_group" {
			return "", false
		}
		var vs []string
		for i, o := range r.opts {
			if perm, free := kind(o); perm || free {
				vs = append(vs, r.q.Options[i])
			}
		}
		return strings.Join(vs, "; "), len(vs) == 2
	}
	return r.only(func(i int, o string) bool {
		perm, free := kind(o)
		// "An employee in our London office" says more than the kind of contract.
		return (perm && permanent || free && freelance) && len(areasIn(r.q.Options[i])) == 0 && len(spotsIn(r.q.Options[i], true)) == 0
	})
}

var (
	fullRx = regexp.MustCompile(`\b(full time|vollzeit\w*|tempo pieno|heltid|100|40 ?h(ours?)?)\b`)
	partRx = regexp.MustCompile(`\b(part time|teilzeit\w*|tempo parziale|deltid)\b`)
)

// fullWeek is what a full-time job means where a form wants a number of hours.
const fullWeek = 40

// hours answers how much the user wants to work.
func hours(_ *person, r *reading, said string) (string, bool) {
	full, part := said != "part_time", said != "full_time"
	atLeast := match(`\b(\d{1,2}) (hours?|stunden|uur|h)\b`).FindStringSubmatch(r.label)
	switch {
	case r.polar(), r.box(), r.free() && has(r.ask, yesNoAsk):
		if atLeast != nil {
			n, _ := number(atLeast[1])
			if !full || n > fullWeek {
				return "", false
			}
			return r.yesNo(true, false)
		}
		f, h := fullRx.MatchString(r.label), partRx.MatchString(r.label)
		if f == h || h && !part && !has(r.ask, `\b(looking for|want|suchst|moechtest|seeking)\b`) {
			return "", false
		}
		return r.yesNo(f && full || h && part, false)
	case r.free() && len(strings.Fields(r.ask)) > maxPlainAsk:
		return "", false
	case r.free():
		if !has(r.label, `\b(how many|wie viele?|hoe ?veel|wochenstunden|stunden|hours)\b`) {
			if r.label == "availability" || r.label == "verfuegbarkeit" || said == "either" {
				return "", false // when, not how much
			}
			if full {
				return r.say("Full time", "Vollzeit"), true
			}
			return r.say("Part time", "Teilzeit"), true
		}
		return "40", said == "full_time" && has(r.label, `\b(work|available|availability|want|like|wish|desired|arbeiten|verfuegbar\w*|moechtest|wunsch\w*|beschikbaar|werken|wochenstunden)\b`)
	case !r.q.Choice():
		return "", false
	}
	if has(r.label, `\b((arbeits|stellen)?pensum|beschaeftigungsgrad|stellenprozent\w*|workload)\b`) {
		return r.only(func(_ int, o string) bool { return said == "full_time" && has(o, `^100$`) })
	}
	if !slices.ContainsFunc(r.opts, func(o string) bool { return !has(o, `^\d{1,2}( ?(h|hours?|stunden|std))?$`) }) { // "20, 30, 40"
		return r.only(func(_ int, o string) bool { return said == "full_time" && strings.HasPrefix(o, strconv.Itoa(fullWeek)) })
	}
	named := slices.ContainsFunc(r.opts, func(o string) bool { return fullRx.MatchString(o) || partRx.MatchString(o) })
	if !named {
		return "", false
	}
	if full && part {
		return r.only(func(_ int, o string) bool {
			return eitherRx.MatchString(o) || fullRx.MatchString(o) && partRx.MatchString(o)
		})
	}
	return r.only(func(_ int, o string) bool {
		if otherWorkRx.MatchString(o) {
			return false
		}
		f, h := fullRx.MatchString(o), partRx.MatchString(o)
		return f && !h && full || h && !f && part
	})
}
