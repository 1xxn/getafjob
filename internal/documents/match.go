package documents

import (
	"cmp"
	"math"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/1xxn/getafjob/internal/platform/career"
	"github.com/1xxn/getafjob/internal/platform/vocab"
)

// Kinds of requirements.
const (
	KindSkill       = "skill"       // Key and Name: the technology
	KindTopic       = "topic"       // Key: a field of work or a duty, Name is empty (TopicName)
	KindYears       = "years"       // Years of experience
	KindLanguage    = "language"    // Key: de, en ...; Level: A1 to C2 or empty
	KindDegree      = "degree"      // Key: study, training or any
	KindCertificate = "certificate" // Name
)

// Requirement is something a posting asks for.
type Requirement struct {
	Kind, Key, Name string
	Must            bool // false: only a wish
	Years           int
	Level           string
	Line            string // the line of the posting that says it

	weight float64
	lines  int // how many lines say it
	skill  int // index in vocab.Skills, -1 for none
}

// Evidence is what the profile says about a requirement.
type Evidence struct {
	Text           string // the line of the CV, the degree, the certificate or the level
	Company, Title string // the station the line is from
	Years          int    // full years of work with it, 0 when not known
}

// Point is a requirement with the evidence for it.
type Point struct {
	Requirement Requirement
	Evidence    Evidence
	Have        bool
}

// ambiguous are technologies whose names are words of everyday English or German. They count only as they are written, with a
// capital and not as the first word of a sentence that goes on with a verb.
var ambiguous = map[string]*regexp.Regexp{
	"Go":               regexp.MustCompile(`\bGolang\b|(?i:\bgolang\b)|(?:^|[^\p{L}])Go(?:$|[,;/)(.]|\s+(?:und|and|or|oder|\(|&|[A-Z]|services?|developer|engineer|code|in der|programming|is |ist |for ))`),
	"Rust":             regexp.MustCompile(`\bRust\b`),
	"Swift":            regexp.MustCompile(`\bSwift(UI)?\b`),
	"Spark":            regexp.MustCompile(`\bSpark\b|PySpark|pyspark`),
	"Excel":            regexp.MustCompile(`\bExcel\b(?:$|[^ ]| [^aio])|\bVBA\b`),
	"React":            regexp.MustCompile(`\bReact(JS|\.js)?\b|\breactjs\b|\bRedux\b`),
	"Helm":             regexp.MustCompile(`\bHelm\b`),
	"Flutter":          regexp.MustCompile(`\bFlutter\b`),
	"Agile":            regexp.MustCompile(`(?i)\bscrum\b|\bagil\w*\b|\bkanban\b|\bSAFe\b`),
	"Accessibility":    regexp.MustCompile(`(?i)accessibility|barrierefrei|wcag|a11y|bitv`),
	"LLM":              regexp.MustCompile(`\bLLMs?\b|(?i:large language models?|langchain|hugging ?face)|\bRAG\b`),
	"SIEM":             regexp.MustCompile(`\bSIEM\b|\bSOC\b|QRadar`),
	"Networking":       regexp.MustCompile(`(?i)tcp/ip|netzwerktechnik|\bdns\b|\bvpn\b|\bbgp\b|\bospf\b|\bvlans?\b|cisco|juniper|network(ing)? (protocols?|engineer|infrastructure)`),
	"Grafana":          regexp.MustCompile(`\bGrafana\b|\bLoki\b|\bMimir\b`),
	"Istio":            regexp.MustCompile(`\bIstio\b|\bLinkerd\b|(?i:service mesh)|\bEnvoy\b`),
	"Game development": regexp.MustCompile(`(?i)game (development|engine)|spieleentwicklung|\bUnity\b|unreal|godot`),
	"CMS":              regexp.MustCompile(`(?i)typo3|contentful|strapi|drupal|headless cms`),
	"Puppet":           regexp.MustCompile(`\bPuppet\b`),
	"Hetzner":          regexp.MustCompile(`(?i)\bhetzner\b|\bionos\b|\bstackit\b|open telekom cloud`),
	"dbt":              regexp.MustCompile(`\bdbt\b`),
	"Zig":              regexp.MustCompile(`\bZig\b`),
	"Dart":             regexp.MustCompile(`\bDart\b`),
	"Snowflake":        regexp.MustCompile(`\bSnowflake\b`),
	"Express":          regexp.MustCompile(`(?i)express\.?js`),
	"Kafka":            regexp.MustCompile(`(?i)\bkafka\b`),
}

// skillNorms are the names of vocab.Skills as normalized text.
var skillNorms = func() []string {
	out := make([]string, len(vocab.Skills))
	for i, s := range vocab.Skills {
		out[i] = vocab.Normalize(s.Name)
	}
	return out
}()

// skillsIn are the technologies a text names, by their index in vocab.Skills.
func skillsIn(text, norm string) []int {
	var out []int
	for i, n := range vocab.SkillCounts(norm) {
		if n == 0 {
			continue
		}
		if rx := ambiguous[vocab.Skills[i].Name]; rx != nil && !rx.MatchString(text) {
			continue
		}
		out = append(out, i)
	}
	return out
}

// commonTopics stand in most postings, so that they say little about the one at hand.
var commonTopics = set("mentoring reviews documentation agile on_call customers testing reports requirements compliance budget backend cloud")

var perkRx = words(`benefits?|pension|allowance|dental|coverage|leave|zuschuss\w*|altersvorsorge|budgets?|discounts?|rabatte?|perks|jobrad|unfallversicherung|krankenversicherung|bereitschaft|reisebereitschaft|willingness`)

var sectionWeight = map[section]float64{secIntro: 0.4, secTasks: 2, secMust: 3, secWish: 1.2, secOffer: 0.1, secApply: 0}

// wants reads the requirements of a posting, the heaviest first within each kind.
func wants(p Posting, ls []line) []Requirement {
	byKey := map[string]*Requirement{}
	var order []string
	add := func(r Requirement, l line, w float64) {
		id := r.Kind + ":" + r.Key
		have, ok := byKey[id]
		if !ok {
			r.lines = 1
			r.Line, r.weight, r.Must = l.text, w, !l.wish && (l.sec == secMust || l.sec == secTasks)
			byKey[id], order = &r, append(order, id)
			return
		}
		if must := !l.wish && (l.sec == secMust || l.sec == secTasks); must && !have.Must || have.Line == p.Title {
			have.Line, have.Must = l.text, must || have.Must
		}
		have.lines++
		have.weight = max(have.weight, w) + 0.25*min(have.weight, w)
	}
	title := line{text: p.Title, norm: vocab.Normalize(p.Title), sec: secMust}
	for n, l := range append([]line{title}, ls...) {
		w := sectionWeight[l.sec]
		if n == 0 {
			w = 8
		} else if l.wish {
			w = min(w, sectionWeight[secWish])
		}
		if w == 0 {
			continue
		}
		for _, i := range skillsIn(l.text, l.norm) {
			s := vocab.Skills[i]
			add(Requirement{Kind: KindSkill, Key: s.Name, Name: s.Name, skill: i}, l, w*[]float64{1, 0.6, 1, 1.2}[s.Weight])
		}
		for _, t := range topics {
			if t.rx.MatchString(l.norm) {
				if t.field && (l.sec == secOffer || l.sec == secApply || perkRx.MatchString(l.norm)) {
					continue // health care and travel are also what employers offer
				}
				tw := w * 0.5
				if t.field && l.sec == secIntro {
					tw = 1.5 // the business is what the introduction is about
				}
				if n > 0 && commonTopics[t.key] {
					tw *= 0.4
				}
				add(Requirement{Kind: KindTopic, Key: t.key, skill: -1}, l, tw)
			}
		}
		if n == 0 || l.sec != secMust && l.sec != secWish && l.sec != secTasks {
			continue
		}
		if y := yearsIn(l.norm); y > 0 {
			if have := byKey[KindYears+":"]; have == nil || !have.Must || l.wish {
				add(Requirement{Kind: KindYears, Years: y, skill: -1}, l, w)
			}
		}
		for _, r := range languagesIn(l) {
			add(r, l, w)
		}
		if d := degreeIn(l); d != "" {
			if _, ok := byKey[KindDegree+":"]; !ok {
				add(Requirement{Kind: KindDegree, Name: d, skill: -1}, l, w)
			}
		}
		for _, m := range certificateRx.FindAllString(l.text, -1) {
			add(Requirement{Kind: KindCertificate, Key: strings.ToUpper(m), Name: m, skill: -1}, l, w)
		}
	}
	out := make([]Requirement, 0, len(order))
	for _, id := range order {
		out = append(out, *byKey[id])
	}
	slices.SortStableFunc(out, func(a, b Requirement) int { return cmp.Compare(b.weight, a.weight) })
	return out
}

var (
	yearsRx       = regexp.MustCompile(` (\d{1,2})(?: \d{1,2})? (?:or more |und mehr |plus )?(?:years?|yrs|jahren?)(?: |$)`)
	certificateRx = regexp.MustCompile(`\b(CKAD?|CKS|CCNA|CCNP|CISSP|CISM|CISA|CEH|OSCP|ITIL|PMP|PRINCE2|PSM(?: I{1,3})?|CSM|CSPO|PSPO|ISTQB|LPIC(?:-\d)?|RHCE|RHCSA|TOGAF|A[ZPID]-\d{3})\b`)
	degreeRx      = words(`studium|hochschulstudium|studienabschluss|hochschulabschluss|degree|bachelor\w*|bsc|msc|diplom|universitaetsabschluss`)
	trainingRx    = words(`(berufs)?ausbildung|fachinformatiker\w*|apprenticeship|vocational training|lehre|lehrabschluss|vergleichbare\w* (ausbildung|qualifikation\w*|kenntnisse|abschluss)|aehnliche\w* (ausbildung|qualifikation)`)
	softDegreeRx  = words(`or (equivalent|comparable|similar)|equivalent (experience|practical)|oder (eine )?(vergleichbar\w*|aequivalent\w*|aehnlich\w*|entsprechend\w*)|alternativ|quereinsteiger\w*`)
)

func yearsIn(norm string) int {
	if m := yearsRx.FindStringSubmatch(norm); m != nil && words(`experience|erfahrung\w*|berufserfahrung|praxis|as an?|in an?|als|working|hands on`).MatchString(norm) {
		if n, _ := strconv.Atoi(m[1]); n > 0 && n <= 20 {
			return n
		}
	}
	return 0
}

// Values of a degree requirement.
const (
	degreeStudy    = "study"
	degreeTraining = "training"
	degreeAny      = "any"
)

func degreeIn(l line) string {
	study, training := degreeRx.MatchString(l.norm), trainingRx.MatchString(l.norm)
	switch {
	case study && (training || softDegreeRx.MatchString(l.norm)):
		return degreeAny
	case study:
		return degreeStudy
	case training:
		return degreeTraining
	}
	return ""
}

var languageNames = []struct {
	key, en, de string
	rx          *regexp.Regexp
}{
	{"de", "German", "Deutsch", words(`german|deutsch|deutschkenntnisse|deutsche[rn]?|deutsch\w*kenntnisse`)},
	{"en", "English", "Englisch", words(`english|englisch|englischkenntnisse|englische[rn]?|englisch\w*kenntnisse`)},
	{"fr", "French", "Französisch", words(`french|franzoesisch\w*`)},
	{"it", "Italian", "Italienisch", words(`italian|italienisch\w*`)},
	{"es", "Spanish", "Spanisch", words(`spanish|spanisch\w*`)},
	{"nl", "Dutch", "Niederländisch", words(`dutch|niederlaendisch\w*`)},
	{"pl", "Polish", "Polnisch", words(`polish|polnisch\w*`)},
}

var (
	speakRx = words(`\w*kenntnisse\w*|fluen(t|cy)|level|niveau|spoken|written|proficien(t|cy)|speak\w*|sprachen?|sprichst|sprechen|wort und schrift|[abc][12]|native|muttersprach\w*|verhandlungssicher\w*|fliessend\w*|command of|language skills?|communicat\w*|sicher\w*`)
	levelRx = regexp.MustCompile(` ([abc][12]) `)
)

func languagesIn(l line) []Requirement {
	if !speakRx.MatchString(l.norm) {
		return nil
	}
	level := ""
	switch m := levelRx.FindStringSubmatch(l.norm); {
	case m != nil:
		level = strings.ToUpper(m[1])
	case words(`native|muttersprach\w*`).MatchString(l.norm):
		level = "C2"
	case words(`fluen\w+|fliessend\w*|verhandlungssicher\w*|sehr gute\w*|excellent|proficien\w+|hervorragende\w*|ausgezeichnete\w*|stilsicher\w*`).MatchString(l.norm):
		level = "C1"
	case words(`good|strong|gute\w*|sicher\w*|solide\w*`).MatchString(l.norm):
		level = "B2"
	}
	var out []Requirement
	for _, n := range languageNames {
		if n.rx.MatchString(l.norm) {
			out = append(out, Requirement{Kind: KindLanguage, Key: n.key, Name: n.en, Level: level, skill: -1})
		}
	}
	return out
}

// levelOf is a level from 1 (A1) to 6 (C2); 0 for words that say none.
func levelOf(s string) int {
	n := vocab.Normalize(s)
	if m := levelRx.FindStringSubmatch(n); m != nil {
		return int(m[1][0]-'a')*2 + int(m[1][1]-'0')
	}
	for _, x := range []struct {
		rx *regexp.Regexp
		n  int
	}{{words(`native\w*|muttersprach\w*|mother tongue|bilingual|zweisprachig`), 6}, {words(`fluent\w*|fliessend\w*|verhandlungssicher\w*|proficient|business|sehr gut\w*|very good|advanced|full professional`), 5},
		{words(`good|gut\w*|upper intermediate|professional`), 4}, {words(`intermediate|mittel\w*|konversation\w*|conversational`), 3}, {words(`basic\w*|grund\w*|beginner|anfaenger`), 1}} {
		if x.rx.MatchString(n) {
			return x.n
		}
	}
	return 0
}

// term is a skill as the person writes it.
type term struct {
	name, norm string
	skills     []int
	years      int
	last       int  // index of the latest station that names it, -1 for none
	steady     bool // in use since the first of these years without a gap
}

// work is a line of a station with what it names.
type work struct {
	text, norm string
	station    int
	skills     []int
	topics     map[string]bool
}

// known is a person with everything their profile names, ready to be compared with many postings.
type known struct {
	Person
	stations []Station
	terms    []term
	works    []work
	total    int // full years of work
}

func know(p Person, now time.Time) *known {
	k := &known{Person: p, stations: p.byDate()}
	spans := make([]span, len(k.stations))
	dated := make([]bool, len(k.stations))
	positions := make([]career.Position, len(k.stations))
	texts, norms := make([]string, len(k.stations)), make([]string, len(k.stations))
	for i, s := range k.stations {
		spans[i], dated[i] = s.span(now)
		positions[i] = career.Position{Title: s.Title, Start: s.Start, End: s.End, Current: s.Current}
		texts[i] = s.Title + "\n" + strings.Join(s.Lines, "\n")
		norms[i] = vocab.Normalize(texts[i])
		for _, l := range s.Lines {
			n := vocab.Normalize(l)
			k.works = append(k.works, work{text: l, norm: n, station: i, skills: skillsIn(l, n), topics: topicNames(l)})
		}
	}
	if k.total, _ = career.Years(positions, now); wholeRx.MatchString(p.YearsTotal) {
		k.total, _ = strconv.Atoi(wholeRx.FindString(p.YearsTotal))
	}
	add := func(name string) {
		norm := strings.TrimSpace(vocab.Normalize(name))
		if norm == "" || slices.ContainsFunc(k.terms, func(t term) bool { return t.norm == norm }) {
			return
		}
		t := term{name: strings.TrimSpace(name), norm: norm, last: -1, skills: skillsNamed(name)}
		var used []span
		for i, text := range texts {
			if !k.says(text, norms[i], t) {
				continue
			}
			if t.last < 0 {
				t.last, t.steady = i, k.stations[i].Current && dated[i]
			}
			if dated[i] && career.Professional(k.stations[i].Title) && !k.started(k.stations[i], t) {
				used = append(used, spans[i])
			}
		}
		if t.years = years(used); len(used) > 0 {
			t.steady = t.steady && t.years == years([]span{{slices.MinFunc(used, func(a, b span) int { return a.from - b.from }).from, now.Year()*12 + int(now.Month())}})
		}
		if n, ok := p.SkillYears[name]; ok {
			t.years, t.steady = n, false
		}
		k.terms = append(k.terms, t)
	}
	for _, s := range p.Skills {
		add(s)
	}
	for _, w := range k.works { // named in a line but not in the list
		for _, i := range w.skills {
			name := vocab.Skills[i].Name
			if vocab.Skills[i].Weight > 1 && strings.Contains(w.norm, skillNorms[i]) && !slices.ContainsFunc(k.terms, func(t term) bool { return slices.Contains(t.skills, i) }) {
				add(name)
			}
		}
	}
	return k
}

var (
	wholeRx = regexp.MustCompile(`\d{1,2}`)
	// newRx is a line about bringing something in: before that they did not work with it there.
	newRx = regexp.MustCompile(`(?i)\b(introduc\w+|adopt\w+|switched|moved|migrat\w+|umgestellt|umstieg|umstellung|eingeführt|einführung|migration|migriert)\b`)
)

// started reports a station where every line that names the term tells how it came in, so that its years do not count.
func (k *known) started(s Station, t term) bool {
	brought := false
	for _, l := range append([]string{s.Title}, s.Lines...) {
		if k.says(l, vocab.Normalize(l), t) {
			if !newRx.MatchString(l) {
				return false
			}
			brought = true
		}
	}
	return brought
}

// skillsNamed are the technologies a name in a list of skills stands for; there, unlike in prose, "Go" is the language.
func skillsNamed(name string) []int {
	n := vocab.Normalize(name)
	var out []int
	for i, c := range vocab.SkillCounts(n) {
		if c > 0 || n == skillNorms[i] {
			out = append(out, i)
		}
	}
	return out
}

// says reports a text that names the term itself, not a relative of it.
func (k *known) says(text, norm string, t term) bool {
	if !strings.Contains(norm, " "+t.norm+" ") {
		return len(t.skills) == 1 && strings.Contains(norm, skillNorms[t.skills[0]]) && slices.Contains(skillsIn(text, norm), t.skills[0])
	}
	if len(t.skills) == 1 && ambiguous[vocab.Skills[t.skills[0]].Name] != nil {
		return slices.Contains(skillsIn(text, norm), t.skills[0])
	}
	return true
}

// Match compares a posting with a person: every requirement the reader found, the most important first.
func Match(posting Posting, person Person, now time.Time) []Point {
	return know(person, now).match(Read(posting))
}

func (k *known) match(r Reading) []Point {
	out := make([]Point, 0, len(r.Wants))
	for _, w := range r.Wants {
		p := Point{Requirement: w}
		switch w.Kind {
		case KindSkill:
			for _, t := range k.terms {
				if slices.Contains(t.skills, w.skill) && (!p.Have || t.years > p.Evidence.Years) {
					p.Have, p.Requirement.Name = true, cmp.Or(map[bool]string{true: t.name}[strings.EqualFold(t.norm, strings.TrimSpace(vocab.Normalize(w.Name)))], w.Name)
					p.Evidence = Evidence{Text: t.name, Years: t.years}
				}
			}
			if x := k.best(func(x work) bool { return slices.Contains(x.skills, w.skill) }); x != nil {
				p.Have = true
				p.Evidence = k.from(*x, p.Evidence.Years)
			}
		case KindTopic:
			if x := k.best(func(x work) bool { return x.topics[w.Key] }); x != nil {
				p.Have, p.Evidence = true, k.from(*x, 0)
			}
		case KindYears:
			p.Have, p.Evidence.Years = k.total >= w.Years, k.total
		case KindLanguage:
			for _, l := range k.Languages {
				if languageKey(l.Name) == w.Key {
					p.Have, p.Evidence.Text = levelOf(l.Level) == 0 || levelOf(l.Level) >= levelOf(w.Level), strings.TrimSpace(l.Name+" "+l.Level)
				}
			}
		case KindDegree:
			for _, s := range k.Education {
				study := degreeRx.MatchString(vocab.Normalize(s.Degree)) || rx(`(?i)\b[bm]\.? ?(sc|eng|a)\b|master|magister|dr\.|ph\.? ?d`).MatchString(s.Degree)
				if s.Degree != "" && !p.Have && (study || w.Name != degreeStudy) {
					p.Have, p.Evidence.Text = true, strings.TrimSpace(s.Degree+" "+s.Field)+", "+s.Institution
				}
			}
		case KindCertificate:
			for _, c := range k.Certificates {
				if strings.Contains(vocab.Normalize(c), vocab.Normalize(w.Name)) {
					p.Have, p.Evidence.Text = true, c
				}
			}
		}
		out = append(out, p)
	}
	return out
}

// best is the line that shows something best: of the latest station, with a result in numbers before others.
func (k *known) best(ok func(work) bool) *work {
	var out *work
	score := func(w work) float64 {
		s := -1.5 * float64(w.station)
		if resultRx.MatchString(w.text) {
			s++
		}
		return s + math.Min(float64(len(w.skills)), 3)/4
	}
	for i, w := range k.works {
		if ok(w) && (out == nil || score(w) > score(*out)) {
			out = &k.works[i]
		}
	}
	return out
}

func (k *known) from(w work, years int) Evidence {
	s := k.stations[w.station]
	return Evidence{Text: w.text, Company: s.Company, Title: s.Title, Years: years}
}

var resultRx = regexp.MustCompile(`\d`)

func languageKey(name string) string {
	n := vocab.Normalize(name)
	for _, l := range languageNames {
		if l.rx.MatchString(n) {
			return l.key
		}
	}
	return strings.TrimSpace(n)
}

// TopicName is the name of a topic requirement in a language.
func TopicName(key, language string) string {
	for _, t := range topics {
		if t.key == key {
			if language == "de" {
				return t.de
			}
			return t.en
		}
	}
	return key
}
