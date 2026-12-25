package cvimport

import (
	"math"
	"regexp"
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/1xxn/getafjob/internal/profile"
)

// An entry is a station of work or education: a date, the lines around it that say what and where, and a text.
type entry struct {
	date   dateExpr
	dated  bool
	lead   int // lines of the head above the date
	pieces []piece
	labels map[string]string
	body   []textLine
	head   []textLine
	got    [labelCount]string
	sure   [labelCount]bool
}

// piece is a part of the head between separators.
type piece struct {
	text   string
	source string // the cell without its date
	from   int    // place in source
	to     int
	weak   bool // only a comma or hyphen before it: may belong to the piece before
	hint   bool // "at" or "bei" before it
	key    string
	style  string
	line   int
}

type label int

// What a piece of a head may be. In education labelTitle is the degree and labelOrg the school.
const (
	labelNone label = iota
	labelTitle
	labelOrg
	labelPlace
	labelCount
)

var (
	strongSepRx = regexp.MustCompile(`\s*[|·•]\s*|\s+/\s+|\x00+|\s+@\s+`)
	atRx        = regexp.MustCompile(`(?i)(?:^|[\s,])(?:at|bei|beim)\s+(?:der\s+|dem\s+|den\s+)?`)
	legalNextRx = regexp.MustCompile(`^(?:Inc|LLC|L\.L\.C|LLP|Ltd|Limited|Corp|S\.\s?A|S\.\s?L|S\.r\.l|B\.\s?V|GmbH|AG|PLC)\b`)
	atSchoolRx  = regexp.MustCompile(`(?i)\s+(?:an der|am|an)\s+`)
	weakSepRx   = regexp.MustCompile(`\s*,\s+|\s+[-\x{2013}\x{2014}]\s+|:\s+`)
	labelRx     = regexp.MustCompile(`^([\p{L}/ -]{3,40}?)\s*:\s*(.*)$`)
	remoteRx    = regexp.MustCompile(`(?i)\b(?:remote|home\s?office)\b`)
	hybridRx    = regexp.MustCompile(`(?i)\b(?:hybrid|teilweise\s+remote)\b`)
	onsiteRx    = regexp.MustCompile(`(?i)\b(?:onsite|on-site|vor\s+ort|präsenz)\b`)
	workplaceRx = regexp.MustCompile(`(?i)\s*[(\[]\s*(?:100\s?%\s*)?(?:fully\s+|teilweise\s+|vollständig\s+)?(?:remote|hybrid|onsite|on-site|vor\s+ort|präsenz|home\s?office)\s*[)\]]`)
	genderRx    = regexp.MustCompile(`(?i)\s*\(\s*[mwfdx]\s*(?:/\s*[mwfdx]\s*){1,3}\)`)
	partTimeRx  = regexp.MustCompile(`(?i)\s*[,(]?\s*\b(?:vollzeit|teilzeit|full[- ]time|part[- ]time|festanstellung|unbefristet|befristet|permanent|contract)\b\s*\)?`)
)

// entryLabels are the words before a colon or in the left cell of a project table.
var entryLabels = index(map[string]string{
	"title":   `position|rolle|rollen|role|funktion|job title|jobtitel|designation|abschluss|degree|studiengang|stellenbezeichnung|tätigkeit als|titel|title|stelle|beruf`,
	"org":     `kunde|client|customer|firma|unternehmen|arbeitgeber|company|employer|auftraggeber|einrichtung|institution|bildungseinrichtung|kunde branche|hochschule|universität|university|schule|school|college|ausbildungsbetrieb|betrieb`,
	"date":    `zeitraum|period|dauer|duration|laufzeit|projektzeitraum|datum|dates|time|zeit|projektdauer`,
	"text":    `aufgaben|aufgabe|tätigkeiten|tätigkeit|haupttätigkeiten|aufgabenbereich|aufgabengebiet|aufgabenschwerpunkte|responsibilities|tasks|duties|beschreibung|description|projektinhalt|inhalt|projektbeschreibung|ergebnis|projekt|project|main activities and responsibilities`,
	"tech":    `technologien|technologies|technology|tech stack|stack|tools|umgebung|environment|skills|eingesetzte technologien|technologien und tools|werkzeuge|technik|technische umgebung|methoden|programmiersprachen`,
	"place":   `ort|standort|location|einsatzort|place|city`,
	"country": `land|country`,
	"skip":    `branche|industry|teamgröße|team size|team|projektgröße|website|umfang|pensum|zeitmodell|schwerpunkt|schwerpunkte|fächer|leistungskurse|thema|focus|major|minor|vertiefung|modules|relevant coursework|coursework|thesis|bachelorarbeit|masterarbeit|diplomarbeit|dissertation`,
})

var sinceTailRx = regexp.MustCompile(`(?i)\s*\((?:seit|since|ab|from)\s[^)]*\d{4}\)$`)

var sinceStartRx = regexp.MustCompile(`(?i)^(?:seit|since|ab|from)\b`)

var gradeLineRx = regexp.MustCompile(`(?i)^abschluss[^\p{L}]*(?:` + gradeNum + `|` + gradeWords + `)`)

// labelOf splits "Position: IT-Leiter", or a table row with a label on the left.
func labelOf(l textLine) (name, value string) {
	if gradeOf(l.text) != "" && gradeLineRx.MatchString(l.text) {
		return "", "" // Abschluss: 1,8
	}
	if len(l.Cells) == 2 {
		if n := entryLabels[plainWords(l.Cells[0].String())]; n != "" {
			return n, l.Cells[1].String()
		}
	}
	if m := labelRx.FindStringSubmatch(l.text); m != nil {
		if n := entryLabels[plainWords(m[1])]; n != "" {
			return n, m[2]
		}
	}
	return "", ""
}

// anchorDate finds the date of a station in a line: alone in a cell, or at an edge of the text. A date inside a
// sentence is none.
func anchorDate(l textLine) (d dateExpr, cell int, ok bool) {
	for i, c := range l.Cells {
		s := c.String()
		if ds := datesAlone(s); len(ds) > 0 {
			d = ds[0]
			if len(ds) == 2 && d.single {
				d.end, d.single = ds[1].end, false
			}
			d.from, d.to = 0, len(s)
			return d, i, true
		}
	}
	for i, c := range l.Cells {
		s := c.String()
		for _, d := range findDates(s) {
			before, after := strings.TrimRight(s[:d.from], " ([{"), strings.TrimLeft(durationRx.ReplaceAllString(s[d.to:], ""), " )]}")
			atStart, atEnd := strings.Trim(before, dateTrim) == "", strings.Trim(after, dateTrim) == ""
			switch {
			case atStart && atEnd:
			case d.single && atStart && !strings.HasPrefix(after, ":") && !strings.HasPrefix(after, ",") && !strings.HasPrefix(after, "|"):
				continue
			case d.single && atEnd && !strings.ContainsRune(",|(:·\u2013", lastRune(before)) && !strings.HasSuffix(strings.TrimRight(s[:d.from], " "), "("):
				continue
			case atStart:
				if len(l.Cells) == 1 && lowerStart(strings.Trim(after, dateTrim)) && !d.current {
					continue
				}
			case atEnd && (wordCount(before) > 18 || d.current && !strings.Contains(before, ",") && wordCount(before) > 9):
				continue
			case !d.single && strings.HasSuffix(strings.TrimRight(s[:d.from], " "), "(") && strings.HasPrefix(s[d.to:], ")"):
			case !atEnd && (d.single || !strings.ContainsRune(",|·;:", lastRune(before)) || !strings.ContainsRune(",|·;:", firstRune(after))):
				continue
			}
			return d, i, true
		}
	}
	return dateExpr{}, 0, false
}

func lastRune(s string) rune {
	r, _ := utf8.DecodeLastRuneInString(s)
	return r
}

// headLike reports whether a line may belong to the head of a station: short, no list item, no sentence.
func headLike(l textLine) bool {
	return !l.Bullet && wordCount(l.text) <= 14 && !sentence(l.text)
}

func sentence(s string) bool {
	return strings.HasSuffix(s, ".") && wordCount(s) > 4 && !hasLegalForm(s) && !strings.HasSuffix(s, " e. V.")
}

// splitEntries cuts the lines of a section at its dates. How many lines a station has above its date shows the
// first one; the others follow the same pattern.
func splitEntries(ls []textLine, mixed, study bool) []entry {
	type anchor struct {
		line, cell int
		date       dateExpr
	}
	find := func(bullets bool) (list []anchor) {
		ranges := false
		for i, l := range ls {
			if l.Bullet && !bullets && !slices.ContainsFunc(l.Cells, func(c Cell) bool { return isDateText(c.String()) }) {
				continue
			}
			if name, _ := labelOf(l); name != "" && name != "date" && name != "title" && name != "org" {
				continue
			}
			if d, cell, ok := anchorDate(l); ok {
				list = append(list, anchor{i, cell, d})
				ranges = ranges || !d.single
			}
		}
		alone := 0
		for _, a := range list {
			if isDateText(ls[a.line].Cells[a.cell].String()) {
				alone++
			}
		}
		if alone >= 2 { // "Head of development (since 2017)" below the dates of the whole time
			list = slices.DeleteFunc(list, func(a anchor) bool {
				s := ls[a.line].Cells[a.cell].String()
				return a.date.current && strings.HasSuffix(strings.TrimRight(s[:a.date.from], " "), "(") && sinceStartRx.MatchString(s[a.date.from:])
			})
		}
		if ranges { // beside ranges a lone year counts only in a cell of its own or before a colon
			list = slices.DeleteFunc(list, func(a anchor) bool {
				l := ls[a.line]
				s := l.Cells[a.cell].String()
				return a.date.single && (!isDateText(s) || len(l.Cells) == 1 && mixed) && !strings.HasPrefix(s[a.date.to:], ":")
			})
		}
		return list
	}
	anchors := find(false)
	if len(anchors) == 0 {
		anchors = find(true)
	}
	if len(anchors) == 0 {
		return nil
	}

	lead := 0
	for i := anchors[0].line - 1; i >= 0 && lead < 3 && headLike(ls[i]) && !(mixed && (contactLike(ls[i].text) || ls[i+1].Gap > 0.3)); i-- {
		lead++
	}
	top := ls[anchors[0].line-lead]
	starts := make([]int, len(anchors)+1)
	starts[0], starts[len(anchors)] = anchors[0].line-lead, len(ls)
	for n := 1; n < len(anchors); n++ {
		at, prev := anchors[n].line, anchors[n-1].line
		starts[n] = at
		best := 0
		for j := 1; j <= lead && at-j > prev; j++ {
			l, before := ls[at-j], ls[at-j-1]
			if !headLike(l) || continues(before, l, false) && before.Bullet {
				break
			}
			if name, _ := labelOf(l); name == "text" || name == "tech" {
				break
			}
			if l.style == top.style || l.Gap > 0.4 || before.Bullet || sentence(before.text) || at-j-1 > prev && j == lead {
				best = j
			}
			if l.style == top.style && j == lead {
				break
			}
		}
		starts[n] -= best
	}

	out := make([]entry, 0, len(anchors))
	for n, a := range anchors[:min(len(anchors), profile.MaxStations)] {
		e := entry{date: a.date, dated: true, lead: a.line - starts[n], labels: map[string]string{}}
		lines := ls[starts[n]:starts[n+1]]
		hasBullets := slices.ContainsFunc(lines, func(l textLine) bool { return l.Bullet })
		for i, l := range lines {
			at := starts[n] + i
			if at == a.line {
				l = withoutDate(l, a.cell, a.date)
			}
			if name, value := labelOf(l); name != "" {
				if name == "date" {
					continue
				}
				if e.labels[name] == "" {
					e.labels[name] = value
				}
				if name == "country" || name == "place" {
					e.placeLabels(l.text)
				}
				continue
			}
			if at == a.line && l.Bullet && l.text != "" { // the dates stand beside the first item
				e.body = append(e.body, l)
				continue
			}
			if at <= a.line {
				if l.text != "" {
					e.head = append(e.head, l)
				}
				continue
			}
			if len(e.body) == 0 && e.wantsMore(l, hasBullets, at-a.line, study) {
				e.head = append(e.head, l)
				continue
			}
			e.body = append(e.body, l)
		}
		e.makePieces()
		out = append(out, e)
	}
	return out
}

// placeLabels reads "Ort: Kiel | Land: Deutschland".
func (e *entry) placeLabels(s string) {
	for _, part := range strongSepRx.Split(s, -1) {
		if m := labelRx.FindStringSubmatch(part); m != nil {
			if n := entryLabels[plainWords(m[1])]; n == "place" || n == "country" {
				e.labels[n] = strings.TrimSpace(m[2])
			}
		}
		if g := gradeOf(part); g != "" && e.labels["grade"] == "" {
			e.labels["grade"] = g
		}
	}
}

// withoutDate takes the date out of a line; a zero byte marks where text stood on both sides of it.
func withoutDate(l textLine, cell int, d dateExpr) textLine {
	cells := slices.Clone(l.Cells)
	c := cells[cell]
	full := ""
	for _, r := range c {
		full += r.Text
	}
	from := strings.Index(full, strings.TrimSpace(full))
	d.from, d.to = d.from+from, d.to+from
	if m := durationRx.FindStringIndex(full[d.to:]); m != nil && strings.Trim(full[d.to:d.to+m[0]], dateTrim) == "" {
		d.to += m[1]
	}
	var out Cell
	pos := 0
	for _, r := range c {
		end := pos + len(r.Text)
		a, b := min(max(d.from, pos), end)-pos, min(max(d.to, pos), end)-pos
		mark := ""
		if a < b {
			mark = "\x00"
		}
		r.Text = r.Text[:a] + mark + r.Text[b:]
		pos = end
		if r.Text != "" {
			out = append(out, r)
		}
	}
	cells[cell] = out
	for i, r := range cells[cell] {
		cells[cell][i].Text = emptyBracketsRx.ReplaceAllString(r.Text, "\x00")
	}
	l.Cells = slices.DeleteFunc(cells, func(c Cell) bool { return strings.Trim(c.String(), dateTrim+"\x00") == "" })
	style := l.style
	l = newTextLine(l.Line)
	if style != "" && len(l.Cells) == 0 {
		l.style = style
	}
	return l
}

// wantsMore reports whether a line below the date still belongs to the head.
func (e *entry) wantsMore(l textLine, hasBullets bool, below int, study bool) bool {
	if !headLike(l) || below > 3 || l.Gap > 1.2 || gradeOf(l.text) != "" && !(study && (schoolRx.MatchString(l.text) || degreeScore(l.text) >= 3)) || techList(l.text) {
		return false
	}
	title, org := false, false
	for _, h := range e.head {
		for _, c := range h.Cells {
			for _, p := range splitCell(c) {
				switch {
				case study && degreeScore(p.text) >= 3 || !study && roleScore(p.text) >= 3 || !study && degreeScore(p.text) >= 5:
					title = true
				case study && !schoolRx.MatchString(p.text) && !hasLegalForm(p.text) && degreeScore(p.text) > 0:
				case study && p.weak && !schoolRx.MatchString(p.text) && !hasLegalForm(p.text): // the field behind its degree
				case companyScore(p.text) >= 0.5 && placeScore(p.text) < 1.5 && wordCount(p.text) <= 9:
					org = true
				}
			}
		}
	}
	title, org = title || e.labels["title"] != "", org || e.labels["org"] != ""
	switch {
	case title && org && below == 1 && placeLine(l.text) && e.labels["place"] == "":
		return true
	case hasBullets:
		return !title || !org || len(e.head) < 2 && placeScore(l.text) >= 1.5
	case title && org:
		return false
	}
	return len(e.head) < 2 || len(e.head) < 3 && (!title && !org || title && companyScore(l.text) >= 3)
}

// splitPlace takes the place off "Muster GmbH, Berlin".
func splitPlace(s string) (org, place string) {
	i := strings.LastIndex(s, ", ")
	if i < 0 {
		return s, ""
	}
	last := strings.TrimSpace(s[i+2:])
	if placeScore(last) >= 1.5 || behindForm(s[:i], last) {
		return s[:i], last
	}
	return s, ""
}

// behindForm reports whether a short name stands behind the legal form of an employer, where the place is written.
func behindForm(before, s string) bool {
	return hasLegalForm(before[strings.LastIndexByte(before, ',')+1:]) && !hasLegalForm(s) && wordCount(s) <= 3 && unicode.IsUpper(firstRune(s)) &&
		roleScore(s) < 3 && !notPlaceRx.MatchString(s) && !strings.ContainsAny(s, "0123456789:")
}

// placeLine reports whether a line is nothing but a place: "Warsaw, Poland".
func placeLine(s string) bool {
	parts := strings.Split(s, ",")
	if len(parts) > 3 {
		return false
	}
	score := -2.0
	for _, p := range parts {
		if wordCount(p) > 3 {
			return false
		}
		score = max(score, placeScore(p))
	}
	return score >= 1.5
}

func (e *entry) makePieces() {
	e.pieces = nil
	for i, l := range e.head {
		for j, c := range l.Cells {
			for k, p := range splitCell(c) {
				p.line = i
				p.key = strings.Join([]string{string(rune('0' + min(i, 9))), string(rune('0' + min(j, 9))), string(rune('0' + min(k, 9))), p.style}, "/")
				if len(e.pieces) < maxPieces {
					e.pieces = append(e.pieces, p)
				}
			}
		}
	}
}

var employerRx = regexp.MustCompile(`\s*\(([^()]{3,80})\)`)

var emptyBracketsRx = regexp.MustCompile(`[(\[{]\s*\x00\s*[)\]}]`)

const maxPieces = 8

// splitCell cuts a cell at separators and where its style changes.
func splitCell(c Cell) []piece {
	var b strings.Builder
	type change struct {
		at    int
		style string
	}
	var changes []change
	for _, r := range c {
		st := styleOf(Line{Cells: []Cell{{Run{Text: "a", Bold: r.Bold, Italic: r.Italic, Color: r.Color, Size: r.Size}}}})
		if strings.TrimSpace(r.Text) != "" && (len(changes) == 0 || changes[len(changes)-1].style != st) {
			changes = append(changes, change{b.Len(), st})
		}
		b.WriteString(r.Text)
	}
	s := b.String()
	type sep struct {
		from, to   int
		weak, hint bool
	}
	var seps []sep
	for _, m := range strongSepRx.FindAllStringIndex(s, -1) {
		seps = append(seps, sep{from: m[0], to: m[1]})
	}
	for _, m := range atRx.FindAllStringIndex(s, -1) {
		if m[0] > 0 && m[1] < len(s) && (unicode.IsUpper(firstRune(s[m[1]:])) || roleScore(s[:m[0]]) >= 3 && wordCount(s) <= 9) {
			seps = append(seps, sep{from: m[0], to: m[1], hint: true})
		}
	}
	for _, m := range atSchoolRx.FindAllStringIndex(s, -1) {
		if at := schoolRx.FindStringIndex(s[m[1]:]); at != nil && at[0] < 25 {
			seps = append(seps, sep{from: m[0], to: m[1], hint: true})
		}
	}
	for _, m := range employerRx.FindAllStringSubmatchIndex(s, -1) { // Entwickler (Muster GmbH, Berlin)
		in := s[m[2]:m[3]]
		styled := slices.ContainsFunc(changes, func(c change) bool { return c.at > 0 && c.at >= m[0] && c.at <= m[2] })
		_, at := splitPlace(", " + in)
		located := at != "" && placeScore(strings.TrimSpace(s[strings.LastIndexAny(s[:m[0]], ",|\x00")+1:m[1]])) < 1.5 // not Frankfurt (Oder)
		if located || hasLegalForm(in) || schoolRx.MatchString(in) || styled && unicode.IsUpper(firstRune(in)) && !techList(in) && !isTech(in) && !partTimeRx.MatchString(in) &&
			!workplaceRx.MatchString("("+in+")") && !genderRx.MatchString("("+in+")") && !isDateText(in) {
			seps = append(seps, sep{from: m[0], to: m[2]}, sep{from: m[3], to: m[1]})
			for _, c := range weakSepRx.FindAllStringIndex(in, -1) {
				seps = append(seps, sep{from: m[2] + c[0], to: m[2] + c[1], weak: true})
			}
		}
	}
	for _, m := range weakSepRx.FindAllStringIndex(s, -1) {
		if !inBrackets(s, m[0]) && !legalNextRx.MatchString(s[m[1]:]) {
			seps = append(seps, sep{from: m[0], to: m[1], weak: true})
		}
	}
	for _, ch := range changes[min(1, len(changes)):] {
		merged := false
		for i := range seps { // a comma where the style changes separates for sure
			if ch.at >= seps[i].from && ch.at <= seps[i].to {
				seps[i].weak = false
				merged = true
			}
		}
		if !merged && ch.at > 0 && (s[ch.at-1] == ' ' || s[ch.at] == ' ') {
			seps = append(seps, sep{from: ch.at, to: ch.at})
		}
	}
	slices.SortFunc(seps, func(a, b sep) int { return a.from - b.from })
	var out []piece
	at := 0
	next := sep{}
	add := func(to int) {
		from := at
		for from < to && strings.ContainsRune(" ,;|", rune(s[from])) {
			from++
		}
		for to > from && (strings.ContainsRune(" ,;|:", rune(s[to-1])) || s[to-1] == '(' || s[to-1] == '[') {
			to--
		}
		if t := s[from:to]; strings.Trim(t, dateTrim+"\x00") != "" {
			st := ""
			for _, ch := range changes {
				if ch.at <= from {
					st = ch.style
				}
			}
			out = append(out, piece{text: t, source: s, from: from, to: to, weak: next.weak && len(out) > 0, hint: next.hint, style: st})
		}
	}
	for _, sp := range seps {
		if sp.from < at {
			continue
		}
		n := len(out)
		add(sp.from)
		if len(out) > n || !next.hint {
			next = sp
		}
		at = sp.to
	}
	add(len(s))
	return out
}

func inBrackets(s string, at int) bool {
	return strings.Count(s[:at], "(") > strings.Count(s[:at], ")") && strings.Contains(s[at:], ")")
}

// scorer says how well a text fits a label.
type scorer func(p piece, l label) float64

func workScore(p piece, l label) float64 {
	switch l {
	case labelTitle:
		s := roleScore(p.text)
		if s < 3 && placeScore(p.text) >= 4 {
			s -= 3
		}
		if hasLegalForm(p.text) {
			s -= 5
		}
		if p.hint {
			s -= 2
		}
		return s
	case labelOrg:
		s := companyScore(p.text)
		if p.hint {
			s += 2.5
		}
		if ownRx.MatchString(p.text) && (p.weak || p.from > 0) {
			return 3.5
		}
		if s < 5 && roleScore(p.text) >= 3 && !p.hint {
			s -= 3
		}
		if placeScore(p.text) >= 4 {
			s -= 2
		}
		if p.weak && notPlaceRx.MatchString(p.text) {
			s = -1.2 // a department says nothing about who the employer is
		}
		return s
	case labelPlace:
		if standortRx.MatchString(p.text) {
			return 3
		}
		if before := strings.TrimRight(p.source[:p.from], ", "); p.weak && before != "" && behindForm(before, p.text) {
			return max(placeScore(p.text), 1.5)
		}
		return placeScore(p.text)
	case labelNone, labelCount:
	}
	return -0.7
}

// ownRx is what freelancers write where others name their employer.
var ownRx = regexp.MustCompile(`(?i)^(?:freelance|self[- ]employed|freiberuflich|selbstst?ändig)$`)

var standortRx = regexp.MustCompile(`^(?:Standort|Raum|Großraum|Region|Greater)\s|^(?:Remote|Homeoffice|Home Office)$`)

func educationScore(p piece, l label) float64 {
	switch l {
	case labelTitle:
		s := degreeScore(p.text)
		if schoolRx.MatchString(p.text) && s < 5 {
			s -= 2
		}
		if p.hint {
			s -= 2
		}
		return s
	case labelOrg:
		s := companyScore(p.text)
		if schoolRx.MatchString(p.text) {
			s = 5
		}
		if p.hint {
			s += 2.5
		}
		if s < 5 && degreeScore(p.text) >= 3 {
			s -= 4
		}
		if placeScore(p.text) >= 4 && s < 5 {
			s -= 2
		}
		return s
	case labelPlace:
		if schoolRx.MatchString(p.text) {
			return -1
		}
		if before := strings.TrimRight(p.source[:p.from], ", "); p.weak && schoolRx.MatchString(before[strings.LastIndexByte(before, ',')+1:]) && wordCount(p.text) <= 2 &&
			unicode.IsUpper(firstRune(p.text)) && !strings.ContainsAny(p.text, "0123456789:") && degreeScore(p.text) == 0 && !notPlaceRx.MatchString(p.text) {
			return max(placeScore(p.text), 1.5)
		}
		return placeScore(p.text)
	case labelNone, labelCount:
	}
	return -0.7
}

// assign gives every piece of every entry its label. The first round goes by the words; the second also by what
// stands at the same place, in the same style, in the other entries.
func assign(entries []entry, score scorer) {
	votes := map[string]*[labelCount]float64{}
	for round := range 2 {
		for i := range entries {
			e := &entries[i]
			labels, second := e.best(score, votes)
			if round == 0 {
				for j, l := range labels {
					weight := 0.15
					if l != labelNone && score(e.pieces[j], l) >= 3 {
						weight = 1
					}
					for _, k := range []string{e.pieces[j].key, e.pieces[j].style} {
						if votes[k] == nil {
							votes[k] = &[labelCount]float64{}
						}
						votes[k][l] += weight
					}
				}
				continue
			}
			e.take(labels, second, score, votes)
		}
	}
}

// best tries all ways to label the pieces and returns the one with the highest score, and by how much it wins over
// the best one with another title or employer.
func (e *entry) best(score scorer, votes map[string]*[labelCount]float64) ([]label, float64) {
	n := len(e.pieces)
	base := make([][labelCount]float64, n)
	for i, p := range e.pieces {
		for l := labelNone; l < labelCount; l++ {
			if base[i][l] = score(p, l); base[i][l] <= -2 {
				continue // ruled out by its words
			}
			for k, w := range map[string]float64{p.key: 2, p.style: 1} {
				if v := votes[k]; v != nil {
					sum := 0.0
					for _, x := range v {
						sum += x
					}
					if sum >= 1 {
						base[i][l] += w * v[l] / sum
					}
				}
			}
		}
	}
	cur, top, runner := make([]label, n), make([]label, n), math.Inf(-1)
	best := math.Inf(-1)
	consider := func(sum float64, used [labelCount]bool) {
		if !used[labelTitle] && e.labels["title"] == "" {
			sum -= 2.5
		}
		if !used[labelOrg] && e.labels["org"] == "" {
			sum -= 2
		}
		if sum > best {
			if differs(cur, top) {
				runner = best
			}
			best = sum
			copy(top, cur)
		} else if differs(cur, top) {
			runner = max(runner, sum)
		}
	}
	var try func(i int, sum float64, used [labelCount]bool)
	try = func(i int, sum float64, used [labelCount]bool) {
		if i == n {
			consider(sum, used)
			return
		}
		for l := labelNone; l < labelCount; l++ {
			add := base[i][l]
			if l != labelNone && used[l] {
				if cur[i-1] != l || !e.pieces[i].weak {
					continue
				}
				// More of the same: worth little, and only when it is nothing better.
				switch {
				case l == labelPlace:
					add = 0.5 + max(0, add-base[i-1][l]) // the surest part counts
				case add <= -1:
					continue
				default:
					add = min(add, 0) - 0.4
				}
			}
			cur[i] = l
			next := used
			next[l] = true
			try(i+1, sum+add, next)
		}
	}
	try(0, 0, [labelCount]bool{})
	return top, best - runner
}

// differs reports whether two ways give the entry another title or employer.
func differs(a, b []label) bool {
	for i := range a {
		if a[i] != b[i] && (a[i] == labelTitle || a[i] == labelOrg || b[i] == labelTitle || b[i] == labelOrg) {
			return true
		}
	}
	return false
}

// take reads the labeled texts from the head.
func (e *entry) take(labels []label, margin float64, score scorer, votes map[string]*[labelCount]float64) {
	for l := labelTitle; l < labelCount; l++ {
		first, last, strength, pattern := -1, -1, math.Inf(-1), 0.0
		for i, x := range labels {
			if x == l {
				if first < 0 {
					first = i
				}
				last = i
				strength = max(strength, score(e.pieces[i], l))
				if v := votes[e.pieces[i].key]; v != nil {
					pattern = max(pattern, v[l])
				}
			}
		}
		if first < 0 {
			continue
		}
		a, b := e.pieces[first], e.pieces[last]
		e.got[l] = strings.TrimSpace(sinceTailRx.ReplaceAllString(strings.ReplaceAll(a.source[a.from:b.to], "\x00", " "), ""))
		e.sure[l] = strength >= 3 || margin >= 1 && pattern >= 2 // at least two others show where it stands
	}
	if e.got[labelOrg] != "" && !e.sure[labelOrg] && e.sure[labelTitle] && unicode.IsUpper(firstRune(e.got[labelOrg])) {
		e.sure[labelOrg] = margin >= 0.8 // a known title leaves little doubt about what stands beside it
	}
	for name, l := range map[string]label{"title": labelTitle, "org": labelOrg, "place": labelPlace} {
		if v := e.labels[name]; v != "" {
			if name == "place" && e.labels["country"] != "" {
				v += ", " + e.labels["country"]
			}
			if name == "org" && e.labels["place"] == "" {
				var at string
				if v, at = splitPlace(v); at != "" {
					e.got[labelPlace], e.sure[labelPlace] = at, true
				}
			}
			e.got[l], e.sure[l] = v, true
		}
	}
	// Whole lines below the date that say nothing of the kind are the beginning of the text.
	for i := len(e.head) - 1; i > e.lead; i-- {
		used := false
		for j, p := range e.pieces {
			used = used || p.line == i && labels[j] != labelNone
		}
		if used {
			break
		}
		e.body = append([]textLine{e.head[i]}, e.body...)
	}
}

// continues reports whether next goes on with the text of line prev.
func continues(prev, next textLine, whole bool) bool {
	return !whole && !next.Bullet && next.Gap <= 0.45 && len(next.Cells) == 1 && (next.Wrapped || strings.HasSuffix(prev.text, "-"))
}

// texts joins the lines of an entry to list items and paragraphs. Lists of technologies come back apart.
func (e *entry) texts(whole bool) (items, tech []string) {
	var prev textLine
	add := func(l textLine) {
		if n := len(items); n > 0 && prev.text != "" && continues(prev, l, whole) {
			items[n-1] = joinText(items[n-1], l.text)
		} else {
			items = append(items, l.text)
		}
	}
	if v := e.labels["text"]; v != "" {
		items = append(items, v)
	}
	if v := e.labels["tech"]; v != "" {
		tech = append(tech, v)
	}
	for _, l := range e.body {
		if !l.Bullet && techList(l.text) {
			tech = append(tech, l.text)
			prev = textLine{}
			continue
		}
		add(l)
		prev = l
	}
	out := items[:0]
	for _, s := range items {
		if s = strings.TrimSpace(s); s != "" {
			out = append(out, cut(s, 2000))
		}
	}
	return out, tech
}

// keptHyphen lists second parts of English compounds: "route-" and "based" keep their hyphen.
var keptHyphen = set(`based|driven|side|time|end|facing|ready|level|party|wide|functional|source|scale|quality|performance|to|in|site|premise|premises|call|term|first|oriented|specific|related|friendly|free|down|up|on|off|the|and|of|house|class|tier|
	platform|region|cloud|tenant|threaded|language|year|month|week|day|person|time|service|native|critical|heavy|like|proof|centric|focused|user|page|line|stack|order|out|over|depth|long|range|grade|standard|house|market|known|built|made|end|speed`)

// joinText joins a wrapped line to the text before it. A hyphen at the end goes when it only divides a word.
func joinText(a, b string) string {
	if !strings.HasSuffix(a, "-") || strings.HasSuffix(a, " -") {
		return a + " " + b
	}
	if strings.ContainsAny(lastWord(a), "/@") { // an address
		return a + b
	}
	next := strings.ToLower(strings.TrimRight(strings.Fields(b + " x")[0], ".,;:)"))
	switch {
	case next == "und" || next == "oder" || next == "bzw" || next == "and" || next == "or":
		return a + " " + b
	case !lowerStart(b) || keptHyphen[next]:
		return a + b
	}
	return strings.TrimSuffix(a, "-") + b
}
