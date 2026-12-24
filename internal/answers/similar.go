package answers

import (
	"context"
	"regexp"
	"slices"
	"strings"
)

// Embedder turns a text into a unit vector (embed.Model).
type Embedder interface {
	Embed(text string) ([]float32, error)
}

// Similar takes the saved answer to a question that means the same in other words. Closeness of the whole sentence
// is not enough: "Do you know Java?" and "Do you know JavaScript?" are neighbors. What changes the answer has to be
// equal (technology, country, language, number, negation, time, which way round it is asked), and every other word
// needs a counterpart. Without a model only nearly the same words count.
type Similar struct {
	Model Embedder // nil: compare words
}

// Limits, set on the pairs of 2,400 real form questions.
var (
	minSentence float32 = 0.74 // cosine of the two questions
	minWord     float32 = 0.62 // cosine of a word and its counterpart
	minOverlap  float32 = 0.85 // shared words without a model
)

// Solve implements Solver.
func (s Similar) Solve(_ context.Context, k Knowledge, qs []Question) ([]*Answer, error) {
	out := make([]*Answer, len(qs))
	if len(k.Saved) == 0 {
		return out, nil
	}
	c := comparer{model: s.Model, words: map[string][]float32{}}
	type candidate struct {
		Saved
		sketch
	}
	var saved []candidate
	for _, x := range k.Saved {
		if sk, ok := c.sketch(x.Question, k.Job); ok {
			saved = append(saved, candidate{x, sk})
		}
	}
	for i, q := range qs {
		if ClassifyConsent(q) != ConsentNone || q.Input == "file" || q.Input == "password" {
			continue
		}
		sk, ok := c.sketch(q.Label, k.Job)
		if !ok {
			continue
		}
		r := read(q, k.Job.Language)
		best, found := float32(0), ""
		var from Saved
		for _, x := range saved {
			sim, ok := c.same(sk, x.sketch)
			if !ok {
				continue
			}
			v, ok := r.reuse(x.Answer, x.de)
			if !ok {
				continue
			}
			if found != "" && v != found {
				found = "" // two answers to what looks like one question: ask
				break
			}
			if sim > best {
				best, found, from = sim, v, x.Saved
			}
		}
		if found != "" {
			out[i] = &Answer{Value: found, Method: MethodBank, Basis: savedPrefix + from.Question}
		}
	}
	return out, nil
}

// reuse writes a saved answer for this question: as it is, or yes and no in its words. A sentence is not carried
// into a form of another language.
func (r *reading) reuse(answer string, de bool) (string, bool) {
	answer = strings.TrimSpace(answer)
	st, short := stance(words(answer)), len(strings.Fields(answer)) <= 2
	if st != 0 && short && !openOptRx.MatchString(words(answer)) {
		if r.q.Choice() {
			if v, ok := pick(r.q, answer); ok {
				return v, true
			}
		}
		return r.yesNo(st > 0, false)
	}
	if v, ok := pick(r.q, answer); !ok || r.q.Choice() || r.de == de || !strings.ContainsFunc(answer, isLetter) {
		return v, ok && v != ""
	}
	return "", false
}

func isLetter(r rune) bool { return r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r > 127 }

// sketch is a question reduced to what decides whether another one means the same.
type sketch struct {
	raw     string
	de      bool
	kind    string   // how it asks: many, when, where, ...
	slots   []string // what has to be equal, sorted
	content []string // the other words
	vec     []float32
}

// comparer keeps the vectors of the words it has seen on a page.
type comparer struct {
	model Embedder
	words map[string][]float32
}

var (
	// boundRx are matters whose answer belongs to one employer.
	boundRx = regexp.MustCompile(`\b(why|warum|weshalb|wieso|motivat\w*|motivier\w*|excite\w*|interest\w* (you|in)|attract\w*|reizt|appeal\w*|cover letter|anschreiben|our (mission|product|values|company)|unser\w* (mission|produkt|werte|unternehmen)|this (role|position|job|company)|diese[rn]? (stelle|rolle|position)|referred|empfohlen|relatives?|hear about|heard about|aufmerksam|worked (for|at|with) (us|our)|bei uns)\b`)
	stopRx  = regexp.MustCompile(`^(a|an|the|of|in|on|at|to|for|with|and|or|is|are|am|be|been|do|does|did|you|your|yours|have|has|had|i|me|my|we|us|our|it|its|this|that|these|those|there|any|some|please|if|so|as|by|from|what|which|who|whom|when|where|why|how|would|could|can|will|shall|may|let|know|tell|state|specify|provide|enter|indicate|select|choose|confirm|give|share|following|below|above|e|g|eg|etc|also|currently|current|der|die|das|den|dem|des|ein|eine|einen|einem|einer|eines|und|oder|ist|sind|bist|du|dein|deine|deinen|deiner|dich|dir|sie|ihr|ihre|ihren|ihnen|hast|haben|hat|habe|ich|wir|uns|es|zu|zum|zur|von|vom|mit|fuer|im|am|auf|an|bei|bitte|wie|was|welche|welcher|welches|welchen|wann|wo|warum|kannst|koennen|koennten|wuerdest|wuerden|wird|werden|gib|geben|nenne|nennen|an|required|optional|erforderlich)$`)
	sideRx  = []struct {
		slot string
		rx   *regexp.Regexp
	}{
		{"not", regexp.MustCompile(`\b(not|no|never|without|none|nicht|kein\w*|ohne|nie|niemals|cannot|unable|don t)\b`)},
		{"now", regexp.MustCompile(`\b(current\w*|now|present\w*|today|aktuell\w*|derzeit\w*|momentan|jetzt|gegenwaertig\w*)\b`)},
		{"before", regexp.MustCompile(`\b(previous\w*|former\w*|past|ever|before|last|bisher\w*|frueher\w*|jemals|bereits|schon|letzte\w*|ehemalig\w*)\b`)},
		{"later", regexp.MustCompile(`\b(future|later|next|zukunft|kuenftig\w*|zukuenftig\w*|naechste\w*)\b`)},
		{"wish", regexp.MustCompile(`\b(expect\w*|desir\w*|target\w*|wunsch\w*|gewuenscht\w*|\w*vorstellung\w*|prefer\w*|bevorzugt\w*|erwart\w*)\b`)},
		{"month", regexp.MustCompile(`\b(month(ly)?|\w*monat\w*)\b`)}, {"year", regexp.MustCompile(`\b(year(ly)?|annual\w*|jahr|jaehrlich\w*|\w*jahres\w*|p a)\b`)},
		{"hour", regexp.MustCompile(`\b(hour(ly)?|stunde\w*|stuendlich)\b`)}, {"day", regexp.MustCompile(`\b(day|days|daily|tag|tage|tagen|taeglich)\b`)}, {"week", regexp.MustCompile(`\b(week(ly)?|woche\w*|woechentlich)\b`)},
		{"net", regexp.MustCompile(`\b(net|netto)\b`)}, {"gross", regexp.MustCompile(`\b(gross|brutto\w*)\b`)},
		{"min", regexp.MustCompile(`\b(min|minimum|least|mindest\w*|lowest)\b`)}, {"max", regexp.MustCompile(`\b(max|maximum|most|hoechst\w*|highest)\b`)},
		{"need", regexp.MustCompile(`\b(need\w*|require|requires|benoetig\w*|brauch\w*)\b`)}, {"allowed", regexp.MustCompile(`\b(authori[sz]ed|allowed|eligible|entitled|permitted|berechtigt|legally|right to)\b`)},
		{"willing", regexp.MustCompile(`\b(willing|open to|bereit\w*|would you)\b`)}, {"able", regexp.MustCompile(`\b(able|capable|in der lage)\b`)},
		{"start", regexp.MustCompile(`\b(start\w*|begin\w*|anfang\w*|eintritt\w*)\b`)}, {"end", regexp.MustCompile(`\b(end|ends|ending|finish\w*|ende|leave|leaving)\b`)},
		{"first", regexp.MustCompile(`\b(first|erste\w*|vorname|fornavn|voornaam)\b`)}, {"family", regexp.MustCompile(`\b(last name|surname|nachname|family|etternavn|efternavn|achternaam)\b`)},
		{"full", regexp.MustCompile(`\b(full time|vollzeit|permanent|unbefristet)\b`)}, {"part", regexp.MustCompile(`\b(part time|teilzeit|contract|freelance\w*|befristet)\b`)},
		{"home", regexp.MustCompile(`\b(remote\w*|home ?office|from home)\b`)}, {"office", regexp.MustCompile(`\b(office\w*|on ?site|vor ort|buero\w*|hybrid)\b`)},
		{"other", regexp.MustCompile(`\b(other|another|additional|weitere\w*|andere\w*|sonstige\w*)\b`)}, {"all", regexp.MustCompile(`\b(all|every|alle\w*|jede\w*)\b`)},
		{"lead", regexp.MustCompile(`\b(lead\w*|led|manag\w*|fuehr\w*|leit\w*|mentor\w*)\b`)},
		{"someone", regexp.MustCompile(`\b(manager|supervisor|employee|colleague|friend|partner|spouse|parent\w*|reference|contact person|vorgesetzte\w*|mitarbeiter\w*|company|unternehmen|firma|team)\b`)},
	}
	kindRxs = []struct {
		kind string
		rx   *regexp.Regexp
	}{
		{"many", regexp.MustCompile(`\b(how (many|much)|wie ?viele?|number of|anzahl)\b`)}, {"when", regexp.MustCompile(`\b(when|how soon|wann|date|datum)\b`)}, {"long", regexp.MustCompile(`\b(how long|wie lange|duration|dauer)\b`)},
		{"where", regexp.MustCompile(`\b(where|wo|location|standort|ort|city|country)\b`)}, {"who", regexp.MustCompile(`\b(who|whom|wer|wen|von wem|name of)\b`)}, {"often", regexp.MustCompile(`\b(how often|wie oft|frequency)\b`)},
		{"how", regexp.MustCompile(`\b(how (do|did|would|have|are)|describe|explain|tell us|walk us|beschreib\w*|erzaehl\w*|erklaer\w*|schildere)\b`)}, {"rate", regexp.MustCompile(`\b(how (good|familiar|experienced|proficient|confident|comfortable)|rate|level|scale|wie (gut|sicher)|niveau)\b`)},
		{"yes", regexp.MustCompile(`^(do|does|did|are|is|was|were|have|has|had|can|could|will|would|may|bist|sind|ist|hast|haben|hat|kannst|koennen|koenntest|wuerdest|wuerden|darfst|duerfen|besitzt|verfuegst|verfuegen|arbeitest|sprichst|nutzt|moechtest)\b`)},
		{"which", regexp.MustCompile(`\b(which|welche\w*)\b`)},
	}
)

// JobBound reports a question whose answer belongs to one job or employer: a work permit "in the country of the job",
// "have you worked here before", "why us". An answer to it says nothing about the next one, so it should be kept for
// its own application, as a consent is.
func JobBound(question string) bool {
	r := read(Question{Label: question}, "")
	switch {
	case boundRx.MatchString(r.label), hereRx.MatchString(r.ask) && (workedRx.MatchString(r.ask) || appliedRx.MatchString(r.ask)):
		return true
	case rightsRx.MatchString(r.ask):
		return len(areasIn(question)) == 0 && !residenceRx.MatchString(r.ask)
	case officeRx.MatchString(r.ask) || thereRx.MatchString(r.ask):
		return len(spotsIn(question, true)) == 0
	}
	return false
}

func (c *comparer) sketch(label string, job Job) (sketch, bool) {
	r := read(Question{Label: label}, "")
	if r.asks > 1 || r.label == "" || JobBound(label) || sensitiveRx.MatchString(r.label) || followUpRx.MatchString(r.label) || namesCompany(r.label, job.Company) && companyKey(job.Company) != "" {
		return sketch{}, false
	}
	out := sketch{raw: label, de: r.de, kind: "is"}
	for _, x := range kindRxs {
		if x.rx.MatchString(r.ask) {
			out.kind = x.kind
			break
		}
	}
	if out.kind == "is" && r.asks == 1 && !has(r.ask, `^(what|which|was|welche\w*|wie)\b`) {
		out.kind = "yes" // German asks yes or no with any verb in front
	}
	add := func(kind, v string) {
		if s := kind + ":" + v; !slices.Contains(out.slots, s) {
			out.slots = append(out.slots, s)
		}
	}
	rest := " " + r.label + " "
	for _, a := range areasIn(label) {
		add("area", a.code+a.letters)
	}
	for _, s := range spotsIn(label, true) {
		add("town", s.name)
		rest = strings.ReplaceAll(rest, " "+s.name+" ", " ")
	}
	for _, l := range languagesIn(r.label) {
		add("language", l)
	}
	for _, x := range sideRx {
		if x.rx.MatchString(r.label) {
			add("side", x.slot)
		}
	}
	ws := strings.Fields(rest)
	for i := 0; i < len(ws); {
		n := min(maxTechWords, len(ws)-i)
		for ; n > 0; n-- {
			key := techKey(strings.Join(ws[i:i+n], " "))
			if _, known := sameTech[key]; (known || isTech(key)) && key != "go" && !(n == 1 && stopRx.MatchString(ws[i])) {
				add("tech", key)
				break
			}
		}
		if n > 0 {
			i += n
			continue
		}
		w := ws[i]
		i++
		if v, ok := number(w); ok && w != "ein" && w != "eine" && w != "einen" && w != "einem" && w != "one" {
			add("number", whole(v))
			continue
		}
		if strings.ContainsAny(w, "0123456789") || w == "go" || len(w) == 1 && !stopRx.MatchString(w) {
			add("exact", w)
			continue
		}
		if !stopRx.MatchString(w) && !slices.Contains(out.content, w) {
			out.content = append(out.content, w)
		}
	}
	// A name written with a capital inside an English sentence is a product or a company nobody lists.
	if !r.de {
		for i, w := range strings.Fields(label) {
			t := strings.Trim(w, `.,;:!?()"'`)
			if i > 0 && len(t) > 1 && t[0] >= 'A' && t[0] <= 'Z' && !titleCase(label) {
				add("name", words(t))
			}
		}
	}
	slices.Sort(out.slots)
	if c.model != nil {
		out.vec, _ = c.model.Embed(label)
	}
	return out, len(out.content) > 0 || len(out.slots) > 0
}

// titleCase reports a label such as "Preferred Start Date" where capitals mean nothing.
func titleCase(s string) bool {
	upper, all := 0, 0
	for w := range strings.FieldsSeq(s) {
		if len(w) < 4 {
			continue
		}
		all++
		if w[0] >= 'A' && w[0] <= 'Z' {
			upper++
		}
	}
	return upper*2 > all
}

// same reports whether two questions mean the same, and how close they are.
func (c *comparer) same(a, b sketch) (float32, bool) {
	if a.kind != b.kind || !slices.Equal(a.slots, b.slots) {
		return 0, false
	}
	if len(a.vec) == 0 || len(b.vec) == 0 {
		o := overlap(a.content, b.content)
		return o, o >= minOverlap
	}
	sim := dot(a.vec, b.vec)
	return sim, sim >= minSentence && c.covered(a.content, b.content) && c.covered(b.content, a.content)
}

// covered reports whether every word has a counterpart.
func (c *comparer) covered(ws, others []string) bool {
	for _, w := range ws {
		if slices.ContainsFunc(others, func(o string) bool { return stem(o) == stem(w) }) {
			continue
		}
		v := c.vector(w)
		if v == nil || !slices.ContainsFunc(others, func(o string) bool { x := c.vector(o); return x != nil && dot(v, x) >= minWord }) {
			return false
		}
	}
	return true
}

func (c *comparer) vector(w string) []float32 {
	v, ok := c.words[w]
	if !ok {
		v, _ = c.model.Embed(w)
		c.words[w] = v
	}
	return v
}

func dot(a, b []float32) float32 {
	if len(a) != len(b) {
		return 0
	}
	var s float32
	for i := range a {
		s += a[i] * b[i]
	}
	return s
}

// stem cuts the endings that only bend a word.
func stem(w string) string {
	for _, e := range []string{"ings", "ing", "ies", "ed", "es", "en", "er", "em", "s", "e", "n"} {
		if len(w) > len(e)+3 && strings.HasSuffix(w, e) {
			return strings.TrimSuffix(w, e)
		}
	}
	return w
}

func overlap(a, b []string) float32 {
	if len(a) == 0 && len(b) == 0 {
		return 1
	}
	set := map[string]bool{}
	for _, w := range a {
		set[stem(w)] = true
	}
	n := len(set)
	shared := 0
	seen := map[string]bool{}
	for _, w := range b {
		s := stem(w)
		if seen[s] {
			continue
		}
		seen[s] = true
		if set[s] {
			shared++
		} else {
			n++
		}
	}
	return float32(shared) / float32(n)
}
