package cvimport

import (
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/1xxn/getafjob/internal/platform/vocab"
	"github.com/1xxn/getafjob/internal/profile"
)

const (
	maxTitles = 4
	oldTitle  = 12 // years after which a former position says little about the next one
)

var (
	rankRx = regexp.MustCompile(`(?i)^(?:(?:senior|sr\.?|junior|jr\.?|lead|principal|staff|graduate|trainee|associate|leitende[rs]?|angehende[rs]?|freelance|freiberufliche[rs]?|selbstst?ändige[rs]?|externe[rs]?|technische[rs]?|working student|werkstudent(?:in)?|duale[rs]? student(?:in)?|praktikant(?:in)?|intern|placement student|student)(?:\s+(?:im bereich|für|in|as|als))?[\s,/-]+)+`)
	// learners say what someone was, not what they look for.
	learnerRx = regexp.MustCompile(`(?i)praktik|\bintern(?:ship)?\b|hilfskraft|teaching assistant|\btutor|placement student|working student|werkstudent|trainee|azubi|auszubildend|schüler|apprentice|elternzeit|sabbatical`)
	// otherTradeRx are trades nobody looks for here, even when it is what they do now.
	otherTradeRx  = regexp.MustCompile(`(?i)nurse|pfleg|\bkoch\b|köchin|\bcook\b|kellner|waiter|waitress|barista|soldat|sachbearbeit|verkäuf|\bsales\b|fahrer|driver|lager|kaufmann|kauffrau|elektriker|mechani|lehrer|teacher|erzieh|friseur|handwerk|tischler|schreiner|maler|maurer|bäcker|reinig|clean|sanitäter|paramedic|arzt|ärztin|buchhalt|accountant|einkäuf|disponent|hausmeister|assistenz|retail|cashier`)
	bracketsRx    = regexp.MustCompile(`\s*[(\[][^)\]]*[)\]]`)
	feminineRx    = regexp.MustCompile(`(\p{L}+(?:er|or|ur|eur|ist|yst|ekt|ant|ent|ger))in\b`)
	feminineAdjRx = regexp.MustCompile(`^\p{Lu}\p{Ll}+e \p{Lu}\p{L}*(?:er|or|ur|eur|ist|yst|ekt|ant|ent|ger)in\b`)
	disciplineRx  = regexp.MustCompile(`(?i)(entwickl|administr|programmier)(?:ung|ation)$`)
)

// roleNames are the usual titles of each group of the vocabulary, by its first name: German, then English.
var roleNames = map[string][2][]string{
	"software engineer":      {{"Softwareentwickler", "Software Engineer"}, {"Software Engineer", "Software Developer"}},
	"backend engineer":       {{"Backend-Entwickler", "Backend Engineer"}, {"Backend Engineer", "Backend Developer"}},
	"frontend engineer":      {{"Frontend-Entwickler", "Webentwickler"}, {"Frontend Engineer", "Frontend Developer"}},
	"fullstack":              {{"Full Stack Entwickler", "Webentwickler"}, {"Full Stack Developer", "Full Stack Engineer"}},
	"devops":                 {{"DevOps Engineer", "Platform Engineer"}, {"DevOps Engineer", "Site Reliability Engineer"}},
	"data engineer":          {{"Data Engineer", "Dateningenieur"}, {"Data Engineer", "Analytics Engineer"}},
	"data scientist":         {{"Data Scientist", "Machine Learning Engineer"}, {"Data Scientist", "Machine Learning Engineer"}},
	"data analyst":           {{"Data Analyst", "Datenanalyst"}, {"Data Analyst", "BI Analyst"}},
	"system administrator":   {{"Systemadministrator", "IT-Administrator"}, {"System Administrator", "Linux Administrator"}},
	"it support":             {{"IT-Support", "Service Desk"}, {"IT Support", "Service Desk"}},
	"security engineer":      {{"IT-Security", "Security Engineer"}, {"Security Engineer", "Security Analyst"}},
	"network engineer":       {{"Netzwerkadministrator", "Network Engineer"}, {"Network Engineer", "Network Administrator"}},
	"qa engineer":            {{"Softwaretester", "QA Engineer"}, {"QA Engineer", "Test Engineer"}},
	"product manager":        {{"Product Owner", "Produktmanager"}, {"Product Manager", "Product Owner"}},
	"project manager":        {{"Projektleiter", "Projektmanager"}, {"Project Manager", "Scrum Master"}},
	"mobile developer":       {{"App-Entwickler", "Mobile Developer"}, {"Mobile Developer", "Mobile Engineer"}},
	"embedded":               {{"Embedded Softwareentwickler", "Embedded Software Engineer"}, {"Embedded Software Engineer", "Firmware Engineer"}},
	"database administrator": {{"Datenbankadministrator", "Database Administrator"}, {"Database Administrator", "Database Engineer"}},
	"solutions architect":    {{"Softwarearchitekt", "Solution Architect"}, {"Solutions Architect", "Software Architect"}},
	"engineering manager":    {{"Teamleiter Entwicklung", "Engineering Manager"}, {"Engineering Manager", "Team Lead"}},
}

// roleGroup is the group of the vocabulary a title belongs to, by the longest name in it, or -1.
func roleGroup(title string) int {
	t, best, length := vocab.Normalize(title), -1, 0
	for i, group := range vocab.RoleGroups {
		for _, name := range group {
			if strings.Contains(t, " "+name+" ") && len(name) > length {
				best, length = i, len(name)
			}
		}
	}
	return best
}

// searchTitle turns the title of a position into what postings are called: without rank, brackets, department and
// feminine ending.
func searchTitle(title string) string {
	s := strings.TrimSpace(bracketsRx.ReplaceAllString(title, ""))
	if t := strings.TrimSpace(rankRx.ReplaceAllString(s, "")); t != "" && (vocab.IsKnownRole(t) || roleScore(t) >= 3 || disciplineRx.MatchString(t)) {
		s = t
	}
	if head, _, ok := strings.Cut(s, ","); ok && roleScore(head) >= 3 {
		s = head
	}
	s = feminineAdjRx.ReplaceAllStringFunc(s, func(w string) string { // Manuelle Testerin
		if base := strings.TrimSuffix(w, "in"); roleScore(base) >= 3 {
			return strings.Replace(base, "e ", "er ", 1)
		}
		return w
	})
	s = feminineRx.ReplaceAllStringFunc(s, func(w string) string {
		if base := strings.TrimSuffix(w, "in"); roleScore(base) >= 3 {
			return base
		}
		return w
	})
	if roleScore(s) < 3 {
		s = disciplineRx.ReplaceAllString(s, "${1}er") // Backend-Entwicklung
		s = strings.Replace(strings.Replace(s, "administrer", "administrator", 1), "Administrer", "Administrator", 1)
	}
	s = strings.TrimSpace(s)
	if name := bareTitles[strings.ToLower(s)]; name != "" {
		return name
	}
	if s == strings.ToLower(s) {
		words := strings.Fields(s)
		for i, w := range words {
			words[i] = capitalized(w)
		}
		s = strings.Join(words, " ")
	}
	return s
}

// bareTitles are what is left of "Staff Engineer" and "Lead Developer"; postings say what is developed.
var bareTitles = map[string]string{"engineer": "Software Engineer", "developer": "Software Developer", "entwickler": "Softwareentwickler", "programmierer": "Softwareentwickler"}

// ProposeTitles derives the job titles to look for: from the current position, then from earlier ones in other
// roles, at most four, in the language of the CV. Positions outside IT count only when there is nothing else.
func ProposeTitles(c ParsedCV) []string { return proposeTitles(c, time.Now().Year()) }

func proposeTitles(c ParsedCV, year int) []string {
	type candidate struct {
		title   string
		learner bool
	}
	order := slices.Clone(c.Experiences)
	slices.SortStableFunc(order, func(a, b profile.WorkExperience) int {
		if a.IsCurrent != b.IsCurrent {
			if a.IsCurrent {
				return -1
			}
			return 1
		}
		return strings.Compare(b.StartDate, a.StartDate)
	})
	var it, other []candidate
	for _, w := range order {
		if w.Title == "" || !w.IsCurrent && len(w.EndDate) >= 4 && year-yearNumber(w.EndDate) > oldTitle {
			continue
		}
		cand := candidate{searchTitle(w.Title), learnerRx.MatchString(w.Title)}
		if vocab.IsITJob(cand.title, strings.Join(w.DescriptionBullets, " ")) || roleGroup(cand.title) >= 0 || w.IsCurrent && !cand.learner && !otherTradeRx.MatchString(w.Title) {
			it = append(it, cand)
		} else {
			other = append(other, cand)
		}
	}
	list := it
	if len(list) == 0 {
		list = other[:min(len(other), 1)]
	}
	if i := slices.IndexFunc(list, func(c candidate) bool { return !c.learner }); i >= 0 { // a job counts before internships
		list = slices.DeleteFunc(list, func(c candidate) bool { return c.learner })
	}
	var out []string
	groups := map[int]bool{}
	add := func(title string) {
		if title == "" || len(out) >= maxTitles || slices.ContainsFunc(out, func(t string) bool { return vocab.Normalize(t) == vocab.Normalize(title) }) {
			return
		}
		out = append(out, cut(title, 120))
	}
	for _, c := range list {
		g := roleGroup(c.title)
		if g >= 0 && groups[g] {
			continue
		}
		groups[g] = g >= 0
		add(c.title)
	}
	if len(out) == 1 || len(out) == 2 { // the same work has more than one name
		lang := 1
		if c.Language == "de" {
			lang = 0
		}
		if g := roleGroup(out[0]); g >= 0 {
			for _, name := range roleNames[vocab.RoleGroups[g][0]][lang] {
				if len(out) < 3 {
					add(name)
				}
			}
		}
	}
	return out
}

func yearNumber(s string) int {
	n := 0
	for _, r := range s[:4] {
		if r >= '0' && r <= '9' {
			n = 10*n + int(r-'0')
		}
	}
	return n
}
