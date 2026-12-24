package answers

import (
	"regexp"
	"slices"
	"strings"
)

// Standing answers: general statements the user gave once for all employers (profile.Statements). A question is
// answered only when the statement covers all it asks; without the statement it stays open, whatever it is about.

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
		regexp.MustCompile(`\b(government (official|employee)|public official|public (office|administration)|politically exposed|amtstraeger\w*|oeffentliche\w* (amt|aemter|verwaltung)|politisch exponiert\w*)\b`),
		regexp.MustCompile(`\b(procurement|contract award|experience|erfahrung|clients?|customers?|project\w*|financial interest)\b`), denied},
	{"relatives",
		regexp.MustCompile(`\b(relatives?|family members?|domestic partners?|spouse|verwandte\w*|angehoerige\w*|familienmitglied\w*|personal relationships?)\b.*\b(work\w*|employ\w*|at|arbeite\w*|beschaeftig\w*|taetig)\b|` +
			`\b(work\w*|employ\w*|arbeite\w*|beschaeftig\w*)\b.*\b(relatives?|family members?|verwandte\w*|angehoerige\w*|familienmitglied\w*)\b`),
		regexp.MustCompile(`\b(financial interest|do you or|you or a|have you or|names? of|visa|sponsor\w*|emergency|relocat\w*|support|professional connections?|acquaintances?|anyone|jemanden|if you (work|join|are)|move|moving)\b`), denied},
	{"restrictions",
		regexp.MustCompile(`\b(non ?compet\w*|non ?solicit\w*|restrictive covenants?|post employment restrictions?|wettbewerbs(verbot|klausel)\w*|konkurrenzklausel|(agreements?|obligations?|vereinbarung\w*) .{0,80}\b(restrict|limit|prevent|conflict|einschraenk)\w*|(restrict|limit|conflict|einschraenk)\w* .{0,80}\b(agreements?|covenants?|vereinbarung\w*))\b`),
		regexp.MustCompile(`\b(i (agree|will|understand|acknowledge)|not (bound|subject|restricted)|free (of|from)|visa|sponsor\w*)\b`), denied},
	{"side_jobs",
		regexp.MustCompile(`\b(outside (business )?(activit\w*|employment)|side (business\w*|jobs?)|secondary employment|second job|nebenbeschaeftigung\w*|nebentaetigkeit\w*|other professional commitments|employment exclusivity)\b`),
		regexp.MustCompile(`\b(suchst|moechtest du eine? neben|looking for|minijob)\b`), exclusive},
	{"recording",
		regexp.MustCompile(`\b(record(ing|ings|s|ed)?|transcri(be|bes|bed|ption|ptions|bing)|note ?tak(er|ers|ing)|aufzeichn\w*|aufgezeichnet|transkri\w*)\b.*\b(interview\w*|calls?|conversations?|gespraech\w*|meetings?)\b|\b(interview\w*|calls?|conversations?|gespraech\w*|vorstellungsgespraech\w*)\b.*\b(record(ing|ings|s|ed)?|transcri(be|bes|bed|ption|ptions|bing)|note ?tak(er|ers|ing)|aufzeichn\w*|aufgezeichnet|transkri\w*)\b`),
		regexp.MustCompile(`\b(permission|integrity|fraud|deepfake|record a|please record|loom|marketing|criminal|experience (in|with|recording)|did you|have you|i will not|prohibit\w*)\b`), agreed},
	{"checks",
		regexp.MustCompile(`\b(background (checks?|screening|investigations?)|reference checks?|criminal (records?|background) checks?|references and criminal|zuverlaessigkeitsueberpruefung|hintergrundueberpruefung|fuehrungszeugnis .{0,40}(vorleg|einreich)\w*)\b`),
		regexp.MustCompile(`\b(credit|financ\w*|drugs?|alcohol|medical|health|clearance|federal|obtain|convicted|have you (ever )?(been|had)|fingerprint\w*|polygraph)\b`), agreed},
	{"clearance",
		regexp.MustCompile(`\b(clearances?|clearence|sicherheitsueberpruefung|sicherheitsfreigabe)\b`),
		regexp.MustCompile(`\b(customs?|willing|bereit|sales|or are eligible|or eligible|able to obtain|eligibility requirements|if you|do you meet)\b`), noClearance},
	{"military",
		regexp.MustCompile(`\b(military (obligations?|service|duty)|wehrdienst|wehrpflicht|national service)\b`),
		regexp.MustCompile(`\b(veteran\w*|branch|rank|disab\w*)\b`), served},
	{"contract",
		regexp.MustCompile(`\b((kind|type) of (employment|contract|engagement)|(employment|contract|engagement) type|anstellungsart|beschaeftigungsart|vertragsart|art der (anstellung|beschaeftigung)|(contract|freelance|permanent|perm) or (contract|freelance|perm|permanent)|preferencia de contratacao|tipo di contratto|(b2b|freelance|contractor|contract) .{0,40}(contract|basis|agreement|arrangement)|freiberuflich\w*|auf freelance basis|festanstellung)\b`),
		regexp.MustCompile(`\b(experience|erfahrung|visa|sponsor\w*|current\w*|aktuell\w*|derzeit\w*|years?|clients?|negotiat\w*|when|notice|salary|rate|authori[sz]\w*|invoice|award)\b`), contracted},
	{"working_time",
		regexp.MustCompile(`\b(full time|part time|vollzeit\w*|teilzeit\w*|40 ?h(ours?)?|wochenstunden|(stunden|hours) (pro|per|a|each) (woche|week)|weekly availability|uur per week|arbeitspensum|beschaeftigungsgrad|stellenprozent\w*|^availability$|^verfuegbarkeit$|working time model|arbeitszeitmodell)\b`),
		regexp.MustCompile(`\b(experience|erfahrung|authori[sz]\w*|visa|sponsor\w*|permit|erlaubnis|worked|employed|employee|internship|praktikum|coursework|student|semester|us|u s|business hours|time ?zone|kundentermine|vor ort|on ?site|office|remote|hourly|salary|gehalt\w*|lohn\w*|freelance\w*|core hours|years?|overtime|weekends?|shifts?)\b`), hours},
}

// stated reports a question about a matter the user can settle with a statement.
func stated(text string) bool {
	return slices.ContainsFunc(matters, func(m matter) bool { return m.rx.MatchString(text) && !m.not.MatchString(text) })
}

// standing answers from what the user stated once.
func standing(p *person, r *reading) (*Answer, bool) {
	text := r.label
	if len(strings.Fields(text)) <= 6 { // "Interview Recording Consent": the hint says what is asked
		text = strings.TrimSpace(text + " " + r.hint)
	}
	for _, m := range matters {
		said := p.fact("statement." + m.key)
		if said == "" || !m.rx.MatchString(text) || m.not.MatchString(r.label) || r.q.Input == "date" || salaryRx.MatchString(r.label) {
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

func noClearance(_ *person, r *reading, _ string) (string, bool) {
	switch {
	case r.q.Choice() && r.simplePolar():
		return r.yesNo(false, true)
	case r.q.Choice():
		// "Never held one, but I would be eligible" says more than the user did.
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
	permanentRx = regexp.MustCompile(`\b(permanent|perm|employee|employment contract|payroll|festanstellung|festangestellt|unbefristet\w*|angestellt\w*|clt|indeterminato)\b`)
	freelanceRx = regexp.MustCompile(`\b(freelanc\w*|contract|contractor|contracting|b2b|self employed|selbststaendig\w*|freiberufl\w*|pj|prestador)\b`)
	eitherRx    = regexp.MustCompile(`\b(both|either|beides?|egal|indiferente|no preference|keine praeferenz|open to both)\b`)
	otherWorkRx = regexp.MustCompile(`\b(minijob\w*|nebenjob\w*|werkstud\w*|working student|intern|internship|praktik\w*|temporary|befristet\w*|apprentice\w*|ausbildung)\b`)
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
	return r.only(func(_ int, o string) bool {
		perm, free := kind(o)
		return perm && permanent || free && freelance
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
		return "40", said == "full_time"
	case !r.q.Choice():
		return "", false
	}
	if has(r.label, `\b(arbeitspensum|beschaeftigungsgrad|stellenprozent\w*|workload)\b`) {
		return r.only(func(_ int, o string) bool { return said == "full_time" && has(o, `^100$`) })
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
