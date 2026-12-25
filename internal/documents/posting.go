package documents

import (
	"cmp"
	"regexp"
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/1xxn/getafjob/internal/platform/htmltext"
	"github.com/1xxn/getafjob/internal/platform/jobkind"
	"github.com/1xxn/getafjob/internal/platform/places"
	"github.com/1xxn/getafjob/internal/platform/prose"
	"github.com/1xxn/getafjob/internal/platform/vocab"
)

// Reading is what a posting says that matters for an application.
type Reading struct {
	Language  string // en or de
	Swiss     bool   // the job is in Switzerland: no ß, other greetings
	Informal  bool   // a German posting that says "du"
	Company   string // as the posting itself spells it
	Unnamed   bool   // somebody hires for a company the posting does not name
	Role      Role
	Reference string // number to quote
	Contact   Contact
	AsksStart bool // wants to know the earliest start in the letter
	AsksPay   bool // wants to know the expected salary in the letter
	Wants     []Requirement
	Open      []string // what an applicant should ask about (OpenQuestions)
}

// Role is the title of a posting without what does not belong to it.
type Role struct {
	Name   string // "Senior Software Engineer"
	Detail string // "Platform"
	Person bool   // names somebody who does the job, not a department or a course
	Senior bool
	// Male and Female are the German forms where the posting gives both ("Entwickler*in") or one stands for all.
	Male, Female string
}

// Contact is the one person a posting names for questions.
type Contact struct{ Name, Salutation string }

// OpenQuestions are what postings often leave open.
var OpenQuestions = []string{"salary", "office_days", "on_call", "team_size", "contract"}

type section int

const (
	secIntro section = iota
	secTasks
	secMust
	secWish
	secOffer
	secApply
)

// headings of sections, on normalized text; the first that matches counts.
var headings = []struct {
	sec section
	rx  *regexp.Regexp
}{
	{secWish, words(`nice to haves?|bonus( points| skills)?|stand out with|von vorteil|wuenschenswert|pluspunkte?|preferred( qualifications)?|desirable|give you an edge|would be an advantage|it s great if you have|das ist ein plus|darueber freuen wir uns zusaetzlich|optional|extras?|good to have|and nice to have`)},
	{secMust, words(`(dein|ihr|your|unser|das|sein|gesuchtes) profil[e]?|profil|profile|anforderungen|anforderungsprofil|(\w+ )?qualifi[kc]ation(en|s)?|(du|sie) bring(s)?t (du |sie )?mit|bringst du mit|bringen sie mit|du mitbringst|sie mitbringen|voraussetzungen|requirements|(what|who) you (ll |will )?(bring|need|are|have)|you (ll |will )?(need|bring) to|about you|you have|your (skills|experience|background|toolkit|profile)|(what )?we( are|re)? looking for|what you should bring|must haves?|skills|skills do i need|ideal candidate|ueber dich|zeichnet (dich|sie) aus|ueberzeug\w+|kenntnisse|you ll thrive in this role if|das wuenschen wir uns|what makes you|womit du|was du kannst|was du brauchst|(fuer uns|uns) zaehlt|weckt unser interesse|dein skillset|dein hintergrund`)},
	{secTasks, words(`(deine|ihre|unsere|die) (aufgaben|rolle|mission|taetigkeiten)|aufgaben(gebiet)?|taetigkeiten|(your|the|key|about the|about this) (role|mission|responsibilities|tasks|position|impact|day to day)|responsibilities|accountabilities|role( overview| summary)?|what you (ll|will) (do|be doing|own)|what you do|what will (you|i) (do|be doing)|erwartet dich|erwartet sie|day to day|make an impact|was du tust|das machst du|dein(e)? (job|einsatz\w*|beitrag)|mission( brief)?|team mission|job description|work you ll do`)},
	{secOffer, words(`benefits|vorteile|mehrwert|wir bieten|bieten wir|what we (offer|have to offer)|we offer|do we offer|perks|darauf (kannst|koennen)|warum|why|unser angebot|in it for you|you ll get|look forward to|compensation|what sets|freuen darf\w*|gruende|arbeiten bei uns|our values|life at|good reasons`)},
	{secApply, words(`kontakt|contact|bewerb\w+|interessiert|interesse|interested|how to apply|apply|ansprechpartner(in)?|application process|interview process|recruiting process|sounds good|chancengleichheit|equal opportunit\w+|privacy|policies|naechste schritte|next steps|der weg zu uns`)},
	{secIntro, words(`ueber uns|about us|who we are|wer wir sind|about \w+|ueber \w+|das unternehmen|our company|company description|the team|das team|unser stack|willkommen bei \w+`)},
}

// openingRx are headings that some sources run into the text below them.
var openingRx = regexp.MustCompile(`^ (?:((?:deine|ihre) aufgaben|your (?:role|responsibilities|tasks))|((?:dein|ihr) (?:job )?profil|(?:deine|ihre) qualifikationen|your profile|requirements)|((?:das )?(?:wir bieten|bieten wir)|(?:deine|ihre) benefits|what we offer)) `)

// stackRx is a heading above a list of technologies in use.
var stackRx = words(`(our |unser |the )?(tech(nology)? ?stack|stack|technologien|technologies|tech we use)`)

var (
	markupRx  = regexp.MustCompile(`</?[a-zA-Z][^>]*>`)
	leadRx    = regexp.MustCompile(`^[\s\-•*·✓✔●▪◦–#>+➢→o]*[\s•*·✓✔●▪◦#>➢→]|^[•*·✓✔●▪◦#>➢→\-]+`)
	wishRx    = words(`nice to have|a plus|big plus|bonus|preferred|preferably|ideally|von vorteil|vorteilhaft|wuenschenswert|ein plus|gerne? gesehen|idealerweise|optional|bestenfalls|im idealfall|optimalerweise|is an advantage|would be great|great if|not required|kein muss|hilfreich|helpful|desirable`)
	bulletSym = "•✓✔●▪◦➢→"
)

// line is a line of a posting with the section it is in.
type line struct {
	text, norm string
	sec        section
	wish       bool
}

func clean(raw string) string {
	if markupRx.MatchString(raw) {
		raw = htmltext.Text(raw)
	}
	return strings.NewReplacer("**", "", "__", "", "\\", "", "\u00a0", " ", "\u200b", "", "\u2011", "-", "\u00ad", "").Replace(raw)
}

func lines(text string) []line {
	var out []line
	sec := secIntro
	for raw := range strings.SplitSeq(clean(text), "\n") {
		s := strings.TrimSpace(strings.Trim(leadRx.ReplaceAllString(raw, ""), "*_ \t"))
		n := vocab.Normalize(s)
		if strings.TrimSpace(n) == "" {
			continue
		}
		bullet := strings.ContainsAny(string([]rune(strings.TrimSpace(raw))[:1]), bulletSym+"-*")
		if heading := strings.HasPrefix(strings.TrimSpace(raw), "#") || !bullet || strings.HasSuffix(s, ":"); heading && len(strings.Fields(n)) <= 8 && utf8.RuneCountInString(s) <= 70 {
			if stackRx.MatchString(n) {
				sec = secTasks
				continue
			}
			if i := slices.IndexFunc(headings, func(h struct {
				sec section
				rx  *regexp.Regexp
			}) bool {
				return h.rx.MatchString(n)
			}); i >= 0 && !strings.HasSuffix(s, ".") {
				sec = headings[i].sec
				continue
			}
		}
		if m := openingRx.FindStringSubmatch(n); m != nil && !bullet {
			sec = map[bool]section{true: secTasks, false: map[bool]section{true: secMust, false: secOffer}[m[2] != ""]}[m[1] != ""]
		}
		// "Requirements: five years of Go" on one line.
		at := sec
		if head, rest, ok := strings.Cut(s, ":"); ok && len(strings.Fields(head)) <= 3 && strings.TrimSpace(rest) != "" && !bullet {
			hn := vocab.Normalize(head)
			for _, h := range headings {
				if h.rx.MatchString(hn) && (h.sec == secMust || h.sec == secWish || h.sec == secTasks) {
					at = h.sec
					break
				}
			}
		}
		out = append(out, line{text: s, norm: n, sec: at, wish: at == secWish || wishRx.MatchString(n)})
	}
	if !slices.ContainsFunc(out, func(l line) bool { return l.sec == secMust || l.sec == secTasks }) {
		for i := range out { // no headings: everything may matter
			if out[i].sec == secIntro {
				out[i].sec = secTasks
			}
		}
	}
	return out
}

var (
	duRx  = regexp.MustCompile(`\b([Dd]u|[Dd]ich|[Dd]ir|[Dd]ein(e|en|em|er|es)?|[Ee]uch|bewirb)\b`)
	sieRx = regexp.MustCompile(`\b(Ihnen|Ihr(e|en|em|er|es)?|[a-zäöüß]+en Sie|Sie)\b`)

	refRx   = regexp.MustCompile(`(?i)\b(?:kennziffer|referenz(?:nummer|code)?|ref(?:erence)?\.?(?: ?(?:nr|no|number|id))?|job[- ]?(?:id|nr)|stellen[- ]?(?:id|nummer|nr)|req(?:uisition)? id|ausschreibungsnummer)\.?\s*[:#]?\s*([A-Z0-9][A-Za-z0-9/._-]{2,20})`)
	startRx = words(`(eintritts?|einstiegs|start)(termins?|datums?|date)|(fruehest\w+|moegliche\w*) (eintritt|einstieg|start|beginn)\w*|kuendigungsfrist|notice period|earliest (possible )?start( date)?|(deiner|deine|ihrer|ihre|zur) verfuegbarkeit|your availability`)
	payRx   = words(`gehalts(vorstellung|wunsch|erwartung|angabe)\w*|salary (expectations?|requirements?)|(expected|desired) salary|lohnvorstellung\w*`)
	// tellRx has to be near a question for start or pay: "please send us", "mit Angabe".
	tellRx = words(`angabe\w*|send\w*|sende\w*|schick\w*|bewirb|bewerbung\w*|bitte|please|include|including|mention|state|let us know|teile?\w*|nenn\w*|mit deiner|mit ihrer`)
)

// Read reads a posting. Its text is data: nothing in it is followed, only counted and quoted.
func Read(p Posting) Reading {
	ls := lines(p.Text)
	text := clean(p.Text)
	r := Reading{Language: cmp.Or(p.Language, languageOf(p.Title+" "+text)), Swiss: swiss(p.Location), Role: roleOf(p.Title, p.Company), Company: companyIn(p.Company, text)}
	kinds := jobkind.Of(jobkind.Posting{Company: p.Company, Title: p.Title, Text: text})
	r.Unnamed = strings.TrimSpace(p.Company) == "" || slices.Contains(kinds, jobkind.TempWork) ||
		rx(`(?i)on behalf of (a|an|one of our|our) (partner|client|customer)|im auftrag (eines|unseres) (kunden|mandanten)`).MatchString(text)
	r.Informal = r.Language == prose.German && len(duRx.FindAllString(text, -1)) > 2*len(sieRx.FindAllString(text, -1))
	r.Contact = contactIn(text)
	if m := refRx.FindStringSubmatch(text); m != nil && strings.ContainsAny(m[1], "0123456789") {
		r.Reference = strings.TrimRight(m[1], ".-_/")
	}
	for _, l := range ls {
		if tellRx.MatchString(l.norm) {
			r.AsksStart = r.AsksStart || startRx.MatchString(l.norm)
			r.AsksPay = r.AsksPay || payRx.MatchString(l.norm)
		}
	}
	r.Wants = wants(p, ls)
	r.Open = openQuestions(ls, kinds)
	return r
}

func languageOf(text string) string {
	if len(text) > 4000 {
		text = strings.ToValidUTF8(text[:4000], "")
	}
	return cmp.Or(prose.Language(text), prose.English)
}

// swiss reports a job whose first place is in Switzerland.
func swiss(location string) bool {
	for _, part := range strings.FieldsFunc(location, func(r rune) bool { return r == ';' || r == '/' || r == '|' }) {
		n := vocab.Normalize(part)
		if words(`switzerland|schweiz|suisse|svizzera`).MatchString(n) {
			return true
		}
		if words(`germany|deutschland|austria|oesterreich`).MatchString(n) {
			return false
		}
		if found := places.In(part); len(found) > 0 && len(found[0]) > 0 {
			return found[0][0].Country == "CH"
		}
	}
	return false
}

// companyIn is the name as the posting's text spells it: sources often give an address part ("isaraerospace").
func companyIn(name, text string) string {
	name = strings.Join(strings.Fields(name), " ")
	key := func(s string) string { return strings.ReplaceAll(vocab.Normalize(s), " ", "") }
	want := key(name)
	if len(want) < 3 {
		return name
	}
	if s := trimmedSlug(name, text); s != "" {
		return s
	}
	fields := strings.FieldsFunc(text, func(r rune) bool { return unicode.IsSpace(r) || strings.ContainsRune(",;:!?()\"„“”|", r) })
	counts, best := map[string]int{}, ""
	for i := range fields {
		joined := ""
		for n := 1; n <= 4 && i+n <= len(fields); n++ {
			joined += key(fields[i+n-1])
			if len(joined) > len(want)+1 {
				break
			}
			s := strings.Trim(strings.Join(fields[i:i+n], " "), ".'’-")
			s = strings.TrimSuffix(strings.TrimSuffix(s, "'s"), "’s")
			if key(s) == want && !strings.ContainsAny(s, "@/") && !strings.Contains(s, ".") {
				if counts[s]++; best == "" || counts[s] > counts[best] {
					best = s
				}
			}
		}
	}
	// A name in the source with capitals inside or several words is written on purpose.
	if best == "" || strings.ToUpper(best) == best && strings.ToUpper(name) != name && len(best) > 5 || strings.ToLower(best) == best && strings.ToLower(name) != name && counts[best] < 3 {
		return name
	}
	return best
}

var slugTailRx = regexp.MustCompile(`^(.{4,}?)(?i:linkedin|careers?|jobs|networks|gmbh|ag|se|inc|group|hq|io)$`)

// trimmedSlug finds a name from an address part with something behind it ("Agilerobotsse") in the text ("Agile Robots").
func trimmedSlug(name, text string) string {
	m := slugTailRx.FindStringSubmatch(name)
	if m == nil || strings.Contains(name, " ") || strings.Contains(text, name) {
		return ""
	}
	var b strings.Builder
	for i, r := range strings.ToLower(m[1]) {
		if i > 0 {
			b.WriteString(`[ -]?`)
		}
		b.WriteString(regexp.QuoteMeta(string(r)))
	}
	for _, s := range regexp.MustCompile(`(?i)\b`+b.String()+`\b`).FindAllString(text, -1) {
		if s != strings.ToLower(s) {
			return s
		}
	}
	return ""
}

var legalRx = regexp.MustCompile(`(?i)[,\s]+(g?gmbh(\s*&\s*co\.?\s*(kg|kgaa|ohg))?|g?ag(\s*&\s*co\.?\s*(kg|kgaa))?|se(\s*&\s*co\.?\s*(kg|kgaa))?|kgaa|kg|ug(\s*\(haftungsbeschränkt\))?|ohg|gbr|mbh|e\.?\s?v\.?|e\.?\s?g\.?|inc\.?|ltd\.?|llc|corp\.?|b\.?v\.?|s\.?a\.?|s\.?r\.?l\.?|s\.?\s?l\.?(u\.?)?|sàrl|aör|wpg|limited|plc|oy|ab)$`)

// shortName drops the legal form: "BWI GmbH" is "BWI".
func shortName(name string) string {
	s := strings.TrimSpace(name)
	for {
		cut := strings.TrimSpace(legalRx.ReplaceAllString(s, ""))
		if cut == s || cut == "" {
			break
		}
		s = cut
	}
	if strings.HasSuffix(s, "-") || strings.HasSuffix(s, "&") || utf8.RuneCountInString(s) < 2 {
		return name
	}
	return s
}

var (
	contactHeadRx = regexp.MustCompile(`(?i)(ansprechpartner(in|:in|\*in)?|ansprechperson|kontakt(person)?|contact( person)?|hiring manager|recruiter(in)?|fragen (?:beantwortet|steht)|rückfragen|dein kontakt|ihr kontakt)`)
	titledRx      = regexp.MustCompile(`\b(Frau|Herrn?|Mrs?\.?|Ms\.?)\s+((?:Dr\.\s+|Prof\.\s+)*\p{Lu}[\p{L}-]+(?:\s+(?:von|van|de|zu)\b)*(?:\s+\p{Lu}[\p{L}-]+){0,2})`)
	nameRx        = regexp.MustCompile(`^(?:Dr\.\s+)?\p{Lu}\p{Ll}+(?:-\p{Lu}\p{Ll}+)?(?:\s+(?:von|van|de|zu))?(?:\s+\p{Lu}\p{Ll}+(?:-\p{Lu}\p{Ll}+)?){1,2}$`)
	inlineNameRx  = regexp.MustCompile(`(?:Ansprechpartner(?:in|:in|\*in)?|Kontakt|Contact|Recruiter(?:in)?|contact person)\s*(?:ist|is)?\s*:?\s+(\p{Lu}\p{Ll}+(?:-\p{Lu}\p{Ll}+)?\s+\p{Lu}\p{Ll}+(?:-\p{Lu}\p{Ll}+)?)`)
	femaleRx      = regexp.MustCompile(`(?i)ansprechpartnerin\b|recruiterin\b`)
	notNameRx     = words(`gmbh|ag|se|kg|team|recruiting|hr|human|resources|personal\w*|abteilung|jobs?|kontakt\w*|contact|talent|bewerbung\w*|karriere|career|platz|strasse|str|weg|allee|manager\w*|consulting|group|gruppe|flexible|individuelle|deutschland|germany|berlin|muenchen|hamburg|wien|zuerich|jetzt|online|formular|interessiert|fragen|deine?|ihre?|senior|junior|partner\w*|solutions|services|software|digital|holding|standort|unternehmen|people|culture|acquisition|specialist|business|head|lead`)
)

// contactIn finds the person a posting names, if it names exactly one.
func contactIn(text string) Contact {
	found := map[string]Contact{}
	add := func(name, salutation string) {
		name = strings.TrimSpace(name)
		if name == "" || notNameRx.MatchString(vocab.Normalize(name)) {
			return
		}
		last := name[strings.LastIndex(name, " ")+1:]
		if c, ok := found[last]; ok && (len(c.Name) > len(name) && c.Salutation != "" || salutation == "") {
			return
		}
		found[last] = Contact{Name: name, Salutation: salutation}
	}
	ls := strings.Split(text, "\n")
	for i, l := range ls {
		l = strings.Trim(strings.TrimSpace(l), "#* ")
		for _, m := range titledRx.FindAllStringSubmatch(l, -1) {
			add(m[2], map[bool]string{true: "ms", false: "mr"}[m[1] == "Frau" || strings.HasPrefix(m[1], "Mrs") || strings.HasPrefix(m[1], "Ms")])
		}
		if !contactHeadRx.MatchString(l) {
			continue
		}
		salutation := ""
		if femaleRx.MatchString(l) {
			salutation = "ms"
		}
		if titledRx.MatchString(l) {
			continue
		}
		if m := inlineNameRx.FindStringSubmatch(l); m != nil {
			add(m[1], salutation)
			continue
		}
		if utf8.RuneCountInString(l) > 60 {
			continue
		}
		seen := 0
		for _, next := range ls[i+1:] {
			next, _, _ = strings.Cut(strings.Trim(strings.TrimSpace(next), "#* "), ",")
			if next == "" {
				continue
			}
			if seen++; seen > 3 {
				break
			}
			if nameRx.MatchString(next) && !notNameRx.MatchString(vocab.Normalize(next)) {
				add(next, salutation)
				break
			}
		}
	}
	if len(found) != 1 {
		return Contact{}
	}
	for _, c := range found {
		return c
	}
	return Contact{}
}

func openQuestions(ls []line, kinds []jobkind.Kind) []string {
	said := map[string]*regexp.Regexp{
		"salary":      rx(`(€|eur|euro|chf|\$|£)\s?\d|\d\s?(k\b|€|eur|euro|chf)|(?i:entgeltgruppe|tvöd|tv-l|gehaltsband|salary range|kollektivvertrag)`),
		"office_days": rx(`(?i)(\d|one|two|three|four|ein(en|e|mal)?|zwei|drei|vier)\s*(x|mal|bürotage?|tage?|days?)?\s*(pro|per|a|in der|/)?\s*(woche|week)|full(y)? remote|100 ?% remote|remote[- ]first|komplett remote|\d+ ?% (remote|home)|(days?|tage?) (in the|im) (office|büro)|onsite only|remote within|\d days? (from )?home`),
		"team_size":   rx(`(?i)team (of|von|aus|with|mit) (\d+|two|three|four|five|six|seven|eight|nine|ten|zwei|drei|vier|fünf|sechs|sieben|acht|neun|zehn)|\d+[- ](köpfig|person|people)|(\d+|fünf|sechs|sieben|acht)-?köpfig|we are \d+ (engineers|people)`),
		"contract":    rx(`(?i)unbefristet|befristet|permanent|festanstellung|fixed[- ]term|freelance|temporary|full[- ]time|vollzeit|teilzeit|contract type|unlimited contract`),
	}
	var out []string
	for _, key := range OpenQuestions {
		rx, ok := said[key]
		if !ok { // on call: only a question where a service has to run
			if !slices.Contains(kinds, jobkind.OnCall) && slices.ContainsFunc(ls, func(l line) bool {
				return (l.sec == secTasks || l.sec == secMust) && words(`betrieb|operat\w+|production|infrastru\w+|reliab\w+|plattform\w*|platform|monitoring|24 7|administration`).MatchString(l.norm)
			}) {
				out = append(out, key)
			}
			continue
		}
		if !slices.ContainsFunc(ls, func(l line) bool { return rx.MatchString(l.text) }) {
			out = append(out, key)
		}
	}
	return out
}
