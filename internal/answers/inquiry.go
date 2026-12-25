package answers

import (
	"regexp"
	"slices"
	"strings"
)

// inquiry is what a question asks experience with: every part is needed, one term of a part is enough.
type inquiry struct {
	parts [][]term
	// strong: in a job, not only known.
	strong bool
	// murky: tied to something else, such as the employer or a place, that the CV does not settle.
	murky bool
	// certified: it wants a certificate, which experience does not replace.
	certified bool
	// named: it names the employer; employer: and that is no technology of its own.
	named, employer bool
}

// plainWords change nothing about what experience is asked with.
var plainWords = wordSet(`a about ability able above abteilung across act active actively activities activity actually additional adjacent advanced after against aktiv all along already also always am an andere anderen any anything application applications apply applying approach approaches are area areas aren as at aufbau auf aus aware
	back based basic basis be been before beginning being below bereits beruflich berufliche beruf berufserfahrung besitzt best between beyond big biggest bis bisher bitte both briefly bring bringst brought build building built but by called can capability career case choose clear clearly closely code coded codebase collaboration combination comfortable commercial commercially comparable company companies complex component components comprehensive
	concepts concrete confident confidently consider considered consists contain contains core could coworkers create created creating current currently customized
	da daily dann das dass day days dedicated deep deeply dein deine deiner define degree deiner deliver delivered delivering delivery demonstrable demonstrated den der des describe describes designed designing detail detailed develop developed developer developers developing development dich did die diese dieser different dir direct directly do does doing domain done dort du durch during
	e each effective effectively eg eigenen eigenstaendig eigenverantwortlich ein eine einem einen einer eines eingesetzt either em employed employer en end engineer engineering engineers enough ensure ensuring entire entwickelt entwicklung entwickeln environment environments equivalent erfahren erfahrung erfahrungen erfolgreich etc eu even ever every everyday evidence examples excellent excluding existing expected experience experienced experiences expert expertise explain exposure extensive extensively extent
	familiar familiarity far features feature field fields first following for form formal formerly forms foundation four framework frameworks freelance from full fully functional fundamentals fuer
	gained gathering general gearbeitet genannten generally genutzt gesammelt gib given good great growing haben habe hand handled handling hands has hast hat have having help helped high highly hilfsmittel how however
	i ich ihr ihre ihnen im implement implementation implemented implementing important in inc include included includes including incl individual individually industry industries industrie branche inklusive inside instance integration integrate integrated integrating intensive interested into involve involved involving is it its itself
	jahre jahren job jobs jede jeweils kannst kenntnisse kennst know knowledge knowledgeable knowing kind konkret kurz
	landscape language languages large larger last least level levels leverage leveraging library libraries life like live ll logic long look looking lot low
	main mainly maintain maintained maintaining maintenance major make making many massgeblich maybe me mehr mehrere meaningful method methods mindestens minimum mit moderate modern modernen more most much multiple must my
	name native nachweislich nachweisbar need needed new no non not noch number nutzen nutzt
	oder of off offered on once one ongoing online only operate operated operating operation operational operations or ordinary organisation organization original other others our out outside over overall own owned ownership
	paid part particular partly parts past patterns per perform performance performed performing person personal personally phase phases please plus point position positions possess practical practically practice practices praktische praxis prefer preferably preferred previous previously primarily primary principles prior privately problem problems process processes produce production productive product products professional professionally proficiency proficient program programs project projects projekt projekte projekten proper proven provide provided provider providers providing proof
	quite range rate rated rating grade rank ranks classify assess statement reflects proficiently applicable formed underlying loaded real really recent recently regular regularly related relevant require required requirements requires respective responsibility responsibilities responsible robust role roles run running
	same scalable scale scaled scaling scope section seen self selected senior service services setting settings several shaping share should show sich sicher sie significant significantly similar simple since single sind size skill skills small so software solid solution solutions solve solving some somebody someone something sound special specialization specialisation specific specifically stack start state status still strong strongly structure stuff substantial success successful successfully such suitable summarise summarize support supported supporting sure system systems
	tag take taken taking task tasks team teams tech technical technically technische technologies technologien technology tell term terms than that the their them themselves then there these they thing things this those three through throughout thus time times to together tool tooling tools topic topics total track record type types typically
	und underlying understand understanding understood units until up us use used user users uses using usually utilise utilising utilize utilizing u
	various vast verantwortung verantwortet verantwortlich verfuegst verfuegen vergleichbar vergleichbaren vergleichbare vertraut via view von vor
	want warst was way ways we well welche welchem welchen welcher were what when where whether which while who whole will with within without wo working work worked works world would write writing written wurde
	year years yes yet you your yours yourself zu zum zur zusammen umgang umfeld umgesetzt weiterentwickelt betrieben betreut hands got prozess z b e g i d h s t re ve
	0 1 2 3 4 5 6 7 8 9 10 12 15 20 two five six seven eight ten eleven twelve half zwei drei vier fuenf months month monate quarter past
	least dass sowie bzw deutlich gute guten sehr allgemein allgemeine einem beim als an am ist
	avez vous justifiez disposez au moins ans annees experience de des du la le les en tant que qu une un avec dans pour et ou votre hai maturato almeno anni di esperienza come nel nella con lavorativa ambito tienes tiene experiencia anos con el los las cuentas minimo stages alternances comprises compris non cdi
	reliably reliable quality clean safely secure day-to-day independent independently end-to-end discovery initiative initiatives
	launched launch shipped ship managed manage managing led lead leading owned worked configured configure configuring set setup deployed deploy deploying deployment tested wrote write administered administering administration migrated supervised operator serve served troubleshoot troubleshooting debugging debug automate automated automating automation optimize optimizing optimization optimised optimisation improve improving improved
	certification certifications certificate certificates certified zertifikat zertifikate zertifizierung zertifizierungen zertifiziert
	har du har tidigare erfarenhet erfaring av att trabajado alguna vez deja travaille sur shortly
	coding scripting programming workflow workflows typical average abilities regular habitually
	viele vielen direkte direkten direkter fachlich fachliche fachlichen fachlicher technischer technisches ueber deinem deinen deines ihrem ihren ihres unter seit sammeln konntest konnten beschreibe beschreiben schildere beitrag persoenlich persoenlichen persoenliche internen interne lange contribution contributions involvement facing focussed focused
	platform platforms plattform plattformen infrastructure cloud-based based-on data workloads workload applications' solutions' interview consuming consume accept capable`)

// shortWords in capitals name no experience by themselves.
var shortWords = wordSet("it eu us uk hr hq de ai ki pm am i a uy ok bs ba ms")

var (
	strongRx = regexp.MustCompile(`\b(professional\w*|production|commercial\w*|proven|beruflich\w*|professionell\w*|berufserfahrung)\b`)
	// murkyRx ties a question to the employer, to people or to matters a CV does not settle.
	certifiedRx = regexp.MustCompile(`\b(certifi(ed|cates?|cations?)|zertifi\w*)\b`)
	murkyRx     = regexp.MustCompile(`\b(us|our|ours|competitors?|uns|unser\w*|wettbewerber\w*|freelanc\w*|self employed|part time|full time|teilzeit|night|shifts?|weekends?|abroad|ausland|remote\w*|hybrid|home ?office|on ?site|office|english|german|deutsch\w*|englisch\w*|international\w*|founder|founded|hired|hiring|hire|budget|publications?|published|patents?|university|studies|degree)\b`)
	joinerRx    = regexp.MustCompile(`(?i)\s*(\band/or\b|\bas well as\b|\bsuch as\b|\bfor (?:example|instance)\b|\bincluding\b|\binklusive\b|\be\.\s?g\.?|\bz\.\s?b\.?|\bsowie\b|\bbzw\.?|\band\b|\bund\b|\bor\b|\boder\b|\blike\b|\bwie\b|\bplus\b|\betc\b\.?|\bideally\b|\bpreferably\b|\bidealerweise\b|[,;&()/:–—]|\s-\s|\+\s)\s*`)
	// wholeRx are names with a joiner in them.
	wholeRx = regexp.MustCompile(`(?i)\bci ?/ ?cd\b|\btcp ?/ ?ip\b|\ba/b\b|\bpl/sql\b|\bs/4 ?hana\b|\br&d\b|\b24/7\b|\bui ?/ ?ux\b|\bux ?/ ?ui\b|\bfront[- ]?end and back[- ]?end\b|\bback[- ]?end and front[- ]?end\b|\bidentity and access management\b|\betl ?/ ?elt\b|\bshipped and operated\b|\bclient/server\b`)
)

// How a piece of a question is joined to the one before it.
const (
	joinAnd = iota
	joinOr
	joinSuch // examples of it
)

// inquire takes the text of a question apart into what it asks experience with.
func (p *person) inquire(raw string) inquiry {
	raw = wholeRx.ReplaceAllStringFunc(raw, func(s string) string {
		return strings.NewReplacer("/", "", "&", "", " and ", " ", " AND ", " ").Replace(s)
	})
	var out inquiry
	type piece struct {
		text string
		join int
		sure bool // joined by a word, not by a comma
	}
	var pieces []piece
	from, join, sure := 0, joinAnd, true
	brackets := false
	cut := func(to int) {
		if t := strings.TrimSpace(raw[from:to]); t != "" {
			pieces = append(pieces, piece{t, join, sure})
			join, sure = joinAnd, false
		}
	}
	for _, m := range joinerRx.FindAllStringSubmatchIndex(raw, -1) {
		cut(m[0])
		from = m[1]
		switch w := strings.ToLower(strings.TrimSpace(raw[m[2]:m[3]])); {
		case w == "or" || w == "oder" || w == "/" || w == "and/or" || strings.HasPrefix(w, "bzw"):
			join, sure = joinOr, true
		case w == "(":
			join, sure, brackets = joinSuch, true, true
		case w == ")":
			join, sure, brackets = joinAnd, true, false
		case w == "such as" || w == "like" || w == "wie" || strings.HasPrefix(w, "for ") || strings.HasPrefix(w, "e.") || strings.HasPrefix(w, "z."):
			join, sure = joinSuch, true
		case strings.HasPrefix(w, "etc"):
			join, sure = joinOr, true
		case w == "," || w == ";" || w == ":" || w == "–" || w == "—" || w == "-":
			if !sure || join == joinAnd {
				join, sure = joinAnd, brackets
			}
		case join != joinSuch:
			join, sure = joinAnd, true
		}
		if brackets && join == joinAnd && len(pieces) > 0 && pieces[len(pieces)-1].join != joinAnd {
			join = joinOr // "(AWS, GCP and Azure)" are examples of what stands before
		}
	}
	cut(len(raw))
	// In "Redux, Zustand or similar" the comma means the same as the word that ends the list.
	for i := len(pieces) - 2; i > 0; i-- {
		if !pieces[i].sure && pieces[i].join == joinAnd && pieces[i+1].join == joinOr && (pieces[i+1].sure || pieces[i].join == joinAnd) {
			pieces[i].join = joinOr
		}
	}
	for i := 1; i < len(pieces); i++ { // and after "such as" it goes on with examples
		if !pieces[i].sure && pieces[i].join == joinAnd && (pieces[i-1].join == joinSuch || pieces[i-1].join == joinOr && i > 1) {
			pieces[i].join = joinOr
		}
	}
	out.named = namesCompany(words(raw), p.k.Job.Company)
	out.certified = certifiedRx.MatchString(words(raw)) && !has(words(raw), `\b(experience|erfahrung\w*|knowledge|skills?) (with|in|mit|of)\b|\b(or|oder|and|und|kenntnisse)\b`)
	out.employer = out.named && !isTech(companyKey(p.k.Job.Company))
	for _, x := range pieces {
		w := words(x.text)
		out.strong = out.strong || strongRx.MatchString(w)
		out.murky = out.murky || murkyRx.MatchString(w)
		ts := p.termsIn(x.text)
		if len(ts) == 0 {
			continue
		}
		last := len(out.parts) - 1
		// An industry in brackets narrows what stands before it; a technology there is an example of it.
		if x.join == joinSuch && last >= 0 && ts[0].field != nil && len(out.parts[last]) == 1 && out.parts[last][0].words != nil {
			x.join = joinAnd
		}
		if x.join != joinAnd && last >= 0 {
			out.parts[last] = append(slices.Clone(out.parts[last]), ts[0])
			ts = ts[1:]
		}
		for _, t := range ts {
			out.parts = append(out.parts, []term{t})
		}
	}
	return out
}

// termsIn returns the terms of a piece of text in their order.
func (p *person) termsIn(raw string) []term {
	type hit struct {
		from int
		t    term
	}
	var hits []hit
	text := " " + strings.ReplaceAll(words(raw), "hands on", " ") + " "
	blank := func(m []int) { text = text[:m[0]] + strings.Repeat(" ", m[1]-m[0]) + text[m[1]:] }
	// Technologies first, the longest name first: "machine learning" is no "learning".
	starts := match(`\S+`).FindAllStringIndex(text, -1)
	for i := 0; i < len(starts); i++ {
		for n := min(maxTechWords, len(starts)-i); n > 0; n-- {
			from, to := starts[i][0], starts[i+n-1][1]
			key := techKey(text[from:to])
			_, kind := kindsOf[key]
			_, mine := p.knows(key)
			if !isTech(key) && !kind && !mine && sameTech[key] == "" || n == 1 && ambiguousTech[key] && !capitalized(raw, key) || strings.TrimSpace(key) == "" {
				continue
			}
			hits = append(hits, hit{from, term{tech: key, name: techName(raw, key)}})
			blank([]int{from, to})
			i += n - 1
			break
		}
	}
	var gaps [][]int
	for i := range fields {
		f := &fields[i]
		m := f.rx.FindStringIndex(text)
		if m == nil {
			continue
		}
		hits = append(hits, hit{m[0], term{field: f}})
		if f.gaps {
			for _, w := range match(`\S+`).FindAllStringIndex(text[m[0]:m[1]], -1) {
				gaps = append(gaps, []int{m[0] + w[0], m[0] + w[1]})
			}
			gaps = slices.DeleteFunc(gaps, func(g []int) bool { return gapWords[text[g[0]:g[1]]] })
			skipped := text
			blank(m)
			for _, g := range gaps { // put back what the field skipped
				text = text[:g[0]] + skipped[g[0]:g[1]] + text[g[1]:]
			}
			continue
		}
		blank(m)
	}
	var rest []string
	at := 0
	for _, m := range match(`\S+`).FindAllStringIndex(text, -1) {
		w := text[m[0]:m[1]]
		short := len(w) < 3 && (!strings.Contains(raw, strings.ToUpper(w)) || shortWords[w]) // "BI", "VR"
		if plainWords[w] || strongRx.MatchString(w) || murkyRx.MatchString(w) || short || match(`^\d+$`).MatchString(w) || namesCompany(w, p.k.Job.Company) {
			continue
		}
		if len(rest) == 0 {
			at = m[0]
		}
		rest = append(rest, w)
	}
	if len(rest) > 0 {
		hits = append(hits, hit{at, term{words: rest}})
	}
	slices.SortStableFunc(hits, func(a, b hit) int { return a.from - b.from })
	out := make([]term, len(hits))
	for i, h := range hits {
		out[i] = h.t
	}
	return out
}

// techName is how to write a technology: as the dictionary does, else as the question does.
func techName(raw, key string) string {
	if n := techs[key]; n != "" {
		return n
	}
	for _, w := range strings.FieldsFunc(raw, func(r rune) bool { return strings.ContainsRune(" ,;:?!()/", r) }) {
		if techKey(w) == key {
			return strings.Trim(w, `."'“”`)
		}
	}
	return key
}

// finding is what the profile says to an inquiry.
type finding struct {
	holds tri
	years float64 // the shortest time of the parts
	dated bool
	basis []string
	shown []term // one of each part that is shown
	lacks []term // terms nothing shows
}

// settledBasis says that an answer rests on the user's word that they have not done what the profile does not name.
const settledBasis = "settled"

// look holds an inquiry against the profile. Every part has to be shown; what is not shown means no only for a settled
// profile.
func (p *person) look(q inquiry) finding {
	out := finding{holds: yes, dated: true, years: endless}
	if len(q.parts) == 0 {
		return finding{}
	}
	for _, part := range q.parts {
		var best proof
		found := false
		for _, t := range part {
			pr := p.prove(t)
			if q.certified {
				pr = p.certified(t)
			}
			if !pr.shown {
				out.lacks = append(out.lacks, t)
				continue
			}
			if !found || pr.dated && (!best.dated || pr.years > best.years) {
				if found {
					pr.basis = append(best.basis, pr.basis...)
				} else {
					out.shown = append(out.shown, t)
				}
				best, found = pr, true
			}
		}
		switch {
		case !found:
			out.holds = both(out.holds, no)
			continue
		case q.strong && part[0].tech != "" && len(best.at) == 0 && (!best.dated || best.years < 1):
			out.holds = both(out.holds, unknown) // known, but nothing says that it was in a job
		}
		out.basis = append(out.basis, best.basis...)
		out.dated = out.dated && best.dated
		out.years = min(out.years, best.years)
	}
	if out.holds == no {
		out.years, out.dated, out.basis = 0, p.k.Settled, []string{settledBasis}
		if !p.k.Settled {
			out.holds = unknown
		}
	}
	if q.murky && out.holds == yes {
		out.holds = unknown
	}
	if !out.dated {
		out.years = 0
	}
	return out
}
