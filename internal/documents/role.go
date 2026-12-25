package documents

import (
	"regexp"
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/1xxn/getafjob/internal/platform/places"
	"github.com/1xxn/getafjob/internal/platform/vocab"
)

var (
	// genderRx are the marks that say a title means everybody.
	genderRx = regexp.MustCompile(`(?i)[(\[]\s*(?:[mwfdxni]|gn|div|all genders?|alle geschlechter|m/w|geschlechtsneutral)(?:\s*[/|,*.:]\s*(?:[mwfdxni]|gn|div|all))*\s*[)\]]|\b[mwf]\s*/\s*[mwf]\s*(?:/\s*[dxi])?\b|\(?\ball genders?\b\)?|\(gn\)`)
	// levelRx is a level in brackets, which leaves the level open.
	openLevelRx = regexp.MustCompile(`(?i)\((?:senior|junior|lead|sr\.?|jr\.?|mid|professional|expert|junior/senior|associate)\)\s*`)
	shareRx     = regexp.MustCompile(`\s*\d{2,3}\s?(?:%\s*)?(?:[-–]\s?\d{2,3}\s?)?%`) // of full time
	bracketRx   = regexp.MustCompile(`\s*[(\[][^)\]]*[)\]]`)
	splitRx     = regexp.MustCompile(`\s+[-–—]\s+|\s*[|•]\s*|:\s+|\s*,\s+|\s+/\s+|\s+[–—]|[–—]\s+|\s+@\s+`)
	bothRx      = regexp.MustCompile(`(\p{L}{4,}?)(?:[*:_]in(nen)?\b|/-?in\b|\(in\)|/-in\b|\*in\b|:in\b)`)
	seniorRx    = words(`senior|sr|lead|principal|staff|head|leiter(in)?|expert`)
	// doerRx ends the name of somebody who does a job.
	doerRx     = regexp.MustCompile(`(?i)(?:engineer|developer|architect|architekt|manager|entwickler|programmierer|administrator|admin|analyst|scientist|consultant|berater|specialist|spezialist|designer|tester|techniker|technician|ingenieur|lead|leiter|student|intern|trainee|praktikant|director|head|owner|expert|experte|officer|researcher|coordinator|koordinator|master|informatiker|mitarbeiter|betreuer|supporter|agent|strategist|partner|marketer|lawyer|writer|coach|referent|sachbearbeiter|operator|programmer|integrator|auditor|tutor|sre|dba|orchestrator|elektroniker|assistant|assistent|associate|representative)(?:in|en|s)?$`)
	refTitleRx = regexp.MustCompile(`^[\dA-Z/._-]*\d[\dA-Z/._-]*$`)
	noiseRx    = words(`minijob|remote|hybrid|vollzeit|teilzeit|full time|part time|deutschlandweit|bundesweit|germany|deutschland|europe|emea|dach|switzerland|schweiz|home ?office|\d+ \d+ std|std|ab sofort|unbefristet|befristet|festanstellung|permanent|location|standort|m w d|all genders`)
)

// femaleForms are German words for people that take "-in".
var femaleForms = regexp.MustCompile(`(?i)(?:entwickler|programmierer|administrator|architekt|berater|spezialist|techniker|ingenieur|leiter|informatiker|mitarbeiter|betreuer|koordinator|softwaretester|projektmanager|produktmanager|praktikant|werkstudent|analytiker|referent|sachbearbeiter|elektroniker|assistent|integrator)$`)

// roleOf cleans a title: "849/B - (Senior) Java Entwickler*in (m/w/d), Berlin" is "Java Entwickler*in".
func roleOf(title, company string) Role {
	t := strings.Join(strings.Fields(strings.NewReplacer("\u00a0", " ", "–", "–", "\u200b", "").Replace(title)), " ")
	t = genderRx.ReplaceAllString(t, " ")
	t = openLevelRx.ReplaceAllString(t, "")
	t = shareRx.ReplaceAllString(t, "")
	t = strings.ReplaceAll(t, "/ ", "/")
	if strings.Contains(title, " / ") {
		t = strings.ReplaceAll(t, " /", " / ")
	}
	var r Role
	var parts []string
	for _, s := range splitRx.Split(t, -1) {
		s = strings.Trim(strings.Join(strings.Fields(s), " "), " -–,/|&*")
		switch n := vocab.Normalize(s); {
		case utf8.RuneCountInString(s) < 2, refTitleRx.MatchString(s) && len(parts) == 0 && !doerRx.MatchString(s):
			continue
		case strings.EqualFold(shortName(s), shortName(company)), onlyPlace(s), noiseRx.MatchString(n) && !names(s):
			continue
		}
		parts = append(parts, s)
	}
	if len(parts) == 0 {
		return Role{Name: strings.TrimSpace(t)}
	}
	base := 0
	for i, s := range parts {
		if names(s) {
			base, r.Person = i, true
			break
		}
	}
	r.Name = strings.TrimSpace(parts[base])
	if short := strings.TrimSpace(bracketRx.ReplaceAllString(r.Name, "")); short != "" {
		r.Name = short
	}
	if base+1 < len(parts) && !names(parts[base+1]) && utf8.RuneCountInString(parts[base+1]) <= 40 && !strings.ContainsAny(parts[base+1], "()[]€") {
		r.Detail = parts[base+1]
	}
	if i := strings.IndexByte(r.Name, '('); i > 0 && !strings.Contains(r.Name, ")") {
		r.Name = strings.TrimSpace(r.Name[:i])
	}
	r.Senior = seniorRx.MatchString(vocab.Normalize(r.Name))
	if m := bothRx.FindStringSubmatchIndex(r.Name); m != nil {
		stem, rest := r.Name[:m[3]], r.Name[m[1]:]
		r.Male, r.Female = stem+rest, stem+"in"+rest
	} else if head, rest := germanHead(r.Name); head != "" {
		r.Male, r.Female = r.Name, head+"in"+rest // "Systemadministrator Netzwerk"
	}
	return r
}

// germanHead splits a title behind the German word for the person: "Senior Java Entwickler", " Zahlungsverkehr". Head is empty
// when there is none.
func germanHead(title string) (head, rest string) {
	at := 0
	for i, w := range strings.SplitAfter(title, " ") {
		at += len(w)
		w = strings.TrimSpace(w)
		if end := strings.TrimRight(title[:at], " "); i < 4 && femaleForms.MatchString(strings.TrimSuffix(w, "in")) && !doerRx.MatchString(title[len(end):]) {
			return end, title[len(end):]
		}
	}
	return "", ""
}

// names reports a part of a title that names somebody who does the job.
func names(s string) bool {
	s = strings.TrimSpace(bracketRx.ReplaceAllString(bothRx.ReplaceAllString(s, "$1"), ""))
	fields := strings.Fields(s)
	for i, w := range fields {
		w = strings.Trim(w, ",.;")
		if !doerRx.MatchString(w) {
			continue
		}
		if i+1 < len(fields) && strings.EqualFold(fields[i+1], "of") {
			return true
		}
		// "Systemadministrator Netzwerk", "Head of Data", "Software Engineer in Test": later words only say more.
		if i == 0 || len(fields)-i <= 5 {
			return true
		}
	}
	return false
}

func onlyPlace(s string) bool {
	if names(s) {
		return false
	}
	found := places.In(s)
	return len(found) > 0 && len(found) >= len(strings.Fields(vocab.Normalize(s)))
}

// female tells from their own words how somebody calls themselves in German: 1 female, -1 male, 0 not known.
func (p Person) female() int {
	switch p.Salutation {
	case "ms":
		return 1
	case "mr":
		return -1
	}
	for _, t := range append([]string{p.Title}, titlesOf(p.Work)...) {
		for w := range strings.FieldsSeq(t) {
			switch {
			case strings.HasSuffix(w, "in") && femaleForms.MatchString(strings.TrimSuffix(w, "in")):
				return 1
			case femaleForms.MatchString(w):
				return -1
			}
		}
	}
	return 0
}

func titlesOf(ss []Station) []string {
	out := make([]string, len(ss))
	for i, s := range ss {
		out[i] = s.Title
	}
	return out
}

// called is the role as the person would write it about themselves.
func (r Role) called(p Person) string {
	switch f := p.female(); {
	case r.Male == "":
		return r.Name
	case f > 0:
		return r.Female
	case f < 0:
		return r.Male
	}
	return r.Name
}

// spokenAsWords are abbreviations nobody spells out: "a SAP developer", but "an SRE".
var spokenAsWords = strings.Fields("SAP SOC NATO UNIX LAN RAN SAAS CAD")

// article is "a" or "an" in front of a title; empty in front of titles that take none.
func article(title string) string {
	first, _, _ := strings.Cut(title, " ")
	low := strings.ToLower(first)
	if words(`head of|chief|cto|cio|ciso|vp|vice president`).MatchString(vocab.Normalize(title)) {
		return ""
	}
	if letters := strings.Trim(first, "/.-"); utf8.RuneCountInString(letters) <= 4 && strings.ToUpper(letters) == letters && !unicode.IsDigit([]rune(letters + "0")[0]) {
		if !slices.Contains(spokenAsWords, letters) && strings.ContainsRune("AEFHILMNORSX", rune(letters[0])) {
			return "an "
		}
		if letters != "SAP" && letters[0] != 'I' && letters[0] != 'A' && letters[0] != 'E' && letters[0] != 'O' {
			return "a "
		}
	}
	switch {
	case low == "sap":
		return "an " // read letter by letter
	case strings.HasPrefix(low, "uni") || strings.HasPrefix(low, "use") || strings.HasPrefix(low, "ux") || strings.HasPrefix(low, "ui") || strings.HasPrefix(low, "eu"):
		return "a "
	case low != "" && strings.ContainsRune("aeiou", rune(low[0])):
		return "an "
	}
	return "a "
}
