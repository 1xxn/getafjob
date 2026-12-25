package cvimport

import (
	"archive/zip"
	"bytes"
	"encoding/xml"
	"errors"
	"io"
	"path"
	"slices"
	"strconv"
	"strings"

	"github.com/1xxn/getafjob/internal/profile"
)

// docxLayout reads paragraphs, tables, text boxes, page headers and footers of a Word document.
func docxLayout(b []byte) (Layout, error) {
	zr, err := zip.NewReader(bytes.NewReader(b), int64(len(b)))
	if err != nil {
		return Layout{}, profile.ErrFileType
	}
	parts := map[string][]byte{}
	for _, f := range zr.File {
		name := strings.TrimPrefix(f.Name, "/")
		base := path.Base(name)
		if name != "word/document.xml" && name != "word/styles.xml" && name != "word/_rels/document.xml.rels" &&
			(path.Dir(name) != "word" || !strings.HasPrefix(base, "header") && !strings.HasPrefix(base, "footer")) {
			continue
		}
		if f.UncompressedSize64 > maxDocXML {
			return Layout{}, profile.ErrFileTooLarge
		}
		rc, err := f.Open()
		if err != nil {
			return Layout{}, profile.ErrFileType
		}
		data, err := io.ReadAll(io.LimitReader(rc, maxDocXML))
		_ = rc.Close()
		if err != nil {
			return Layout{}, profile.ErrFileType
		}
		parts[name] = data
	}
	if parts["word/document.xml"] == nil {
		return Layout{}, profile.ErrFileType
	}
	d := &wordReader{styles: wordStyles(parts["word/styles.xml"])}
	doc, err := d.part(parts["word/document.xml"])
	if err != nil {
		return Layout{}, err
	}
	l := Layout{Whole: true}
	var edges []Line // headers and footers count when they hold contact data
	for _, kind := range []string{"header", "footer"} {
		for i := range 4 {
			n := ""
			if i > 0 {
				n = strconv.Itoa(i)
			}
			lines, err := d.part(parts["word/"+kind+n+".xml"])
			if err != nil || len(edges) > 0 && kind == "header" {
				continue
			}
			for _, line := range lines {
				if contactLike(line.String()) {
					edges = append(edges, line)
				}
			}
		}
	}
	l.Lines = slices.Concat(edges, doc)
	l.Links = wordLinks(parts["word/_rels/document.xml.rels"])
	return l, nil
}

// wordLinks lists the web addresses of the document's hyperlinks.
func wordLinks(b []byte) []string {
	var rels struct {
		Relationship []struct {
			Target string `xml:"Target,attr"`
			Mode   string `xml:"TargetMode,attr"`
		}
	}
	if len(b) == 0 || xml.Unmarshal(b, &rels) != nil {
		return nil
	}
	var out []string
	for _, r := range rels.Relationship {
		if r.Mode == "External" && len(out) < maxLinks && len(r.Target) < 500 {
			out = append(out, r.Target)
		}
	}
	return out
}

type wordStyle struct {
	heading, title, bold bool
	level                int // of a heading, 1 is the highest
	size                 float64
}

// wordStyles reads which styles are headings: by their name, which Word keeps in English, or their outline level.
func wordStyles(b []byte) map[string]wordStyle {
	out := map[string]wordStyle{}
	var doc struct {
		Style []struct {
			ID   string `xml:"styleId,attr"`
			Name struct {
				Val string `xml:"val,attr"`
			} `xml:"name"`
			PPr struct {
				Outline *struct {
					Val string `xml:"val,attr"`
				} `xml:"outlineLvl"`
			} `xml:"pPr"`
			RPr struct {
				Bold *struct {
					Val string `xml:"val,attr"`
				} `xml:"b"`
				Size struct {
					Val float64 `xml:"val,attr"`
				} `xml:"sz"`
			} `xml:"rPr"`
		} `xml:"style"`
	}
	if len(b) > 0 && xml.Unmarshal(b, &doc) == nil {
		for _, s := range doc.Style {
			name := strings.ToLower(s.Name.Val)
			level := headingLevel(name)
			if o := s.PPr.Outline; o != nil {
				level = headingLevel(o.Val) + 1
			}
			out[s.ID] = wordStyle{
				level:   level,
				heading: strings.HasPrefix(name, "heading") || s.PPr.Outline != nil && s.PPr.Outline.Val != "9",
				title:   name == "title", bold: s.RPr.Bold != nil && s.RPr.Bold.Val != "0" && s.RPr.Bold.Val != "false", size: s.RPr.Size.Val / 2,
			}
		}
	}
	return out
}

// headingLevel is the number at the end of the name of a style.
func headingLevel(name string) int {
	if n := len(name); n > 0 && name[n-1] >= '0' && name[n-1] <= '9' {
		return int(name[n-1] - '0')
	}
	return 0
}

func (d *wordReader) style(id string) wordStyle {
	if s, ok := d.styles[id]; ok {
		return s
	}
	low := strings.ToLower(id)
	return wordStyle{level: headingLevel(low), heading: strings.HasPrefix(low, "heading") || strings.HasPrefix(low, "berschrift") || strings.HasPrefix(low, "überschrift"),
		title: low == "title" || low == "titel"}
}

type wordReader struct{ styles map[string]wordStyle }

// wordPar is the state of the paragraph being read.
type wordPar struct {
	style      wordStyle
	bullet     bool
	cells      []Cell
	cell       Cell
	run        Run
	inText     bool
	inRunProps bool
}

func (p *wordPar) text(s string) {
	if s != "" {
		r := p.run
		r.Text = s
		p.cell = append(p.cell, r)
	}
}

func (p *wordPar) endCell() {
	c := make(Cell, 0, len(p.cell))
	for _, r := range p.cell {
		if r.Text = cleanRun(r.Text); r.Text != "" {
			c = append(c, r)
		}
	}
	if len(c) > 0 {
		p.cells = append(p.cells, c)
	}
	p.cell = nil
}

// wordTable collects the paragraphs of each cell of a row.
type wordTable struct {
	rows [][][]Line
}

// part reads one XML part. The lines of a table row follow each other: the first of each cell side by side, then
// the rest. Text boxes come behind the paragraph they hang on.
func (d *wordReader) part(b []byte) ([]Line, error) {
	if len(b) == 0 {
		return nil, nil
	}
	dec := xml.NewDecoder(bytes.NewReader(b))
	dec.Strict = false
	out := &[]Line{}
	sinks := []*[]Line{out} // where paragraphs go: the body, a table cell, a text box
	var pars []*wordPar     // paragraphs may hold text boxes with paragraphs
	var tables []*wordTable
	gap, skip, size := 0.0, 0, 0
	attr := func(t xml.StartElement, name string) string {
		for _, a := range t.Attr {
			if a.Name.Local == name {
				return a.Value
			}
		}
		return ""
	}
	on := func(t xml.StartElement) bool { v := attr(t, "val"); return v != "0" && v != "false" && v != "none" }
	emit := func(p *wordPar) {
		p.endCell()
		l := tidy(Line{Cells: p.cells, Gap: gap, Heading: p.style.heading && !p.bullet, Level: p.style.level, Bullet: p.bullet})
		if len(l.Cells) == 0 {
			gap = 1
			return
		}
		gap = 0
		sink := sinks[len(sinks)-1]
		*sink = append(*sink, l)
	}
	for size < 4*MaxText {
		tok, err := dec.Token()
		if errors.Is(err, io.EOF) {
			return *out, nil
		}
		if err != nil {
			return nil, profile.ErrFileType
		}
		var p *wordPar
		if len(pars) > 0 {
			p = pars[len(pars)-1]
		}
		switch t := tok.(type) {
		case xml.StartElement:
			if skip > 0 || t.Name.Local == "Fallback" { // a second copy of a text box
				skip++
				continue
			}
			switch name := t.Name.Local; {
			case name == "p" && len(pars) < 32:
				pars = append(pars, &wordPar{})
			case name == "tbl":
				tables = append(tables, &wordTable{})
			case name == "tr" && len(tables) > 0:
				tb := tables[len(tables)-1]
				tb.rows = append(tb.rows, nil)
			case (name == "tc" || name == "txbxContent") && len(sinks) < 32:
				sinks = append(sinks, &[]Line{})
			case p == nil:
			case name == "pStyle":
				p.style = d.style(attr(t, "val"))
				p.run = Run{Bold: p.style.bold || p.style.heading, Size: p.style.size}
				if p.style.title {
					p.run.Size = max(p.run.Size, 20)
				}
			case name == "numPr":
				p.bullet = true
			case name == "outlineLvl":
				p.style.heading, p.style.level = attr(t, "val") != "9", headingLevel(attr(t, "val"))+1
			case name == "r":
				p.run = Run{Bold: p.style.bold || p.style.heading, Size: p.run.Size}
				if p.style.size > 0 {
					p.run.Size = p.style.size
				}
			case name == "rPr":
				p.inRunProps = true
			case name == "b" && p.inRunProps:
				p.run.Bold = on(t)
			case name == "i" && p.inRunProps:
				p.run.Italic = on(t)
			case name == "sz" && p.inRunProps:
				if v, err := strconv.ParseFloat(attr(t, "val"), 64); err == nil && v < 400 {
					p.run.Size = v / 2
				}
			case name == "color" && p.inRunProps:
				if v, err := strconv.ParseUint(attr(t, "val"), 16, 32); err == nil {
					p.run.Color = uint32(v)
				}
			case name == "t":
				p.inText = true
			case name == "tab" && !p.inRunProps:
				p.endCell()
			case name == "br" || name == "cr":
				if attr(t, "type") == "" { // not a page break
					emit(p)
					*p = wordPar{style: p.style, run: p.run}
				}
			case name == "noBreakHyphen":
				p.text("-")
			}
		case xml.EndElement:
			if skip > 0 {
				skip--
				continue
			}
			switch t.Name.Local {
			case "t":
				if p != nil {
					p.inText = false
				}
			case "rPr":
				if p != nil {
					p.inRunProps = false
				}
			case "p":
				if p != nil {
					pars = pars[:len(pars)-1]
					emit(p)
				}
			case "txbxContent":
				if len(sinks) > 1 {
					box := *sinks[len(sinks)-1]
					sinks = sinks[:len(sinks)-1]
					for i := range box {
						box[i].Side = true
					}
					*out = append(*out, box...)
				}
			case "tc":
				if len(sinks) > 1 && len(tables) > 0 {
					tb := tables[len(tables)-1]
					cell := *sinks[len(sinks)-1]
					sinks = sinks[:len(sinks)-1]
					if n := len(tb.rows); n > 0 {
						tb.rows[n-1] = append(tb.rows[n-1], cell)
					}
				}
			case "tbl":
				if n := len(tables); n > 0 {
					tb := tables[n-1]
					tables = tables[:n-1]
					sink := sinks[len(sinks)-1]
					*sink = append(*sink, tb.lines()...)
					gap = 0.5
				}
			}
		case xml.CharData:
			if p != nil && p.inText && skip == 0 {
				size += len(t)
				p.text(string(t))
			}
		}
	}
	return *out, nil
}

// lines puts the rows of a table one below the other. A table that only divides the page into columns, with
// headings in more than one cell of a row, is read column by column.
func (t *wordTable) lines() []Line {
	var out []Line
	for _, row := range t.rows {
		headed, longest := 0, 0
		for _, cell := range row {
			longest = max(longest, len(cell))
			for _, l := range cell {
				if len(l.Cells) == 1 && (l.Heading || sectionOf(l.Cells[0].String()) != "") && len(cell) > 1 {
					headed++
					break
				}
			}
		}
		if headed > 1 {
			width := func(cell []Line) (n int) {
				for _, l := range cell {
					n += len(l.String())
				}
				return n
			}
			main := 0
			for i, cell := range row {
				if width(cell) > width(row[main]) {
					main = i
				}
			}
			for i, cell := range row {
				for _, l := range cell {
					l.Side = l.Side || i != main
					out = append(out, l)
				}
			}
			continue
		}
		first := Line{Gap: 0.5}
		var rest []Line
		for i, cell := range row {
			if len(cell) == 0 {
				continue
			}
			if len(cell[0].Cells) > 0 && (!cell[0].Bullet || i == 0) {
				first.Cells = append(first.Cells, cell[0].Cells...)
				first.Heading = first.Heading || cell[0].Heading && len(row) == 1
				cell = cell[1:]
			}
			if i == 0 && longest > 1 && len(cell) > 0 && len(row) > 1 && isDateText(first.Cells[0].String()) { // the place below the dates
				for _, l := range cell {
					first.Cells = append(first.Cells, l.Cells...)
				}
				continue
			}
			rest = append(rest, cell...)
		}
		if len(first.Cells) > 0 {
			out = append(out, first)
		}
		out = append(out, rest...)
	}
	return out
}
