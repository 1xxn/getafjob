package answers

import (
	"math"
	"regexp"
	"slices"
	"strings"
)

// englishTongues are the English names in tongues.
var englishTongues = map[string]bool{}

// tongues are languages people speak: the key, then the normalized words forms use for them.
var tongues = func() map[string]string {
	out := map[string]string{}
	for _, l := range []string{"en|english|englisch|englische|englischen|ingles|inglese|anglais|anglaise|engels|engelse|engelsk|engelska|angielski|angielskiego|engleza|englischkenntnisse|englischkenntnissen",
		"de|german|deutsch|deutsche|deutschen|deutschkenntnisse|deutschkenntnissen|aleman|alemao|tedesco|allemand|duits|duitse|tysk|tyska|niemiecki|niemieckiego|germana",
		"fr|french|franzoesisch|franzoesischkenntnisse|francais|frans|franse|frances|francese|fransk|franska|francuski|francuskiego|franceza", "es|spanish|spanisch|spanischkenntnisse|espanol|espanhol|espagnol|spagnolo|spaans|spansk|spanska|hiszpanski|spaniola", "it|italian|italienisch|italiano|italiana|italien|italiaans|italiensk|italienska|wloski",
		"pt|portuguese|portugiesisch|portugues|portugais|portoghese|portugees|portugalski", "nl|dutch|niederlaendisch|nederlands|nederlandse|hollaendisch|neerlandais|olandese|holandes|nederlandsk", "pl|polish|polnisch|polski|polskiego|polonais|polacco|polaco|pools", "ru|russian|russisch|russe|ruso|russo",
		"uk|ukrainian|ukrainisch", "tr|turkish|tuerkisch", "ar|arabic|arabisch", "zh|chinese|chinesisch|mandarin", "yue|cantonese|kantonesisch", "ja|japanese|japanisch",
		"ko|korean|koreanisch", "hi|hindi", "bn|bengali", "ur|urdu", "cs|czech|tschechisch", "sk|slovak|slowakisch", "hu|hungarian|ungarisch", "ro|romanian|rumaenisch|romana|roumain|rumeno|rumano",
		"bg|bulgarian|bulgarisch", "el|greek|griechisch", "hr|croatian|kroatisch", "sr|serbian|serbisch", "sl|slovenian|slowenisch", "sv|swedish|schwedisch|svenska|svensk|suedois",
		"da|danish|daenisch|dansk|danska|danois", "no|norwegian|norwegisch|norsk|norska|norvegien", "fi|finnish|finnisch|suomi", "he|hebrew|hebraeisch", "fa|persian|farsi|persisch", "vi|vietnamese|vietnamesisch",
		"th|thai", "id|indonesian|indonesisch", "ca|catalan|katalanisch", "sq|albanian|albanisch", "lt|lithuanian|litauisch", "lv|latvian|lettisch", "et|estonian|estnisch"} {
		f := strings.Split(l, "|")
		englishTongues[f[1]] = true
		for _, n := range f[1:] {
			out[n] = f[0]
		}
	}
	return out
}()

// languageFiller are words around a language that ask for nothing else than speaking it.
var languageFiller = regexp.MustCompile(`\b(conduct\w*|verhandlungssicher\w*|sicher|business|languages?|spoken|written|writ(e|ing)|read(ing)?|verbal(ly)?|oral(ly)?|effective(ly)?|communicat\w*|confident(ly)?|professional\w*|levels?|minimum|environments?|international|multicultural|teams?|daily|basis|clear(ly)?|understand\w*|conversations?|hold|working|knowledge|advanced|excellent|strong|english speaking|present(ing)?|presentations?|interviews?|meetings?|emails?|muendlich\w*|schriftlich\w*|wort|schrift|sprache\w*|mondeling|schriftelijk|zowel|taal|mindestens|auf|einem|\w*niveau\w*|stufe|gut\w*|sicher\w*|sehr)\b`)

// languagesIn returns the languages a normalized text names.
func languagesIn(text string) []string {
	var out []string
	for w := range strings.FieldsSeq(text) {
		if k, ok := tongues[w]; ok && !slices.Contains(out, k) {
			out = append(out, k)
		}
	}
	return out
}

var (
	speakRx = regexp.MustCompile(`\b(level\w*|proficien\w*|fluen\w*|skills?|speak\w*|spoken|\w*kenntnis\w*|\w*niveau\w*|sprachlevel|sprich\w*|sprech\w*|verhandlungssicher\w*|communicat\w*|conversation|bilingual|native|rate|languages?|\w*sprach\w*|fliessend\w*|comfortable|professional(ly)?|c[12]|b[12]|spreek|wie gut|how (good|well)|good enough|sufficient|livello|conoscenza|nivel|niveau|oral(ly)?|verbal(ly)?|written|excellent)\b`)
	// notSpeakRx: an adjective that is about the country, or a language of programs.
	notSpeakRx    = regexp.MustCompile(`\b(citizen\w*|permit|visa|passport|authori[sz]\w*|arbeitsmarkt|tax|law|programming|program|code|coding|dialects?|teach\w*|market|salary|holiday|scale of [^1])\b`)
	otherTongueRx = regexp.MustCompile(`\b(other|additional|further|weitere\w*|andere\w*|besides|in addition to|neben)\b`)
	cefrRx        = regexp.MustCompile(`\b([abc][12])\b`)
	pairedRx      = regexp.MustCompile(`\b([abc])1 2\b`)
	orAboveRx     = regexp.MustCompile(`\b(or (higher|above|better|more)|and above|oder (hoeher|besser|mehr)|mindestens|at least|minimum|min|or up)\b`)
	orBelowRx     = regexp.MustCompile(`\b(below|under|unter|less than|or (lower|below|worse|less)|oder (weniger|niedriger|schlechter)|lower than)\b`)
)

// Ranks of a language level: 0 none, 1 to 6 for A1 to C2, 7 native.
const (
	rankNone   = 0
	rankC2     = 6
	rankNative = 7
)

// levelWords in the order they are tried; the first that matches decides.
var levelWords = []struct {
	rx     *regexp.Regexp
	lo, hi float64
}{
	{regexp.MustCompile(`\b(no (\w+ )?(proficiency|skills|knowledge|english|german)|niet|geen|ingen|aucune?|nessuna?|ninguno?|(do not|don t) speak|none|keine|kein|nenhum|not at all|don t speak any)\b`), 0, 0},
	{regexp.MustCompile(`\b(but|aber) (not (speak|spoken)|nicht sprechen)\b`), 1, 3},
	{regexp.MustCompile(`\b(not (fully )?fluent\w*|nicht fliessend)\b`), 3, 4},
	{regexp.MustCompile(`\b(near native|nahezu muttersprach\w*|annaehernd mutter\w*|fast muttersprach\w*)\b`), 6, 6},
	{regexp.MustCompile(`\b(native|bilingual|mother tongue|first language|mutters?prach\w*|muttersprachler\w*|madrelingua|bilingue|nativ[oa]?|langue maternelle|moedertaal|modersmal|morsmal|ojczysty|lengua materna|lingua materna)\b`), 7, 7},
	{regexp.MustCompile(`\b(full professional|fully professional)\b`), 5, 6},
	{regexp.MustCompile(`\b(limited working|limited professional|conversational|conversation|intermediate mid|mittel\w*|intermediario|intermediaire|intermedio|gemiddeld|mellan\w*|middels|sredni\w*|mediu)\b`), 3, 4},
	{regexp.MustCompile(`\b(upper intermediate|vantage)\b`), 4, 4},
	{regexp.MustCompile(`\b(pre intermediate)\b`), 2, 2},
	{regexp.MustCompile(`\b(verhandlungssicher\w*|business fluent|advanced|fortgeschritten\w*|sehr gut\w*|very good|avancado|professional working|beroepsmatig|professionnel\w*|business professional|professional|proficient|avance|avanzat[oa]|avanzado|avansat|gevorderd|avancerad|avanceret|avansert|zaawansowan\w*)\b`), 5, 5},
	{regexp.MustCompile(`\b(fluent\w*|fluency|fliessend\w*|fluente\w*|sehr sicher|courant|couramment|fluido|vloeiend|flytande|flydende|flytende|courante?|biegl\w+|plynn\w+)\b`), 5, 6},
	{regexp.MustCompile(`\b(intermediate|gut\w*|good|solide\w*|working knowledge|operational|goed|god|bra|bon|bonne|bueno|buono|dobry|conversatie|samtal\w*)\b`), 3, 4},
	{regexp.MustCompile(`\b(basic\w*|beginner\w*|elementary|grundkenntnis\w*|grundlagen|anfaenger\w*|basico|debutant\w*|principiante|incepator|scolaire|notions|base|basis|beginner|grundlaggande|begynder\w*|nybegynner|podstawow\w+|a few words|little|rudimentary)\b`), 1, 2},
}

// parseLevel reads a language level from normalized words. Codes such as C1 win over words, whose meaning differs
// from form to form.
func parseLevel(text string) (lo, hi float64, ok bool) {
	text = pairedRx.ReplaceAllString(text, "${1}1 ${1}2")
	if codes := cefrRx.FindAllString(text, -1); len(codes) > 0 {
		lo, hi = rankNative, 0
		for _, c := range codes {
			n := float64((c[0]-'a')*2 + c[1] - '0')
			lo, hi = min(lo, n), max(hi, n)
		}
		switch {
		case orBelowRx.MatchString(text):
			return 0, hi - 1, true
		case orAboveRx.MatchString(text):
			return lo, rankNative, true
		}
		if hi == rankC2 && has(text, `\b(native|bilingual|\w*muttersprach\w*|mother tongue)\b`) && !strings.Contains(text, "near") && !strings.Contains(text, "annaehernd") {
			hi = rankNative
		}
		return lo, hi, true
	}
	for _, l := range levelWords {
		if l.rx.MatchString(text) {
			return l.lo, l.hi, true
		}
	}
	return 0, 0, false
}

// speaks returns the user's level in a language.
func (p *person) speaks(key string) (l Language, lo, hi float64, ok bool) {
	for _, l := range p.k.Languages {
		if slices.Contains(languagesIn(words(l.Name)), key) {
			lo, hi, ok := parseLevel(words(l.Level))
			return l, lo, hi, ok
		}
	}
	return Language{}, 0, 0, false
}

// listed reports whether the profile names the language at all.
func (p *person) listed(key string) bool {
	return slices.ContainsFunc(p.k.Languages, func(l Language) bool { return slices.Contains(languagesIn(words(l.Name)), key) })
}

func spokenLanguage(p *person, r *reading) (*Answer, bool) {
	if has(r.label, `\b(kommunikationssprache|communication language|preferred language|language .{0,20}prefer|bevorzugte sprache)\b`) && r.q.Choice() {
		// The language the application is written in, if the user speaks it well.
		if _, lo, _, ok := p.speaks(p.k.Job.Language); !ok || lo < 5 {
			return nil, true
		}
		v, ok := r.only(func(_ int, o string) bool { ks := languagesIn(o); return len(ks) == 1 && ks[0] == p.k.Job.Language })
		return derived(v, ok, "job:language")
	}
	if a, claimed := p.whichLanguages(r); claimed {
		return a, true
	}
	if allTonguesRx.MatchString(r.ask) && r.free() && r.q.Input != "date" && !notSpeakRx.MatchString(r.label) {
		var vs, bs []string
		for _, l := range p.k.Languages {
			if lo, _, ok := parseLevel(words(l.Level)); has(r.ask, `\b(fluent\w*|fliessend)\b`) && (!ok || lo < 5) {
				continue
			}
			v := l.Name
			if l.Level != "" {
				v += " (" + l.Level + ")"
			}
			vs, bs = append(vs, v), append(bs, "language:"+l.Name)
		}
		return derived(strings.Join(vs, ", "), len(vs) > 0, bs...)
	}
	if moreTonguesRx.MatchString(r.ask) && r.free() && r.q.Input != "date" {
		return p.moreLanguages(r)
	}
	langs := languagesIn(r.ask)
	if len(langs) == 0 {
		langs = languagesIn(r.label)
	}
	if len(langs) == 0 || has(r.ask, `\b(in|of|at) (your|deine\w*|the|our) (current |last |previous |aktuell\w* )?(team|company|job|role|office|project|thesis|firma)\b|\b(improve|learn|teach|dream|(want|like|prefer\w*) to)\b`) || !speakRx.MatchString(r.label) || notSpeakRx.MatchString(r.label) {
		return nil, false
	}
	if scaleRx.MatchString(r.label) && len(langs) == 1 && r.free() {
		l, lo, hi, ok := p.speaks(langs[0])
		if !ok || has(r.label, `\b1 (being|is) (the )?(highest|best)\b`) || strings.Contains(r.label, " 5") {
			return nil, true
		}
		if hi == rankNative {
			lo = rankC2
		}
		return derived(whole(math.Round(lo/rankC2*10)), true, "language:"+l.Name) // C2 is the top of ten
	}
	if otherTongueRx.MatchString(r.ask) || r.q.Input == "date" {
		return nil, true
	}
	if r.polar() || r.free() && has(r.ask, `^(do|does|are|is|can|have|sprichst|sprechen|bist|sind|hast|verfuegst|verfuegen|koennen|kannst)\b`) || r.box() {
		if p.unread(r, languageFiller.ReplaceAllString(speakRx.ReplaceAllString(r.ask, " "), " ")) > 1 {
			return nil, true // speaking it is only part of what they want
		}
		need, atLeast := r.levelAsked()
		out := yes
		var bs []string
		for _, k := range langs {
			floor, sure := need, atLeast
			if len(langs) > 1 && has(r.ask, `\b(native|muttersprach\w*)\b.*\b(fluent|fliessend\w*)\b`) {
				floor, sure = rankC2, rankC2 // "native German and fluent English"
				if k != langs[0] {
					floor, sure = 4, 5
				}
			}
			if len(langs) > 1 && k != langs[0] && has(r.ask, `\b(or|oder)\b`) && !has(r.ask, `\b(and|und)\b`) {
				out = either(out, p.reaches(k, floor, sure)) // one of them will do
			} else {
				out = both(out, p.reaches(k, floor, sure))
			}
			if l, _, _, ok := p.speaks(k); ok {
				bs = append(bs, "language:"+l.Name)
			}
		}
		if out == unknown {
			return nil, true
		}
		if len(bs) == 0 {
			bs = []string{"languages"}
		}
		// "Yes, I am fluent" and "Yes, I have a few words" are levels, not a yes.
		if v, ok := r.yesNo(out == yes, true); ok {
			return derived(v, true, bs...)
		}
		if len(langs) != 1 {
			return nil, true
		}
	}
	if len(langs) != 1 {
		return nil, true
	}
	l, lo, hi, ok := p.speaks(langs[0])
	basis := "language:" + l.Name
	switch {
	case ok:
	case p.k.Settled && len(p.k.Languages) > 0 && !p.listed(langs[0]): // the user listed the ones they speak
		basis = "languages"
		if r.q.Choice() {
			v, ok := r.only(func(_ int, o string) bool {
				return noneOptRx.MatchString(o) || has(o, `^(don t|do not) speak\b|^([ab][12]|basic) or (below|lower|less)$`)
			})
			return derived(v, ok, basis)
		}
		return derived(r.say("I do not speak it", "Spreche ich nicht"), r.free() && r.q.Input != "number", basis)
	default:
		return nil, true
	}
	if !r.q.Choice() {
		if !r.free() {
			return nil, true
		}
		return derived(l.Level, true, basis)
	}
	v, ok := r.pickLevel(lo, hi)
	return derived(v, ok, basis)
}

var (
	allTonguesRx  = regexp.MustCompile(`^((which|what) (\w+ )?languages? (do|can|are) you (speak|spoken)?|languages? (spoken|skills?|and (their )?levels?|you speak)$|(please )?list (all )?(the )?languages you speak|welche sprachen (sprichst|sprechen)|sprachkenntnisse$)\b`)
	moreTonguesRx = regexp.MustCompile(`\b(speak|fluent in) any (other |additional |further )?languages?\b|\bsprichst du (noch )?(weitere|andere) sprachen\b`)
)

// moreLanguages answers whether the user speaks more languages than the ones the question names. Who listed at least
// two had the chance to name the others.
func (p *person) moreLanguages(r *reading) (*Answer, bool) {
	named := languagesIn(r.label)
	if len(named) == 0 || len(p.k.Languages) < 2 {
		return nil, true
	}
	floor := 3.0
	if has(r.label, `\b(fluent\w*|fliessend)\b`) {
		floor = 5
	}
	var vs, bs []string
	for _, l := range p.k.Languages {
		ks := languagesIn(words(l.Name))
		if len(ks) != 1 {
			return nil, true
		}
		if slices.Contains(named, ks[0]) {
			continue
		}
		switch lo, hi, ok := parseLevel(words(l.Level)); {
		case !ok || lo < floor && hi >= floor:
			return nil, true
		case lo >= floor:
			vs, bs = append(vs, l.Name+" ("+l.Level+")"), append(bs, "language:"+l.Name)
		}
	}
	if len(vs) == 0 {
		return derived(r.say("No", "Nein"), true, "languages")
	}
	return derived(strings.Join(vs, ", "), true, bs...)
}

// levelAsked is the lowest rank that counts as a yes, and the rank from which it is certain.
func (r *reading) levelAsked() (floor, sure float64) {
	text := r.label
	if lo, _, ok := parseLevel(cefrOnly(text)); ok {
		return lo, lo
	}
	switch {
	case has(text, `\b(nahezu muttersprach\w*|near native|native level)\b`):
		return rankC2, rankC2
	case has(text, `\b(native|bilingual|muttersprach\w*)\b`) && !strings.Contains(text, "fluent"):
		return rankC2, rankNative
	case has(text, `\b(excellent|fluen\w*|fliessend\w*|vloeiend|professional\w*|business\w*|verhandlungssicher\w*|bilingual|conduct business|effectively)\b`):
		return 4, 5
	case has(text, `\b(comfortable|conversation|communicate|work in)\b`):
		return 3, 4
	}
	return 1, 3
}

func cefrOnly(text string) string {
	codes := cefrRx.FindAllString(pairedRx.ReplaceAllString(text, "${1}1 ${1}2"), -1)
	if len(codes) == 0 {
		return ""
	}
	return strings.Join(codes, " ")
}

// reaches says whether the user speaks a language at least at a level. A language the profile does not list is no
// good command of it, but only when the profile lists others: then they had the chance to name it.
func (p *person) reaches(key string, floor, sure float64) tri {
	_, lo, hi, ok := p.speaks(key)
	switch {
	case ok && lo >= sure:
		return yes
	case ok && hi < floor:
		return no
	case ok:
		return unknown
	case p.listed(key):
		return unknown
	case p.k.Settled && len(p.k.Languages) > 0:
		return no
	case floor >= 4 && len(p.k.Languages) >= 2 && key != "en" && !p.homeSpeaks(key):
		return no
	}
	return unknown
}

func (p *person) homeSpeaks(key string) bool {
	if p.home == nil {
		return true
	}
	return slices.Contains(map[string][]string{"DE": {"de"}, "AT": {"de"}, "CH": {"de", "fr", "it"}, "BE": {"nl", "fr", "de"}, "LU": {"fr", "de"},
		"NL": {"nl"}, "FR": {"fr"}, "IT": {"it"}, "ES": {"es"}, "PT": {"pt"}, "PL": {"pl"}}[p.home.code], key)
}

// pickLevel returns the option that names the user's level. Scales differ: where "advanced" and "fluent" both exist,
// fluent is the higher one; where nothing is above C2, native speakers belong there.
func (r *reading) pickLevel(lo, hi float64) (string, bool) {
	type at struct {
		lo, hi float64
		i      int
	}
	var all []at
	codes, advanced, fluent, full, top := 0, false, false, false, 0.0
	for i, o := range r.opts {
		a, b, ok := parseLevel(o)
		if !ok {
			continue
		}
		if cefrRx.MatchString(pairedRx.ReplaceAllString(o, "${1}1 ${1}2")) {
			codes++
		} else {
			advanced = advanced || a == 5 && b == 5 && !has(o, `\bfluent\w*\b`)
			fluent = fluent || has(o, `\b(fluent\w*|fliessend\w*)\b`)
			full = full || strings.Contains(o, "full professional") || strings.Contains(o, "fully professional")
		}
		all = append(all, at{a, b, i})
		top = max(top, b)
	}
	if len(all) < 2 {
		return "", false
	}
	for i := range all {
		o := r.opts[all[i].i]
		coded := cefrRx.MatchString(pairedRx.ReplaceAllString(o, "${1}1 ${1}2"))
		switch {
		case coded:
		case advanced && fluent && has(o, `\b(fluent\w*|fliessend\w*)\b`) && all[i].lo == 5:
			all[i].lo = 6
		case full && has(o, `\bprofessional working\b`) && !strings.Contains(o, "full"):
			all[i].lo, all[i].hi = 4, 4
		}
		if all[i].hi == top && top == rankC2 {
			all[i].hi = rankNative // nothing above it: native speakers belong here
		}
	}
	// A grid of "min. A1, min. B1, min. C1": the highest step the user reaches.
	grid := 0
	for _, a := range all {
		if has(r.opts[a.i], `^(min|mindestens|at least)\b`) {
			grid++
		}
	}
	if grid >= 2 {
		best, bestLo := -1, -1.0
		for _, a := range all {
			if a.lo <= lo && a.lo > bestLo {
				best, bestLo = a.i, a.lo
			}
		}
		if best >= 0 {
			return r.q.Options[best], true
		}
		return "", false
	}
	level := lo
	if hi == rankNative {
		level = rankNative
		if v, ok := r.only(func(_ int, o string) bool {
			return has(o, `\b(native|\w*muttersprach\w*|mother tongue|first language)\b`) && !has(o, `\b(near|nahezu|annaehernd|like)\b|\bmuttersprach\w*niveau\b`)
		}); ok {
			return v, true
		}
	}
	exact := codes > 0 && slices.ContainsFunc(all, func(a at) bool { return a.lo == level && a.hi == level })
	found := -1
	for _, a := range all {
		if exact && a.lo != a.hi {
			continue // "B2/C1" beside "C1"
		}
		if level < a.lo || level > a.hi {
			continue
		}
		if lo != hi && hi > a.hi && hi != rankNative { // "fluent" in the profile, C1 and C2 on the form
			return "", false
		}
		if found >= 0 {
			return "", false
		}
		found = a.i
	}
	if found < 0 {
		return "", false
	}
	return r.q.Options[found], true
}

// whichLanguages ticks the languages the user speaks.
func (p *person) whichLanguages(r *reading) (*Answer, bool) {
	if !r.q.Choice() || !has(r.label, `\b(languages?|sprachen?|proficienc(y|ies))\b`) || notSpeakRx.MatchString(r.label) {
		return nil, false
	}
	named, all := 0, map[string]bool{}
	for _, o := range r.opts {
		if ks := languagesIn(o); len(ks) == 1 {
			named++
			all[ks[0]] = true
		}
	}
	if named*2 < len(r.opts) || len(all) < 2 {
		return nil, false
	}
	floor := 3.0
	if has(r.label, `\b(fluent\w*|fliessend|native)\b`) {
		floor = 5
	}
	var vs, bs []string
	for i, o := range r.opts {
		ks := languagesIn(o)
		if len(ks) != 1 {
			continue
		}
		if l, lo, hi, ok := p.speaks(ks[0]); ok && lo >= floor {
			if from, to, leveled := parseLevel(o); leveled && (from > hi || to < lo) {
				continue // "English - Basic / A2": one level of a language they speak better
			}
			vs, bs = append(vs, r.q.Options[i]), append(bs, "language:"+l.Name)
		}
	}
	if r.q.Input != "checkbox_group" && len(vs) != 1 {
		return nil, true // one may be chosen, and several are true
	}
	return derived(strings.Join(vs, "; "), len(vs) > 0, bs...)
}
