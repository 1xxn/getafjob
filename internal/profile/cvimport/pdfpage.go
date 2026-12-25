package cvimport

import (
	"math"
	"slices"
	"strings"

	"github.com/ledongthuc/pdf"
)

// Limits of a page: form objects may contain each other.
const (
	maxFormDepth = 6
	maxForms     = 500
	maxLinks     = 200
)

type pdfMatrix [3][3]float64

var pdfIdent = pdfMatrix{{1, 0, 0}, {0, 1, 0}, {0, 0, 1}}

func (x pdfMatrix) mul(y pdfMatrix) pdfMatrix {
	var z pdfMatrix
	for i := range 3 {
		for j := range 3 {
			for k := range 3 {
				z[i][j] += x[i][k] * y[k][j]
			}
		}
	}
	return z
}

func matrixOf(args []pdf.Value) pdfMatrix {
	var m pdfMatrix
	for i := range 6 {
		m[i/2][i%2] = args[i].Float64()
	}
	m[2][2] = 1
	return m
}

func moved(x, y float64) pdfMatrix { return pdfMatrix{{1, 0, 0}, {0, 1, 0}, {x, y, 1}} }

// glyph is a piece of text with its place on the page; Y is the base line and grows upwards.
type glyph struct {
	s            string
	x, y, w      float64
	size         float64
	bold, italic bool
	guessed      bool // w is a guess
	color        uint32
}

type pdfGState struct {
	Tc, Tw, Th, Tl float64
	Tf             *fontDecoder
	Tfs, Trise     float64
	Tm, Tlm, CTM   pdfMatrix
	color          uint32
}

// mark is a small filled shape: many programs draw the bullets of a list instead of writing them.
type mark struct{ x0, x1, y0, y1 float64 }

const maxMarks = 2000

// pageReader collects the glyphs and bullet marks of a page and of the form objects it shows.
type pageReader struct {
	out   []glyph
	marks []mark
	forms int
}

func popAllArgs(stk *pdf.Stack) []pdf.Value {
	n := stk.Len()
	args := make([]pdf.Value, n)
	for i := n - 1; i >= 0; i-- {
		args[i] = stk.Pop()
	}
	return args
}

// extractPDFPage reads the glyphs of p, with /ToUnicode CMaps before /Encoding dictionaries.
func extractPDFPage(p pdf.Page) ([]glyph, []mark) {
	if p.V.IsNull() || p.V.Key("Contents").Kind() == pdf.Null {
		return nil, nil
	}
	r := &pageReader{}
	r.content(p.V.Key("Contents"), p.Resources(), pdfIdent, 0)
	return r.out, r.marks
}

func (r *pageReader) content(strm, resources pdf.Value, ctm pdfMatrix, depth int) {
	decoders := map[string]*fontDecoder{}
	g := pdfGState{Th: 1, Tf: &fontDecoder{scale: 1}, CTM: ctm, Tm: pdfIdent, Tlm: pdfIdent}
	var stack []pdfGState

	show := func(raw string) {
		for _, piece := range g.Tf.decode(raw) {
			if len(r.out) >= maxPDFGlyphs {
				return
			}
			w0 := g.Tf.width(piece)
			if n := len(r.out); piece.str == "\x00" && w0 == 0 && n > 0 && slices.Contains([]string{"A", "O", "U"}, r.out[n-1].s) {
				piece.str = "" // some fonts put the dots of a capital umlaut as a glyph of its own, without its meaning
				r.out[n-1].s = umlauts[r.out[n-1].s]
			}
			trm := pdfMatrix{{g.Tfs * g.Th, 0, 0}, {0, g.Tfs, 0}, {0, g.Trise, 1}}.mul(g.Tm).mul(g.CTM)
			if math.Abs(trm[0][0]) >= math.Abs(trm[0][1]) { // text that runs upwards is decoration
				r.out = append(r.out, glyph{s: piece.str, x: trm[2][0], y: trm[2][1], w: w0 / 1000 * trm[0][0],
					size: math.Abs(trm[1][1]), bold: g.Tf.bold, italic: g.Tf.italic, color: g.color, guessed: g.Tf.guessed})
			}
			tx := w0/1000*g.Tfs + g.Tc
			if piece.str == " " {
				tx += g.Tw
			}
			g.Tm = moved(tx*g.Th, 0).mul(g.Tm)
		}
	}
	// The box around the path being drawn; ended by painting it.
	box, drawn := mark{}, false
	point := func(x, y float64) {
		px, py := x*g.CTM[0][0]+y*g.CTM[1][0]+g.CTM[2][0], x*g.CTM[0][1]+y*g.CTM[1][1]+g.CTM[2][1]
		if !drawn {
			box, drawn = mark{px, px, py, py}, true
		}
		box = mark{min(box.x0, px), max(box.x1, px), min(box.y0, py), max(box.y1, py)}
	}
	paint := func(filled bool) {
		w, h := box.x1-box.x0, box.y1-box.y0
		if filled && drawn && w >= 1 && w <= 6 && h > 0.6*w && h < 1.7*w && len(r.marks) < maxMarks {
			r.marks = append(r.marks, box)
		}
		drawn = false
	}
	nextLine := func(x, y float64) {
		g.Tlm = moved(x, y).mul(g.Tlm)
		g.Tm = g.Tlm
	}

	pdf.Interpret(strm, func(stk *pdf.Stack, op string) {
		args := popAllArgs(stk)
		n := len(args)
		switch {
		case op == "cm" && n == 6:
			g.CTM = matrixOf(args).mul(g.CTM)
		case op == "q":
			if len(stack) < 64 {
				stack = append(stack, g)
			}
		case op == "Q":
			if n := len(stack) - 1; n >= 0 {
				g, stack = stack[n], stack[:n]
			}
		case op == "BT":
			g.Tm, g.Tlm = pdfIdent, pdfIdent
		case op == "T*":
			nextLine(0, -g.Tl)
		case op == "Tc" && n == 1:
			g.Tc = args[0].Float64()
		case op == "Tw" && n == 1:
			g.Tw = args[0].Float64()
		case op == "Tz" && n == 1:
			g.Th = args[0].Float64() / 100
		case op == "TL" && n == 1:
			g.Tl = args[0].Float64()
		case op == "Ts" && n == 1:
			g.Trise = args[0].Float64()
		case op == "TD" && n == 2:
			g.Tl = -args[1].Float64()
			nextLine(args[0].Float64(), args[1].Float64())
		case op == "Td" && n == 2:
			nextLine(args[0].Float64(), args[1].Float64())
		case op == "Tf" && n == 2:
			name := args[0].Name()
			if decoders[name] == nil {
				decoders[name] = newFontDecoder(resources, name)
			}
			g.Tf, g.Tfs = decoders[name], args[1].Float64()
		case op == "Tm" && n == 6:
			g.Tm = matrixOf(args)
			g.Tlm = g.Tm
		case op == "\"" && n == 3:
			g.Tw, g.Tc = args[0].Float64(), args[1].Float64()
			nextLine(0, -g.Tl)
			show(args[2].RawString())
		case op == "'" && n == 1:
			nextLine(0, -g.Tl)
			show(args[0].RawString())
		case op == "Tj" && n == 1:
			show(args[0].RawString())
		case op == "TJ" && n == 1:
			for i := 0; i < args[0].Len(); i++ {
				if el := args[0].Index(i); el.Kind() == pdf.String {
					show(el.RawString())
				} else {
					g.Tm = moved(-el.Float64()/1000*g.Tfs*g.Th, 0).mul(g.Tm)
				}
			}
		case (op == "m" || op == "l") && n == 2:
			point(args[0].Float64(), args[1].Float64())
		case (op == "c" && n == 6) || ((op == "v" || op == "y") && n == 4):
			for i := 0; i < n; i += 2 {
				point(args[i].Float64(), args[i+1].Float64())
			}
		case op == "re" && n == 4:
			x, y := args[0].Float64(), args[1].Float64()
			point(x, y)
			point(x+args[2].Float64(), y+args[3].Float64())
		case op == "f" || op == "F" || op == "f*" || op == "B" || op == "B*" || op == "b" || op == "b*":
			paint(true)
		case op == "S" || op == "s" || op == "n":
			paint(false)
		case op == "g" || op == "rg" || op == "k" || op == "sc" || op == "scn":
			g.color = colorOf(args)
		case op == "cs":
			g.color = 0
		case op == "Do" && n == 1:
			form := resources.Key("XObject").Key(args[0].Name())
			if form.Kind() != pdf.Stream || form.Key("Subtype").Name() != "Form" || depth >= maxFormDepth || r.forms >= maxForms {
				return
			}
			r.forms++
			at := g.CTM
			if m := form.Key("Matrix"); m.Len() == 6 {
				list := make([]pdf.Value, 6)
				for i := range list {
					list[i] = m.Index(i)
				}
				at = matrixOf(list).mul(at)
			}
			res := form.Key("Resources")
			if res.IsNull() {
				res = resources
			}
			r.content(form, res, at, depth+1)
		}
	})
}

// colorOf reads gray, RGB and CMYK operands as 0xRRGGBB in steps of 16, so that rounding does not make two colors.
func colorOf(args []pdf.Value) uint32 {
	var c [4]float64
	for i := range min(len(args), 4) {
		c[i] = min(max(args[i].Float64(), 0), 1)
	}
	var red, green, blue float64
	switch len(args) {
	case 1:
		red, green, blue = c[0], c[0], c[0]
	case 3:
		red, green, blue = c[0], c[1], c[2]
	case 4:
		red, green, blue = (1-c[0])*(1-c[3]), (1-c[1])*(1-c[3]), (1-c[2])*(1-c[3])
	}
	step := func(v float64) uint32 { return uint32(v*15+0.5) * 16 }
	return step(red)<<16 | step(green)<<8 | step(blue)
}

// pageWidth reads the media box, which a page may take from its parents.
func pageWidth(p pdf.Page) float64 {
	v := p.V
	for range 20 {
		if box := v.Key("MediaBox"); box.Len() == 4 {
			return box.Index(2).Float64() - box.Index(0).Float64()
		}
		v = v.Key("Parent")
	}
	return 0
}

// pageLinks lists the web addresses behind the text of p (link annotations).
func pageLinks(p pdf.Page, out []string) []string {
	annots := p.V.Key("Annots")
	for i := 0; i < annots.Len() && len(out) < maxLinks; i++ {
		a := annots.Index(i).Key("A")
		if u := a.Key("URI").RawString(); a.Key("S").Name() == "URI" && u != "" && len(u) < 500 {
			out = append(out, strings.ToValidUTF8(u, ""))
		}
	}
	return out
}
