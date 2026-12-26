package mail

import (
	"bytes"
	"errors"
	"io"
	"mime"
	"net/mail"
	"net/url"
	"slices"
	"strings"
	"time"

	"github.com/emersion/go-message"
	_ "github.com/emersion/go-message/charset" // mails come in every character set
	xhtml "golang.org/x/net/html"

	"github.com/1xxn/getafjob/internal/platform/htmltext"
)

// Limits of what Parse reads. A mail is foreign input: more than this is no mail a person wrote.
const (
	maxText  = 256 << 10
	maxLinks = 200
	maxParts = 100
	maxDepth = 8
)

// Link is a link of the HTML part with its text.
type Link struct{ URL, Label string }

// Parsed is what a received mail says. Everything in it comes from outside.
type Parsed struct {
	MessageID  string
	References []string // Message-IDs of the thread, the one answered last
	FromName   string
	From       string // address only, lower case
	ReplyTo    string // address only, lower case; the sender's when the mail names none
	Subject    string
	Date       time.Time // zero without a usable date
	Text       string
	Links      []Link
	Calendars  []string // text/calendar parts
	Files      []string // names of the attachments
	Auto       bool     // written by a machine as an answer (out of office, delivery report)
	Generated  bool     // written by a machine, answer or not
	Bulk       bool     // sent to a list
	Forwarded  bool     // getafjob passed it on before
}

// Parse reads the headers, the text and the links of a mail. Broken parts are skipped: a mail that cannot be read
// completely is still a mail.
func Parse(raw []byte) (Parsed, error) {
	e, err := message.Read(bytes.NewReader(raw))
	if e == nil {
		return Parsed{}, err
	}
	if err != nil && !message.IsUnknownCharset(err) && !message.IsUnknownEncoding(err) {
		return Parsed{}, err
	}
	h := e.Header
	p := Parsed{MessageID: msgID(h.Get("Message-Id")), Subject: oneLine(decode(h, "Subject")),
		Forwarded: h.Has(ForwardedHeader)}
	p.FromName, p.From = address(decode(h, "From"))
	if _, p.ReplyTo = address(decode(h, "Reply-To")); p.ReplyTo == "" {
		p.ReplyTo = p.From
	}
	for _, id := range strings.Fields(h.Get("References") + " " + h.Get("In-Reply-To")) {
		if id = msgID(id); id != "" && !slices.Contains(p.References, id) && len(p.References) < 100 {
			p.References = append(p.References, id)
		}
	}
	if d, err := mail.ParseDate(h.Get("Date")); err == nil {
		p.Date = d
	}
	auto, prec := strings.ToLower(h.Get("Auto-Submitted")), strings.ToLower(h.Get("Precedence"))
	p.Auto = strings.HasPrefix(auto, "auto-replied") || prec == "auto_reply" || h.Has("X-Autoreply") || h.Has("X-Autorespond")
	p.Generated = p.Auto || auto != "" && !strings.HasPrefix(auto, "no")
	p.Bulk = h.Has("List-Unsubscribe") || h.Has("List-Id") || prec == "bulk" || prec == "list"

	var r reader
	r.walk(e, 0)
	p.Text, p.Links, p.Calendars, p.Files = r.text(), r.links, r.calendars, r.files
	return p, nil
}

type reader struct {
	plain, html      []string
	links            []Link
	calendars, files []string
	parts            int
}

func (r *reader) walk(e *message.Entity, depth int) {
	if r.parts++; r.parts > maxParts || depth > maxDepth {
		return
	}
	if mr := e.MultipartReader(); mr != nil {
		for {
			p, err := mr.NextPart()
			if p == nil || errors.Is(err, io.EOF) {
				return
			}
			r.walk(p, depth+1)
		}
	}
	kind, params, _ := e.Header.ContentType()
	disp, dparams, _ := e.Header.ContentDisposition()
	name := oneLine(dparams["filename"])
	if name == "" {
		name = oneLine(params["name"])
	}
	body := func() string {
		b, _ := io.ReadAll(io.LimitReader(e.Body, maxText)) // a broken end keeps what was read
		return strings.ToValidUTF8(string(b), "")
	}
	switch {
	case kind == "text/calendar" || strings.HasSuffix(strings.ToLower(name), ".ics"):
		r.calendars = append(r.calendars, body())
	case disp == "attachment" || name != "" && !strings.HasPrefix(kind, "text/"):
		if disp != "inline" {
			r.files = append(r.files, name)
		}
	case kind == "text/html":
		h := body()
		r.html = append(r.html, htmltext.Text(h))
		r.links = append(r.links, links(h, maxLinks-len(r.links))...)
	case kind == "text/plain" || kind == "":
		r.plain = append(r.plain, body())
	}
}

// text prefers the plain part; some systems leave it empty or put only a hint to the HTML part there.
func (r *reader) text() string {
	plain := strings.TrimSpace(strings.Join(r.plain, "\n\n"))
	html := strings.TrimSpace(strings.Join(r.html, "\n\n"))
	if len(plain) < 200 && len(html) > 2*len(plain) {
		plain = html
	}
	return strings.ReplaceAll(plain, "\r\n", "\n")
}

// links lists the web links of an HTML text with their labels.
func links(raw string, limit int) (out []Link) {
	z := xhtml.NewTokenizer(strings.NewReader(raw))
	open := false
	for len(out) < limit || open {
		switch z.Next() {
		case xhtml.ErrorToken:
			return out
		case xhtml.StartTagToken:
			t := z.Token()
			if t.Data != "a" {
				continue
			}
			open = false
			for _, a := range t.Attr {
				if u := webURL(a.Val); a.Key == "href" && u != "" {
					out, open = append(out, Link{URL: u}), true
				}
			}
		case xhtml.TextToken:
			if open {
				out[len(out)-1].Label += string(z.Text())
			}
		case xhtml.EndTagToken:
			if name, _ := z.TagName(); string(name) == "a" && open {
				out[len(out)-1].Label, open = oneLine(out[len(out)-1].Label), false
			}
		case xhtml.SelfClosingTagToken, xhtml.CommentToken, xhtml.DoctypeToken:
		}
	}
	return out
}

// webURL returns s when it is a complete http or https address, else "".
func webURL(s string) string {
	u, err := url.Parse(strings.TrimSpace(s))
	if err != nil || u.Scheme != "https" && u.Scheme != "http" || u.Host == "" || u.User != nil || len(s) > 4000 {
		return ""
	}
	return u.String()
}

// decode returns a header field with encoded words decoded.
func decode(h message.Header, key string) string {
	if s, err := h.Text(key); err == nil {
		return s
	}
	return h.Get(key)
}

// address splits "Name <address>". Senders write broken headers, so what looks like an address counts.
func address(s string) (name, addr string) {
	if list, err := (&mail.AddressParser{WordDecoder: &mime.WordDecoder{CharsetReader: message.CharsetReader}}).ParseList(s); err == nil && len(list) > 0 {
		return oneLine(list[0].Name), strings.ToLower(list[0].Address)
	}
	name = s
	if i := strings.LastIndex(s, "<"); i >= 0 {
		name, addr = s[:i], strings.Trim(s[i:], "<> \t")
	} else if strings.Contains(s, "@") {
		name, addr = "", s
	}
	if _, err := mail.ParseAddress(addr); err != nil {
		addr = ""
	}
	return oneLine(strings.Trim(strings.TrimSpace(name), `"`)), strings.ToLower(strings.TrimSpace(addr))
}

func msgID(s string) string {
	s = strings.Trim(strings.TrimSpace(s), "<>")
	if len(s) > 900 || strings.ContainsAny(s, " \t\r\n<>") {
		return ""
	}
	return s
}

// oneLine joins a value to one line without control characters.
func oneLine(s string) string {
	return strings.Join(strings.FieldsFunc(strings.ToValidUTF8(s, ""), func(r rune) bool { return r <= ' ' || r == 0x7f || r == 0xa0 }), " ")
}
