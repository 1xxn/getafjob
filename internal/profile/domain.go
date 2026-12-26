// Package profile holds what a user tells getafjob about themselves: the applicant profile, search preferences,
// documents, answers and text blocks. Personal content is stored sealed with the user's data key.
package profile

import (
	"net/mail"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/1xxn/getafjob/internal/platform/jobkind"
)

// Profile is the applicant profile; empty fields are unknown (the planner asks instead of guessing).
type Profile struct {
	Personal       Personal   `json:"personal"`
	Work           Work       `json:"work"`
	Summary        string     `json:"summary,omitempty"`
	Skills         []string   `json:"skills,omitempty"`
	Languages      []Language `json:"languages,omitempty"`
	Certifications []string   `json:"certifications,omitempty"`
	Statements     Statements `json:"statements"`
	// Settled: the user confirmed that they have not done what neither the profile nor the stations name. Only then an
	// absent skill, tool, industry, activity or certificate means no.
	Settled bool `json:"all_named,omitempty"`
	// SkillYears are full years of work with a skill whose time the stations do not show, by the name of the skill.
	SkillYears map[string]int `json:"skill_years,omitempty"`
	Stories    []Story        `json:"stories,omitempty"`
}

// Statements are general answers the user gives once for all employers. Each has a small set of values
// (StatementValues); empty means that the user wants to be asked.
type Statements struct {
	// Relatives: none means that no relative, partner or close friend works for an employer they apply to or for one
	// of its business partners.
	Relatives string `json:"relatives,omitempty"`
	// PublicOffice: none means that neither they nor a close relative holds a public office or works for a public
	// authority or a state-owned company, or did in the last five years.
	PublicOffice string `json:"public_office,omitempty"`
	// Restrictions: none means that no non-compete or other agreement limits a new job.
	Restrictions string `json:"restrictions,omitempty"`
	// SideJobs: none means that no second job, business or board seat goes on beside a new job.
	SideJobs string `json:"side_jobs,omitempty"`
	// Recording: whether interviews may be recorded (sound and picture) or transcribed by a notetaker.
	Recording string `json:"recording,omitempty"`
	// Checks: agree means yes to background, reference and criminal record checks before a contract.
	Checks string `json:"checks,omitempty"`
	// WorkingTime and Contract are the kinds of employment they look for.
	WorkingTime string `json:"working_time,omitempty"`
	Contract    string `json:"contract,omitempty"`
	// Clearance: none means that they hold no security clearance.
	Clearance string `json:"clearance,omitempty"`
	// Military: whether compulsory service is done or does not apply to them.
	Military string `json:"military,omitempty"`
	// InterviewRules: agree means that they follow what an employer asks for interviews, such as no AI tools and no
	// recording.
	InterviewRules string `json:"interview_rules,omitempty"`
	// Ties: none means that they have had nothing to do with an employer before they apply: no application or interview,
	// nobody they know there, and as far as they know neither they nor their employer are its customer, partner or
	// supplier.
	Ties string `json:"ties,omitempty"`
}

// StatementValues are the values each statement may have, by its fact key, besides empty.
var StatementValues = map[string][]string{
	"statement.relatives":     {"none"},
	"statement.public_office": {"none"},
	"statement.restrictions":  {"none"},
	"statement.side_jobs":     {"none"},
	"statement.recording":     {"yes", "no"},
	"statement.checks":        {"agree"},
	"statement.working_time":  {"full_time", "part_time", "either"},
	"statement.contract":      {"permanent", "freelance", "either"},
	"statement.clearance":     {"none"},
	"statement.military":      {"done", "not_applicable"},

	"statement.interview_rules": {"agree"},
	"statement.ties":            {"none"},
}

// field addresses a statement by its fact key.
func (s *Statements) field(key string) *string {
	switch key {
	case "statement.relatives":
		return &s.Relatives
	case "statement.public_office":
		return &s.PublicOffice
	case "statement.restrictions":
		return &s.Restrictions
	case "statement.side_jobs":
		return &s.SideJobs
	case "statement.recording":
		return &s.Recording
	case "statement.checks":
		return &s.Checks
	case "statement.working_time":
		return &s.WorkingTime
	case "statement.contract":
		return &s.Contract
	case "statement.clearance":
		return &s.Clearance
	case "statement.military":
		return &s.Military
	case "statement.interview_rules":
		return &s.InterviewRules
	case "statement.ties":
		return &s.Ties
	}
	return nil
}

// Personal holds contact data.
type Personal struct {
	FirstName  string `json:"first_name,omitempty"`
	LastName   string `json:"last_name,omitempty"`
	Email      string `json:"email,omitempty"`
	Phone      string `json:"phone,omitempty"`
	Street     string `json:"street,omitempty"`
	PostalCode string `json:"postal_code,omitempty"`
	City       string `json:"city,omitempty"`
	Country    string `json:"country,omitempty"`
	LinkedIn   string `json:"linkedin,omitempty"`
	GitHub     string `json:"github,omitempty"`
	Website    string `json:"website,omitempty"`
	Pronouns   string `json:"pronouns,omitempty"`
	// Asked by some forms, never needed to apply: empty until the user gives them.
	Salutation  string `json:"salutation,omitempty"` // mr or ms
	BirthDate   string `json:"birth_date,omitempty"` // YYYY-MM-DD
	Nationality string `json:"nationality,omitempty"`
}

// Work holds the facts application forms ask about.
type Work struct {
	CurrentTitle       string `json:"current_title,omitempty"`
	CurrentEmployer    string `json:"current_employer,omitempty"`
	YearsTotal         string `json:"years_total,omitempty"`
	YearsRelevant      string `json:"years_relevant,omitempty"`
	NoticePeriod       string `json:"notice_period,omitempty"`
	EarliestStart      string `json:"earliest_start,omitempty"`
	SalaryExpectation  string `json:"salary_expectation,omitempty"` // yearly gross in EUR, as typed
	WorkAuthorizedEU   Tri    `json:"work_authorized_eu"`
	NeedsSponsorship   Tri    `json:"needs_sponsorship"`
	WillingToRelocate  Tri    `json:"willing_to_relocate"`
	DriversLicense     string `json:"drivers_license,omitempty"`
	WorkplacePreferred string `json:"workplace_preferred,omitempty"` // free text, e.g. "Remote in Germany"
	// WorkCountries are where the user may work without a visa: "EU" (with EEA and Switzerland) or country names. Once
	// given, every other country means no; empty means never answered.
	WorkCountries []string `json:"work_countries,omitempty"`
	OfficeDays    string   `json:"office_days,omitempty"` // most days a week in an office, 0 to 5
	Travel        string   `json:"travel,omitempty"`      // most travel in percent, 0 to 100
	HeardFrom     string   `json:"heard_from,omitempty"`  // answer to "how did you hear about us"
	// AIUse is how they use AI tools at work (AIUses); the tools themselves are skills.
	AIUse           string `json:"ai_use,omitempty"`
	OperatingSystem string `json:"operating_system,omitempty"` // the one they mostly work with (OperatingSystems)
}

// AIUses are the ways to use AI tools at work, from not at all to building one's own automations with them.
var AIUses = []string{"none", "sometimes", "daily", "builder"}

// OperatingSystems are the values of Work.OperatingSystem.
var OperatingSystems = []string{"linux", "macos", "windows"}

// MayWork returns where the user may work without a visa and whether they said so.
func (w Work) MayWork() (places []string, known bool) {
	switch {
	case len(w.WorkCountries) > 0:
		return w.WorkCountries, true
	case w.WorkAuthorizedEU == Yes:
		return []string{"EU"}, true
	}
	return nil, false
}

// Language is a language with a level (e.g. "German", "native" or "C1").
type Language struct {
	Name  string `json:"name"`
	Level string `json:"level"`
}

// Preferences steer search and matching; they hold no contact data and stay readable for the crawler.
type Preferences struct {
	Titles          []string `json:"titles,omitempty"`         // wanted job titles and keywords
	ExcludeTitles   []string `json:"exclude_titles,omitempty"` // titles with these words are skipped
	Locations       []string `json:"locations,omitempty"`      // places for on-site or hybrid work
	Remote          bool     `json:"remote"`
	RemoteRegions   []string `json:"remote_regions,omitempty"` // e.g. Germany, EU
	MinSalary       int      `json:"min_salary,omitempty"`     // yearly gross in EUR, 0: none
	CoverLetterLang string   `json:"cover_letter_lang,omitempty"`
	Diversity       string   `json:"diversity,omitempty"` // decline or answer
	TalentPool      bool     `json:"talent_pool"`
	NotKinds        []string `json:"not_kinds,omitempty"` // sorts of employers and duties to leave out (jobkind.Kind)
	Language        string   `json:"language,omitempty"`  // de or en: only postings in this language
}

// Limits of the schema.
const (
	maxShort    = 200
	maxLong     = 5000
	maxItems    = 100
	maxSalary   = 10_000_000
	maxListItem = 120
)

// FieldError names an invalid field and an i18n code (profile.error.*).
type FieldError struct {
	Field string
	Code  string
}

var (
	phoneRx  = regexp.MustCompile(`^\+?[0-9 ()./-]{5,30}$`)
	postalRx = regexp.MustCompile(`^[A-Za-z0-9 -]{2,12}$`)
)

type checker struct{ errs []FieldError }

func (c *checker) add(field, code string) {
	c.errs = append(c.errs, FieldError{Field: field, Code: code})
}

func (c *checker) text(field, v string, limit int) {
	switch {
	case !utf8.ValidString(v):
		c.add(field, "profile.error.invalid")
	case utf8.RuneCountInString(v) > limit:
		c.add(field, "profile.error.too_long")
	case strings.ContainsAny(v, "\x00"):
		c.add(field, "profile.error.invalid")
	}
}

// oneOf accepts an empty value or one of the given.
func (c *checker) oneOf(field, v string, values ...string) {
	if v != "" && !slices.Contains(values, v) {
		c.add(field, "profile.error.invalid")
	}
}

func (c *checker) list(field string, vs []string) {
	if len(vs) > maxItems {
		c.add(field, "profile.error.too_many")
		return
	}
	for _, v := range vs {
		c.text(field, v, maxListItem)
	}
}

func (c *checker) url(field, v string) {
	c.text(field, v, maxShort)
	if low := strings.ToLower(v); v != "" && !strings.HasPrefix(low, "https://") && !strings.HasPrefix(low, "http://") {
		c.add(field, "profile.error.url")
	}
}

// Validate checks the profile against the schema; it returns every problem, not just the first.
func (p Profile) Validate() []FieldError {
	var c checker
	pe := p.Personal
	for f, v := range map[string]string{
		"first_name": pe.FirstName, "last_name": pe.LastName, "street": pe.Street, "city": pe.City,
		"country": pe.Country, "pronouns": pe.Pronouns,
	} {
		c.text(f, v, maxShort)
	}
	if pe.Email != "" {
		if a, err := mail.ParseAddress(pe.Email); err != nil || a.Address != pe.Email || a.Name != "" {
			c.add("email", "profile.error.email")
		}
		c.text("email", pe.Email, 254)
	}
	if pe.Phone != "" && !phoneRx.MatchString(pe.Phone) {
		c.add("phone", "profile.error.phone")
	}
	if pe.PostalCode != "" && !postalRx.MatchString(pe.PostalCode) {
		c.add("postal_code", "profile.error.invalid")
	}
	c.url("linkedin", pe.LinkedIn)
	c.url("github", pe.GitHub)
	c.url("website", pe.Website)
	w := p.Work
	for f, v := range map[string]string{
		"current_title": w.CurrentTitle, "current_employer": w.CurrentEmployer, "years_total": w.YearsTotal,
		"years_relevant": w.YearsRelevant, "notice_period": w.NoticePeriod, "earliest_start": w.EarliestStart,
		"salary_expectation": w.SalaryExpectation, "drivers_license": w.DriversLicense,
		"workplace_preferred": w.WorkplacePreferred, "heard_from": w.HeardFrom, "nationality": pe.Nationality,
	} {
		c.text(f, v, maxShort)
	}
	c.oneOf("salutation", pe.Salutation, "mr", "ms")
	c.oneOf("office_days", w.OfficeDays, "0", "1", "2", "3", "4", "5")
	if n, err := strconv.Atoi(w.Travel); w.Travel != "" && (err != nil || n < 0 || n > 100 || strconv.Itoa(n) != w.Travel) {
		c.add("travel", "profile.error.invalid")
	}
	c.oneOf("ai_use", w.AIUse, AIUses...)
	c.oneOf("operating_system", w.OperatingSystem, OperatingSystems...)
	if pe.BirthDate != "" {
		if d, err := time.Parse(time.DateOnly, pe.BirthDate); err != nil || d.Year() < 1900 || d.After(time.Now()) {
			c.add("birth_date", "profile.error.invalid")
		}
	}
	c.list("work_countries", w.WorkCountries)
	for key, values := range StatementValues {
		c.oneOf(strings.TrimPrefix(key, "statement."), *p.Statements.field(key), values...)
	}
	c.text("summary", p.Summary, maxLong)
	c.list("skills", p.Skills)
	c.list("certifications", p.Certifications)
	if len(p.SkillYears) > maxItems {
		c.add("skill_years", "profile.error.too_many")
	}
	for name, n := range p.SkillYears {
		c.text("skill_years", name, maxListItem)
		if n < 0 || n > 60 || strings.TrimSpace(name) == "" {
			c.add("skill_years", "profile.error.invalid")
		}
	}
	c.stories(p.Stories)
	if len(p.Languages) > 30 {
		c.add("languages", "profile.error.too_many")
	}
	for _, l := range p.Languages {
		c.text("languages", l.Name, maxListItem)
		c.text("languages", l.Level, maxListItem)
		if strings.TrimSpace(l.Name) == "" {
			c.add("languages", "profile.error.required")
		}
	}
	return c.errs
}

// Missing lists the fields most forms need that are still empty, in the order of the profile form (the assistant
// asks for them, the profile page links to them).
func (p Profile) Missing() []string {
	var out []string
	for _, f := range []struct{ key, v string }{
		{"first_name", p.Personal.FirstName}, {"last_name", p.Personal.LastName}, {"email", p.Personal.Email},
		{"phone", p.Personal.Phone}, {"city", p.Personal.City}, {"country", p.Personal.Country}, {"years_total", p.Work.YearsTotal},
		{"notice_period", p.Work.NoticePeriod}, {"earliest_start", p.Work.EarliestStart},
		{"salary_expectation", p.Work.SalaryExpectation},
	} {
		if strings.TrimSpace(f.v) == "" {
			out = append(out, f.key)
		}
	}
	return out
}

// Validate checks the preferences.
func (p Preferences) Validate() []FieldError {
	var c checker
	c.list("titles", p.Titles)
	c.list("exclude_titles", p.ExcludeTitles)
	c.list("locations", p.Locations)
	c.list("remote_regions", p.RemoteRegions)
	if p.MinSalary < 0 || p.MinSalary > maxSalary {
		c.add("min_salary", "profile.error.invalid")
	}
	if p.CoverLetterLang != "" && p.CoverLetterLang != "auto" && p.CoverLetterLang != "en" && p.CoverLetterLang != "de" {
		c.add("cover_letter_lang", "profile.error.invalid")
	}
	for _, k := range p.NotKinds {
		if !slices.Contains(jobkind.Kinds, jobkind.Kind(k)) {
			c.add("not_kinds", "profile.error.invalid")
			break
		}
	}
	c.oneOf("language", p.Language, "de", "en")
	if p.Diversity != "" && p.Diversity != "decline" && p.Diversity != "answer" {
		c.add("diversity", "profile.error.invalid")
	}
	return c.errs
}

// Lines splits a textarea into trimmed, non-empty, unique lines (also accepts commas).
func Lines(s string) []string {
	var out []string
	seen := map[string]bool{}
	for _, l := range strings.FieldsFunc(s, func(r rune) bool { return r == '\n' || r == ',' || r == ';' }) {
		l = strings.Join(strings.Fields(l), " ")
		if l == "" || seen[strings.ToLower(l)] {
			continue
		}
		seen[strings.ToLower(l)] = true
		out = append(out, l)
	}
	return out
}

// WebURL adds https:// to a bare link ("linkedin.com/in/max" → "https://linkedin.com/in/max").
func WebURL(v string) string {
	v = strings.TrimSpace(v)
	low := strings.ToLower(v)
	if v == "" || strings.HasPrefix(low, "https://") || strings.HasPrefix(low, "http://") {
		return v
	}
	return "https://" + strings.TrimLeft(v, "/")
}

// fields addresses the profile's text and yes/no facts by the keys the planner uses ("personal.city",
// "work.years_total"); a yes/no fact has b set.
func (p *Profile) fields(key string) (s *string, b *Tri) {
	if v := p.Statements.field(key); v != nil {
		return v, nil
	}
	pe, w := &p.Personal, &p.Work
	switch key {
	case "personal.first_name":
		return &pe.FirstName, nil
	case "personal.last_name":
		return &pe.LastName, nil
	case "personal.email":
		return &pe.Email, nil
	case "personal.phone":
		return &pe.Phone, nil
	case "personal.street":
		return &pe.Street, nil
	case "personal.postal_code":
		return &pe.PostalCode, nil
	case "personal.city":
		return &pe.City, nil
	case "personal.country":
		return &pe.Country, nil
	case "personal.linkedin":
		return &pe.LinkedIn, nil
	case "personal.github":
		return &pe.GitHub, nil
	case "personal.website":
		return &pe.Website, nil
	case "personal.pronouns":
		return &pe.Pronouns, nil
	case "work.current_title":
		return &w.CurrentTitle, nil
	case "work.current_employer":
		return &w.CurrentEmployer, nil
	case "work.years_total":
		return &w.YearsTotal, nil
	case "work.years_relevant":
		return &w.YearsRelevant, nil
	case "work.notice_period":
		return &w.NoticePeriod, nil
	case "work.earliest_start":
		return &w.EarliestStart, nil
	case "work.salary_expectation":
		return &w.SalaryExpectation, nil
	case "work.drivers_license":
		return &w.DriversLicense, nil
	case "work.workplace_preferred":
		return &w.WorkplacePreferred, nil
	case "personal.salutation":
		return &pe.Salutation, nil
	case "personal.birth_date":
		return &pe.BirthDate, nil
	case "personal.nationality":
		return &pe.Nationality, nil
	case "work.office_days":
		return &w.OfficeDays, nil
	case "work.travel":
		return &w.Travel, nil
	case "work.heard_from":
		return &w.HeardFrom, nil
	case "work.ai_use":
		return &w.AIUse, nil
	case "work.operating_system":
		return &w.OperatingSystem, nil
	case "work.work_authorized_eu":
		return nil, &w.WorkAuthorizedEU
	case "work.needs_sponsorship":
		return nil, &w.NeedsSponsorship
	case "work.willing_to_relocate":
		return nil, &w.WillingToRelocate
	}
	return nil, nil
}

// Fact returns a text or yes/no fact ("true", "false" or "" when not answered) by its planner key; yesNo reports a
// yes/no fact and ok a known key.
func (p Profile) Fact(key string) (v string, yesNo, ok bool) {
	s, b := p.fields(key)
	switch {
	case s != nil:
		return *s, false, true
	case b != nil:
		return b.Fact(), true, true
	}
	return "", false, false
}

// SetFact changes a fact by its planner key; a yes/no fact takes "true" or "false". It reports whether the key and
// value fit; the caller validates the profile as a whole.
func (p *Profile) SetFact(key, value string) bool {
	s, b := p.fields(key)
	switch {
	case s != nil:
		*s = strings.TrimSpace(value)
		return true
	case b != nil && (value == "true" || value == "false"):
		*b = map[string]Tri{"true": Yes, "false": No}[value]
		return true
	}
	return false
}
