package answers

import (
	"regexp"
	"slices"
	"strings"
)

// Rules know the wordings somebody has read; a form nobody has read puts the same words to another use. So every
// derived answer has to stand up to the question as a whole before it leaves the package, whatever rule found it: it
// says something to every part, it is of the kind that is asked for, a no from absence is about something a CV would
// name, and a text of the user is about what the question is about.

// stands reports whether an answer may leave the package. r is the question as the form puts it.
func (p *person) stands(r *reading, a *Answer) bool {
	basis := Reasons(a.Basis)
	told := r.free() && slices.ContainsFunc(basis, func(b string) bool { return strings.HasPrefix(b, "story:") })
	switch {
	case documentRx.MatchString(r.label), Half(r.q, a.Value, basis...), !r.kindred(a.Value):
		return false
	case (r.free() || slices.Contains(basis, "fact:personal.nationality")) && Turned(r.q, a.Value, basis...) && !denies(a.Value) && !slices.Contains(basis, "fact:work.salary_expectation"):
		return false // the rules for pay read those words themselves
	case r.asksMore(a.Value), slices.ContainsFunc(basis, func(b string) bool { return strings.Contains(b, "drivers_license") }) && has(r.label, `\b(transport\w*|(reliable|own) (car|vehicle)|eigenes (auto|fahrzeug|pkw))\b`), underRx.MatchString(r.ask) && slices.ContainsFunc(basis, func(b string) bool { return strings.HasPrefix(b, "education:") }) && p.higherThanBachelor(basis) && !r.polar():
		return false
	case nearNowRx.MatchString(r.ask) && stance(words(a.Value)) > 0 && slices.Contains(basis, "fact:work.willing_to_relocate") && !relocateRx.MatchString(r.ask):
		return false // whether they live near enough today, not whether they would move
	case told && has(r.ask, `^(how many|how long|wie viele|wie lange)\b`), slices.Contains(basis, "fact:work.years_total") && has(r.ask, `\b(or|oder) (similar|related|comparable|aehnlich\w*|vergleichbar\w*)\b`):
		return false
	case noPermitRx.MatchString(words(a.Value)) && slices.Contains(basis, "job:location") && p.mayWorkAtJob() == yes:
		return false // "No permit yet" is not what somebody says who needs none
	case !grounded(r, basis) && !notApplicableRx.MatchString(words(a.Value)), slices.Contains(basis, settledBasis) && !p.absent(r, a.Value):
		return false
	case slices.Contains(r.q.Options, "AK") && a.Value == "DE": // Delaware, not Germany
		return false
	case has(r.ask, `^(is|are|does|will) your (\w+ )?(visa|permit|permission|right to work|work authori[sz]ation)\b`) && !p.permitted(r):
		return false // nothing is said about a permit nobody has
	case dutyRx.MatchString(r.ask) && (stance(words(a.Value)) > 0 || digitRx.MatchString(a.Value) && wordless(a.Value)) && slices.ContainsFunc(basis, func(b string) bool { return strings.HasPrefix(b, "skill:") }):
		return p.didThat(r)
	}
	return !told || p.onTopic(r)
}

// grounds are the words a question has to have, or must not have, for an answer that rests on certain facts.
var grounds = []struct {
	words string // a question with these
	basis string // rests on one of these, or
	only  bool   // an answer that rests on this one needs these words
}{
	{`\b(right|permission|authori[sz]\w+|eligible|allowed|entitled|berechtigt) to (\w+ ){0,3}work\b|\b(need|require)\w* (an? )?(\w+ )?(permit|visa)\b|\b(arbeits|aufenthalts)(erlaubnis|genehmigung|berechtigung)\b`, "work_countries nationality sponsorship working_time contract", false},
	{`\b(relatives?|famil\w*|spouse|partners?|friends?|household|relationships?|related by|marriage|related to (any|some|an? |one)|know (any|some)\w*|verwand\w*|verwandt\w*|bekannt\w*|angehoerige\w*|lebenspartner\w*|connections?|conflicts? of interest)`, "statement.relatives", true},
}

func grounded(r *reading, basis []string) bool {
	for _, g := range grounds {
		text := r.ask
		if g.only {
			text = strings.ReplaceAll(r.label, "family of companies", " ")
		}
		rests := slices.ContainsFunc(basis, func(b string) bool {
			return slices.ContainsFunc(strings.Fields(g.basis), func(f string) bool { return strings.Contains(b, f) })
		})
		if asked := has(text, g.words); g.only && rests && !asked || !g.only && asked && !rests {
			return false
		}
	}
	return true
}

var (
	// documentRx are numbers nobody but the applicant types.
	documentRx = regexp.MustCompile(`\b(social security( number)?|ssn|national insurance|passport (number|no)|id (card )?number|ausweisnummer|sozialversicherungsnummer|steuer ?(id|nummer)|tax (id|number)|iban|bank account|licen[cs]e number|password)\b`)
	// dutyRx is work that using a technology does not show: who writes queries has not administered the database.
	dutyRx = regexp.MustCompile(`\b(administ\w*|architect(ed|ing)|optimi[sz]\w*|tun(ed|ing)|migrat\w*|harden\w*|troubleshoot\w*|train(ed|ing) (others|people|teams?)|teach\w*|consult(ed|ing)|sell\w*|sold)\b`)
)

// permitted reports whether the user may work where the question is about.
func (p *person) permitted(r *reading) bool {
	may, _ := rightsHold(p, r)
	return may == yes
}

// didThat reports whether a position or a skill names the work a question asks for, not only its subject.
func (p *person) didThat(r *reading) bool {
	for _, w := range dutyRx.FindAllString(r.ask, -1) {
		if !slices.ContainsFunc(p.work, func(s stint) bool { return stemIn(s.text, w) }) && !slices.ContainsFunc(p.skills, func(s skill) bool { return stemIn(words(s.name), w) }) {
			return false
		}
	}
	return true
}

// topics are matters that forms ask for in one breath: "Desired pay & notice period". Behind each stand the facts that
// answer it.
var topics = [][2]string{
	{`salary|pay|compensation|\w*gehalt\w*|verguetung`, "salary"},
	{`notice|start(ing)?( date)?|availability|kuendigungsfrist|startdatum|starttermin|eintritts(termin|datum)|verfuegbarkeit`, "notice start"},
	{`location|city|wohnort|standort`, "city location country"},
	{`permit|visa|arbeitserlaubnis`, "countries nationality sponsorship"},
	{`non compete\w*|side jobs?|nebentaetigkeit\w*`, "restrictions side_jobs"},
}

var joinRx = regexp.MustCompile(`(?i)\s*(?:&|/|\+|\band\b|\bund\b)\s*`)

// pair takes a label that asks for two matters apart.
func pair(q Question) (one, other Question, ok bool) {
	if q.Choice() || q.Input == "checkbox" || len(strings.Fields(q.Label)) > maxPlainAsk {
		return q, q, false
	}
	for _, m := range joinRx.FindAllStringIndex(q.Label, -1) {
		a, b := topicOf(q.Label[:m[0]]), topicOf(q.Label[m[1]:])
		if a >= 0 && b >= 0 && a != b {
			one, other = q, q
			one.Label, other.Label = q.Label[:m[0]], q.Label[m[1]:]
			return one, other, true
		}
	}
	return q, q, false
}

func topicOf(label string) int {
	return slices.IndexFunc(topics, func(t [2]string) bool { return has(words(label), `\b(`+t[0]+`)\b`) })
}

// Half reports an answer to one half of a question only. basis names the facts it rests on.
func Half(q Question, value string, basis ...string) bool {
	if one, other, ok := pair(q); ok {
		for _, half := range []Question{one, other} {
			facts := strings.Fields(topics[topicOf(half.Label)][1])
			if !slices.ContainsFunc(basis, func(b string) bool {
				return slices.ContainsFunc(facts, func(f string) bool { return strings.Contains(b, f) })
			}) {
				return true
			}
		}
	}
	return !q.Choice() && wordless(value) && !strings.Contains(value, ", ") && !denies(value) && secondAskRx.MatchString(words(q.Label))
}

// turns are words that make a plain question about a fact ask for something else: the second nationality, the pay after
// tax, living outside a country.
var turns = []struct {
	basis string // the fact, or a part of its key
	rx    *regexp.Regexp
}{
	{"nationality", regexp.MustCompile(`\b(2nd|second|secondary|other|another|additional|further|former|previous|zweite\w*|weitere\w*|andere\w*|fruehere\w*)\b`)},
	{"personal.country personal.city personal.street personal.postal_code", regexp.MustCompile(`\b(outside( of)?|other than|elsewhere|ausserhalb|except|not (currently )?(live|living|based|located|resid\w+)|(do|does|are) ?n[o ]?t (live|living|based|located|resid\w+)|second\w*|birth|born|previous|former|emergency|parents?|bank)\b`)},
	{"salary", regexp.MustCompile(`\b(net|netto|neto|nett|nette|liquida|after tax(es)?|take home|hourly|per hour|day rate|daily|per day|bonus only|equity|stock|current|previous|last|aktuell\w*|derzeit\w*|bisherig\w*|other (compensation|benefits?)|benefits are)\b`)},
	{"current_employer current_title", regexp.MustCompile(`\b(previous|former|second|reason for|manager|supervisor|vorgesetzte\w*)\b`)},
	{"phone email", regexp.MustCompile(`\b(emergency|reference|referee|manager|employer|second\w*|alternat\w*|notfall\w*|arbeitgeber\w*)\b`)},
}

// emptyIfRx is a hint that says when a field takes no answer: "enter N/A if this does not apply".
var emptyIfRx = regexp.MustCompile(`\b(if|falls|wenn|unless)\b.{0,60}\b(outside|not (a )?(part|member|within)|does not apply|network)\b.{0,60}\bn a\b`)

// orLastRx is a second choice for people without the first: "your current or previous employer".
var orLastRx = regexp.MustCompile(`\b(or|oder) (most recent|previous|former|last|letzte\w*)\b`)

// Turned reports a question whose words ask for something else than the plain fact behind the answer. basis are the keys
// of the facts, value is the answer.
func Turned(q Question, value string, basis ...string) bool {
	label := orLastRx.ReplaceAllString(read(q, "").ask, "")
	for _, t := range turns {
		if slices.ContainsFunc(strings.Fields(t.basis), func(f string) bool {
			return slices.ContainsFunc(basis, func(b string) bool { return b == f || f != "work" && strings.Contains(b, f) })
		}) && t.rx.MatchString(label) {
			return true
		}
	}
	return slices.ContainsFunc(basis, func(b string) bool { return b == "work" || strings.Contains(b, "current_employer") }) &&
		emptyIfRx.MatchString(words(q.Hint)) && !notApplicableRx.MatchString(words(value))
}

// secondAskRx starts another question in the same sentence.
var secondAskRx = regexp.MustCompile(`\b(and|und) (in |with |for |from |at |mit |in )?(what|which|how|where|who|why|welche\w*|wie|wo|wer|warum)\b`)

// wordless is a value without a sentence: a yes, a number, a date.
func wordless(value string) bool { return len(strings.Fields(value)) <= 3 }

// denies reports a no, a zero or "I have no experience".
func denies(value string) bool {
	w := words(value)
	return stance(w) < 0 || noneOptRx.MatchString(w) || has(w, `^(0|less than (a|1|one)|under (1|one)|weniger als (1|ein)|i have (no|not)|damit habe ich noch|mit .* noch nicht|n a|nicht zutreffend)\b`)
}

// kindred reports a value of the kind the question wants: a number for how many, a day or a time for when.
func (r *reading) kindred(value string) bool {
	if r.free() && salaryRx.MatchString(r.ask) && has(r.ask, `^(does|do|is|are|would) .*\b(meet|match|align\w*|fit|within|acceptable|work for you|in line)\b`) {
		return stance(words(value)) != 0 // whether the offer suits them, not what they want
	}
	if !r.free() || !wordless(value) || has(words(value), `^(n a|nicht zutreffend|none|keine?)$`) {
		return true
	}
	number, polar := digitRx.MatchString(value), stance(words(value)) != 0
	switch {
	case has(r.ask, `^(how (many|much|long|old)|wie (viele?|lange|alt))\b`):
		return number
	case has(r.ask, `^(from )?(when|wann|ab wann|bis wann)\b`):
		return number || has(words(value), `\b(immediately|sofort)\b`)
	case has(r.ask, `^(where|who|wo|wer|woher)\b`):
		return !number && !polar
	case openAskRx.MatchString(r.ask):
		return !polar
	case has(r.label, `\b(schools?|universit\w*|college)\b.*\bdegrees?\b`) && match(`^\d{4}$`).MatchString(value):
		return false // the year alone, where school and degree are asked as well
	}
	return true
}

var (
	// softRx are qualities of a person. Nobody lists them, so nothing follows from a profile without them.
	softRx = regexp.MustCompile(`\b(problem solving|(analytical|communication|organi[sz]ation(al)?|presentation|leadership) (skills|ability|abilities)|interpersonal|collaborat\w*|proactive\w*|self (motivated|starter|directed|driven)|detail oriented|attention to detail|mindset|attitude|passion\w*|curio\w*|eager\w*|enthusias\w*|empath\w*|team ?player|soft skills|kommunikat\w*|teamfaehig\w*|selbststaendig\w*|eigeninitiative|belastbar\w*|strukturierte\w* arbeitsweise)\b`)
	// circumstanceRx is what a position was like: a CV names the employer, not that it was small, young or fast.
	circumstanceRx = regexp.MustCompile(`\b(start ?ups?|scale ?ups?|early stage|hyper ?growth|(high|fast|rapid\w*) (growth|growing|moving|paced|changing)|(fast|high) pressure|(small|large|big|global|distributed|international\w*|cross functional|multi ?cultural|matrix) (teams?|compan\w+|organi[sz]ations?|environments?|corporat\w*)|corporate environment|(similar|comparable|dynamic|ambiguous|regulated) (\w+ )?(environments?|compan\w+|industr\w+|setting)|ambiguity|continents?|across \w+ time ?zones|used by (other|others|several)|internal tools?|mission critical|failure conditions|under pressure|(consulting|professional services?) (\w+ )?(firms?|compan\w+|organi[sz]ations?)|konzernumfeld|mittelstand)\b`)
	// besideRx ties the question to this employer or to a relation.
	besideRx = regexp.MustCompile(`\b(with us|for us|at our|our (company|group|products?|platform|tools?|software|customers?|clients?)|this (company|employer|group)|relationships?|marriage|related to|close (friend|family)|bei uns|unser\w*)\b`)
)

// absent reports whether a no that rests on nothing in the profile may be given. Only a settled profile says no at all,
// and only to what somebody would have named: a technology, a tool, an industry, an activity.
func (p *person) absent(r *reading, value string) bool {
	if !denies(value) {
		return true
	}
	q := p.inquire(r.q.Label)
	if q.parts == nil || !q.known() && r.q.Choice() && !r.polar() { // the list names the things: "None of these"
		q = p.inquire(r.q.Label + " " + strings.Join(r.q.Options, ", "))
	}
	switch {
	case everythingRx.MatchString(r.label) && !someRx.MatchString(r.label) && !slices.ContainsFunc(q.parts, func(ts []term) bool { return ts[0].tech != "" }):
		return false
	case degreeAsk.MatchString(r.label):
		return true // the stations tell which degrees there are
	case circumstanceRx.MatchString(r.label), besideRx.MatchString(r.label):
		return false
	case houseRx.MatchString(r.label) && !slices.ContainsFunc(q.parts, func(ts []term) bool {
		return ts[0].field != nil && !ts[0].field.house()
	}):
		return false
	case softRx.MatchString(r.label) && !slices.ContainsFunc(q.parts, func(ts []term) bool { return ts[0].tech != "" }):
		return false
	case p.usesAI() && q.onlyAI() && !aiElseRx.MatchString(r.ask):
		return false // they said that they work with such tools
	}
	if p.tells(r) {
		return false // their positions speak of it: yes or no is theirs to say
	}
	f := p.look(q)
	people := func(t term) bool { return t.field != nil && t.field.rx.MatchString("customers") } // whom it was for, a CV seldom says
	if len(f.shown) > 0 && slices.ContainsFunc(f.lacks, people) {
		return false
	}
	understood := func(t term) bool {
		return t.tech != "" || t.field != nil && !people(t) || named(r.q.Label, t.words, r.de)
	}
	if slices.ContainsFunc(f.lacks, understood) {
		return true
	}
	// Only words nobody here knows: they have to be what the experience is with, and nothing else may be shown.
	plain := !r.de || r.foreign() // a German sentence hides its verb and its subject in one word
	return plain && (len(f.shown) == 0 || r.polar() && !slices.ContainsFunc(f.shown, func(t term) bool { return t.tech != "" })) && slices.ContainsFunc(f.lacks, func(t term) bool {
		return slices.ContainsFunc(t.words, func(w string) bool {
			w = regexp.QuoteMeta(w)
			return has(r.label, framedWords+`.*\b`+w+`\b|\b`+w+` (experience|erfahrung|knowledge|kenntnisse|skills)\b`)
		})
	})
}

var (
	nearNowRx = regexp.MustCompile(`\b(from your (current )?(home|address|place)|commut\w* distance|commutable)\b`)
	tellRx    = regexp.MustCompile(`\b(describe|briefly|sentences|explain|tell us|walk us|beschreib\w*|erzaehl\w*|erlaeuter\w*|schilder\w*)\b`)
	// clockRx asks for a time of the day, presence or a place, which no date answers.
	clockRx = regexp.MustCompile(`\b(each day|every day|daily|per day|latest time|time ?zone|hours?|oficinas?|presencial\w*|office|on ?site|bureaux?|kantoor|kontor\w*)\b`)
	// everythingRx is experience as such: nobody has none.
	everythingRx = regexp.MustCompile(`\b((any )?(work|professional|working|job|relevant) experience|your (\w+ )?experience and|about your (\w+ )?experience|berufserfahrung|experiencia laboral|production code|liderazgo|leading people|(team|people) (leadership|management)|achievements?|accomplishments?|initiative)\b`)
	// someRx names what the experience is in.
	someRx  = regexp.MustCompile(`\bexperience\b( \w+)? (in|with|within|as|at|on|working|using|can)\b`)
	underRx = regexp.MustCompile(`\b(undergraduate|undergrad|bachelor\w*)\b`)
	datedRx = regexp.MustCompile(`^(\d{1,2}[./]\d{1,2}[./]\d{4}|\d{4}-\d{2}-\d{2}|\d{1,2} \p{L}+ \d{4})$`)
)

// higherThanBachelor reports an answer that rests on a later degree than the first.
func (p *person) higherThanBachelor(basis []string) bool {
	return slices.ContainsFunc(p.k.Education, func(e Station) bool {
		return slices.Contains(basis, "education:"+e.Name) && degreeRank(words(e.degree())) > degreeBachelor
	})
}

// asksMore reports a question that wants another kind of answer than the short one it got: a story where a number stands,
// the hours of a day where a date stands.
func (r *reading) asksMore(value string) bool {
	switch {
	case !r.free():
		return false
	case datedRx.MatchString(strings.TrimSpace(value)):
		return clockRx.MatchString(r.label)
	}
	return digitRx.MatchString(value) && wordless(value) && tellRx.MatchString(r.label)
}

// tells reports whether the user's positions use a word of substance a question asks about: "payment" of a question for
// payment workflows. Then a no might deny what the CV says.
func (p *person) tells(r *reading) bool {
	if !r.polar() && !r.simplePolar() {
		return false
	}
	asked := map[string]bool{}
	for w := range strings.FieldsSeq(r.ask) {
		if len(w) >= 5 && !storyWords[w] && !demandFiller[w] && !commonWork[w] {
			asked[stem(w)] = true
		}
	}
	n := 0
	for w := range asked {
		if slices.ContainsFunc(p.work, func(s stint) bool {
			return slices.ContainsFunc(strings.Fields(s.text), func(x string) bool { return stem(x) == w })
		}) {
			n++
		}
	}
	return n >= 1
}

// commonWork are words any position is told with.
var commonWork = wordSet("experience experienced working worked professional years build built building developed developing software engineer engineers engineering developer application applications using systems team teams project projects development senior previous company erfahrung arbeiten entwicklung entwickelt")

// noPermitRx is an option of people who still lack the permit.
var noPermitRx = regexp.MustCompile(`^(noch )?(keine?|no|without|ohne) (\w+ )?(arbeitserlaubnis|aufenthaltstitel|(work )?(permit|visa|authori[sz]ation))\b`)

// mayWorkAtJob reports whether the user may work where the job is.
func (p *person) mayWorkAtJob() tri {
	areas := p.jobAreas
	for _, s := range p.jobSpots {
		areas = append(slices.Clone(areas), area{code: s.code})
	}
	may, _ := p.rightsIn(areas)
	return may
}

// framedWords stand before what somebody has experience with.
const framedWords = `\b(\w*experienc\w*|erfahrung\w*|\w*kenntnisse|knowledge|familiar\w*|skills?|expertise|proficien\w*|understanding|background|erfaren\w*|exposed|exposure|involve\w*|years (in|as|with)|jahre \w+|[a-z]{4,}ing|` + doneWords + `|` + knowDe + `|experiencia\w*|esperienza|trabajado)\b`

// house reports a field that tells what kind of employer somebody worked for, not in which industry.
func (f *field) house() bool {
	return slices.ContainsFunc([]string{"startup", "saas", "b2b", "enterprise", "consulting"}, f.rx.MatchString)
}

// houseRx asks for work at a kind of employer.
var houseRx = regexp.MustCompile(`\b(work\w*|experience|employed|erfahrung|gearbeitet) (for|at|with|in|within|bei|in) (an?|einer|einem) (\w+ ){0,4}(compan(y|ies)|organi[sz]ation|firm|agency|agentur|consultancy|business|environment|setting|corporation|unternehmen|umfeld|beratung\w*)\b`)

// aiTools are the keys of AI tools and of the words for all of them.
var aiTools = func() map[string]bool {
	out := wordSet("llm chatgpt claude gemini")
	for name, tools := range kindsOf {
		if slices.Equal(tools, kindsOf["ai tools"]) {
			out[name] = true
		}
	}
	for _, k := range kindsOf["ai tools"] {
		out[techKey(k)] = true
	}
	return out
}()

// usesAI reports a user who said that they work with AI tools.
func (p *person) usesAI() bool { return slices.Index(aiUses, p.fact("work.ai_use")) > 0 }

func isAITool(t term) bool {
	return aiTools[t.tech] || t.field != nil && t.field.rx.MatchString("genai")
}

// named reports words that are written like a name: a capital letter within the sentence, or a digit. German writes
// every noun with one, there it takes more of them.
func named(raw string, ws []string, de bool) bool {
	start := true
	for _, w := range strings.Fields(raw) {
		first := start
		start = strings.ContainsAny(w[len(w)-1:], ".?!:")
		w = strings.Trim(w, `.,;:!?()"'“”`)
		if w != "" && slices.Contains(ws, words(w)) && (!first && w != strings.ToLower(w) && (!de || w[1:] != strings.ToLower(w[1:])) || strings.ContainsAny(w, "0123456789")) {
			return true
		}
	}
	return false
}

// foreign reports a question in neither English nor German.
func (r *reading) foreign() bool {
	return languageOf(r.label) != "" && len(germanRx.FindAllString(r.label, -1)) < 3 && len(englishRx.FindAllString(r.label, -1)) < 3
}

// maxStray is how many words of a question a text of the user need not know.
const maxStray = 3

// onTopic reports a question that asks for nothing a text of the user leaves out.
func (p *person) onTopic(r *reading) bool {
	if has(r.label, `\b(not|isn t|never) (yet )?(included|listed|mentioned|shown|on|in|part|related)\b|\b(outside (of )?(your )?work|beyond your)\b`) {
		return false // "that is not on your CV"
	}
	if r.foreign() {
		return true // nobody here knows the words of other languages
	}
	n := 0
	for _, ts := range p.inquire(r.raw).parts {
		for _, t := range ts {
			for _, w := range t.words {
				if !storyWords[w] && !demandFiller[w] {
					n++
				}
			}
		}
	}
	return n <= maxStray
}
