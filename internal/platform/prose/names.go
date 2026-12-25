package prose

import (
	"regexp"
	"strings"
)

var (
	feminineRx  = regexp.MustCompile(`(?i)(gmbh|\bag|\bse|\bkg|kgaa|\bug|\bohg|\bgbr|aör|wpg|\bmbh)$`)
	femaleHead  = regexp.MustCompile(`^(Stadt|Landeshauptstadt|Hansestadt|Gemeinde|Universität|Hochschule|Technische Universität|Bundesagentur|Sparkasse|Bundesdruckerei|Deutsche Bahn)\b`)
	neutralHead = regexp.MustCompile(`^(Landkreis|Bundesamt|Landesamt|Institut|Fraunhofer|Klinikum|Bistum|Ministerium|Bundesministerium|Amt|ITZBund|Zentrum|Rechenzentrum|Deutsches|Universitätsklinikum)\b|Institut$|e\. ?V\.$`)
	pluralHead  = regexp.MustCompile(`^\p{L}*(werke|betriebe|kliniken|dienste)$`)
	feminineEnd = regexp.MustCompile(`(?i)(gruppe|\bgroup|klinik|gesellschaft|agentur|bank|kasse|versicherung|schule|universität|stiftung|genossenschaft|holding|verwaltung|kammer)$`)
	neutralEnd  = regexp.MustCompile(`(?i)(verbund|verein|zentrum|institut|klinikum|verlag|konzern|verband|werk|haus|amt|ministerium)$`)
	declinedRx  = regexp.MustCompile(`^(\S*\+\S* )?(Deutsche|Vereinigte|Bayerische|Norddeutsche|Süddeutsche|Westdeutsche|Allgemeine|Österreichische|Schweizerische|Erste|Neue|Freie|Technische|Evangelische|Katholische|Kommunale|Gemeinnützige|Städtische) `)
)

// Bei is the employer behind the German "bei", with the article its name takes.
func Bei(name string) string {
	if name == "" {
		return ""
	}
	weak := func(s string) string { return declinedRx.ReplaceAllString(s, "${1}${2}n ") }
	first, rest, _ := strings.Cut(name, " ")
	switch {
	case pluralHead.MatchString(first):
		return strings.TrimSpace("bei den " + strings.TrimSuffix(first, "n") + "n " + rest)
	case neutralHead.MatchString(name), neutralEnd.MatchString(name):
		return "beim " + strings.Replace(name, "Deutsches ", "Deutschen ", 1)
	case feminineRx.MatchString(name), femaleHead.MatchString(name), declinedRx.MatchString(name), feminineEnd.MatchString(name):
		return "bei der " + weak(name)
	}
	return "bei " + name
}

var neutralSchool = regexp.MustCompile(`(?i)\b(institut|institute|college|kolleg|zentrum|center|KIT)\b`)

// An is the school behind the German "an": "an der Universität Hamburg", "am Karlsruher Institut für Technologie".
func An(name string) string {
	switch {
	case name == "":
		return ""
	case neutralSchool.MatchString(name), neutralHead.MatchString(name):
		return "am " + strings.Replace(name, "Deutsches ", "Deutschen ", 1)
	}
	return "an der " + declinedRx.ReplaceAllString(name, "${1}${2}n ")
}
