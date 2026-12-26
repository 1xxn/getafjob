package cvimport

import (
	"fmt"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/1xxn/getafjob/internal/platform/career"
	"github.com/1xxn/getafjob/internal/platform/places"
	"github.com/1xxn/getafjob/internal/platform/vocab"
	"github.com/1xxn/getafjob/internal/profile"
)

// ParsedCV is what the reader found in a CV: the flat profile, the stations, the skills with their evidence, and how
// sure it is of each part. Nothing in it is made up: a doubtful value is marked in Fields, not hidden.
type ParsedCV struct {
	Profile     profile.Profile
	Experiences []profile.WorkExperience
	Educations  []profile.EducationStation
	Skills      []Skill
	Language    string // of the CV: de or en
	Fields      []Field
}

// State says how far a value can be trusted.
type State string

// States of a field.
const (
	Sure    State = "sure"
	Unsure  State = "unsure"
	Missing State = "missing"
)

// Reasons for an unsure or missing field.
const (
	ReasonNotFound  = "not_found"  // the CV says nothing about it
	ReasonNameSplit = "name_split" // where the last name begins is a guess
	ReasonGuessed   = "guessed"    // taken from its place in the text, not from its words
	ReasonNoDate    = "no_date"    // a station without a date
	ReasonNoEnd     = "no_end"     // a range without a readable end
	ReasonWording   = "wording"    // a level in words that people use differently
	ReasonNoLevel   = "no_level"   // a language without a level
	ReasonPartial   = "incomplete" // the total leaves out stations without dates
	ReasonShort     = "under_a_year"
)

// Field is the state of one value. Keys are those of the profile form ("email", "city"), and for lists the place in
// them: "experience.0.title", "experience.0.company", "experience.0.dates", "education.0.degree",
// "education.0.institution", "education.0.dates", "languages.0.level".
type Field struct {
	Key    string
	State  State
	Reason string
}

// Field returns the state of a value; what the reader does not know is missing.
func (c ParsedCV) Field(key string) Field {
	for _, f := range c.Fields {
		if f.Key == key {
			return f
		}
	}
	return Field{Key: key, State: Missing, Reason: ReasonNotFound}
}

// Open lists what the user should look at: unsure and missing fields.
func (c ParsedCV) Open() []Field {
	var out []Field
	for _, f := range c.Fields {
		if f.State != Sure {
			out = append(out, f)
		}
	}
	return out
}

// reader collects the result.
type reader struct {
	now          time.Time
	out          ParsedCV
	nameSure     bool
	placeSure    bool
	countryGuess bool
	yearsStated  bool
	languageSure []bool
	skillAt      map[string]int
	workFields   []Field
	eduFields    []Field
}

// ParseAll reads a CV from plain text. ParseLayout reads more from the file itself.
func ParseAll(text string) ParsedCV { return ParseLayout(plainLayout(text)) }

// ParseLayout reads a CV from the lines of a document.
func ParseLayout(l Layout) ParsedCV { return parse(l, time.Now()) }

func parse(l Layout, now time.Time) ParsedCV {
	r := &reader{now: now, skillAt: map[string]int{}}
	l.Lines = bounded(l.Lines)
	if !l.Whole {
		l.Lines = unwrap(l.Lines)
	}
	r.out.Language = languageOf(l)
	bs := blocks(l)
	if len(bs) == 0 {
		r.states()
		return r.out
	}
	for i := range bs { // a "career summary" may be either
		if bs[i].sec == secSummary && len(splitEntries(bs[i].lines, false, false)) >= 2 {
			bs[i].sec = secExperience
		}
	}
	r.contact(l, bs)
	headed := slices.ContainsFunc(bs, func(b block) bool {
		return len(b.lines) > 0 && (b.sec == secExperience || b.sec == secEducation || b.sec == secProjects)
	})
	worked := slices.ContainsFunc(bs, func(b block) bool { return len(b.lines) > 0 && (b.sec == secExperience || b.sec == secProjects) })
	for _, b := range bs {
		switch b.sec {
		case "":
			if !headed || !worked && sectionByContent(b.lines) == secExperience {
				r.mixed(b.lines, l.Whole)
			}
		case secSummary:
			if r.out.Profile.Summary == "" {
				r.out.Profile.Summary = paragraph(b.lines, l.Whole)
			}
		case secExperience:
			r.work(b.lines, l.Whole)
		case secEducation:
			r.educationOf(splitEntries(b.lines, false, true))
		case secSkills:
			r.skillsOf(b.lines, l.Whole)
		case secLanguages:
			r.languagesOf(b.lines)
		case secCertificates:
			r.certificatesOf(b.lines, l.Whole)
		case secContact:
			for _, line := range b.lines { // tables of personal data often name the languages, too
				if label, value, ok := strings.Cut(strings.Join(cellTexts(line), ": "), ": "); ok && labelSection(strings.TrimSuffix(label, ":")) == secLanguages {
					r.skillLine(strings.TrimSuffix(label, ":"), value)
				}
			}
		}
	}
	if headed && len(bs[0].lines) > 0 && bs[0].sec == "" {
		for _, line := range bs[0].lines { // a table at the top without a heading
			if len(line.Cells) == 2 && labelSection(line.Cells[0].String()) == secLanguages {
				r.skillLine(line.Cells[0].String(), line.Cells[1].String())
			}
		}
	}
	for _, b := range bs { // after the employment: projects count only beside it
		if b.sec == secProjects && !privateRx.MatchString(b.title) {
			r.projects(b.lines, l.Whole)
		}
	}
	r.finish()
	return r.out
}

// bounded drops what no CV has, so that a hostile file cannot keep the parser busy.
func bounded(ls []Line) []Line {
	const maxLine, maxAll = 4000, 300_000
	all := 0
	for i, l := range ls {
		n := 0
		for _, c := range l.Cells {
			for _, r := range c {
				n += len(r.Text)
			}
		}
		if n > maxLine {
			ls = slices.Clone(ls)
			ls[i].Cells = []Cell{{{Text: cut(l.String(), maxLine)}}}
			n = maxLine
		}
		if all += n; i >= maxLines || all > maxAll {
			return ls[:i]
		}
	}
	return ls
}

var privateRx = regexp.MustCompile(`(?i)personal|private?|side|eigene|open source|hobby|studien|university|academic`)

// languageOf tells German from English by the small words.
func languageOf(l Layout) string {
	de, en := 0, 0
	for _, line := range l.Lines {
		for _, w := range strings.Fields(strings.ToLower(line.String())) {
			switch strings.Trim(w, ".,:;()") {
			case "und", "der", "die", "das", "von", "für", "mit", "im", "bei", "zur", "zum", "seit", "heute", "bis", "kenntnisse", "sprachen", "ausbildung", "berufserfahrung", "deutsch", "englisch", "eines", "einer":
				de++
			case "and", "the", "of", "for", "with", "at", "to", "from", "by", "on", "present", "skills", "languages", "education", "experience", "english", "german", "a", "that":
				en++
			}
		}
	}
	if de > en {
		return "de"
	}
	return "en"
}

func paragraph(ls []textLine, whole bool) string {
	out := ""
	for _, l := range ls {
		if contactLike(l.text) {
			continue
		}
		switch {
		case out == "":
			out = l.text
		case whole:
			out += " " + l.text
		default:
			out = joinText(out, l.text)
		}
	}
	return cut(strings.Join(strings.Fields(out), " "), 1500)
}

// sinceRx is a station told as a sentence: "Seit 1. Oktober 2015 arbeite ich als X bei der Y in Z."
var sinceRx = regexp.MustCompile(`(?i)^(?:arbeite ich|bin ich|i have (?:been )?work(?:ed|ing)|i(?: am|'m)? work(?:ing)?|i have been|i am)\s+(?:(?:beschäftigt|tätig|angestellt|employed)\s+)?(?:als|as)?\s*(?:an?\s+)?(.+?)\s+(?:beim?(?:\s+(?:der|dem|den))?|at|for|with)\s+(.+?)(?:\s+in\s+(\p{L}[\p{L} ]+?))?(?:\s+(?:tätig|beschäftigt|angestellt))?\.?$`)

func (r *reader) work(ls []textLine, whole bool) {
	entries := splitEntries(ls, false, false)
	r.stations(entries, whole)
}

// stations makes work stations of entries; those that name a degree go to the education.
func (r *reader) stations(entries []entry, whole bool) {
	var study []entry
	entries = slices.DeleteFunc(entries, func(e entry) bool {
		if e.isEducation() {
			study = append(study, e)
			return true
		}
		return false
	})
	for i := range entries {
		e := &entries[i]
		if len(e.head) > 0 && e.date.current {
			if m := sinceRx.FindStringSubmatch(strings.Trim(e.head[0].text, dateTrim+"\x00")); m != nil {
				e.labels["title"], e.labels["org"], e.labels["place"] = m[1], m[2], m[3]
				e.head = e.head[1:]
				e.makePieces()
			}
		}
	}
	assign(entries, workScore)
	var group *entry // a company with its whole time, roles below it
	prevLead, prevOrg, prevPlace, prevSure := 0, "", "", false
	for i := range entries {
		e := &entries[i]
		title, org, place := e.got[labelTitle], e.got[labelOrg], e.got[labelPlace]
		if len(e.body) == 0 && org != "" && roleScore(title) < 3 && i+1 < len(entries) && within(entries[i+1].date, e.date) &&
			(entries[i+1].got[labelOrg] == "" || !entries[i+1].sure[labelOrg]) && roleScore(entries[i+1].headText()) >= 3 {
			group = e
			continue
		}
		orgSure := e.sure[labelOrg]
		if group != nil && !within(e.date, group.date) {
			group = nil
		}
		switch {
		case group != nil && (org == "" || !orgSure):
			if org != "" && place == "" && placeScore(org) < 1 && title != "" {
				title += ", " + org // a department
			}
			org, orgSure = group.got[labelOrg], group.sure[labelOrg]
			if place == "" {
				place = group.got[labelPlace]
			}
		case org == "" && prevOrg != "" && e.lead < prevLead:
			org, orgSure = prevOrg, prevSure
			if place == "" {
				place = prevPlace
			}
		default:
			prevLead, prevOrg, prevPlace, prevSure = e.lead, org, place, orgSure
		}
		r.addWork(e, title, org, place, orgSure, whole)
	}
	if len(study) > 0 {
		r.educationOf(study)
	}
}

func (e *entry) headText() string {
	parts := make([]string, len(e.head))
	for i, l := range e.head {
		parts[i] = l.text
	}
	return strings.Join(parts, " ")
}

func (e *entry) isEducation() bool {
	degree, school, role := false, false, false
	for _, p := range e.pieces {
		d := degreeScore(p.text)
		degree = degree || d >= 5
		school = school || schoolRx.MatchString(p.text)
		role = role || roleScore(p.text) >= 3 && d < 3
	}
	return degree && (school || !role)
}

// within reports whether a lies in the time of b.
func within(a, b dateExpr) bool {
	if a.start == "" || b.start == "" || a.start < b.start && !strings.HasPrefix(a.start, b.start) && !strings.HasPrefix(b.start, a.start) {
		return false
	}
	if b.current {
		return true
	}
	return !a.current && (a.end <= b.end || strings.HasPrefix(a.end, b.end))
}

func (r *reader) addWork(e *entry, title, org, place string, orgSure, whole bool) {
	title, org = cut(tidyCaps(title), 200), cut(tidyCaps(org), 200)
	workplace := ""
	head := e.headText() + " " + place
	switch {
	case remoteRx.MatchString(head):
		workplace = profile.WorkplaceRemote
	case hybridRx.MatchString(head):
		workplace = profile.WorkplaceHybrid
	case onsiteRx.MatchString(head):
		workplace = profile.WorkplaceOnsite
	}
	clean := func(s string) string {
		return strings.Trim(genderRx.ReplaceAllString(workplaceRx.ReplaceAllString(s, ""), ""), " ,;|")
	}
	title, org, place = clean(title), clean(org), clean(place)
	if standortRx.MatchString(place) && remoteRx.MatchString(place) {
		place = ""
	}
	if title == "" && org == "" || len(r.out.Experiences) >= profile.MaxStations {
		return
	}
	items, tech := e.texts(whole)
	n := len(r.out.Experiences)
	w := profile.WorkExperience{Company: org, Title: title, Location: cut(place, 200), WorkplaceType: workplace, StartDate: e.date.start, EndDate: e.date.end,
		IsCurrent: e.date.current, DescriptionBullets: items[:min(len(items), 50)], SortOrder: n}
	r.out.Experiences = append(r.out.Experiences, w)
	key := fmt.Sprintf("experience.%d.", n)
	r.workFields = append(r.workFields, stateOf(key+"title", title, e.sure[labelTitle], ReasonGuessed), stateOf(key+"company", org, orgSure, ReasonGuessed), dateState(key+"dates", e.date))
	evidence := func(name string) {
		r.addSkill(name, func(s *Skill) {
			if !slices.Contains(s.Stations, n) {
				s.Stations = append(s.Stations, n)
			}
		})
	}
	for _, t := range tech {
		for _, it := range skillsIn(t) {
			evidence(it.name)
		}
	}
	for _, s := range append([]string{title}, items...) {
		for _, t := range techIn(s) {
			evidence(t)
		}
	}
}

func stateOf(key, value string, sure bool, reason string) Field {
	switch {
	case value == "":
		return Field{key, Missing, ReasonNotFound}
	case !sure:
		return Field{key, Unsure, reason}
	}
	return Field{Key: key, State: Sure}
}

func dateState(key string, d dateExpr) Field {
	switch {
	case d.start == "" && d.end == "":
		return Field{key, Missing, ReasonNoDate}
	case d.end == "" && !d.open:
		return Field{key, Unsure, ReasonNoEnd}
	}
	return Field{Key: key, State: Sure}
}

func (r *reader) addEducation(s profile.EducationStation, degreeSure, schoolSure bool) {
	n := len(r.out.Educations)
	if n >= profile.MaxStations {
		return
	}
	s.SortOrder = n
	r.out.Educations = append(r.out.Educations, s)
	key := fmt.Sprintf("education.%d.", n)
	r.eduFields = append(r.eduFields, stateOf(key+"degree", s.Degree, degreeSure, ReasonGuessed), stateOf(key+"institution", s.Institution, schoolSure, ReasonGuessed),
		dateState(key+"dates", dateExpr{start: s.StartDate, end: s.EndDate, current: s.IsCurrent, open: s.IsCurrent}))
}

// projects adds the projects of a freelancer as stations: with a role and a time that no employment covers.
func (r *reader) projects(ls []textLine, whole bool) {
	entries := splitEntries(ls, false, false)
	employed := slices.Clone(r.out.Experiences)
	entries = slices.DeleteFunc(entries, func(e entry) bool {
		if e.date.single || e.labels["title"] == "" && roleScore(e.headText()) < 3 {
			return true
		}
		return slices.ContainsFunc(employed, func(w profile.WorkExperience) bool {
			return within(e.date, dateExpr{start: w.StartDate, end: w.EndDate, current: w.IsCurrent})
		})
	})
	before := len(r.out.Experiences)
	r.stations(entries, whole)
	if added := len(r.out.Experiences) - before; added > 0 && before > 0 {
		r.sortStations()
	}
}

// sortStations puts the latest first, with their fields and the evidence of the skills.
func (r *reader) sortStations() {
	order := make([]int, len(r.out.Experiences))
	for i := range order {
		order[i] = i
	}
	old, fields := r.out.Experiences, r.workFields
	slices.SortStableFunc(order, func(a, b int) int { return strings.Compare(old[b].StartDate, old[a].StartDate) })
	place := make([]int, len(order))
	r.out.Experiences, r.workFields = make([]profile.WorkExperience, 0, len(order)), make([]Field, 0, len(fields))
	for to, from := range order {
		place[from] = to
		w := old[from]
		w.SortOrder = to
		r.out.Experiences = append(r.out.Experiences, w)
		for _, f := range fields[3*from : 3*from+3] {
			f.Key = strings.Replace(f.Key, fmt.Sprintf(".%d.", from), fmt.Sprintf(".%d.", to), 1)
			r.workFields = append(r.workFields, f)
		}
	}
	for i := range r.out.Skills {
		for j, n := range r.out.Skills[i].Stations {
			r.out.Skills[i].Stations[j] = place[n]
		}
	}
}

// mixed reads a CV without headings: what a line is shows its content.
func (r *reader) mixed(ls []textLine, whole bool) {
	var rest []textLine
	var intro []textLine
	dated := false
	for _, l := range ls {
		_, _, ok := anchorDate(l)
		dated = dated || ok
		switch {
		case ok && !bornRx.MatchString(l.text):
			rest = append(rest, l)
		case driverRx.MatchString(l.text):
		case languageLine(l.text):
			r.languageText(l.text)
		case techListOf(l.text, certRx) && !sentence(l.text):
			for _, it := range splitItems(l.text) {
				r.certificate(it)
			}
		case !l.Bullet && techList(l.text) && (l.Gap > 0.3 || !dated):
			r.skillLine("", l.text)
		case !dated && sentence(l.text) && !contactLike(l.text):
			intro = append(intro, l)
		default:
			rest = append(rest, l)
		}
	}
	if r.out.Profile.Summary == "" {
		r.out.Profile.Summary = paragraph(intro, whole)
	}
	r.stations(splitEntries(rest, true, false), whole)
}

// finish derives what follows from the parts.
func (r *reader) finish() {
	p := &r.out.Profile
	// What the user lists comes first, then what most stations name.
	slices.SortStableFunc(r.out.Skills, func(a, b Skill) int {
		switch {
		case a.Listed && b.Listed:
			return 0
		case a.Listed:
			return -1
		case b.Listed:
			return 1
		}
		return len(b.Stations) - len(a.Stations)
	})
	for _, s := range r.out.Skills {
		p.Skills = append(p.Skills, s.Name)
	}
	if p.Personal.Country == "" { // few people write it in their address
		code, sure := places.Living(p.Personal.City, p.Personal.PostalCode, p.Personal.Phone)
		p.Personal.Country, r.countryGuess = places.CountryName(code, r.out.Language), !sure
	}
	current := -1
	for i, w := range r.out.Experiences {
		if w.IsCurrent && (current < 0 || w.StartDate > r.out.Experiences[current].StartDate) {
			current = i
		}
	}
	if current >= 0 {
		p.Work.CurrentTitle, p.Work.CurrentEmployer = r.out.Experiences[current].Title, r.out.Experiences[current].Company
	}
	var dated []profile.WorkExperience
	for _, w := range r.out.Experiences {
		if w.StartDate != "" && (w.IsCurrent || w.EndDate > w.StartDate || w.EndDate == w.StartDate && len(w.EndDate) > 4) {
			dated = append(dated, w)
		}
	}
	p.Work.YearsTotal = profile.YearsOfExperience(dated, r.now)
	// What the CV says wins. With "in Go" behind it, only when it counts the same career, a little differently.
	counted, _ := strconv.Atoi(p.Work.YearsTotal)
	if n, whole := career.Stated(p.Summary, func(what string) bool { return len(vocab.KnownSkills(what)) > 0 }); n > 0 && (whole || counted == 0 || max(n, counted)-min(n, counted) <= 2) {
		p.Work.YearsTotal, r.yearsStated = strconv.Itoa(n), true
	}
	r.states()
}

// states writes down how sure each part is.
func (r *reader) states() {
	p, w := r.out.Profile.Personal, r.out.Profile.Work
	add := func(key, value string, sure bool, reason string) {
		r.out.Fields = append(r.out.Fields, stateOf(key, value, sure, reason))
	}
	add("first_name", p.FirstName, r.nameSure, ReasonNameSplit)
	add("last_name", p.LastName, r.nameSure, ReasonNameSplit)
	for _, f := range [][2]string{{"email", p.Email}, {"phone", p.Phone}, {"street", p.Street}, {"postal_code", p.PostalCode}} {
		add(f[0], f[1], true, "")
	}
	add("city", p.City, r.placeSure || p.Country != "" || placeScore(p.City) >= 4, ReasonGuessed)
	add("country", p.Country, !r.countryGuess, ReasonGuessed)
	for _, f := range [][2]string{{"linkedin", p.LinkedIn}, {"github", p.GitHub}, {"website", p.Website}, {"birth_date", p.BirthDate},
		{"nationality", p.Nationality}, {"summary", r.out.Profile.Summary}} {
		add(f[0], f[1], true, "")
	}
	add("experience", strings.Repeat("x", min(len(r.out.Experiences), 1)), true, "")
	r.out.Fields = append(r.out.Fields, r.workFields...)
	add("education", strings.Repeat("x", min(len(r.out.Educations), 1)), true, "")
	r.out.Fields = append(r.out.Fields, r.eduFields...)
	complete := r.yearsStated || !slices.ContainsFunc(r.workFields, func(f Field) bool { return strings.HasSuffix(f.Key, ".dates") && f.State != Sure })
	add("years_total", w.YearsTotal, complete, ReasonPartial)
	if last := &r.out.Fields[len(r.out.Fields)-1]; w.YearsTotal == "" && complete && len(r.out.Experiences) > 0 {
		last.Reason = ReasonShort
	}
	add("current_title", w.CurrentTitle, true, "")
	add("skills", strings.Repeat("x", min(len(r.out.Skills), 1)), true, "")
	add("languages", strings.Repeat("x", min(len(r.out.Profile.Languages), 1)), true, "")
	for i, l := range r.out.Profile.Languages {
		f := stateOf(fmt.Sprintf("languages.%d.level", i), l.Level, r.languageSure[i], ReasonWording)
		if l.Level == "" {
			f.Reason = ReasonNoLevel
		}
		r.out.Fields = append(r.out.Fields, f)
	}
	add("certifications", strings.Repeat("x", min(len(r.out.Profile.Certifications), 1)), true, "")
}

// smallWords stay small in titles and names that were written in capitals.
var smallWords = set(`of|in|and|for|the|at|to|und|für|der|die|das|im|von|zur|zum|de|da|do|du|mit|with|a|an|&`)

// capsWords stay large in them.
var capsWords = set(`it|sap|qa|ux|ui|ux/ui|ui/ux|bi|sql|php|api|erp|edv|hr|pr|ml|ai|ki|etl|cad|cms|crm|seo|aws|gcp|ios|sre|sps|tv|usa|uk|eu`)

// tidyCaps turns text in capitals into normal writing; short words are abbreviations and stay.
func tidyCaps(s string) string {
	s = strings.Join(strings.Fields(s), " ")
	if !isCaps(s) || !strings.Contains(s, " ") && utf8.RuneCountInString(s) <= 5 {
		return s
	}
	words := strings.Fields(s)
	for i, w := range words {
		low := strings.ToLower(w)
		switch {
		case i > 0 && smallWords[low]:
			words[i] = low
		case low == "gmbh":
			words[i] = "GmbH"
		case utf8.RuneCountInString(strings.TrimFunc(w, func(r rune) bool { return !unicode.IsLetter(r) })) <= 3 || legalRx.MatchString(w) || strings.ContainsFunc(w, unicode.IsDigit):
		default:
			parts := strings.Split(w, "-")
			for j, p := range parts {
				if !capsWords[strings.ToLower(p)] {
					parts[j] = capitalized(p)
				}
			}
			words[i] = strings.Join(parts, "-")
		}
	}
	return strings.Join(words, " ")
}

func cut(s string, n int) string {
	s = strings.TrimSpace(s)
	if r := []rune(s); len(r) > n {
		return strings.TrimSpace(string(r[:n]))
	}
	return s
}

// Merge fills empty fields of cur with found; lists only when cur has none. Nothing the user entered is replaced.
func Merge(cur, found profile.Profile) profile.Profile {
	take := func(dst *string, v string) {
		if strings.TrimSpace(*dst) == "" {
			*dst = v
		}
	}
	pe, fp := &cur.Personal, found.Personal
	for _, f := range []struct {
		dst *string
		v   string
	}{
		{&pe.FirstName, fp.FirstName}, {&pe.LastName, fp.LastName}, {&pe.Email, fp.Email}, {&pe.Phone, fp.Phone},
		{&pe.PostalCode, fp.PostalCode}, {&pe.City, fp.City}, {&pe.LinkedIn, fp.LinkedIn}, {&pe.GitHub, fp.GitHub},
		{&pe.Website, fp.Website}, {&pe.Street, fp.Street}, {&pe.Country, fp.Country}, {&pe.BirthDate, fp.BirthDate},
		{&pe.Nationality, fp.Nationality}, {&cur.Work.CurrentTitle, found.Work.CurrentTitle},
		{&cur.Work.CurrentEmployer, found.Work.CurrentEmployer}, {&cur.Work.YearsTotal, found.Work.YearsTotal},
		{&cur.Summary, found.Summary},
	} {
		take(f.dst, f.v)
	}
	if len(cur.Skills) == 0 {
		cur.Skills = found.Skills
	}
	if len(cur.Languages) == 0 {
		cur.Languages = found.Languages
	}
	if len(cur.Certifications) == 0 {
		cur.Certifications = found.Certifications
	}
	return cur
}
