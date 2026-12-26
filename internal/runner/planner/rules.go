package planner

import (
	"regexp"
	"slices"
	"strings"

	"github.com/1xxn/getafjob/internal/runner/browser"
	"github.com/1xxn/getafjob/internal/runner/executor"
)

// rule maps a question to a profile key. The pattern describes the whole question, not a word in it: a form that asks
// something else about the same subject stays open. The first matching rule wins.
type rule struct {
	key  string
	kind string // "" a fact, "typed" one that is no choice, "optin" yes or no, "file" a document, "text" a text block
	rx   *regexp.Regexp
	not  *regexp.Regexp // makes it another question; checked on the whole label
	max  int            // longest question in words; 0: 12
	any  bool           // the pattern may stand anywhere in the label, also in brackets
	// value writes the fact the way the field asks for it; nil: as it is in the profile.
	value func(p *Planner, f browser.Field, q question, pg page) (executor.Value, bool)
}

func r(key, kind, pattern string) rule {
	return rule{key: key, kind: kind, rx: regexp.MustCompile(pattern)}
}

func (r rule) except(pattern string) rule { r.not = regexp.MustCompile(pattern); return r }
func (r rule) upTo(words int) rule        { r.max = words; return r }
func (r rule) anywhere() rule             { r.any = true; return r }
func (r rule) with(v func(p *Planner, f browser.Field, q question, pg page) (executor.Value, bool)) rule {
	r.value = v
	return r
}

// Parts of questions: "please enter your", "what is your", "wie ist deine".
const (
	// letterWords is the cover letter in other languages.
	letterWords = `lettre de motivation|carta de (presentacion|motivacion|apresentacao|motivacao)|lettera (di presentazione|motivazionale|di motivazione)|(motivatie|sollicitatie)brief|personligt brev|motiveret ans(o|ø)gning|s(o|ø)knadsbrev|list motywacyjny|scrisoare de (intentie|motivatie)` //nolint:misspell // Spanish word
	ask         = `^((please|kindly|bitte|can you|could you|would you) )*((enter|provide|state|share|confirm|specify|indicate|include|add|give us|tell us|let us know|mention|nenne\w*|teile?|gib|geben sie|angabe|verlinke) )?(us |uns |with us |me )*` +
		`((what (is|s|are|would be|was)|whats|wie (ist|lautet|hoch (ist|sind|waere)|lang(e)? ist)|was (ist|sind|waere)|welche\w*|who is|which is) )?((your|the|my|dein\w*|ihre?\w*|eure\w*|die|der|das|a|an) )*`
	current = `((current|currently|most recent|latest|present|last|or|and|previous|aktuell\w*|derzeitig\w*|momentan\w*|letzte\w*|oder) )*`
)

var rules = []rule{
	// documents
	r("cover_letter", "file", `cover ?letter|anschreiben|motivation\w*|bewerbungsschreiben|`+letterWords),
	r("certificates", "file", `certificat|zeugnis|zertifikat|transcript|diplom|urkunde|abschluss|(reference|employment) letter|employment reference|empfehlungsschreiben`),
	r("cv", "file", `resume|\bcv\b|lebenslauf|curriculum|vitae|bewerbungsdossier|bewerbungsmappe|vollstaendige bewerbungsunterlagen|complete application`),
	r("other", "file", `^(other|others|andere|anderes|sonstige\w*|weitere\w*|additional|further|zusaetzliche\w*|attachments?|anhaenge?|anlagen?|documents?|dokumente?|unterlagen|bewerbungsunterlagen)\b`),

	r("preferences.talent_pool", "optin", `talent ?pool|future (\w+ )?(openings|opportunities|positions)|zukuenftige (stellen|positionen|vakanzen)`).upTo(80).anywhere().except(`e ?mail me|newsletter|job ?alert|receive updates|\b(texts|sms|text messages?|whatsapp)\b`),
	r("preferences.diversity", "diversity", `\b(gender|geschlecht|ethnic\w*|race|veteran|veteranstatus|transgender|disabilit\w*|behinderung|schwerbehinderung|hispanic|latino|latina|latinx|sexual orientation)\b`).upTo(80).anywhere().
		except(`race condition|equality|gender pay|accommodat|pronoun`),

	// text blocks
	r("cover_letter", "text", `cover ?letter|anschreiben|bewerbungsschreiben|motivationsschreiben|`+letterWords+`|^(your |deine |ihre )?motivation( letter)?$|^(your |deine |ihre |personal )?(message|nachricht)( (to|an|for) (us|uns))?$|why (do you want|are you interested|would you like)|warum (moechtest|moechten|willst|wollen|bewirbst|bewerben)`).
		upTo(24).except(`gerne weg|not (required|needed)|instead of`),

	// name and contact
	r("personal.full_name", "", ask+`((full|legal|complete|vollstaendiger|voller) )*name( (and|und) (surname|nachname|last name|vorname))?$|first (and )?last name|^((your|full|legal|official|complete) )*(first|given)( name)? (and )?(last|family|surname)( (legal|full))*( names?)?$|vor ?(und )?(zu|nach)name|^(full )?name vorname|vorname (und )?(name|nachname)$|nombre completo|nome completo|nom complet|volledige naam|nome e cognome|fullstaendigt namn|fulde navn|fullt navn|koko nimi`).
		upTo(8).with((*Planner).name),
	r("personal.first_name", "", ask+`((legal|preferred|bevorzugter) )*(first|given|fore) ?(given )?names?( as .*)?$|`+ask+`(preferred name|vornamen?|rufname)$|^(first|nombre|nome|prenom|voornaam|fornavn|foernamn|etunimi|primeiro nome)$|^add your preferred name`).upTo(14),
	r("personal.last_name", "", ask+`((legal|preferred) )*(last|family|sur) ?names?( surname)?( as .*)?$|`+ask+`(nachnamen?|familiennamen?)$|^(last|apellidos?|cognome|sobrenome|nom de famille|achternaam|etternavn|efternamn|efternavn|sukunimi)$`).upTo(8),
	r("personal.email", "typed", `\be ?mail\w*\b|^e post\w*$|correo electronico|saehkoeposti`).upTo(9).except(`\b(newsletter|job alerts?|share (this|my|with|by)|send)\b`),
	r("personal.phone", "typed", `\b(phone|telephone|cellphone|telefon\w*|telefoon\w*|telefone|handy\w*|mobil(e|nummer|telefon|funknummer)?|whatsapp|puhelin|celular|telemovel|contact number|numero de contacto)\b`).upTo(10).
		except(`\b(interview|screen\w*|apps?|develop\w*|platforms?|experience|ios|android|type|extension|(phone|mobile|telephone) country code|landesvorwahl|time|preferred (method|channel)|test\w*|erfahrung)\b`),
	r("personal.linkedin", "typed", `linkedin`).upTo(40).anywhere().except(`\b(hear|heard|find|found|aufmerksam|erfahren|gefunden|review|how|bewerben|apply with)\b`),
	r("personal.github", "typed", `\bgit ?(hub|lab)\b`).upTo(40).anywhere().except(`\b(how|often|copilot|actions|experience|proud|sentences?|contributions?|review|hear|heard|find|found|describe|tools?|worked|consulted|employ\w*)\b`),
	r("personal.website", "typed", `\b(website|portfolio\w*|homepage|webseite|webpage|personal (web)?site|blog)\b`).upTo(20).anywhere().
		except(`\b(how|hear|heard|find|found|aufmerksam|tool|tools|built|build|describe|relevant links|password$|review|company website|unsere\w*|featuring|showreel|showing|demonstrat\w*)\b`),
	r("personal.pronouns", "", `\b(pronouns?|pronomen)\b`).upTo(60).anywhere().except(`not listed`),
	r("personal.postal_code", "", ask+`((zip|zipcode|postal|post|postcode|postleitzahl|plz|code|codice postale|cep|cap|or) ?)+((city|ort)|of (your |primary |current )*residence)?$`).upTo(10).except(`00000`),
	r("personal.street", "", ask+`((full|home|heimat|current|street|private|postal|mailing|residential|vollstaendige\w*|aktuelle\w*) )*(address|street|adress|adresse|anschrift|wohnadresse|strasse|street name|house number|hausnummer|hausnr|house no|address line 1|address 1|indirizzo|direccion|adres|addres)( (line 1|1|name|and (house )?number|und hausnummer|hausnummer|und nummer|und hausnr|nr|hausnr))?$|^what is the first line of your address$`).
		upTo(9).with((*Planner).street),

	// where the applicant lives
	r("personal.city", "", ask+`((current|present|home|exact|actual|aktueller?|derzeitiger?) )*(location|city|town|residence|place of residence|city of residence|whereabouts|town city|city town|ort|stadt|wohnort|wohnsitz|ciudad|cidade|citta|ville|woonplaats|plaats|city (and|or|state|town)?( ?(state|country|town|region|province))*( of residence)?|location city)( (right )?now| today| currently)?$|`+
		`^(where|in which city|which city|what city|from where|in what city) (are|do|will|would) you (currently |now |presently |usually |primarily |normally |be )*(based|located|live|living|reside|residing|situated|work|working)( in| from| out of)*( right now| today| now| currently| at the moment)?( where will you work from)?$|`+
		`^(wo|von wo( aus)?|in welcher stadt|in welchem ort) (wohnst|lebst|wohnen|leben|arbeitest) (du|sie)( aktuell| derzeit| momentan| im moment| zurzeit| gerade)?$|^(what|which|in which|in what) city( state)?( region)?( or| and)* country\b.*\b(based|located|live|living|reside|working|work)\b.*|^(qual cidade voce esta localizado|var bor du|waar woon je|ou habitez vous|dove vivi)$`).
		upTo(16).except(`relocat|umzu`).with((*Planner).location),
	r("personal.country", "", ask+`((current|present|home) )*(country|land|wohnsitzland|wohnland|pais|pays|paese)( name| region)?( (place )?of (current |your )?residence)?$|\b(country|land)\b.* (live|living|based|located|reside|resides|residing|residence|wohnst|wohnen|lebst|leben|ansaessig|be working|plan to work)\b|`+
		`^(in )?(what|which) region of the world\b.*\b(based|located|joining|live|work\w*)`).
		upTo(16).except(`citizen|birth|geburt|national|permit|authori[sz]|legal|right to work|visa|sponsor|clearance|salary|gehalt|relocat|umzu|export|time ?zone|zeitzone|tax|bank|did you|have you|\bare you (currently )?(based|located|living|residing) in (one|any)`).
		with((*Planner).country),

	// work
	r("work.current_title", "", ask+`(current|currently|most recent|latest|present|last|aktuell\w*|derzeitig\w*|momentan\w*|letzte\w*) `+current+`(job|job title|title|role|position|occupation|position title|berufsbezeichnung|stelle|jobtitel|rolle|taetigkeit|berufliche position)( title)?$`).with((*Planner).currentTitle),
	r("work.current_employer", "", ask+`(name of (your |the )?)?(current|currently|most recent|latest|present|last|aktuell\w*|derzeitig\w*|momentan\w*|letzte\w*) `+current+`(company|employer|organi[sz]ation|workplace|arbeitgeber\w*|firma|unternehmen)( name)?$|^where (do you currently work|have you most recently worked)$`).with((*Planner).currentEmployer),
	r("work.years_relevant", "", `^`+yearsOf+`(relevant\w*) ((work|working|professional|industry|berufliche?|job) ){0,2}(experience|erfahrung|berufserfahrung|arbeitserfahrung)`+yearsEnd).upTo(14).with((*Planner).years),
	r("work.years_total", "", `^`+yearsOf+`((professional|work|working|total|overall|full time|berufliche|gesamte) ){0,3}(experience|erfahrung|berufserfahrung|arbeitserfahrung)`+yearsEnd).upTo(14).with((*Planner).years),
	r("work.notice_period", "", `\b(notice period|period of notice|kuendigungsfrist|preavviso|opzegtermijn|aviso previo)\b|^how much (notice|time) (do|would|will|must|should|does) (you|your (current )?employer)\b.*\b(start|give|need)\b`).upTo(22).except(`salary|gehalt|relocation|compensation`).with((*Planner).notice),
	r("work.earliest_start", "", ask+`((ideal|earliest|preferred|desired|possible|available|expected|target|next|fruehest\w*|fruehst\w*|moeglich\w*|gewuenscht\w*) )*(start|starting|joining|entry|availability|start date|starting date|date available|start(datum|termin)|einstiegsdatum|eintritt\w*|arbeitsbeginn|beginn|verfuegbarkeit)( date| datum| termin)?( for this role)?$|`+
		`^(when|from when|how soon|wann|ab wann|bis wann|zu wann|on what date|what date)\b.*\b(start\w*|join|begin|available|availability|ready|anfangen|beginnen|antreten|einsteigen|eintrittstermin|eintrittsdatum|arbeitsbeginn|startdatum|verfuegbar)\b|`+
		`\b(earliest|fruehest\w*|fruehst\w*)\b.*\b(start\w*|join|begin|available|eintritt\w*|beginn\w*|anfangen)\b|^(available (from|to start)|verfuegbar ab|(your |what is your |whats your )?availability( (or|and|to) .{0,30})?|kann starten ab|periodo di disponibilita|disponibilita a partire dal|a partire da quale data saresti disponibile)$`).
		upTo(18).except(`\b(internship program|high availability|interview|on call|shifts?|weekends?|hours|course|lessons?|training|salary|gehalt|degree|studium|graduat\w*|did you|hast du begonnen|length of|duration)\b`).with((*Planner).start),
	r("work.salary_expectation", "", salaryWords).upTo(34).except(`you would (offer|pay)|comfortable|listed|within|aligned?|meet|negotiab|verhandelbar|on the table|current salary and|proof|history|additional (context|details|information)`).with((*Planner).salary),
	r("work.drivers_license", "", `\bdriv\w* licen[cs]e|fuehrerschein`).upTo(14).except(`\b(transport\w*|car|vehicle|auto|pkw|insurance|truck|lorry|bus|forklift|lkw|years|since|longer|laenger|seit|jahre|revoked|lost|points)\b`).with((*Planner).license),
	r("work.heard_from", "", `^(how|where|from where)\b.*\b((hear|heard|read|find out|found out) (about|of)|(learn|learned) (about|of) (us|our|this|the)\b|(find|found|discover|come across) (us|our|this|the|about)\b|learned about [a-z0-9]+$)|`+
		`^(wie|wo|woher|wodurch|ueber welche\w*|bzw)\b.*\b(aufmerksam|erfahren|gehoert|kennst)\b|^(wie|wo)\b.*\b(uns|stelle\w*|anzeige|job) .*\bgefunden\b|^(source|application source|quelle)$`).
		upTo(22).except(`\b(ai|tools?|feature|bug|error|solution)\b`),

	// personal details some forms ask for; empty until the user gives them
	r("personal.salutation", "", ask+`(salutation|anrede|allgemeine anrede|title|titel|form of address)$`).with((*Planner).salutation),
	r("personal.birth_date", "", ask+`(date of birth|birth ?date|birthday|dob|geburtsdatum|geburtstag|data di nascita|date de naissance|geboortedatum|fodelsedatum|fecha de nacimiento)$`).with((*Planner).birthDate),
	r("personal.nationality", "", ask+`((current|primary|main) )*(nationality|nationalities|citizenship|citizenships|country of citizenship|staatsangehoerigkeit\w*|staatsbuergerschaft|nationalitaet)( as .*)?$`).with((*Planner).nationality),
}

// Total years are asked with nothing behind them: "years of experience", never "years of experience with Go".
const (
	yearsOf  = `((please|bitte|your|deine|ihre|total|overall|relevant|number of|anzahl( der)?|how many|wie viele?) )*((years?|yrs|jahre) )?((of|an) )?`
	yearsEnd = `( (do you (currently |already )?have|hast du|haben sie|bringst du( bereits)? mit|bringen sie mit))?( (in )?(years|jahren|total|insgesamt|gesamt|in total|overall))?$`
	// salaryWords are questions about the wanted pay.
	salaryWords = `\b(salary|salaries|compensation|comp|pay|remuneration|ctc|gehalt\w*|jahresgehalt\w*|verguetung\w*|lohn\w*|salaer\w*|salario\w*|salaris\w*)\b.*\b(expect\w*|desired|target\w*|requirements?|range|aspirations?|looking for|seeking|vorstellung\w*|wunsch\w*|erwartung\w*|gewuenscht\w*|indicatie|bruto)\b|` +
		`\b(expect\w*|desired|target\w*|aspired|preferred|ideal|gewuenscht\w*)\b.*\b(salary|compensation|comp|pay|remuneration|ctc|gehalt\w*|verguetung|jahresbrutto\w*|jahresgehalt\w*)\b|` +
		`\w*(gehalts?|lohn|salaer|verguetungs|entgelt)(vorstellung|wunsch|erwartung|anspruch)\w*|gehaltvorstellung\w*|jahresgehaltswunsch|bruttojahresgehalt\w*|gewuenschtes jahresbrutto\w*|(moechtest|moechten|willst) (du|sie) verdienen|` +
		`^((annual|yearly|gross|base|expected|your) )*(salary|gehalt|compensation|jahresgehalt)$|pretensao salarial|expectativa de salario|salarisindicatie|\bselect the currency\b.*\bsalary\b|\bsalary\b.*\bselect the currency\b`
)

// page is what the other fields of the form say about a field.
type page struct {
	firstName, lastName       bool // asked for in fields of their own
	postalCode, city, houseNo bool
}

func readPage(fs []browser.Field) page {
	var pg page
	for _, f := range fs {
		n := executor.Normalize(cleanLabel(f.Label))
		switch {
		case n == "" || strings.HasPrefix(n, "preferred") || len(strings.Fields(n)) > 6:
		case firstNameRx.MatchString(n):
			pg.firstName = true
		case lastNameRx.MatchString(n):
			pg.lastName = true
		case strings.HasPrefix(n, "hausn") || strings.HasPrefix(n, "house n"):
			pg.houseNo = true
		case regexpPostal.MatchString(n):
			pg.postalCode = true
		case n == "city" || n == "ort" || n == "stadt" || n == "wohnort" || n == "town":
			pg.city = true
		}
	}
	return pg
}

var (
	firstNameRx  = regexp.MustCompile(`\b(first ?name|vorname|given name|nombre|prenom|voornaam|fornavn|foernamn|etunimi)\b|^first$|^nome$`)
	lastNameRx   = regexp.MustCompile(`\b(last ?name|nachname|family name|familienname|surname|apellidos?|cognome|sobrenome|achternaam|etternavn|efternamn|efternavn|sukunimi)\b|^last$`)
	regexpPostal = regexp.MustCompile(`^(zip|postal|post ?code|postleitzahl|plz)\b`)
	// nameHints read the field name when the label is short or missing ("First" with the name first_name).
	nameHints = []struct {
		key string
		rx  *regexp.Regexp
	}{
		{"personal.first_name", regexp.MustCompile(`\b(first ?name|given ?name|vorname|fname)\b`)},
		{"personal.last_name", regexp.MustCompile(`\b(last ?name|family ?name|surname|nachname|lname)\b`)},
		{"personal.full_name", regexp.MustCompile(`\b(full ?name|candidate name)\b|^name$`)},
		{"personal.email", regexp.MustCompile(`\be ?mail\b`)},
		{"personal.phone", regexp.MustCompile(`\b(phone|telephone|mobile)\b`)},
		{"personal.linkedin", regexp.MustCompile(`\blinkedin\b`)},
		{"personal.github", regexp.MustCompile(`\bgithub\b`)},
	}
	autocomplete = map[string]string{"given-name": "personal.first_name", "family-name": "personal.last_name", "name": "personal.full_name",
		"email": "personal.email", "tel": "personal.phone", "tel-national": "personal.phone", "street-address": "personal.street",
		"address-line1": "personal.street", "postal-code": "personal.postal_code", "address-level2": "personal.city",
		"country": "personal.country", "country-name": "personal.country", "organization": "work.current_employer",
		"organization-title": "work.current_title", "bday": "personal.birth_date"}
)

// byAttributes finds the fact behind a field whose label says too little.
func byAttributes(f browser.Field, q question) string {
	if q.words > 3 || someoneRx.MatchString(q.core) || f.Kind != "text" && f.Kind != "combobox" && f.Kind != "date" {
		return ""
	}
	name := executor.Normalize(strings.NewReplacer("_", " ", "-", " ", "[", " ", "]", " ", ".", " ").Replace(f.Name + " " + f.HTMLID))
	if someoneRx.MatchString(name) {
		return ""
	}
	fields := strings.Fields(strings.ToLower(f.Autocomplete))
	if len(fields) > 0 {
		if key, ok := autocomplete[fields[len(fields)-1]]; ok {
			return key
		}
	}
	for _, h := range nameHints {
		if h.rx.MatchString(name) {
			return h.key
		}
	}
	return ""
}

// ruleFor returns the rule that answers the question of a field.
func ruleFor(f browser.Field, q question) (rule, bool) {
	fact := !q.followUp() && (!q.essay() || linkRx.MatchString(q.label))
	for _, r := range rules {
		limit := r.max
		if limit == 0 {
			limit = 12
		}
		text := q.core
		if r.any || r.kind == "file" {
			text = q.label
		}
		if !fits(r.kind, f.Kind) || r.kind != "file" && q.words > limit || !r.rx.MatchString(text) || r.not != nil && r.not.MatchString(q.label) {
			continue
		}
		if r.kind == "" || r.kind == "typed" {
			personal := strings.HasPrefix(r.key, "personal.")
			if !fact && r.key != "work.heard_from" && r.key != "personal.pronouns" || personal && (someoneRx.MatchString(q.core) || otherSectionRx.MatchString(f.Section)) {
				continue
			}
		}
		return r, true
	}
	if key := byAttributes(f, q); key != "" && !otherSectionRx.MatchString(f.Section) {
		if i := slices.IndexFunc(rules, func(r rule) bool { return r.key == key }); i >= 0 {
			return rules[i], true
		}
	}
	return rule{}, false
}

// linkRx: "share a link" asks for an address, not for a text.
var linkRx = regexp.MustCompile(`\b(share|provide|send|give us|tell us) (us |with us )?(a |the |your )*(link|url|profile|profil)\b`)

// otherSectionRx names parts of a form about somebody else.
var otherSectionRx = regexp.MustCompile(`(?i)\b(references?|referrals?|referred|emergency|notfallkontakt|referenzen|empfehlung)\b`)

// fits keeps file rules to file fields, text rules to long text fields and facts off checkboxes.
func fits(ruleKind, fieldKind string) bool {
	switch ruleKind {
	case "file":
		return fieldKind == "file"
	case "text":
		return fieldKind == "textarea" || fieldKind == "richtext"
	case "optin":
		return fieldKind != "file"
	case "typed":
		return fieldKind == "text" || fieldKind == "textarea" || fieldKind == "richtext"
	case "diversity":
		return fieldKind == "select" || fieldKind == "radio" || fieldKind == "combobox" || fieldKind == "checkbox_group"
	default:
		return fieldKind != "file" && fieldKind != "checkbox" && fieldKind != "aria_checkbox" && fieldKind != "aria_radio"
	}
}
