// Package prose writes plain sentences from the facts of a CV, in English and German. It adds nothing: a line it cannot
// turn into a sentence is quoted as it stands.
package prose

import (
	"regexp"
	"strings"
	"unicode"
)

// Languages.
const (
	English = "en"
	German  = "de"
)

var (
	germanRx  = regexp.MustCompile(`(?i)[äöüß]|\b(und|für|mit|von|der|die|das|den|dem|des|im|zur|zum|bei|als|eines?r?|auf|nach|über|sowie|ich|entwicklung|betreuung|aufbau|betrieb|einführung|umsetzung|wartung|leitung|verantwortlich)\b`)
	englishRx = regexp.MustCompile(`(?i)\b(and|for|with|of|the|to|in the|on|by|from|as|an?|which|that|built|build|led|lead|developed|develop|designed|design|maintained|maintain|managed|manage|i)\b`)
)

// Language tells whether a short text is English or German; empty when nothing gives it away.
func Language(text string) string {
	de, en := len(germanRx.FindAllString(text, -1)), len(englishRx.FindAllString(text, -1))
	switch {
	case de > en:
		return German
	case en > de:
		return English
	}
	return ""
}

func wordSet(s string) map[string]bool {
	out := map[string]bool{}
	for w := range strings.FieldsSeq(s) {
		out[w] = true
	}
	return out
}

var (
	verbs = wordSet(`build lead design develop maintain manage create write run operate own support deploy ship deliver implement test automate migrate improve reduce increase introduce plan coordinate mentor coach
		review analyze analyse integrate configure monitor optimize optimise refactor scale secure set work drive launch document train teach advise consult help administer architect define evaluate handle
		investigate lower move modernize modernise prepare provide replace research rewrite rebuild establish extend contribute collaborate organize organise oversee supervise take turn cut`)
	pastVerbs = wordSet(`built led wrote ran drove grew cut set made took brought taught won held oversaw kept found began spoke sold rebuilt rewrote redid gave got put became split sped shipped`)
	noVerbs   = wordSet(`need speed embed seed feed indeed experienced skilled dedicated distributed based united limited advanced detailed`)
	// participleRx ends a German line such as "Zahlungsdienste in Go entwickelt".
	participleRx = regexp.MustCompile(`(?i)^(\w*ge\w{2,}(t|en)|\w+iert|(ent|be|ver|er|über|unter)\w{3,}(t|en)|\w*(auf|ein|um|aus|an|ab|weiter|mit)ge\w+(t|en))$`)
	germanPastRx = regexp.MustCompile(`^(Entwickelte|Baute|Leitete|Betreute|Führte|Verantwortete|Implementierte|Migrierte|Automatisierte|Optimierte|Konzipierte|Erstellte|Plante|Koordinierte|Reduzierte|Verbesserte|Betrieb|Schrieb|Testete|Arbeitete)\b`)
	operationRx  = regexp.MustCompile(`^Betrieb(,| (von|vom|der|des|eines|einer|dieser|unserer|unseres|und|sowie|&|inkl\.?|im|in) )`)
	ownRx        = regexp.MustCompile(`(?i)^(responsible|accountable) for\b`)
	ownDeRx      = regexp.MustCompile(`(?i)^(verantwortlich|zuständig) für\b`)
)

// FirstPerson turns a line of a CV into a sentence of the person it is about: "Built payment services in Go" becomes
// "I built payment services in Go." ok is false when the line does not start (in German: end) with a verb it knows.
// current is whether the position is held today.
func FirstPerson(line, language string, current bool) (string, bool) {
	line = strings.TrimRight(strings.Join(strings.Fields(line), " "), " .;,")
	first, rest, _ := strings.Cut(line, " ")
	if first == "" || rest == "" {
		return "", false
	}
	if language == German {
		switch last := line[strings.LastIndex(line, " ")+1:]; {
		case ownDeRx.MatchString(line):
			return map[bool]string{true: "Ich bin ", false: "Ich war "}[current] + lowerFirst(line) + ".", true
		case germanPastRx.MatchString(line) && !Operation(line):
			return "Ich " + lowerFirst(line) + ".", true
		case participleRx.MatchString(last) && !strings.ContainsAny(line, ":,"):
			return "Ich habe " + line + ".", true
		}
		return "", false
	}
	switch w := strings.ToLower(first); {
	case ownRx.MatchString(line):
		return map[bool]string{true: "I am ", false: "I was "}[current] + lowerFirst(line) + ".", true
	case pastVerbs[w], strings.HasSuffix(w, "ed") && !noVerbs[w]:
		return "I " + lowerFirst(line) + ".", true
	case current && verbs[w]:
		return "I " + lowerFirst(line) + ".", true
	case current && verbs[strings.TrimSuffix(w, "s")]:
		return "I " + strings.TrimSuffix(w, "s") + " " + rest + ".", true
	}
	return "", false
}

// Operation reports a German line that begins with the noun "Betrieb" ("Betrieb der Plattform"), not with the verb ("Betrieb
// die Plattform").
func Operation(line string) bool { return operationRx.MatchString(line) }

// Duty writes a line of a CV as a sentence that names the employer.
func Duty(line, employer, language string, current bool) string {
	line = strings.TrimRight(strings.Join(strings.Fields(line), " "), " .;,")
	s, ok := FirstPerson(line, language, current)
	pick := func(now, before string) string {
		if current {
			return now
		}
		return before
	}
	switch {
	case ok && language == German:
		return s + pick(" Das ist Teil meiner Arbeit ", " Das war ") + Bei(employer) + "."
	case ok:
		return "At " + employer + " " + s
	case language == German:
		return pick("Zu meinen Aufgaben "+Bei(employer)+" gehört: ", "Zu meinen Aufgaben "+Bei(employer)+" gehörte: ") + line + "."
	}
	return pick("My work at "+employer+" includes: ", "My work at "+employer+" included: ") + line + "."
}

func lowerFirst(s string) string {
	r := []rune(s)
	if len(r) > 1 && unicode.IsUpper(r[1]) {
		return s
	}
	r[0] = unicode.ToLower(r[0])
	return string(r)
}

// List joins items: "a, b and c".
func List(items []string, language string) string {
	if len(items) < 2 {
		return strings.Join(items, "")
	}
	and := " and "
	if language == German {
		and = " und "
	}
	return strings.Join(items[:len(items)-1], ", ") + and + items[len(items)-1]
}

// Limit is how long a text may be; 0 is no limit.
type Limit struct{ Runes, Words, Sentences int }

var sentenceEndRx = regexp.MustCompile(`[.!?](\s+|$)`)

// Sentences splits a text behind each sentence; line breaks end one too.
func Sentences(text string) []string {
	var out []string
	for line := range strings.Lines(text) {
		from := 0
		for _, m := range sentenceEndRx.FindAllStringIndex(line, -1) {
			if s := strings.TrimSpace(line[from:m[1]]); s != "" {
				out = append(out, s)
			}
			from = m[1]
		}
		if s := strings.TrimSpace(line[from:]); s != "" {
			out = append(out, s)
		}
	}
	return out
}

// Fit cuts a text behind the last sentence that is within the limit; empty when not even the first one is.
func (l Limit) Fit(text string) string {
	text = strings.TrimSpace(text)
	if l.holds(text, len(Sentences(text))) {
		return text
	}
	out := ""
	for i, s := range Sentences(text) {
		next := strings.TrimSpace(out + " " + s)
		if !l.holds(next, i+1) {
			break
		}
		out = next
	}
	return out
}

func (l Limit) holds(text string, sentences int) bool {
	return (l.Runes == 0 || len([]rune(text)) <= l.Runes) && (l.Words == 0 || len(strings.Fields(text)) <= l.Words) && (l.Sentences == 0 || sentences <= l.Sentences)
}
