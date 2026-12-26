package cvimport

import (
	"regexp"
	"slices"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/1xxn/getafjob/internal/platform/vocab"
	"github.com/1xxn/getafjob/internal/profile"
)

// Skill is a technology or method the CV names.
type Skill struct {
	Name     string
	Level    string // as written: "Experte", "advanced"; empty when the CV gives none
	Years    int    // as written: "Go (5 years)"
	Listed   bool   // stands in a list of skills
	Stations []int  // indexes of the work stations whose text names it
}

const maxSkills = 80

var (
	skillYearsRx = regexp.MustCompile(`(?i)\b(?:ca\.\s*|über\s+|over\s+|>\s*)?(\d{1,2})\s*\+?\s*(?:years?|yrs?|jahre?n?)\b(?:\s+(?:experience|erfahrung))?`)
	skillLevelRx = regexp.MustCompile(`(?i)\b(?:expert(?:e|in|enkenntnisse|enwissen)?|advanced|intermediate|beginner|basics?|basic knowledge|proficient|experienced|fluent|professional|senior|junior|(?:sehr\s+)?gute?(?:\s+kenntnisse)?|fortgeschritten(?:e|er)?|fundierte?(?:\s+kenntnisse)?|solide?|umfassende?|vertiefte?|erfahren|profi|grundlagen|grundkenntnisse|basiswissen|anfänger|kenntnisse|very good|good|strong|excellent|sehr sicher|sicher)\b`)
	ratingRx     = regexp.MustCompile(`[●○★☆◐◯⬤■□▪▫◼◻•]{2,}|\b\d{1,3}\s?%|\b\d\s?/\s?(?:5|6|10)\b`)
	versionRx    = regexp.MustCompile(`^(.*\p{L}[\p{L}#+.]*)\s+v?\d+(?:[./]\d+)*(?:\.x|\+)?$`)
	itemSepRx    = regexp.MustCompile(`\s*[,;|•·]\s*|\s+/\s+|\s{2,}`)
	categoryRx   = regexp.MustCompile(`^([^:,;|]{2,45}):\s+(\S.*)$`)
)

// skillItem is one entry of a list with its level.
type skillItem struct {
	name, level string
	years       int
}

// splitItems cuts a text at commas and bars outside brackets.
func splitItems(s string) []string {
	var out []string
	at := 0
	for _, m := range itemSepRx.FindAllStringIndex(s, -1) {
		if m[0] < at || inBrackets(s, m[0]) {
			continue
		}
		out = append(out, s[at:m[0]])
		at = m[1]
	}
	out = append(out, s[at:])
	return slices.DeleteFunc(out, func(v string) bool { return strings.TrimSpace(v) == "" })
}

// oneName reports a list whose last entry goes on in the next line: "Docker, GitLab" and "CI, Helm".
func oneName(a, b string) bool {
	if strings.HasSuffix(strings.TrimSpace(a), ",") {
		return false
	}
	ia, ib := splitItems(a), splitItems(b)
	return len(ia) > 0 && len(ib) > 0 && isTech(strings.TrimSpace(ia[len(ia)-1])+" "+strings.TrimSpace(ib[0]))
}

// skillsIn reads the entries of a list of skills: "Go (5 years)", "Linux (Debian, RHEL)", "Python: expert".
func skillsIn(s string) []skillItem {
	var out []skillItem
	add := func(name, level string, years int) {
		net := strings.HasPrefix(strings.TrimLeft(name, " ("), ".NET")
		if name = strings.Trim(name, " .,:;-\u2013()/"); net {
			name = "." + name
		}
		if m := versionRx.FindStringSubmatch(name); m != nil && (isTech(m[1]) || strings.EqualFold(m[1], "windows")) && !strings.EqualFold(m[1], "office") {
			name = m[1]
		}
		if name == "" || utf8.RuneCountInString(name) > 60 || !strings.ContainsFunc(name, unicode.IsLetter) {
			return
		}
		out = append(out, skillItem{name, level, years})
	}
	for _, it := range splitItems(s) {
		it = strings.TrimSpace(ratingRx.ReplaceAllString(it, " "))
		years, level := 0, ""
		if m := skillYearsRx.FindStringSubmatch(it); m != nil {
			years, _ = strconv.Atoi(m[1])
			it = skillYearsRx.ReplaceAllString(it, "")
		}
		name, inner, brackets := strings.Cut(it, "(")
		if brackets {
			inner = strings.TrimSuffix(strings.TrimSpace(inner), ")")
			if m := skillLevelRx.FindString(inner); m != "" {
				level, inner = m, ""
			}
		} else if m := skillLevelRx.FindStringIndex(it); m != nil && m[0] > 0 && !isTech(it) {
			level = it[m[0]:m[1]]
			name = strings.TrimRight(it[:m[0]], " :-\u2013=")
			if name == "" {
				name = it[m[1]:]
			}
		}
		name = strings.TrimSpace(name)
		if wordCount(name) > 5 || sentence(it) {
			for _, t := range techIn(it) {
				add(t, "", 0)
			}
			continue
		}
		if !isTech(name) {
			if parts := splitKnown(name); len(parts) > 0 {
				for _, p := range parts {
					add(p, level, years)
				}
				name = ""
			}
		}
		add(name, level, years)
		for _, p := range splitItems(inner) { // Linux (Debian, RHEL)
			if isTech(p) || len(splitItems(inner)) > 1 && wordCount(p) <= 3 && !isDateText(p) {
				add(p, "", 0)
			}
		}
	}
	return out
}

// splitKnown splits "HTML/CSS" and "HTML & CSS" when all parts are technologies.
func splitKnown(s string) []string {
	for _, sep := range []string{"/", " & ", " und ", " and ", "+"} {
		parts := strings.Split(s, sep)
		if len(parts) < 2 {
			continue
		}
		ok := true
		for i := range parts {
			parts[i] = strings.TrimSpace(parts[i])
			ok = ok && isTech(parts[i])
		}
		if ok {
			return parts
		}
	}
	return nil
}

// techList reports whether a line is nothing but a list of technologies.
func techList(s string) bool {
	items := splitItems(s)
	if len(items) < 2 || sentence(s) {
		return false
	}
	known := 0
	for _, it := range items {
		if m := versionRx.FindStringSubmatch(strings.TrimSpace(it)); m != nil {
			it = m[1]
		}
		if isTech(it) || splitKnown(it) != nil {
			known++
		}
		if wordCount(it) > 4 {
			return false
		}
	}
	return 2*known >= len(items)
}

// spellings that are everyday words, too; in a sentence they count only with their capital letter and not where
// every word has one.
var everyday = set(`go|rust|swift|dart|spark|ruby|chef|puppet|helm|excel|flask|react|angular|express|flink|bun|prefect|apollo|torch|bash|unity|rails|sentinel|snowflake|envoy|tempo|loki|hive|safe|rag|agile|julia|scala|access|word|teams|salt|ant|make|qt|ray|segment|
	stitch|vault|consul|nomad|packer|glue|athena|aurora|combine|dagger|compose|boost|d|c|r|co|mm|sd|fi|can|nas|san|less|lit|remix|astro|ember|play framework|sketch|premiere|maya|notion|asana|claude|gemini|copilot|defender|cortex|drone|bamboo|tilt|elm|nim|
	crystal|ada|scheme|sed|tcl|word|outlook|windows|exchange|access|statistics|statistik|networking|monitoring|scrum|kanban|routing|switching|moderation|r programming|soc|oxid|neos|jest|mocha|cypher|tableau|looker|lua|perl|zig|flutter|figma|hadoop|dns|vpn|pulsar|jasmine|electron|ionic|cordova|zephyr|lambda|oracle|prisma|celery|sinatra|dataflow`)

// neverInText are spellings that say too little in a sentence.
var neverInText = set(`d|c|r|co|mm|sd|fi|can|san|nas|less|lit|ant|make|ray|safe|soc|rag|word|access|teams|express|combine|compose|boost|play framework|segment|stitch|statistics|statistik|monitoring|agil|agile|accessibility|barrierefreiheit|networking|apache|spring|datenbanken|netzwerke|
	virtualisierung|virtualization|on-call|moderation|scheme|ada|sketch|premiere|drone|outlook|test driven|incident management|security|it security|it sicherheit|embedded|firmware|tls|routing|switching|firewalls|observability|devops|batch|karma|flux|apache|sps|transformers|chroma|dash|beam|bdd|cobit|backbone|meteor|remix|ember`)

type techWord struct {
	words []string
	name  string
}

// techIndex finds the spellings by their first word.
var techIndex = func() map[string][]techWord {
	out := map[string][]techWord{}
	add := func(s string) {
		if w := strings.Fields(vocab.Normalize(s)); len(w) > 0 && !neverInText[strings.ToLower(s)] {
			out[w[0]] = append(out[w[0]], techWord{w, strings.ToLower(s)})
		}
	}
	for _, k := range vocab.Skills {
		if !strings.ContainsAny(strings.ToLower(k.Name), "crf ") || len(k.Name) > 2 {
			add(k.Name)
		}
		for _, a := range k.Aliases {
			add(a)
		}
	}
	for t := range moreTech {
		add(t)
	}
	add("git")
	for _, list := range out {
		slices.SortFunc(list, func(a, b techWord) int { return len(b.words) - len(a.words) })
	}
	return out
}()

var tokenRx = regexp.MustCompile(`[\p{L}\d][\p{L}\d.+#/&-]*`)

// techIn finds technologies in a sentence and returns them as they are written there.
func techIn(text string) []string {
	type token struct {
		from, to int
		words    []string
	}
	var toks []token
	for _, m := range tokenRx.FindAllStringIndex(text, 400) {
		from, to := m[0], m[1]
		for to > from && strings.ContainsRune(".-/&", rune(text[to-1])) {
			to--
		}
		if from > 0 && text[from-1] == '.' && strings.HasPrefix(text[from:], "NET") {
			from--
		}
		s := text[from:to]
		// "Scrum-Teams", "Kubernetes-Cluster", "HTML/CSS": the parts count, unless the whole is a name.
		if strings.ContainsAny(s, "-/") && !isTech(s) {
			at := from
			for _, part := range strings.FieldsFunc(s, func(r rune) bool { return r == '-' || r == '/' }) {
				i := strings.Index(text[at:to], part) + at
				toks = append(toks, token{i, i + len(part), strings.Fields(vocab.Normalize(part))})
				at = i + len(part)
			}
			continue
		}
		toks = append(toks, token{from, to, strings.Fields(vocab.Normalize(s))})
	}
	var out []string
	for i := 0; i < len(toks); i++ {
		if len(toks[i].words) == 0 {
			continue
		}
		for _, t := range techIndex[toks[i].words[0]] {
			n, j := 0, i
			ok := true
			for ok && j < len(toks) && n < len(t.words) {
				for _, w := range toks[j].words {
					ok = ok && n < len(t.words) && w == t.words[n]
					n++
				}
				j++
			}
			if !ok || n != len(t.words) {
				continue
			}
			s := text[toks[i].from:toks[j-1].to]
			if everyday[t.name] {
				if !unicode.IsUpper(firstRune(s)) {
					break
				}
				start := strings.TrimSpace(text[:toks[i].from])
				first := start == "" || strings.ContainsRune(".!?:", lastRune(start))
				if first && j < len(toks) && lowerStart(text[toks[j].from:]) && !slices.Contains([]string{"and", "und", "or", "oder"}, toks[j].words[0]) {
					break // "React to incidents"
				}
			}
			out = append(out, s)
			i = j - 1
			break
		}
	}
	return out
}

// skillsOf reads a section of skills. Languages and certificates may stand in it, too, behind their label.
func (r *reader) skillsOf(ls []textLine, whole bool) {
	var prev textLine
	joined := ""
	label := ""
	goOn := func(a, b string) string { // a list goes on in the next line: is it the same entry?
		ia, ib := splitItems(a), splitItems(b)
		if len(ia) == 0 || len(ib) == 0 || strings.HasSuffix(strings.TrimSpace(a), ",") {
			return a + " " + b
		}
		last, first := strings.TrimSpace(ia[len(ia)-1]), strings.TrimSpace(ib[0])
		if isTech(last) && isTech(first) && !isTech(last+" "+first) {
			return a + ", " + b
		}
		if isTech(last+" "+first) || lowerStart(b) || strings.HasSuffix(a, "-") || inBrackets(a+")", len(a)) || !isTech(last) && !isTech(first) {
			return joinText(a, b)
		}
		return a + ", " + b
	}
	flush := func() {
		if joined != "" {
			r.skillLine(label, joined)
		}
		joined = ""
	}
	bold := 0
	for _, l := range ls {
		if len(l.Cells) > 0 && allBold(l) {
			bold++
		}
	}
	for i, l := range ls {
		text := l.text
		switch {
		case len(l.Cells) == 2 && (isLevelText(l.Cells[1].String()) || ratingOnly(l.Cells[1].String())): // Linux | very good
			flush()
			label = ""
			for _, it := range skillsIn(l.Cells[0].String()) {
				it.level = strings.TrimSpace(ratingRx.ReplaceAllString(l.Cells[1].String(), ""))
				r.listSkill(it)
			}
			prev = textLine{}
			continue
		case levelGrid(l): // Playwright | expert | Jira | advanced
			flush()
			for j := 0; j+1 < len(l.Cells); j += 2 {
				for _, it := range skillsIn(l.Cells[j].String()) {
					it.level = l.Cells[j+1].String()
					r.listSkill(it)
				}
			}
			label, prev = "", textLine{}
			continue
		case len(l.Cells) >= 2 && (strings.HasSuffix(l.Cells[0].String(), ":") || isLabelCell(l)):
			flush()
			label = strings.TrimSuffix(l.Cells[0].String(), ":")
			rest := make([]string, 0, len(l.Cells))
			for _, c := range l.Cells[1:] {
				rest = append(rest, c.String())
			}
			joined, prev = strings.Join(rest, ", "), l
			continue
		case languageLine(text) && labelSection(label) != "":
			flush()
			joined, prev = text, textLine{}
			continue
		case categoryRx.MatchString(text) && (len(l.Cells) == 1):
			m := categoryRx.FindStringSubmatch(text)
			if isLevelText(m[2]) || isTech(m[1]) && wordCount(m[2]) <= 3 && !strings.Contains(m[2], ",") {
				break // Python: expert
			}
			flush()
			label, joined, prev = m[1], m[2], l
			continue
		case allBold(l) && bold < len(ls) && !strings.Contains(text, ",") && i+1 < len(ls) && !allBold(ls[i+1]) && (!isTech(text) || sectionOf(text) != ""):
			flush()
			label, prev = text, textLine{}
			continue
		case strings.HasSuffix(text, ":"):
			flush()
			label, prev = strings.TrimSuffix(text, ":"), textLine{}
			continue
		}
		if joined != "" && prev.text != "" && len(l.Cells) == 1 && !l.Bullet && !whole && l.Gap < 0.4 && strings.ContainsAny(prev.text, ",;|•·") &&
			(strings.HasSuffix(strings.TrimSpace(prev.text), ",") || l.Wrapped || lowerStart(text) || oneName(prev.text, text)) {
			joined = goOn(joined, text)
		} else {
			flush()
			joined = strings.Join(cellTexts(l), ", ")
		}
		prev = l
	}
	flush()
}

func levelGrid(l textLine) bool {
	if len(l.Cells) < 4 || len(l.Cells)%2 != 0 {
		return false
	}
	for j := 1; j < len(l.Cells); j += 2 {
		if !isLevelText(l.Cells[j].String()) || isLevelText(l.Cells[j-1].String()) {
			return false
		}
	}
	return true
}

func cellTexts(l textLine) []string {
	out := make([]string, len(l.Cells))
	for i, c := range l.Cells {
		out[i] = c.String()
	}
	return out
}

func allBold(l textLine) bool {
	for _, c := range l.Cells {
		for _, r := range c {
			if !r.Bold && strings.TrimSpace(r.Text) != "" {
				return false
			}
		}
	}
	return len(l.Cells) == 1
}

// isLabelCell reports whether the first of two cells names a group and not a skill.
func isLabelCell(l textLine) bool {
	first, second := l.Cells[0].String(), l.Cells[1].String()
	if len(l.Cells) != 2 {
		return false
	}
	return sectionOf(first) != "" || !isTech(first) && (strings.ContainsAny(second, ",;|") || isTech(second) || labelSection(first) != "")
}

func ratingOnly(s string) bool {
	return ratingRx.MatchString(s) && strings.Trim(ratingRx.ReplaceAllString(s, ""), dateTrim+"●○★☆") == ""
}

func isLevelText(s string) bool {
	m := skillLevelRx.FindString(s)
	return m != "" && utf8.RuneCountInString(strings.TrimSpace(strings.Replace(s, m, "", 1))) <= 4
}

// labelSection says where the text behind a label inside another section belongs.
func labelSection(label string) string {
	w := plainWords(label)
	switch {
	case w == "":
		return ""
	case motherRx.MatchString(w) || otherLanguageRx.MatchString(w):
		return secLanguages
	case skipLabelRx.MatchString(w):
		return secOther
	}
	return sectionOf(label)
}

var (
	skipLabelRx     = regexp.MustCompile(`führerschein|driving|licen[cs]e|hobb|interess|interest|persönlich|personal|sozial|soft skills|stärken|sonstige interessen|verfügbar|geburt|soziale|social|kommunikat`)
	motherRx        = regexp.MustCompile(`^(?:muttersprachen?|mother tongues?|native languages?)(?: n| s)?$`)
	otherLanguageRx = regexp.MustCompile(`^(?:(?:weitere|other|andere) (?:sprachen?|languages?)(?: n| s)?|programme?)$`)
)

// tableHeadRx is the first cell of a header row.
var tableHeadRx = regexp.MustCompile(`(?i)^(?:bereich|kategorie|category|area|field)$`)

func (r *reader) skillLine(label, text string) {
	sec := labelSection(label)
	switch {
	case sec == "" && languageLine(text):
		sec = secLanguages
	case sec == secLanguages && len(languagesInText(text)) == 0, sec == secOther && techList(text): // Languages: Go, Java
		sec = ""
	}
	if tableHeadRx.MatchString(label) {
		return
	}
	switch sec {
	case secLanguages:
		if w := plainWords(label); motherRx.MatchString(w) {
			text = "Muttersprache: " + text
		}
		r.languageText(text)
		return
	case secCertificates:
		for _, it := range splitItems(text) {
			r.certificate(it)
		}
		return
	case secOther:
		return
	}
	if driverRx.MatchString(text) {
		return
	}
	for _, it := range skillsIn(text) {
		r.listSkill(it)
	}
}

var driverRx = regexp.MustCompile(`(?i)führerschein|driving licen[cs]e|driver'?s licen[cs]e`)

// listSkill adds a skill the user lists.
func (r *reader) listSkill(it skillItem) {
	if tableHeadRx.MatchString(it.name) || softSkills[plainWords(it.name)] || isLevelText(it.name) && !isTech(it.name) || spokenLanguages[strings.ToLower(it.name)] || sectionOf(it.name) != "" && !isTech(it.name) {
		return
	}
	r.addSkill(it.name, func(s *Skill) {
		if !s.Listed { // the list writes the name in full more often than a sentence does
			s.Name = cut(it.name, 120)
		}
		s.Listed = true
		if s.Level == "" {
			s.Level = it.level
		}
		s.Years = max(s.Years, it.years)
	})
}

// addSkill finds the skill by its name, or adds it.
func (r *reader) addSkill(name string, change func(*Skill)) {
	name = cut(name, 120)
	key := skillID(name)
	if key == "" {
		return
	}
	i, ok := r.skillAt[key]
	if !ok {
		if len(r.out.Skills) >= maxSkills {
			return
		}
		i = len(r.out.Skills)
		r.skillAt[key] = i
		r.out.Skills = append(r.out.Skills, Skill{Name: name})
	}
	change(&r.out.Skills[i])
}

// skillID makes spellings of one technology equal: Postgres and PostgreSQL, k8s and Kubernetes.
func skillID(s string) string {
	w := strings.TrimSpace(vocab.Normalize(s))
	if w == "" {
		return strings.ToLower(strings.TrimSpace(s))
	}
	for _, same := range sameTech {
		if slices.Contains(same, w) {
			return same[0]
		}
	}
	return w
}

var sameTech = [][]string{{"go", "golang"}, {"postgresql", "postgres", "psql"}, {"kubernetes", "k8s"}, {"javascript", "js"}, {"typescript", "ts"},
	{"react", "reactjs", "react js"}, {"vue", "vuejs", "vue js"}, {"nodejs", "node js", "node"}, {"nextjs", "next js"}, {"argo cd", "argocd"}, {"rhel", "red hat", "red hat enterprise linux"},
	{"aws", "amazon web services"}, {"gcp", "google cloud", "google cloud platform"}, {"spark", "apache spark", "pyspark"}, {"kafka", "apache kafka"}, {"airflow", "apache airflow"},
	{"camel", "apache camel"}, {"java ee", "jakarta ee", "j2ee", "jee"}, {"scikit learn", "sklearn"}, {"sql server", "mssql", "ms sql", "microsoft sql server"}, {"cicd", "ci cd"},
	{"domain driven design", "ddd"}, {"exchange", "microsoft exchange"}, {"microsoft 365", "office 365", "m365"}, {"ms office", "microsoft office"}, {"vmware", "vmware vsphere", "vsphere"},
	{"opentelemetry", "otel"}, {"natural language processing", "nlp"}, {"rest", "rest api", "rest apis", "restful"}, {"weights biases", "wandb"}, {"azure ad", "azure active directory", "entra id"}}

var validRx = regexp.MustCompile(`(?i)[\s,(]+(?:valid (?:until|through|to)|expires?|gültig bis|issued|ausgestellt|erworben)(?:\s.*)?$`)

// certificate adds a certificate or course without its date and issuer line.
func (r *reader) certificate(s string) {
	s = strings.TrimSpace(s)
	for _, d := range slices.Backward(findDates(s)) {
		if before := strings.TrimRight(s[:d.from], " "); strings.Trim(s[d.to:], dateTrim) == "" {
			s = strings.TrimRight(before, dateTrim)
		} else if strings.Trim(before, dateTrim) == "" {
			s = strings.TrimLeft(s[d.to:], dateTrim)
		}
	}
	s = strings.Trim(validRx.ReplaceAllString(s, ""), " ,;:|")
	if strings.Count(s, "(") > strings.Count(s, ")") {
		s += ")"
	}
	if s == "" || utf8.RuneCountInString(s) > 120 || !strings.ContainsFunc(s, unicode.IsLetter) || len(r.out.Profile.Certifications) >= 40 ||
		slices.ContainsFunc(r.out.Profile.Certifications, func(c string) bool { return strings.EqualFold(c, s) }) {
		return
	}
	r.out.Profile.Certifications = append(r.out.Profile.Certifications, s)
}

// certRx knows certificates by name, for CVs that have no heading for them.
var certRx = regexp.MustCompile(`(?i)\b(?:certified|zertifizierte?[rs]?|zertifikat|certificate in|cka|ckad|cks|kcna|oscp|cissp|cism|cisa|ceh|ccna|ccnp|ccie|jncia|jncis|rhcsa|rhce|lpic|itil|togaf|prince2|pmp|psm|pspo|csm|cspo|istqb|isaqb|cpsa-f|comptia|(?:solutions architect|sysops administrator|developer|cloud practitioner)(?: -)? associate|mcsa|mcse|az-\d{3})\b`)

// certificatesOf reads a section of certificates: one a line, dates in a cell or behind it, issuers below it in
// another style.
func (r *reader) certificatesOf(ls []textLine, whole bool) {
	var first, prev textLine
	cur := ""
	flush := func() {
		if cur != "" {
			r.certificate(cur)
		}
		cur = ""
	}
	for _, l := range ls {
		var parts []string
		for _, c := range l.Cells {
			if s := c.String(); !isDateText(s) {
				parts = append(parts, s)
			}
		}
		text := strings.Join(parts, ", ")
		if text == "" {
			continue
		}
		if name, _ := labelOf(l); name != "" {
			continue
		}
		if first.text == "" {
			first = l
		}
		switch {
		case prev.text != "" && continues(prev, l, whole):
			cur = joinText(cur, text)
		case prev.text != "" && l.style != first.style && len(findDates(l.text)) > 0 && !certRx.MatchString(l.text):
		case strings.Count(text, ",") >= 2 && techListOf(text, certRx):
			flush()
			for _, it := range splitItems(text) {
				r.certificate(it)
			}
		default:
			flush()
			cur = text
		}
		prev = l
	}
	flush()
}

// techListOf reports whether most entries of a list match rx.
func techListOf(s string, rx *regexp.Regexp) bool {
	items := splitItems(s)
	n := 0
	for _, it := range items {
		if rx.MatchString(it) {
			n++
		}
	}
	return len(items) > 0 && 2*n > len(items)
}

// Levels of a language, from what CVs write to the scale of the Common European Framework.
var languageLevels = []struct {
	rx    *regexp.Regexp
	level string
	sure  bool
}{
	{regexp.MustCompile(`(?i)mutter\s?sprach|native|mother\s?tongue|bilingu|first language|zweisprachig|erstsprache`), "native", true},
	{regexp.MustCompile(`(?i)verhandlungs|flie(?:ß|ss)end|fluent|full professional|business fluent|proficient|near[- ]native|exzellent|excellent|konferenzsicher|annähernd`), "C1", true},
	{regexp.MustCompile(`(?i)sehr gut|very good|advanced|fortgeschritten|professional working|upper[- ]intermediate|gut(?:e kenntnisse)? in wort und schrift|geschäftssicher|business|working proficiency|professional`), "B2", false},
	{regexp.MustCompile(`(?i)gute?\s+grundkenntnisse|elementary|grundkennt|grundlagen|basic|beginner|anfänger|schulkennt|basis|a little|wenig|limited`), "A2", true},
	{regexp.MustCompile(`(?i)conversation|konversation|intermediate|\bgood\b|\bgute?\b|mittel|solide|erweiterte|alltagssicher`), "B1", false},
}

var cefrRx = regexp.MustCompile(`\b([ABC][12])\b`)

// languageLevel maps a wording to native or C2 to A1. Several levels (listening, writing) count as the lowest. sure
// is false for words that people use for different levels.
func languageLevel(s string) (level string, sure bool) {
	if codes := cefrRx.FindAllString(s, -1); len(codes) > 0 && !languageLevels[0].rx.MatchString(s) {
		return slices.Min(codes), true
	}
	if limitedRx.MatchString(s) {
		return "B1", false
	}
	for _, l := range languageLevels {
		if l.rx.MatchString(s) {
			return l.level, l.sure
		}
	}
	return "", false
}

var limitedRx = regexp.MustCompile(`(?i)limited working`)

var languageWordRx = regexp.MustCompile(`[\p{L}]+(?:\s(?:German|Language|Gebärdensprache))?`)

var smallLevelRx = regexp.MustCompile(`\b[abc][12]\b`)

type foundLanguage struct {
	name     string
	from, to int
}

func languagesInText(s string) []foundLanguage {
	var out []foundLanguage
	for _, m := range languageWordRx.FindAllStringIndex(s, 60) {
		w := s[m[0]:m[1]]
		if spokenLanguages[strings.ToLower(w)] && unicode.IsUpper(firstRune(w)) {
			out = append(out, foundLanguage{w, m[0], m[1]})
		}
	}
	return out
}

// languageLine reports whether a line lists languages with their levels.
func languageLine(s string) bool {
	langs := languagesInText(s)
	if len(langs) == 0 || langs[0].from > 25 || wordCount(s) > 9*len(langs) {
		return false
	}
	level, _ := languageLevel(s)
	return level != "" && (langs[0].from == 0 || motherRx.MatchString(strings.ToLower(strings.Trim(s[:langs[0].from], " :"))))
}

// languageText reads languages with their levels: "Deutsch (Muttersprache), Englisch fließend", "Muttersprache:
// Türkisch", "Deutsch und Türkisch (Muttersprachen)".
func (r *reader) languageText(s string) {
	langs := languagesInText(s)
	if len(langs) == 0 {
		return
	}
	before, _ := languageLevel(s[:langs[0].from])
	for i, l := range langs {
		end := len(s)
		if i+1 < len(langs) {
			end = langs[i+1].from
		}
		text := s[l.to:end]
		level, sure := languageLevel(text)
		if w := strings.ToLower(strings.Trim(text, " ,")); level == "" && i+1 < len(langs) && (w == "und" || w == "and" || w == "&") {
			next := len(s)
			if i+2 < len(langs) {
				next = langs[i+2].from
			}
			level, sure = languageLevel(s[langs[i+1].to:next])
		}
		if level == "" && before != "" {
			level, sure = before, true
		}
		r.language(l.name, level, sure)
	}
}

func (r *reader) language(name, level string, sure bool) {
	name = tidyCaps(name)
	for i, l := range r.out.Profile.Languages {
		if strings.EqualFold(l.Name, name) {
			if l.Level == "" && level != "" {
				r.out.Profile.Languages[i].Level = level
				r.languageSure[i] = sure
			}
			return
		}
	}
	if len(r.out.Profile.Languages) < 20 {
		r.out.Profile.Languages = append(r.out.Profile.Languages, profile.Language{Name: name, Level: level})
		r.languageSure = append(r.languageSure, sure)
	}
}

// languagesOf reads a section of languages. A level may stand in the line below its language.
func (r *reader) languagesOf(ls []textLine) {
	mother := false
	for _, l := range ls {
		text := strings.Join(cellTexts(l), "  ")
		if !strings.ContainsFunc(text, unicode.IsUpper) { // written small throughout
			text = languageWordRx.ReplaceAllStringFunc(text, func(w string) string {
				if spokenLanguages[w] {
					return capitalized(w)
				}
				return w
			})
			text = smallLevelRx.ReplaceAllStringFunc(text, strings.ToUpper)
		}
		langs := languagesInText(text)
		if len(langs) == 0 {
			if n := len(r.out.Profile.Languages); n > 0 && r.out.Profile.Languages[n-1].Level == "" {
				if level, sure := languageLevel(text); level != "" {
					r.language(r.out.Profile.Languages[n-1].Name, level, sure)
					continue
				}
			}
			mother = motherRx.MatchString(plainWords(text))
			continue
		}
		if mother {
			text = "Muttersprache: " + text
			mother = false
		}
		r.languageText(text)
	}
}
