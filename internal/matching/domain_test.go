package matching

import (
	"slices"
	"strings"
	"testing"
	"time"
)

var now = time.Date(2026, 11, 5, 12, 0, 0, 0, time.UTC)

func TestNormalizeAndTerms(t *testing.T) {
	if got := normalize("Senior Go-Entwickler (m/w/d), Köln"); got != " senior go entwickler m w d koeln " {
		t.Fatalf("normalize = %q", got)
	}
	if got := normalize("C++ / C# / .NET / Node.js"); got != " cpp csharp dotnet nodejs " {
		t.Fatalf("normalize symbols = %q", got)
	}
	tests := []struct {
		term, text string
		want       bool
	}{
		{"go", "Senior Go Developer", true},
		{"go", "Google Cloud Engineer", false},
		{"it support", "IT Support Specialist", true},
		{"it support", "Audit Support", false},
		{"entwickler", "Softwareentwickler (m/w/d)", true},
		{"Café", "cafe manager", true},
		{"", "anything", false},
		{strings.Repeat("a(", 50) + "*", strings.Repeat("a", 1000), false}, // patterns are plain text
	}
	for _, tt := range tests {
		if got := newTerm(tt.term).in(normalize(tt.text)); got != tt.want {
			t.Errorf("%q in %q = %v, want %v", tt.term, tt.text, got, tt.want)
		}
	}
}

func TestTitle(t *testing.T) {
	m := NewMatcher(Criteria{Titles: []string{"Software Engineer", "Go Developer"}}, nil)
	tests := []struct {
		title, code string
		hard        bool
	}{
		{"Senior Software Engineer (m/w/d)", "title.exact", false},
		{"Softwareentwickler Backend", "title.synonym", false},
		{"Go Engineer", "title.partial", false},
		{"Sales Manager", "title.none", false}, // hard only without the model (evaluate)
	}
	for _, tt := range tests {
		r := m.title(normalize(tt.title))
		if r.Code != tt.code || r.Hard != tt.hard {
			t.Errorf("%q: %+v, want %s", tt.title, r, tt.code)
		}
	}
	if r := m.title(normalize("Lead Go Developer")); r.Params["term"] != "Go Developer" {
		t.Errorf("term not as typed: %+v", r)
	}
	if r := NewMatcher(Criteria{}, nil).title(normalize("Anything")); r.Code != "title.any" {
		t.Errorf("no titles: %+v", r)
	}
}

// Abbreviated titles match like the long form, through the prepared job (#769).
func TestAbbreviatedTitle(t *testing.T) {
	m := NewMatcher(Criteria{Titles: []string{"Kubernetes Engineer", "Infrastructure Engineer", "Site Reliability Engineer"}}, nil)
	for title, want := range map[string]string{
		"K8s Engineer (m/w/d)": "title.exact",
		"Infra Engineer":       "title.exact",
		"SRE":                  "title.exact",
		"Principal Software Engineer - Search Infra": "title.partial",
		"Software Engineer - Python and K8s":         "title.partial",
		"Infrastructure Engineer":                    "title.exact",
		"Sales Manager":                              "title.none",
	} {
		if r := m.Evaluate(Job{Title: title}, now); !slices.ContainsFunc(r.Reasons, func(x Reason) bool { return x.Code == want }) {
			t.Errorf("%q: %+v, want %s", title, r.Reasons, want)
		}
	}
}

func TestExcludedTitle(t *testing.T) {
	m := NewMatcher(Criteria{Titles: []string{"engineer"}, ExcludeTitles: []string{"sales", "werkstudent"}}, nil)
	r := m.Evaluate(Job{Title: "Sales Engineer"}, now)
	if r.Decision != Skip || len(r.Reasons) != 1 || r.Reasons[0].Code != "title.excluded" || r.Reasons[0].Params["term"] != "sales" {
		t.Fatalf("excluded: %+v", r)
	}
}

func TestSkills(t *testing.T) {
	m := NewMatcher(Criteria{Skills: []string{"Golang", "Kubernetes (CKA)", "PostgreSQL", "Kochen"}}, nil)
	tests := []struct {
		text, code string
		min, max   int
		missing    string
	}{
		{"We use Go, Kubernetes and Postgres.", "skills.all", 20, 25, ""},
		{"Go and Java, Spring, Kafka, Terraform, AWS", "skills.fit", 4, 10, "Java"},
		{"Java, Spring and Angular", "skills.none", 0, 0, "Java"},
		{"A friendly team.", "skills.unknown", 10, 10, ""},
		{"Kochen im Team", "skills.all", 4, 4, ""},
	}
	for _, tt := range tests {
		r := skillReason(m.skillFit(Prepare(Job{Description: tt.text}, nil)))
		if r.Code != tt.code || r.Points < tt.min || r.Points > tt.max || !strings.Contains(r.Params["missing"], tt.missing) {
			t.Errorf("%q: %+v", tt.text, r)
		}
	}
}

func TestSeniority(t *testing.T) {
	tests := []struct {
		years, title, code string
	}{
		{"7", "Senior Backend Engineer", "level.fit"},
		{"7", "Staff Engineer", "level.stretch"},
		{"4", "Principal Engineer", "level.too_senior"},
		{"7", "Backend Engineer II", "level.below"},
		{"12", "Junior Developer", "level.too_junior"},
		{"0", "Werkstudent Softwareentwicklung", "level.fit"},
		{"5-7", "Developer", "level.open"},
		{"viele", "Senior Developer", "level.open"},
	}
	for _, tt := range tests {
		r := NewMatcher(Criteria{YearsTotal: tt.years}, nil).seniority(levelOf(normalize(tt.title)), true)
		if r.Code != tt.code {
			t.Errorf("%s years, %q: %+v, want %s", tt.years, tt.title, r, tt.code)
		}
	}
	// "3+ years" is the least a posting wants, and a level the user looks for is theirs.
	if r := NewMatcher(Criteria{YearsTotal: "12"}, nil).seniority(levelMid, false); r.Code != "level.fit" {
		t.Errorf("more years than asked: %+v", r)
	}
	if r := NewMatcher(Criteria{YearsTotal: "8", Titles: []string{"Head of Engineering"}}, nil).seniority(levelHead, true); r.Code != "level.fit" {
		t.Errorf("wanted level: %+v", r)
	}
	if levelForYears("5+") != levelMid || levelForYears("") != levelUnknown {
		t.Error("levelForYears")
	}
}

func TestLocation(t *testing.T) {
	de := Criteria{Locations: []string{"Köln"}, Remote: true, RemoteRegions: []string{"Germany"}}
	tests := []struct {
		c       Criteria
		loc, wp string
		code    string
		hard    bool
	}{
		{de, "Cologne; Köln, Germany", "hybrid", "location.city", false},
		{de, "Remote - Germany", "", "location.remote", false},
		{de, "Germany (Remote)", "", "location.remote", false},
		{de, "Remote, Germany", "", "location.remote", false},
		{de, "Remote - Europe", "", "location.remote", false},
		{de, "Remote, Anywhere", "", "location.remote", false},
		{de, "Germany", "remote", "location.remote", false},
		{de, "Munich, Germany; Remote Sweden", "hybrid", "location.none", true},
		{de, "Munich, Germany", "onsite", "location.none", true},
		{de, "Remote - USA", "", "location.none", true},
		{de, "", "remote", "location.remote_unknown", false},
		{de, "", "", "location.unknown", false},
		{Criteria{Remote: true}, "Remote - USA", "", "location.remote_home", false},
		// the country of a German profile stands in for the regions (#619): Europe counts, the USA does not
		{Criteria{Remote: true, RemoteRegions: []string{"Deutschland"}}, "Remote - Europe", "", "location.remote", false},
		{Criteria{Remote: true, RemoteRegions: []string{"Deutschland"}}, "Remote - Germany", "", "location.remote", false},
		{Criteria{Remote: true, RemoteRegions: []string{"Deutschland"}}, "Remote - USA", "", "location.none", true},
		{Criteria{Remote: true, RemoteRegions: []string{"Österreich"}}, "Remote (Austria)", "", "location.remote", false},
		{Criteria{}, "Berlin", "onsite", "location.any", false},
		{Criteria{Locations: []string{"Berlin"}}, "Remote - Germany", "remote", "location.none", true},
		// Places in other spellings and nearby (#598).
		{Criteria{Locations: []string{"München"}}, "Munich, Bavaria, Germany", "onsite", "location.city", false},
		{Criteria{Locations: []string{"Köln"}}, "Cologne", "hybrid", "location.city", false},
		{Criteria{Locations: []string{"Düsseldorf"}}, "Dusseldorf, DE", "", "location.city", false},
		{Criteria{Locations: []string{"Berlin"}}, "Potsdam, Brandenburg", "", "location.near", false},
		{Criteria{Locations: []string{"Berlin +10 km"}}, "Potsdam, Brandenburg", "", "location.none", true},
		{Criteria{Locations: []string{"Frankfurt am Main"}}, "Frankfurt (Oder)", "", "location.none", true},
		{Criteria{Locations: []string{"Frankfurt"}}, "Frankfurt am Main", "", "location.city", false},
	}
	for _, tt := range tests {
		r := NewMatcher(tt.c, nil).location(Prepare(Job{Location: tt.loc, Workplace: tt.wp}, nil))
		if r.Code != tt.code || r.Hard != tt.hard {
			t.Errorf("%q/%s: %+v, want %s", tt.loc, tt.wp, r, tt.code)
		}
	}
}

// What a user may do from home, for each combination of the regions they want or live in, their permit and what the posting
// says. The first is the case of the audit: a German address without a country, a permit for the EU, a job in the USA.
func TestRemoteReach(t *testing.T) {
	eu, de, none := []string{"EU"}, []string{"Germany"}, []string(nil)
	for _, c := range []struct {
		regions, permit []string
		loc             string
		code            string
		decision        Decision
	}{
		{de, eu, "Remote - USA", "location.permit", Skip},
		{de, eu, "USA", "location.permit", Skip},
		{de, eu, "Remote (US only)", "location.permit", Skip},
		{de, eu, "Remote, Anywhere in the USA", "location.permit", Skip},
		{de, eu, "Remote - Spain", "location.none", Skip},
		{de, eu, "Remote - Germany", "location.remote", Match},
		{de, eu, "Remote - Europe", "location.remote", Match},
		{de, eu, "Remote - USA; Remote - EMEA", "location.remote", Match},
		{de, eu, "Remote (CET)", "location.remote", Match},
		{de, eu, "Remote, worldwide", "location.remote", Match},
		{de, eu, "Remote", "location.remote_unknown", Maybe},
		{de, eu, "Remote - Springfield", "location.remote_unknown", Maybe},
		{de, eu, "", "location.remote_unknown", Maybe},
		{de, none, "Remote - USA", "location.none", Skip},
		{none, eu, "Remote - USA", "location.permit", Skip},
		{none, eu, "Remote - Spain", "location.remote", Match},
		{none, eu, "Remote - Switzerland", "location.remote", Match},
		{none, eu, "Remote", "location.remote_unknown", Maybe},
		{[]string{"USA"}, eu, "Remote - USA", "location.permit", Skip},
		{[]string{"Switzerland"}, []string{"Switzerland"}, "Remote - Germany", "location.permit", Skip},
		{[]string{"Switzerland"}, []string{"Switzerland"}, "Remote - EU", "location.permit", Skip},
		{[]string{"Switzerland"}, []string{"Switzerland"}, "Remote - DACH", "location.remote", Match},
		{none, none, "Remote - USA", "location.remote_home", Maybe},
		{none, none, "Remote - Germany", "location.remote_home", Maybe},
		{none, none, "Remote", "location.remote_home", Maybe},
		{none, none, "Remote, worldwide", "location.remote", Match},
	} {
		m := NewMatcher(Criteria{Titles: []string{"Go Developer"}, Skills: []string{"Go"}, YearsTotal: "4", Remote: true, RemoteRegions: c.regions, Permit: c.permit}, nil)
		r := m.Evaluate(Job{Title: "Go Developer", Description: "Go", Location: c.loc, Workplace: "remote"}, now)
		if !slices.ContainsFunc(r.Reasons, func(x Reason) bool { return x.Code == c.code }) || r.Decision != c.decision {
			t.Errorf("wants %v, may work in %v, %q: %s %+v, want %s %s", c.regions, c.permit, c.loc, r.Decision, r.Reasons, c.decision, c.code)
		}
	}
}

// On site, too, a job must be where the user may work, unless they want an employer to get them the permit.
func TestPermitOnSite(t *testing.T) {
	c := Criteria{Locations: []string{"Berlin", "London"}, Permit: []string{"EU"}}
	for loc, want := range map[string]string{"London, United Kingdom": "location.permit", "Berlin": "location.city", "London; Berlin": "location.city"} {
		if r := NewMatcher(c, nil).location(Prepare(Job{Location: loc, Workplace: "onsite"}, nil)); r.Code != want {
			t.Errorf("%s: %+v, want %s", loc, r, want)
		}
	}
	c.Sponsored = true
	if r := NewMatcher(c, nil).location(Prepare(Job{Location: "London, United Kingdom"}, nil)); r.Code != "location.city" {
		t.Errorf("with a sponsor: %+v", r)
	}
}

func TestLanguage(t *testing.T) {
	german := "Wir suchen dich für unser Team. Du hast Erfahrung mit Go und Kenntnisse in der Cloud."
	english := "We are looking for you to join our team with experience in Go and skills in the cloud."
	both := []Language{{"Deutsch", "Muttersprache"}, {"English", "C1"}}
	tests := []struct {
		langs []Language
		text  string
		code  string
	}{
		{both, german, "language.fit"},
		{both, english, "language.fit"},
		{[]Language{{"German", "native"}, {"English", "B1"}}, english, "language.missing"},
		{[]Language{{"English", ""}}, german, "language.missing"},
		{nil, german, "language.unknown"},
		{[]Language{{"Polnisch", "Muttersprache"}}, german, "language.unknown"},
		{[]Language{{"English", "A2"}}, english, "language.missing"},
		// A German posting that works in English is open to English speakers.
		{[]Language{{"English", "native"}, {"German", "B1"}}, german + " Englisch reicht, Deutsch ist ein Plus.", "language.fit"},
	}
	for _, tt := range tests {
		r := NewMatcher(Criteria{Languages: tt.langs}, nil).language(Prepare(Job{Description: tt.text}, nil).lang)
		if r.Code != tt.code {
			t.Errorf("%v %q: %+v, want %s", tt.langs, tt.text[:20], r, tt.code)
		}
	}
	if DetectLanguage(german) != "de" || DetectLanguage(english) != "en" || DetectLanguage("") != "en" {
		t.Error("DetectLanguage")
	}
}

func TestSalary(t *testing.T) {
	tests := []struct {
		text string
		top  int
	}{
		{"Gehalt: 60.000 - 80.000 € brutto", 80_000},
		{"€60k - 80k", 80_000},
		{"65,000 EUR per year", 65_000},
		{"bis zu 75 Tsd. EUR", 75_000},
		{"EUR 70.000,50", 70_000},
		{"4.500 € monatlich", 0},
		{"Team of 120 people since 2010", 0},
		{"99999999999999999999 €", 0},
	}
	for _, tt := range tests {
		if got := salaryTop(tt.text); got != tt.top {
			t.Errorf("salaryTop(%q) = %d, want %d", tt.text, got, tt.top)
		}
	}
	m := NewMatcher(Criteria{MinSalary: 70_000}, nil)
	if r := m.salary(salaryTop("50.000 - 60.000 €")); r.Code != "salary.below" || !r.Hard {
		t.Errorf("below: %+v", r)
	}
	if r := m.salary(salaryTop("bis 90.000 €")); r.Code != "salary.fit" {
		t.Errorf("fit: %+v", r)
	}
	if r := m.salary(salaryTop("Attractive salary")); r.Code != "" {
		t.Errorf("unknown: %+v", r)
	}
}

func TestRecency(t *testing.T) {
	day := 24 * time.Hour
	tests := []struct {
		j    Job
		code string
	}{
		{Job{Posted: now.Add(-day)}, "recency.new"},
		{Job{Posted: now.Add(-10 * day)}, "recency.recent"},
		{Job{FirstSeen: now.Add(-20 * day)}, "recency.month"},
		{Job{Posted: now.Add(-90 * day), FirstSeen: now}, "recency.old"},
		{Job{Posted: now, FirstSeen: now.Add(-40 * day)}, "recency.old"},
		{Job{}, ""},
	}
	for _, tt := range tests {
		if r := recency(tt.j, now); r.Code != tt.code {
			t.Errorf("%+v: %+v, want %s", tt.j, r, tt.code)
		}
	}
}

func TestEvaluateDecision(t *testing.T) {
	m := NewMatcher(Criteria{Titles: []string{"Backend Engineer"}, Locations: []string{"Berlin"}, Remote: true,
		RemoteRegions: []string{"Germany"}, Skills: []string{"Go", "PostgreSQL", "Kubernetes"}, YearsTotal: "6",
		Languages: []Language{{"English", "C1"}, {"Deutsch", "Muttersprache"}}, MinSalary: 60_000}, nil)
	desc := "We build our platform with Go, PostgreSQL and Kubernetes. Salary 70.000 - 85.000 €."
	tests := []struct {
		j    Job
		want Decision
	}{
		{Job{Title: "Senior Backend Engineer", Location: "Berlin, Germany", Workplace: "hybrid", Description: desc,
			Posted: now}, Match},
		{Job{Title: "Backend Engineer", Location: "Remote - Germany", Description: "We use Java and Spring with our team.",
			Posted: now.AddDate(0, -2, 0)}, Maybe},
		{Job{Title: "Senior Backend Engineer", Location: "Paris, France", Workplace: "onsite", Description: desc}, Skip},
		{Job{Title: "Marketing Lead", Location: "Berlin", Description: desc}, Skip},
	}
	for _, tt := range tests {
		r := m.Evaluate(tt.j, now)
		if r.Decision != tt.want || r.Score < 0 || r.Score > 100 {
			t.Errorf("%q: %s %d %+v, want %s", tt.j.Title, r.Decision, r.Score, r.Reasons, tt.want)
		}
	}
}

func TestSkillsFor(t *testing.T) {
	c := Criteria{Skills: []string{"Go", "Kubernetes"}}
	fit := SkillsFor(c, Job{Title: "Senior Go Developer",
		Description: "We need strong Go and Kubernetes experience. PostgreSQL and Docker are also required. Rust is a plus."})
	// Kubernetes brings Docker along.
	if !slices.Equal(fit.Have, []string{"Go", "Kubernetes", "Docker"}) {
		t.Errorf("Have = %v", fit.Have)
	}
	if !slices.Equal(fit.Missing, []string{"PostgreSQL"}) {
		t.Errorf("Missing = %v", fit.Missing)
	}
	// The points of a result add up to its score.
	r := NewMatcher(c, nil).Evaluate(Job{Title: "Go Developer", Description: "Go, Kubernetes"}, now)
	sum := 0
	for _, rs := range r.Reasons {
		sum += rs.Points
	}
	if sum != r.Score {
		t.Errorf("points %d, score %d: %+v", sum, r.Score, r.Reasons)
	}
}

func TestIsKnownRoleAndKnownSkills(t *testing.T) {
	for _, role := range []string{"Senior Platform Engineer", "Softwareentwicklerin (m/w/d)", "Backend Developer", "Scrum Master", "Data Analyst"} {
		if !IsKnownRole(role) {
			t.Errorf("IsKnownRole(%q) = false, want true", role)
		}
	}
	for _, nonRole := range []string{"", "Muster Cloud GmbH", "Beispiel AG", "Acme Inc.", "TU Berlin University", "Cloud Solutions"} {
		if IsKnownRole(nonRole) {
			t.Errorf("IsKnownRole(%q) = true, want false", nonRole)
		}
	}
	gotSkills := KnownSkills("Cloud: AWS, Docker, Kubernetes & PostgreSQL (not a known thing)")
	for _, want := range []string{"AWS", "Docker", "Kubernetes", "PostgreSQL"} {
		if !slices.Contains(gotSkills, want) {
			t.Errorf("KnownSkills missing %q in %v", want, gotSkills)
		}
	}
}

func FuzzEvaluate(f *testing.F) {
	f.Add("Senior Go Developer", "Remote - Germany", "Go, 80.000 €")
	m := NewMatcher(Criteria{Titles: []string{"go developer"}, Remote: true, RemoteRegions: []string{"eu"},
		Skills: []string{"Go"}, MinSalary: 50_000}, nil)
	f.Fuzz(func(t *testing.T, title, loc, desc string) {
		r := m.Evaluate(Job{Title: title, Location: loc, Description: desc}, now)
		if r.Score < 0 || r.Score > 100 {
			t.Fatalf("score %d", r.Score)
		}
	})
}

// Core parts say how much they could add, so a weak part reads "10 of 40" and not "+10" (#622); parts that scale
// the score carry no maximum.
func TestCoreReasonsCarryTheirMaximum(t *testing.T) {
	m := NewMatcher(Criteria{Titles: []string{"Go Developer"}, Skills: []string{"Go", "PostgreSQL"}, YearsTotal: "6"}, nil)
	r := m.Evaluate(Job{Title: "Senior Go Developer", Description: "Go and PostgreSQL", Location: "Berlin"}, time.Now())
	total := 0
	for _, rs := range r.Reasons {
		part, _, _ := strings.Cut(rs.Code, ".")
		switch part {
		case "title", "skills", "level", "similarity":
			if rs.Max <= 0 || rs.Points > rs.Max {
				t.Errorf("%s: %d of %d", rs.Code, rs.Points, rs.Max)
			}
			total += rs.Max
		default:
			if rs.Max != 0 {
				t.Errorf("%s scales the score but has a maximum %d", rs.Code, rs.Max)
			}
		}
	}
	if total != 100 {
		t.Errorf("core maxima add up to %d, want 100", total)
	}
}

func TestManagersAndBareTitles(t *testing.T) {
	now := time.Now()
	german := []Language{{Name: "German", Level: "native"}}
	engineer := NewMatcher(Criteria{Titles: []string{"Platform Engineer", "Systemadministrator"}, Languages: german}, nil)
	code := func(m *Matcher, title, text, kind string) string {
		for _, r := range m.Evaluate(Job{Title: title, Description: text, Location: "Berlin"}, now).Reasons {
			if strings.HasPrefix(r.Code, kind) {
				return r.Code
			}
		}
		return ""
	}
	if got := code(engineer, "Engineering Manager, Platform Engineer Team", "", "title."); got != "title.leads" {
		t.Errorf("a manager's job for an engineer: %s", got)
	}
	if got := code(NewMatcher(Criteria{Titles: []string{"Engineering Manager"}}, nil), "Engineering Manager", "", "title."); got != "title.exact" {
		t.Errorf("a manager's job for a manager: %s", got)
	}
	if got := code(NewMatcher(Criteria{Titles: []string{"Frontend Engineer"}}, nil), "Senior Front-End Engineer", "", "title."); got != "title.exact" {
		t.Errorf("front-end: %s", got)
	}
	// Without a description the language is what the title shows, or unknown, never a reason to leave the job out.
	for title, want := range map[string]string{"IT-Systemadministrator (m/w/d)": "language.fit", "Systemadministrator": "language.unknown", "Systemadministrator for the team in the office": "language.missing"} {
		if got := code(engineer, title, "", "language."); got != want {
			t.Errorf("%s: %s, want %s", title, got, want)
		}
	}
}
