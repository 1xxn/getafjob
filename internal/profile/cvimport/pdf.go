package cvimport

import (
	"encoding/hex"
	"io"
	"math"
	"regexp"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf16"
	"unicode/utf8"

	"github.com/ledongthuc/pdf"
)

const (
	maxCMapEntries = 65536
	maxRangeSpan   = 4096
	maxPDFGlyphs   = 4 * MaxText
)

type cmapRange struct {
	lo, hi string
}

// toUnicodeCMap maps raw font codes to UTF-8 strings from a font's /ToUnicode CMap (ISO 32000-1 §9.10.2).
type toUnicodeCMap struct {
	space   [4][]cmapRange
	mapping [4]map[string]string
}

type fontDecoder struct {
	font     pdf.Font
	hasFont  bool
	baseName string
	toUni    *toUnicodeCMap
	fallback pdf.TextEncoding
	// names are the glyph names of the font's /Differences; they decode codes the ToUnicode CMap lacks, such as
	// the "fi" ligature of LaTeX fonts (/uniFB01).
	names map[int]string
	// icon marks a symbol font (Font Awesome, Marvosym, ...): its glyphs are pictures, not text.
	icon bool
	// widths are the glyph widths by code in thousandths of the font size; missing is the width of all others.
	widths  map[int]float64
	missing float64
	// scale turns glyph space into thousandths; only Type 3 fonts have another one than 1.
	scale        float64
	bold, italic bool
	unreadable   bool // composite font without ToUnicode
	guessed      bool // the file gives no widths
	bitmap       bool // Type 3, as TeX makes them of its bitmap fonts: codes follow the encodings of TeX
}

// iconMark stands for a glyph that is a picture. It separates what is before and behind it.
const iconMark = "\uE000"

// iconFonts are base font names whose glyphs are icons; LaTeX CVs put them before e-mail, phone and profile links.
var iconFonts = []string{"fontawesome", "academicons", "marvosym", "fontello", "materialicons", "octicons", "ifsym"}

func iconFont(base string) bool {
	b := strings.ToLower(base)
	for _, f := range iconFonts {
		if strings.Contains(b, f) {
			return true
		}
	}
	return false
}

// texGlyphs are the codes below 32 of the T1 encoding (16 to 31) and the ligatures of OT1 (11 to 15).
var texGlyphs = map[int]string{11: "ff", 12: "fi", 13: "fl", 14: "ffi", 15: "ffl", 16: "\u201c", 17: "\u201d", 18: "\u201e", 19: "«", 20: "»",
	21: "\u2013", 22: "\u2014", 25: "ı", 27: "ff", 28: "fi", 29: "fl", 30: "ffi", 31: "ffl", 255: "ß"}

// ligatureGlyphs are the glyph names of ligatures that fonts use without a uniXXXX name.
var ligatureGlyphs = map[string]string{
	"fi": "fi", "fl": "fl", "ff": "ff", "ffi": "ffi", "ffl": "ffl", "f_i": "fi", "f_l": "fl", "f_f": "ff",
	"f_f_i": "ffi", "f_f_l": "ffl", "f_t": "ft", "s_t": "st",
}

// glyphText reads the text of a glyph name: uniXXXX (one or more code points), uXXXX[XX] and ligatures.
func glyphText(name string) (string, bool) {
	if s, ok := ligatureGlyphs[name]; ok {
		return s, true
	}
	if hexs, ok := strings.CutPrefix(name, "uni"); ok && len(hexs) >= 4 && len(hexs)%4 == 0 {
		var out []rune
		for i := 0; i < len(hexs); i += 4 {
			b, err := hex.DecodeString(hexs[i : i+4])
			if err != nil {
				return "", false
			}
			out = append(out, rune(b[0])<<8|rune(b[1]))
		}
		return string(out), true
	}
	if hexs, ok := strings.CutPrefix(name, "u"); ok && len(hexs) >= 4 && len(hexs) <= 6 {
		r, err := strconv.ParseUint(hexs, 16, 32)
		if err != nil || strings.ToUpper(hexs) != hexs || r > unicode.MaxRune {
			return "", false
		}
		return string(rune(r)), true
	}
	return "", false
}

// differences reads the glyph names of a font's /Encoding /Differences array (code, then names from that code).
func differences(f pdf.Font) map[int]string {
	enc := f.V.Key("Encoding")
	if enc.Kind() != pdf.Dict {
		return nil
	}
	diff := enc.Key("Differences")
	if diff.Kind() != pdf.Array {
		return nil
	}
	out := map[int]string{}
	code := 0
	for i := 0; i < diff.Len() && i < 1024; i++ {
		v := diff.Index(i)
		switch v.Kind() {
		case pdf.Integer:
			code = int(v.Int64())
		case pdf.Name:
			if code >= 0 && code < 256 {
				out[code] = v.Name()
			}
			code++
		case pdf.Null, pdf.Bool, pdf.Real, pdf.String, pdf.Dict, pdf.Array, pdf.Stream:
		}
	}
	return out
}

func newFontDecoder(resources pdf.Value, name string) *fontDecoder {
	f := pdf.Font{V: resources.Key("Font").Key(name)}
	if f.V.IsNull() {
		return &fontDecoder{scale: 1}
	}
	base := f.BaseFont()
	if i := strings.IndexByte(base, '+'); i >= 0 {
		base = base[i+1:]
	}
	d := &fontDecoder{font: f, hasFont: true, baseName: base, fallback: f.Encoder(), names: differences(f), icon: iconFont(base), scale: 1}
	if s := f.V.Key("ToUnicode"); s.Kind() == pdf.Stream {
		d.toUni = parseToUnicodeCMap(s)
	}
	desc := f.V.Key("FontDescriptor")
	switch f.V.Key("Subtype").Name() {
	case "Type0":
		cid := f.V.Key("DescendantFonts").Index(0)
		desc = cid.Key("FontDescriptor")
		d.cidWidths(cid)
		if d.toUni == nil && strings.HasPrefix(f.V.Key("Encoding").Name(), "Identity") {
			d.fallback = nil
			d.unreadable = true
		}
	case "Type3":
		d.bitmap = d.toUni == nil
		if m := f.V.Key("FontMatrix").Index(0).Float64(); m != 0 {
			d.scale = math.Abs(m) * 1000
		}
	}
	low := strings.ToLower(base)
	d.bold = boldRx.MatchString(low) || desc.Key("FontWeight").Float64() >= 600 || desc.Key("Flags").Int64()&(1<<18) != 0
	d.italic = strings.Contains(low, "italic") || strings.Contains(low, "oblique") || desc.Key("ItalicAngle").Float64() != 0
	return d
}

var boldRx = regexp.MustCompile(`bold|black|heavy|semibold|demi|cmbx|sfbx|ebx\d|-bd|,bd`)

// cidWidths reads the widths of a composite font (ISO 32000-1 §9.7.4.3): "code [w w ...]" or "first last w".
func (d *fontDecoder) cidWidths(cid pdf.Value) {
	d.widths, d.missing = map[int]float64{}, 1000
	if dw := cid.Key("DW"); dw.Kind() == pdf.Integer || dw.Kind() == pdf.Real {
		d.missing = dw.Float64()
	}
	w := cid.Key("W")
	for i := 0; i+1 < w.Len() && len(d.widths) < maxCMapEntries; {
		first := int(w.Index(i).Int64())
		if list := w.Index(i + 1); list.Kind() == pdf.Array {
			for j := 0; j < list.Len() && j < maxCMapEntries; j++ {
				d.widths[first+j] = list.Index(j).Float64()
			}
			i += 2
			continue
		}
		last, width := int(w.Index(i+1).Int64()), w.Index(i+2).Float64()
		for c := first; c <= last && c-first < maxRangeSpan; c++ {
			d.widths[c] = width
		}
		i += 3
	}
}

// named decodes a one-byte code by its glyph name when that name says what text it is.
func (d *fontDecoder) named(code int) (string, bool) {
	if s, ok := texGlyphs[code]; ok && d.bitmap {
		return s, true
	}
	if name, ok := d.names[code]; ok {
		return glyphText(name)
	}
	return "", false
}

// width is the advance of a glyph in thousandths of the font size.
func (d *fontDecoder) width(g glyphPiece) float64 {
	if !d.hasFont {
		return 0
	}
	if d.widths != nil {
		if w, ok := d.widths[g.code]; ok {
			return w
		}
		return d.missing
	}
	if w := d.font.Width(g.code); w > 0 {
		return w * d.scale
	}
	d.guessed = true
	return usualWidth(g.str)
}

// usualWidth stands in for the widths of the standard fonts, which a file need not carry: about Helvetica.
func usualWidth(s string) float64 {
	r, _ := utf8.DecodeRuneInString(s)
	switch {
	case strings.ContainsRune(" .,:;|!'()[]ijltfI/-", r):
		return 278
	case r == 'm' || r == 'w' || r == 'M' || r == 'W':
		return 833
	case unicode.IsUpper(r):
		return 690
	}
	return 540
}

type glyphPiece struct {
	code int
	str  string
}

func (d *fontDecoder) decode(raw string) []glyphPiece {
	if raw == "" {
		return nil
	}
	if d.unreadable { // codes without a known meaning are no text
		return nil
	}
	if d.icon { // icons separate items like a space; their codes would read as stray letters
		out := bytePieces(raw)
		for i := range out {
			out[i].str = iconMark
		}
		return out
	}
	if d.toUni == nil {
		if d.fallback == nil {
			return bytePieces(raw)
		}
		decoded := d.fallback.Decode(raw)
		if len(decoded) == len(raw) {
			out := make([]glyphPiece, len(raw))
			n := 0
			for _, r := range decoded {
				out[n] = glyphPiece{code: int(raw[n]), str: string(r)}
				if s, ok := d.named(int(raw[n])); ok {
					out[n].str = s
				}
				n++
			}
			return out
		}
		out := make([]glyphPiece, 0, len(decoded))
		n := 0
		for _, r := range decoded {
			code := 0
			if n < len(raw) {
				code = int(raw[n])
			}
			n++
			out = append(out, glyphPiece{code: code, str: string(r)})
		}
		return out
	}

	var out []glyphPiece
	for len(raw) > 0 {
		matched := false
		for n := 1; n <= 4 && n <= len(raw); n++ {
			seg := raw[:n]
			if !inCMapSpace(d.toUni.space[n-1], seg) {
				continue
			}
			code := int(beUint(seg))
			if s, ok := d.toUni.mapping[n-1][seg]; ok {
				out = append(out, glyphPiece{code: code, str: s})
			} else if s, ok := d.named(code); ok && n == 1 {
				out = append(out, glyphPiece{code: code, str: s})
			} else if d.fallback != nil {
				out = append(out, glyphPiece{code: code, str: d.fallback.Decode(seg)})
			} else {
				out = append(out, glyphPiece{code: code, str: seg})
			}
			raw = raw[n:]
			matched = true
			break
		}
		if !matched {
			b := raw[:1]
			s := b
			if d.fallback != nil {
				s = d.fallback.Decode(b)
			}
			out = append(out, glyphPiece{code: int(b[0]), str: s})
			raw = raw[1:]
		}
	}
	return out
}

func bytePieces(raw string) []glyphPiece {
	out := make([]glyphPiece, len(raw))
	for i := 0; i < len(raw); i++ {
		out[i] = glyphPiece{code: int(raw[i]), str: raw[i : i+1]}
	}
	return out
}

func inCMapSpace(ranges []cmapRange, seg string) bool {
	for _, r := range ranges {
		if r.lo <= seg && seg <= r.hi {
			return true
		}
	}
	return false
}

func parseToUnicodeCMap(strm pdf.Value) *toUnicodeCMap {
	rc := strm.Reader()
	if rc == nil {
		return nil
	}
	defer func() { _ = rc.Close() }()
	raw, err := io.ReadAll(io.LimitReader(rc, 2<<20))
	if err != nil || len(raw) == 0 {
		return nil
	}

	var m toUnicodeCMap
	entries := 0
	toks := tokenizeCMap(raw)
	for i := 0; i < len(toks); i++ {
		switch toks[i].word {
		case "begincodespacerange":
			i++
			var pair [2][]byte
			pidx := 0
			for i < len(toks) && toks[i].word != "endcodespacerange" {
				if toks[i].hex != nil {
					pair[pidx] = toks[i].hex
					pidx++
					if pidx == 2 {
						pidx = 0
						lo, hi := string(pair[0]), string(pair[1])
						if len(lo) >= 1 && len(lo) <= 4 && len(lo) == len(hi) {
							m.space[len(lo)-1] = append(m.space[len(lo)-1], cmapRange{lo: lo, hi: hi})
						}
					}
				}
				i++
			}
		case "beginbfchar":
			i++
			var pair [2][]byte
			pidx := 0
			for i < len(toks) && toks[i].word != "endbfchar" {
				if toks[i].hex != nil && entries < maxCMapEntries {
					pair[pidx] = toks[i].hex
					pidx++
					if pidx == 2 {
						pidx = 0
						orig, repl := string(pair[0]), string(pair[1])
						if k := len(orig); k >= 1 && k <= 4 {
							putCMap(&m, k-1, orig, utf16BEDecode(repl))
							entries++
						}
					}
				}
				i++
			}
		case "beginbfrange":
			i++
			for i < len(toks) && toks[i].word != "endbfrange" {
				if toks[i].hex == nil {
					i++
					continue
				}
				loBytes := toks[i].hex
				i++
				for i < len(toks) && toks[i].word != "endbfrange" && toks[i].hex == nil {
					i++
				}
				if i >= len(toks) || toks[i].word == "endbfrange" {
					break
				}
				hiBytes := toks[i].hex
				i++
				if i >= len(toks) || toks[i].word == "endbfrange" {
					break
				}
				lo, hi := string(loBytes), string(hiBytes)
				k := len(lo)
				span := uint32(0)
				if k >= 1 && k <= 4 && k == len(hi) && lo <= hi {
					span = beUint(hi) - beUint(lo)
					if span > maxRangeSpan {
						span = maxRangeSpan
					}
				}
				if toks[i].word == "[" {
					i++
					var off uint32
					for i < len(toks) && toks[i].word != "]" && toks[i].word != "endbfrange" {
						if toks[i].hex != nil && k >= 1 && k <= 4 && k == len(hi) && lo <= hi && off <= span && entries < maxCMapEntries {
							putCMap(&m, k-1, addCodeOffset(lo, off), utf16BEDecode(string(toks[i].hex)))
							entries++
							off++
						}
						i++
					}
					continue
				}
				if toks[i].hex != nil && k >= 1 && k <= 4 && k == len(hi) && lo <= hi {
					base := string(toks[i].hex)
					for off := uint32(0); off <= span && entries < maxCMapEntries; off++ {
						putCMap(&m, k-1, addCodeOffset(lo, off), utf16BEDecode(addCodeOffset(base, off)))
						entries++
					}
				}
				i++ // past the base, or the next range would start with it
			}
		}
	}
	return &m
}

type cmapTok struct {
	word string
	hex  []byte
}

func tokenizeCMap(b []byte) []cmapTok {
	var out []cmapTok
	n := len(b)
	for i := 0; i < n; {
		c := b[i]
		if c == ' ' || c == '\t' || c == '\r' || c == '\n' || c == '\f' {
			i++
			continue
		}
		if c == '%' {
			for i < n && b[i] != '\n' && b[i] != '\r' {
				i++
			}
			continue
		}
		if c == '<' && (i+1 >= n || b[i+1] != '<') {
			i++
			var hb []byte
			for i < n && b[i] != '>' {
				ch := b[i]
				if (ch >= '0' && ch <= '9') || (ch >= 'a' && ch <= 'f') || (ch >= 'A' && ch <= 'F') {
					hb = append(hb, ch)
				}
				i++
			}
			if i < n && b[i] == '>' {
				i++
			}
			if len(hb)%2 == 1 {
				hb = append(hb, '0')
			}
			if dec := make([]byte, len(hb)/2); len(dec) > 0 {
				if _, err := hex.Decode(dec, hb); err == nil {
					out = append(out, cmapTok{hex: dec})
					continue
				}
			}
			out = append(out, cmapTok{hex: []byte{}})
			continue
		}
		if c == '[' || c == ']' {
			out = append(out, cmapTok{word: string(c)})
			i++
			continue
		}
		if c == '<' || c == '>' {
			if i+1 < n && b[i+1] == c {
				i += 2
			} else {
				i++
			}
			continue
		}
		if c == '(' {
			i++
			depth := 1
			for i < n && depth > 0 {
				if b[i] == '\\' {
					i += 2
					continue
				}
				switch b[i] {
				case '(':
					depth++
				case ')':
					depth--
				}
				i++
			}
			continue
		}
		start := i
		for i < n {
			ch := b[i]
			if ch == ' ' || ch == '\t' || ch == '\r' || ch == '\n' || ch == '\f' ||
				ch == '<' || ch == '>' || ch == '[' || ch == ']' || ch == '(' || ch == '%' {
				break
			}
			i++
		}
		if i > start {
			out = append(out, cmapTok{word: string(b[start:i])})
		}
	}
	return out
}

func putCMap(m *toUnicodeCMap, idx int, code, val string) {
	if val == "" {
		return
	}
	if m.mapping[idx] == nil {
		m.mapping[idx] = make(map[string]string)
	}
	m.mapping[idx][code] = val
}

func utf16BEDecode(raw string) string {
	if len(raw) == 0 {
		return ""
	}
	if len(raw) == 1 {
		return string(rune(raw[0]))
	}
	u := make([]uint16, 0, len(raw)/2)
	for i := 0; i+1 < len(raw); i += 2 {
		u = append(u, uint16(raw[i])<<8|uint16(raw[i+1]))
	}
	return string(utf16.Decode(u))
}

func beUint(s string) uint32 {
	var v uint32
	for i := 0; i < len(s) && i < 4; i++ {
		v = v<<8 | uint32(s[i])
	}
	return v
}

func addCodeOffset(s string, off uint32) string {
	b := []byte(s)
	carry := off
	for i := len(b) - 1; i >= 0 && carry > 0; i-- {
		sum := uint32(b[i]) + (carry & 0xff)
		b[i] = byte(sum & 0xff)
		carry = (carry >> 8) + (sum >> 8)
	}
	return string(b)
}
