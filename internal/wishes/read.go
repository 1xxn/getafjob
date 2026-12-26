package wishes

import (
	"cmp"
	"regexp"
	"slices"
	"strings"
	"unicode"

	"github.com/1xxn/getafjob/internal/platform/places"
)

// mood is what a part of a sentence does with the things it names.
type mood int

const (
	want  mood = iota // "Backend in Berlin"
	only              // "only remote"
	avoid             // "no consultancies"
	allow             // "consultancies are fine again"
)

var (
	clauseRx = regexp.MustCompile(`[.;!?|\n]+(?:\s|$)|\|| (?:aber|sondern|but|dafuer|stattdessen|jedoch) `)
	chunkRx  = regexp.MustCompile(`[,:()]+| (?:und|oder|and|or|sowie|bzw\.?|plus|as well as|&|\+) | ?/ ?`)
	avoidRx  = regexp.MustCompile(`\b(?:kein\w{0,2}|nicht|nie(?:mals)?|ohne|no|not|never|don'?t|doesn'?t|without|avoid|exclude|excluding|except|ausser|block|blockier\w*|ausschliess\w*|meide|skip|stopp?|nichts|nothing|none|weniger|less|fewer|lass|weglassen|auslassen|raus|ignorier\w*|vermeide\w*|leave out|nix)\b`)
	onlyRx   = regexp.MustCompile(`\b(?:nur(?: noch)?|only|ausschliesslich|exclusively|solely|just)\b`)
	allowRx  = regexp.MustCompile(`\b(?:wieder|again|erlaubt|allowed?|okay|ok|in ordnung|fine|egal|doch|macht nichts|does ?n'?t matter|no longer matters?)\b`)
	// blockRx are verbs people use for employers: "exclude Acme".
	blockRx  = regexp.MustCompile(`\b(?:exclude|excluding|block|blockier\w*|ausschliess\w*|meide|ignorier\w*|except|ausser)\b`)
	tailRx   = regexp.MustCompile(`\b(?:ausschliessen|weglassen|auslassen|raus|ignorieren|vermeiden|blockieren|meiden|(?:sind|are|is|ist) (?:auch |also )?(?:wieder |again )?(?:ok|okay|fine|erlaubt|allowed|in ordnung)(?: again| wieder)?)$`)
	insteadA = regexp.MustCompile(`^(.*?)\b(?:statt|anstatt|anstelle von|instead of|rather than)\b(.*)$`)
	insteadB = regexp.MustCompile(`\b(?:lieber|eher|rather|better)\b(.*?)\b(?:als|than)\b(.*)$`)

	remoteRx     = regexp.MustCompile(`\b(?:remote\w*|home ?-?office|von (?:zu ?hause|daheim)(?: aus)?|(?:work(?:ing)? )?from home|wfh|ortsunabhaengig|telearbeit|mobile\w* arbeit\w*)\b`)
	fullRemoteRx = regexp.MustCompile(`\b(?:(?:voll|fully|full|100 ?%|komplett|rein|completely|entirely) ?-?(?:remote|home ?-?office|from home)|no office|kein buero|ohne buero)\b`)
	hybridRx     = regexp.MustCompile(`\bhybrid\w*\b`)
	germanRx     = regexp.MustCompile(`\b(?:deutschsprachig\w*|german[ -]speaking|(?:auf|in) (?:deutsch|german)|deutsch(?:e|en)? (?:stellen|anzeigen|jobs)|deutsch(?:kenntnisse)?|german)\b`)
	englishRx    = regexp.MustCompile(`\b(?:englischsprachig\w*|english[ -]speaking|(?:auf|in) english|(?:auf|in) englisch|englisch\w*|english)\b`)
	permanentRx  = regexp.MustCompile(`\b(?:festanstellung|fest angestellt|unbefristet\w*|permanent|full-?time employment|angestellt)\b`)
	freelanceRx  = regexp.MustCompile(`\b(?:freelanc\w*|freiberuf\w*|selbst(?:st)?aendig\w*|contract(?:or|ing)?(?: (?:work|roles?))?)\b`)
	partRx       = regexp.MustCompile(`\b(?:teilzeit\w*|part[ -]?time|(?:[1-2]\d|3[0-5]) ?(?:stunden|std\.?|h|hours)(?: (?:pro|die|a|per) (?:woche|week))?)\b`)
	fullRx       = regexp.MustCompile(`\b(?:vollzeit\w*|full[ -]?time|40 ?(?:stunden|std\.?|h|hours)(?: (?:pro|die|a|per) (?:woche|week))?)\b`)
	strictRx     = regexp.MustCompile(`\b(?:waehlerisch\w*|pick(?:y|ier)|more selective|selective|strenger|genauer|(?:sehr |wirklich |richtig |besser |perfekt )(?:gute?n?|passende?n?|gut passende?n?)(?: treffer| stellen| jobs)?|(?:very good|perfect|strong|best|better|great) (?:matches|fits|fit|jobs)|qualitaet(?: statt quantitaet)?|quality(?: over quantity)?)\b`)
	widerRx      = regexp.MustCompile(`\b(?:(?:mehr|more|viel mehr) (?:bewerbungen|stellen|jobs|applications|treffer|results)|lockerer|grosszuegiger|breiter|broader|wider|nicht so (?:streng|waehlerisch))\b`)
	companyRx    = regexp.MustCompile(`\b(?:bei|zu|zur|zum|at|to|fuer|for|von|from|with|mit)(?: der| dem| the| firma| company)* `)
	namedRx      = regexp.MustCompile(`^ ?(?:gmbh|ag|se|eg|kg|ug|inc|ltd|llc|corp|group|holding)\b`)
	legalRx      = regexp.MustCompile(`\b(?:gmbh|ag|se|kg|ug|inc|ltd|llc|corp|group|holding)\b`)
)

// countries people name for on-site or remote work, with the name the search uses.
var countries = []struct {
	rx     *regexp.Regexp
	name   string
	region bool // no place to go to, only a region for remote work
}{
	{rx(`deutschlandweit|bundesweit|(?:ganz )?deutschland|germany`), "Germany", false},
	{rx(`oesterreich|austria`), "Austria", false},
	{rx(`(?:die |der )?schweiz|switzerland`), "Switzerland", false},
	{rx(`dach(?:-raum| region)?`), "DACH", true},
	{rx(`eu|europaeische union|european union|europa(?:weit)?|europe`), "EU", true},
	{rx(`weltweit|worldwide|global(?:ly)?`), "Worldwide", true},
}

type area struct {
	rx    *regexp.Regexp
	title string
}

// areas are fields of work people name without a job title.
var areas = []area{
	{rx(`back ?-?end`), "Backend Engineer"}, {rx(`front ?-?end`), "Frontend Engineer"}, {rx(`full ?-?stack`), "Full Stack Engineer"},
	{rx(`plattform\w*|platform(?: engineering)?`), "Platform Engineer"}, {rx(`devops`), "DevOps Engineer"}, {rx(`sre|site reliability`), "Site Reliability Engineer"},
	{rx(`cloud`), "Cloud Engineer"}, {rx(`infrastru[ck]tur\w*|infra`), "Infrastructure Engineer"},
	{rx(`data engineering|dateningenieur\w*`), "Data Engineer"}, {rx(`data science`), "Data Scientist"}, {rx(`datenanalyse|data analy(?:sis|tics)|business intelligence|bi`), "Data Analyst"},
	{rx(`machine learning|maschinelles lernen|ml|ki|ai`), "Machine Learning Engineer"}, {rx(`embedded|firmware`), "Embedded Engineer"},
	{rx(`(?:it-?|cyber ?-?)?(?:security|sicherheit)`), "Security Engineer"}, {rx(`mobile|app-?entwicklung`), "Mobile Developer"}, {rx(`ios`), "iOS Developer"}, {rx(`android`), "Android Developer"},
	{rx(`qa|testing|testautomatisierung|qualitaetssicherung|test automation`), "QA Engineer"}, {rx(`systemadministration|sysadmin|administration`), "System Administrator"},
	{rx(`netzwerk\w*|networking?`), "Network Engineer"}, {rx(`it-?support|support|helpdesk`), "IT Support"}, {rx(`(?:software)?-?architektur|architecture`), "Software Architect"},
	{rx(`produktmanagement|product management`), "Product Manager"}, {rx(`projektmanagement|projektleitung|project management`), "Project Manager"},
	{rx(`datenbanken|databases?`), "Database Administrator"}, {rx(`web-?entwicklung|web development|webdev`), "Web Developer"},
	{rx(`software-?entwicklung|software (?:development|engineering)|software|programmierung|entwicklung|coding`), "Software Engineer"},
}

// fillers carry no wish of their own.
var fillers = func() map[string]bool {
	out := map[string]bool{}
	for w := range strings.FieldsSeq(`ich i im i'm i'd du you mir me mich mein meine my bitte please suche such suchst search searching look looking find finde findest zeig show will want
		wuensche wuerde would like moechte mag gern gerne am liebsten am-liebsten prefer preferably bevorzugt ideally idealerweise hauptsache mainly vor allem especially haette have should soll sollen sollte sollten
		bewirb bewerben dich apply applying application applications bewerbung bewerbungen schick send sende
		stelle stellen job jobs position positionen positions rolle rollen role roles arbeit work working arbeiten firma firmen unternehmen company companies employer employers arbeitgeber anzeigen postings
		als as in im in-the ins an am auf bei zu zur zum fuer for from von vom of at to with mit ueber about um near nahe naehe bereich field area feld umfeld raum region the a der die das den dem des ein eine einen einem einer eines
		ist sind is are be sein waere waeren it es das that this diese dieser dieses und and oder or auch also too noch mal just nur only nicht not kein keine keinen keiner keinem no nie never ohne without mehr more weniger less fewer
		wieder again ok okay fine erlaubt allowed allow egal doch raus weg aus out weglassen lass leave let avoid exclude excluding except ausser skip vermeide vermeiden ignoriere ignorieren stop stopp dont don't doesn't do does
		so sehr very gut gute guten good dann then jetzt now ab sofort von-jetzt-an dort there wo where irgendwas something etwas was what alles everything alle all any gerade lieber rather eher statt instead als than
		hab habe hoechstens maximal mindestens max min sprachig speaking sprachige sprachigen jobsuche suche neue neuen neuer new naechste next junge woche week tag day per pro each everything im jahr year bis until till oder entweder either nichts nothing nach ganz ganze whole ausschliessen auslassen blockieren blockiere block meiden meide gar innerhalb within verdienen earn + ueberall anywhere sei umgebung surroundings maximum`) {
		out[w] = true
	}
	return out
}()

// said is what one part of the sentence named, for the parts that follow without a mood of their own: "no Java, PHP".
type seen struct {
	mood  mood
	field Field
}

type reader struct {
	t      text
	o      Options
	out    Result
	last   []seen
	remote bool // the clause speaks of remote work
	places bool // the clause has named a place
	block  bool // the clause is about leaving out: a name in it is an employer
}

// Parse reads a sentence. It never fails: what it does not know is in Unknown.
func Parse(s string, o Options) Result {
	r := &reader{t: read(s), o: o}
	if strings.TrimSpace(r.t.folded) == "" {
		return Result{}
	}
	r.takeRadius()
	r.out.Changes = append(r.out.Changes, numbersIn(&r.t)...)
	for _, c := range split(r.t.folded, part{0, len(r.t.folded)}, clauseRx) {
		r.clause(c)
	}
	r.countries()
	r.out.Changes = tidy(r.out.Changes)
	return r.out
}

// countries takes back "no companies from the USA" read as a company of that name: it would block every name with these
// letters. Where a company has its seat is not known here.
func (r *reader) countries() {
	r.out.Changes = slices.DeleteFunc(r.out.Changes, func(c Change) bool {
		if c.Field != NotCompanies || c.Op != Add || places.CountryCode(c.Value) == "" {
			return false
		}
		r.out.Unknown = append(r.out.Unknown, c.Value)
		return true
	})
}

// split cuts a stretch at a separator and drops empty pieces.
func split(s string, p part, sep *regexp.Regexp) []part {
	var out []part
	from := p.from
	add := func(to int) {
		a, b := from, to
		for a < b && s[a] == ' ' {
			a++
		}
		for b > a && strings.IndexByte(" .", s[b-1]) >= 0 {
			b--
		}
		if a < b {
			out = append(out, part{a, b})
		}
	}
	for _, m := range sep.FindAllStringIndex(s[p.from:p.to], -1) {
		add(p.from + m[0])
		from = p.from + m[1]
	}
	add(p.to)
	return out
}

func (r *reader) add(f Field, op Op, value string) {
	r.out.Changes = append(r.out.Changes, Change{Field: f, Op: op, Value: value})
}

// takeRadius reads "within 50 km of Berlin" before the numbers go.
func (r *reader) takeRadius() {
	for _, m := range radiusRx.FindAllStringSubmatchIndex(r.t.folded, -1) {
		km := r.t.folded[m[2]:m[3]]
		at := part{m[0], m[1]}
		if p, name, ok := r.placeAt(part{m[1], len(r.t.folded)}, true); ok && strings.TrimSpace(r.t.folded[m[1]:p.from]) == "" {
			r.wantPlace(want, name+" +"+km+" km")
			at.to = p.to
		} else if p, name, ok := r.placeBefore(m[0]); ok {
			r.wantPlace(want, name+" +"+km+" km")
			at.from = p.from
		} else {
			continue
		}
		r.t.blank(at)
	}
}

func (r *reader) clause(c part) {
	s := r.t.of(c)
	if resumeRx.MatchString(s) {
		r.add(Paused, Off, "")
		return
	}
	if m := pauseRx.FindStringSubmatch(s); m != nil {
		ch := Change{Field: Paused, Op: Set}
		if m[1] != "" {
			at, ok := until(m[1], r.o.Now)
			if !ok {
				r.out.Unknown = append(r.out.Unknown, r.t.said(c))
				return
			}
			ch.At = at
		}
		r.out.Changes = append(r.out.Changes, ch)
		return
	}
	r.last, r.remote, r.places = nil, remoteRx.MatchString(s), false
	if m := insteadB.FindStringSubmatchIndex(s); m != nil {
		r.pair(c, part{c.from + m[2], c.from + m[3]}, part{c.from + m[4], c.from + m[5]})
		return
	}
	if m := insteadA.FindStringSubmatchIndex(s); m != nil && !strictRx.MatchString(s) {
		r.pair(c, part{c.from + m[2], c.from + m[3]}, part{c.from + m[4], c.from + m[5]})
		return
	}
	chunks := split(r.t.folded, c, chunkRx)
	atEnd := tailRx.MatchString(s) // German puts the verb last: "Acme und Globex ausschließen"
	end := want
	if atEnd {
		end, _ = moodOf(r.t.of(chunks[len(chunks)-1]))
	}
	r.block = blockRx.MatchString(s)
	for _, p := range chunks {
		m, own := moodOf(r.t.of(p))
		if !own && atEnd {
			m, own = end, true
		}
		r.chunk(p, m, own)
	}
}

// pair handles "Munich instead of Berlin".
func (r *reader) pair(c, a, b part) {
	n := len(r.out.Changes)
	for _, p := range split(r.t.folded, a, chunkRx) {
		r.chunk(p, want, true)
	}
	for _, p := range split(r.t.folded, b, chunkRx) {
		r.chunk(p, avoid, true)
	}
	if len(r.out.Changes) == n && len(r.out.Unknown) == 0 {
		r.out.Unknown = append(r.out.Unknown, r.t.said(c))
	}
}

func moodOf(s string) (mood, bool) {
	switch {
	case regexp.MustCompile(`\b(?:nicht nur|not only)\b`).MatchString(s):
		return want, true
	case allowRx.MatchString(s) && !regexp.MustCompile(`\b(?:nicht|not|kein\w{0,2}|no)\b.*\b(?:ok|okay|fine|erlaubt|allowed?)\b`).MatchString(s):
		return allow, true
	case avoidRx.MatchString(s):
		return avoid, true
	case onlyRx.MatchString(s):
		return only, true
	}
	return want, false
}

// chunk reads one part. Without a mood of its own it takes over the one before when it names the same sort of thing.
func (r *reader) chunk(p part, m mood, own bool) {
	before := r.last
	if own {
		before = nil
	}
	r.last = nil
	n := len(r.out.Changes)
	rest := newRest(r.t, p)
	take := func(f Field, act func(mood)) {
		x := m
		if !own {
			if i := slices.IndexFunc(before, func(s seen) bool { return s.field == f }); i >= 0 {
				x = before[i].mood
			}
		}
		r.last = append(r.last, seen{x, f})
		act(x)
	}
	match := func(x *regexp.Regexp) bool {
		at := x.FindStringIndex(rest.folded())
		if at == nil {
			return false
		}
		rest.cut(at[0], at[1])
		return true
	}

	kindMood := m
	if !own && slices.ContainsFunc(before, func(s seen) bool { return s.field == NotKinds }) {
		kindMood = before[0].mood
	}
	if kindMood == avoid || kindMood == allow {
		for _, k := range kindRules {
			if at := k.ask.FindStringIndex(rest.folded()); at != nil && namedRx.MatchString(rest.folded()[at[1]:]) {
				continue // "Muster Bank AG" is one company, not all banks
			}
			if match(k.ask) {
				take(NotKinds, func(m mood) { r.add(NotKinds, map[bool]Op{true: Add, false: Drop}[m == avoid], string(k.kind)) })
			}
		}
	}
	if match(strictRx) {
		take(Strict, func(m mood) { r.add(Strict, map[bool]Op{true: Off, false: Set}[m == avoid], "") })
	}
	if match(widerRx) {
		take(Strict, func(mood) { r.add(Strict, Off, "") })
	}
	if match(fullRemoteRx) {
		take(Remote, func(m mood) {
			if r.places && m != only { // "Berlin or fully remote"
				r.add(Remote, Set, "")
				return
			}
			r.onlyRemote()
		})
	} else if match(remoteRx) {
		take(Remote, func(m mood) {
			switch m {
			case only:
				r.onlyRemote()
			case avoid:
				r.add(Remote, Off, "")
			default:
				r.add(Remote, Set, "")
			}
		})
	}
	if match(hybridRx) && m != avoid {
		take(OfficeDays, func(mood) { r.out.Changes = append(r.out.Changes, Change{Field: OfficeDays, Op: Set, N: 3}) })
	}
	r.terms(match, take)
	for _, c := range countries {
		if match(c.rx) {
			take(Places, func(m mood) { r.country(m, c.name, c.region) })
		}
	}
	for {
		at, name, ok := rest.place(r)
		if !ok {
			break
		}
		rest.cutPart(at)
		take(Places, func(m mood) { r.wantPlace(m, name) })
	}
	r.work(rest, m, own, before, take)
	left := rest.words()
	switch {
	case len(left) == 0:
		if len(r.out.Changes) == n && own && m != want && len(r.last) == 0 && rest.any() {
			r.out.Unknown = append(r.out.Unknown, r.t.said(p))
		}
	case len(r.out.Changes) == n:
		r.out.Unknown = append(r.out.Unknown, r.t.said(p))
	default:
		r.out.Unknown = append(r.out.Unknown, strings.Join(left, " "))
	}
}

func (r *reader) onlyRemote() {
	r.add(Places, Off, "")
	r.add(Remote, Set, "")
}

// terms reads language, kind of contract and working time.
func (r *reader) terms(match func(*regexp.Regexp) bool, take func(Field, func(mood))) {
	pick := func(f Field, value, other string, x *regexp.Regexp) {
		if !match(x) {
			return
		}
		take(f, func(m mood) {
			switch m {
			case avoid:
				r.add(f, Set, other)
			case allow:
				r.add(f, map[bool]Op{true: Off, false: Set}[f == Language], map[bool]string{true: "", false: "either"}[f == Language])
			default:
				r.add(f, Set, value)
			}
		})
	}
	pick(Language, "de", "en", germanRx)
	pick(Language, "en", "de", englishRx)
	pick(Contract, "permanent", "freelance", permanentRx)
	pick(Contract, "freelance", "permanent", freelanceRx)
	pick(Time, "part_time", "full_time", partRx)
	pick(Time, "full_time", "part_time", fullRx)
}

func (r *reader) country(m mood, name string, region bool) {
	f := Places
	if region || r.remote {
		f = Regions
	}
	switch m {
	case avoid:
		r.add(f, Drop, name)
	case only:
		r.add(f, Only, name)
	default:
		r.add(f, r.positive(), name)
	}
	if region && m != avoid && !r.remote {
		r.add(Remote, Set, "")
	}
}

func (r *reader) wantPlace(m mood, name string) {
	r.places = r.places || m != avoid
	switch m {
	case avoid:
		r.add(Places, Drop, name)
	case only:
		r.add(Places, Only, name)
	default:
		r.add(Places, r.positive(), name)
	}
}

// positive is what naming something does: in the setup it describes the whole search, later it adds.
func (r *reader) positive() Op {
	if r.o.Fresh {
		return Only
	}
	return Add
}

// work reads titles, fields of work, technologies and companies from what is left.
func (r *reader) work(rest *rest, m mood, own bool, before []seen, take func(Field, func(mood))) {
	if m == avoid || !own && slices.ContainsFunc(before, func(s seen) bool { return s.field == NotCompanies }) {
		if name, ok := rest.company(!own || r.block); ok {
			take(NotCompanies, func(m mood) { r.add(NotCompanies, Add, name) })
			return
		}
	}
	if m == allow {
		if name, ok := rest.company(false); ok {
			take(NotCompanies, func(mood) { r.add(NotCompanies, Drop, name) })
			return
		}
	}
	title := func(name, word string) {
		take(Titles, func(m mood) {
			switch m {
			case avoid:
				r.add(Titles, Drop, name)
				r.add(NotTitles, Add, word)
			case allow:
				r.add(NotTitles, Drop, word)
			case only:
				r.add(Titles, Only, name)
			default:
				r.add(Titles, r.positive(), name)
			}
		})
	}
	whole := strings.Join(rest.foldedWords(), " ")
	short := slices.ContainsFunc(areas, func(a area) bool { return a.rx.FindString(whole) == whole })
	if name := rest.title(); name != "" && !short { // "DevOps" alone is a field, "DevOps Engineer" a title
		title(name, name)
		rest.clear()
		return
	}
	for _, a := range areas {
		at := a.rx.FindStringIndex(rest.folded())
		if at == nil {
			continue
		}
		word := rest.original(at[0], at[1])
		rest.cut(at[0], at[1])
		title(a.title, cmp.Or(capital(word), a.title))
	}
	for _, tech := range rest.skills() {
		name := tech + " Engineer"
		if languages[tech] {
			name = tech + " Developer"
		}
		title(name, tech)
	}
}

// languages are the technologies a developer is named after.
var languages = func() map[string]bool {
	out := map[string]bool{}
	for w := range strings.SplitSeq("Go|Java|Python|Rust|C++|C#|PHP|Ruby|Kotlin|Swift|Scala|JavaScript|TypeScript|Elixir|React|Angular|Vue|Vue.js|Node.js|.NET|C|Perl|ABAP|Clojure|Haskell|Dart|Flutter|Svelte|Next.js|Ruby on Rails|Django|Laravel|Spring", "|") {
		out[w] = true
	}
	return out
}()

func capital(s string) string {
	s = strings.Trim(s, " -")
	for i, c := range s {
		return string(unicode.ToUpper(c)) + s[i+len(string(c)):]
	}
	return s
}

// tidy drops repetitions and keeps the last of contradicting single values.
func tidy(in []Change) []Change {
	var out []Change
	for i, c := range in {
		if slices.Contains(in[:i], c) {
			continue
		}
		if single(c.Field) && slices.ContainsFunc(in[i+1:], func(d Change) bool { return d.Field == c.Field }) {
			continue
		}
		out = append(out, c)
	}
	return out
}

func single(f Field) bool {
	switch f {
	case Titles, Places, Regions, NotTitles, NotCompanies, NotKinds:
		return false
	default:
		return true
	}
}

// placeAt finds a place of Germany, Austria or Switzerland in a stretch. sure: a preposition or a radius says that a place comes.
func (r *reader) placeAt(p part, sure bool) (part, string, bool) {
	words := split(r.t.folded, p, regexp.MustCompile(`[ ,;|()]+`))
	for i := range words {
		for n := min(4, len(words)-i); n > 0; n-- {
			at := part{words[i].from, words[i+n-1].to}
			if strings.ContainsAny(r.t.of(at), ",;|()") {
				continue
			}
			name := r.t.said(at)
			found := places.Lookup(name) // the whole name, most inhabitants first
			if len(found) == 0 || n == 1 && (fillers[r.t.of(at)] || notPlaces[r.t.of(at)]) {
				continue
			}
			pl, first := found[0], []rune(name)[0]
			if pl.Population >= 100_000 || (sure || i > 0 && isIn(r.t.of(words[i-1]))) && unicode.IsUpper(first) || unicode.IsUpper(first) && pl.Population >= 20_000 {
				return at, name, true
			}
		}
		if sure {
			return part{}, "", false
		}
	}
	return part{}, "", false
}

func isIn(w string) bool {
	switch w {
	case "in", "um", "bei", "nahe", "near", "around", "raum", "nach", "region":
		return true
	}
	return false
}

// notPlaces are words that are also names of towns.
var notPlaces = map[string]bool{"essen": false, "stelle": true, "lage": true, "buch": true, "bau": true, "see": true, "berg": true, "test": true, "linux": true, "web": true, "team": true,
	"leiter": true, "projekt": true, "data": true, "cloud": true, "support": true, "hosting": true, "ruby": true, "java": true, "spring": true, "senior": true, "junior": true, "worms": false}

// placeBefore finds a place that ends right before an offset: "Berlin 50 km".
func (r *reader) placeBefore(to int) (part, string, bool) {
	from := max(0, strings.LastIndexAny(r.t.folded[:to], ",;|.")+1)
	var best part
	name, found := "", false
	for p := from; ; {
		at, n, ok := r.placeAt(part{p, to}, false)
		if !ok {
			break
		}
		best, name, found = at, n, true
		p = at.to
	}
	gap := strings.TrimSpace(strings.Trim(r.t.folded[max(best.to, 0):to], " +"))
	return best, name, found && (gap == "" || gap == "und" || gap == "and" || gap == "plus")
}
