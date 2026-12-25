// Package cvimport reads the text of a CV (PDF or DOCX) and fills profile fields from it with heuristics, without
// AI. Parsing foreign files runs in a separate, limited process (see Extractor), never inside serve.
package cvimport

import (
	"bytes"
	"errors"
	"fmt"
	"regexp"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/ledongthuc/pdf"
	"golang.org/x/text/unicode/norm"

	"github.com/1xxn/getafjob/internal/profile"
)

// Limits of the extraction.
const (
	MaxText     = 1 << 20  // characters of text kept
	maxDocXML   = 20 << 20 // unpacked word/document.xml
	minUsefulCV = 200      // below this the PDF is most likely a scan
	maxPDFPages = 30
	maxLines    = 6000 // lines the parser reads: far more than 30 pages hold
)

// ErrLocked reports a file that needs a password. It is a profile.ErrFileType, too.
var ErrLocked = fmt.Errorf("%w: locked with a password", profile.ErrFileType)

// ErrNoText reports a file without a text layer (a scan) or with too little text.
var ErrNoText = errors.New("cvimport: no text found")

// Text extracts the plain text of a PDF or DOCX.
func Text(mime string, b []byte) (string, error) {
	l, err := Read(mime, b)
	if err != nil {
		return "", err
	}
	return l.Text(), nil
}

// Read reads the lines of a PDF or DOCX in reading order (in the limited child process).
func Read(mime string, b []byte) (Layout, error) {
	var (
		l   Layout
		err error
	)
	switch mime {
	case profile.MimeDOCX:
		l, err = docxLayout(b)
	case profile.MimePDF:
		l, err = pdfLayout(b)
	default:
		return Layout{}, profile.ErrFileType
	}
	if err != nil {
		return Layout{}, err
	}
	n := 0
	for i, line := range l.Lines {
		n += utf8.RuneCountInString(line.String())
		if n > MaxText || i >= maxLines {
			l.Lines = l.Lines[:i]
			break
		}
	}
	if n < minUsefulCV {
		return Layout{}, ErrNoText
	}
	return l, nil
}

func pdfLayout(b []byte) (l Layout, err error) {
	defer func() {
		if r := recover(); r != nil { // the parser panics on some broken files
			l, err = Layout{}, fmt.Errorf("%w: unreadable pdf", profile.ErrFileType)
		}
	}()
	r, err := pdf.NewReader(bytes.NewReader(b), int64(len(b)))
	if errors.Is(err, pdf.ErrInvalidPassword) {
		return Layout{}, ErrLocked
	}
	if err != nil {
		return Layout{}, profile.ErrFileType
	}
	if r.NumPage() > maxPDFPages {
		return Layout{}, profile.ErrFileTooLarge
	}
	pages := make([][]seg, 0, r.NumPage())
	widths := make([]float64, 0, r.NumPage())
	glyphs := 0
	for i := 1; i <= r.NumPage() && glyphs < maxPDFGlyphs; i++ {
		p := r.Page(i)
		if p.V.IsNull() {
			continue
		}
		g, marks := extractPDFPage(p)
		glyphs += len(g)
		segs := segments(g)
		markBullets(segs, marks)
		pages = append(pages, segs)
		widths = append(widths, pageWidth(p))
		l.Links = pageLinks(p, l.Links)
	}
	dropRepeats(pages)
	for i, p := range pages {
		x0, x1 := bounds(p)
		l.Lines = append(l.Lines, pageLayout(p, false, max(x1, widths[i]-x0))...)
	}
	return l, nil
}

var (
	umlautRx = regexp.MustCompile(`¨\s*([aouAOUei])`)
	colGapRx = regexp.MustCompile(`\t|\s{2,}`)
	umlauts  = map[string]string{"a": "ä", "o": "ö", "u": "ü", "A": "Ä", "O": "Ö", "U": "Ü", "e": "ë", "i": "ï"}
	symRepl  = strings.NewReplacer(
		"\u2297", "•", // CMSY bullet ⊗
		"\u2219", "•",
		"\u25e6", "•",
		"\u25aa", "•",
		"\u25cf", "•",
		"\u2023", "•",
		"\u25b8", "•",
		"\u27a2", "•",
		"\u27a4", "•",
	)
)

// cleanRun smooths typical artifacts of a piece of text: split umlauts, ligatures, symbol bullets, icons, control
// characters, runs of spaces. A space at its beginning or end stays.
func cleanRun(s string) string {
	s = strings.ToValidUTF8(s, "")
	s = symRepl.Replace(s)
	s = cleanRunes(s)
	s = umlautRx.ReplaceAllStringFunc(s, func(m string) string { return umlauts[m[len(m)-1:]] })
	s = norm.NFKC.String(s)
	out := strings.Join(strings.Fields(s), " ")
	if out == "" {
		return ""
	}
	if first, _ := utf8.DecodeRuneInString(s); unicode.IsSpace(first) {
		out = " " + out
	}
	if last, _ := utf8.DecodeLastRuneInString(s); unicode.IsSpace(last) {
		out += " "
	}
	return out
}

func cleanRunes(s string) string {
	var b strings.Builder
	b.Grow(len(s))
	for _, r := range s {
		switch {
		case r == '\uFFFD', r == '\u00AD', r == '\u200B', r == '\uFEFF':
			continue
		case r >= 0xE000 && r <= 0xF8FF:
			// FontAwesome and other icon fonts live in BMP Private Use Area.
			b.WriteByte(' ')
		case (r < 0x20 && r != '\n' && r != '\r' && r != '\t') || r == 0x7f || (r >= 0x80 && r <= 0x9f):
			continue
		default:
			b.WriteRune(r)
		}
	}
	return b.String()
}
