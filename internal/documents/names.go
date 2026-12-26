package documents

import (
	"regexp"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/1xxn/getafjob/internal/platform/prose"
	"github.com/1xxn/getafjob/internal/platform/vocab"
)

// inText is a company's name as one writes it in a sentence: without signs, very long ones without their explanation.
func inText(name string) string {
	name = strings.NewReplacer("®", "", "™", "").Replace(strings.TrimSpace(name))
	if utf8.RuneCountInString(name) > 40 {
		if head, _, ok := strings.Cut(name, " Gesellschaft "); ok {
			return head
		}
		return shortName(name)
	}
	return name
}

// titlePairs are German job titles and what they are called in English.
var titlePairs = [][2]string{
	{"Fachinformatiker für Systemintegration", "IT Systems Specialist"}, {"Fachinformatikerin für Systemintegration", "IT Systems Specialist"},
	{"Fachinformatiker für Anwendungsentwicklung", "Software Developer"}, {"Fachinformatikerin für Anwendungsentwicklung", "Software Developer"},
	{"Softwareentwickler", "Software Developer"}, {"Software-Entwickler", "Software Developer"}, {"Anwendungsentwickler", "Application Developer"}, {"Webentwickler", "Web Developer"},
	{"Backend-Entwickler", "Backend Developer"}, {"Backendentwickler", "Backend Developer"}, {"Frontend-Entwickler", "Frontend Developer"}, {"Frontendentwickler", "Frontend Developer"},
	{"Java-Entwickler", "Java Developer"}, {"Systemadministrator", "System Administrator"}, {"IT-Administrator", "IT Administrator"}, {"Netzwerkadministrator", "Network Administrator"},
	{"Datenbankadministrator", "Database Administrator"}, {"Projektmanager", "Project Manager"}, {"IT-Projektmanager", "IT Project Manager"}, {"Projektleiter", "Project Manager"}, {"IT-Projektleiter", "IT Project Manager"},
	{"Produktmanager", "Product Manager"}, {"Teamleiter", "Team Lead"}, {"Datenanalyst", "Data Analyst"}, {"Softwarearchitekt", "Software Architect"}, {"Werkstudent", "Working Student"}, {"Praktikant", "Intern"},
	{"IT-Berater", "IT Consultant"}, {"Softwaretester", "Software Tester"}, {"IT-Techniker", "IT Technician"}, {"Dateningenieur", "Data Engineer"},
}

var germanTitleRx = regexp.MustCompile(`(?i)(entwickler|techniker|administrator|leiter|berater|architekt|informatiker|betreuer|praktikant|werkstudent|mitarbeiter|spezialist|ingenieur|analyst|referent|kaufmann|kauffrau|koordinator)(in)?\b|ä|ö|ü|ß|\b(für|im|und|der)\b`)

// titleIn is a job title in the language of a letter: English ones stand in German letters as they are, German ones have an
// English name or none at all.
func titleIn(title, language string) string {
	title = strings.TrimSpace(bracketRx.ReplaceAllString(strings.TrimSpace(title), ""))
	if head, _, ok := strings.Cut(title, " | "); ok {
		title = head
	}
	if language == prose.German {
		return title
	}
	level, rest := "", title
	if first, r, ok := strings.Cut(title, " "); ok && seniorRx.MatchString(" "+strings.ToLower(first)+" ") || strings.HasPrefix(title, "Junior ") {
		level, rest = first+" ", r
	}
	for _, p := range titlePairs {
		if strings.EqualFold(rest, p[0]) || strings.EqualFold(rest, p[0]+"in") {
			return level + p[1]
		}
	}
	if germanTitleRx.MatchString(title) && !doerEnRx.MatchString(title) {
		return ""
	}
	return title
}

var doerEnRx = regexp.MustCompile(`(?i)\b(engineer|developer|administrator|architect|analyst|consultant|scientist|manager|lead|specialist|technician|administrator|officer|designer|owner|intern)$`)

var numbers = map[string][]string{
	prose.English: {"", "one", "two", "three", "four", "five", "six", "seven", "eight", "nine", "ten", "eleven", "twelve"},
	prose.German:  {"", "ein", "zwei", "drei", "vier", "fünf", "sechs", "sieben", "acht", "neun", "zehn", "elf", "zwölf"},
}

func number(n int, language string) string {
	if words := numbers[language]; n > 0 && n < len(words) {
		return words[n]
	}
	return strconv.Itoa(n)
}

var germanMonths = []string{"Januar", "Februar", "März", "April", "Mai", "Juni", "Juli", "August", "September", "Oktober", "November", "Dezember"}

func dateIn(t time.Time, language string) string {
	if language == prose.German {
		return strconv.Itoa(t.Day()) + ". " + germanMonths[t.Month()-1] + " " + strconv.Itoa(t.Year())
	}
	return t.Format("2 January 2006")
}

var (
	atOnceRx = words(`sofort|ab sofort|immediate(ly)?|now|asap|jederzeit|right away`)
	noticeRx = regexp.MustCompile(`(?i)^\s*(\d{1,2}|ein(?:en|em)?|one|two|zwei|three|drei|four|vier|six|sechs)[ -]*(wochen?|weeks?|monate?n?|months?)(.*)$`)
	endRx    = regexp.MustCompile(`(?i)(monatsende|ende des monats|end of (?:the |a )?month)|(quartalsende|ende des quartals|end of (?:the |a )?quarter)`)
)

// startSentence says when they can start, from the date or the notice period they typed; empty when neither can be read.
func startSentence(p Person, language string, now time.Time) string {
	de := language == prose.German
	for _, layout := range []string{time.DateOnly, "02.01.2006", "2.1.2006", "2006-01"} {
		if t, err := time.Parse(layout, strings.TrimSpace(p.Start)); err == nil {
			if t.After(now) {
				return map[bool]string{true: "ich kann ab dem " + dateIn(t, language) + " anfangen", false: "I can start on " + dateIn(t, language)}[de]
			}
			return map[bool]string{true: "ich kann sofort anfangen", false: "I can start right away"}[de]
		}
	}
	if atOnceRx.MatchString(vocab.Normalize(p.Start)) {
		return map[bool]string{true: "ich kann sofort anfangen", false: "I can start right away"}[de]
	}
	m := noticeRx.FindStringSubmatch(p.Notice)
	if m == nil {
		m = noticeRx.FindStringSubmatch(p.Start)
	}
	if m == nil {
		return ""
	}
	n, err := strconv.Atoi(m[1])
	if err != nil {
		n = map[string]int{"on": 1, "ei": 1, "tw": 2, "zw": 2, "th": 3, "dr": 3, "fo": 4, "vi": 4, "si": 6, "se": 6}[strings.ToLower(m[1])[:2]]
	}
	month := strings.HasPrefix(strings.ToLower(m[2]), "mo")
	end := endRx.FindStringSubmatch(m[3])
	if de {
		unit := map[bool][2]string{true: {"einen Monat", " Monate"}, false: {"eine Woche", " Wochen"}}[month]
		s := unit[0]
		if n != 1 {
			s = number(n, language) + unit[1]
		}
		if end != nil {
			s += map[bool]string{true: " zum Monatsende", false: " zum Quartalsende"}[end[1] != ""]
		}
		return "meine Kündigungsfrist beträgt " + s
	}
	s := number(n, language) + map[bool]string{true: " month", false: " week"}[month] + map[bool]string{false: "s"}[n == 1]
	if end != nil {
		s += map[bool]string{true: " to the end of a month", false: " to the end of a quarter"}[end[1] != ""]
	}
	return "my notice period is " + s
}

var payRxOf = regexp.MustCompile(`(\d{2,3})[.,' ]?(\d{3})|(\d{2,3})\s?[kK]\b`)

// paySentence says the expected pay. The profile holds it in euros, so a job in Switzerland gets none.
func paySentence(p Person, r Reading, language string) string {
	if p.Salary == "negotiable" { // profile.Negotiable
		return map[bool]string{true: "mein Gehaltswunsch ist verhandelbar", false: "my salary expectation is negotiable"}[language == prose.German]
	}
	m := payRxOf.FindStringSubmatch(p.Salary)
	if m == nil || r.Swiss {
		return ""
	}
	head, tail := m[1], m[2]
	if m[3] != "" {
		head, tail = m[3], "000"
	}
	if language == prose.German {
		return "meine Gehaltsvorstellung liegt bei " + head + "." + tail + " Euro brutto im Jahr"
	}
	return "my salary expectation is " + head + "," + tail + " euros gross a year"
}

// speaks says which languages they speak, of those a posting asks for; the language of the letter shows itself.
func speaks(p Person, r Reading, language string) string {
	var out []string
	for _, w := range r.Wants {
		if w.Kind != KindLanguage || w.Key == language {
			continue
		}
		for _, l := range p.Languages {
			if languageKey(l.Name) != w.Key {
				continue
			}
			name := l.Name
			for _, n := range languageNames {
				if n.key == w.Key {
					name = map[bool]string{true: n.de, false: n.en}[language == prose.German]
				}
			}
			code := levelRx.FindStringSubmatch(vocab.Normalize(l.Level))
			switch level := levelOf(l.Level); {
			case level == 6 && code == nil:
				out = append(out, name+map[bool]string{true: " ist meine Muttersprache", false: " is my first language"}[language == prose.German])
			case code != nil && language == prose.German:
				out = append(out, name+" spreche ich auf dem Niveau "+strings.ToUpper(code[1]))
			case code != nil:
				out = append(out, "I speak "+name+" at "+strings.ToUpper(code[1])+" level")
			case level >= 5 && language == prose.German:
				out = append(out, name+" spreche ich fließend")
			case level >= 5:
				out = append(out, "I speak "+name+" fluently")
			case level == 4 && language == prose.German:
				out = append(out, name+" spreche ich gut")
			case level == 4:
				out = append(out, "I speak good "+name)
			}
		}
	}
	return prose.List(out[:min(len(out), 2)], language)
}
