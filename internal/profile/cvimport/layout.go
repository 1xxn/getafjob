package cvimport

import (
	"cmp"
	"math"
	"regexp"
	"slices"
	"strings"
	"unicode/utf8"

	"golang.org/x/text/unicode/norm"
)

// Layout is the text of a document as the child process hands it over: lines in reading order, with what the page
// says about them beyond their letters.
type Layout struct {
	Lines []Line   `json:"l"`
	Links []string `json:"k,omitempty"` // addresses behind the text
	Whole bool     `json:"w,omitempty"` // every line is a whole paragraph (Word)
}

// Line is one line of a page or one paragraph of a Word file.
type Line struct {
	Cells   []Cell  `json:"c"`
	Gap     float64 `json:"g,omitempty"` // empty space above, in lines
	Indent  float64 `json:"x,omitempty"` // from the left edge of the column, in font sizes
	Wrapped bool    `json:"w,omitempty"` // its first word had no room in the line above
	Bullet  bool    `json:"b,omitempty"`
	Heading bool    `json:"h,omitempty"` // the document calls it a heading
	Level   int     `json:"l,omitempty"` // of that heading, 1 is the highest
	Side    bool    `json:"a,omitempty"` // in the narrower of two columns
}

// Cell is text without a wide gap; a line has several when it is a table row or has something at its right edge.
type Cell []Run

// Run is text of one style.
type Run struct {
	Text   string  `json:"t"`
	Bold   bool    `json:"b,omitempty"`
	Italic bool    `json:"i,omitempty"`
	Color  uint32  `json:"c,omitempty"`
	Size   float64 `json:"s,omitempty"`
}

func (c Cell) String() string {
	var b strings.Builder
	for _, r := range c {
		b.WriteString(r.Text)
	}
	return strings.TrimSpace(b.String())
}

// String joins the cells with two spaces.
func (l Line) String() string {
	parts := make([]string, len(l.Cells))
	for i, c := range l.Cells {
		parts[i] = c.String()
	}
	return strings.Join(parts, "  ")
}

// Text is the document as plain text, one line each, an empty one where the page leaves space.
func (l Layout) Text() string {
	var b strings.Builder
	for i, line := range l.Lines {
		if i > 0 {
			b.WriteByte('\n')
			if line.Gap > 0.6 || line.Side != l.Lines[i-1].Side {
				b.WriteByte('\n')
			}
		}
		if line.Bullet {
			b.WriteString("• ")
		}
		b.WriteString(line.String())
	}
	return b.String()
}

// unwrap joins lines that go on with the one above in the same style. A list item goes on in any style.
func unwrap(ls []Line) []Line {
	out := make([]Line, 0, len(ls))
	for _, l := range ls {
		n := len(out)
		if n > 0 && l.Wrapped && len(out[n-1].Cells) > 1 && !lowerStart(l.String()) && endsWithPlace(out[n-1].String()) {
			l.Wrapped = false
		}
		if n == 0 || !l.Wrapped || l.Bullet || l.Gap > 0.45 || len(l.Cells) != 1 || out[n-1].Side != l.Side || len(out[n-1].Cells) == 0 {
			out = append(out, l)
			continue
		}
		prev := out[n-1]
		last := prev.Cells[len(prev.Cells)-1]
		a, b := last[len(last)-1], l.Cells[0][0]
		if d, _, ok := anchorDate(newTextLine(l)); ok && !d.single || !prev.Bullet && (a.Bold != b.Bold || a.Size != b.Size || a.Color != b.Color) || sectionOf(l.String()) != "" ||
			isDateText(last.String()) || sinceTailRx.MatchString(last.String()) || !prev.Bullet && contactLike(last.String()) && !strings.ContainsRune("-/_.", lastRune(last.String())) || (emailRx.MatchString(l.String()) || bareWebRx.MatchString(l.String())) && !strings.ContainsAny(lastWord(last.String()), "@/") {
			out = append(out, l)
			continue
		}
		joined := joinText(strings.TrimSpace(last.String()), strings.TrimSpace(b.Text))
		cell := slices.Clone(last[:len(last)-1])
		before := strings.TrimSpace(last[:len(last)-1].String())
		a.Text = strings.TrimPrefix(joined, before)
		cell = append(cell, a)
		if len(l.Cells[0]) > 1 {
			if strings.HasSuffix(b.Text, " ") {
				cell[len(cell)-1].Text += " "
			}
			cell = append(cell, l.Cells[0][1:]...)
		}
		prev.Cells = append(slices.Clone(prev.Cells[:len(prev.Cells)-1]), cell)
		out[n-1] = prev
	}
	return out
}

// endsWithPlace reports whether a line ends as the head of a station does: "Developer, Muster GmbH, Berlin".
func endsWithPlace(s string) bool {
	i := strings.LastIndex(s, ", ")
	return i > 0 && placeScore(s[i+2:]) >= 4
}

func lastWord(s string) string { return s[strings.LastIndexByte(s, ' ')+1:] }

// plainLayout makes lines of plain text; two spaces or a tab separate cells.
func plainLayout(text string) Layout {
	var out Layout
	gap := 0.0
	for _, l := range strings.Split(text, "\n") {
		if strings.TrimSpace(l) == "" {
			gap = 1
			continue
		}
		line := Line{Gap: gap}
		if n := len(out.Lines); n > 0 { // plain text has no edge: guess it from the length of the line above
			prev := out.Lines[n-1].String()
			line.Wrapped = gap == 0 && (lowerStart(strings.TrimSpace(l)) && len(prev) > 30 && len(out.Lines[n-1].Cells) == 1 || out.Lines[n-1].Bullet && !strings.ContainsRune(".!?:;", lastRune(prev)) && len(prev) > 40)
		}
		for _, c := range colGapRx.Split(strings.TrimSpace(l), -1) {
			if c = strings.TrimSpace(c); c != "" {
				line.Cells = append(line.Cells, Cell{{Text: c}})
			}
		}
		if line = tidy(line); len(line.Cells) > 0 {
			out.Lines = append(out.Lines, line)
			gap = 0
		}
	}
	return out
}

// The last ones are the signs of the fonts Symbol and Wingdings, which Word uses for its lists; they have no letters of
// their own and stand in the private area.
const bulletRunes = "•·▪●◦‣▸➢➤*○∘■□◆✓✔➔→∙⁃▶►❖" + "\uf0b7\uf0a7\uf0d8\uf0fc\uf076\uf0a8\uf06e\uf06c\uf071\uf0e0\uf0e8\uf02d"

// tidy takes a bullet off the line and drops empty cells.
func tidy(l Line) Line {
	for len(l.Cells) > 0 {
		s := l.Cells[0].String()
		r, n := utf8.DecodeRuneInString(s)
		dash := r == '-' || r == '\u2013' || r == '\u2014'
		if s != "" && !strings.ContainsRune(bulletRunes, r) && (!dash || n < len(s) && s[n] != ' ') && (s != "o" || len(l.Cells) == 1) {
			break
		}
		if s != "" {
			l.Bullet = true
		}
		if n == len(s) {
			l.Cells = l.Cells[1:]
			continue
		}
		c := slices.Clone(l.Cells[0])
		for len(c) > 0 && strings.TrimSpace(c[0].Text) == "" {
			c = c[1:]
		}
		c[0].Text = strings.TrimLeft(strings.TrimLeft(c[0].Text, " "), string(r))
		for len(c) > 1 && strings.TrimSpace(c[0].Text) == "" {
			c = c[1:]
		}
		c[0].Text = strings.TrimLeft(c[0].Text, " ")
		l.Cells = append([]Cell{c}, l.Cells[1:]...)
		break
	}
	l.Cells = slices.DeleteFunc(l.Cells, func(c Cell) bool { return c.String() == "" })
	return l
}

// seg is a cell with its place on the page; y grows downwards here. row numbers the lines of the page.
type seg struct {
	x0, x1, y, size float64
	cell            Cell
	text            string
	bullet          bool
	row             int
}

// segments joins the glyphs of a page to cells.
func segments(glyphs []glyph) []seg {
	glyphs = slices.DeleteFunc(glyphs, func(g glyph) bool { return g.size <= 0.5 || math.IsNaN(g.x+g.y+g.w) || math.IsInf(g.x+g.y+g.w, 0) })
	slices.SortStableFunc(glyphs, func(a, b glyph) int { return cmp.Compare(b.y, a.y) })
	var out []seg
	row := 0
	for from := 0; from < len(glyphs); {
		to := from + 1
		for to < len(glyphs) && glyphs[from].y-glyphs[to].y <= 0.22*min(glyphs[from].size, glyphs[to].size) {
			to++
		}
		line := slices.Clone(glyphs[from:to])
		slices.SortStableFunc(line, func(a, b glyph) int { return cmp.Compare(a.x, b.x) })
		out = append(out, lineSegments(line, row)...)
		row++
		from = to
	}
	return joinRows(out)
}

// lineSegments splits the glyphs of one base line at wide gaps and icons, and finds the spaces between words.
func lineSegments(line []glyph, row int) []seg {
	var out []seg
	var cur []glyph // with spaces as glyphs without width
	flush := func() {
		if len(cur) > 0 {
			out = append(out, segment(cur, row))
		}
		cur = nil
	}
	space, spaceAt, pending := false, 0.0, ""
	for _, g := range line {
		if mark, ok := accents[g.s]; ok { // TeX prints the dots of an umlaut as a glyph over its letter
			if n := len(cur); n > 0 && g.x+g.w/2 < cur[n-1].x+cur[n-1].w {
				cur[n-1].s = norm.NFC.String(cur[n-1].s + mark)
			} else {
				pending = mark
			}
			continue
		}
		if pending != "" && strings.TrimSpace(g.s) != "" {
			g.s, pending = norm.NFC.String(g.s+pending), ""
		}
		switch {
		case g.s == iconMark || isIcon(g.s):
			flush()
			space = false
			continue
		case strings.TrimSpace(g.s) == "":
			if g.s != "" {
				space, spaceAt = true, g.x
			}
			continue
		}
		if len(cur) > 0 {
			prev := cur[len(cur)-1]
			em := max(g.size, prev.size)
			gap := g.x - (prev.x + prev.w)
			switch {
			case g.s == prev.s && math.Abs(g.x-prev.x) < 0.1*em:
				continue // printed twice to look bold
			case gap > 1.45*em || !space && !g.guessed && gap > 0.65*em:
				flush()
			case space && g.x-spaceAt > 0.05*em: // one without width is a place where the word could divide
				cur = append(cur, glyph{s: " ", x: prev.x + prev.w, w: gap, size: prev.size})
			}
		}
		space = false
		cur = append(cur, g)
	}
	flush()
	return out
}

// accents are the marks that stand alone, and what they are on a letter.
var accents = map[string]string{"\u0308": "\u0308", "¨": "\u0308", "\u0301": "\u0301", "´": "\u0301", "\u0300": "\u0300", "\u0302": "\u0302", "\u0303": "\u0303", "\u030a": "\u030a", "˚": "\u030a", "\u030c": "\u030c", "ˇ": "\u030c"}

func isIcon(s string) bool {
	r, n := utf8.DecodeRuneInString(s)
	return n == len(s) && n > 0 && r >= 0xE000 && r <= 0xF8FF
}

// segment builds a cell. The space between letters is judged against the usual one in the cell, because headings
// are often spaced out.
func segment(gs []glyph, row int) seg {
	gaps := make([]float64, 0, len(gs))
	for i := 1; i < len(gs); i++ {
		if gs[i].s != " " && gs[i-1].s != " " {
			gaps = append(gaps, (gs[i].x-gs[i-1].x-gs[i-1].w)/max(gs[i].size, gs[i-1].size))
		}
	}
	usual := 0.0
	if len(gaps) >= 3 {
		slices.Sort(gaps)
		usual = max(gaps[len(gaps)/2], 0)
	}
	s := seg{x0: gs[0].x, x1: gs[len(gs)-1].x + gs[len(gs)-1].w, y: -gs[0].y, row: row}
	sizes := map[float64]int{}
	var b strings.Builder
	style := gs[0]
	flush := func() {
		if t := cleanRun(b.String()); t != "" {
			s.cell = append(s.cell, Run{Text: t, Bold: style.bold, Italic: style.italic, Color: style.color, Size: round(style.size)})
		}
		b.Reset()
	}
	for i, g := range gs {
		if g.s == " " {
			b.WriteByte(' ')
			continue
		}
		if i > 0 && gs[i-1].s != " " && g.x-gs[i-1].x-gs[i-1].w > (0.19+usual)*max(g.size, gs[i-1].size) {
			b.WriteByte(' ')
		}
		if g.bold != style.bold || g.italic != style.italic || g.color != style.color || math.Abs(g.size-style.size) > 0.4 {
			flush()
			style = g
		}
		b.WriteString(g.s)
		sizes[round(g.size)]++
	}
	flush()
	best := 0
	for size, n := range sizes {
		if n > best || n == best && size > s.size {
			s.size, best = size, n
		}
	}
	s.text = s.cell.String()
	return s
}

func round(f float64) float64 { return math.Round(f*2) / 2 }

// joinRows numbers the lines so that texts of different size side by side share one, and hangs lone bullets onto
// their text.
func joinRows(segs []seg) []seg {
	overlap := func(a, b seg) bool { return a.x0 < b.x1 && b.x0 < a.x1 }
	first := 0 // of the row before
	for i := 1; i < len(segs); i++ {
		if segs[i].row == segs[i-1].row {
			continue
		}
		end := i
		for end < len(segs) && segs[end].row == segs[i].row {
			end++
		}
		near := segs[i].y-segs[first].y < 0.45*min(segs[i].size, segs[first].size)
		for _, a := range segs[first:i] {
			for _, b := range segs[i:end] {
				near = near && !overlap(a, b)
			}
		}
		if near {
			for j := i; j < end; j++ {
				segs[j].row = segs[first].row
			}
		} else {
			first = i
		}
	}
	slices.SortStableFunc(segs, func(a, b seg) int {
		return cmp.Or(cmp.Compare(a.row, b.row), cmp.Compare(a.x0, b.x0))
	})
	var out []seg
	for i := 0; i < len(segs); i++ {
		s := segs[i]
		if t := tidy(Line{Cells: []Cell{s.cell}}); t.Bullet {
			if len(t.Cells) == 0 {
				if i+1 < len(segs) && segs[i+1].row == s.row && segs[i+1].x0-s.x1 < 4*s.size {
					segs[i+1].bullet = true
				}
				continue
			}
			s.bullet, s.cell, s.text = true, t.Cells[0], t.Cells[0].String()
		}
		if s.text != "" {
			out = append(out, s)
		}
	}
	return out
}

// markBullets finds the text behind each drawn bullet.
func markBullets(segs []seg, marks []mark) {
	if len(segs) > maxPageSegs {
		return
	}
	var sure []float64 // where bullets stand
	type doubt struct {
		seg int
		x   float64
	}
	var doubts []doubt
	for _, m := range marks {
		best := -1
		for i, s := range segs {
			middle, gap := s.y+(m.y0+m.y1)/2, s.x0-m.x1
			if middle > 0.05*s.size && middle < 0.75*s.size && gap > 0.1*s.size && gap < 3*s.size && (m.x1-m.x0) < 0.6*s.size && (best < 0 || s.x0 < segs[best].x0) {
				best = i
			}
		}
		if best < 0 {
			continue
		}
		alone := true
		for _, s := range segs { // a dot behind a text is a rating or a separator
			alone = alone && !(s.row == segs[best].row && s.x1 <= m.x0+1 && m.x0-s.x1 < 3*s.size)
		}
		if alone {
			segs[best].bullet = true
			sure = append(sure, m.x0)
		} else {
			doubts = append(doubts, doubt{best, m.x0})
		}
	}
	for _, d := range doubts { // in line with the others: the text on its left is a cell of a table
		if slices.ContainsFunc(sure, func(x float64) bool { return math.Abs(x-d.x) < 0.5 }) {
			segs[d.seg].bullet = true
		}
	}
}

// dropRepeats removes page numbers and what is printed on every page.
func dropRepeats(pages [][]seg) {
	const edge = 3
	seen := map[string]int{}
	rows := func(p []seg) (list [][]seg) {
		for i := 0; i < len(p); {
			j := i
			for j < len(p) && p[j].row == p[i].row {
				j++
			}
			list = append(list, p[i:j])
			i = j
		}
		return list
	}
	key := func(row []seg) string {
		var b strings.Builder
		for _, s := range row {
			b.WriteString(digitRx.ReplaceAllString(s.text, "#") + " ")
		}
		return b.String()
	}
	atEdge := func(i, n int) bool { return i < edge || i >= n-edge }
	for _, p := range pages {
		list := rows(p)
		here := map[string]bool{}
		for i, r := range list {
			if k := key(r); atEdge(i, len(list)) && !here[k] {
				here[k] = true
				seen[k]++
			}
		}
	}
	kept := map[string]bool{}
	for n, p := range pages {
		list := rows(p)
		out := p[:0:0]
		for i, r := range list {
			k := key(r)
			if atEdge(i, len(list)) {
				if pageNoRx.MatchString(strings.TrimSpace(k)) {
					continue
				}
				if seen[k] > 1 && len(pages) > 1 {
					if kept[k] || !strings.Contains(k, "@") {
						continue
					}
					kept[k] = true
				}
			}
			out = append(out, r...)
		}
		pages[n] = out
	}
}

// pageLayout puts the cells of a page into reading order.
// edge is where a line of these cells would have to wrap.
func pageLayout(segs []seg, side bool, edge float64) []Line {
	return cutPage(segs, side, edge, maxCuts)
}

// Limits of the search for columns: a CV has a few, a hostile file thousands.
const (
	maxCuts     = 12
	maxPageSegs = 4000
)

func cutPage(segs []seg, side bool, edge float64, cuts int) []Line {
	if len(segs) == 0 {
		return nil
	}
	c, ok := colCut{}, false
	if cuts > 0 && len(segs) <= maxPageSegs {
		c, ok = bestCut(segs)
	}
	if !ok {
		return plainLines(segs, side, edge)
	}
	var above, left, right, below []seg
	for _, s := range segs {
		switch {
		case s.row < c.from:
			above = append(above, s)
		case s.row > c.to:
			below = append(below, s)
		case s.x1 <= c.x+0.5:
			left = append(left, s)
		default:
			right = append(right, s)
		}
	}
	out := cutPage(above, side, edge, cuts-1)
	if c.columns {
		leftSide := extent(left) < extent(right)
		start, _ := bounds(right)
		out = append(out, cutPage(left, side || leftSide, min(start-0.7*medianSize(left), edge), cuts-1)...)
		out = append(out, cutPage(right, side || !leftSide, edge, cuts-1)...)
	} else {
		out = append(out, tableLines(left, right, side, edge)...)
	}
	return append(out, cutPage(below, side, edge, cuts-1)...)
}

func extent(segs []seg) float64 {
	x0, x1 := bounds(segs)
	return x1 - x0
}

// bounds are the left and right edge of the cells.
func bounds(segs []seg) (x0, x1 float64) {
	if len(segs) == 0 {
		return 0, 0
	}
	x0, x1 = math.Inf(1), math.Inf(-1)
	for _, s := range segs {
		x0, x1 = min(x0, s.x0), max(x1, s.x1)
	}
	return x0, x1
}

// colCut is a vertical gap between two groups of cells over the rows from to to.
type colCut struct {
	x        float64
	from, to int
	columns  bool // two columns read one after the other, else a table read row by row
	score    float64
}

// bestCut finds the gap that splits the page best: columns before tables, the longest first.
func bestCut(segs []seg) (colCut, bool) {
	x0, x1 := bounds(segs)
	if x1-x0 < 40 || x1-x0 > 5000 {
		return colCut{}, false
	}
	var best colCut
	step := max((x1-x0)/250, 1)
	seen := map[[3]int]bool{}
	for x := x0 + step; x < x1; x += step {
		for i := 0; i < len(segs); {
			// The longest run of rows from i that no cell crosses at x.
			j := i
			for j < len(segs) && (segs[j].x1 <= x || segs[j].x0 >= x) {
				j++
			}
			if j < len(segs) { // the crossing row does not belong to the run
				row := segs[j].row
				for j > i && segs[j-1].row == row {
					j--
				}
			}
			next := j
			for next < len(segs) && next < j+1 {
				row := segs[next].row
				for next < len(segs) && segs[next].row == row {
					next++
				}
			}
			run := segs[i:j]
			i = max(next, i+1)
			if len(run) < 4 {
				continue
			}
			leftEdge := 0
			for _, s := range run {
				if s.x1 <= x {
					leftEdge = max(leftEdge, int(s.x1))
				}
			}
			k := [3]int{run[0].row, run[len(run)-1].row, leftEdge}
			if seen[k] {
				continue
			}
			seen[k] = true
			if c, ok := judge(run, x); ok && (c.columns && !best.columns || c.columns == best.columns && c.score > best.score) {
				best = c
			}
		}
	}
	return best, best.score > 0
}

// judge says whether the rows of a run are two columns or a table around x.
func judge(run []seg, x float64) (colCut, bool) {
	split := func() (left, right []seg) {
		for _, s := range run {
			if s.x1 <= x {
				left = append(left, s)
			} else {
				right = append(right, s)
			}
		}
		return left, right
	}
	left, right := split()
	if len(left) == 0 || len(right) == 0 {
		return colCut{}, false
	}
	// What stands alone above both, such as the name, belongs to neither.
	leftNarrow := extent(left) < extent(right)
	body := medianSize(run)
	start := max(left[0].row, right[0].row)
	for len(run) > 0 && run[0].row < start && ((run[0].x1 <= x) != leftNarrow || run[0].size > 1.2*body) {
		run = run[1:]
	}
	left, right = split()
	run = belowDates(run, left, right)
	left, right = split()
	if len(left) < 2 || len(right) < 2 {
		return colCut{}, false
	}
	l1, r0 := math.Inf(-1), math.Inf(1)
	for _, s := range left {
		l1 = max(l1, s.x1)
	}
	for _, s := range right {
		r0 = min(r0, s.x0)
	}
	gutter := (r0 - l1) / body
	if gutter < 0.7 {
		return colCut{}, false
	}
	c := colCut{x: (l1 + r0) / 2, from: run[0].row, to: run[len(run)-1].row}
	rowsOf := func(segs []seg) int {
		n, last := 0, -1
		for _, s := range segs {
			if s.row != last {
				n, last = n+1, s.row
			}
		}
		return n
	}
	nl, nr := rowsOf(left), rowsOf(right)
	c.score = float64(nl+nr) + min(gutter, 20)/100
	narrow, wide := left, right
	if chars(right) < chars(left) {
		narrow, wide = right, left
	}
	c.columns = min(nl, nr) >= 3 && separate(narrow, wide)
	if !c.columns {
		c.score = float64(min(nl, nr)) + min(gutter, 20)/100
	}
	return c, true
}

// belowDates cuts the run where the narrow side has its first heading when dates stand above it beside their
// text: there a table ends and columns begin.
func belowDates(run, left, right []seg) []seg {
	narrow, wide := left, right
	if chars(right) < chars(left) {
		narrow, wide = right, left
	}
	rows := map[int]bool{}
	for _, s := range wide {
		rows[s.row] = true
	}
	dates := 0
	for _, s := range narrow {
		if sectionOf(s.text) != "" && !strings.HasSuffix(s.text, ":") {
			if dates == 0 {
				return run
			}
			for i := range run {
				if run[i].row >= s.row {
					return run[i:]
				}
			}
		}
		if rows[s.row] && isDateText(s.text) {
			dates++
		}
	}
	return run
}

func chars(segs []seg) int {
	n := 0
	for _, s := range segs {
		n += len(s.text)
	}
	return n
}

func medianSize(segs []seg) float64 {
	sizes := make([]float64, len(segs))
	for i, s := range segs {
		sizes[i] = s.size
	}
	slices.Sort(sizes)
	return max(sizes[len(sizes)/2], 1)
}

// separate reports whether two groups of cells side by side are columns of their own. In a table the narrow side
// holds dates or labels that stand on one line with their text; columns have headings on both sides.
func separate(narrow, wide []seg) bool {
	// A usual heading with text on its line is a label ("Languages | Go, Java"), unless that is a heading, too.
	label := map[int]bool{}
	for _, s := range slices.Concat(narrow, wide) {
		label[s.row] = label[s.row] || sectionOf(s.text) == ""
	}
	headings := func(segs []seg) int {
		n := 0
		for _, s := range segs {
			if sectionOf(s.text) != "" && !strings.HasSuffix(s.text, ":") && !label[s.row] {
				n++
			}
		}
		return n
	}
	rows := map[int]bool{}
	beside := map[int]bool{} // rows that hold nothing but a date on the wide side
	for i, s := range wide {
		rows[s.row] = true
		beside[s.row] = isDateText(s.text) && (i == 0 || wide[i-1].row != s.row || beside[s.row])
	}
	alone := map[int]int{} // cells of the narrow side by row
	for _, s := range narrow {
		alone[s.row]++
	}
	dated, datedRows, keys, aligned, n := 0, 0, 0, 0, 0
	for i, s := range narrow {
		if sectionOf(s.text) != "" && !rows[s.row] {
			continue
		}
		n++
		if rows[s.row] {
			aligned++
		}
		if rows[s.row] && isDateText(s.text) || beside[s.row] {
			datedRows++
			if isDateText(s.text) && alone[s.row] == 1 {
				keys++
			}
		}
		if isDateText(s.text) || i > 0 && isDateText(narrow[i-1].text) && s.row-narrow[i-1].row == 1 {
			dated++
		}
	}
	if n == 0 {
		return true
	}
	hn, hw := headings(narrow), headings(wide)
	switch {
	case keys >= 2 && 10*aligned >= 9*n: // every date stands on a line with its text
		return false
	case hn > 0 && hw > 0:
		return true
	case (hw == 0 || hn == 0) && (datedRows >= 2 || datedRows == 1 && n <= 8):
		return false
	case 2*dated >= n:
		return false
	case hn > 0 && hw == 0 && 10*aligned < 9*n && 5*dated < n:
		return true
	}
	return 4*aligned < 3*n
}

// plainLines makes a line of each row.
func plainLines(segs []seg, side bool, edge float64) []Line {
	x0, x1 := bounds(segs)
	// The usual distance of two lines, and whether some stand further apart: then a list has its items apart and
	// what stands close belongs together.
	pitch, loose := math.Inf(1), false
	step := func(i int) float64 { return (segs[i].y - segs[i-1].y) / segs[i].size }
	for i := 1; i < len(segs); i++ {
		if segs[i].row != segs[i-1].row && segs[i].y > segs[i-1].y {
			pitch = min(pitch, step(i))
		}
	}
	for i := 1; i < len(segs); i++ {
		loose = loose || segs[i].row != segs[i-1].row && step(i) > 1.12*pitch && step(i) < 2*pitch
	}
	narrow := len(segs) > 0 && edge-x0 < 30*segs[0].size
	var out []Line
	lastY, lastSize, lastEnd := 0.0, 0.0, 0.0
	item := math.Inf(1) // where the text of the list item above begins
	for i := 0; i < len(segs); {
		s := segs[i]
		l := Line{Side: side, Bullet: s.bullet, Indent: round((s.x0 - x0) / s.size)}
		if i > 0 {
			l.Gap = max(math.Round(((s.y-lastY)/(1.25*max(s.size, lastSize))-1)*10)/10, 0)
			word, _, _ := strings.Cut(s.text, " ")
			before := segs[i-1].text
			end := lastEnd + 0.2*s.size + (s.x1-s.x0)*float64(len(word))/float64(max(len(s.text), 1))
			l.Wrapped = !s.bullet && math.Abs(s.x0-item) < 0.3*s.size && math.Abs(s.size-lastSize) < 0.1 && step(i) < 1.6 && end > x0+0.75*(x1-x0) || step(i) < 1.1*pitch && (lowerStart(s.text) && lastEnd > x0+0.6*(x1-x0) && end > x0+0.75*(x1-x0) ||
				end > edge-0.8*s.size && (!narrow || loose || openEndRx.MatchString(before)) ||
				!s.bullet && math.Abs(s.x0-item) < 0.3*s.size && lastEnd > x0+0.6*(x1-x0))
		}
		switch {
		case s.bullet && s.x0 > x0+0.8*s.size:
			item = s.x0
		case !l.Wrapped:
			item = math.Inf(1)
		}
		for j := i; i < len(segs) && segs[i].row == segs[j].row; i++ {
			l.Cells = append(l.Cells, segs[i].cell)
			lastEnd = segs[i].x1
		}
		lastY, lastSize = s.y, s.size
		if n := len(out); n > 0 && len(out[n-1].Cells) > 1 && l.Indent == out[n-1].Indent && l.Gap <= 0.2 && dateGoesOn(out[n-1].Cells[0].String(), l.Cells[0].String()) {
			prev := &out[n-1]
			prev.Cells[0] = append(append(slices.Clone(prev.Cells[0]), Run{Text: " "}), l.Cells[0]...)
			if l.Cells = l.Cells[1:]; len(l.Cells) == 0 {
				continue
			}
		}
		out = append(out, l)
	}
	return out
}

// dateGoesOn reports whether next is the end of a range that had no room beside the text: "Jun 2019 - Aug", "2019".
func dateGoesOn(prev, next string) bool {
	return isDateText(prev) && !dateTextComplete(prev) && isDateText(next) && isDateText(prev+" "+next) && dateTextComplete(prev+" "+next)
}

// tableLines reads a table with dates or labels in one of its two columns: each of those starts a row, and what
// wraps in its cell is joined, so that the text beside it is not torn apart.
func tableLines(left, right []seg, side bool, edge float64) []Line {
	key := left
	if chars(right) < chars(left) {
		key = right
	}
	keyLeft := len(key) > 0 && len(left) > 0 && &key[0] == &left[0]
	body := right
	if !keyLeft {
		body = left
		start, _ := bounds(key)
		edge = min(edge, start)
	}
	var starts []seg // one per key cell; further parts are moved to its row
	for _, s := range key {
		if n := len(starts); n > 0 && s.row != starts[n-1].row {
			prev := &starts[n-1]
			last := prev.text
			near := s.y-prev.y < 3.2*s.size
			switch {
			case near && wraps(last, s.text):
				prev.cell = append(append(slices.Clone(prev.cell), Run{Text: " "}), s.cell...)
				prev.text = prev.cell.String()
				continue
			case near && keyLeft && isDateText(last) && !isDateText(s.text) && sectionOf(s.text) == "" && !strings.HasSuffix(s.text, ":"):
				s.row = prev.row // the place below the dates
			}
		}
		starts = append(starts, s)
	}
	all := append(slices.Clone(body), starts...)
	slices.SortStableFunc(all, func(a, b seg) int {
		return cmp.Or(cmp.Compare(a.row, b.row), cmp.Compare(a.x0, b.x0))
	})
	return plainLines(all, side, edge)
}

// openEndRx is an end of a line after which something must follow.
var openEndRx = regexp.MustCompile(`(?i)(?:[,(/&-]|\s(?:und|oder|and|or|of|for|the|in|im|at|to|with|a|an|der|die|das|des|dem|den|von|vom|für|mit|zur|zum|bei|beim|als|auf|an))$`)

var andRx = regexp.MustCompile(`(?i)\s(?:und|and|&)$`)

// wraps reports whether next is the rest of a date or word that did not fit into a narrow cell.
func wraps(prev, next string) bool {
	last := lastRune(prev)
	if sectionOf(prev) != "" || emailRx.MatchString(next) || bareWebRx.MatchString(next) || isDateText(next) && dateTextComplete(next) && !strings.ContainsRune("-\u2013\u2014", last) {
		return false
	}
	return strings.ContainsRune("-/\u2013\u2014", last) || strings.ContainsRune("-\u2013\u2014", firstRune(next)) ||
		isDateText(prev) && yearRx.MatchString(next) && !dateTextComplete(prev) || lowerStart(next) || andRx.MatchString(prev)
}
