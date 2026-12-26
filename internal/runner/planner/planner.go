// Package planner decides the value of every form field from the run's knowledge: profile facts, the answer
// bank, rendered text blocks and documents. It never guesses: a required field it cannot answer becomes a
// question for the user, an optional one stays empty.
package planner

import (
	"cmp"
	"context"
	"fmt"
	"regexp"
	"slices"
	"strings"
	"unicode/utf8"

	"github.com/1xxn/getafjob/internal/answers"
	"github.com/1xxn/getafjob/internal/platform/places"
	"github.com/1xxn/getafjob/internal/runner/browser"
	"github.com/1xxn/getafjob/internal/runner/engine"
	"github.com/1xxn/getafjob/internal/runner/executor"
)

// Knowledge is what the gateway hands to a run: only what filling this application needs.
type Knowledge struct {
	// Profile holds facts by key (personal.first_name, work.notice_period, preferences.diversity ...). Yes/no
	// facts are "true" or "false".
	Profile   map[string]string
	Answers   []Answer
	Texts     []Text     // text blocks with the placeholders already filled for this job
	Documents []Document // files in the run's document directory
	CV        string     // ID of the CV chosen for this job
	Code      string     // one-time code the user just typed; good for the next submit only
	Language  string     // en or de: the form's language
	Origins   []string   // origins the values may go to

	WorkExperiences []WorkExperience
	Educations      []EducationStation
}

// Answer is an answer bank entry, or a value found or typed during the run.
type Answer struct {
	ID, Question, Answer string
	// Source is the provenance of the value; empty: the bank entry ID, or input the user typed without keeping it.
	Source string
	// Kind and Section limit a value found for one field to that field; empty: every field with the question.
	Kind, Section string
}

func (a Answer) fits(f browser.Field) bool {
	return SameQuestion(a.Question, cmp.Or(f.Label, f.Name)) && (a.Kind == "" || a.Kind == f.Kind) &&
		(a.Section == "" || executor.Normalize(a.Section) == executor.Normalize(f.Section))
}

func (a Answer) source() string {
	switch {
	case a.Source != "":
		return a.Source
	case a.ID != "":
		return "answer#" + a.ID
	}
	return "input"
}

// Text is a rendered text block.
type Text struct {
	ID, Name, Language, Body string
}

// Document is a file of the user for this run.
type Document struct {
	ID, File, Kind, Language string // Kind: cv, cover_letter, certificate
	Source                   string // provenance; empty: the document ID
}

// Planner is the deterministic planner.
type Planner struct {
	K Knowledge
	// abroad: the page itself points to a country the user does not live in.
	abroad bool
	// named is the country the permit questions of the page are about, when they name just one.
	named *places.Area
}

var (
	_ engine.Planner = (*Planner)(nil)
	_ engine.Learner = (*Planner)(nil)
)

// Learn takes a value the server found for a question of this page; it wins over the rules.
func (p *Planner) Learn(q engine.Question, r engine.Resolution) {
	p.K.Answers = append([]Answer{{Question: q.Label, Answer: r.Answer, Source: "resolved#" + r.ID, Kind: q.Input,
		Section: q.Section}}, p.K.Answers...)
}

// Plan returns values for the fields it can answer and questions for required fields it cannot.
func (p *Planner) Plan(ctx context.Context, st *browser.State) (executor.Plan, []engine.Question, error) {
	plan := executor.Plan{Origins: p.K.Origins}
	var qs []engine.Question

	stationValues, handled, settled := p.planStations(st)
	fields := st.Fields()
	pg := readPage(fields)
	p.abroad, p.named = p.pointsAbroad(fields), permitCountry(fields)
	code := p.K.Code
	var before asked
	for i, f := range fields {
		v, ok := executor.Value{}, false
		switch {
		case f.Kind == "password" || (f.Kind == "file" && strings.Contains(executor.Normalize(f.Label), "autofill")):
			continue
		case engine.IsSecurityCode(f):
			if strings.TrimSpace(f.Value) != "" {
				continue
			}
			var part string
			if part, code = codePart(fields, i, code); part == "" {
				if i == 0 || !engine.IsSecurityCode(fields[i-1]) || f.MaxLength != 1 { // one question for a row of boxes
					qs = append(qs, engine.OpenQuestion(f))
				}
				continue
			}
			v, ok = executor.Value{Text: part, Source: "input"}, true
		case handled[f.ID]:
			v, ok = stationValues[f.ID], stationValues[f.ID].Source != ""
		default:
			v, ok = p.answer(f, pg)
		}
		if ok {
			v, ok = choose(f, v)
		}
		if hangs := hangsRx.MatchString(executor.Normalize(cleanLabel(f.Label))); !ok && f.Required && hangs {
			if v, ok = before.moot(f, p.K.Language); !ok {
				v, ok = p.unlocked(f, before, pg)
			}
		} else if !hangs {
			before = askedOf(f, v, ok)
		}
		if ok {
			v.FieldID, v.Label = f.ID, f.Label
			plan.Values = append(plan.Values, v)
			continue
		}
		if f.Required && !settled[f.ID] {
			qs = append(qs, engine.OpenQuestion(f))
		}
	}
	return plan, qs, nil
}

// codePart takes what field i needs from a one-time code: all of it, or one character for each box of a row.
func codePart(fields []browser.Field, i int, code string) (part, rest string) {
	if code == "" {
		return "", ""
	}
	if fields[i].MaxLength != 1 {
		return code, code
	}
	return code[:1], code[1:]
}

// choose checks a value against the options of its field, as far as the page shows them: the value or one of its other
// forms has to mean one of them.
func choose(f browser.Field, v executor.Value) (executor.Value, bool) {
	if len(v.Files) > 0 || len(f.Options) == 0 || f.Kind == "checkbox" { // the text of a single box is no choice
		return v, true
	}
	labels := optionLabels(f)
	if slices.Contains(labels, "AK") && slices.Contains(labels, "DE") && strings.HasPrefix(v.Source, "profile.personal.") {
		return v, false // Delaware, not Germany
	}
	if f.Kind == "checkbox_group" && len(v.Options) > 0 { // a stored answer names all choices
		for _, o := range v.Options {
			if _, ok := executor.Match(o, labels); !ok {
				return v, false
			}
		}
		return v, true
	}
	if i, form, ok := executor.MatchValue(v, labels); ok {
		if signRx.MatchString(labels[i]) && !signRx.MatchString(form) && executor.Normalize(labels[i]) == executor.Normalize(form) {
			return v, false // "3 months" is not "> 3 months"; the server reads ranges
		}
		v.Text, v.Alt = form, nil
		if f.Kind == "checkbox_group" {
			v.Options = []string{labels[i]}
		}
		return v, true
	}
	return v, false
}

var signRx = regexp.MustCompile(`^\s*[<>≤≥]`)

func optionLabels(f browser.Field) []string {
	labels := make([]string, 0, len(f.Options))
	for _, o := range f.Options {
		labels = append(labels, o.Label)
	}
	return labels
}

// answer finds the value of one field: the answer bank for the same question first, then the rules.
func (p *Planner) answer(f browser.Field, pg page) (executor.Value, bool) {
	for _, a := range p.K.Answers {
		if !a.fits(f) {
			continue
		}
		v := executor.Value{Text: a.Answer, Options: split(f, a.Answer), Source: a.source()}
		if f.Kind == "checkbox" || f.Kind == "aria_checkbox" || f.Kind == "aria_radio" {
			i, ok := executor.Match(a.Answer, []string{"Yes", "No"})
			if !ok {
				return executor.Value{}, false
			}
			v.Text = yesNo(f, i == 0)
		}
		return v, true
	}
	q := readQuestion(f)
	if q.elsewhere() && f.Kind != "file" {
		return executor.Value{}, false
	}
	if v, ok, asked := p.permit(f, q); asked {
		return v, ok
	}
	if v, ok, asked := p.relocation(f, q); asked {
		return v, ok
	}
	if v, ok := p.residence(f, q); ok {
		return v, true
	}
	r, ok := ruleFor(f, q)
	if !ok {
		return executor.Value{}, false
	}
	switch r.kind {
	case "file":
		return p.file(r.key, f)
	case "text":
		return p.text(r.key, f)
	case "optin":
		fact, ok := p.K.Profile[r.key]
		if !ok || (fact != "true" && fact != "false") || f.Required && fact == "false" {
			return executor.Value{}, false // a required box cannot be left out: the user decides
		}
		return executor.Value{Text: yesNo(f, fact == "true"), Source: "profile." + r.key}, true
	case "diversity":
		if p.K.Profile[r.key] != "decline" {
			return executor.Value{}, false // answering diversity questions needs the user's own answers
		}
		return executor.Value{Text: "Prefer not to say", Source: "profile." + r.key}, true
	}
	if q.others && !clearAloneRx.MatchString(r.key) {
		return executor.Value{}, false // the fact would answer only half of it
	}
	var v executor.Value
	if r.value != nil {
		v, ok = r.value(p, f, q, pg)
	} else {
		text, _ := p.fact(r.key)
		v, ok = p.from(r.key, text)
	}
	asked := answers.Question{Label: q.cleaned, Hint: f.Hint, Input: f.Kind, Options: optionLabels(f)}
	return v, ok && !answers.Half(asked, v.Text, r.key) && !answers.Turned(asked, v.Text, r.key)
}

// clearAloneRx are facts that answer a second question on the same subject too.
var clearAloneRx = regexp.MustCompile(`^(personal\.(linkedin|github|website|email|phone|pronouns)|work\.heard_from)$`)

// Files by what the field is for.
var (
	cvAndLetterRx = regexp.MustCompile(`resume|\bcv\b|lebenslauf|curriculum`)
	// proofRx names one certain document; another certificate would be the wrong one.
	proofRx = regexp.MustCompile(`(education|academic|highest|hoechst)|transcript|schulzeugnis|language certificate|sprachzertifikat|sprachzeugnis|university certificate|training|course|weiterbildung|fortbildung|schulung|arbeitszeugnis|reference letter|(employment|work|job) (reference|letter|certificate)|diplom|urkunde|abschluss|bachelor|master|abitur|high school|recommendation`)
)

// proofs are kinds of certificates by the words of a field and of a file name: a "Masterzeugnis" is what a field for a
// diploma asks for, an "Arbeitszeugnis" is not.
var proofs = []struct{ field, name *regexp.Regexp }{
	{regexp.MustCompile(`transcripts? (and|or) (\w+ )?certificates`), regexp.MustCompile(`diplom|urkunde|abschluss|bachelor|master|degree|transcript`)},
	{regexp.MustCompile(`(education\w*|academic|highest|hoechst\w*) .{0,30}(certificat|zeugnis|degree|abschluss)`), regexp.MustCompile(`diplom|urkunde|abschluss|bachelor|master|degree`)},
	{regexp.MustCompile(`language certificate|sprachzertifikat|sprachzeugnis`), regexp.MustCompile(`sprach|language|ielts|toefl|telc|goethe|toeic`)},
	{regexp.MustCompile(`abitur|high school|schulzeugnis`), regexp.MustCompile(`abitur|high school|schulzeugnis|reifezeugnis`)},
	{regexp.MustCompile(`training|course|weiterbildung|fortbildung|schulung`), regexp.MustCompile(`training|course|kurs|weiterbildung|fortbildung|schulung|teilnahme`)},
	{regexp.MustCompile(`arbeitszeugnis|(employment|work|job) (letter|certificate)|reference|recommendation|empfehlung`), regexp.MustCompile(`arbeitszeugnis|zwischenzeugnis|reference|referenz|recommendation|empfehlung`)},
	{regexp.MustCompile(`diplom|urkunde|abschluss|bachelor|master|degree|university certificate`), regexp.MustCompile(`diplom|urkunde|abschluss|bachelor|master|degree`)},
	{regexp.MustCompile(`transcript`), regexp.MustCompile(`transcript|notenspiegel|leistungsnachweis`)},
}

func (p *Planner) file(kind string, f browser.Field) (executor.Value, bool) {
	label := executor.Normalize(f.Label)
	if kind == "cover_letter" && cvAndLetterRx.MatchString(label) && !f.Multiple { // "CV and cover letter" in one field
		kind = "cv"
	}
	var docs []Document
	for _, d := range p.K.Documents {
		switch {
		case kind == "cv" && d.ID == p.K.CV,
			kind == "cover_letter" && d.Kind == "cover_letter" && (d.Language == "" || d.Language == p.letterLanguage(f)) && (d.Source == "" || f.Required),
			(kind == "certificates" || kind == "other") && d.Kind == "certificate":
			docs = append(docs, d)
		}
	}
	if kind == "certificates" && !f.Multiple && proofRx.MatchString(label) && len(docs) > 0 {
		docs = slices.DeleteFunc(docs, func(d Document) bool {
			for _, k := range proofs { // the first kind the field names counts
				if k.field.MatchString(label) {
					return !k.name.MatchString(executor.Normalize(d.File))
				}
			}
			return true
		})
	}
	if len(docs) == 0 || kind == "cover_letter" && len(docs) > 1 && !f.Multiple || kind == "other" && !f.Multiple && len(docs) > 1 && !f.Required {
		return executor.Value{}, false
	}
	if !f.Multiple && kind != "cv" && kind != "cover_letter" {
		docs = docs[:1]
	}
	files := make([]string, len(docs))
	for i, d := range docs {
		files[i] = d.File
	}
	return executor.Value{Files: files, Source: cmp.Or(docs[0].Source, "document#"+docs[0].ID)}, true
}

func (p *Planner) text(kind string, f browser.Field) (executor.Value, bool) {
	if foreignLetterRx.MatchString(executor.Normalize(f.Label)) && !f.Required {
		return executor.Value{}, false // an English letter on such a form only where one has to be there
	}
	best := p.K.letter(p.letterLanguage(f))
	if kind != "cover_letter" || best == nil || f.MaxLength > 0 && utf8.RuneCountInString(best.Body) > f.MaxLength {
		return executor.Value{}, false
	}
	return executor.Value{Text: best.Body, Source: "textblock#" + best.ID}, true
}

// LetterText returns the cover letter text for which there is no file in the language of the form, so that one can be made
// for forms that take only a file. The planner uses such a file (with the source LetterSource) for required fields only.
func (k *Knowledge) LetterText() (Text, bool) {
	for _, d := range k.Documents {
		if d.Kind == "cover_letter" && (d.Language == "" || d.Language == k.Language) {
			return Text{}, false
		}
	}
	t := k.letter(k.Language)
	if t == nil || strings.TrimSpace(t.Body) == "" {
		return Text{}, false
	}
	return *t, true
}

// LetterSource is the provenance of a file made from a text block.
func LetterSource(t Text) string { return "textblock#" + t.ID }

// letterLanguage is the language for a letter: English for a form that asks for it in neither English nor German.
func (p *Planner) letterLanguage(f browser.Field) string {
	if foreignLetterRx.MatchString(executor.Normalize(f.Label)) {
		return "en"
	}
	return p.K.Language
}

var foreignLetterRx = regexp.MustCompile(letterWords)

// letter returns the text block with the cover letter in a language.
func (k *Knowledge) letter(language string) *Text {
	var best *Text
	for i, t := range k.Texts {
		name := executor.Normalize(t.Name)
		if (strings.Contains(name, "cover letter") || strings.Contains(name, "anschreiben") || strings.Contains(name, "motivation")) &&
			(t.Language == "" || t.Language == language) {
			if best == nil || (best.Language == "" && t.Language != "") {
				best = &k.Texts[i]
			}
		}
	}
	return best
}

// yesNo writes a yes/no fact the way the field takes it.
func yesNo(f browser.Field, yes bool) string {
	if f.Kind == "checkbox" || f.Kind == "aria_checkbox" || f.Kind == "aria_radio" {
		if yes {
			return "true"
		}
		return "false"
	}
	if yes {
		return "Yes"
	}
	return "No"
}

// split turns a stored answer into choices for a checkbox group ("German; English").
func split(f browser.Field, answer string) []string {
	if f.Kind != "checkbox_group" {
		return nil
	}
	labels := optionLabels(f)
	if slices.ContainsFunc(labels, func(l string) bool { return executor.Normalize(l) == executor.Normalize(answer) }) {
		return []string{answer}
	}
	sep := ";" // option texts may contain commas
	if !strings.Contains(answer, sep) {
		sep = ","
	}
	var out []string
	for s := range strings.SplitSeq(answer, sep) {
		if s = strings.TrimSpace(s); s != "" {
			out = append(out, s)
		}
	}
	return out
}

// Precheck answers the questions an ATS publishes for a job before the run; the required ones it cannot answer
// are asked before the browser starts.
func (p *Planner) Precheck(ctx context.Context, fields []browser.Field) []engine.Question {
	fs := slices.Clone(fields)
	for i := range fs {
		fs[i].ID = fmt.Sprintf("0-pre%d", i)
	}
	_, qs, _ := p.Plan(ctx, &browser.State{Frames: []*browser.Frame{{Fields: fs}}})
	for i := range qs {
		qs[i].FieldID = "" // not on a page yet
	}
	return qs
}
