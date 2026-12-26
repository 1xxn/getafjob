package answers

import (
	"regexp"
	"slices"
	"strings"
)

var (
	employerRx = regexp.MustCompile(`^((what|who) is )?((the )?name of )?(your )?((current|present|most recent|last|latest|currently|aktueller?|derzeitiger?|letzter?)( (or|and|oder|bzw))? ?)+(or most recent |or last |or previous |previous |most recent )?(your )?(employer|company|company name|organi[sz]ation|arbeitgeber|firma|unternehmen)( name)?$|^where (have|do) you (most recently worked|currently work)$`)
	jobTitleRx = regexp.MustCompile(`^(what is )?(your )?((current|present|most recent|last|latest|aktuelle\w*|derzeitige\w*|letzte\w*)( (or|and|oder|bzw))? ?)+(or most recent |or previous |previous |most recent )?(job title|title|position|role|job|jobtitel|berufsbezeichnung|stellenbezeichnung|rolle)$|^(headline|job title|aktuelle position|current position)$`)
)

// The words of a question about the present employer and the present title.
var (
	employerWords = wordSet(`what whats who where is s the a name of your you current currently present most recent last latest and or now employer company organisation organization firm work working for at with do are employed by please enter provide bei welchem welcher welches unternehmen firma arbeitgeber arbeitest arbeiten du sie derzeit aktuell momentan bist sind beschaeftigt angestellt dein deine ihr ist gerade`)
	titleWords    = wordSet(`what whats is s the of your you current currently present most recent last latest and or now job title position role in at official exact please enter provide do have hold`)
)

// onlyWords reports a text made of nothing but the words of a set.
func onlyWords(text string, set map[string]bool) bool {
	for w := range strings.FieldsSeq(text) {
		if !set[w] {
			return false
		}
	}
	return text != ""
}

// currentJob answers the present or last employer and title.
func currentJob(p *person, r *reading) (*Answer, bool) {
	label := strings.TrimSpace(match("( required| optional)$").ReplaceAllString(r.ask, ""))
	label = strings.ReplaceAll(label, "current most recent", "current or most recent")
	label = match(`^what is the name of your `).ReplaceAllString(label, "")
	employer, title := employerRx.MatchString(label), jobTitleRx.MatchString(label)
	if !employer && !title && has(label, `\b(current|currently|present|recent|last|latest|now|you work|working|derzeit|aktuell|momentan|gerade)\b`) { // the same words in another order
		employer = onlyWords(label, employerWords) && has(label, `\b(employer|company|organi[sz]ation|firm|unternehmen|firma|arbeitgeber)\b`)
		title = !employer && onlyWords(label, titleWords) && has(label, `\b(title|position|role)\b`)
	}
	if !employer && !title {
		return nil, false
	}
	if !r.free() || r.q.Input == "date" || notOwnRx.MatchString(words(r.q.Section)) {
		return nil, true
	}
	s, ok := p.current()
	if !ok && has(label, `\b(recent|last|latest|previous|letzte\w*)\b`) || !ok && label == "headline" {
		s, ok = p.latest()
	}
	switch {
	case ok && employer:
		return derived(s.Name, true, "work")
	case ok:
		return derived(s.Title, true, "work")
	case len(p.work) > 0:
		return nil, true // no job at the moment
	case employer:
		return derived(p.fact("work.current_employer"), true, "fact:work.current_employer")
	}
	return derived(p.fact("work.current_title"), true, "fact:work.current_title")
}

var (
	workedRx   = regexp.MustCompile(`\b(worked|work|working|employed|employee|employment|intern(ed)?|contract(ed|or)|consult(ed|ant)|provided services|beschaeftigt|gearbeitet|angestellt|taetig|arbeite(n|st)|associate|on (our|the) payroll|jobber|arbeider|arbejder|jobbar|arbetar|werk je|lavori|travaillez)\b`)
	pastWorkRx = regexp.MustCompile(`\b(ever|before|previous(ly)?|past|former(ly)?|currently|current|in the last|over the last|within the|bereits|schon|frueher|jemals|allerede|redan|al bij|gia|deja|are you (an|a))\b`)
	// aroundRx: about others, about using the company's product, or about a kind of company.
	aroundRx  = regexp.MustCompile(`\b(colleagues?|anybody|of yours|experience|used|using|product|customers?|partners?|suppliers?|vendors?|competitors?|friends?|anyone|someone|know|start ?ups?|scale ?ups?|authori[sz]\w*|authori[sz]ation|sponsor\w*|legally|remotely|office|days|willing|when|why|what|where|how many|how long|permits?|hold|refer\w*|living|government|union|references?|reason for leaving)\b`)
	appliedRx = regexp.MustCompile(`\b(applied|apply|interview\w*|hiring process|application|beworben|considered|bewerbung)\b`)
	hereRx    = regexp.MustCompile(`\b(with us|our payroll|for us|at us|here|our (company|organi[sz]ation|firm|group)|this (company|organi[sz]ation|employer)|the company|bei uns|fuer uns|unserem unternehmen|unserer firma)\b`)
	legalRx   = regexp.MustCompile(`\b(gmbh|ag|se|kg|co|ug|inc|ltd|llc|plc|corp|corporation|limited|holding|group|gruppe|bv|b v|nv|n v|sa|s a|ab|oy|as|mbh|ev|e v|the|international|deutschland|germany|technologies|technology|software|labs|company)\b`)
)

// companyKey is the name of a company without its legal form.
func companyKey(name string) string {
	w := match(` (job board|jobs|careers|career page)$`).ReplaceAllString(words(name), "")
	if k := strings.Join(strings.Fields(legalRx.ReplaceAllString(w, " ")), " "); k != "" {
		return k
	}
	return w
}

// names reports whether a normalized text names the company.
func namesCompany(text, name string) bool {
	k := companyKey(name)
	if k == "" {
		return false
	}
	return strings.Contains(" "+text+" ", " "+k+" ") || len(k) >= 5 && strings.Contains(strings.ReplaceAll(text, " ", ""), strings.ReplaceAll(k, " ", ""))
}

// employedHere answers whether the user worked for the employer before, from their positions.
func employedHere(p *person, r *reading) (*Answer, bool) {
	company := p.k.Job.Company
	ours := hereRx.MatchString(r.ask) || namesCompany(r.ask, company)
	worked, applied := workedRx.MatchString(r.ask), appliedRx.MatchString(r.ask)
	if !ours || has(r.ask, `^are you (currently )?still\b`) || !pastWorkRx.MatchString(r.ask) || !worked && !applied || aroundRx.MatchString(withoutCompany(r.ask, company)) {
		return nil, false
	}
	if !r.q.Choice() && !r.free() || !r.q.Choice() && !has(r.ask, `^(have|has|are|were|do|did|hast|haben|warst|waren|bist|sind|jobber|arbeider|arbejder|jobbar|arbetar|werk)\b`) {
		return nil, true
	}
	before := slices.ContainsFunc(p.k.Applied, func(c string) bool { return companyKey(c) == companyKey(company) })
	var here []stint
	for _, s := range p.work {
		if k := companyKey(s.Name); k != "" && (k == companyKey(company) || len(k) >= 3 && strings.Contains(" "+r.label+" ", " "+k+" ")) {
			here = append(here, s)
		}
	}
	switch {
	case worked && len(here) > 0:
		v, ok := r.yesNo(true, true)
		return derived(v, ok, "work:"+here[0].Name)
	case applied && before:
		v, ok := r.yesNo(true, true)
		return derived(v, ok, "applied")
	case applied || len(p.work) == 0 || companyKey(company) == "":
		return nil, true // only the user knows
	}
	if r.q.Choice() {
		v, ok := r.only(func(_ int, o string) bool { return stance(o) < 0 })
		if !ok { // "No, but I have in the past" beside "No, never"
			v, ok = r.only(func(_ int, o string) bool { return stance(o) < 0 && has(o, `\bnever\b`) })
		}
		return derived(v, ok, "work")
	}
	v, ok := r.yesNo(false, true)
	return derived(v, ok, "work")
}

var (
	tiesRx = regexp.MustCompile(`\b(applied|interviewed|(participated|taken part|been) in (a |our |the )?(hiring|recruitment|interview|application)|customers?|clients?|partners?|suppliers?|vendors?|connections?|acquaintances?|(know|knows) (anyone|anybody|someone|somebody)|kennst du (jemand\w*|wen)|beworben|kund(e|in|en)|lieferant\w*|geschaeftspartner\w*)\b`)
	// tiesNotRx is more than that statement says: use of a product, money, somebody else's ties.
	tiesNotRx   = regexp.MustCompile(`\b(experience|erfahrung|used|using|use|products?|account|app|shares?|stocks?|financial|invest\w*|procurement|refer\w*|recommend\w*|connected to|competitors?|senior leaders?|how|why|when|which|would you|willing|will you|can you|speak\w*|present\w*|work with|working with|worked with|role|position)\b`)
	otherRoleRx = regexp.MustCompile(`\b(any|an) other (role|position|job|stelle)s?\b`)
)

// ties answers from the statement that the user has had nothing to do with the employer so far. An application sent
// from here is known better.
func ties(p *person, r *reading) (*Answer, bool) {
	company := p.k.Job.Company
	ask := otherRoleRx.ReplaceAllString(r.ask, " ")
	if ask, _, ok := strings.Cut(ask, " if yes"); ok {
		r = &reading{q: r.q, label: ask, ask: ask, raw: r.raw, opts: r.opts, asks: r.asks, de: r.de}
	}
	if p.fact("statement.ties") != "none" || !hereRx.MatchString(ask) && !namesCompany(ask, company) || !tiesRx.MatchString(ask) || tiesNotRx.MatchString(withoutCompany(ask, company)) || !has(ask, yesNoAsk) {
		return nil, false
	}
	basis := []string{"fact:statement.ties"}
	if appliedRx.MatchString(ask) && slices.ContainsFunc(p.k.Applied, func(c string) bool { return companyKey(c) == companyKey(company) }) {
		return nil, false
	}
	if has(ask, `\b`+kinWords+`\b`) {
		if p.fact("statement.relatives") != "none" {
			return nil, false
		}
		basis = append(basis, "fact:statement.relatives")
	}
	v, ok := denied(p, r, "none")
	return derived(v, ok, basis...)
}

func withoutCompany(text, company string) string {
	if k := companyKey(company); k != "" {
		return strings.ReplaceAll(text, k, " ")
	}
	return text
}

// channel is a way to find a job, with the words that name it.
type channel struct {
	name string
	rx   *regexp.Regexp
}

var channels = []channel{
	{"linkedin", regexp.MustCompile(`\blinked ?in\b`)},
	{"xing", regexp.MustCompile(`\bxing\b`)},
	{"stepstone", regexp.MustCompile(`\bstep ?stone\b`)},
	{"indeed", regexp.MustCompile(`\bindeed\b`)},
	{"glassdoor", regexp.MustCompile(`\bglassdoor\b`)},
	{"agency", regexp.MustCompile(`\b(agentur fuer arbeit|arbeitsagentur|arbeitsamt|bundesagentur\w*|federal employment agency)\b`)},
	{"employee", regexp.MustCompile(`\b(employee|mitarbeiter\w*|referral|referred|team ?member|empfehlung eines|refer\w*|cooptation)\b`)},
	{"friend", regexp.MustCompile(`\b(friends?|freund\w*|bekannte\w*|word of mouth|family|persoenliche empfehlung|empfehlung|recommendation|colleague|network|netzwerk)\b`)},
	{"website", regexp.MustCompile(`\b((career|careers|karriere|company|our|unsere|unternehmens?|corporate|jobs) ?(web)?(page|pages|site|sites|website|websites|webseite|seite|seiten|portal)|website|web ?site|webseite|homepage|karriereseite|karriereportal)\b|\bcareers?$`)},
	{"board", regexp.MustCompile(`\b(job ?(board|boards|portal|portals|boerse|boersen|search|site|sites|websites?|listing|ad)|jobboerse\w*|jobportal\w*|online ?jobportal\w*|stellen(portal|portale|boerse|boersen|anzeige)\w*|online job\w*|other job \w+)\b`)},
	{"search", regexp.MustCompile(`\b(google|search engine|suchmaschine|suchergebnis\w*|online (research|search))\b`)},
	{"event", regexp.MustCompile(`\b(events?|fair|messe|conference|konferenz|meetup|karrieremesse|jobmesse)\b`)},
	{"social", regexp.MustCompile(`\b(social media|soziale\w* (medien|netzwerk\w*)|instagram|facebook|twitter|tiktok|youtube)\b`)},
}

func channelsOf(text string) []string {
	var out []string
	for _, c := range channels {
		if c.rx.MatchString(text) {
			out = append(out, c.name)
		}
	}
	return out
}

// jobBoards are the sources that are no employer's own page, with their names in English and German.
var jobBoards = map[string][2]string{
	"linkedin": {"LinkedIn", "LinkedIn"}, "xing": {"XING", "XING"}, "stepstone": {"StepStone", "StepStone"}, "indeed": {"Indeed", "Indeed"},
	"glassdoor": {"Glassdoor", "Glassdoor"}, "arbeitsagentur": {"Job board of the Federal Employment Agency (Germany)", "Jobbörse der Agentur für Arbeit"},
	"arbeitnow": {"Job board (Arbeitnow)", "Jobbörse (Arbeitnow)"}, "himalayas": {"Job board (Himalayas)", "Jobbörse (Himalayas)"},
	"berlinstartupjobs": {"Job board (Berlin Startup Jobs)", "Jobbörse (Berlin Startup Jobs)"}, "servicebund": {"Job board (service.bund.de)", "Stellenbörse (service.bund.de)"},
	"jobposting": {"Internet search", "Internetsuche"},
}

// jobChannel is how the job was found: the board it was listed on, else the employer's own page.
func (p *person) jobChannel() (names [2]string, order []string) {
	src, _, _ := strings.Cut(strings.ToLower(strings.TrimSpace(p.k.Job.Source)), ":")
	if src == "" {
		return names, nil
	}
	if b, ok := jobBoards[src]; ok {
		switch src {
		case "linkedin", "xing", "stepstone", "indeed", "glassdoor":
			return b, []string{src, "board"}
		case "arbeitsagentur":
			return b, []string{"agency", "board"}
		case "jobposting":
			return b, []string{"search"}
		}
		return b, []string{"board"}
	}
	return [2]string{"Company website", "Karriereseite des Unternehmens"}, []string{"website"}
}

var (
	heardRx = regexp.MustCompile(`\b((du kennst|sie kennen|ich kenne) (uns|euch|sie) (durch|von|ueber)|bewerbungskanal|got aware of|how (did|have) you (first |initially )?(hear|heard|learn|learned|find|found|come across|discover|become aware|get to know)|how you (first )?(heard|found|learned)|where (did|have) you (first )?(hear|heard|find|found|see|seen|learn|learned|come across)|(wie|wodurch|woher|wo) (bist|sind) (du|sie) (auf|zu) uns gekommen|(wie|wodurch|woher|wo) .{0,60}(aufmerksam|erfahren|gefunden|gehoert|gestossen|entdeckt|kennst du|kennen sie)|aufmerksam geworden|(source|origin|quelle) of (your )?(the )?application|source of application|vacancy advertised|hear about us|referral source|bewerbungsquelle|how did you first hear|what brought you|(the|specific|exact) source (where|through which|from which|you) |learned about (this|the|our) (position|job|role|opening)|(which|what|through which|via which|ueber welche\w*) (\w+ )?(platforms?|websites?|channels?|sources?|job ?boards?|portals?|kanal|plattform|portal) .{0,60}\b(find|found|see|saw|hear|heard|come|came|learn\w*|gefunden|aufmerksam|gesehen)\b.{0,30}\b(us|ad|advert\w*|job|role|position|vacancy|opening|posting|opportunity|company|uns|stelle\w*|anzeige)|come across (us|this|our|the)|` +
		`(waar|hoe) heb je .{0,40}(gevonden|gezien|gehoord|ontdekt)|(dove|come) (ci )?hai (sentito|conosciuto|trovato|saputo)|comment (avez vous|as tu) (entendu|connu|trouve|decouvert)|(como|donde|onde) (nos conociste|te enteraste|supiste|viste|encontraste|soube|conheceu|ficou sabendo|viu|encontrou))\b`)
	referRx = regexp.MustCompile(`\b(refer(red)?|referral|empfohlen|angeworben|geworben|empfehlung|recommended you)\b`)
)

func heardFrom(p *person, r *reading) (*Answer, bool) {
	if !heardRx.MatchString(r.label) || writeRx.MatchString(r.ask) && !r.q.Choice() && has(r.ask, `^(please )?(describe|explain|tell|walk|give|share (a|an|one|your))\b`) {
		return nil, false
	}
	if has(r.ask, `\bhow did you (find|learn|discover|get)`) && !has(r.ask, `\b(us|jobs?|role|position|opportunity|opportunities|company|vacancy|opening|posting)\b`) && !namesCompany(r.ask, p.k.Job.Company) {
		return nil, false
	}
	if has(r.label, `\b(who|wer|name of (the |your )?(person|employee|colleague|friend|recruiter|referr\w*)|von wem)\b`) || r.box() || r.q.Input == "date" {
		return nil, true
	}
	said := p.fact("work.heard_from")
	names, order := p.jobChannel()
	basis := "job:source"
	if said != "" {
		basis, order = "fact:work.heard_from", channelsOf(words(said))
	}
	if !r.q.Choice() {
		if said != "" {
			return derived(said, true, basis)
		}
		return derived(r.say(names[0], names[1]), names[0] != "", basis)
	}
	if said != "" {
		if v, ok := r.only(func(_ int, o string) bool { return o == words(said) }); ok {
			return derived(v, true, basis)
		}
	}
	for _, want := range order {
		var hits []int
		for i, o := range r.opts {
			if slices.Contains(p.optionChannels(o), want) {
				hits = append(hits, i)
			}
		}
		if want == "website" && len(hits) > 1 {
			own := slices.DeleteFunc(slices.Clone(hits), func(i int) bool { return !namesCompany(r.opts[i], p.k.Job.Company) })
			if len(own) == 1 {
				hits = own
			}
		}
		if len(hits) > 1 { // a group or a message there is another way
			if plain := slices.DeleteFunc(slices.Clone(hits), func(i int) bool {
				return has(r.opts[i], `\b(groups?|gruppe\w*|alumni|inmail|reach(ed)? out|outreach|contacted|messages?|nachricht|recruiters?|post|posts|ads?|advertisement|werbung|sponsored)\b`)
			}); len(plain) == 1 {
				hits = plain
			}
		}
		if len(hits) > 1 { // "LinkedIn Jobs" before "LinkedIn InMail"
			hits = slices.DeleteFunc(hits, func(i int) bool {
				return !has(r.opts[i], `\b(jobs?|boards?|postings?|listings?|stellenanzeige|jobboerse\w*|advertisement|anzeige|careers? ?(page|site|website)?|karriereseite)\b`)
			})
		}
		if len(hits) == 1 && !has(r.opts[hits[0]], `\b(reach(ed)? out|outreach|contacted|inmail)\b`) {
			return derived(r.q.Options[hits[0]], true, basis)
		}
		if len(hits) > 1 {
			return nil, true
		}
	}
	if len(order) == 0 && said == "" {
		return nil, true
	}
	v, ok := r.other()
	if !ok && slices.Contains(order, "linkedin") {
		v, ok = r.only(func(_ int, o string) bool { return has(o, `^(social (media|networks?)|soziale (medien|netzwerke))$`) })
	}
	return derived(v, ok, basis)
}

// optionChannels are the channels an option names; the employer's own name with "site" or "page" is its website.
func (p *person) optionChannels(o string) []string {
	out := channelsOf(o)
	if namesCompany(o, p.k.Job.Company) && has(o, `\b(site|page|website|webseite)\b`) && !slices.Contains(out, "website") && !strings.Contains(o, "linkedin") {
		out = append(out, "website")
	}
	if slices.Contains(out, "board") && slices.Contains(out, "website") && has(o, `\bjob (sites?|websites?)\b|\bother\b`) {
		out = slices.DeleteFunc(out, func(c string) bool { return c == "website" })
	}
	if has(o, `\b(news|newspaper|media|medien|presse)\b`) {
		out = slices.DeleteFunc(out, func(c string) bool { return c == "website" })
	}
	return out
}

// referrerRx asks for the person who referred the user.
var referrerRx = regexp.MustCompile(`^(who|by whom) (has )?(referred|recommended) you\b|\b(name|names) of (the |your |any )?(\w+ )?(referr?er|(person|employee|colleague|friend|contact) (that|who) (has )?(referred|recommended) you)\b|^(referred by|referr?er( s)?( name)?|referral name)$|^(wer|von wem) .{0,30}empfohlen|\bname (des|der) (mitarbeit\w*|person|kolleg\w*)\b.{0,30}\bempfohlen\b`)

// referral answers "were you referred": the autopilot found the job itself, so nobody did, unless the user says so.
func referral(p *person, r *reading) (*Answer, bool) {
	if referrerRx.MatchString(r.ask) && r.free() && r.q.Required && !heardRx.MatchString(r.label) {
		if t, basis := p.wasReferred(); t == no {
			if m := match(`(?i)\b(?:write|enter|type|put|state|say|answer)\s+["“'` + "`" + `]([^"”']{1,15})["”']`).FindStringSubmatch(r.q.Label + " " + r.q.Hint); m != nil {
				return derived(m[1], true, basis)
			}
			return r.notApplicable(basis)
		}
		return nil, true
	}
	if !referRx.MatchString(r.ask) || heardRx.MatchString(r.label) || rightsRx.MatchString(r.ask) {
		return nil, false
	}
	asksYesNo := has(r.ask, `^(were|was|are|did|have|has|is|wurde\w*|bist|hat|haben|bewirbst|bewerben)\b`)
	if !asksYesNo || has(r.ask, `\b(senior leader|decision|client|vendor|refer (you|me) to (a|your))\b`) {
		return nil, true
	}
	referred, basis := p.wasReferred()
	if referred != no {
		return nil, true
	}
	v, ok := r.yesNo(false, false)
	return derived(v, ok, basis)
}

// wasReferred says no when the job was found without anybody's help; who helped, only the user knows.
func (p *person) wasReferred() (tri, string) {
	said := p.fact("work.heard_from")
	via := channelsOf(words(said))
	switch {
	case slices.Contains(via, "employee"), slices.Contains(via, "friend"), said == "" && p.k.Job.Source == "":
		return unknown, ""
	case len(via) > 0:
		return no, "fact:work.heard_from"
	}
	return no, "job:source"
}

// Education.

// Ranks of degrees.
const (
	degreeSchool = iota + 1
	degreeVocational
	degreeBachelor
	degreeMaster
	degreeDoctor
)

var degreeRxs = []struct {
	rank int
	rx   *regexp.Regexp
}{
	{degreeDoctor, regexp.MustCompile(`\b(ph ?d|doctor\w*|doktor\w*|promotion|dr( rer| ing| phil)?|dphil)\b`)},
	{degreeMaster, regexp.MustCompile(`\b(master\w*|m ?sc|msc|m a|ma|m eng|meng|mba|m ed|magister|diplom(?:informatik\w*|ingenieur\w*)?|dipl( \w+)?|staatsexamen|post ?grad\w*|laurea magistrale)\b`)},
	{degreeBachelor, regexp.MustCompile(`\b(bachelor\w*|b ?sc|bsc|b a|ba|b eng|beng|undergraduate|licenciatura|laurea)\b`)},
	{degreeVocational, regexp.MustCompile(`\b(ausbildung|berufsausbildung|fachinformatik\w*|ihk|apprenticeship|vocational|associate\w*|techniker|meister|higher national|lehre|geselle\w*)\b`)},
	{degreeSchool, regexp.MustCompile(`\b(abitur|\w*hochschulreife|high ?school|secondary|a levels?|gcse|realschul\w*|mittlere reife|hauptschul\w*|fachabitur|matura|schulabschluss)\b`)},
}

func degreeRank(text string) int {
	for _, d := range degreeRxs {
		if d.rx.MatchString(text) {
			return d.rank
		}
	}
	return 0
}

// finished returns the highest completed degree.
func (p *person) finished() (Station, int, bool) {
	var best Station
	rank := 0
	for _, e := range p.k.Education {
		if e.Current {
			continue
		}
		if end, ok := month(e.End); ok && end.After(p.now) {
			continue
		}
		if n := degreeRank(words(e.degree())); n > rank {
			best, rank = e, n
		}
	}
	return best, rank, rank > 0
}

func (s Station) degree() string {
	if s.Degree != "" {
		return s.Degree
	}
	return s.Title
}

var (
	highestRx  = regexp.MustCompile(`\b(most advanced degree|(highest|most recently completed|hoechste\w*|hoogst\w*) .{0,30}(education|degree|qualification|abschluss|bildungsabschluss|opleiding|bildungsgrad)|(current )?level of education|^(what|which) (academic |university |college )?(degree|qualification)s? (do you (have|hold)|have you|did you)|education level|(degree|academic) level|bildungsabschluss|hoechster abschluss|^degree$|^abschluss$|akademischer grad)\b`)
	fieldRx    = regexp.MustCompile(`^(what (is|was) your )?((major )?field of study|(academic |college |university )?major|studiengang|studienfach|fachrichtung|corso di laurea|course of study|degree subject|subject of study|area of study|(academic )?discipline|filiere|domaine d etudes)$|^(what|which subject) did you study( at university)?$|^(in )?(what|which) (subject|field|discipline|area|major)\b.{0,30}\b(degree|stud\w+|graduat\w*)\b|^was hast du studiert$`)
	schoolRx   = regexp.MustCompile(`^((what|which) (is|was) (the name of )?your )?(university|universitaet|hochschule|school|universita|alma mater|(name of )?(your |the )?(university|school|college|institution)( name)?( (you )?(attended|graduated from|went to))?|institution)$|^where did you (study|graduate|get your degree)\b|^wo hast du studiert$|^(an )?welche[rn]? (hochschule|universitaet|uni) (hast du|haben sie) (studiert|besucht)$|\b(which|what) (university|school|college|one)\b.*\b(attend\w*|graduat\w*|earn\w*|degree|study|studied|went)\b`)
	studentRx  = regexp.MustCompile(`\b(enrolled|student|studierst|studieren|immatrikuliert|eingeschrieben|currently studying)\b`)
	gradYearRx = regexp.MustCompile(`\b(graduation|graduated|graduate|degree|abschluss\w*|diplome?|diploma)\b.{0,30}\b(year|date|jahr|annee)\b|\b(year|date|jahr|annee) (of|you|your|did|des|deines)\b.{0,30}\b(graduat\w*|degree|abschluss\w*|diploma)\b|^when did you graduate\b|^(abschlussjahr|jahr des abschlusses)$|\ben quelle annee\b.*\bdiplome\b`)
	graduateRx = regexp.MustCompile(`^(did you|have you|are you a) (graduated?|completed?|finished?) (from |of |with )?.{0,30}\b(university|college|degree|studies)\b|^do you (have|hold) an? (university|college|academic) (degree|education)\b`)
	haveRx     = regexp.MustCompile(`^(do you (have|hold|possess)|have you (completed|obtained)|hast du|haben sie|verfuegst du|besitzt du) .{0,40}\b(degree|abschluss|studium|bachelor|master|phd|promotion)\b`)
)

func education(p *person, r *reading) (*Answer, bool) {
	switch {
	case gradYearRx.MatchString(r.ask) && !has(r.ask, `\b(expected|planned|will|plan|voraussichtlich\w*|experience|since|after|(\d|two|three|four) year)\b`):
		best, _, ok := p.finished()
		end, okEnd := month(best.End)
		if !ok || !okEnd {
			return nil, true
		}
		basis, year := "education:"+best.Name, end.Format("2006")
		if schoolRx.MatchString(r.ask) && r.free() { // "which university, and in which year?"
			return derived(best.Name+", "+year, true, basis)
		}
		switch {
		case r.q.Choice():
			v, ok := r.only(func(_ int, o string) bool { return o == year })
			return derived(v, ok, basis)
		case r.q.Input == "date" || len(strings.TrimSpace(best.End)) > 4 && has(r.ask, `\b(date|month|when)\b`) && !strings.Contains(r.ask, "year"):
			return derived(end.Format("2006-01"), r.free(), basis)
		}
		return derived(year, r.free(), basis)
	case graduateRx.MatchString(r.ask) && r.simplePolar() && !has(r.ask, `\b(bootcamp|law|medic\w*|nursing|in the last|recently|within)\b`):
		best, rank, ok := p.finished()
		if !ok || rank < degreeBachelor {
			return nil, true
		}
		v, okV := r.yesNo(true, false)
		return derived(v, okV, "education:"+best.Name)
	case highestRx.MatchString(r.ask) && !has(r.ask, `\b(grade|gpa|note)\b`):
		best, rank, ok := p.finished()
		if !ok {
			return nil, true
		}
		basis := "education:" + best.Name
		if !r.q.Choice() {
			v := best.degree()
			if best.Field != "" {
				v += ", " + best.Field
			}
			return derived(v, r.free(), basis)
		}
		diploma, mba := has(words(best.degree()), `\bdipl`), has(words(best.degree()+" "+best.Field), `\b(mba|business administration)\b`)
		if diploma {
			if v, ok := r.only(func(_ int, o string) bool { return has(o, `^dipl`) }); ok {
				return derived(v, true, basis)
			}
		}
		v, ok := r.only(func(_ int, o string) bool {
			return degreeRank(o) == rank && (mba || !has(o, `^(an? )?mba\b`)) && !has(o, `\b(student|ongoing|current\w*|pursuing|studying|laufend\w*|some)\b`) && (diploma || !has(o, `^dipl`))
		})
		return derived(v, ok, basis)
	case match(`^(an? )?(bachelor|master)( s)? degree$`).MatchString(r.ask) && r.simplePolar():
		best, rank, ok := p.finished()
		v, okV := r.yesNo(rank >= degreeRank(r.ask), false)
		return derived(v, ok && okV, "education:"+best.Name)
	case fieldRx.MatchString(r.ask), schoolRx.MatchString(r.ask):
		best, _, ok := p.finished()
		if ok && schoolRx.MatchString(r.ask) && r.q.Choice() {
			return p.university(r)
		}
		if !ok || !r.free() || r.q.Input == "date" {
			return nil, true
		}
		if fieldRx.MatchString(r.ask) {
			return derived(best.Field, true, "education:"+best.Name)
		}
		return derived(best.Name, true, "education:"+best.Name)
	case studentRx.MatchString(r.ask) && r.simplePolar() && has(r.ask, `^(are|bist|sind) .{0,40}\b(enrolled|student|studying|immatrikuliert|eingeschrieben)\b`) && !has(r.ask, `\b(or|oder|internship|duration)\b.*\b(looking|internship|semester)\b`):
		if len(p.k.Education) == 0 {
			return nil, true
		}
		now := slices.ContainsFunc(p.k.Education, func(e Station) bool { return e.Current })
		if !now && slices.ContainsFunc(p.k.Education, func(e Station) bool { _, ok := month(e.End); return !ok }) {
			return nil, true
		}
		if has(r.ask, `\bor\b.{0,30}\bgraduat\w*`) && !now { // "studying, or graduated recently"
			best, _, ok := p.finished()
			end, okEnd := month(best.End)
			switch since := p.now.Sub(end).Hours() / 24 / 365; {
			case !ok || !okEnd || since > 1 && since < 3:
				return nil, true
			case since <= 1:
				now = true
			}
		}
		v, ok := r.yesNo(now, false)
		return derived(v, ok, "education")
	case haveRx.MatchString(r.ask):
		best, rank, ok := p.finished()
		want := 0
		if r.simplePolar() {
			want = degreeRank(r.ask)
			if want == 0 && has(r.ask, `\b(university|college|academic|hochschul\w*|universitaets\w*|abgeschlossenes studium|an? (\w+ ){0,2}degree)\b`) {
				want = degreeBachelor
			}
		}
		if ok && want > 0 && p.k.Settled && !has(r.ask, `\b(related|relevant|equivalent|similar|or|oder)\b`) && (rank < want || has(r.ask, `\b(law|medicine|medical|in (?:a )?\w+)\b`) && !p.degreeIn(best, r.ask)) {
			v, okV := r.yesNo(false, false) // their degrees are all in the profile
			return derived(v, okV, "education", settledBasis)
		}
		if !ok || want == 0 || rank < want || has(r.ask, `\b(law|medicine|related|relevant|in (?:a )?\w+)\b`) && !p.degreeIn(best, r.ask) {
			return nil, true
		}
		v, okV := r.yesNo(true, false)
		return derived(v, okV, "education:"+best.Name)
	}
	return nil, false
}

// degreeIn reports whether a question that wants a field names the user's.
func (p *person) degreeIn(s Station, ask string) bool {
	if f := words(s.Field); f != "" && strings.Contains(" "+ask+" ", " "+f+" ") {
		return !has(ask, `\b(law|medicine)\b`)
	}
	return !has(ask, `\b(law|medicine|related|relevant)\b|\bin (a )?(\w+)`) || has(ask, `\bin (the )?process\b`)
}
