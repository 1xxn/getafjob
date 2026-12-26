package documents

import (
	"cmp"
	"hash/fnv"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode"

	"github.com/1xxn/getafjob/internal/platform/prose"
	"github.com/1xxn/getafjob/internal/platform/vocab"
)

// Letter is a cover letter. Body runs from the salutation to the name.
type Letter struct {
	Language string `json:"language"`
	Subject  string `json:"subject"`
	Body     string `json:"body"`
}

// WriteLetter writes the letter of a person for a posting. The seed (user and job) chooses among wordings, so that letters
// differ from job to job and stay the same from run to run.
func WriteLetter(posting Posting, person Person, seed string, now time.Time) Letter {
	return newDraft(Read(posting), know(person, now), posting, seed, now).letter()
}

// draft gathers what a letter may say.
type draft struct {
	r      Reading
	k      *known
	lang   string
	seed   string
	now    time.Time
	text   string // of the posting
	norm   string
	points []Point
	values map[string]string // what patterns may name; an empty value rules a pattern out
	starts []string          // the first words of the sentences written
	years  bool              // the sentence on skills begins with years of work
	said   string            // normalized text so far
}

func newDraft(r Reading, k *known, p Posting, seed string, now time.Time) *draft {
	d := &draft{r: r, k: k, lang: k.language(r), seed: seed, now: now, text: clean(p.Title + "\n" + p.Text)}
	d.norm = vocab.Normalize(d.text)
	d.points = k.match(r)
	d.values = d.facts()
	return d
}

// say chooses a wording for a language.
func (d *draft) say(en, de string) string {
	if d.lang == prose.German {
		return de
	}
	return en
}

// pick chooses one of n for a place in the letter, always the same for a seed.
func (d *draft) pick(place string, n int) int {
	h := fnv.New32a()
	_, _ = h.Write([]byte(d.seed + "|" + place))
	return int(h.Sum32()>>4) % n
}

var (
	placeRx  = regexp.MustCompile(`\{([^}]+)\}`)
	formalRx = regexp.MustCompile(`\[([^|\]]*)\|([^\]]*)\]`)
)

// write fills one of the patterns whose places all have a value. "[Sie|ihr]" is how a formal and an informal letter differ.
func (d *draft) write(place string, patterns []string, extra map[string]string) string {
	value := func(key string) string {
		low := lowerFirst(key)
		if v := cmp.Or(extra[low], d.values[low]); low == key || key == "A" || key == "B" {
			return cmp.Or(extra[key], v)
		} else {
			return upperFirst(v) // "{At employer}" starts a sentence
		}
	}
	var fits []string
	for _, p := range patterns {
		if !slices.ContainsFunc(placeRx.FindAllStringSubmatch(p, -1), func(m []string) bool { return value(m[1]) == "" }) {
			fits = append(fits, p)
		}
	}
	if len(fits) == 0 {
		return ""
	}
	filled := make([]string, len(fits))
	for i, p := range fits {
		s := placeRx.ReplaceAllStringFunc(p, func(m string) string {
			if v := value(strings.Trim(m, "{}")); v != yes {
				return v
			}
			return ""
		})
		s = formalRx.ReplaceAllString(s, map[bool]string{true: "$2", false: "$1"}[d.r.Informal])
		filled[i] = strings.Join(strings.Fields(s), " ")
	}
	begin := func(s string) string {
		words := strings.Fields(vocab.Normalize(s))
		return strings.Join(words[:min(len(words), 2)], " ")
	}
	// Not again the words another sentence begins with, unless there is nothing else.
	if fresh := slices.DeleteFunc(slices.Clone(filled), func(s string) bool {
		return slices.Contains(d.starts, begin(s)) || unicode.IsLower([]rune(s)[0]) // "scikit-learn and SQL are ..."
	}); len(fresh) > 0 {
		filled = fresh
	}
	s := filled[d.pick(place, len(filled))]
	d.starts = append(d.starts, begin(s))
	return s
}

// yes is the value of a place that is only a condition: "{?close}".
const yes = "\x00"

func (d *draft) facts() map[string]string {
	company := inText(d.r.Company)
	if d.lang == prose.English {
		company = inText(shortName(company))
	}
	if d.r.Unnamed {
		company = ""
	}
	role := d.r.Role.called(d.k.Person)
	if head, _ := germanHead(role); head != "" && !vagueRx.MatchString(head) {
		role = head // "Projektmanagerin Digitalisierung & KI in der Kfz-Versicherung" stands in the subject
	}
	v := map[string]string{"company": company, "role": role, "at": d.say("at "+company, prose.Bei(company))}
	if company == "" {
		v["at"] = ""
	}
	if d.r.Role.Person {
		v["a role"], v["?person"] = article(role)+role, yes
		v["position"] = d.say("the "+role+" position", "die Stelle als "+role)
	} else {
		v["position"] = d.say("the "+role+" position", "die Stelle „"+role+"“")
	}
	if d.k.total >= 3 {
		v["years"] = number(d.k.total, d.lang)
	}
	if len(d.k.stations) == 0 {
		return v
	}
	s := d.k.stations[0]
	title, employer := titleIn(s.Title, d.lang), inText(shortName(s.Company))
	v[map[bool]string{true: "?now", false: "?past"}[s.Current]] = yes
	if employer != "" {
		v["employer"], v["at employer"] = employer, d.say("at "+employer, prose.Bei(employer))
	}
	if title != "" {
		v["title"], v["a title"] = title, article(title)+title
		if s.Current && akin(s.Title, d.r.Role.Name) && d.knowsAll(d.r.Role.Name) {
			v["?close"] = yes
		}
	}
	if title == "" {
		v["?untitled"] = yes
	}
	if from, ok := monthOf(s.Start); ok {
		v["since"] = strconv.Itoa(from / 12)
		if to, ok := monthOf(s.End); ok && !s.Current {
			if v["until"] = strconv.Itoa(to / 12); v["until"] != v["since"] {
				v["from"] = v["since"]
			}
		}
	}
	return v
}

// knowsAll reports that they know every technology a title names.
func (d *draft) knowsAll(title string) bool {
	for _, i := range skillsIn(title, vocab.Normalize(title)) {
		if !slices.ContainsFunc(d.k.terms, func(t term) bool { return slices.Contains(t.skills, i) }) {
			return false
		}
	}
	return true
}

// vagueRx are heads of titles that say too little alone.
var vagueRx = regexp.MustCompile(`(?i)^(mitarbeiter|referent|sachbearbeiter|leiter|teamleiter|werkstudent|praktikant|assistent|berater|spezialist|koordinator|betreuer)(in)?$`)

// akin reports titles of the same trade: "Backend Developer" and "Senior Backend Engineer".
func akin(a, b string) bool {
	a, b = vocab.ExpandTitle(vocab.Normalize(a)), vocab.ExpandTitle(vocab.Normalize(b))
	for _, group := range vocab.RoleGroups {
		in := func(s string) bool {
			return slices.ContainsFunc(group, func(g string) bool { return strings.Contains(s, " "+g+" ") })
		}
		if in(a) && in(b) {
			return true
		}
	}
	return false
}

func (d *draft) letter() Letter {
	var paragraphs []string
	add := func(sentences ...string) {
		sentences = slices.DeleteFunc(sentences, func(s string) bool { return s == "" })
		if len(sentences) > 0 {
			paragraphs = append(paragraphs, strings.Join(sentences, " "))
		}
	}
	opening, next := d.opening(), d.next()
	d.said += vocab.Normalize(opening + " " + next)
	situation := d.situation(next)
	d.said += vocab.Normalize(situation)
	proof, tools := d.proof(situation != "")
	d.said += vocab.Normalize(strings.Join(proof, " "))
	if field := d.field(proof); field != "" {
		proof = append(proof, field)
	}
	skills := d.skills(tools)
	if len(proof) == 0 && skills == "" {
		proof = d.school()
	}
	d.said += vocab.Normalize(skills)
	extra := d.extra(len(proof))

	// Their own words on what they look for follow the opening. Where they work and what they did there belong together.
	work := append([]string{situation}, proof...)
	if d.pick("order", 3) == 0 && d.years {
		work = append([]string{skills}, work...)
	} else {
		work = append(work, skills)
	}
	switch {
	case next == "" && d.pick("first", 2) == 0:
		add(append([]string{opening}, work...)...)
		add(extra...)
	case len(extra) == 1:
		add(opening, next)
		add(append(work, extra...)...)
	default:
		add(opening, next)
		add(work...)
		add(extra...)
	}
	if len(proof) == 0 && skills == "" && next == "" && len(extra) == 0 {
		add(d.say("My CV is attached and shows what I have done so far.", "Mein Lebenslauf liegt bei und zeigt, was ich bisher gemacht habe."))
	}
	languages := speaks(d.k.Person, d.r, d.lang)
	if languages != "" {
		languages = upperFirst(languages) + "."
	}
	add(languages, d.terms(), d.write("closing", closings[d.lang], nil))

	greeting := d.greeting()
	body := paragraphs[0]
	if d.lang == prose.German && !d.r.Swiss { // the comma behind the greeting goes on with a small letter
		body = lowerStart(body)
	}
	paragraphs[0] = body
	text := greeting + "\n\n" + strings.Join(paragraphs, "\n\n") + "\n\n" + d.goodbye() + "\n" + d.k.name()
	l := Letter{Language: d.lang, Subject: d.subject(), Body: strings.TrimSpace(text)}
	if d.r.Swiss && d.lang == prose.German {
		l.Subject, l.Body = d.swissSpelling(l.Subject), d.swissSpelling(l.Body)
	}
	return l
}

var nounStart = regexp.MustCompile(`^(Sie|Ihre?|Ihnen|\d)\b`)

// lowerStart writes the first word small unless it is a noun, a name or an address; the openings begin with none of the first two.
func lowerStart(s string) string {
	if nounStart.MatchString(s) {
		return s
	}
	return lowerFirst(s)
}

// swissSpelling writes ss for ß except in names.
func (d *draft) swissSpelling(s string) string {
	names := []string{d.k.LastName, d.k.FirstName, inText(d.r.Company), d.r.Contact.Name}
	for _, w := range d.k.stations {
		names = append(names, shortName(w.Company))
	}
	s = strings.ReplaceAll(s, "ß", "ss")
	for _, n := range names {
		if strings.Contains(n, "ß") {
			s = strings.ReplaceAll(s, strings.ReplaceAll(n, "ß", "ss"), n)
		}
	}
	return s
}

func (d *draft) subject() string {
	role := d.r.Role.called(d.k.Person)
	s := d.say("Application: "+role, "Bewerbung: "+role)
	if d.r.Role.Person {
		s = d.say(s, "Bewerbung als "+role)
	}
	if d.r.Role.Detail != "" {
		s += ", " + d.r.Role.Detail
	}
	if d.r.Reference != "" {
		s += d.say(" (reference "+d.r.Reference+")", ", Kennziffer "+d.r.Reference)
	}
	return s
}

func (d *draft) greeting() string {
	comma := ","
	if d.r.Swiss && d.lang == prose.German {
		comma = "" // no comma, and the letter begins with a capital
	}
	name := d.r.Contact.Name
	last := name
	if d.r.Contact.Salutation != "" { // "Frau Seagar", but "Frau Dr. Seagar" and "Herr von Berg"
		title := ""
		if strings.Contains(name, "Dr. ") {
			title = "Dr. "
		}
		fields := strings.Fields(name)
		i := len(fields) - 1
		for i > 1 && unicode.IsLower([]rune(fields[i-1])[0]) {
			i--
		}
		if i >= 0 {
			last = title + strings.Join(fields[i:], " ")
		}
	}
	switch {
	case d.lang == prose.English && name == "":
		return "Dear hiring team,"
	case d.lang == prose.English && d.r.Contact.Salutation != "":
		return "Dear " + map[string]string{"ms": "Ms ", "mr": "Mr "}[d.r.Contact.Salutation] + last + ","
	case d.lang == prose.English:
		return "Dear " + name + ","
	case d.r.Informal && name != "":
		return "Hallo " + map[bool]string{true: map[string]string{"ms": "Frau ", "mr": "Herr "}[d.r.Contact.Salutation] + last, false: name}[!strings.Contains(name, " ")] + comma
	case d.r.Informal:
		return "Hallo zusammen" + comma
	case d.r.Contact.Salutation == "ms":
		return "Sehr geehrte Frau " + last + comma
	case d.r.Contact.Salutation == "mr":
		return "Sehr geehrter Herr " + last + comma
	case name != "":
		return "Guten Tag " + name + comma
	}
	return "Sehr geehrte Damen und Herren" + comma
}

func (d *draft) goodbye() string {
	switch {
	case d.lang == prose.English:
		return "Kind regards"
	case d.r.Swiss:
		return "Freundliche Grüsse"
	case d.r.Informal:
		return "Viele Grüße"
	}
	return "Mit freundlichen Grüßen"
}

func (d *draft) opening() string {
	if s := d.write("opening", openings[d.lang], nil); s != "" {
		return s
	}
	return d.write("opening", plainOpenings[d.lang], nil)
}

// wantedRx is the sentence that only names the titles they look for (profile.DraftStories).
var wantedRx = regexp.MustCompile(`^(I am looking for a position as|Ich suche eine Stelle als) [^.]*\.?$`)

// next is their own text on what they look for.
func (d *draft) next() string {
	for _, s := range d.k.Stories {
		if s.Topic == "next" && s.Language == d.lang {
			sentences := slices.DeleteFunc(prose.Sentences(s.Text), wantedRx.MatchString) // the letter says itself which position it is for
			return flat(prose.Limit{Words: 65, Sentences: 4}.Fit(strings.Join(sentences, " ")))
		}
	}
	return ""
}

// flat takes the dashes and line breaks out of a text of theirs.
func flat(s string) string {
	return strings.Join(strings.Fields(dashRx.ReplaceAllString(rangeRx.ReplaceAllString(s, "$1-$2"), ", ")), " ")
}

// situation is where they work or worked last, unless their own text says so.
func (d *draft) situation(next string) string {
	if e := d.values["employer"]; e == "" || strings.Contains(next, e) {
		return ""
	}
	if y := d.values["years"]; y != "" && strings.Contains(d.said, " "+strings.TrimSpace(vocab.Normalize(y))+" ") {
		d.values["years"] = "" // the opening said it
	}
	return d.write("situation", situations[d.lang], nil)
}

// proof are up to two sentences on what they did, chosen by what the posting asks for. tools reports that no line of the CV
// can be said in the language of the letter, so that they only name what they worked with.
func (d *draft) proof(justNamed bool) (out []string, tools bool) {
	type option struct {
		w     work
		c     claim
		needs map[string]float64
		base  float64
	}
	var options []option
	for _, w := range d.k.works {
		s := d.k.stations[w.station]
		c, ok := say(w.text, d.lang, s.Current)
		if !ok || s.Company == "" || strings.Contains(d.said, strings.TrimSpace(vocab.Normalize(c.rest+c.duty))) {
			continue
		}
		o := option{w: w, c: c, needs: map[string]float64{}, base: -0.9 * float64(w.station)}
		if resultRx.MatchString(w.text) {
			o.base += 1.2
		}
		if n := len(strings.Fields(c.rest + c.duty)); n < 6 {
			o.base -= 1
		}
		if c.duty != "" {
			o.base -= 0.3
		}
		for _, r := range d.r.Wants {
			if r.Kind == KindSkill && slices.Contains(w.skills, r.skill) || r.Kind == KindTopic && w.topics[r.Key] {
				o.needs[r.Kind+r.Key] = r.weight
				if r.Name != "" && strings.Contains(d.said, vocab.Normalize(r.Name)) {
					o.needs[r.Kind+r.Key] *= 0.4 // they named it above
				}
			}
		}
		options = append(options, o)
	}
	var chosen []option
	covered := map[string]bool{}
	for len(chosen) < 2 && len(options) > 0 {
		score := func(o option) float64 {
			s := o.base
			for key, w := range o.needs {
				if covered[key] {
					w *= 0.2
				}
				s += w
			}
			return s
		}
		best := 0
		for i := range options {
			if score(options[i]) > score(options[best]) {
				best = i
			}
		}
		o := options[best]
		if score(o) < 0.5 && len(chosen) > 0 {
			break
		}
		for key := range o.needs {
			covered[key] = true
		}
		chosen, options = append(chosen, o), slices.Delete(options, best, best+1)
	}
	if len(chosen) == 0 {
		return d.tools(justNamed), true
	}
	slices.SortStableFunc(chosen, func(a, b option) int { return cmp.Compare(a.w.station, b.w.station) })
	for i, o := range chosen {
		out = append(out, o.c.sentence(d.lead(o.w.station, i, chosen[0].w.station, justNamed), d.lang))
	}
	return out, false
}

// lead is how the i-th sentence of proof names its station.
func (d *draft) lead(station, i, before int, justNamed bool) lead {
	s := d.k.stations[station]
	employer := inText(shortName(s.Company))
	at := d.say("at "+employer, prose.Bei(employer))
	switch {
	case i > 0 && station == before:
		if d.pick("same", 2) == 0 && (station != 0 || !justNamed) {
			return lead{front: d.say("in the same role", "dort")}
		}
		return lead{front: d.say("", "außerdem"), also: d.lang == prose.English}
	case i == 0 && station == 0 && justNamed:
		return lead{front: d.say("there", "dort")}
	case i == 0 && station > 0:
		if d.lang == prose.German {
			return lead{front: "davor", at: at}
		}
		return lead{at: "before that, " + at}
	}
	title := titleIn(s.Title, d.lang)
	switch v := d.pick("lead"+strconv.Itoa(i), 3); {
	case v == 0 && title != "" && title != d.values["title"] && len(strings.Fields(title)) <= 4:
		return lead{at: d.say("as "+article(title)+title+" ", "als "+title+" ") + at}
	case v == 1 && i > 0:
		if d.lang == prose.German {
			return lead{front: "davor", at: at}
		}
		return lead{at: "before that, " + at}
	}
	return lead{at: at}
}

// field says that they know the business the posting is about, where their work does not show it already.
func (d *draft) field(proof []string) string {
	shown := topicNames(strings.Join(proof, " "))
	for _, r := range d.r.Wants {
		if r.Kind != KindTopic || r.lines < 2 || r.weight < 1.5 || shown[r.Key] || !slices.ContainsFunc(topics, func(t topic) bool { return t.key == r.Key && t.field }) {
			continue
		}
		for i, s := range d.k.stations[:min(len(d.k.stations), 3)] {
			if s.Company == "" || !topicNames(s.Company + " " + s.Title)[r.Key] && !slices.ContainsFunc(d.k.works, func(w work) bool { return w.station == i && w.topics[r.Key] }) {
				continue
			}
			employer := inText(shortName(s.Company))
			name := TopicName(r.Key, d.lang)
			return d.write("field", fields[d.lang], map[string]string{"field": d.say(lowerFirst(name), name), "there": d.say("at "+employer, prose.Bei(employer))})
		}
	}
	return ""
}

// tools says what they worked with where no line of the CV can be said in the language of the letter.
func (d *draft) tools(justNamed bool) []string {
	var out []string
	used, present := map[string]bool{}, false
	for i, s := range d.k.stations[:min(len(d.k.stations), 3)] {
		if len(out) == 2 || s.Company == "" {
			break
		}
		var names []string
		text := s.Title + "\n" + strings.Join(s.Lines, "\n")
		for _, t := range d.asked(false) {
			if len(names) < 4 && !used[t.norm] && d.k.says(text, vocab.Normalize(text), t) {
				names, used[t.norm] = append(names, t.name), true
			}
		}
		if len(names) == 0 {
			continue
		}
		present = present || i == 0
		l := d.lead(i, len(out), -1, justNamed)
		list := prose.List(names, d.lang)
		c := claim{verb: d.say("use", "setze"), rest: d.say(list, list+" ein")}
		if !s.Current {
			c = claim{verb: d.say("worked", "habe"), rest: d.say("with "+list, "mit "+list+" gearbeitet")}
		}
		out = append(out, c.sentence(l, d.lang))
	}
	// "There" is the station named last, so what the present work is about goes right behind it.
	switch about := d.about(); {
	case about == "":
	case present:
		out = slices.Insert(out, 1, about)
	case justNamed:
		out = slices.Insert(out, 0, about)
	}
	return out
}

// about names the matters of their present or last position that the posting is about too.
func (d *draft) about() string {
	var names []string
	field := false
	for _, r := range d.r.Wants {
		if r.Kind != KindTopic || r.weight < 1 || len(names) == 3 || !plainTopics[r.Key] {
			continue
		}
		if slices.ContainsFunc(d.k.works, func(w work) bool { return w.station == 0 && w.topics[r.Key] }) {
			name := TopicName(r.Key, d.lang)
			if d.lang == prose.English {
				name = lowerFirst(name)
			}
			names = append(names, name)
			field = field || slices.ContainsFunc(topics, func(t topic) bool { return t.key == r.Key && t.field })
		}
	}
	if len(names) < 2 && !field {
		return ""
	}
	now := d.k.stations[0].Current
	list := prose.List(names, d.lang)
	if d.lang == prose.German {
		return map[bool]string{true: "Es geht dort um ", false: "Es ging dort um "}[now] + list + "."
	}
	return map[bool]string{true: "The work there is about ", false: "The work there was about "}[now] + list + "."
}

// plainTopics can be named without the line they come from and still be true.
var plainTopics = set("payments banking insurance ecommerce health logistics energy telecom travel media education apis monitoring migration automation testing documentation support networks backup data")

// asked are the skills of theirs the posting names, the most important first; with only those that say something about a job
// when there are enough of them.
func (d *draft) asked(literal bool) []term {
	type scored struct {
		term
		weight float64
	}
	var out []scored
	for _, t := range d.k.terms {
		if !spoken(t.name) {
			continue
		}
		s := scored{term: t}
		for _, r := range d.r.Wants {
			if r.Kind == KindSkill && slices.Contains(t.skills, r.skill) {
				s.weight = max(s.weight, r.weight)
			}
		}
		named := d.k.says(d.text, d.norm, t)
		if named && len(t.skills) == 0 {
			s.weight = 1.5
		}
		if named || !literal && s.weight > 0 {
			out = append(out, s)
		}
	}
	slices.SortStableFunc(out, func(a, b scored) int { return cmp.Compare(b.weight, a.weight) })
	strong := slices.DeleteFunc(slices.Clone(out), func(s scored) bool {
		return s.weight < 1 || slices.ContainsFunc(s.skills, func(i int) bool { return soft[vocab.Skills[i].Name] })
	})
	if len(strong) >= 1 {
		out = strong
	}
	terms := make([]term, len(out))
	for i, s := range out {
		terms[i] = s.term
	}
	return terms
}

// soft are skills everybody in the trade has.
var soft = map[string]bool{"Git": true, "Jira": true, "Agile": true, "HTML": true, "CSS": true, "Excel": true, "REST": true, "Unit testing": true}

func (d *draft) mentions(t term) bool { return strings.Contains(d.said, " "+t.norm+" ") }

// skills says how long they have worked with what the posting names, and what else of it they know.
func (d *draft) skills(tools bool) string {
	asked := slices.DeleteFunc(d.asked(true), func(t term) bool { return tools && d.mentions(t) })
	var long, used, listed []term
	for _, t := range asked {
		switch {
		case t.years >= 2 && len(long) < 2 && t.last >= 0:
			long = append(long, t)
		case d.mentions(t):
		case t.last >= 0:
			used = append(used, t)
		default:
			listed = append(listed, t)
		}
	}
	var out []string
	extra := map[string]string{}
	if d.years = len(long) > 0; d.years {
		extra["A"], extra["n"] = long[0].name, number(long[0].years, d.lang)
		now := long[0].steady
		if len(long) > 1 {
			now = now && long[1].steady
			if long[0].years == long[1].years {
				extra["A"], extra["?one"] = prose.List([]string{long[0].name, long[1].name}, d.lang), yes
			} else {
				extra["B"], extra["m"] = long[1].name, number(long[1].years, d.lang)
			}
		} else {
			extra["?one"] = yes
		}
		extra[map[bool]string{true: "?steady", false: "?before"}[now]] = yes
		out = append(out, d.write("long", longs[d.lang], extra))
	}
	name := func(ts []term, n int) string {
		var names []string
		for _, t := range ts[:min(len(ts), n)] {
			names = append(names, t.name)
		}
		return prose.List(names, d.lang)
	}
	more := map[string]string{"used": name(used, 3)}
	if len(used) == 0 {
		more["listed"] = name(listed, 3)
	}
	if more["used"] != "" && len(used) == 1 || more["listed"] != "" && len(listed) == 1 {
		more["?single"] = yes
	} else {
		more["?several"] = yes
	}
	if len(out) == 0 {
		more["?first"] = yes
	} else {
		more["?then"] = yes
	}
	out = append(out, d.write("more", mores[d.lang], more))
	return strings.TrimSpace(strings.Join(out, " "))
}

// school is what somebody without a line of work can say.
func (d *draft) school() []string {
	for _, s := range d.k.Education {
		what := strings.TrimSpace(s.Degree + " " + s.Field)
		if strings.Contains(strings.ToLower(s.Degree), strings.ToLower(s.Field)) {
			what = s.Degree
		}
		if what == "" || s.Institution == "" || unfinishedRx.MatchString(what) {
			continue
		}
		training := trainingRx.MatchString(vocab.Normalize(what))
		extra := map[string]string{"what": what, "school": s.Institution}
		extra[map[bool]string{true: "?training", false: "?study"}[training]] = yes
		if end, ok := monthOf(s.End); s.Current || ok && end > d.now.Year()*12+int(d.now.Month())-1 {
			extra["?still"] = yes
		} else if ok {
			extra["end"] = strconv.Itoa(end / 12)
		}
		if out := d.write("school", schools[d.lang], extra); out != "" {
			return []string{out}
		}
	}
	return nil
}

// unfinishedRx marks studies or a training without a degree.
var unfinishedRx = regexp.MustCompile(`(?i)ohne abschluss|abgebrochen|nicht abgeschlossen|(not|never) (completed|finished)|no degree|without (a )?degree|unfinished|incomplete|dropped out`)

var aiRx = words(`copilot|claude code|cursor|(ai|ki|genai) (tools?|werkzeuge\w*|assist\w+|coding|assistenten|fluency|kompetenz)|ai native|ai first|ai assisted|chatgpt`)

// extra are facts that round a letter off: one of their stories and a certificate the posting asks for.
func (d *draft) extra(proofs int) []string {
	var out []string
	if s := d.story(proofs); s != "" {
		out = append(out, s)
	}
	for _, p := range d.points {
		if p.Requirement.Kind == KindCertificate && p.Have {
			out = append(out, d.write("certificate", certificates[d.lang], map[string]string{"certificate": p.Evidence.Text}))
			break
		}
	}
	return out
}

// story takes one or two sentences of a story the posting gives a reason for.
func (d *draft) story(proofs int) string {
	asks := func(keys ...string) bool {
		return slices.ContainsFunc(d.r.Wants, func(r Requirement) bool { return r.Kind == KindTopic && r.weight >= 1 && slices.Contains(keys, r.Key) })
	}
	var order []string
	if aiRx.MatchString(d.norm) {
		order = append(order, "ai")
	}
	if asks("mentoring", "leading", "agile", "reviews") {
		order = append(order, "team")
	}
	if proofs < 2 {
		order = append(order, "proud", "problem")
	}
	if words(`junior|graduate|trainee|werkstudent\w*|intern|working student`).MatchString(vocab.Normalize(d.r.Role.Name)) {
		order = append(order, "learn")
	}
	for _, topic := range order {
		for _, s := range d.k.Stories {
			if s.Topic != topic || s.Language != d.lang {
				continue
			}
			var kept []string
			for _, one := range prose.Sentences(flat(prose.Limit{Words: 45, Sentences: 2}.Fit(s.Text))) {
				if n := strings.TrimSpace(vocab.Normalize(one)); !overlaps(d.said, n) {
					kept = append(kept, one)
				}
			}
			if len(kept) > 0 && !pointsBackRx.MatchString(kept[0]) {
				return strings.Join(kept, " ")
			}
		}
	}
	return ""
}

var pointsBackRx = regexp.MustCompile(`^(This|That|These|It|Darauf|Das|Dies\w*|Dabei|Damit|Es)\b`)

// overlaps reports a sentence the letter has said already: most of its longer words are there.
func overlaps(said, sentence string) bool {
	n, have := 0, 0
	for w := range strings.FieldsSeq(sentence) {
		if len(w) >= 5 || strings.ContainsAny(w, "0123456789") {
			n++
			if strings.Contains(said, " "+w+" ") {
				have++
			}
		}
	}
	return n > 0 && have*10 >= n*6
}

// terms answers what the posting wants to read in a letter: the start and the pay.
func (d *draft) terms() string {
	var parts []string
	if d.r.AsksStart {
		if s := startSentence(d.k.Person, d.lang, d.now); s != "" {
			parts = append(parts, s)
		}
	}
	if d.r.AsksPay {
		if s := paySentence(d.k.Person, d.r, d.lang); s != "" {
			parts = append(parts, s)
		}
	}
	if len(parts) == 0 {
		return ""
	}
	return upperFirst(prose.List(parts, d.lang)) + "."
}
