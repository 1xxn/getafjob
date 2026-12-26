package mail

import (
	"bytes"
	"errors"
	"io"
	"net/http"
	"regexp"
	"strings"

	"github.com/emersion/go-message"
)

// File is an attachment of a received mail.
type File struct {
	Name, Kind string
	Data       []byte
}

// FileKind returns the media type of a picture or a PDF by its first bytes, "" for everything else.
func FileKind(data []byte) string {
	kind, _, _ := strings.Cut(http.DetectContentType(data), ";")
	switch kind {
	case "image/png", "image/jpeg", "image/gif", "image/webp", "application/pdf":
		return kind
	}
	return ""
}

// Files returns the pictures and PDFs of a mail, at most count of at most size bytes each. left reports that something
// else was attached and is not among them.
func Files(raw []byte, count, size int) (out []File, left bool) {
	e, err := message.Read(bytes.NewReader(raw))
	if e == nil || err != nil && !message.IsUnknownCharset(err) && !message.IsUnknownEncoding(err) {
		return nil, false
	}
	parts := 0
	var walk func(e *message.Entity, depth int)
	walk = func(e *message.Entity, depth int) {
		if parts++; parts > maxParts || depth > maxDepth {
			return
		}
		if mr := e.MultipartReader(); mr != nil {
			for {
				p, err := mr.NextPart()
				if p == nil || errors.Is(err, io.EOF) {
					return
				}
				walk(p, depth+1)
			}
		}
		kind, params, _ := e.Header.ContentType()
		disp, dparams, _ := e.Header.ContentDisposition()
		name := oneLine(dparams["filename"])
		if name == "" {
			name = oneLine(params["name"])
		}
		if disp != "attachment" && (name == "" || strings.HasPrefix(kind, "text/")) {
			return
		}
		data, _ := io.ReadAll(io.LimitReader(e.Body, int64(size)+1))
		k := FileKind(data)
		if k == "" || len(data) > size || len(out) >= count {
			left = left || disp == "attachment" // a logo in a signature is nothing to talk about
			return
		}
		out = append(out, File{Name: name, Kind: k, Data: data})
	}
	walk(e, 0)
	return out, left
}

var (
	quoteHead = regexp.MustCompile(`(?im)^[> \t]*(am .{5,120}(\n.{0,120})? schrieb\b.*(\n.*)?:|on .{5,160}(\n.{0,120})? wrote:|-{2,} ?(original message|ursprüngliche nachricht|weitergeleitete nachricht|forwarded message).*|_{10,}|(von|from): .+@.+|(von|from): .+\n(gesendet|sent|datum|date): .+)\s*$`)
	quoteLine = regexp.MustCompile(`(?m)^[ \t]*>.*$`)
)

// OwnWords cuts what a mail quotes from earlier ones: it was read when it came.
func OwnWords(text string) string {
	text = strings.ReplaceAll(text, "\r", "")
	if at := quoteHead.FindStringIndex(text); at != nil && strings.TrimSpace(text[:at[0]]) != "" {
		text = text[:at[0]]
	}
	return strings.TrimSpace(quoteLine.ReplaceAllString(text, ""))
}
