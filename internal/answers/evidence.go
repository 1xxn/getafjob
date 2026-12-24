package answers

import (
	"regexp"
	"slices"
	"strings"
)

// checker holds a reply of the model against the profile and the posting. What it cannot confirm is dropped.
type checker struct {
	items   map[string]item
	profile string // words of the whole profile as it was sent
	source  string // words of profile, posting and question texts
	mine    []string
	posted  []string // technologies the posting names
	names   string   // profile and posting as written
}

func newChecker(k Knowledge, in modelInput) *checker {
	c := &checker{items: map[string]item{}}
	var texts []string
	for _, it := range in.Profile {
		c.items[it.Key] = it
		texts = append(texts, it.Text)
	}
	all := strings.Join(texts, "\n")
	posting := k.Job.Company + "\n" + k.Job.Title + "\n" + in.Posting.Text
	c.profile = " " + words(all) + " "
	c.source = c.profile + words(posting) + " "
	c.mine, c.posted = techsIn(all), techsIn(posting)
	c.names = all + "\n" + posting
	return c
}

// techsIn returns the technologies a text names, by key.
func techsIn(text string) []string {
	var out []string
	ws := strings.Fields(words(text))
	for i := 0; i < len(ws); {
		n := min(maxTechWords, len(ws)-i)
		for ; n > 0; n-- {
			key := techKey(strings.Join(ws[i:i+n], " "))
			if _, known := sameTech[key]; !known && !isTech(key) || n == 1 && ambiguousTech[ws[i]] {
				continue
			}
			if !slices.Contains(out, key) {
				out = append(out, key)
			}
			break
		}
		i += max(n, 1)
	}
	return out
}

// ambiguousTech are names of technologies that are also ordinary words or letters.
var ambiguousTech = wordSet("go r c safe agile agil security networking statistics phoenix express spring chef ad node sketch excel accessibility embedded rest ml ts ai dart swift ruby flask bun helm puppet julia assembly unity apex")

// check returns the value and the basis of an answer that holds.
func (c *checker) check(q modelQuestion, options []int, text string, quotes [][2]string) (value, basis string, ok bool) {
	reasons, cited, ok := c.evidence(quotes)
	if !ok {
		return "", "", false
	}
	if len(q.Options) > 0 {
		value, ok = c.choice(q, options, cited)
		return value, Basis(reasons...), ok
	}
	if len(options) > 0 {
		return "", "", false
	}
	text = strings.TrimSpace(plainDashes.Replace(text))
	limit := q.MaxLength
	if !q.Write && (limit == 0 || limit > maxValue) {
		limit = maxValue
	}
	if text == "" || limit > 0 && len([]rune(text)) > limit || !c.supported(q, text) {
		return "", "", false
	}
	if q.Write {
		if german(words(text), q.Language) != (q.Language == "de") {
			return "", "", false
		}
		reasons = append([]string{draftReason}, reasons...)
	} else if stance(words(text)) < 0 {
		return "", "", false
	}
	return text, Basis(reasons...), true
}

var plainDashes = strings.NewReplacer(" — ", ", ", " – ", ", ", "—", "-", "–", "-")

// evidence confirms that every cited item exists and holds its quote.
func (c *checker) evidence(quotes [][2]string) (reasons []string, cited string, ok bool) {
	if len(quotes) == 0 {
		return nil, "", false
	}
	for _, q := range quotes {
		it, known := c.items[q[0]]
		quote := words(q[1])
		if !known || quote == "" {
			return nil, "", false
		}
		if len(quote) >= minQuote {
			if !strings.Contains(" "+words(it.Text)+" ", " "+quote+" ") {
				return nil, "", false
			}
		} else if !slices.ContainsFunc(entries(it.Text), func(e string) bool { return e == quote }) {
			return nil, "", false // "Go" has to be the skill, not a word somewhere
		}
		cited += " " + words(it.Text)
		switch it.Key {
		case "skills":
			for e := range strings.SplitSeq(it.Text, "\n") {
				if w := words(e); w != "" && strings.Contains(" "+quote+" ", " "+w+" ") {
					reasons = append(reasons, "skill:"+e)
				}
			}
		case "languages":
			reasons = append(reasons, "languages")
		default:
			reasons = append(reasons, it.basis)
		}
	}
	return reasons, cited + " ", true
}

// entries are the parts of an item a short quote may name: lines, and what stands around a colon or a comma.
func entries(text string) []string {
	var out []string
	for l := range strings.SplitSeq(text, "\n") {
		out = append(out, words(l))
		for p := range strings.FieldsFuncSeq(l, func(r rune) bool { return r == ':' || r == ',' }) {
			out = append(out, words(p))
		}
	}
	return out
}

// choice confirms the options: they exist, they claim nothing the cited items do not hold, and none of them denies
// something only because the profile is silent.
func (c *checker) choice(q modelQuestion, options []int, cited string) (string, bool) {
	if len(options) == 0 || len(options) > 1 && !q.Multiple {
		return "", false
	}
	question := words(q.Question)
	var vs []string
	for _, i := range options {
		if i < 0 || i >= len(q.Options) || slices.Contains(vs, q.Options[i]) || strings.Contains(q.Options[i], ";") && q.Multiple {
			return "", false
		}
		o := words(q.Options[i])
		if stance(o) < 0 || openOptRx.MatchString(o) || has(o, `^(none|keine?|no|never|not) `) {
			return "", false
		}
		for _, n := range digitRx.FindAllString(o, -1) {
			if !strings.Contains(cited, " "+n+" ") {
				return "", false // a range of years is arithmetic, not a quote
			}
		}
		claim := q.Options[i]
		if stance(o) > 0 {
			if yearsAskedRx.MatchString(question) {
				return "", false
			}
			claim += " " + q.Question
		}
		if !c.holdsTech(claim, has(question, `\b(or|oder|such as|e g|like|z b|similar|any of)\b`)) {
			return "", false
		}
		vs = append(vs, q.Options[i])
	}
	return strings.Join(vs, "; "), true
}

// holdsTech reports whether the profile names the technologies of a claim: all of them, or one where the question
// lists examples.
func (c *checker) holdsTech(claim string, anyOf bool) bool {
	techs := techsIn(claim)
	hits := 0
	for _, t := range techs {
		if slices.Contains(c.mine, t) {
			hits++
		}
	}
	return hits == len(techs) || anyOf && hits > 0
}

var (
	// aboutMeRx: the sentence claims something the applicant did or knows.
	aboutMeRx = regexp.MustCompile(`\b(i (have|ve|am|m|work\w*|used|use|built|build|led|lead|develop\w*|know|wrote|write|ran|run|design\w*|implement\w*|created?|maintain\w*)|my (experience|work|background|skills?|projects?)|experienced?|ich (habe|bin|arbeite\w*|nutze|kenne|entwick\w*|baue|leite\w*|betreibe)|mein\w* (erfahrung\w*|arbeit|projekte?|kenntnisse))\b`)
	// robotRx: traces of a machine or of a template.
	robotRx    = regexp.MustCompile(`(?i)\b(as an ai|language model|ki modell|the (applicant|candidate)( s)? profile|(the|my) profile (says|states|shows)|based on (the|my) profile|cannot answer|provided information)\b|\[[^\]]*\]|\{[^}]*\}|<[^>]*>|lorem ipsum`)
	companyRx  = regexp.MustCompile(`\b([\p{Lu}][\p{L}\p{N}&.-]*(?: [\p{Lu}][\p{L}\p{N}&.-]*)*) (?:GmbH|AG|SE|KG|Inc|Ltd|LLC|Corp|Group|Gruppe)\b`)
	nameRx     = regexp.MustCompile(`\b[\p{L}\p{N}]*\p{Ll}\p{Lu}[\p{L}\p{N}]*\b|\b\p{Lu}{2,}[\p{Lu}\p{N}]*\b`) // CamelCase and acronyms
	capitalRx  = regexp.MustCompile(`\p{Lu}[\p{L}\p{N}'’&-]*`)
	commonCaps = wordSet("i english german germany europe european monday tuesday wednesday thursday friday january february march april may june july august september october november december cv it ki ai api apis ux ui ok qa hr ceo cto eu")
	countWords = wordSet("three four five six seven eight nine ten drei vier fuenf sechs sieben acht neun zehn eleven twelve fifteen twenty elf zwoelf zwanzig hundred hundert thousand tausend")
)

// supported confirms that a text names no number, technology, employer or degree that the profile and the posting do
// not, and claims no technology for the applicant that only the posting names.
func (c *checker) supported(q modelQuestion, text string) bool {
	if robotRx.MatchString(text) {
		return false
	}
	w := words(text)
	for _, n := range digitRx.FindAllString(text, -1) {
		if n = words(n); !strings.Contains(c.source, " "+n+" ") {
			return false
		}
	}
	for x := range strings.FieldsSeq(w) {
		if countWords[x] {
			n, _ := number(x)
			if !strings.Contains(c.source, " "+x+" ") && !strings.Contains(c.source, " "+whole(n)+" ") {
				return false
			}
		}
	}
	for _, s := range sentences(text) {
		mine := aboutMeRx.MatchString(words(s))
		for _, t := range techsIn(s) {
			if !slices.Contains(c.mine, t) && (mine || !slices.Contains(c.posted, t)) {
				return false
			}
		}
	}
	for _, d := range degreeRxs {
		if m := d.rx.FindString(w); m != "" && !d.rx.MatchString(c.source) {
			return false
		}
	}
	known := func(name string) bool {
		n := words(name)
		return n == "" || strings.Contains(c.source, " "+n+" ") || strings.Contains(" "+words(q.Question+" "+q.Hint)+" ", " "+n+" ")
	}
	for _, m := range companyRx.FindAllStringSubmatch(text, -1) {
		if !known(m[1]) {
			return false
		}
	}
	for _, m := range nameRx.FindAllString(text, -1) {
		if !commonCaps[words(m)] && !known(m) {
			return false
		}
	}
	if q.Language == "de" || q.Language == "" && german(w, "en") {
		return true // German writes every noun with a capital
	}
	// In English a capital inside a sentence is a name.
	for _, s := range sentences(text) {
		for i, m := range capitalRx.FindAllStringIndex(s, -1) {
			if i == 0 && strings.TrimLeft(s[:m[0]], "\"'( ") == "" || m[0] > 0 && isLetter(rune(s[m[0]-1])) {
				continue
			}
			name := s[m[0]:m[1]]
			name = strings.TrimSuffix(strings.TrimSuffix(name, "'s"), "’s")
			if !commonCaps[words(name)] && !has(words(name), `^i( (m|ve|d|ll|am))?$`) && !known(name) {
				return false
			}
		}
	}
	return true
}
