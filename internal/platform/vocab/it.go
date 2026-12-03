package vocab

import (
	"slices"
	"strings"
)

// IT jobs (ADR 0038): company sources keep only IT jobs, so companies outside tech can be read without filling the
// index. A missed IT job costs more than a stored other one, so the rules lean towards IT:
//
//   - a title that names an IT role ("Backend Developer", "Fachinformatiker", "Platform Engineer") is IT;
//   - a title in a field that is never IT (sales, recruiting, accounting) is not, even with "IT" or "Cloud" in it;
//   - a title that names an IT domain ("IT Manager", "Cloud Consultant", "SAP Berater", "Java ...") is IT;
//   - a title that only names a role ("Engineer", "Berater", "Werkstudent") is decided by the skills its
//     description names.

// itRoles name an IT role wherever they stand in a normalized title.
var itRoles = []string{
	"developer", "developers", "entwickler", "entwicklerin", "programmer", "programmierer", "programmiererin",
	"devops", "devsecops", "sre", "site reliability", "frontend", "front end", "backend", "back end", "fullstack",
	"full stack", "software engineer", "software engineering", "software architect", "software ingenieur", "dba",
	"sdet", "tester", "testerin", "test automation", "test engineer", "qa engineer", "qa automation", "qa analyst",
	"scrum master", "agile coach", "product owner", "sysadmin", "system administrator", "systems administrator",
	"network engineer", "network administrator", "helpdesk", "help desk", "service desk", "servicedesk",
	"first level", "1st level", "second level", "2nd level", "third level", "3rd level", "desktop support",
	"platform engineer", "plattform engineer", "infrastructure engineer", "systems engineer", "solutions engineer",
	"reliability engineer", "cloud engineer", "cloud architect", "data engineer", "data scientist", "data analyst",
	"data architect", "analytics engineer", "ml engineer", "ai engineer", "machine learning engineer",
	"security engineer", "security analyst", "security architect", "solution architect", "solutions architect",
	"enterprise architect", "it architect", "tech lead", "technical lead", "techlead", "cto", "cio", "ciso",
	"chief technology officer", "chief information", "anwendungsbetreuer", "anwendungsbetreuerin", "bi analyst",
	"bi developer", "game developer", "gameplay",
}

// itRoleSuffixes name an IT role when a word of the title ends with one of them ("Softwareentwickler",
// "Wirtschaftsinformatikerin").
var itRoleSuffixes = []string{
	"informatiker", "informatikerin", "entwickler", "entwicklerin", "programmierer", "programmiererin", "developer",
}

// itDomains name an IT field; a title with one is IT unless it is in a field that is never IT.
var itDomains = []string{
	"it", "ict", "edv", "software", "informatik", "cloud", "data", "datenbank", "database", "machine learning",
	"deep learning", "ml", "ai", "ki", "kuenstliche intelligenz", "artificial intelligence", "computer vision", "ux",
	"ui", "user experience", "user interface", "erp", "cyber", "infosec", "penetration", "security operations",
	"systemadministration", "linux", "unix", "rechenzentrum", "data center", "datacenter", "embedded", "firmware",
	"business intelligence",
}

// itStems name an IT field when a word of the title starts with one of them ("Datenbankadministrator").
var itStems = []string{
	"software", "informatik", "datenbank", "datenanaly", "dateningenieur", "datenarchitekt", "netzwerk", "webentwickl",
	"webdevelop", "webdesign", "systemadministr", "systemintegr", "devops", "cyber", "backend", "frontend",
	"fullstack", "cloud", "loesungsarchitekt", "itsicherheit", "informationssicherheit", "testautomat",
	"anwendungsentwick", "anwendungsbetreu", "anwendungsadministr", "applikationsentwick", "kubernetes",
}

// notITPhrases look like IT by the rules above but are not; they are removed before the rules run.
var notITPhrases = []string{
	"business developer", "business developerin", "business development", "property developer",
	"real estate developer", "cnc programmierer", "cnc programmiererin", "cnc programmer", "go to market",
	"produktentwickler", "produktentwicklerin", "vertriebsentwickler", "geschaeftsentwickler", "personalentwickler",
	"personalentwicklerin", "organisationsentwickler", "immobilienentwickler", "standortentwickler",
	"marktentwickler", "unternehmensentwickler", "rezepturentwickler", "data protection", "data entry", "datenschutz",
	"quality assurance",
}

// notITFields are words of titles in fields that are never IT, however technical the rest reads.
var notITFields = []string{
	"sales", "vertrieb", "vertriebs", "account", "accounts", "marketing", "recruiter", "recruiterin", "recruiting",
	"talent", "sourcer", "buchhalter", "buchhalterin", "accountant", "accounting", "legal", "jurist", "juristin",
	"counsel", "paralegal", "kaufmann", "kauffrau", "verkaeufer", "verkaeuferin", "pflege", "nurse", "arzt",
	"aerztin", "fahrer", "fahrerin", "driver", "lager", "koch", "koechin", "reinigung", "hausmeister", "assistant",
	"assistenz", "empfang", "reception", "customer success", "partnerships", "public relations", "communications",
	"kommunikation", "redakteur", "redakteurin", "einkauf", "einkaeufer", "einkaeuferin", "procurement", "payroll",
	"lohn", "steuer", "tax", "treasury", "facility", "elektriker", "elektrikerin", "monteur", "monteurin",
	"mechaniker", "mechanikerin", "mechatroniker", "mechatronikerin", "schlosser", "schweisser",
}

// roleOnly are words of titles that name a role in many trades; the description decides.
var roleOnly = []string{
	"engineer", "engineers", "ingenieur", "ingenieurin", "architect", "architekt", "architektin", "consultant",
	"berater", "beraterin", "specialist", "spezialist", "spezialistin", "analyst", "analystin", "techniker",
	"technikerin", "expert", "experte", "expertin", "scientist", "researcher", "designer", "designerin", "manager",
	"managerin", "lead", "leiter", "leiterin", "head", "owner", "coordinator", "koordinator", "koordinatorin",
	"werkstudent", "werkstudentin", "praktikant", "praktikantin", "praktikum", "intern", "internship", "trainee",
	"student", "studentin", "thesis", "abschlussarbeit", "masterarbeit", "bachelorarbeit", "azubi",
	"auszubildender", "auszubildende", "ausbildung", "duales", "dualer", "referent", "referentin",
	"sachbearbeiter", "sachbearbeiterin", "mitarbeiter", "mitarbeiterin", "fachkraft", "support", "operator",
	"administrator", "administratorin", "qa",
}

// titleSkillStop are skill spellings that mean something else in a title.
var titleSkillStop = map[string]bool{
	"apollo": true, "tempo": true, "envoy": true, "sentinel": true, "accessibility": true, "barrierefreiheit": true,
	"bitv": true, "wcag": true, "a11y": true, "statistics": true, "statistik": true, "unity": true, "rails": true,
}

// descriptionSkills is the weight of distinct specific skills a description must name to make a role-only title
// an IT job: three common ones, or two specialised ones.
const descriptionSkills = 6

// IsITJob reports whether a posting is an IT job. description may be empty; then the title decides alone.
func IsITJob(title, description string) bool {
	t := Normalize(title)
	for _, p := range notITPhrases {
		t = strings.ReplaceAll(t, " "+p+" ", " ")
	}
	words := strings.Fields(t)
	switch {
	case hasAny(t, itRoles) || anyWord(words, 1, func(w string) bool { return hasSuffix(w, itRoleSuffixes) }):
		return true
	case hasAny(t, notITFields):
		return false
	case hasAny(t, itDomains) || anyWord(words, 6, func(w string) bool { return hasPrefix(w, itStems) }) ||
		titleSkill(words):
		return true
	case description == "" || !hasAny(t, roleOnly):
		return false
	}
	sum := 0
	for i, n := range SkillCounts(Normalize(description)) {
		if n > 0 && Skills[i].Weight >= 2 {
			sum += Skills[i].Weight
		}
	}
	return sum >= descriptionSkills
}

// titleSkill reports whether the title words name a specific skill ("Java", "SAP", "Kubernetes").
func titleSkill(words []string) bool {
	for i, w := range words {
		if len(w) < 3 || titleSkillStop[w] {
			continue
		}
		for _, a := range skillIndex[w] {
			if Skills[a.skill].Weight >= 2 && i+len(a.words) <= len(words) && slices.Equal(words[i:i+len(a.words)], a.words) {
				return true
			}
		}
	}
	return false
}

// hasAny reports whether the normalized text t contains one of the phrases as whole words.
func hasAny(t string, phrases []string) bool {
	for _, p := range phrases {
		if strings.Contains(t, " "+p+" ") {
			return true
		}
	}
	return false
}

// anyWord reports whether a word of at least minLen bytes meets ok.
func anyWord(words []string, minLen int, ok func(string) bool) bool {
	return slices.ContainsFunc(words, func(w string) bool { return len(w) >= minLen && ok(w) })
}

// hasSuffix reports whether w ends with one of the suffixes and is longer than it (a compound).
func hasSuffix(w string, suffixes []string) bool {
	return slices.ContainsFunc(suffixes, func(s string) bool { return len(w) > len(s) && strings.HasSuffix(w, s) })
}

func hasPrefix(w string, stems []string) bool {
	return slices.ContainsFunc(stems, func(s string) bool { return strings.HasPrefix(w, s) })
}
