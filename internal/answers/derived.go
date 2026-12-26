package answers

import (
	"context"
	"regexp"
	"slices"
	"strings"
	"time"
)

// Derived answers questions whose value follows from the profile and the job by fixed rules: a catalog of what forms
// ask in English and German. It answers only when the facts settle the question and, for a choice, exactly one option
// says the same; everything else stays open, because a wrong answer costs more than a question.
type Derived struct {
	Now func() time.Time // nil: time.Now
}

// rule answers one kind of question. It returns claimed when the question is of its kind, even without an answer, so
// that no looser rule after it guesses.
type rule func(p *person, r *reading) (a *Answer, claimed bool)

// rules in the order they are asked: the narrow ones first.
var rules []rule

func init() { // conditional asks the rules again
	rules = []rule{demographics, exportControl, conditional, plain, toolUse, expertise, ties, aboutOthers, demanded, standing, citizenship, identity, referral, untouched, employedHere, heardFrom, history, situation, workRights, salary, startAndNotice, spokenLanguage,
		education, region, relocationAndOffice, travel, livingPlace, offeredLocation, currentJob, birthAndNationality, licenseAndRemote, ownWords, experience}
}

// Solve implements Solver.
func (d Derived) Solve(_ context.Context, k Knowledge, qs []Question) ([]*Answer, error) {
	now := time.Now()
	if d.Now != nil {
		now = d.Now()
	}
	p := newPerson(k, now)
	p.page = qs
	out := make([]*Answer, len(qs))
	var prev Question // the one before, with its answer
	var before *Answer
	for i, q := range qs {
		var a *Answer
		if before != nil {
			a = p.followUp(q, prev, before)
		}
		if a == nil {
			a = p.derive(q)
		}
		out[i], prev, before = a, q, a
	}
	return out, nil
}

// hangsRx cuts "If no," off a question that hangs on the one before it.
var hangsRx = regexp.MustCompile(`(?i)^\W*(if|falls|wenn)\s+["“']?(yes|no|so|not|ja|nein)["”']?\s*[,:]?\s*(.+)$`)

// ifAnyRx hangs on a list where "none" may have been picked.
var ifAnyRx = regexp.MustCompile(`(?i)^\W*if you (checked|selected|ticked|chose) (any|either|an? (response|answer|option|box))\b`)

// followUp answers a question that hangs on the answer right before it. Between the two the form may have had others
// that are answered already, so both must be about the same thing.
func (p *person) followUp(q, before Question, a *Answer) *Answer {
	said := stance(words(a.Value))
	if none := noneOfRx.MatchString(words(a.Value)); (said < 0 || none) && has(words(q.Hint), `\bif you answered (n a or )?no\b.{0,60}\b(choose|select|type|enter) n a\b`) || none && ifAnyRx.MatchString(q.Label) {
		again := read(q, p.k.Job.Language)
		if v, ok := again.only(func(_ int, o string) bool { return noneOfRx.MatchString(o) }); ok {
			out, _ := derived(v, true, Reasons(a.Basis)...)
			return out
		}
		out, _ := again.notApplicable(Reasons(a.Basis)...)
		return out
	}
	m := hangsRx.FindStringSubmatch(q.Label)
	if m == nil || said == 0 || !sameMatter(before.Label, m[3]) {
		return nil
	}
	negative := has(words(m[2]), `^(no|not|nein)$`)
	if negative != (said < 0) {
		out, _ := read(q, p.k.Job.Language).notApplicable(Reasons(a.Basis)...)
		return out
	}
	q.Label = m[3]
	if ss := sentences(q.Label); len(ss) > 1 && has(words(ss[len(ss)-1]), `^if (yes|no)\b.*\bn a\b`) {
		q.Label = strings.Join(ss[:len(ss)-1], " ") // "If yes, select N/A"
	}
	return p.derive(q)
}

// sameMatter reports two texts that share at least two words of substance.
func sameMatter(a, b string) bool {
	const stem = 6
	stems := map[string]bool{}
	for w := range strings.FieldsSeq(words(a)) {
		if len(w) >= stem {
			stems[w[:stem]] = true
		}
	}
	n := 0
	for w := range strings.FieldsSeq(words(b)) {
		if len(w) >= stem && stems[w[:stem]] {
			delete(stems, w[:stem])
			n++
		}
	}
	return n >= 2
}

func (p *person) derive(q Question) *Answer {
	if q.Input == "file" || q.Input == "password" || strings.TrimSpace(q.Label) == "" {
		return nil
	}
	en, lang, foreign := translated(q, p.k.Job.Company)
	written := read(q, p.k.Job.Language)
	if foreign {
		q = en
	}
	r := read(q, p.k.Job.Language)
	a := p.asWritten(q)
	if a != nil && (!p.stands(r, a) || foreign && written.asksMore(a.Value)) {
		a = nil
	}
	if c, ok := reworded(q); ok && a == nil && !foreign {
		if a = p.asWritten(c); a != nil && !p.stands(r, a) {
			return nil
		}
	}
	if a != nil && foreign && !q.Choice() {
		a.Value = inTongue(a.Value, lang)
	}
	return a
}

// asWritten answers a question in English or German.
func (p *person) asWritten(q Question) *Answer {
	if ask, ok := beforeDetails(q.Label); ok { // "Were you referred? If yes, by whom?"
		c := q
		c.Label = ask
		if a := p.asWritten(c); a != nil && (q.Choice() || stance(words(a.Value)) < 0) {
			return a
		}
	}
	r := read(q, p.k.Job.Language)
	if r.asks > 1 {
		return p.severalAsks(q, r)
	}
	if one, other, ok := pair(q); ok { // "Desired pay and notice period"
		a, b := p.one(read(one, p.k.Job.Language)), p.one(read(other, p.k.Job.Language))
		if a == nil || b == nil {
			return nil
		}
		return &Answer{Value: strings.TrimSuffix(a.Value, ".") + ". " + b.Value, Method: MethodDerived, Basis: Basis(append(Reasons(a.Basis), Reasons(b.Basis)...)...)}
	}
	a := p.one(r)
	confirms := func(s string) bool { return has(words(s), `^please confirm (that )?you are aware\b`) }
	if hs := sentences(q.Hint); a == nil && r.asks == 0 && len(strings.Fields(r.label)) <= 4 && (strings.Count(q.Hint, "?") == 1 || len(hs) > 0 && confirms(hs[0])) && !untouchable(r) {
		// "Visa", and the question itself stands below.
		for i, s := range hs {
			if i > 0 && strings.Contains(s, "?") && has(words(hs[0]), `^(tell|describe|share|give|walk|explain|please|think)\b`) {
				break // the question is only a part of what they want to read
			}
			if strings.Contains(s, "?") || confirms(s) {
				c := q
				c.Label, c.Hint = s, q.Label
				return p.one(read(c, p.k.Job.Language))
			}
		}
	}
	return a
}

func (p *person) one(r *reading) *Answer {
	for _, f := range rules {
		if a, claimed := f(p, r); claimed {
			return a
		}
	}
	return nil
}

// severalAsks handles a label with more than one question. A text field gets every answer or none. A choice is
// answered as a whole: by a rule that knows the options, or when all parts of an "and" agree.
func (p *person) severalAsks(q Question, r *reading) *Answer {
	if r.free() {
		moot := *r // "If you were referred, by whom? (Name?)": all of it hangs on the condition
		moot.ask, moot.raw = r.label, q.Label
		if a, _ := conditional(p, &moot); a != nil {
			return a
		}
	}
	var parts []Question
	for _, s := range sentences(q.Label) {
		if strings.Contains(s, "?") {
			c := q
			c.Label = s
			parts = append(parts, c)
		}
	}
	if r.free() {
		if heardRx.MatchString(r.label) {
			whole := *r
			whole.ask, whole.raw = r.label, q.Label
			a, _ := heardFrom(p, &whole)
			return a
		}
		whole := *r
		whole.ask, whole.raw = r.label, q.Label
		for _, f := range []rule{toolUse, ownWords} {
			if a, _ := f(p, &whole); a != nil {
				return a
			}
		}
		var vs, bs []string
		for i, c := range parts {
			if i > 0 && len(vs) > 0 && settledBy(words(c.Label), vs[len(vs)-1]) {
				continue // "Are you bound by an agreement? If so, how long?" after a no
			}
			part := read(c, p.k.Job.Language)
			a := p.one(part)
			if a == nil && len(vs) > 0 && (didRx.MatchString(part.ask) || has(part.ask, `^(what|which|how|and|have) .*\byou\b`) && strings.Contains(bs[0], ":") && !moreRx.MatchString(part.ask)) && !p.inquire(c.Label).known() {
				continue // "Are you familiar with the practices?" and "What have you built?" ask for more of the same
			}
			if a == nil {
				// "What is your notice period? When can you start?" is one matter for the rule that knows both.
				whole := *r
				whole.ask, whole.raw = r.label, q.Label
				if a, _ := startAndNotice(p, &whole); a != nil {
					return a
				}
				return nil
			}
			if len(vs) == 0 || vs[len(vs)-1] != a.Value {
				vs, bs = append(vs, a.Value), append(bs, Reasons(a.Basis)...)
			}
		}
		return &Answer{Value: strings.ReplaceAll(strings.Join(vs, ". "), "..", "."), Method: MethodDerived, Basis: Basis(bs...)}
	}
	whole := *r
	whole.ask, whole.raw = r.label, q.Label
	if a, claimed := relocationAndOffice(p, &whole); claimed && a != nil {
		return a
	}
	// The parts of an "and", or the same question in two languages.
	if len(parts) == 2 {
		first, second := read(parts[0], p.k.Job.Language), read(parts[1], p.k.Job.Language)
		if !has(parts[1].Label, `(?i)^(and|und)\b`) && first.de == second.de {
			return nil
		}
		a, b := p.one(first), p.one(second)
		if a != nil && b != nil && a.Value == b.Value {
			a.Basis = Basis(append(Reasons(a.Basis), Reasons(b.Basis)...)...)
			return a
		}
	}
	return nil
}

var (
	ifYesRx = regexp.MustCompile(`^(if (so|yes|you (do|are|have))|when so|falls (ja|doch)|wenn ja|please (specify|name|list))\b`)
	ifNoRx  = regexp.MustCompile(`^(if (no|not|you (do not|don t|are not|have not))|falls (nein|nicht)|wenn nein)\b`)
)

// settledBy reports a question that falls away with the answer to the one before it.
func settledBy(ask, before string) bool {
	return ifYesRx.MatchString(ask) && stance(words(before)) < 0 || ifNoRx.MatchString(ask) && stance(words(before)) > 0
}

// derived builds an answer with its basis; an empty value is none.
func derived(value string, ok bool, basis ...string) (*Answer, bool) {
	if !ok || strings.TrimSpace(value) == "" {
		return nil, true
	}
	return &Answer{Value: value, Method: MethodDerived, Basis: Basis(basis...)}, true
}

var (
	// sensitiveRx are matters no rule answers: legal statements, health, family, checks, numbers of documents.
	sensitiveRx = regexp.MustCompile(`\b(clearance|clearence|sicherheitsueberpruefung|export (control|rule|administration)|deemed export|sanction\w*|embargo\w*|(u s|us) person|foreign person|itar|criminal|convict\w*|felony|vorstraf\w*|fuehrungszeugnis|` +
		`background (check|investigation|screening)|drug|disabilit\w*|disabled|\w*behinder\w*|(reasonable )?accommodations?|adjustments|impairment|health|medical|krankheit\w*|pregnan\w*|schwanger\w*|religio\w*|konfession|` +
		`military|armed forces|wehrdienst|marital|familienstand|children|kinder|married|relatives?|family members?|domestic partner|verwandt\w*|non compet\w*|non solicit\w*|restrictive covenant|wettbewerbsverbot|restrict\w* (my|your)|post employment|` +
		`government official|public administration|passport number|social security|ssn|national insurance|steuer (id|nummer|identifikationsnummer)|steuernummer|tax id|iban|conflicts? of interest|politic\w*|dismissed|warnings|side business\w*|nebenbeschaeftigung|nebentaetigkeit)\b`)
	// followUpRx are questions that hang on an earlier answer nobody here has seen.
	followUpRx = regexp.MustCompile(`^(if (yes|no|not|so|other|you (selected|checked|answered|chose|currently hold|previously|are based in the u|do|did|were|have|already|are applying|are based outside)|any|located|applicable)|falls (ja|nein|du|sie|zutreffend)|wenn (ja|nein)|in case you|sofern)\b|previous (question|response|answer)|you (selected|checked) |s you selected|your selected`)
	// ownOnlyRx: the question is about somebody else.
	somebodyRx = regexp.MustCompile(`\b(emergency contact|notfallkontakt|references?|referees?|referrer|who referred|person (that|who) referred|employee who|name of (the |your )?(manager|supervisor|recruiter|person|employee|referr\w*|contact)|von wem|vorgesetzte\w*|line manager|spouse|parents?|guardian|erziehungsberechtigte\w*|ansprechpartner\w*|contact person)\b`)
)

// healthWorkRx are industries, not anybody's health.
var healthWorkRx = regexp.MustCompile(`\b(digital )?(health ?(care|tech)|medical (devices?|technology|software)|health (tech|sector|industry|insurance compan\w+))\b`)

func sensitive(label string) bool {
	return sensitiveRx.MatchString(healthWorkRx.ReplaceAllString(label, " "))
}

// untouchable reports a label that is about something no rule may answer.
func untouchable(r *reading) bool {
	return sensitive(r.label) || somebodyRx.MatchString(r.label) || demographicRx.MatchString(r.label) || followUpRx.MatchString(r.label)
}

const otherPeople = `(partner|spouse|wife|husband|famil(y|ies)|child(ren)?|kids|parents|landlord|team|clients?|customers?|boss|manager|colleagues?|friends?|users?|partner\w*|ehe\w+|familie|kinder|eltern|vermieter|chef\w*|kund\w+|kolleg\w+)`

var (
	// othersRx: the subject of the question is somebody else, or something of theirs.
	othersRx = regexp.MustCompile(`^\w+ (dein|ihr|euer)\w* (\w+ )?` + otherPeople + `\b|\b(do|does|did|is|are|was|were|has|have|will|would|can|could) (your|the|our|dein\w*|ihr\w*) (\w+ )?` + otherPeople + `\b|\bof (your|the) (\w+ )?` + otherPeople + `\b|\b(your|our|dein\w*|ihr\w*) (current |own |aktuell\w* )?` + otherPeople + ` s \w+\b|\b(relocate|move|bring) (with )?your ` + otherPeople + `\b`)
	// againstRx turns a question round: a yes says that it does not suit them.
	againstRx = regexp.MustCompile(`\b(do|would|will|is|are|does|have|hast|ist|waere\w*|spricht) .{0,80}\b(mind|object(ions?)?( to)?|a problem|problems? (with|for)|an issue|issues? with|too (much|many|far|long)|against|oppose\w*|refuse|decline|unable to|any reason|gegen|dagegen|problem|stoer\w*)\b`)
	// lookingBackRx: what somebody likes, or has lived through.
	lookingBackRx = regexp.MustCompile(`^(did|had|were) you\b.*\b(visa|permit|sponsor\w*|relocat\w*|move|office|commut\w*|part time|full time|notice|salary|travel\w*|recorded|clearance)\b|^have you (ever |already |previously |once )?(needed|relocated|moved|worked (part|full) time|negotiated|failed|breached|violated|recorded|handed|refused|lost|received|started)\b|^hast du .*\b(frueher|schon einmal|jemals)\b.*\b(teilzeit|vollzeit|umgezogen|buero)\b|^(do you know|are you aware|weisst du) (the|what|how|why|that|if|whether|was|wie|dass|ob)\b|\b(would|do|could|should) you (not|never)\b|\bwhich .{0,30}\bnot\b|\bheard (good|bad|great|interesting|anything|much) |\bin your opinion\b|\b(wish|want|like|plan|hope) to (become|settle|stay|be seen)\b|\b(favou?rite|like to (visit|see|travel to)|ever been (refused|denied|rejected|revoked|cancell?ed)|(been|was|were) (refused|denied|rejected|revoked))\b|^(do you have|have you)\b.*\b(experience|familiar|implement\w*|managed|handled)\b.*\b(sponsor\w*|visa|permits?|recording|background checks?|relocat\w*)\b`)
)

// aboutOthers leaves open what is asked about somebody else, except whether they work for the employer.
func aboutOthers(_ *person, r *reading) (*Answer, bool) {
	if lookingBackRx.MatchString(r.ask) || againstRx.MatchString(r.ask) {
		return nil, true
	}
	return nil, othersRx.MatchString(r.ask) && !has(r.ask, `\b`+kinWords+`\b.*\b`+staffWords+`\b`) && !workplacesRx.MatchString(r.ask)
}

// workplacesRx: "our client's site" and "your current company" are places and employers, not people.
var workplacesRx = regexp.MustCompile(`\b(office|location|hq|headquarters)\b`)

// untouched claims what no rule may answer.
func untouched(_ *person, r *reading) (*Answer, bool) {
	if sensitive(r.label) || somebodyRx.MatchString(r.label) {
		return nil, true
	}
	return nil, followUpRx.MatchString(r.label) && !relocateRx.MatchString(r.label)
}

var (
	demographicRx = regexp.MustCompile(`\b(gender|geschlecht|sex|race|racial|ethnic\w*|hispanic|latin[oax]*|veteran\w*|disabilit\w*|disabled|sexual orientation|transgender|lgbt\w*|neurodivers\w*|pronouns?|pronomen|first generation|communities do you belong|current age|age (group|range)|how old|religio\w*|social class|socio\w*)\b|\w*behinder\w*`)
	declineRx     = regexp.MustCompile(`^(i |ich )?(do not|don t|prefer not|prefer to not|rather not|choose not|decline|wish not|keine angabe|ohne angabe|unbestimmt|undefined|not specified|no answer|not to (say|disclose|answer)|moechte .*(nicht|keine)|will not disclose)\b`)
)

var (
	isMaleRx   = regexp.MustCompile(`^(male|man|maennlich|mann|er ihm\b.*|he him\b.*)$`)
	isFemaleRx = regexp.MustCompile(`^(female|woman|weiblich|frau|sie ihr\b.*|she her\b.*)$`)
)

// demographics declines where the form lets the applicant decline; it never states anything about the person.
func demographics(p *person, r *reading) (*Answer, bool) {
	gendered := slices.ContainsFunc(r.opts, isMaleRx.MatchString) && slices.ContainsFunc(r.opts, isFemaleRx.MatchString)
	if !demographicRx.MatchString(r.label) && !gendered { // "Which describes you?"
		return nil, false
	}
	if !r.q.Required || !r.q.Choice() || p.fact("preferences.diversity") == "answer" {
		return nil, true
	}
	v, ok := r.only(func(_ int, o string) bool { return declineRx.MatchString(o) })
	return derived(v, ok, "decline")
}
