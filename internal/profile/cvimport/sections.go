package cvimport

import (
	"fmt"
	"strings"
	"unicode"
	"unicode/utf8"
)

// textLine is a line with what the parser asks about it again and again.
type textLine struct {
	Line
	text  string
	style string
}

func newTextLine(l Line) textLine {
	return textLine{Line: l, text: l.String(), style: styleOf(l)}
}

// styleOf describes how a line is set: size, weight, slant, color, capitals. Lines of one kind share it.
func styleOf(l Line) string {
	if len(l.Cells) == 0 || len(l.Cells[0]) == 0 {
		return ""
	}
	r := l.Cells[0][0]
	return fmt.Sprintf("%g %t %t %x %t", r.Size, r.Bold, r.Italic, r.Color, isCaps(l.Cells[0].String()))
}

func isCaps(s string) bool {
	letters := 0
	for _, r := range s {
		if unicode.IsLower(r) {
			return false
		}
		if unicode.IsLetter(r) {
			letters++
		}
	}
	return letters > 2
}

func wordCount(s string) int { return len(strings.Fields(s)) }

// block is a section: the lines below one heading in one column.
type block struct {
	guess bool   // the heading says nothing about what follows
	sec   string // "" before the first heading
	title string
	lines []textLine
}

// weightOf says how much a line stands out.
func weightOf(l textLine) float64 {
	if len(l.Cells) == 0 || len(l.Cells[0]) == 0 {
		return 0
	}
	r := l.Cells[0][0]
	w := r.Size
	if r.Bold {
		w++
	}
	if isCaps(l.Cells[0].String()) {
		w++
	}
	if r.Color != 0 {
		w += 0.5
	}
	return w
}

// blocks splits the lines of both columns at their headings. The usual words name most headings; the style they
// share finds the others.
func blocks(l Layout) []block {
	all := make([]textLine, len(l.Lines))
	for i, line := range l.Lines {
		all[i] = newTextLine(line)
	}
	var out []block
	for _, side := range []bool{false, true} {
		var ls []textLine
		for _, line := range all {
			if line.Side == side {
				ls = append(ls, line)
			}
		}
		if len(ls) > 0 {
			main, normal, styled := headingStyle(ls)
			if main.known < 2 { // the other column shows more
				if m, _, st := headingStyle(all); m.weight > normal {
					main, styled = m, st
				}
			}
			out = append(out, splitBlocks(ls, main, normal, styled)...)
		}
	}
	for i := range out {
		if out[i].guess {
			out[i].sec = sectionByContent(out[i].lines)
		}
	}
	return out
}

// headingStyle finds the style of the headings: the one most of the usual headings have. styled is
// true when hardly anything else uses it, so that every line in it is a heading.
func headingStyle(ls []textLine) (main styleUse, normal float64, styled bool) {
	uses := map[string]*styleUse{}
	body, chars := map[float64]int{}, 0
	seen := map[bool]bool{} // a usual heading in this column
	other := map[string]int{}
	for _, l := range ls {
		body[weightOf(l)] += len(l.text)
		if len(l.Cells) != 1 || l.Bullet {
			continue
		}
		u := uses[l.style]
		if u == nil {
			u = &styleUse{style: l.style, weight: weightOf(l)}
			uses[l.style] = u
		}
		u.lines++
		title := headingText(l)
		if sectionOf(title) != "" || l.Heading {
			u.known++
			seen[l.Side] = true
		}
		if seen[l.Side] {
			u.all++
		}
		if roleScore(title) >= 3 || companyScore(title) >= 3 || placeScore(title) >= 1.5 || len(findDates(title)) > 0 || strings.Contains(title, ",") {
			other[l.style]++
		}
	}
	for w, n := range body {
		if n > chars || n == chars && w < normal {
			normal, chars = w, n
		}
	}
	for style, u := range uses {
		if u.known > main.known || u.known == main.known && u.known > 0 && (u.weight > main.weight || u.weight == main.weight && style < main.style) {
			main = *u
		}
	}
	if main.known == 0 { // headings in a column of their own
		left, work := map[string]int{}, false
		for _, l := range ls {
			if len(l.Cells) > 1 && weightOf(l) > normal {
				if sec := sectionOf(headingText(l)); sec != "" {
					left[l.style]++
					work = work || sec == secExperience || sec == secEducation
				}
			}
		}
		for style, n := range left {
			if work && n >= 3 && n > main.known {
				main = styleUse{style: style, known: n, all: len(ls)}
			}
		}
		if main.known > 0 {
			for _, l := range ls {
				if l.style == main.style {
					main.weight = weightOf(l)
				}
			}
			return main, normal, false
		}
	}
	styled = main.known >= 2 && main.weight > normal && (10*main.known >= 6*main.all || other[main.style] == 0) ||
		main.known == 1 && main.lines >= 3 && main.weight >= normal+2 && other[main.style] == 0
	return main, normal, styled
}

// styleUse counts the lines of one style from the first usual heading on, and how many of them are usual headings.
type styleUse struct {
	style      string
	known, all int
	lines      int // in the whole column
	weight     float64
}

func headingText(l textLine) string { return strings.TrimSuffix(l.Cells[0].String(), ":") }

func splitBlocks(ls []textLine, main styleUse, normal float64, styled bool) []block {
	firstKnown := len(ls)
	level := 0 // the lowest level of the usual headings; deeper ones are titles of stations
	for _, l := range ls {
		if l.Heading && len(l.Cells) == 1 && sectionOf(headingText(l)) != "" && (level == 0 || l.Level < level) {
			level = l.Level
		}
	}
	for i, l := range ls {
		if len(l.Cells) == 1 && !l.Bullet && (sectionOf(headingText(l)) != "" || l.Heading) {
			firstKnown = i
			break
		}
	}

	var out []block
	cur := block{}
	for i, l := range ls {
		sec := ""
		title := headingText(l)
		exact := sectionOf(title)
		switch {
		case l.Bullet || utf8.RuneCountInString(title) > 60:
		case l.Heading && len(l.Cells) == 1 && len(findDates(title)) == 0:
			if sec = exact; sec == "" && (level == 0 || l.Level <= level) {
				sec = stemSection(title)
			}
		case exact != "" && len(l.Cells) == 1:
			if main.known < 2 || l.style == main.style || weightOf(l) >= main.weight || weightOf(l) > normal && l.Gap > 0.5 && !hasBlock(out, cur, exact) {
				sec = exact
			}
		case exact != "" && l.style == main.style && main.weight > normal && main.known > 0:
			sec = exact // the heading stands left of the text
		case styled && l.style == main.style && (i > firstKnown || i > 0 && main.weight > normal+1) && len(l.Cells) == 1 && wordCount(title) <= 7 &&
			len(findDates(title)) == 0 && !strings.HasSuffix(title, ".") && !strings.Contains(title, "@") && !strings.Contains(title, ": "):
			sec = stemSection(title)
		}
		guess := sec == secOther && exact == "" && stemOf(title) == ""
		if sec == "" {
			cur.lines = append(cur.lines, l)
			continue
		}
		out = append(out, cur)
		cur = block{sec: sec, title: title, guess: guess}
		if len(l.Cells) > 1 {
			rest := l.Line
			rest.Cells = rest.Cells[1:]
			cur.lines = append(cur.lines, newTextLine(rest))
		}
	}
	return append(out, cur)
}

func hasBlock(out []block, cur block, sec string) bool {
	if cur.sec == sec {
		return true
	}
	for _, b := range out {
		if b.sec == sec {
			return true
		}
	}
	return false
}

// stemSection names the section of an unusual heading; other when nothing in it says what follows.
func stemSection(s string) string {
	if sec := stemOf(s); sec != "" {
		return sec
	}
	return secOther
}

func stemOf(s string) string {
	w := plainWords(s)
	if single(w) {
		w = strings.ReplaceAll(w, " ", "")
	}
	for _, st := range sectionStems {
		if st.rx.MatchString(w) {
			return st.sec
		}
	}
	return ""
}

// sectionByContent names the section below a heading like "My journey" by what stands in it.
func sectionByContent(ls []textLine) string {
	var work, study, tech, langs, certs, contact, lines int
	for _, e := range splitEntries(ls, false, false) {
		switch {
		case e.date.single:
		case e.isEducation():
			study++
		case roleScore(e.headText()) >= 3 || e.labels["title"] != "":
			work++
		}
	}
	for _, l := range ls {
		lines++
		switch {
		case certRx.MatchString(l.text):
			certs++
		case techList(l.text):
			tech++
		case languageLine(l.text):
			langs++
		case contactLike(l.text):
			contact++
		}
	}
	switch {
	case work > 0 && work >= study:
		return secExperience
	case study > 0:
		return secEducation
	case 2*certs >= lines && certs > 0:
		return secCertificates
	case 2*langs >= lines && langs > 0:
		return secLanguages
	case 3*tech >= lines && tech > 0:
		return secSkills
	case contact > 0:
		return secContact
	}
	return secOther
}
