package cvimport

import (
	"regexp"
	"strings"
	"unicode"

	"github.com/1xxn/getafjob/internal/profile"
)

var schoolRx = regexp.MustCompile(`(?i)universit|hochschule\b|hogeschool|h[oö]gskola|\bfh\b|\btu\b|\beth\b|college|\binstitut|akademie|academy|\bschool\b|schule\b|schulen\b|gymnasium|\blyzeum|polytechnic|berufskolleg|kolleg\b|escola|école|campus`)

const (
	bracketed = `(?:\s*\((?:fh|uni(?:v\.?)?|tu|th|ba|dh|hons?\.?|honours|master|bachelor|m\.?\s?sc\.?|b\.?\s?sc\.?|[bm]\.?\s?eng\.?)\))?`
	subject   = `(?:\s+(?:of|in)\s+(?:science|arts|engineering|education|laws?|business administration|philosophy|technology|commerce|fine arts|music|applied science|computer applications)s?)?`
)

// degreeRx reads the degree at the beginning of a text; what follows is the field of study.
var degreeRx = regexp.MustCompile(`(?i)^((?:(?:abgeschlossene[sn]?|duales|konsekutiver|international)\s+)?(?:` + strings.Join([]string{
	`(?:bachelor|master|magister|magistra|licenciatura|licence|licentiate|laurea(?: magistrale| triennale)?|doctor|doktor|associate)(?:['\x{2019}]?s)?(?:\s+degree)?` + subject + `(?:\s+studium|studium|studiengang)?` + bracketed,
	`dipl\.?-?\s?(?:ing|inf|inform|kfm|kffr|math|phys|chem|biol|psych|päd|betriebsw|wirt\.?-?\s?ing|wirtsch\.?-?\s?ing|wi\.?-?\s?ing)\.?(?:in)?` + bracketed,
	`diplom[-\p{L}]*` + bracketed, `staatsexamen|erstes staatsexamen|zweites staatsexamen`,
	`(?:b|m)\.?\s?(?:sc|a|eng|ed|e|tech|s|com|ba|fa|phil|mus|arch|res)\.?` + bracketed,
	`(?:bsc|msc|meng|beng|mba|bba|bfa|mfa|bcom|mphil|btech|mtech|hnd|hnc|hbo(?:-ict)?|mbo|bts|dut|gcse|a[- ]levels?)\b\.?` + bracketed,
	`ph\.?\s?d\.?|dr\.?(?:\s?[-a-z]+\.)*|promotion|doctorate|habilitation|postgraduate(?:\s+(?:diploma|certificate))?|graduate certificate`,
	`allgemeine hochschulreife|fachgebundene hochschulreife|fachhochschulreife|fachabitur|abitur|matura|matur|berufsmatura|mittlere reife|mittlerer schulabschluss|realschulabschluss|hauptschulabschluss|fachoberschulreife|erweiterter realschulabschluss|high school diploma|(?:higher|senior) secondary(?: (?:school|certificate|education))*|secondary school|leaving certificate`,
	`(?:schulische |betriebliche |kaufmännische |duale )?(?:berufs)?ausbildung|umschulung|weiterbildung|fortbildung|studium|lehre|apprenticeship|vocational training|bootcamp|(?:professional |higher )?certificate|diploma|nanodegree|staatlich geprüfte[rs]?|austauschsemester|auslandssemester|exchange semester|semester abroad|erasmus`,
}, "|") + `))(?:[^\p{L}]|$)`)

var fieldLeadRx = regexp.MustCompile(`(?i)^\s*(?:[,:|\x{2013}-]\s*)?(?:in\s+(?:der\s+)?|im\s+(?:fach|bereich|studiengang)\s+|of\s+|der\s+|des\s+|zum\s+|zur\s+|als\s+|as\s+an?\s+|as\s+)?`)

// trades are occupations learned in an apprenticeship; alone they name one.
var tradeRx = regexp.MustCompile(`(?i)^(?:fachinformatiker|informatikkauf|it-?system|systemelektroniker|industriekauf|bürokauf|kauf(?:mann|frau)|mechatroniker|elektroniker|industriemechaniker|mediengestalter|bankkauf|einzelhandelskauf|großhandelskauf|technische[r]? assistent|informationstechnische)`)

func degreeScore(s string) float64 {
	switch {
	case teachingRx.MatchString(s):
		return 0
	case degreeRx.MatchString(s):
		return 5
	case tradeRx.MatchString(s):
		return 3
	case fieldRx.MatchString(s):
		return 2
	}
	return 0
}

// teachingRx is the other meaning of the German word for an apprenticeship.
var teachingRx = regexp.MustCompile(`(?i)^lehre\s+(?:im|in|an|von|und|auf)\s`)

var fieldRx = regexp.MustCompile(`(?i)informatik|informatics|computer|engineering|science|mathemati|physi[ck]|econom|wirtschaft|elektrotechnik|software|statisti|maschinenbau|design|business|nursing|linguisti|philosoph|biolog|chemi|management|marketing|psycholog|data|networking|telecommunication|studies`)

// splitDegree separates "Bachelor of Science in Media Informatics".
func splitDegree(s string) (degree, field string) {
	s = strings.TrimSpace(s)
	m := degreeRx.FindStringSubmatchIndex(s)
	if m == nil {
		if tradeRx.MatchString(s) {
			return "Ausbildung", s
		}
		return cut(s, 200), ""
	}
	degree = strings.TrimRight(s[:m[3]], " ,:")
	field = s[m[3]:]
	field = field[len(fieldLeadRx.FindString(field)):]
	field = strings.Trim(field, " ,:|-\u2013")
	if strings.HasPrefix(field, "Schwerpunkt") {
		field = ""
	}
	if strings.HasPrefix(field, "(") && strings.HasSuffix(field, ")") {
		field = strings.Trim(field, "()")
	}
	return cut(degree, 200), cut(field, 200)
}

const gradeNum = `\d{1,3}(?:[.,]\d{1,2})?(?:\s*/\s*\d{1,3}(?:[.,]\d)?)?`

var (
	gradeWords   = `sehr gut|gut|befriedigend|ausreichend|mit auszeichnung|summa cum laude|magna cum laude|cum laude|first class(?: honours)?|second class(?: honours)?|upper second(?: class)?(?: honours)?|lower second(?: class)?(?: honours)?|distinction|merit|with honors|with distinction`
	gradeLabelRx = regexp.MustCompile(`(?i)(?:\b(?:abschluss|gesamt|end)?(?:note|prädikat|bewertung)|\babschluss|\babschlussprüfung|\w*durchschnitt|\w*schnitt|\bfinal grade|\bgrade|\bc?gpa|\bmark|\bergebnis)\s*(?:average|der abschlussprüfung)?\s*[:=(]?\s*(?:mit\s+|ca\.\s+)?(` + gradeWords + `|` + gradeNum + `)\b(?:\s*punkte?)?(?:\s*\(([^)]{1,20})\))?`)
	gradeAloneRx = regexp.MustCompile(`(?i)\(\s*(?:note:?\s*)?(` + gradeWords + `|[1-5][.,]\d)\s*\)|\b(first class honours|(?:upper|lower) second class honours(?: \(\d:\d\))?|summa cum laude|magna cum laude|cum laude|mit auszeichnung|with distinction|with honors)\b|(?:^|[,;(\x00]\s*)(2:[12]|distinction|merit)\b|(?:^|[\s(\x00])(\d{2,3}(?:[.,]\d{1,2})?\s?%)`)
	ukGradeRx    = regexp.MustCompile(`\((\d:\d)\)`)
)

// gradeOf reads a grade from a line. A number counts more than a word for it.
func gradeOf(s string) string {
	if m := gradeLabelRx.FindStringSubmatch(s); m != nil {
		if inner := strings.TrimSpace(m[2]); inner != "" && isNumber(inner) != isNumber(m[1]) && len(m[1]) > 0 {
			if isNumber(inner) || strings.HasSuffix(strings.ToLower(m[0]), "punkte ("+strings.ToLower(inner)+")") {
				return inner
			}
		}
		return strings.TrimSpace(m[1])
	}
	if m := gradeAloneRx.FindStringSubmatch(s); m != nil {
		if uk := ukGradeRx.FindStringSubmatch(s); uk != nil {
			return uk[1]
		}
		return strings.TrimSpace(m[1] + m[2] + m[3] + m[4])
	}
	return ""
}

func isNumber(s string) bool { return s != "" && s[0] >= '0' && s[0] <= '9' }

var gradeTailRx = regexp.MustCompile(`(?i)\s*[,;|(]?\s*(?:\b(?:abschluss|gesamt|end)?note|\babschluss|\bfinal grade|\bgrade|\bc?gpa|\b(?:noten)?durchschnitt)\b\s*[:=]?\s*(?:` + gradeWords + `|` + gradeNum + `).*$`)

// educationOf makes stations of education from entries.
func (r *reader) educationOf(entries []entry) {
	finals := make([]string, len(entries))
	for i := range entries {
		e := &entries[i]
		for j, l := range e.head { // Studium der Informatik, Abschluss: Diplom
			if m := finalRx.FindStringSubmatch(l.text); m != nil && degreeScore(m[1]) >= 5 {
				finals[i] = m[1]
				e.head[j] = without(l, finalRx)
			}
		}
		// Grades stand in the head as often as below it; they would be read as something else there.
		grade := e.labels["grade"]
		for j := range e.head {
			if grade == "" {
				grade = gradeOf(e.head[j].text)
			}
			e.head[j] = withoutGrade(e.head[j])
		}
		for _, l := range e.body {
			if g := gradeOf(l.text); g != "" && (grade == "" || gradeLabelRx.MatchString(l.text) && !gradeLabelRx.MatchString(grade)) {
				grade = g
			}
		}
		if t := e.labels["title"]; t != "" {
			if g := gradeOf(t); g != "" {
				grade = g
			}
			e.labels["title"] = strings.Trim(gradeAloneRx.ReplaceAllString(gradeTailRx.ReplaceAllString(t, ""), ""), " ,")
		}
		e.labels["grade"] = grade
		e.makePieces()
	}
	assign(entries, educationScore)
	for i := range entries {
		e := &entries[i]
		text := e.got[labelTitle]
		org := e.got[labelOrg]
		degree, field := splitDegree(text)
		if finals[i] != "" && (degree == "" || strings.HasPrefix(strings.ToLower(degree), "studi")) {
			degree = finals[i]
		}
		if field == "" && text != "" {
			field = e.behind(text)
		}
		field = strings.TrimRight(hopedRx.ReplaceAllString(field, ""), " ,(")
		if degree == "" && org == "" {
			continue
		}
		s := profile.EducationStation{Institution: tidyCaps(cut(org, 200)), Degree: tidyCaps(degree), FieldOfStudy: tidyCaps(field), Grade: cut(e.labels["grade"], 50),
			StartDate: e.date.start, EndDate: e.date.end, IsCurrent: e.date.current}
		if e.date.single {
			s.StartDate = ""
		}
		if s.EndDate > r.now.Format("2006-01") && len(s.EndDate) == 7 || s.EndDate > r.now.Format("2006") && len(s.EndDate) == 4 {
			s.IsCurrent = true
		}
		r.addEducation(s, e.sure[labelTitle] || degreeScore(text) >= 3, e.sure[labelOrg])
	}
}

var (
	finalRx = regexp.MustCompile(`(?i)[,;|(]\s*(?:abschluss|degree)\s*:?\s*([^,;|()]+(?:\(\p{L}{2,6}\.?\))?)\)?`)
	hopedRx = regexp.MustCompile(`(?i)[\s,(]+(?:expected|predicted|anticipated|voraussichtlich|vsl\.).*$`)
)

// behind returns what stands after a comma behind the degree and is nothing else: "Bachelor of Arts, Philosophy".
func (e *entry) behind(degree string) string {
	for i, p := range e.pieces {
		if p.text != degree || i+1 >= len(e.pieces) {
			continue
		}
		next := e.pieces[i+1]
		if next.line == p.line && next.weak && next.text != e.got[labelOrg] && next.text != e.got[labelPlace] && placeScore(next.text) < 1.5 && !schoolRx.MatchString(next.text) &&
			unicode.IsUpper(firstRune(next.text)) {
			return next.text
		}
	}
	return ""
}

func withoutGrade(l textLine) textLine {
	if gradeOf(l.text) == "" {
		return l
	}
	return without(l, gradeTailRx, gradeAloneRx)
}

// without takes what matches out of a line.
func without(l textLine, rxs ...*regexp.Regexp) textLine {
	cells := make([]Cell, 0, len(l.Cells))
	for _, c := range l.Cells {
		out := make(Cell, 0, len(c))
		for _, run := range c {
			for _, rx := range rxs {
				run.Text = rx.ReplaceAllString(run.Text, "")
			}
			out = append(out, run)
		}
		if out.String() != "" {
			cells = append(cells, out)
		}
	}
	l.Cells = cells
	return newTextLine(l.Line)
}
