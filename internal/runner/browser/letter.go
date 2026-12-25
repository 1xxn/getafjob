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
	`<style>@page{size:A4;margin:23mm}body{font:11pt/1.5 "Liberation Sans",Arial,sans-serif;color:#000;margin:0}p{margin:0 0 .8em;white-space:pre-wrap;overflow-wrap:anywhere}</style>` +
	`</head><body>%s</body></html>`

// LetterPDF prints a text as a letter, for forms that take the cover letter only as a file.
func (b *Browser) LetterPDF(title, language, text string) ([]byte, error) {
	var body strings.Builder
	for para := range strings.SplitSeq(strings.ReplaceAll(text, "\r\n", "\n"), "\n\n") {
		if para = strings.TrimSpace(para); para != "" {
			body.WriteString("<p>" + html.EscapeString(para) + "</p>")
		}
	}
	return b.PagePDF(fmt.Sprintf(letterHTML, html.EscapeString(language), html.EscapeString(title), body.String()))
}

// IsPage reports a document that the server hands over as a page to print; files of the user are never HTML.
func IsPage(content []byte) bool { return bytes.HasPrefix(content, []byte("<!doctype html>")) }

// PagePDF prints a page the server made to PDF. The page says its own size and margins (@page) and must load nothing; scripts
// are off.
func (b *Browser) PagePDF(page string) (pdf []byte, err error) {
	defer func() {
		if r := recover(); r != nil {
			err = fmt.Errorf("print page: %v", r)
		}
	}()
	p, err := b.Page(proto.TargetCreateTarget{URL: "about:blank"})
	if err != nil {
		return nil, err
	}
	defer func() { _ = p.Close() }()
	tab := p.Timeout(15 * time.Second)
	if err := (proto.EmulationSetScriptExecutionDisabled{Value: true}).Call(tab); err != nil {
		return nil, err
	}
	if err := tab.SetDocumentContent(page); err != nil {
		return nil, err
	}
	r, err := tab.PDF(&proto.PagePrintToPDF{PreferCSSPageSize: true, PrintBackground: true})
	if err != nil {
		return nil, err
	}
	pdf, err = io.ReadAll(io.LimitReader(r, MaxUpload))
	if err == nil && !bytes.HasPrefix(pdf, []byte("%PDF-")) {
		err = fmt.Errorf("print page: %d bytes that are no PDF", len(pdf))
	}
	return pdf, err
}
