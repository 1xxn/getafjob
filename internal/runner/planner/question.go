package planner

import (
	"regexp"
	"strings"

	"github.com/1xxn/getafjob/internal/runner/browser"
	"github.com/1xxn/getafjob/internal/runner/engine"
	"github.com/1xxn/getafjob/internal/runner/executor"
)

// question is a field label read as a question: what it asks, without required marks, examples and explanations.
type question struct {
	core    string // the question itself, normalized
	raw     string // the question itself as written, for names in capitals
	label   string // the whole label, normalized
	all     string // label and hint, normalized: units and currencies stand there
	list    string // what follows a question that ends with a colon
	cleaned string // the label as written, without marks
	words   int
	// others: the label asks more than one question.
	others bool
}

var (
	markRx = regexp.MustCompile(`(?i)[*✱＊]+|\(\s*(required|optional|mandatory|erforderlich|pflichtfeld|pflichtangabe|optional & voluntary|freiwillig)\s*\)|\s+(required|erforderlich)\.?\s*$`)
	// asideRx is text in brackets: examples and explanations.
	asideRx = regexp.MustCompile(`\([^()]*\)|\[[^\[\]]*\]`)
	// abbrevRx protects abbreviations whose full stops do not end a sentence.
	abbrevRx   = regexp.MustCompile(`(?i)\b(e\.g\.|i\.e\.|z\.\s?b\.|u\.s\.a?\.?|u\.k\.|d\.h\.|bzw\.|ca\.|inkl\.|incl\.|etc\.|vs\.|no\.|nr\.|p\.a\.|jährl\.|str\.|st\.|d\.c\.|min\.|max\.|resp\.)`)
	sentenceRx = regexp.MustCompile(`[?!]+|\.(?:\s|$)|:(?:\s|$)|\n|;|\s\|\s`)
	// conditionRx is a condition every applicant meets: "if selected for this role, when can you start".
	conditionRx = regexp.MustCompile(`(?i)(^|[.:]\s+)(?:(?:if|once|falls|sollten?)\s+(?:you\s+(?:are|were|get|receive)\s+|du\s+|sie\s+|we\s+|wir\s+)?(?:an?\s+|dir\s+|ihnen\s+)?(?:selected|offered|offer|hired|successful|accepted|eingestellt)|should\s+we\s+offer)\b[^,?:]*?(?:,|\brole\b|\bposition\b),?\s*`)
	numberedRx  = regexp.MustCompile(`^\s*\(?\d{1,2}[.)]\s+`)
)

// cleanLabel removes what marks a field as required and what the extraction adds.
func cleanLabel(label string) string {
	return strings.TrimSpace(markRx.ReplaceAllString(engine.PlainLabel(label), " "))
}

// SameQuestion compares labels the way the answer bank needs it: a mark for required fields makes no other question.
// The server cuts long labels, so the start decides for those.
func SameQuestion(a, b string) bool {
	a, b = executor.Normalize(cleanLabel(a)), executor.Normalize(cleanLabel(b))
	if len(a) > len(b) {
		a, b = b, a
	}
	if a == b {
		return true
	}
	cut := strings.LastIndex(a, " ")
	return len(a) >= cutLabel && cut > 0 && strings.HasPrefix(b, a[:cut])
}

// cutLabel is safely below the length labels are cut to.
const cutLabel = 200

func readQuestion(f browser.Field) question {
	label := numberedRx.ReplaceAllString(cleanLabel(f.Label), "")
	q := question{cleaned: label, label: executor.Normalize(label), all: executor.Normalize(label + " " + f.Hint)}
	text := asideRx.ReplaceAllString(label, " ")
	if executor.Normalize(text) == "" { // "(city, country)"
		text = label
	}
	protected := abbrevRx.ReplaceAllStringFunc(conditionRx.ReplaceAllString(text, "$1"), func(s string) string {
		return strings.ReplaceAll(s, ".", "\x01")
	})
	// The sentence with the question mark is the question; without one it is the first sentence.
	var asked, plain []string
	for start := 0; start < len(protected); {
		end, next, mark := len(protected), len(protected), ""
		if m := sentenceRx.FindStringIndex(protected[start:]); m != nil {
			end, next = start+m[0], start+m[1]
			mark = protected[end:next]
		}
		s := strings.TrimSpace(strings.ReplaceAll(protected[start:end], "\x01", "."))
		if executor.Normalize(s) != "" {
			switch {
			case strings.Contains(mark, "?"):
				asked = append(asked, s)
			case strings.Contains(mark, ":") && q.list == "" && len(asked) == 0 && yesNoRx.MatchString(executor.Normalize(s)):
				asked = append(asked, s) // "Are you based in one of these countries: ...?"
				q.list = strings.ReplaceAll(protected[next:], "\x01", ".")
				next = len(protected)
			default:
				plain = append(plain, s)
			}
		}
		start = next
	}
	switch {
	case len(asked) > 0:
		q.raw = asked[0]
		q.others = len(asked) > 1
	case len(plain) > 0:
		q.raw = plain[0]
	default:
		q.raw = label
	}
	q.core = executor.Normalize(q.raw)
	q.words = len(strings.Fields(q.core))
	return q
}

var (
	// followUpRx starts a question that depends on another answer.
	followUpRx = regexp.MustCompile(`^(if|falls|wenn|sofern|in case|until when|bis wann|following on|when applicable|where applicable|otherwise|and |oder )\b`)
	// writeRx starts a question that wants the applicant's own words.
	writeRx = regexp.MustCompile(`^(please )?(briefly |kurz )?(describe|tell|explain|walk us|elaborate|outline|summari[sz]e|give (us )?an? (example|overview)|share (a|an|one|two|your (experience|approach|thoughts|view))|record|beschreib\w*|erzaehl\w*|erklaer\w*|schilder\w*|erlaeuter\w*|why|warum|wieso|weshalb|how (do|would|did|have|many people)|what (excites|motivates|attracts|interests|makes|experience|do you (know|like|think)|did you)|was (reizt|motiviert|begeistert|spricht))\b`)
	// someoneRx: the question is about another person.
	someoneRx = regexp.MustCompile(`\b(referr\w*|refer|referral|empfohlen|empfehl\w*|relatives?|family members?|angehoerige\w*|verwandt\w*|emergency|notfall\w*|managers?|supervisor|vorgesetzte\w*|references?|referenz\w*|recruiter|spouse|partner|friends?|colleague\w*|school|university|agency|company|firma|arbeitgeber|employer)\b`)
	// yesNoRx starts a question one answers with yes or no.
	yesNoRx = regexp.MustCompile(`(^|\b(and|or|oder|und) )(please confirm (that|whether|if)|do|does|did|are|is|am|will|would|can|could|have|has|may|should|i am|i have|ich (habe|bin)|hast|habe|haben|bist|sind|ist|wirst|werden|kannst|koennen|koenntest|darfst|duerfen|benoetig\w+|brauch\w+|verfueg\w+|besitz\w+|moechtest|wuerdest|wuerden) `)
)

const (
	// otherPeople are not the applicant, whatever is asked about them.
	otherPeople = `(partner|spouse|wife|husband|famil(y|ies)|relatives|child(ren)?|kids|parents|landlord|team|clients?|customers?|boss|manager|colleagues?|friends?|company|employer|users?|partner\w*|ehe\w+|familie|kinder|eltern|vermieter|chef\w*|kund\w+|kolleg\w+)`
)

var (
	// othersRx: the subject of the question is somebody else, or something of theirs.
	othersRx = regexp.MustCompile(`^\w+ (dein|ihr|euer)\w* (\w+ )?` + otherPeople + `\b|\b(do|does|did|is|are|was|were|has|have|will|would|can|could) (your|the|our|any|dein\w*|ihr\w*) (\w+ )?` + otherPeople + `\b|\b(your|dein\w*|ihr\w*) (current |own |aktuell\w* )?` + otherPeople + `( s|s) \w+\b|\b(relocate|move|bring) (with )?your ` + otherPeople + `\b`)
	// againstRx turns a question round: a yes says that it does not suit them.
	againstRx = regexp.MustCompile(`\b(do|would|will|is|are|does|have|hast|ist|waere\w*|spricht) .{0,80}\b(mind|object(ions?)?( to)?|a problem|problems? (with|for)|an issue|issues? with|too (much|many|far|long)|against|oppose\w*|refuse|decline|unable to|any reason|gegen|dagegen|problem|stoer\w*)\b`)
	// lookingBackRx: what somebody has done or knows about, not what they are or want.
	lookingBackRx = regexp.MustCompile(`^(do you know|are you aware|weisst du|wissen sie) (the|what|how|why|that|if|whether|was|wie|dass|ob)\b|\bof (your|the) (\w+ )?(last|previous|former|child|partner)\b|^(did|had|were) you\b|\bexpectations (of|about) (our|the|us)\b|^(do you have|have you|did you|are you (familiar|experienced)|hast du|haben sie|verfuegst du)\b.*\b(experience|experienced|familiar|implement\w*|managed|handled|process(es)?|erfahrung\w*)\b|\b(favou?rite|like to (visit|see|travel)|ever been (refused|denied|rejected|revoked|cancell?ed)|(been|was|were) (refused|denied|rejected|revoked))\b`)
)

// elsewhere reports a question whose words belong to a rule but whose subject does not: "How much notice does your
// landlord need?"
func (q question) elsewhere() bool {
	return othersRx.MatchString(q.core) || lookingBackRx.MatchString(q.core) || againstRx.MatchString(q.core)
}

func (q question) followUp() bool { return followUpRx.MatchString(q.core) }
func (q question) essay() bool    { return writeRx.MatchString(q.core) }
func (q question) yesNo() bool    { return yesNoRx.MatchString(q.core) }
