package answers

import (
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"
)

// contactLabels are the ways forms ask for name, contact and links, by fact. Only a label that is nothing but the
// question counts: "phone" inside a sentence is no phone field.
var contactLabels = func() map[string]string {
	out := map[string]string{}
	for key, labels := range map[string]string{
		"personal.first_name": "first|first name|firstname|given name|first given name|legal first name|vorname|prenom|fornavn|voornaam|nombre|nome proprio|forename|preferred name|preferred first name|what is your preferred name|rufname|your first name|imie|bevorzugter vorname",
		"personal.last_name":  "last|last name|lastname|surname|family name|legal last name|nachname|familienname|cognome|etternavn|achternaam|apellido|apellidos|sobrenome|last name surname|preferred last name|your last name|nazwisko|efternamn|nom de famille",
		"personal.full_name": "name|full name|your name|your full name|legal name|full legal name|name and surname|first and last name|first last name|vor und nachname|vorname und nachname|vor nachname|vollstaendiger name|volledige naam|nom complet|nombre completo|nome completo|nome e cognome|fullt navn|legal first and last name|legal full name|full legal name first last name|" +
			"what is your name|what is your full name|what is your legal name|what is your full legal name|what is your legal first and last name|preferred first last name|name surname|dein name|ihr name|dein vollstaendiger name|imie i nazwisko|fuldt navn|candidate name|applicant name",
		"personal.email":       "e mail|email|email address|e mail address|e mail adresse|email adresse|your email|e post|e mailadres|emailadres|adresse e mail|correo electronico|indirizzo e mail|endereco de e mail|mail|what is your email address|e mail adress|personal email|adres e mail",
		"personal.phone":       "phone|phone number|telephone|telephone number|telefon|telefonnummer|handynummer|mobilnummer|mobile|mobile number|mobile phone|your mobile|cell phone|telefoonnummer|telefono|numero de telefono|numero di telefono|numero de contacto|numero de telephone|telefone|contact number|your phone number|what is your phone number|what is the best phone number to reach you|telefon mobil|numer telefonu|tlf|mobil|telefon handy",
		"personal.postal_code": "plz|postleitzahl|postcode|post code|postal code|zip|zip code|postal zip code|zip postal code|zip code postal code|what s your postal code|what is your postal code|what is your postcode|what is your zip code|what is the zip code of your primary residence|cap|codigo postal|code postal",
		"personal.linkedin":    "linkedin|linkedin profile|linkedin url|linkedin profile url|linkedin profil|linkedin link|link to your linkedin profile|your linkedin profile|please provide your linkedin profile|please provide your linkedin profile link|please provide a link to your linkedin profile|please add your linkedin profile|your up to date linkedin profile|link to linkedin|linkedin profile or github|your linkedin profile link|linkedin profile link|link zu deinem linkedin profil|dejanos el link a tu perfil de linkedin|public profile|professional profile linkedin github website etc",
		"personal.github":      "github|github url|github profile|github profile url|github link|link to your github profile|your github profile|link to github|link zu deinem github profil|github username url|useful links e g github|link to github gitlab or online portfolio|github or portfolio",
		"personal.website":     "website|personal website|website url|your website|webseite|homepage|portfolio|portfolio url|portfolio link|portfolio website|link to portfolio|link to your portfolio|please include a link to your portfolio|other website|website portfolio|blog",
		"personal.pronouns":    "pronouns|your pronouns|preferred pronouns|pronomen|deine pronomen",
	} {
		for l := range strings.SplitSeq(labels, "|") {
			out[l] = key
		}
	}
	return out
}()

var (
	fillerRx = regexp.MustCompile(`( (required|optional|private|erforderlich|pflichtfeld|mandatory|as (shown|per|in) .*(passport|id|ausweis)))+$|^(please (enter|provide|add|specify|state|give) )`)
	// notOwnRx: sections about somebody or something else.
	notOwnRx   = regexp.MustCompile(`\b(referr\w*|reference\w*|referenz\w*|emergency|notfall\w*|employ\w*|experience|berufserfahrung|education|ausbildung|school|company|recruiter|manager)\b`)
	houseNoRx  = regexp.MustCompile(`^(.*\D)\s+(\d+\s*[a-zA-Z]?(?:\s*[-/]\s*\d+\s*[a-zA-Z]?)?)$`)
	streetOnly = map[string]bool{"strasse": true, "street": true, "straat": true, "street name": true, "via": true}
	houseOnly  = map[string]bool{"hausnummer": true, "hausnr": true, "house number": true, "huisnummer": true, "street number": true, "hnr": true}
	streetFull = map[string]bool{"strasse hausnummer": true, "strasse und hausnummer": true, "strasse hausnr": true, "strasse nr": true, "strasse und nr": true, "street address": true, "address line 1": true,
		"street and number": true, "street and house number": true, "street addres": true, "what is the first line of your address": true, "strasse hausnummer adresse": true}
	addressRx = regexp.MustCompile(`^(address|adresse|anschrift|home address|current address|legal address|full address|your address|physical mailing address|mailing address|postal address|residential address|indirizzo|wohnadresse|postanschrift|adres)$`)
)

func identity(p *person, r *reading) (*Answer, bool) {
	if r.q.Choice() || !r.free() || r.q.Input == "date" {
		return nil, false
	}
	label := fillerRx.ReplaceAllString(fillerRx.ReplaceAllString(r.label, ""), "")
	own := !notOwnRx.MatchString(words(r.q.Section))
	if streetOnly[label] || houseOnly[label] || streetFull[label] {
		return p.street(label)
	}
	if addressRx.MatchString(label) {
		return p.address(r)
	}
	key, ok := contactLabels[r.label]
	for _, l := range []string{label, strings.TrimPrefix(label, "your ")} {
		if !ok {
			key, ok = contactLabels[l]
		}
	}
	switch {
	case strings.HasPrefix(label, "specify your first given name"):
		key, ok = "personal.first_name", true
	case strings.HasPrefix(label, "specify your last name"):
		key, ok = "personal.last_name", true
	}
	if !ok {
		return nil, false
	}
	if !own {
		return nil, true
	}
	if label == "nome" && !p.asksAlso("cognome") { // Portuguese: the whole name; Italian: the first name beside "Cognome"
		key = "personal.full_name"
	}
	if key == "personal.github" && p.fact(key) == "" && strings.Contains(label, "portfolio") {
		key = "personal.website"
	}
	return derived(p.fact(key), true, "fact:"+key)
}

// asksAlso reports whether another open question of the page has the label.
func (p *person) asksAlso(labels ...string) bool {
	for _, q := range p.page {
		w := words(q.Label)
		for _, l := range labels {
			if w == l {
				return true
			}
		}
	}
	return false
}

func (p *person) street(label string) (*Answer, bool) {
	const key = "fact:personal.street"
	full := p.fact("personal.street")
	m := houseNoRx.FindStringSubmatch(full)
	switch {
	case houseOnly[label]:
		if m == nil {
			return nil, true
		}
		return derived(m[2], true, key)
	case streetOnly[label] && m != nil && p.asksAlso("hausnummer", "hausnr", "house number", "huisnummer", "street number"):
		return derived(m[1], true, key)
	}
	return derived(full, true, key)
}

func (p *person) address(r *reading) (*Answer, bool) {
	street, code, city := p.fact("personal.street"), p.fact("personal.postal_code"), p.fact("personal.city")
	if street == "" || code == "" || city == "" || !r.free() {
		return nil, true
	}
	if p.asksAlso("city", "ort", "stadt", "plz", "postleitzahl", "postal code", "zip code", "postcode", "zip") {
		return derived(street, true, "fact:personal.street")
	}
	v := street + ", " + code + " " + city
	if p.home != nil {
		v += ", " + r.say(p.home.en, p.home.de)
	}
	return derived(v, true, "fact:personal.street", "fact:personal.postal_code", "fact:personal.city")
}

var (
	birthRx       = regexp.MustCompile(`\b(date of birth|birth ?date|birthday|geburtsdatum|geburtstag|dob|data di nascita|date de naissance|fecha de nacimiento)\b`)
	adultRx       = regexp.MustCompile(`\b((at least|over|older than|minimum|above|mindestens|ueber|under|below|younger than|unter)( the)?( age of)? (1[68])\b|1[68] (years|or older|oder aelter)|legal(ly)? (working )?age|volljaehrig|1[68] lebensjahr)`)
	olderRx       = regexp.MustCompile(`^are you (?:currently )?(?:(\d{2}) (?:years )?(?:of age |old )?or (?:older|over|above)|(?:at least|over|older than) (?:the age of )?(\d{2})(?: years)?(?: old| of age)?|above (?:the age of )?(\d{2}))$`)
	ageRx         = regexp.MustCompile(`^(your age|age|alter|dein alter|ihr alter|how old are you|wie alt (bist du|sind sie))$`)
	nationalityRx = regexp.MustCompile(`\b(nationalit(y|ies|aet)\w*|citizenships?|staatsangehoerigkeit\w*|staatsbuergerschaft\w*|(main )?passport country|country of (your )?passport|passport .{0,12}(do you )?(hold|held|have)|nazionalita|nacionalidad)\b`)
	pastRx        = regexp.MustCompile(`\b(past|previous|former|all (other|present)|additional|frueher\w*|first)\b`)
	titleOfRx     = regexp.MustCompile(`\b(anrede|salutation|what is your title|^title$|form of address)\b`)
	mrRx          = regexp.MustCompile(`^(mr|herr|mister|m|mr herr|herr mr)$`)
	msRx          = regexp.MustCompile(`^(ms|frau|ms frau|frau ms|mrs ms|ms mrs|miss ms)$`)
)

// birthAndNationality gives personal data only where the form insists on it.
func birthAndNationality(p *person, r *reading) (*Answer, bool) {
	switch {
	case adultRx.MatchString(r.label) && !has(r.label, `\b(experience|people|work(ed|ing)? with)\b`):
		return p.adult(r)
	case olderRx.MatchString(r.ask) && r.simplePolar():
		// 21 and the like; whether somebody is over 40 is none of a form's business.
		m := olderRx.FindStringSubmatch(r.ask)
		n, _ := number(m[1] + m[2] + m[3])
		born, ok := parseDay(p.fact("personal.birth_date"))
		if !ok || n > 25 {
			return nil, true
		}
		v, ok := r.yesNo(ageAt(born, p.now) >= int(n), false)
		return derived(v, ok, "fact:personal.birth_date")
	case ageRx.MatchString(r.label):
		if born, ok := parseDay(p.fact("personal.birth_date")); ok && r.q.Required && r.free() {
			return derived(strconv.Itoa(ageAt(born, p.now)), true, "fact:personal.birth_date")
		}
		return nil, true
	case birthRx.MatchString(r.label) && !has(r.label, `\b(child\w*|partner|spouse|mother|father|kind\w*|son|daughter|contact)\b`):
		born, ok := parseDay(p.fact("personal.birth_date"))
		if !ok || !r.q.Required || !r.free() {
			return nil, true
		}
		return derived(r.date(born), true, "fact:personal.birth_date")
	case nationalityRx.MatchString(r.label):
		return p.nationality(r)
	case titleOfRx.MatchString(r.label):
		s := p.fact("personal.salutation")
		if s == "" || !r.q.Required {
			return nil, true
		}
		rx, text := mrRx, r.say("Mr", "Herr")
		if s == "ms" {
			rx, text = msRx, r.say("Ms", "Frau")
		}
		if !r.q.Choice() {
			return derived(text, r.free() && r.label != "title", "fact:personal.salutation")
		}
		v, ok := r.only(func(_ int, o string) bool { return rx.MatchString(o) })
		return derived(v, ok, "fact:personal.salutation")
	}
	return nil, false
}

func ageAt(born, now time.Time) int {
	n := now.Year() - born.Year()
	if now.Month() < born.Month() || now.Month() == born.Month() && now.Day() < born.Day() {
		n--
	}
	return n
}

// adult answers "at least 18" from the birth date, else from a career that began long enough ago: nobody starts a
// job or a degree before 14.
func (p *person) adult(r *reading) (*Answer, bool) {
	if !r.polar() && !r.box() && len(r.opts) != 1 || followUpRx.MatchString(r.label) {
		return nil, true
	}
	under := has(r.label, `\b(under|below|younger than|unter)( the)?( age of)? 1[68]\b`)
	if born, ok := parseDay(p.fact("personal.birth_date")); ok {
		v, ok := r.yesNo(ageAt(born, p.now) >= 18 != under, false)
		return derived(v, ok, "fact:personal.birth_date")
	}
	for _, s := range p.work {
		if s.dated && s.from.AddDate(5, 0, 0).Before(p.now) {
			v, ok := r.yesNo(!under, false)
			return derived(v, ok, "work")
		}
	}
	return nil, true
}

func (p *person) nationality(r *reading) (*Answer, bool) {
	raw := p.fact("personal.nationality")
	if raw == "" || !r.q.Required || pastRx.MatchString(r.label) || r.asks > 0 && !has(r.ask, `\b(what|which|main|welche\w*)\b`) {
		return nil, true
	}
	const key = "fact:personal.nationality"
	c := countryByName(raw, true)
	if !r.q.Choice() {
		if !r.free() {
			return nil, true
		}
		if c != nil && strings.Contains(r.label, "country") {
			return derived(r.say(c.en, c.de), true, key)
		}
		if c != nil && r.de && len(c.people) > 0 && words(raw) == c.people[0] {
			raw = c.de
			if len(c.people) > 1 { // "Deutsch"
				raw = strings.ToUpper(c.people[1][:1]) + c.people[1][1:]
			}
		}
		return derived(raw, true, key)
	}
	if c == nil {
		return nil, true
	}
	named := 0
	for _, o := range r.q.Options {
		if countryByName(o, true) != nil {
			named++
		}
	}
	if named < 2 {
		v, ok := r.nationOption(c)
		return derived(v, ok, key)
	}
	v, ok := r.only(func(i int, _ string) bool {
		o := countryByName(r.q.Options[i], true)
		return o != nil && o.code == c.code
	})
	if !ok {
		v, ok = r.only(func(_ int, o string) bool { return restRx.MatchString(o) })
	}
	return derived(v, ok, key)
}

// nationOption picks from options such as "EU passport", "British" and "Non-British": the user's own country first, then
// a region it is in, then the one that leaves another country out.
func (r *reading) nationOption(own *country) (string, bool) {
	fits := make([]int, len(r.opts)) // 3 the country, 2 a region, 1 "not another country"
	for i, o := range r.opts {
		left := has(o, `^(non|not|other than|outside)\b`)
		as := areasIn(r.q.Options[i])
		for w := range strings.FieldsSeq(o) {
			if c := countryByName(w, true); c != nil {
				as = append(as, area{code: c.code})
			}
		}
		for _, a := range as {
			switch inside := a.holds(own); {
			case inside && !left && a.code != "":
				fits[i] = 3
			case inside && !left:
				fits[i] = max(fits[i], 2)
			case !inside && left:
				fits[i] = max(fits[i], 1)
			}
		}
		if has(o, `\b(dual|and other|second)\b`) {
			fits[i] = 0
		}
	}
	for want := 3; want > 0; want-- {
		if v, ok := r.only(func(i int, _ string) bool { return fits[i] == want }); ok {
			return v, true
		}
		if slices.Contains(fits, want) {
			return "", false
		}
	}
	return "", false
}

// placedLicenseRx finds a license of one country or state ("a valid CA driver's license"): the profile says nothing about it.
var placedLicenseRx = regexp.MustCompile(`(?:^|[^A-Za-z])(US|USA|U\.S\.?|UK|U\.K\.?|[A-CF-Z][A-Z]|D[A-DF-Z]|E[A-TV-Z]|American|British|Canadian|Australian|Indian|Texas|California|Florida|New York|Illinois|Washington)(?:'s)?\s+(?:[Ss]tate\s+)?(?:issued\s+)?(?i:driv)`)

func licenseAndRemote(p *person, r *reading) (*Answer, bool) {
	switch {
	case has(r.label, `\b(fuehrerschein|driving licen[cs]e|driver s? ?licen[cs]e|drivers licen[cs]e)\b`):
		have := words(p.fact("work.drivers_license"))
		if have == "" || placedLicenseRx.MatchString(r.q.Label) || has(r.label, `\b(truck|lorry|bus|forklift|lkw|years|since|longer|laenger|seit|jahre|revoked|lost|points)\b`) {
			return nil, true
		}
		v, ok := r.yesNo(!has(have, `^(no|none|nein|kein\w*)\b`), false)
		return derived(v, ok && (r.polar() || r.box()), "fact:work.drivers_license")
	case (remoteRx.MatchString(r.ask) || remoteRx.MatchString(r.label) && noOfficeRx.MatchString(r.label)) && has(r.ask, `\b(comfortable|willing|open|able|ok|okay|happy|bereit)\b`) &&
		!has(r.ask, `\b(experience|environment that|internet|time ?zone|hours|days?|tage?)\b`) && !officeRx.MatchString(noOfficeRx.ReplaceAllString(strings.ReplaceAll(r.label, "home office", ""), "")):
		if p.fact("preferences.remote") != "true" || !r.simplePolar() {
			return nil, true
		}
		v, ok := r.yesNo(true, false)
		return derived(v, ok, "fact:preferences.remote")
	}
	return nil, false
}
