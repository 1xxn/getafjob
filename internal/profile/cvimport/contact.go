package cvimport

import (
	"cmp"
	"regexp"
	"slices"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/1xxn/getafjob/internal/platform/places"
	"github.com/1xxn/getafjob/internal/platform/vocab"
	"github.com/1xxn/getafjob/internal/profile"
)

var (
	emailRx = regexp.MustCompile(`[\p{L}0-9._%+-]+@[\p{L}0-9.-]+\.\p{L}{2,}`)
	phoneRx = regexp.MustCompile(`(?:\(?\+\d{1,3}\)?[\s./-]?)?(?:\(\d{1,5}\)[\s./-]?)?\d[\d\s./-]{5,18}\d`)
	// The host must start the line or follow a separator, so evil-linkedin.com or xgithub.com never count.
	linkedinRx = regexp.MustCompile(`(?i)(?:^|[\s(<|,;:])((?:https?://)?(?:www\.|[a-z]{2}\.)?linkedin\.com/in/[\p{L}0-9_%-]+/?)`)
	githubRx   = regexp.MustCompile(`(?i)(?:^|[\s(<|,;:])((?:https?://)?(?:www\.)?github\.com/[A-Za-z0-9-]{1,39}/?)`)
	webRx      = regexp.MustCompile(`(?i)(?:^|[\s(<|,;:])((?:https?://|www\.)[\p{L}0-9.-]+\.\p{L}{2,}(?:/[^\s|,;)]*)?)`)
	bareWebRx  = regexp.MustCompile(`(?i)^(?:web(?:site|seite)?|homepage|portfolio|blog|url|internet)?\s*:?\s*([\p{L}0-9][\p{L}0-9-]*(?:\.[\p{L}0-9-]+)*\.(?:de|com|org|net|io|dev|at|ch|eu|me|info|tech|co|uk|nl|fr|it|es|pt|pl|se|no|dk|fi|be|ie|app|ai|cloud|page|name|xyz|online|digital|design|studio|codes|software|works|blog)(?:/[^\s|,;)]*)?)$`)
	socialRx   = regexp.MustCompile(`(?i)linkedin\.|xing\.com|facebook\.|instagram\.|twitter\.|//x\.com|youtube\.|mailto:|^tel:|stackoverflow\.com|maps\.|orcid\.org|credly|scholar\.google`)
	dialCodeRx = regexp.MustCompile(`\+\d{1,3}\)?$`)
	areaCodeRx = regexp.MustCompile(`(\b0\d{2,5}\)?|\+\d{2} \d{2,5})\s+/\s+(\d)`)
	openZipRx  = regexp.MustCompile(`\p{L}.*\s\d{1,4}\s?[a-z]?,\s*\d{4,5}$`)
	contactSep = regexp.MustCompile(`\s*[|·•]\s*|\s{2,}|\s+[/\x{2013}]\s+|;\s+`)
)

// contactLike reports whether a line holds contact data.
func contactLike(s string) bool {
	return emailRx.MatchString(s) || linkedinRx.MatchString(s) || phoneOf(s) != "" || zipRx.MatchString(s) || bornRx.MatchString(s)
}

func phoneOf(text string) string {
	for _, m := range phoneRx.FindAllStringIndex(text, 20) {
		s := strings.TrimSpace(text[m[0]:m[1]])
		n := 0
		for _, r := range s {
			if unicode.IsDigit(r) {
				n++
			}
		}
		ds := findDates(s)
		dated := len(ds) > 0 && len(s)-(ds[len(ds)-1].to-ds[0].from) < 5
		before := strings.ToLower(text[max(0, m[0]-12):m[0]])
		if n >= 7 && n <= 15 && !dated && !strings.Contains(s, "..") && !strings.Contains(before, "orcid") && !strings.HasSuffix(before, "id ") &&
			(n >= 9 || strings.ContainsAny(s[:1], "+(0")) && (m[0] == 0 || !unicode.IsLetter(lastRune(text[:m[0]])) && !strings.ContainsRune("/_-=", lastRune(text[:m[0]]))) {
			return s
		}
	}
	return ""
}

// contact reads name, addresses and personal data from the lines at the top, the sections for them and what is
// behind the links.
func (r *reader) contact(l Layout, bs []block) {
	p := &r.out.Profile.Personal
	all := l.Text()
	if m := emailRx.FindString(all); m != "" {
		p.Email = strings.ToLower(strings.TrimRight(m, "."))
	}
	var pieces []string // of the top and the sections for contact data
	var top []textLine
	for _, b := range bs {
		if b.sec != "" && b.sec != secContact && b.sec != secOther {
			continue
		}
		lines := b.lines
		if b.sec == "" && len(lines) > 30 {
			lines = lines[:30]
		}
		if b.sec != secOther {
			top = append(top, lines...)
		}
		for i, line := range lines {
			if i+1 < len(lines) && len(line.Cells) == 1 && len(lines[i+1].Cells) == 1 && !strings.Contains(line.text, ": ") {
				if w := personalLabels[plainWords(line.text)]; w == "born" || w == "nationality" || w == "phone" { // the value stands below
					pieces = append(pieces, withLabel(line.text, lines[i+1].text))
					continue
				}
			}
			if b.sec == secOther && !contactLike(line.text) {
				continue
			}
			for j, c := range line.Cells {
				s := c.String()
				if n := len(pieces); j == 0 && n > 0 && (dialCodeRx.MatchString(pieces[n-1]) || openZipRx.MatchString(pieces[n-1]) && placeScore(s) >= 1.5) { // wrapped in the number or the address
					s = pieces[n-1] + " " + s
					pieces = pieces[:n-1]
				} else if j == 0 && n > 0 && strings.HasSuffix(pieces[n-1], "-") && webRx.MatchString(pieces[n-1]+"x.de") && lowerStart(s) {
					s = pieces[n-1] + s
					pieces = pieces[:n-1]
				}
				if j == 0 && len(line.Cells) > 1 && (strings.HasSuffix(s, ":") || personalLabels[plainWords(s)] != "") {
					continue
				}
				if j == 1 && !strings.HasSuffix(line.Cells[0].String(), ":") || j == 1 && personalLabels[plainWords(line.Cells[0].String())] != "" {
					s = withLabel(line.Cells[0].String(), s)
				}
				if m := nationalityRx.FindStringIndex(s); m != nil && m[0] == 0 && !strings.ContainsRune(s, '|') {
					pieces = append(pieces, s)
					continue
				}
				for _, part := range contactSep.Split(areaCodeRx.ReplaceAllString(s, "$1\x00/\x00$2"), -1) {
					if part = strings.TrimSpace(strings.Replace(part, "\x00/\x00", " / ", 1)); part != "" {
						pieces = append(pieces, part)
					}
				}
			}
		}
	}
	for _, s := range pieces {
		if p.Phone == "" {
			p.Phone = phoneOf(s)
		}
		r.personal(s)
	}
	if p.Phone == "" {
		p.Phone = phoneOf(all)
	}
	r.links(all, l.Links, pieces)
	r.address(pieces)
	r.name(l, top, bs)
}

// withLabel puts a label before its value when it says something about the person.
func withLabel(label, value string) string {
	if personalLabels[plainWords(label)] != "" {
		return strings.TrimSuffix(label, ":") + ": " + value
	}
	return value
}

var personalLabels = index(map[string]string{
	"name":        `name|vor und zuname|vor und nachname|name vorname|full name|vollständiger name|vorname nachname`,
	"born":        `geburtsdatum|geboren|geboren am|geb|geb am|geburtstag|date of birth|birth date|birthday|dob|born|geburtsdatum und ort|geburtsdatum ort|geburtsdatum geburtsort`,
	"nationality": `staatsangehörigkeit|staatsangehörigkeiten|staatsbürgerschaft|nationalität|nationality|nationalities|citizenship`,
	"address":     `adresse|anschrift|address|wohnort|wohnhaft|ort|location|wohnhaft in|based in|standort`,
	"phone":       `telefon|tel|mobil|mobile|handy|phone|telephone|phone number|telefonnummer|mobilnummer|cell`,
	"email":       `e mail|email|mail|email address|e mail adresse|e mail address`,
	"web":         `website|webseite|web|homepage|portfolio|github|linkedin|blog`,
})

var (
	bornRx        = regexp.MustCompile(`(?i)\b(?:geburtsdatum|geburtstag|geboren(?:\s+am)?|geb\.?(?:\s+am\b)?|date of birth|birth date|birthday|dob|born(?:\s+on)?)\s*(?:/\s*-?ort)?\s*:?\s*(?:am\s+)?(.{6,40})`)
	birthDayRx    = regexp.MustCompile(`(?i)^(\d{1,2})\s?[./-]\s?(\d{1,2})\s?[./-]\s?(\d{4})|^(\d{1,2})\.?\s+(` + months + `)\.?\s+(\d{4})|^(` + months + `)\.?\s+(\d{1,2}),?\s+(\d{4})|^(\d{4})-(\d{2})-(\d{2})`)
	nationalityRx = regexp.MustCompile(`(?i)\b(?:staatsangehörigkeit(?:en)?|staatsbürgerschaft|nationalität|nationalit(?:y|ies)|citizenship)\b(?:\(en\))?\s*:?\s*([\p{L}][\p{L} ,/-]{2,60})`)
)

// personal reads birth date and nationality.
func (r *reader) personal(s string) {
	p := &r.out.Profile.Personal
	if m := bornRx.FindStringSubmatch(s); m != nil && p.BirthDate == "" {
		p.BirthDate = birthDate(strings.TrimSpace(m[1]))
	}
	if m := nationalityRx.FindStringSubmatch(s); m != nil && p.Nationality == "" {
		p.Nationality = strings.TrimSpace(strings.Trim(m[1], " ,/"))
	}
}

// birthDate reads a full date as YYYY-MM-DD, "" when it is none.
func birthDate(s string) string {
	m := birthDayRx.FindStringSubmatch(s)
	if m == nil {
		return ""
	}
	pad := func(v string) string {
		if len(v) == 1 {
			return "0" + v
		}
		return v
	}
	month := func(v string) string {
		return pad(strings.TrimLeft(strings.TrimPrefix(normDate("1 "+v+" 2000"), "2000-"), " "))
	}
	var out string
	switch {
	case m[1] != "":
		day, mon := pad(m[1]), pad(m[2])
		if mon > "12" {
			day, mon = mon, day
		}
		out = m[3] + "-" + mon + "-" + day
	case m[4] != "":
		out = m[6] + "-" + month(m[5]) + "-" + pad(m[4])
	case m[7] != "":
		out = m[9] + "-" + month(m[7]) + "-" + pad(m[8])
	default:
		out = m[10] + "-" + m[11] + "-" + m[12]
	}
	if d, err := time.Parse(time.DateOnly, out); err != nil || d.Year() < 1930 || d.After(time.Now()) {
		return ""
	}
	return out
}

func (r *reader) links(text string, behind, pieces []string) {
	p := &r.out.Profile.Personal
	hosts := map[string]bool{}
	take := func(s string) {
		s = strings.TrimRight(s, ".,;)")
		padded := " " + s
		switch {
		case linkedinRx.MatchString(padded):
			if p.LinkedIn == "" {
				p.LinkedIn = profile.WebURL(linkedinRx.FindStringSubmatch(padded)[1])
			}
		case githubRx.MatchString(padded):
			if p.GitHub == "" {
				p.GitHub = profile.WebURL(githubRx.FindStringSubmatch(padded)[1])
			}
		case p.Website == "" && !socialRx.MatchString(s) && !hosts["done"]:
			p.Website = profile.WebURL(s)
		}
	}
	for _, m := range linkedinRx.FindAllStringSubmatch(text, 3) {
		take(m[1])
	}
	for _, m := range githubRx.FindAllStringSubmatch(text, 3) {
		take(m[1])
	}
	for _, s := range pieces {
		if m := webRx.FindStringSubmatch(s); m != nil {
			take(m[1])
		} else if m := bareWebRx.FindStringSubmatch(s); m != nil && !strings.Contains(s, "@") && !isTech(s) {
			take(m[1])
		}
	}
	for _, u := range behind {
		if low := strings.ToLower(u); strings.HasPrefix(low, "http://") || strings.HasPrefix(low, "https://") {
			take(u)
		}
	}
}

// Postal codes: five digits or four (Germany, Austria, Switzerland and most of Europe), with a country letter, the
// Swedish 118 26, British and US ones.
var (
	zipRx      = regexp.MustCompile(`(?:^|[\s,(])((?:[A-Z]{1,2}-)?\d{4,6}|\d{3} \d{2}|\d{2}-\d{3}|\d{4} [A-Z]{2})\s*,?\s+(\p{Lu}[\p{L}.'-]+(?:[ /-]\p{L}[\p{L}.'-]*){0,4}(?:\s?\([^)]+\))?)`)
	ukZipRx    = regexp.MustCompile(`\b([A-Z]{1,2}\d[A-Z\d]? \d[A-Z]{2})\b`)
	usZipRx    = regexp.MustCompile(`(?:^|,\s*)(\p{Lu}[\p{L}. '-]+),\s*([A-Z]{2})\s+(\d{5})(?:-\d{4})?\b`)
	streetRx   = regexp.MustCompile(`(?i)^(?:\p{L}[\p{L}\d.'\x{2019} -]*\s\d{1,4}\s?[a-z]?(?:\s?[-/]\s?\d{1,4}\s?[a-z]?)?|\d{1,5}[a-z]?,?\s+\p{L}[\p{L}\d.'\x{2019} -]+)$`)
	countryEnd = regexp.MustCompile(`\s*\([^)]*\)\s*$`)
)

// address reads street, postal code, city and country.
func (r *reader) address(pieces []string) {
	p := &r.out.Profile.Personal
	clean := make([]string, len(pieces))
	for i, s := range pieces {
		if label, value, ok := strings.Cut(s, ":"); ok && personalLabels[plainWords(label)] == "address" {
			s = strings.TrimSpace(value)
			r.placeSure = true
		} else if ok && personalLabels[plainWords(label)] != "" {
			s = ""
		}
		if w := plainWords(countryEnd.FindString(s)); w == "home" || w == "privatwohnung" || w == "wohnung" || w == "privat" || w == "private" {
			s = countryEnd.ReplaceAllString(s, "")
		}
		if emailRx.MatchString(s) || bornRx.MatchString(s) {
			s = ""
		}
		clean[i] = strings.Trim(s, " ,")
	}
	street := func(s string) bool {
		if streetRx.MatchString(s) && utf8.RuneCountInString(s) <= 60 && phoneOf(s) == "" && len(findDates(s)) == 0 && p.Street == "" {
			p.Street = s
			return true
		}
		return false
	}
	// around looks for the street in front of the postal code: in the same piece or in the one before.
	around := func(i int, before string) {
		parts := strings.Split(strings.Trim(before, " ,"), ",")
		if street(strings.TrimSpace(strings.Join(parts, ","))) || street(strings.TrimSpace(parts[len(parts)-1])) || street(strings.TrimSpace(parts[0])) {
			return
		}
		for j := i - 1; before == "" && j >= max(i-3, 0); j-- { // cells beside it may stand between
			if clean[j] != "" && street(clean[j]) {
				return
			}
		}
	}
	after := func(i int, rest string) {
		if p.Country != "" {
			return
		}
		rest = strings.Trim(rest, " ,")
		if rest == "" && i+1 < len(clean) {
			rest = clean[i+1]
		}
		if parts := strings.Split(rest, ","); countries[plainWords(parts[len(parts)-1])] {
			p.Country = strings.TrimSpace(parts[len(parts)-1])
		}
	}
	for i, s := range clean {
		if m := usZipRx.FindStringSubmatchIndex(s); m != nil && usState.MatchString(s[m[4]:m[5]]) {
			p.City, p.PostalCode = s[m[2]:m[3]], s[m[6]:m[7]]
			around(i, s[:m[0]])
			after(i, s[m[1]:])
			p.Country = cmp.Or(p.Country, "United States") // the state is not kept
			r.placeSure = true
			return
		}
		if m := ukZipRx.FindStringIndex(s); m != nil {
			p.PostalCode = s[m[0]:m[1]]
			rest := strings.Split(strings.Trim(s[m[1]:], " ,"), ",")
			before := strings.Split(strings.Trim(s[:m[0]], " ,"), ",")
			if countries[plainWords(rest[0])] {
				p.Country, rest = strings.TrimSpace(rest[0]), []string{""}
			}
			if rest[0] != "" {
				p.City = strings.TrimSpace(rest[0])
				around(i, strings.Join(before, ","))
			} else {
				p.City = strings.TrimSpace(before[len(before)-1])
				around(i, strings.Join(before[:len(before)-1], ","))
			}
			after(i, strings.Join(rest[1:], ","))
			r.placeSure = true
			return
		}
		if m := zipRx.FindStringSubmatchIndex(s); m != nil && !yearRx.MatchString(s[m[2]:m[3]]) || m != nil && i > 0 && streetRx.MatchString(clean[i-1]) {
			code, city, lives := s[m[2]:m[3]], s[m[4]:m[5]], ""
			if at := strings.IndexByte(code, '-'); at > 0 && code[0] >= 'A' {
				lives, _ = places.Living("", code, "") // D-20095
				code = code[at+1:]
			}
			p.PostalCode, p.City = code, cityName(city)
			around(i, s[:m[2]])
			after(i, s[m[5]:])
			p.Country = cmp.Or(p.Country, places.CountryName(lives, r.out.Language))
			r.placeSure = true
			return
		}
	}
	// No postal code: "Berlin, Germany", "12 Station Road, Dublin 4, Ireland", "Portland, OR".
	for i, s := range clean {
		parts := strings.Split(s, ",")
		for j := range parts {
			parts[j] = strings.TrimSpace(parts[j])
		}
		last := parts[len(parts)-1]
		if len(parts) >= 2 && (countries[plainWords(last)] || usState.MatchString(last)) && unicode.IsUpper(firstRune(parts[len(parts)-2])) {
			city := strings.TrimRight(parts[len(parts)-2], " 0123456789")
			if len(parts) == 3 && placeScore(parts[0]) >= 1.5 { // with its region
				city = parts[0]
			}
			if placeScore(city) < 1 && !(len(parts) <= 3 && wordCount(city) <= 3 && roleScore(city) < 3) {
				continue
			}
			p.City = city
			if !usState.MatchString(last) {
				p.Country = last
			}
			if len(parts) > 2 {
				street(parts[0])
			} else if i > 0 {
				street(clean[i-1])
			}
			return
		}
	}
	for i, s := range clean {
		if placeScore(s) >= 4 && !countries[plainWords(s)] {
			p.City = s
			if i > 0 {
				street(clean[i-1])
			}
			return
		}
	}
	for _, s := range clean { // "IT-Security-Spezialistin, Hannover"
		parts := strings.Split(s, ",")
		if city := strings.TrimSpace(parts[len(parts)-1]); len(parts) == 2 && placeScore(city) >= 4 && !countries[plainWords(city)] {
			p.City = city
			return
		}
	}
}

// cityName ends a city behind a postal code at the first word that cannot belong to it.
func cityName(s string) string {
	words := strings.Fields(s)
	for n := len(words); n > 1; n-- {
		if len(places.Lookup(strings.Join(words[:n], " "))) > 0 {
			return strings.Join(words[:n], " ")
		}
	}
	for n, w := range words {
		if n > 0 && (roleWords[strings.ToLower(w)] || personalLabels[plainWords(w)] != "" || spokenLanguages[strings.ToLower(w)]) {
			return strings.Join(words[:n], " ")
		}
	}
	return s
}

var (
	notName = set(`lebenslauf|curriculum vitae|resume|résumé|cv|vita|tabellarischer lebenslauf|beraterprofil|profil|bewerbung|europass|europass lebenslauf|bewerbungsunterlagen|kurzprofil|profile|page|personal`)
	// titles before and behind a name
	honorRx = regexp.MustCompile(`(?i)^(?:(?:univ\.?-?|priv\.?-?|hon\.?-?)?(?:prof|doz)\.?\s*|dr\.?(?:-?\s?[a-z]+\.)*\s*|dipl\.?-?\s?[\p{L}.-]+\s*(?:\((?:fh|univ|uni|tu)\))?\s+|mag\.\s*(?:\(fh\)\s*)?|ing\.\s*|(?:b|m)\.\s?(?:sc|a|eng)\.\s*|mr\.?\s+|mrs\.?\s+|ms\.?\s+|herr\s+|frau\s+)`)
	tailRx  = regexp.MustCompile(`(?i)\s*,?\s+(?:ph\.?\s?d\.?|m\.?\s?sc\.?|b\.?\s?sc\.?|mba|m\.?\s?a\.?|b\.?\s?a\.?|m\.?\s?eng\.?|b\.?\s?eng\.?|cissp|pmp|llm|\(fh\)|jr\.?|sr\.?)\s*$`)
)

// Words that begin a last name of several words.
var particles = set(`von|van|de|da|di|del|della|der|den|dos|das|do|du|le|la|el|al|bin|ibn|ben|ter|ten|zu|zum|zur|vom|af|av|mac|st.|san|santa|y`)

var nicknameRx = regexp.MustCompile(`\s["\x{201c}\x{201e}\x{201d}(]\p{L}+["\x{201c}\x{201d})]\s`)

// personName splits a text into first and last name, "" when it is no name.
func personName(s string) (first, last string) {
	s = nicknameRx.ReplaceAllString(s, " ")
	s = strings.TrimSpace(s)
	for range 4 {
		t := honorRx.ReplaceAllString(tailRx.ReplaceAllString(s, ""), "")
		if t == s {
			break
		}
		s = strings.Trim(t, " ,")
	}
	if single(s) {
		s = strings.Join(strings.Fields(s), "")
	}
	words := strings.Fields(s)
	if len(words) < 2 || len(words) > 6 || sectionOf(s) != "" || notName[plainWords(s)] {
		return "", ""
	}
	caps := 0
	for i, w := range words {
		letters := strings.Trim(w, ".")
		if letters == "" || strings.ContainsFunc(letters, func(r rune) bool { return !unicode.IsLetter(r) && !strings.ContainsRune("-'\u2019", r) }) {
			return "", ""
		}
		if unicode.IsUpper(firstRune(w)) {
			caps++
		} else if !particles[strings.ToLower(w)] || i == 0 {
			return "", ""
		}
	}
	if caps < 2 {
		return "", ""
	}
	cutAt := len(words) - 1
	for i := 1; i < len(words); i++ {
		if particles[strings.ToLower(words[i])] && i+1 < len(words) {
			cutAt = i
			break
		}
	}
	for i, w := range words {
		if isCaps(w) && len(w) > 2 || isCaps(s) && utf8.RuneCountInString(w) == 2 && !strings.HasSuffix(w, ".") {
			words[i] = capitalized(w)
			if particles[strings.ToLower(w)] {
				words[i] = strings.ToLower(w)
			}
		}
	}
	return strings.Join(words[:cutAt], " "), strings.Join(words[cutAt:], " ")
}

func capitalized(w string) string {
	var b strings.Builder
	up := true
	for _, r := range strings.ToLower(w) {
		if up {
			r = unicode.ToUpper(r)
		}
		up = !unicode.IsLetter(r)
		b.WriteRune(r)
	}
	return b.String()
}

var tradeNameRx = regexp.MustCompile(`(?i)[\s-](?:koch|cook|maler|bauer|schneider|schreiner|driver|coach|kaufmann|lehrer|pfleger|gärtner|zimmermann|tischler|maurer|bäcker|steward|berater)$`)

// withoutTradeName takes a last name that is a trade, too, off a name.
func withoutTradeName(s string) string {
	if wordCount(s) > 3 {
		return s
	}
	return tradeNameRx.ReplaceAllString(s, "")
}

// name finds the person's name: behind a label, or the largest text at the top that can be one. The addresses
// decide between several and where the last name begins.
func (r *reader) name(l Layout, top []textLine, bs []block) {
	p := &r.out.Profile.Personal
	address := strings.TrimSpace(vocab.Normalize(strings.Join([]string{p.Email, p.LinkedIn, p.GitHub, p.Website}, " ")))
	type candidate struct {
		first, last string
		weight      float64
	}
	var list []candidate
	add := func(s string, weight float64) {
		if head, tail, ok := strings.Cut(s, ","); ok && !tailRx.MatchString(s) { // Mustermann, Max
			if weight >= 50 && wordCount(head) == 1 && wordCount(tail) <= 2 {
				s = strings.TrimSpace(tail) + " " + strings.TrimSpace(head)
			} else {
				s = head
			}
		}
		s = strings.TrimSpace(honorRx.ReplaceAllString(s, ""))
		if weight < 50 && (roleScore(withoutTradeName(s)) >= 3 || companyScore(s) >= 3 || countries[plainWords(s)]) {
			return
		}
		first, last := personName(s)
		if first == "" {
			return
		}
		for _, w := range strings.Fields(vocab.Normalize(first + " " + last)) {
			if len(w) > 2 && strings.Contains(address, w) {
				weight += 12
			}
		}
		list = append(list, candidate{first, last, weight})
	}
	heaviest := 0.0
	for _, line := range top {
		heaviest = max(heaviest, weightOf(line))
	}
	for i, line := range top {
		if len(line.Cells) == 0 {
			continue
		}
		if label, value, ok := strings.Cut(line.text, ":"); ok && personalLabels[plainWords(label)] == "name" {
			add(value, 100)
		} else if len(line.Cells) == 2 && personalLabels[plainWords(line.Cells[0].String())] == "name" {
			add(line.Cells[1].String(), 100)
		}
		if i+1 < len(top) && len(line.Cells) == 1 && len(top[i+1].Cells) == 1 && wordCount(line.text) <= 2 && line.style == top[i+1].style && line.Side == top[i+1].Side &&
			weightOf(line) >= heaviest { // the name takes two lines
			add(line.text+" "+top[i+1].text, weightOf(line)+2)
		}
		for _, c := range line.Cells {
			weight := -float64(min(i, 30)) / 4
			if len(c) > 0 {
				weight += c[0].Size
				if c[0].Bold {
					weight++
				}
			}
			s := c.String()
			add(s, weight)
			for _, sep := range []string{" | ", " - ", " \u2013 ", " · "} {
				if head, _, ok := strings.Cut(s, sep); ok {
					add(head, weight-1)
				}
			}
			if head, rest, ok := strings.Cut(s, " "); ok && notName[strings.ToLower(head)] {
				add(rest, weight)
			} else if s := strings.TrimPrefix(s, "Curriculum Vitae "); s != c.String() {
				add(s, weight)
			}
		}
	}
	if len(list) == 0 { // a heading in the style of the others may be the name
		for _, b := range bs {
			add(b.title, 0)
			if head, rest, ok := strings.Cut(b.title, " "); ok && notName[strings.ToLower(head)] {
				add(rest, 1)
			}
		}
		for i, line := range l.Lines {
			if i < 60 && len(line.Cells) > 0 {
				add(line.Cells[0].String(), -float64(i))
			}
		}
		list = slices.DeleteFunc(list, func(c candidate) bool { return c.weight < 0 })
	}
	if len(list) == 0 {
		return
	}
	best := slices.MaxFunc(list, func(a, b candidate) int { return cmp.Compare(a.weight, b.weight) })
	p.FirstName, p.LastName = best.first, best.last
	// An address with the middle word shows a last name of two words: am.dubois@ for Anne-Marie Dubois Keller.
	words := strings.Fields(best.first)
	known := func(w string) bool {
		w = strings.TrimSpace(vocab.Normalize(w))
		return len(w) > 2 && slices.Contains(strings.Fields(address), w)
	}
	if n := len(words); n >= 2 && known(words[n-1]) && !known(best.last) && len(strings.TrimRight(words[n-1], ".")) > 1 {
		p.FirstName, p.LastName = strings.Join(words[:n-1], " "), words[n-1]+" "+best.last
	} else if i := slices.IndexFunc(words, known); n >= 2 && i > 0 && particles[strings.ToLower(strings.Fields(best.last)[0])] {
		p.FirstName, p.LastName = strings.Join(words[:i], " "), strings.Join(words[i:], " ")+" "+best.last
	}
	// me@fernandez-ruiz.example shows a last name of two words, too.
	if _, host, ok := strings.Cut(p.Email, "@"); ok {
		if n := len(words); n >= 2 && strings.HasPrefix(strings.TrimSpace(vocab.Normalize(host)), strings.TrimSpace(vocab.Normalize(words[n-1]+" "+best.last))+" ") {
			p.FirstName, p.LastName = strings.Join(words[:n-1], " "), words[n-1]+" "+best.last
		}
	}
	r.nameSure = len(strings.Fields(p.FirstName+p.LastName)) == 1 || known(strings.Fields(p.LastName)[len(strings.Fields(p.LastName))-1]) ||
		particles[strings.ToLower(strings.Fields(p.LastName)[0])] || strings.Contains(p.FirstName, ".")
}
