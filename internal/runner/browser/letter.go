package browser

import (
	"bytes"
	"fmt"
	"html"
	"io"
	"strings"
	"time"

	"github.com/go-rod/rod/lib/proto"
)

// letterHTML is a plain letter; everything the user wrote is escaped and the page loads nothing.
const letterHTML = `<!doctype html><html lang="%s"><head><meta charset="utf-8"><title>%s</title>` +
	`<meta http-equiv="Content-Security-Policy" content="default-src 'none'; style-src 'unsafe-inline'">` +
	`<style>body{font:11pt/1.5 "Liberation Sans",Arial,sans-serif;color:#000;margin:0}p{margin:0 0 .8em;white-space:pre-wrap;overflow-wrap:anywhere}</style>` +
	`</head><body>%s</body></html>`

// LetterPDF prints a text as a letter, for forms that take the cover letter only as a file.
func (b *Browser) LetterPDF(title, language, text string) (pdf []byte, err error) {
	defer func() {
		if r := recover(); r != nil {
			err = fmt.Errorf("print letter: %v", r)
		}
	}()
	var body strings.Builder
	for para := range strings.SplitSeq(strings.ReplaceAll(text, "\r\n", "\n"), "\n\n") {
		if para = strings.TrimSpace(para); para != "" {
			body.WriteString("<p>" + html.EscapeString(para) + "</p>")
		}
	}
	p, err := b.Page(proto.TargetCreateTarget{URL: "about:blank"})
	if err != nil {
		return nil, err
	}
	defer func() { _ = p.Close() }()
	page := p.Timeout(15 * time.Second)
	if err := page.SetDocumentContent(fmt.Sprintf(letterHTML, html.EscapeString(language), html.EscapeString(title), body.String())); err != nil {
		return nil, err
	}
	a4w, a4h, margin := 8.27, 11.69, 0.9
	r, err := page.PDF(&proto.PagePrintToPDF{PaperWidth: &a4w, PaperHeight: &a4h, MarginTop: &margin, MarginBottom: &margin,
		MarginLeft: &margin, MarginRight: &margin})
	if err != nil {
		return nil, err
	}
	pdf, err = io.ReadAll(io.LimitReader(r, MaxUpload))
	if err == nil && !bytes.HasPrefix(pdf, []byte("%PDF-")) {
		err = fmt.Errorf("print letter: %d bytes that are no PDF", len(pdf))
	}
	return pdf, err
}
