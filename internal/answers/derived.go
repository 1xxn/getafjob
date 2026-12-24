package answers

import (
	"context"
	"regexp"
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
	rules = []rule{demographics, conditional, standing, citizenship, untouched, identity, referral, employedHere, heardFrom, history, workRights, salary, startAndNotice, spokenLanguage,
		education, region, relocationAndOffice, travel, livingPlace, offeredLocation, currentJob, experience, birthAndNationality, licenseAndRemote}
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

// followUp answers a question that hangs on the answer right before it. Between the two the form may have had others
// that are answered already, so both must be about the same thing.
func (p *person) followUp(q, before Question, a *Answer) *Answer {
	m := hangsRx.FindStringSubmatch(q.Label)
	said := stance(words(a.Value))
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
	if ask, ok := beforeDetails(q.Label); ok { // "Were you referred? If yes, by whom?"
		c := q
		c.Label = ask
		if a := p.derive(c); a != nil && (q.Choice() || stance(words(a.Value)) < 0) {
			return a
		}
	}
	r := read(q, p.k.Job.Language)
	if r.asks > 1 {
		return p.severalAsks(q, r)
	}
	a := p.one(r)
	if a == nil && r.asks == 0 && len(strings.Fields(r.label)) <= 4 && strings.Count(q.Hint, "?") == 1 && !untouchable(r) {
		// "Visa", and the question itself stands below.
		for _, s := range sentences(q.Hint) {
			if strings.Contains(s, "?") {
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
		var vs, bs []string
		for i, c := range parts {
			if i > 0 && len(vs) > 0 && settledBy(words(c.Label), vs[len(vs)-1]) {
				continue // "Are you bound by an agreement? If so, how long?" after a no
			}
			a := p.one(read(c, p.k.Job.Language))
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
		return &Answer{Value: strings.Join(vs, ". "), Method: MethodDerived, Basis: Basis(bs...)}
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

// untouchable reports a label that is about something no rule may answer.
func untouchable(r *reading) bool {
	return sensitiveRx.MatchString(r.label) || somebodyRx.MatchString(r.label) || demographicRx.MatchString(r.label) || followUpRx.MatchString(r.label)
}

// untouched claims what no rule may answer.
func untouched(_ *person, r *reading) (*Answer, bool) {
	if sensitiveRx.MatchString(r.label) || somebodyRx.MatchString(r.label) {
		return nil, true
	}
	return nil, followUpRx.MatchString(r.label) && !relocateRx.MatchString(r.label)
}

var (
	demographicRx = regexp.MustCompile(`\b(gender|geschlecht|sex|race|racial|ethnic\w*|hispanic|latin[oax]*|veteran\w*|disabilit\w*|disabled|sexual orientation|transgender|lgbt\w*|neurodivers\w*|pronouns?|pronomen|first generation|communities do you belong|current age|age (group|range)|how old|religio\w*|social class|socio\w*)\b|\w*behinder\w*`)
	declineRx     = regexp.MustCompile(`^(i |ich )?(do not|don t|prefer not|prefer to not|rather not|choose not|decline|wish not|keine angabe|ohne angabe|unbestimmt|undefined|not specified|no answer|not to (say|disclose|answer)|moechte .*(nicht|keine)|will not disclose)\b`)
)

// demographics declines where the form lets the applicant decline; it never states anything about the person.
func demographics(p *person, r *reading) (*Answer, bool) {
	if !demographicRx.MatchString(r.label) {
		return nil, false
	}
	if !r.q.Required || !r.q.Choice() || p.fact("preferences.diversity") == "answer" {
		return nil, true
	}
	v, ok := r.only(func(_ int, o string) bool { return declineRx.MatchString(o) })
	return derived(v, ok, "decline")
}
