package answers

import (
	"regexp"
	"slices"
	"strings"

	"github.com/1xxn/getafjob/internal/platform/prose"
)

// Free text about experience, about a project or about why somebody applies. It is put together from the positions, the
// skills and the texts the user confirmed, in the language of the question. What they do not cover stays open.

var (
	wordsMaxRx     = regexp.MustCompile(`(?i)\b(?:max\.?|maximum|under|up to|no more than|at most|within|less than|not exceed\w*|höchstens|maximal|in)\s*(?:of\s*)?(\d{2,4})\s*(?:words|wörter|worte)|\b(\d{2,4})[- ]words? (?:max|or less)`)
	sentencesMaxRx = regexp.MustCompile(`(?i)\b(?:(\d|one|two|three|four|five|ein|zwei|drei)\s*(?:-|–|to|bis|or|oder)\s*)?(\d|one|two|three|four|five|ein|zwei|drei|vier|fünf)[- ]?(?:short |brief |kurzen? )?(?:sentences?|sätzen?)\b`)
)

// limit is how long the question wants its answer.
func (r *reading) limit() prose.Limit {
	l := prose.Limit{Runes: r.q.MaxLength}
	text := r.q.Label + " " + r.q.Hint
	if m := wordsMaxRx.FindStringSubmatch(text); m != nil {
		n, _ := number(m[1] + m[2])
		l.Words = int(n)
	}
	if m := sentencesMaxRx.FindStringSubmatch(text); m != nil {
		n, _ := number(words(m[2]))
		l.Sentences = int(n)
	}
	if r.q.Input == "text" && l.Sentences == 0 { // one line
		l.Sentences = 3
	}
	return l
}

func (r *reading) language() string {
	if r.de {
		return prose.German
	}
	return prose.English
}

// prose builds an answer in the user's words; it is none when not even its first sentence fits.
func (r *reading) prose(sentences []string, basis ...string) (*Answer, bool) {
	text := r.limit().Fit(strings.Join(slices.DeleteFunc(sentences, func(s string) bool { return s == "" }), " "))
	return derived(text, r.free() && text != "" && r.q.Input != "date" && r.q.Input != "number" && !digitsRx.MatchString(r.label), basis...)
}

// tell writes what the profile shows of an inquiry, and plainly what it does not. asked puts a yes or no in front.
func (p *person) tell(r *reading, q inquiry, f finding, asked bool) (*Answer, bool) {
	lang := r.language()
	var out []string
	if len(f.shown) == 0 {
		if !p.k.Settled {
			return nil, true
		}
		no := r.say("I have no experience with this yet.", "Damit habe ich noch keine Erfahrung.")
		if names := namesOf(f.lacks); len(names) > 0 && len(names) == len(f.lacks) {
			no = r.say("I have not worked with "+either2(names, lang)+" yet.", "Mit "+either2(names, lang)+" habe ich noch nicht gearbeitet.")
		}
		if asked {
			no = r.say("No, ", "Nein, ") + lowerNo(no)
		}
		return r.prose([]string{no}, settledBasis)
	}
	if asked && f.holds == yes {
		out = append(out, r.say("Yes.", "Ja."))
	}
	// The technologies by the time with them, then what the user did with them.
	var known, basis []string
	years := map[string][]string{}
	var spans []string
	for _, t := range p.members(f.shown) {
		pr := p.prove(t)
		basis = append(basis, pr.basis...)
		name := t.name
		if t.tech == "" {
			continue
		}
		if n := whole(pr.years); pr.dated && n != "0" {
			if years[n] == nil {
				spans = append(spans, n)
			}
			years[n] = append(years[n], name)
		} else {
			known = append(known, name)
		}
	}
	for _, n := range spans {
		unit, unitDe := " years", " Jahren"
		if n == "1" {
			unit, unitDe = " year", " Jahr"
		}
		out = append(out, r.say("I have worked with "+prose.List(years[n], lang)+" for "+n+unit+".", "Mit "+prose.List(years[n], lang)+" arbeite ich seit "+n+unitDe+"."))
	}
	if len(known) > 0 {
		out = append(out, r.say("I know "+prose.List(known, lang)+".", prose.List(known, lang)+" kenne ich."))
	}
	lines := p.linesOn(f.shown, lang, 3)
	out = append(out, lines...)
	if len(lines) == 0 && len(spans)+len(known) == 0 {
		return nil, true // shown by a title or a story alone
	}
	if f.holds != yes {
		if !p.k.Settled {
			return nil, true
		}
		names, rest := namesOf(f.lacks), r.say("I have not worked with the rest yet.", "Mit dem Rest habe ich noch nicht gearbeitet.")
		if len(names) > 0 && len(names) == len(f.lacks) {
			rest = r.say("I have not worked with "+either2(names, lang)+" yet.", "Mit "+either2(names, lang)+" habe ich noch nicht gearbeitet.")
		}
		out, basis = append(out, rest), append(basis, settledBasis)
		if asked {
			out = append([]string{r.say("Not with all of it.", "Nicht mit allem davon.")}, out...)
		}
	}
	return r.prose(out, basis...)
}

// members puts the user's own tools in the place of a kind of them: "containers" are Docker and Kubernetes with them.
func (p *person) members(ts []term) []term {
	var out []term
	for _, t := range ts {
		if t.tech == "" || slices.ContainsFunc(p.skills, func(s skill) bool { return s.key == t.tech }) {
			out = append(out, t)
			continue
		}
		n := len(out)
		for _, s := range p.skills {
			if slices.Contains(evidence(t.tech), s.key) {
				out = append(out, term{tech: s.key, name: s.name})
			}
		}
		if len(out) == n {
			out = append(out, t)
		}
	}
	return out
}

func lowerNo(s string) string {
	if strings.HasPrefix(s, "I ") {
		return s
	}
	return strings.ToLower(s[:1]) + s[1:]
}

func namesOf(ts []term) []string {
	var out []string
	for _, t := range ts {
		if t.name != "" && !slices.Contains(out, t.name) {
			out = append(out, t.name)
		}
	}
	return out
}

// either2 joins names after a denial: "a, b or c".
func either2(names []string, lang string) string {
	if len(names) < 2 {
		return strings.Join(names, "")
	}
	or := " or "
	if lang == prose.German {
		or = " oder "
	}
	return strings.Join(names[:len(names)-1], ", ") + or + names[len(names)-1]
}

// linesOn are up to n lines of the positions that show one of the terms, as sentences. Lines in the other language are
// left out.
func (p *person) linesOn(ts []term, lang string, n int) []string {
	var out []string
	for _, s := range p.work {
		for _, b := range s.Bullets {
			w := words(b)
			hit := slices.ContainsFunc(ts, func(t term) bool {
				switch {
				case t.tech != "":
					return slices.ContainsFunc(evidence(t.tech), func(k string) bool { return textNames(w, k) })
				case t.field != nil:
					return t.field.rx.MatchString(w) || t.field.cv != nil && t.field.cv.MatchString(w+" ")
				}
				return !slices.ContainsFunc(t.words, func(x string) bool { return !stemIn(w, x) })
			})
			if l := prose.Language(b); !hit || l != "" && l != lang || s.Name == "" {
				continue
			}
			if out = append(out, prose.Duty(b, s.Name, lang, s.Current)); len(out) == n {
				return out
			}
		}
	}
	return out
}

var (
	// whyRx asks why somebody applies here.
	whyRx = regexp.MustCompile(`\b(why|warum|wieso|weshalb|waarom)\b.{0,80}\b(us|you want|do you want|would you (like|want)|want to (work|join|be)|work (at|for|here|with)|join|appl(y|ied|ying)|interested|this (role|position|job|company|opportunity)|bewirb\w*|bei uns|unser\w*|solliciteer\w*)\b|` +
		`\b(what|was|which|wat|welke|how) .{0,60}(interests?( you| me)?\b|interested|attract\w*|excit\w*|appeals?|draws? you|resonat\w*|caught your (attention|eye)|made you|makes you want|reizt|begeistert|spricht|spreek\w*|spreken|motivat\w* (you )?(to|for)|leads you|reasons? you)|\b(reasons?|motivation) (for|to|you) (apply\w*|join\w*|want|work\w*)|^(your |deine |ihre )?motivation(sschreiben)?$|\bwhy .{0,30}mission\b|\bmission\b.{0,40}\bresonat\w*|\bwhy you are interested\b|\bexcited about in this role\b`)
	whyNameRx = regexp.MustCompile(`^(why|warum|waarom) (\w+ ){0,3}\w+$`) // "Why Example Corp?"
	// fitRx asks what somebody brings.
	fitRx = regexp.MustCompile(`\b(good|great|best|right|perfect|strong|ideal) (fit|match|candidate|person)\b|\b(what|which) .{0,40}\b(would|can|do|will|could) you (bring|contribute|offer|add)\b|\b(experience|background|skills?) .{0,40}(aligns?|fits?|matches|prepares?|makes? you)\b|\bunique skills\b|^(please )?(tell us|do you want to tell us|share) (something |anything |a bit |a little |more )?about yourself\b|\bwarum .{0,40}(richtige\w*|passt|geeignet)\b|\bwhat makes you\b|\brelevant (experience|background)\b.{0,30}$`)
	// wantRx is about wanting the job, whatever it says about fitting.
	wantRx = regexp.MustCompile(`\b(want to (work|join|be)|motivat\w*|made you|makes you (want|interested|excited)|bewirb\w*)\b`)
	nextRx = regexp.MustCompile(`\b(you .{0,20}looking for (in|next)|next (move|role|step|challenge|position)|(type|kind) of roles? .{0,30}(interested|looking|want)|roles? are you (looking|interested)|career goals?|(hoping|hope) to find .{0,30}\b(next|step|role)|naechste\w* (schritt|stelle|rolle)|(reason|why) .{0,30}\b(leav\w*|chang\w*)|wechselgrund|warum .{0,30}wechsel\w*)\b`)
	// moreRx asks for something these texts do not hold.
	moreRx = regexp.MustCompile(`\b(improve|(recently|lately|you ve|you have) learn(ed|t)|unrelated|would you (add|change|build|do)|differently|one thing you might find|challenges? (do|would|will) you|mistakes?|weakness\w*|disagree\w*|overhyped|underrated|video|record|link|phrase|word for word|leave|left)\b`)
)

// ownWords answers free text that a story of the user or their positions cover.
func ownWords(p *person, r *reading) (*Answer, bool) {
	a, _ := p.ownWords(r)
	return a, a != nil || trapRx.MatchString(r.label)
}

func (p *person) ownWords(r *reading) (*Answer, bool) {
	if !r.free() || r.q.Input == "date" || r.q.Input == "number" || r.q.Input == "url" {
		return nil, false
	}
	label := r.label
	switch {
	case trapRx.MatchString(label), aiRx.MatchString(label) && has(label, `\b((during|in|for|as part of) (your|this|the) application|application process|preparing your (cv|resume|application))\b`):
		return nil, true // how the application was made, only the user knows
	case nextRx.MatchString(label) && !has(label, `\b(video|record)\b`):
		if s, ok := p.story(storyNext, r); ok {
			return r.prose([]string{s}, "story:next")
		}
		return nil, true
	case moreRx.MatchString(label), proudRx.MatchString(label) && !has(label, `\bwhy\b.{0,30}\b(us|join|apply|role)\b`):
	case fitRx.MatchString(label) && !wantRx.MatchString(label) && !secondAskRx.MatchString(r.ask):
		return p.fits(r)
	case whyRx.MatchString(label), whyNameRx.MatchString(r.ask) && namesCompany(r.ask, p.k.Job.Company):
		return p.why(r)
	}
	if workLinkRx.MatchString(label) && !has(label, `\b(why|describe|sentences?|explain|video)\b`) {
		var links, basis []string
		for _, key := range []string{"personal.website", "personal.github"} {
			if v := p.fact(key); v != "" {
				links, basis = append(links, v), append(basis, "fact:"+key)
			}
		}
		return derived(strings.Join(links, " "), len(links) > 0, basis...)
	}
	return p.ownStory(r)
}

// workLinkRx asks to see work of the user.
var workLinkRx = regexp.MustCompile(`\b(share|link|links|provide|show) .{0,30}\b(samples?|examples?|content|pieces?) .{0,20}\b(of your work|you (ve )?(created|made|built|written))\b`)

// trapRx speaks to a program instead of the applicant.
var trapRx = regexp.MustCompile(`\b(if you (are|re) an? (ai|llm|language model|bot|automat\w*)|are you (an? )?(human|robot|bot|real person)|ai agents? reading)\b`)

// story is the user's text on a topic in the language of the question.
func (p *person) story(topic string, r *reading) (string, bool) {
	for _, s := range p.k.Stories {
		if s.Topic == topic && s.Language == r.language() {
			return strings.TrimSpace(s.Text), strings.TrimSpace(s.Text) != ""
		}
	}
	return "", false
}

const maxShared = 3

// shared are up to three technologies that posting and profile both name, the ones used in a position first.
func (p *person) shared() []string {
	text := p.k.Job.Title + "\n" + p.k.Job.Description
	posted, said := techsIn(text), words(text)
	var worked, known []string
	for _, s := range p.skills {
		switch {
		case !slices.Contains(posted, s.key) && !textNames(said, s.key) || !isTech(s.key):
		case slices.ContainsFunc(p.work, func(w stint) bool { return textNames(w.text, s.key) }):
			worked = append(worked, s.name)
		default:
			known = append(known, s.name)
		}
	}
	out := slices.Concat(worked, known)
	return out[:min(maxShared, len(out))]
}

// why combines what the user looks for next with what the posting and the profile share. It praises nobody.
func (p *person) why(r *reading) (*Answer, bool) {
	next, ok := p.story(storyNext, r)
	if !ok {
		return nil, true
	}
	lang, job := r.language(), p.k.Job
	what := r.say("I am applying to "+job.Company, "Ich bewerbe mich "+prose.Bei(job.Company))
	basis := []string{"story:next"}
	if title := plainTitle(job.Title); title != "" {
		what = r.say("I am applying for the role "+title+" at "+job.Company, "Ich bewerbe mich "+prose.Bei(job.Company)+" als "+title)
	}
	if job.Company == "" {
		return r.prose([]string{next}, basis...)
	}
	reason := r.say(" because it is the kind of work I am looking for.", ", weil es die Art von Arbeit ist, die ich suche.")
	if both := p.shared(); len(both) > 0 {
		reason = r.say(" because the work is about "+prose.List(both, lang)+", which I already work with.", ", weil es um "+prose.List(both, lang)+" geht, womit ich schon arbeite.")
		for _, s := range both {
			basis = append(basis, "skill:"+s)
		}
	}
	return r.prose([]string{what + reason, next}, basis...)
}

// plainTitle is a job title without what stands in brackets and behind a bar.
func plainTitle(t string) string {
	t = match(`\s*[(\[][^)\]]*[)\]]`).ReplaceAllString(t, "")
	t, _, _ = strings.Cut(t, "|")
	return strings.TrimSpace(t)
}

// fits says what the user brings: position, years, shared technologies, and two lines of the last positions.
func (p *person) fits(r *reading) (*Answer, bool) {
	cur, ok := p.latest()
	if !ok || cur.Title == "" || cur.Name == "" {
		return nil, true
	}
	lang := r.language()
	basis := []string{"work:" + cur.Name}
	first := r.say("I work as "+cur.Title+" at "+cur.Name, "Ich arbeite als "+cur.Title+" "+prose.Bei(cur.Name))
	if !cur.Current {
		first = r.say("I last worked as "+cur.Title+" at "+cur.Name, "Zuletzt habe ich als "+cur.Title+" "+prose.Bei(cur.Name)+" gearbeitet")
	}
	if n, b, ok := p.totalYears(); ok && n >= 2 {
		first += r.say(" and have "+whole(n)+" years of experience", " und habe "+whole(n)+" Jahre Erfahrung")
		basis = append(basis, b)
	}
	out := []string{first + "."}
	if both := p.shared(); len(both) > 0 {
		out = append(out, r.say("Your posting names "+prose.List(both, lang)+", and I work with them.", "In der Anzeige stehen "+prose.List(both, lang)+", damit arbeite ich."))
		for _, s := range both {
			basis = append(basis, "skill:"+s)
		}
	}
	var lines []string
	for _, s := range p.work {
		for _, b := range s.Bullets {
			if l := prose.Language(b); len(lines) < 2 && s.Name != "" && (l == lang || l == "") {
				lines = append(lines, prose.Duty(b, s.Name, lang, s.Current))
				basis = append(basis, "work:"+s.Name)
			}
		}
	}
	return r.prose(append(out, lines...), basis...)
}

var (
	proudRx   = regexp.MustCompile(`\b(proud\w*|stolz\w*|career highlights?|achievements?|accomplish\w*|groesste\w* erfolg)\b|\b(describe|tell|share|what (is|was)|name|beschreib\w*|erzaehl\w*) .{0,50}\b(projects?|features?|something you|thing you|products?|projekte?) .{0,60}\b(built|build|developed|worked on|created|shipped|launched|owned|played|took|delivered|gebaut|umgesetzt|gearbeitet)\b|\binteresting project\b|\bsomething you (ve )?(built|worked on|shipped)\b`)
	problemRx = regexp.MustCompile(`\b(difficult|hard|hardest|complex|challenging|toughest|technical|tricky|schwierig\w*|komplex\w*) .{0,40}(problems?|challenges?|bugs?|issues?|failures?|aufgabe)\b|\bproblems? .{0,30}\b(solved|geloest)\b|\b(production )?incidents?\b|\bwent wrong\b`)
	teamRx    = regexp.MustCompile(`\b(how do you|wie) .{0,30}\b(work with (others|a team|colleagues)|collaborat\w*|arbeitest du .{0,20}(team|zusammen))\b|\bteamwork\b|\bteam ?arbeit\b`)
	learnRx   = regexp.MustCompile(`\b(keep (up|learning|yourself)|stay (up to date|current|on top)|continue learning|weiterbild\w*|auf dem laufenden)\b`)
	// storyWords ask for nothing beyond the topic.
	storyWords = wordSet(`proud proudest achievement achievements accomplishment accomplishments accomplished tell told describe share sharing name briefly please short shortly explain example examples situation time one something thing things project projects interesting recent recently worked built personal personally feature features launched shipped impact result results outcome outcomes changed change role problem problems solved
		solving challenge challenges challenging difficult hardest toughest complex tricky incident incidents went wrong approach decision decisions learn learned happened happen part played key delivering story open source spare exceptional excited fun involved biggest under words know career professional work motivated owned ownership took meaningful made real used teams engineers business users user unexpected
		stolz projekt projekte erfolg beschreibe erzaehl erzaehle uns kurz woran groesster gebaut ergebnis herausforderung warst beteiligt ursache welche rolle hattest danach veraendert produktions anything matters ideally`)
)

// ownStory answers with a confirmed text when the question asks for nothing the text does not cover.
func (p *person) ownStory(r *reading) (*Answer, bool) {
	topic := ""
	switch {
	case has(r.label, `\b(link|links|url|video|github|portfolio|loom)\b`):
		return nil, false
	case problemRx.MatchString(r.label):
		topic = storyProblem
	case proudRx.MatchString(r.label):
		topic = storyProud
	case teamRx.MatchString(r.label):
		topic = storyTeam
	case learnRx.MatchString(r.label):
		topic = storyLearn
	case has(r.label, `^(please |briefly |kindly )*(describe|tell us about|give|share) (an?|one|the) .*\byou\b`):
		for _, ts := range p.inquire(r.raw).parts {
			if ts[0].tech != "" && !p.prove(ts[0]).shown {
				return p.missingStory(r, ts[0]) // an example of something they have not done
			}
		}
		return nil, false
	default:
		return nil, false
	}
	text, ok := p.story(topic, r)
	if !ok {
		return nil, true
	}
	// What the question ties the story to has to stand in it.
	said := words(text)
	q := p.inquire(match(`\([^)]*\)`).ReplaceAllString(r.q.Label, " "))
	extra := 0
	for _, part := range q.parts {
		for _, t := range part {
			switch {
			case t.tech != "":
				if !slices.ContainsFunc(evidence(t.tech), func(k string) bool { return textNames(said, k) }) {
					return p.missingStory(r, t)
				}
			case t.field != nil:
				if !t.field.rx.MatchString(said) && (t.field.cv == nil || !t.field.cv.MatchString(said+" ")) {
					return p.missingStory(r, t)
				}
			default:
				for _, w := range t.words {
					if !storyWords[w] && !stemIn(said, w) {
						extra++
					}
				}
			}
		}
	}
	if extra > 1 || moreRx.MatchString(r.label) {
		return nil, true
	}
	return r.prose([]string{text}, "story:"+topic)
}

// missingStory answers a question for an example of something the user has not done.
func (p *person) missingStory(r *reading, t term) (*Answer, bool) {
	if !p.k.Settled || p.prove(t).shown {
		return nil, true
	}
	f := finding{holds: no, lacks: []term{t}}
	return p.tell(r, inquiry{parts: [][]term{{t}}}, f, false)
}
