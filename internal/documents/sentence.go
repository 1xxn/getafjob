package documents

import (
	"cmp"
	"regexp"
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/1xxn/getafjob/internal/platform/prose"
	"github.com/1xxn/getafjob/internal/platform/vocab"
)

// claim is a line of the CV made ready for a sentence of the person it is about. Words are added only where a CV leaves
// them out (articles, "and"); a line that cannot be said well has no claim.
type claim struct {
	verb, rest string // en: "built" "payment services in Go"; de: "habe" "Zahlungsdienste in Go entwickelt"
	duty       string // instead: what their work includes, "the migration of 40 services"
	many       bool   // de: the duties are several
	now        bool
}

const maxClaim = 24 // words of a claim in a letter

// say makes a claim from a line of the CV in the language of the letter.
func say(line, language string, current bool) (claim, bool) {
	line = tidy(line, language)
	if l := prose.Language(line); l != "" && l != language || line == "" {
		return claim{}, false
	}
	c, ok := claim{}, false
	if language == prose.German {
		c, ok = sayGerman(line, current)
	} else {
		c, ok = sayEnglish(line, current)
	}
	c.now = current
	if n := len(strings.Fields(c.rest + " " + c.duty)); !ok || n < 2 || n > maxClaim {
		return claim{}, false
	}
	return c, true
}

// lead is what a sentence about a claim starts with: a word that points back ("There", "Dort") or the employer.
type lead struct {
	front string // "There", "Dort", "Außerdem"
	at    string // "at Nordwind", "bei Nordwind"; de: with front also "Davor habe ich bei Nordwind ..."
	also  bool   // en: "I also built"
}

func (c claim) sentence(l lead, language string) string {
	if language == prose.German {
		return c.german(l)
	}
	front := cmp.Or(l.front, l.at)
	if front != "" {
		front = upperFirst(front) + ", "
	}
	also := map[bool]string{true: "also "}[l.also]
	switch {
	case c.duty != "":
		return upperFirst(front + "my work " + also + map[bool]string{true: "includes", false: "included"}[c.now] + " " + c.duty + ".")
	case also != "" && slices.Contains([]string{"am", "was"}, c.verb):
		return front + "I " + c.verb + " " + also + c.rest + "."
	}
	return front + "I " + also + c.verb + " " + c.rest + "."
}

func (c claim) german(l lead) string {
	front := cmp.Or(l.front, l.at)
	if c.duty == "" {
		if front == "" {
			return "Ich " + c.verb + " " + c.rest + "."
		}
		if l.front != "" && l.at != "" { // "Davor habe ich bei Nordwind ..."
			return upperFirst(l.front) + " " + c.verb + " ich " + l.at + " " + c.rest + "."
		}
		return upperFirst(front) + " " + c.verb + " ich " + c.rest + "."
	}
	verb := "gehört"
	switch {
	case c.now && c.many:
		verb = "gehören"
	case !c.now && c.many:
		verb = "gehörten"
	case !c.now:
		verb = "gehörte"
	}
	if l.front != "" {
		return strings.Join(strings.Fields(upperFirst(l.front)+" "+verb+" "+l.at+" "+c.duty+" zu meinen Aufgaben."), " ")
	}
	return strings.TrimSpace("Zu meinen Aufgaben "+l.at) + " " + verb + " " + c.duty + "."
}

var (
	stackEndRx  = regexp.MustCompile(`\s*\(([^()]+)\)`)
	dashRx      = regexp.MustCompile(`\s+[-–—]\s+|[–—]`)
	rangeRx     = regexp.MustCompile(`(\d)\s?[–—-]\s?(\d)`)
	abbreviated = strings.NewReplacer("Mio. Euro", "Millionen Euro", "Mio. ", "Millionen ", "Mrd. ", "Milliarden ", "Nr. ", "Nummer ", "z. B. ", "zum Beispiel ", "z.B. ", "zum Beispiel ", "bzw.", "oder", "ca. ", "etwa ", "inkl. ", "einschließlich ", "incl. ", "including ", "e.g. ", "for example ", "approx. ", "about ", "u. a. ", "unter anderem ", "u.a. ", "unter anderem ")
	labelRx     = regexp.MustCompile(`^[^:]{3,40}:\s+`)
	percentRx   = regexp.MustCompile(`(\d)\s?%`)
)

// tidy takes the marks of a CV out of a line: bullets, dashes, brackets with a list of tools, a label in front.
func tidy(line, language string) string {
	s := strings.Join(strings.Fields(strings.TrimLeft(line, "-–•*· \t")), " ")
	s = abbreviated.Replace(s)
	if ss := prose.Sentences(s); len(ss) > 1 {
		s = ss[0]
	}
	s = labelRx.ReplaceAllString(strings.TrimRight(s, " .;,"), "")
	and, with := " and ", " with "
	if language == prose.German {
		and, with = " und ", " mit "
	}
	s = stackEndRx.ReplaceAllStringFunc(s, func(m string) string {
		var tools []string
		for _, t := range strings.FieldsFunc(strings.Trim(m, " ()"), func(r rune) bool { return r == ',' || r == '/' || r == ';' }) {
			if t = strings.TrimSpace(t); len(skillsNamed(t)) == 0 {
				return ""
			}
			tools = append(tools, t)
		}
		if len(tools) == 0 || len(tools) > 4 {
			return ""
		}
		return with + prose.List(tools, language)
	})
	s = rangeRx.ReplaceAllString(s, map[bool]string{true: "$1 bis $2", false: "$1 to $2"}[language == prose.German])
	s = dashRx.ReplaceAllString(s, ", ")
	s = strings.ReplaceAll(strings.ReplaceAll(s, " & ", and), " + ", and)
	if language == prose.German {
		s = percentRx.ReplaceAllString(s, "$1 Prozent")
	} else {
		s = percentRx.ReplaceAllString(s, "$1 percent")
	}
	if strings.ContainsAny(s, ":;()[]\"„“→|") {
		return ""
	}
	return strings.TrimSpace(strings.Join(strings.Fields(s), " "))
}

func lowerFirst(s string) string {
	r := []rune(s)
	if len(r) == 0 || len(r) > 1 && unicode.IsUpper(r[1]) {
		return s
	}
	r[0] = unicode.ToLower(r[0])
	return string(r)
}

func upperFirst(s string) string {
	r := []rune(s)
	if len(r) == 0 {
		return s
	}
	r[0] = unicode.ToUpper(r[0])
	return string(r)
}

func set(s string) map[string]bool {
	out := map[string]bool{}
	for w := range strings.FieldsSeq(s) {
		out[w] = true
	}
	return out
}

// English

var (
	// countable are nouns that need an article a CV leaves out: "Built payment platform".
	countable = set(`platform service system api application app tool toolkit pipeline library framework team squad dashboard website portal architecture database cluster module component prototype product shop
		store engine process monolith backend frontend interface integration workflow solution environment network server warehouse lake lakehouse model feature rotation program programme project strategy roadmap concept
		package plugin bot chatbot assistant gateway queue scheduler parser simulator algorithm suite plan policy catalog catalogue marketplace editor client sdk cli crawler generator operator controller guild community
		role checkout stack ui proxy cache registry repository setup template tenant microservice layer index portfolio department helpdesk desk knowledge-base`)
	determined = set(`a an the our my their its this that these those all several many various multiple more two three four five six seven eight nine ten both each every any no new-hire`)
	npEndRx    = regexp.MustCompile(`(?i)^(for|with|in|on|to|from|of|that|which|and|by|using|at|as|across|into|between|serving|handling|processing|used|based|running|,)$`)
	// theVerbs work on something that was there before.
	theVerbs    = set(`migrated maintained maintain operated operate ran run replaced refactored rebuilt rewrote modernized modernised extended supported support improved scaled owned own moved split led`)
	gerundRx    = regexp.MustCompile(`^(Building|Running|Developing|Designing|Maintaining|Operating|Managing|Leading|Supporting|Planning|Writing|Testing|Automating|Migrating|Implementing|Creating|Coordinating|Administering|Monitoring|Improving|Setting|Configuring|Troubleshooting|Training|Mentoring|Analyzing|Analyzing|Reviewing|Deploying|Integrating|Documenting|Optimizing|Optimizing)$`)
	nominalEnRx = regexp.MustCompile(`^((?:[A-Z]?[a-z-]+ ){0,2}?)(Development|Design|Operation|Migration|Maintenance|Implementation|Administration|Management|Introduction|Integration|Automation|Planning|Analysis|Coordination|Optimi[sz]ation|Creation|Rollout|Support|Configuration|Evaluation|Deployment|Installation|Modernization|Documentation)((?: and [A-Z]?[a-z]+)?) of `)
	pastPairRx  = regexp.MustCompile(`, (?:and )?(\w+)( )`)
	baseVerbs   = set(`build lead design develop maintain manage create write run operate support deploy ship deliver implement test automate migrate improve reduce introduce plan coordinate mentor coach review analyze analyse
		integrate configure monitor optimize optimise refactor scale document train advise consult administer handle investigate modernize prepare provide replace contribute collaborate organize organise supervise drive help set take work resolve
		troubleshoot install`)
	pastRx = regexp.MustCompile(`^(\w+ed|built|led|wrote|ran|drove|grew|cut|set|made|took|brought|taught|kept|found|rebuilt|rewrote|split|won|gave|began|held|oversaw)$`)
)

func sayEnglish(line string, current bool) (claim, bool) {
	line = strings.TrimPrefix(line, "I ")
	line = shorten(line)
	first, rest, _ := strings.Cut(line, " ")
	if first == "" || rest == "" {
		return claim{}, false
	}
	if gerundRx.MatchString(first) {
		return claim{duty: lowerFirst(line)}, true
	}
	if m := nominalEnRx.FindStringSubmatch(line); m != nil {
		return claim{duty: "the " + strings.ToLower(line[:len(m[0])]) + line[len(m[0]):]}, true
	}
	// Two things done in one line: "Built X, reduced Y" reads "built X and reduced Y".
	if ms := pastPairRx.FindAllStringSubmatchIndex(line, -1); len(ms) > 0 {
		last := ms[len(ms)-1]
		if pastRx.MatchString(line[last[2]:last[3]]) && pastRx.MatchString(strings.ToLower(first)) {
			line = line[:last[0]] + " and " + line[last[2]:]
		}
	}
	s, ok := prose.FirstPerson(line, prose.English, current)
	if !ok {
		if v := strings.ToLower(first); !current && baseVerbs[v] {
			return claim{verb: "had", rest: "to " + v + " " + withArticle(v, rest)}, true
		}
		return claim{}, false
	}
	verb, rest, _ := strings.Cut(strings.TrimSuffix(strings.TrimPrefix(s, "I "), "."), " ")
	return claim{verb: verb, rest: withArticle(verb, rest)}, true
}

// shorten cuts a long line at a comma behind which only more detail follows.
func shorten(line string) string {
	for len(strings.Fields(line)) > maxClaim {
		i := strings.LastIndex(line, ", ")
		if i < 0 || len(strings.Fields(line[:i])) < 5 {
			break
		}
		line = line[:i]
	}
	return line
}

// withArticle adds the article to the object of a verb, where a CV has none.
func withArticle(verb, rest string) string {
	words := strings.Fields(rest)
	end := slices.IndexFunc(words, func(w string) bool {
		return npEndRx.MatchString(strings.TrimRight(w, ",")) || strings.HasSuffix(w, ",")
	})
	next := ""
	switch {
	case end < 0:
		end = len(words)
	case strings.HasSuffix(words[end], ","):
		end++
	default:
		next = strings.ToLower(words[end])
	}
	if end == 0 || determined[strings.ToLower(words[0])] || strings.ContainsAny(words[0], "0123456789") || strings.HasSuffix(words[0], "'s") {
		return rest
	}
	head := strings.ToLower(strings.TrimRight(words[end-1], ","))
	if i := strings.LastIndexAny(head, "-/"); i >= 0 {
		head = head[i+1:]
	}
	if !countable[head] {
		return rest
	}
	known := next == "of" && end+1 < len(words) && (words[end+1] == "the" || words[end+1] == "our") || theVerbs[verb] && head != "team" && head != "squad"
	if known {
		return "the " + rest
	}
	return article(words[0]) + rest
}

// German

type noun struct {
	gender rune // f, m, n; p for a plural
	the    bool // takes the definite article: "die Latenz um 40 Prozent"
}

// objects are nouns that need an article a CV leaves out, by the end of the word: "Zahlungsplattform entwickelt".
var objects = []struct {
	end string
	noun
}{
	{"plattform", noun{'f', false}}, {"anwendung", noun{'f', false}}, {"architektur", noun{'f', true}}, {"pipeline", noun{'f', false}}, {"app", noun{'f', false}}, {"api", noun{'f', false}},
	{"schnittstelle", noun{'f', false}}, {"datenbank", noun{'f', false}}, {"lösung", noun{'f', false}}, {"infrastruktur", noun{'f', true}}, {"umgebung", noun{'f', false}}, {"bibliothek", noun{'f', false}},
	{"oberfläche", noun{'f', false}}, {"suche", noun{'f', true}}, {"migration", noun{'f', true}}, {"umstellung", noun{'f', true}}, {"website", noun{'f', false}}, {"webseite", noun{'f', false}}, {"strategie", noun{'f', false}},
	{"latenz", noun{'f', true}}, {"zeit", noun{'f', true}}, {"quote", noun{'f', true}}, {"rate", noun{'f', true}}, {"abdeckung", noun{'f', true}}, {"verfügbarkeit", noun{'f', true}}, {"performance", noun{'f', true}},
	{"einführung", noun{'f', true}}, {"entwicklung", noun{'f', true}}, {"kosten", noun{'p', true}}, {"schulung", noun{'f', false}}, {"software", noun{'f', false}}, {"ladezeiten", noun{'p', true}}, {"antwortzeiten", noun{'p', true}}, {"ausfallzeiten", noun{'p', true}},
	{"dienst", noun{'m', false}}, {"service", noun{'m', false}}, {"prozess", noun{'m', true}}, {"shop", noun{'m', false}}, {"monolithen", noun{'m', true}}, {"monolith", noun{'m', true}}, {"prototyp", noun{'m', false}},
	{"prototypen", noun{'m', false}}, {"bot", noun{'m', false}}, {"workflow", noun{'m', false}}, {"aufwand", noun{'m', true}}, {"durchsatz", noun{'m', true}}, {"umsatz", noun{'m', true}}, {"betrieb", noun{'m', true}},
	{"aufbau", noun{'m', true}}, {"umzug", noun{'m', true}}, {"system", noun{'n', false}}, {"team", noun{'n', false}}, {"portal", noun{'n', false}}, {"tool", noun{'n', false}}, {"framework", noun{'n', false}}, {"modul", noun{'n', false}},
	{"dashboard", noun{'n', false}}, {"netzwerk", noun{'n', true}}, {"warehouse", noun{'n', false}}, {"backend", noun{'n', true}}, {"frontend", noun{'n', true}}, {"produkt", noun{'n', false}}, {"projekt", noun{'n', false}},
	{"konzept", noun{'n', false}}, {"modell", noun{'n', false}}, {"werkzeug", noun{'n', false}}, {"monitoring", noun{'n', true}},
}

// duties are nouns German CVs begin a line with, by the end of the word; the longest that fits counts.
var duties = []struct {
	end    string
	gender rune
}{
	{"ung", 'f'}, {"ion", 'f'}, {"wartung", 'f'}, {"pflege", 'f'}, {"analyse", 'f'}, {"hilfe", 'f'}, {"mitarbeit", 'f'}, {"zusammenarbeit", 'f'}, {"übernahme", 'f'}, {"abnahme", 'f'}, {"architektur", 'f'}, {"recherche", 'f'},
	{"inbetriebnahme", 'f'}, {"aufnahme", 'f'}, {"aufbau", 'm'}, {"ausbau", 'm'}, {"betrieb", 'm'}, {"support", 'm'}, {"entwurf", 'm'}, {"rollout", 'm'}, {"austausch", 'm'}, {"einsatz", 'm'}, {"umstieg", 'm'}, {"wechsel", 'm'}, {"neubau", 'm'}, {"umzug", 'm'}, {"einkauf", 'm'},
	{"design", 'n'}, {"monitoring", 'n'}, {"management", 'n'}, {"testing", 'n'}, {"deployment", 'n'}, {"reporting", 'n'}, {"onboarding", 'n'}, {"mentoring", 'n'}, {"coaching", 'n'},
}

var (
	participleRx = regexp.MustCompile(`^(\p{Ll}*ge\p{Ll}{2,}(t|en)|\p{Ll}+iert|(ent|be|ver|er|über|unter|wieder|zer)\p{Ll}{3,}(t|en)|\p{Ll}*(auf|ein|um|aus|an|ab|weiter|mit|vor|bereit|sicher|durch)ge\p{Ll}+(t|en)|\p{Ll}*(vor|um|weiter|auf|ein)(ent|be|ver)\p{Ll}+(t|en))$`)
	preteriteRx  = regexp.MustCompile(`^(Entwickelte|Baute|Leitete|Betreute|Führte|Verantwortete|Implementierte|Migrierte|Automatisierte|Optimierte|Konzipierte|Erstellte|Plante|Koordinierte|Reduzierte|Verbesserte|Betrieb|Schrieb|Testete|Arbeitete|Entwarf|Senkte|Löste|Setzte|Administrierte|Steuerte|Schulte)$`)
	metricRx     = regexp.MustCompile(` (um|von) (etwa |rund |über )?\d`)
	genitiveRx   = regexp.MustCompile(`^(der|des|dieser|eines|einer|unserer|unseres)$`)
	// Words that are only written large because a line begins with them.
	smallDeRx        = regexp.MustCompile(`^(Für|Von|Mit|In|Im|An|Am|Als|Bei|Zur|Zum|Den|Die|Das|Der|Alle|Mehrere|Zwei|Drei|Vier|Fünf|Sechs|Sieben|Acht|Neun|Zehn|Rund|Über|Etwa|Eine|Einen|Ein|Erfolgreich|Gemeinsam|Federführend|Eigenständig|Selbstständig)$`)
	looseAdjectiveRx = regexp.MustCompile(`^\p{Lu}\p{Ll}*(ende|liche|ische|ige|ierte|bare|ale|elle|ive|erne|entwickelte|gebaute|neue|große|kleine|erste|zweite|komplexe|verteilte|beide|sämtliche|verschiedene|diverse|unternehmensweite|kritische)[nrs]?$|^(Neue|Alte|Große|Kleine|Erste)[nrs]?$`)
	unhappyDeRx      = regexp.MustCompile(`(?i)^(diverse|verschiedene) aufgaben|^sonstige`)
)

func sayGerman(line string, current bool) (claim, bool) {
	words := strings.Fields(line)
	if len(words) > 0 && smallDeRx.MatchString(words[0]) || len(words) > 1 && looseAdjectiveRx.MatchString(words[0]) && unicode.IsUpper([]rune(words[1])[0]) {
		words[0] = lowerFirst(words[0])
		line = strings.Join(words, " ")
	}
	if len(words) < 2 || unhappyDeRx.MatchString(line) || strings.HasPrefix(line, "Ich ") {
		return claim{}, false
	}
	switch last := words[len(words)-1]; {
	case strings.HasPrefix(line, "Verantwortlich für ") || strings.HasPrefix(line, "Zuständig für "):
		return claim{verb: map[bool]string{true: "bin", false: "war"}[current], rest: "für " + strings.SplitN(line, " ", 3)[2] + " " + lowerFirst(words[0])}, !strings.Contains(line, ",")
	case preteriteRx.MatchString(words[0]) && !prose.Operation(line):
		return claim{verb: lowerFirst(words[0]), rest: strings.Join(words[1:], " ")}, true
	case participleRx.MatchString(last):
		return perfect(line)
	}
	return dutyOf(words)
}

// perfect reads "Zahlungsdienste in Go entwickelt, Latenz um 40 Prozent gesenkt".
func perfect(line string) (claim, bool) {
	var parts []string
	start := 0
	for i := 0; i < len(line); i++ {
		if line[i] == ',' {
			head := line[start:i]
			if participleRx.MatchString(head[strings.LastIndex(head, " ")+1:]) {
				parts = append(parts, strings.TrimSpace(head))
				start = i + 1
			}
		}
	}
	parts = append(parts, strings.TrimSpace(line[start:]))
	kept := parts[:0]
	for _, p := range parts {
		if len(strings.Fields(strings.Join(kept, " ")+" "+p)) > maxClaim {
			break
		}
		// "A entwickelt und B eingeführt": the second object needs its article too.
		if a, b, ok := strings.Cut(p, " und "); ok && participleRx.MatchString(a[strings.LastIndex(a, " ")+1:]) {
			p = object(a) + " und " + object(b)
		} else {
			p = object(p)
		}
		kept = append(kept, p)
	}
	if len(kept) == 0 {
		return claim{}, false
	}
	return claim{verb: "habe", rest: prose.List(kept, prose.German)}, true
}

// object adds the article to a phrase that ends with its verb: "neue Plattform für Kunden entwickelt".
func object(s string) string {
	words := strings.Fields(s)
	i := 0
	for i < len(words)-1 && i < 3 && adjective(words[i]) {
		i++
	}
	if i >= len(words)-1 {
		return s
	}
	n, ok := objectNoun(words[i])
	for ok && i+1 < len(words) && objectNounOK(words[i+1]) { // "Data Warehouse", "CI Pipeline"
		i++
		n, _ = objectNoun(words[i])
	}
	if g, duty := dutyNoun(words[i]); !ok && duty {
		n, ok = noun{g, true}, true
	}
	if !ok {
		// A name in front of the noun: "Kubernetes Plattform aufgebaut".
		if i+1 < len(words)-1 && objectNounOK(words[i+1]) && !strings.HasSuffix(words[i], "s") && unicode.IsUpper([]rune(words[i])[0]) && len(skillsNamed(words[i])) > 0 {
			i++
			n, _ = objectNoun(words[i])
		} else {
			return s
		}
	}
	the := n.the || i+1 < len(words) && genitiveRx.MatchString(words[i+1]) || metricRx.MatchString(s)
	if words[i] == "Team" && i+1 < len(words) && words[i+1] == "von" {
		the = false
	}
	art := map[rune][2]string{'f': {"eine", "die"}, 'm': {"einen", "den"}, 'n': {"ein", "das"}, 'p': {"die", "die"}}[n.gender][map[bool]int{false: 0, true: 1}[the]]
	for j := range i {
		words[j] = lowerFirst(words[j])
		if the && n.gender == 'n' {
			words[j] = strings.TrimSuffix(words[j], "s")
		}
	}
	return art + " " + strings.Join(words, " ")
}

func adjective(w string) bool {
	return adjectives.MatchString(strings.ToLower(w))
}

var adjectives = regexp.MustCompile(`^(neu|eigen|zentral|intern|extern|modern|automatisch|automatisiert|technisch|fachlich|verteilt|skalierbar|mandantenfähig|interaktiv|digital|komplett|gesamt|bestehend|alt|groß|klein|erst|einheitlich|hochverfügbar|konzernweit|unternehmensweit|eigenständig|selbstständig|laufend|kontinuierlich|bundesweit|mobil|responsiv|barrierefrei|cloudbasiert|webbasiert|täglich|regelmäßig|agil|aktiv|proaktiv|maßgeblich)(e|en|er|es)$`)

func objectNounOK(w string) bool { _, ok := objectNoun(w); return ok }

func objectNoun(w string) (noun, bool) {
	low := strings.ToLower(w)
	if !unicode.IsUpper([]rune(w)[0]) {
		return noun{}, false
	}
	best, found := noun{}, 0
	for _, o := range objects {
		if strings.HasSuffix(low, o.end) && len(o.end) > found {
			best, found = o.noun, len(o.end)
		}
	}
	return best, found > 0
}

func dutyNoun(w string) (rune, bool) {
	if w == "" || !unicode.IsUpper([]rune(w)[0]) {
		return 0, false
	}
	low, best, found := strings.ToLower(strings.TrimRight(w, ",")), rune(0), 0
	for _, d := range duties {
		if strings.HasSuffix(low, d.end) && len(d.end) > found {
			best, found = d.gender, len(d.end)
		}
	}
	return best, found > 0
}

// dutyOf reads lines without a verb: "Aufbau und Wartung der Kubernetes-Cluster".
func dutyOf(words []string) (claim, bool) {
	nominative := map[rune]string{'f': "die", 'm': "der", 'n': "das"}
	i := 0
	for i < 2 && i < len(words)-1 && adjectives.MatchString(strings.ToLower(words[i])) {
		words[i] = rx(`(er|es|en|e)$`).ReplaceAllString(lowerFirst(words[i]), "") + "e"
		i++
	}
	g, ok := dutyNoun(words[i])
	if !ok {
		return claim{}, false
	}
	many := false
	out := append([]string{nominative[g]}, words[:i+1]...)
	i++
	// Further duties joined by commas and "und" before what they are about.
	for i < len(words) {
		joined := words[i] == "und" || words[i] == "sowie"
		if !joined && !strings.HasSuffix(out[len(out)-1], ",") {
			break
		}
		at := i
		if joined {
			at++
		}
		if at >= len(words) {
			return claim{}, false
		}
		g2, ok := dutyNoun(words[at])
		if !ok {
			break
		}
		if joined {
			out = append(out, "und")
		}
		if g2 != g {
			out = append(out, nominative[g2])
		}
		out, g, many, i = append(out, words[at]), g2, true, at+1
	}
	rest := strings.Join(words[i:], " ")
	// What follows has to be tied to the noun: "der ...", "von ...", "für ...".
	if rest != "" && !rx(`^(der|des|von|vom|für|bei|beim|in|im|mit|an|am|zur|zum|eines|einer|unserer|aller|und|sowie|auf|nach|neuer|interner|zentraler|verteilter|agiler|\p{Ll}+er) `).MatchString(rest+" ") {
		return claim{}, false
	}
	if strings.HasSuffix(out[len(out)-1], ",") {
		return claim{}, false
	}
	return claim{duty: strings.TrimSpace(strings.Join(out, " ") + " " + rest), many: many}, true
}

// spoken is a name of a skill that reads well inside a sentence.
func spoken(name string) bool {
	return utf8.RuneCountInString(name) <= 28 && len(strings.Fields(name)) <= 3 && !strings.ContainsAny(name, "(),;:") && strings.TrimSpace(vocab.Normalize(name)) != ""
}
