package planner

import (
	"cmp"
	"fmt"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"unicode"

	"github.com/1xxn/getafjob/internal/runner/browser"
	"github.com/1xxn/getafjob/internal/runner/executor"
)

// WorkExperience is a career position for form filling.
type WorkExperience struct {
	ID                 string
	Company            string
	Title              string
	Location           string
	WorkplaceType      string // remote, hybrid, onsite
	StartDate          string // YYYY-MM or YYYY
	EndDate            string // YYYY-MM or YYYY (empty if current)
	IsCurrent          bool
	DescriptionBullets []string
	Description        string
	SortOrder          int
}

// EducationStation is an academic station for form filling.
type EducationStation struct {
	ID           string
	Institution  string
	Degree       string
	FieldOfStudy string
	StartDate    string // YYYY-MM or YYYY
	EndDate      string // YYYY-MM or YYYY
	IsCurrent    bool
	Grade        string
	SortOrder    int
}

var (
	// A section is a heading or legend of a few words; its fields carry short labels. A question that only mentions an
	// employer or a school is not part of one.
	rxExpSection = regexp.MustCompile(`(?i)\b(experiences?|employments?|work[-_ ]?history|berufserfahrung(en)?|beruflicher|werdegang|t[äa]tigkeiten|besch[äa]ftigung(en)?|anstellung(en)?)\b`)
	rxEduSection = regexp.MustCompile(`(?i)\b(educations?|academic|studies|schools?|universit(y|ies|[äa]t)|ausbildung(en)?|studium|bildungsweg|schulbildung|hochschul\w*)\b`)
	// rxNotSection: a heading that asks or names the job itself.
	rxNotSection = regexp.MustCompile(`(?i)\?|\b(apply|application|bewerb\w*|eligib\w*|sponsor\w*|type|questions?|which|what|how|do you|have you|are you|did you|welche|wie|hast|bist|f[üu]r diese|this)\b`)

	// Names of repeated entries: employment[0][title], work_history[0].company, school--0, workExperience-1.
	rxExpName = regexp.MustCompile(`(?i)(experiences?|employments?|work[-_ ]?history|positions?|jobs?|career|exp|company|employer|title)[^a-z0-9]{0,3}\d{1,2}([^0-9a-z]|$)`)
	rxEduName = regexp.MustCompile(`(?i)(educations?|schools?|degrees?|disciplines?|edu)[^a-z0-9]{0,3}\d{1,2}([^0-9a-z]|$)`)

	// Labels of the parts of a position
	rxExpCompany = regexp.MustCompile(`^(name of (the )?|current |previous )?(company|employer|arbeitgeber|firma|unternehmen|organi[sz]ation|company name|employer name|unternehmensname|name des arbeitgebers|name of company|name of employer|arbeitgeber firma)( name)?$`)
	rxExpTitle   = regexp.MustCompile(`^(your )?(job title|title|position|berufsbezeichnung|rolle|role|position title|jobtitel|stellenbezeichnung|job|role title|positionsbezeichnung|occupation)( title)?$`)
	rxExpLoc     = regexp.MustCompile(`^(location|ort|city|standort|job location|work location|arbeitsort|office location)$`)
	rxExpType    = regexp.MustCompile(`^(workplace type|work type|workplace|arbeitszeitmodell|arbeitsplatztyp|remote hybrid onsite|work model)$`)
	rxExpDesc    = regexp.MustCompile(`^(job |role |position )?(description|summary|responsibilities|beschreibung|aufgaben|t(ae|a)tigkeiten|aufgabenbeschreibung|taetigkeitsbeschreibung|key responsibilities|role description|description of duties)$`)

	// Labels of the parts of an education
	rxEduSchool = regexp.MustCompile(`^(name of (the )?)?(school|university|institution|college|schule|universitaet|hochschule|ausbildungsstaette|bildungseinrichtung|university school|school university|school or university|university or school|school name|institution name|university or school attended|name der (schule|hochschule|universitaet))( name)?$`)
	rxEduDegree = regexp.MustCompile(`^(your )?(degree|abschluss|degree type|akademischer grad|abschlussart|level of education|type of degree|qualification)$`)
	rxEduMajor  = regexp.MustCompile(`^(field of study|major|discipline|fachrichtung|studiengang|schwerpunkt|studienfach|area of study|subject|major discipline|fach|field of study major)$`)
	rxEduGrade  = regexp.MustCompile(`^(gpa|grade|abschlussnote|note|gesamtnote|gpa grade|final grade|overall result( gpa)?)$`)

	// Date and status attributes
	rxStartDate = regexp.MustCompile(`(?i)^(from|von|beginn|eintritt)(\s*[*:(].*)?$|\b(start (date|time)?|start month|start year)\b`)
	rxEndDate   = regexp.MustCompile(`(?i)^(to|bis|ende)(\s*[*:(].*)?$|\b(end (date|time)?|end month|end year|graduation( date)?|abschlussdatum|bis datum)\b`)
	rxIsCurrent = regexp.MustCompile(`(?i)currently (work|employed|study|attend)|current (role|position|job)|\bpresent\b|bis heute|aktuelle (position|t[äa]tigkeit)|derzeit|^current$|still (work|employed)|noch besch`)

	rxMonth = regexp.MustCompile(`(?i)\b(month|monat)\b`)
	rxYear  = regexp.MustCompile(`(?i)\b(year|jahr)\b`)

	// Buttons for adding stations
	addExpRx = regexp.MustCompile(`(?i)(add|hinzuf[üu]gen|weitere[rn]?).*(experience|employment|position|job|berufserfahrung|arbeitgeber|t[äa]tigkeit)|\+( ?add)? (experience|employment|position|job)|add another (role|position|experience)`)
	addEduRx = regexp.MustCompile(`(?i)(add|hinzuf[üu]gen|weitere[rn]?).*(education|school|degree|ausbildung|studium|universit[äa]t|abschluss)|\+( ?add)? (education|school|degree)|add another (education|school|degree)`)
	addGenRx = regexp.MustCompile(`(?i)\+\s*add (another|entry|item|one)|add another`)
)

var monthNames = []string{
	"January", "February", "March", "April", "May", "June",
	"July", "August", "September", "October", "November", "December",
}

var deMonthNames = []string{
	"Januar", "Februar", "März", "April", "Mai", "Juni",
	"Juli", "August", "September", "Oktober", "November", "Dezember",
}

// planStations maps the repeated entries of a page to the applicant's positions and degrees. handled has every field of
// such an entry, also those without a value: no other rule may answer them. settled are those that need none, such as
// the end of a position that is marked as the current one.
func (p *Planner) planStations(st *browser.State) (vals map[string]executor.Value, handled, settled map[string]bool) {
	vals, handled, settled = map[string]executor.Value{}, map[string]bool{}, map[string]bool{}
	take := func(group stationGroup, vs []executor.Value) {
		for _, sf := range group.Fields {
			handled[sf.Field.ID] = true
		}
		for _, v := range vs {
			vals[v.FieldID] = v
		}
	}
	expGroups, eduGroups := detectStationGroups(st)
	for i, g := range expGroups {
		var vs []executor.Value
		if i < len(p.K.WorkExperiences) {
			vs = mapWorkExperience(p.K.WorkExperiences[i], i, g)
			if p.K.WorkExperiences[i].IsCurrent && g.has("is_current") {
				for _, sf := range g.Fields {
					settled[sf.Field.ID] = settled[sf.Field.ID] || strings.HasPrefix(sf.Role, "end_")
				}
			}
		}
		take(g, vs)
	}
	for i, g := range eduGroups {
		var vs []executor.Value
		if i < len(p.K.Educations) {
			vs = mapEducation(p.K.Educations[i], i, g)
		}
		take(g, vs)
	}
	return vals, handled, settled
}

// NextStationButton checks whether the form requires clicking "+ Add Experience" or "+ Add Education"
// to reveal more fields for the candidate's stations.
func (p *Planner) NextStationButton(st *browser.State) (string, bool) {
	expGroups, eduGroups := detectStationGroups(st)

	// Check if candidate has more work experiences than currently present
	if len(p.K.WorkExperiences) > len(expGroups) {
		for _, b := range st.Buttons() {
			if b.Disabled || b.Cookie || b.Autofill {
				continue
			}
			if addExpRx.MatchString(b.Text) || (addGenRx.MatchString(b.Text) && rxExpSection.MatchString(b.Section)) {
				return b.ID, true
			}
		}
	}

	// Check if candidate has more educations than currently present
	if len(p.K.Educations) > len(eduGroups) {
		for _, b := range st.Buttons() {
			if b.Disabled || b.Cookie || b.Autofill {
				continue
			}
			if addEduRx.MatchString(b.Text) || (addGenRx.MatchString(b.Text) && rxEduSection.MatchString(b.Section)) {
				return b.ID, true
			}
		}
	}

	return "", false
}

// stationGroup collects form fields that belong to a single career station entry.
type stationGroup struct {
	Index  int
	Fields []stationField
}

type stationField struct {
	Role  string // company, title, location, workplace_type, start_date, end_date, is_current, description, institution, degree, field_of_study, grade
	Field browser.Field
}

// stationKind says whether a field belongs to an entry of the employment ("exp") or education ("edu") section, by the
// heading above it or by its name.
func stationKind(f browser.Field) string {
	name := f.Name + " " + f.HTMLID
	switch {
	case rxEduName.MatchString(name):
		return "edu"
	case rxExpName.MatchString(name):
		return "exp"
	}
	sec := strings.TrimSpace(f.Section)
	if len(strings.Fields(sec)) > 6 || rxNotSection.MatchString(sec) {
		return ""
	}
	switch {
	case rxEduSection.MatchString(sec):
		return "edu"
	case rxExpSection.MatchString(sec):
		return "exp"
	}
	return ""
}

// stationRole names what a field of an entry holds, "" for anything the applicant's stations do not have.
func stationRole(kind string, f browser.Field) string {
	label := executor.Normalize(cleanLabel(asideRx.ReplaceAllString(f.Label, " ")))
	name := executor.Normalize(nameTail(cmp.Or(f.Name, f.HTMLID)))
	if f.Kind == "checkbox" || f.Kind == "aria_checkbox" {
		if rxIsCurrent.MatchString(label) || rxIsCurrent.MatchString(name) {
			return "is_current"
		}
		return ""
	}
	is := func(rx *regexp.Regexp) bool { return rx.MatchString(label) || label == "" && rx.MatchString(name) }
	date := func(rx *regexp.Regexp, prefix string) string {
		if len(strings.Fields(label)) > 5 || !rx.MatchString(label) && !rx.MatchString(name) {
			return ""
		}
		switch {
		case rxMonth.MatchString(label) || rxMonth.MatchString(name):
			return prefix + "_month"
		case rxYear.MatchString(label) || rxYear.MatchString(name):
			return prefix + "_year"
		}
		return prefix + "_date"
	}
	parts := []struct {
		role string
		rx   *regexp.Regexp
	}{{"company", rxExpCompany}, {"title", rxExpTitle}, {"location", rxExpLoc}, {"workplace_type", rxExpType}, {"description", rxExpDesc}}
	if kind == "edu" {
		parts = parts[:0]
		parts = append(parts, []struct {
			role string
			rx   *regexp.Regexp
		}{{"institution", rxEduSchool}, {"degree", rxEduDegree}, {"field_of_study", rxEduMajor}, {"grade", rxEduGrade}}...)
	}
	for _, x := range parts {
		if is(x.rx) {
			return x.role
		}
	}
	if role := date(rxStartDate, "start"); role != "" {
		return role
	}
	return date(rxEndDate, "end")
}

// nameTail is the last part of a structured field name: "company" of "employment[0][company]".
func nameTail(name string) string {
	parts := strings.FieldsFunc(name, func(r rune) bool { return !unicode.IsLetter(r) && r != '_' && r != '-' })
	if len(parts) == 0 {
		return ""
	}
	return strings.NewReplacer("_", " ", "-", " ").Replace(parts[len(parts)-1])
}

// detectStationGroups groups the fields of repeated employment and education entries.
func detectStationGroups(st *browser.State) (expGroups, eduGroups []stationGroup) {
	groups := map[string][]stationGroup{}
	active := map[string]int{"exp": -1, "edu": -1}
	for _, f := range st.Fields() {
		if f.Kind == "password" || f.Kind == "file" {
			continue
		}
		kind := stationKind(f)
		if kind == "" {
			continue
		}
		role := stationRole(kind, f)
		if role == "" {
			continue
		}
		idx := extractFieldIndex(f)
		if idx < 0 {
			idx = active[kind]
			if idx < 0 || entryHasRole(groups[kind], idx, role) {
				idx++
			}
		}
		groups[kind] = addFieldToEntry(groups[kind], idx, role, f)
		active[kind] = idx
	}
	return groups["exp"], groups["edu"]
}

func addFieldToEntry(entries []stationGroup, idx int, role string, f browser.Field) []stationGroup {
	for i := range entries {
		if entries[i].Index == idx {
			entries[i].Fields = append(entries[i].Fields, stationField{Role: role, Field: f})
			return entries
		}
	}
	// Create new group
	return append(entries, stationGroup{
		Index:  idx,
		Fields: []stationField{{Role: role, Field: f}},
	})
}

func (g stationGroup) has(role string) bool {
	return slices.ContainsFunc(g.Fields, func(sf stationField) bool { return sf.Role == role })
}

func entryHasRole(entries []stationGroup, idx int, role string) bool {
	return slices.ContainsFunc(entries, func(g stationGroup) bool { return g.Index == idx && g.has(role) })
}

var (
	rxIndexBrackets = regexp.MustCompile(`\[(\d+)\]`)
	rxIndexUnder    = regexp.MustCompile(`_(\d+)(?:_|$)`)
	rxIndexDash     = regexp.MustCompile(`-(\d+)(?:-|$)`)
	rxIndexNum      = regexp.MustCompile(`(?i)(?:experience|position|education|station|entry|ausbildung|stelle)\s*#?\s*(\d+)`)
	maxStations     = 50 // larger numbers are IDs
)

// extractFieldIndex reads which entry a field belongs to from its name or section, -1 if they do not say.
func extractFieldIndex(f browser.Field) int {
	if n := fieldIndex(f); n <= maxStations {
		return n
	}
	return -1
}

func fieldIndex(f browser.Field) int {
	for _, target := range []string{f.Name, f.HTMLID, f.Section} {
		if m := rxIndexBrackets.FindStringSubmatch(target); len(m) > 1 {
			if n, err := strconv.Atoi(m[1]); err == nil {
				return n
			}
		}
		if m := rxIndexNum.FindStringSubmatch(target); len(m) > 1 {
			if n, err := strconv.Atoi(m[1]); err == nil {
				if n > 0 {
					return n - 1 // 1-based to 0-based
				}
				return n
			}
		}
		if m := rxIndexUnder.FindStringSubmatch(target); len(m) > 1 {
			if n, err := strconv.Atoi(m[1]); err == nil {
				return n
			}
		}
		if m := rxIndexDash.FindStringSubmatch(target); len(m) > 1 {
			if n, err := strconv.Atoi(m[1]); err == nil {
				return n
			}
		}
	}
	return -1
}

func mapWorkExperience(exp WorkExperience, idx int, group stationGroup) []executor.Value {
	var vals []executor.Value
	prefix := fmt.Sprintf("profile.work_experience.%d", idx)

	for _, sf := range group.Fields {
		f := sf.Field
		switch sf.Role {
		case "company":
			if exp.Company != "" {
				vals = append(vals, executor.Value{FieldID: f.ID, Label: f.Label, Text: exp.Company, Source: prefix + ".company"})
			}
		case "title":
			if exp.Title != "" {
				vals = append(vals, executor.Value{FieldID: f.ID, Label: f.Label, Text: exp.Title, Source: prefix + ".title"})
			}
		case "location":
			if exp.Location != "" {
				vals = append(vals, executor.Value{FieldID: f.ID, Label: f.Label, Text: exp.Location, Source: prefix + ".location"})
			}
		case "workplace_type":
			if exp.WorkplaceType != "" {
				text := exp.WorkplaceType
				if len(f.Options) > 0 {
					optLabels := make([]string, len(f.Options))
					for i, o := range f.Options {
						optLabels[i] = o.Label
					}
					if matchIdx, ok := executor.Match(exp.WorkplaceType, optLabels); ok && matchIdx >= 0 {
						text = optLabels[matchIdx]
					}
				}
				vals = append(vals, executor.Value{FieldID: f.ID, Label: f.Label, Text: text, Source: prefix + ".workplace_type"})
			}
		case "start_date", "start_month", "start_year":
			if v, ok := formatStationDate(exp.StartDate, f); ok {
				vals = append(vals, executor.Value{FieldID: f.ID, Label: f.Label, Text: v, Source: prefix + ".start_date"})
			}
		case "end_date", "end_month", "end_year":
			if exp.IsCurrent && (f.Kind == "checkbox" || f.Kind == "aria_checkbox") {
				continue
			}
			if exp.EndDate != "" {
				if v, ok := formatStationDate(exp.EndDate, f); ok {
					vals = append(vals, executor.Value{FieldID: f.ID, Label: f.Label, Text: v, Source: prefix + ".end_date"})
				}
			} else if exp.IsCurrent {
				if f.Kind == "text" && (strings.Contains(executor.Normalize(f.Label), "present") || strings.Contains(executor.Normalize(f.Hint), "present")) {
					vals = append(vals, executor.Value{FieldID: f.ID, Label: f.Label, Text: "Present", Source: prefix + ".end_date"})
				}
			}
		case "is_current":
			if f.Kind == "checkbox" || f.Kind == "aria_checkbox" || f.Kind == "radio" {
				if exp.IsCurrent {
					vals = append(vals, executor.Value{FieldID: f.ID, Label: f.Label, Text: "true", Source: prefix + ".is_current"})
				}
			}
		case "description":
			desc := exp.Description
			if desc == "" && len(exp.DescriptionBullets) > 0 {
				desc = strings.Join(exp.DescriptionBullets, "\n• ")
			}
			if desc != "" {
				vals = append(vals, executor.Value{FieldID: f.ID, Label: f.Label, Text: desc, Source: prefix + ".description"})
			}
		}
	}

	return vals
}

func mapEducation(edu EducationStation, idx int, group stationGroup) []executor.Value {
	var vals []executor.Value
	prefix := fmt.Sprintf("profile.education.%d", idx)

	for _, sf := range group.Fields {
		f := sf.Field
		switch sf.Role {
		case "institution":
			if edu.Institution != "" {
				text := edu.Institution
				if len(f.Options) > 0 {
					optLabels := make([]string, len(f.Options))
					for i, o := range f.Options {
						optLabels[i] = o.Label
					}
					if matchIdx, ok := executor.Match(edu.Institution, optLabels); ok && matchIdx >= 0 {
						text = optLabels[matchIdx]
					}
				}
				vals = append(vals, executor.Value{FieldID: f.ID, Label: f.Label, Text: text, Source: prefix + ".institution"})
			}
		case "degree":
			if edu.Degree != "" {
				text := edu.Degree
				if len(f.Options) > 0 {
					optLabels := make([]string, len(f.Options))
					for i, o := range f.Options {
						optLabels[i] = o.Label
					}
					if matchIdx, ok := executor.Match(edu.Degree, optLabels); ok && matchIdx >= 0 {
						text = optLabels[matchIdx]
					}
				}
				vals = append(vals, executor.Value{FieldID: f.ID, Label: f.Label, Text: text, Source: prefix + ".degree"})
			}
		case "field_of_study":
			if edu.FieldOfStudy != "" {
				text := edu.FieldOfStudy
				if len(f.Options) > 0 {
					optLabels := make([]string, len(f.Options))
					for i, o := range f.Options {
						optLabels[i] = o.Label
					}
					if matchIdx, ok := executor.Match(edu.FieldOfStudy, optLabels); ok && matchIdx >= 0 {
						text = optLabels[matchIdx]
					}
				}
				vals = append(vals, executor.Value{FieldID: f.ID, Label: f.Label, Text: text, Source: prefix + ".field_of_study"})
			}
		case "start_date", "start_month", "start_year":
			if v, ok := formatStationDate(edu.StartDate, f); ok {
				vals = append(vals, executor.Value{FieldID: f.ID, Label: f.Label, Text: v, Source: prefix + ".start_date"})
			}
		case "end_date", "end_month", "end_year":
			if v, ok := formatStationDate(edu.EndDate, f); ok {
				vals = append(vals, executor.Value{FieldID: f.ID, Label: f.Label, Text: v, Source: prefix + ".end_date"})
			}
		case "grade":
			if edu.Grade != "" {
				vals = append(vals, executor.Value{FieldID: f.ID, Label: f.Label, Text: edu.Grade, Source: prefix + ".grade"})
			}
		}
	}

	return vals
}

// formatStationDate formats a candidate date string (e.g. "2021-04" or "2021") into the representation
// required by the target form field.
func formatStationDate(dateStr string, f browser.Field) (string, bool) {
	dateStr = strings.TrimSpace(dateStr)
	if dateStr == "" {
		return "", false
	}

	normLabel := executor.Normalize(f.Label)
	normName := executor.Normalize(f.Name)
	normHint := executor.Normalize(f.Hint)

	// Is this a dedicated Month field?
	if rxMonth.MatchString(normLabel) || rxMonth.MatchString(normName) {
		var monthNum int
		if len(dateStr) >= 7 && dateStr[4] == '-' {
			monthNum, _ = strconv.Atoi(dateStr[5:7])
		}
		if monthNum < 1 || monthNum > 12 {
			return "", false
		}
		numStr := fmt.Sprintf("%02d", monthNum)
		if len(f.Options) > 0 {
			optLabels := make([]string, len(f.Options))
			for i, o := range f.Options {
				optLabels[i] = o.Label
			}
			// Try English month name first (e.g. "April" matches "04 - April" or "April")
			if mIdx, ok := executor.Match(monthNames[monthNum-1], optLabels); ok && mIdx >= 0 {
				return optLabels[mIdx], true
			}
			// Try German month name
			if mIdx, ok := executor.Match(deMonthNames[monthNum-1], optLabels); ok && mIdx >= 0 {
				return optLabels[mIdx], true
			}
			// Try numeric prefix or equality ("04" or "4")
			for _, o := range optLabels {
				normO := executor.Normalize(o)
				if normO == numStr || normO == strconv.Itoa(monthNum) || strings.HasPrefix(normO, numStr+" ") || strings.HasPrefix(normO, strconv.Itoa(monthNum)+" ") {
					return o, true
				}
			}
		}
		return numStr, true
	}

	// Is this a dedicated Year field?
	if rxYear.MatchString(normLabel) || rxYear.MatchString(normName) {
		var yearStr string
		if len(dateStr) >= 4 {
			yearStr = dateStr[:4]
		}
		if yearStr == "" {
			return "", false
		}
		if len(f.Options) > 0 {
			optLabels := make([]string, len(f.Options))
			for i, o := range f.Options {
				optLabels[i] = o.Label
			}
			if mIdx, ok := executor.Match(yearStr, optLabels); ok && mIdx >= 0 {
				return optLabels[mIdx], true
			}
		}
		return yearStr, true
	}

	// Native HTML5 date field
	if f.Kind == "date" || f.InputType == "date" {
		if len(dateStr) == 7 {
			return dateStr + "-01", true
		}
		if len(dateStr) == 4 {
			return dateStr + "-01-01", true
		}
		return dateStr, true
	}

	// Text format hints in label, hint, or name
	rawContext := strings.ToLower(f.Label + " " + f.Hint + " " + f.Name)
	normContext := normLabel + " " + normHint
	if strings.Contains(rawContext, "mm/yyyy") || strings.Contains(rawContext, "mm / yyyy") || strings.Contains(normContext, "mm yyyy") {
		if len(dateStr) >= 7 && dateStr[4] == '-' {
			return dateStr[5:7] + "/" + dateStr[:4], true
		}
	}
	if strings.Contains(rawContext, "dd/mm/yyyy") || strings.Contains(rawContext, "tt.mm.jjjj") || strings.Contains(normContext, "dd mm yyyy") {
		if len(dateStr) >= 7 && dateStr[4] == '-' {
			return "01/" + dateStr[5:7] + "/" + dateStr[:4], true
		}
	}
	if strings.Contains(rawContext, "yyyy/mm") || strings.Contains(normContext, "yyyy mm") {
		if len(dateStr) >= 7 && dateStr[4] == '-' {
			return dateStr[:4] + "/" + dateStr[5:7], true
		}
	}

	return dateStr, true
}
