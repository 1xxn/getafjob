package mail

import (
	"context"
	"html"
	"net/url"
	"regexp"
	"strings"

	"github.com/1xxn/getafjob/internal/platform/i18n"
)

// Frame is what stands around every mail to a person: where the service is and who runs it.
type Frame struct {
	Base     string   // public address, without a slash at the end; empty: no links to the help and the settings
	Operator []string // name and address, line by line; empty: nobody has given a name yet
}

// Notice is a mail to a person. Text is the one source of both versions. Paragraphs stand apart by a blank line; these
// have a look of their own:
//
//	https://...            a link alone is the button
//	# A title              a heading, text may follow on the next line
//	• one                  every line with a bullet: a list
//	Company: Muster AG     two or more lines with a label: a table
//	[label](https://...)   a link in the text
type Notice struct {
	Kind        string // what the mail is, for the log
	Locale      i18n.Locale
	Subject     string // also the headline
	Text        string
	Button      string // label of links that stand alone; empty: "Open"
	Reason      string // why they get this mail
	Unsubscribe string // link that switches mails of this kind off; empty: a mail they cannot switch off
	ReplyTo     string // answers go there; empty: to the sender
	Appendix    string // long text below the notice, such as the terms of a contract; written like Text
	Frame       Frame
}

// Notice sends a notice to an address, in the frame of the instance.
func (s *Sender) Notice(ctx context.Context, to string, n Notice) error {
	if s.Frame != nil {
		n.Frame = s.Frame(ctx)
	}
	return s.Send(ctx, n.Message(to))
}

// Message renders the notice for an address.
func (l Notice) Message(to string) Message {
	return Message{Kind: l.Kind, To: to, Subject: l.Subject, Text: l.plain(), HTML: l.html(), Unsubscribe: l.Unsubscribe, ReplyTo: l.ReplyTo}
}

func (l Notice) t(key string) string { return i18n.T(l.Locale, key, nil) }

// way is a link of the last lines.
type way struct{ label, to string }

func (l Notice) ways() []way {
	var out []way
	if l.Frame.Base != "" {
		out = append(out, way{l.t("mail.help"), l.Frame.Base + "/help"})
	}
	if l.Unsubscribe != "" { // somebody with an account
		if l.Frame.Base != "" {
			out = append(out, way{l.t("mail.settings"), l.Frame.Base + "/settings/notify"})
		}
		out = append(out, way{l.t("mail.off"), l.Unsubscribe})
	}
	return out
}

// textLink is a link with a label in the text.
var textLink = regexp.MustCompile(`\[([^\]\n]+)\]\((https?://[^)\s]+)\)`)

func (l Notice) plain() string {
	parts := []string{textLink.ReplaceAllString(strings.TrimSpace(l.Text), "$1: $2")}
	var foot []string
	if l.Reason != "" {
		foot = append(foot, l.Reason)
	}
	for _, w := range l.ways() {
		foot = append(foot, w.label+": "+w.to)
	}
	if len(l.Frame.Operator) > 0 {
		foot = append(foot, "getafjob, "+strings.Join(l.Frame.Operator, ", "))
	}
	if len(foot) > 0 {
		parts = append(parts, "-- \n"+strings.Join(foot, "\n"))
	}
	if l.Appendix != "" {
		parts = append(parts, strings.Repeat("=", 60), strings.TrimSpace(l.Appendix))
	}
	out := strings.Join(parts, "\n\n") + "\n"
	return strings.ReplaceAll(strings.TrimPrefix(out, "# "), "\n# ", "\n")
}

// The colors are the ones of the app (static/ui.css, a test compares them). Mail programs know neither variables nor
// style sheets of a page, so every element carries its own style, and the classes only serve the dark scheme. The logo
// is drawn with a table: no picture has to be loaded, so nobody is told that the mail was opened.
const (
	noticeHead = `<!DOCTYPE html>
<html lang="{lang}"><head><meta charset="utf-8"><meta name="viewport" content="width=device-width, initial-scale=1">
<meta name="color-scheme" content="light dark"><meta name="supported-color-schemes" content="light dark"><title>{subject}</title>
<style>
@media (prefers-color-scheme:dark){.g{background:#131318!important}.c{background:#1c1c23!important}.t{color:#ececf2!important}.s{color:#c0c0cc!important}.k{color:#bcb8ff!important}.l{border-color:#34343f!important}.b{background:#6660e0!important;color:#ffffff!important}}
@media (max-width:480px){.p{padding:24px 20px 8px!important}.h{font-size:22px!important}}
</style></head>
<body class="g" style="margin:0;padding:0;background:#f4f4f8;-webkit-text-size-adjust:100%">
<div style="display:none;max-height:0;overflow:hidden;opacity:0">{preview}</div>
<table role="presentation" class="g" width="100%" cellpadding="0" cellspacing="0" border="0" bgcolor="#f4f4f8" style="background:#f4f4f8"><tr><td align="center" style="padding:32px 16px">
<table role="presentation" width="100%" cellpadding="0" cellspacing="0" border="0" style="max-width:560px;font-family:'Segoe UI',system-ui,-apple-system,Roboto,Helvetica,Arial,sans-serif;text-align:left">
<tr><td style="padding:0 4px 18px"><table role="presentation" cellpadding="0" cellspacing="0" border="0"><tr>
<td class="b" width="28" height="28" align="center" valign="middle" bgcolor="#4a46c8" style="width:28px;height:28px;border-radius:14px;background:#4a46c8;color:#ffffff;font-size:12px;line-height:28px">&#9654;&#xFE0E;</td>
<td class="t" style="padding-left:10px;font-size:18px;font-weight:700;letter-spacing:-0.02em;color:#17171f">getafjob</td></tr></table></td></tr>
<tr><td class="c p" bgcolor="#ffffff" style="background:#ffffff;border-radius:14px;padding:32px 32px 14px">
<h1 class="t h" style="margin:0 0 16px;font-size:24px;line-height:1.25;font-weight:700;letter-spacing:-0.02em;color:#17171f">{subject}</h1>
`
	noticeFoot = `</table></td></tr></table></body></html>
`
	paraStyle   = `margin:0 0 16px;font-size:16px;line-height:1.55;color:#17171f`
	smallStyle  = `margin:0 0 8px;font-size:13px;line-height:1.5;color:#5e5e6e`
	buttonStyle = `display:inline-block;padding:13px 22px;border-radius:10px;background:#4a46c8;color:#ffffff;font-size:16px;font-weight:600;text-decoration:none`
	linkStyle   = `color:#3a36a6;text-decoration:underline`
)

func (l Notice) html() string {
	var b strings.Builder
	b.WriteString(strings.NewReplacer("{lang}", html.EscapeString(string(l.Locale)), "{subject}", html.EscapeString(l.Subject),
		"{preview}", html.EscapeString(l.preview())).Replace(noticeHead))
	label := l.Button
	if label == "" {
		label = l.t("mail.open_page")
	}
	writeText(&b, l.Text, label, false)
	b.WriteString("</td></tr>\n" + `<tr><td style="padding:20px 4px 0">` + "\n")
	small := func(content string) {
		b.WriteString(`<p class="s" style="` + smallStyle + `">` + content + "</p>\n")
	}
	if l.Reason != "" {
		small(html.EscapeString(l.Reason))
	}
	var ways []string
	for _, w := range l.ways() {
		ways = append(ways, `<a class="s" href="`+html.EscapeString(w.to)+`" style="color:#5e5e6e;text-decoration:underline">`+html.EscapeString(w.label)+"</a>")
	}
	if len(ways) > 0 {
		small(strings.Join(ways, " &nbsp;&middot;&nbsp; "))
	}
	if len(l.Frame.Operator) > 0 {
		small("getafjob, " + html.EscapeString(strings.Join(l.Frame.Operator, ", ")))
	}
	b.WriteString("</td></tr>\n")
	if l.Appendix != "" {
		b.WriteString(`<tr><td class="l" style="padding:24px 4px 0;border-top:1px solid #dedee8">`)
		writeText(&b, l.Appendix, label, true)
		b.WriteString("</td></tr>\n")
	}
	b.WriteString(noticeFoot)
	return b.String()
}

// preview is what a mail program shows beside the subject: the first sentence that is not the greeting.
func (l Notice) preview() string {
	for i, p := range strings.Split(strings.TrimSpace(l.Text), "\n\n") {
		p = strings.Join(strings.Fields(textLink.ReplaceAllString(p, "$1")), " ")
		if p == "" || link(p) != "" || i == 0 && strings.HasSuffix(p, ",") {
			continue
		}
		return p
	}
	return ""
}

// link returns the address when a paragraph is nothing but one.
func link(p string) string {
	p = strings.TrimSpace(p)
	if strings.ContainsAny(p, " \n\t") {
		return ""
	}
	if u, err := url.Parse(p); err != nil || (u.Scheme != "https" && u.Scheme != "http") || u.Host == "" {
		return ""
	}
	return p
}

var (
	// anyLink is a link with a label, or an address in the text without the mark that ends the sentence.
	anyLink = regexp.MustCompile(`\[[^\]\n]+\]\(https?://[^)\s]+\)|https?://[^\s<>"]*[^\s<>".,;:!?)]`)
	// fact is a line with a label, such as "Company: Muster AG".
	fact = regexp.MustCompile(`^([^:\n]{2,40}): (\S.*)$`)
)

// inline escapes a line and makes its addresses links.
func inline(s string) string {
	var b strings.Builder
	at := 0
	for _, m := range anyLink.FindAllStringIndex(s, -1) {
		label, to := s[m[0]:m[1]], s[m[0]:m[1]]
		if x := textLink.FindStringSubmatch(label); x != nil {
			label, to = x[1], x[2]
		}
		b.WriteString(html.EscapeString(s[at:m[0]]) + `<a class="k" href="` + html.EscapeString(to) + `" style="` + linkStyle + `">` + html.EscapeString(label) + "</a>")
		at = m[1]
	}
	return b.String() + html.EscapeString(s[at:])
}

// writeText turns paragraphs into elements; small is for an appendix.
func writeText(b *strings.Builder, text, button string, small bool) {
	para, head := `class="t" style="`+paraStyle+`"`, "18px"
	if small {
		para, head = `class="s" style="`+smallStyle+`"`, "15px"
	}
	for _, p := range strings.Split(strings.TrimSpace(text), "\n\n") {
		p = strings.TrimSpace(p)
		if p == "" {
			continue
		}
		if to := link(p); to != "" {
			// The cell has the color and, for Outlook, the space that it does not give a link.
			b.WriteString(`<table role="presentation" cellpadding="0" cellspacing="0" border="0" style="margin:8px 0 24px"><tr><td class="b" bgcolor="#4a46c8" style="border-radius:10px;background:#4a46c8;mso-padding-alt:13px 22px"><a class="b" href="` +
				html.EscapeString(to) + `" style="` + buttonStyle + `">` + html.EscapeString(button) + "</a></td></tr></table>\n")
			continue
		}
		if h, ok := strings.CutPrefix(p, "# "); ok {
			title, rest, _ := strings.Cut(h, "\n")
			b.WriteString(`<h2 class="t" style="margin:22px 0 8px;font-size:` + head + `;line-height:1.3;color:#17171f">` + html.EscapeString(title) + "</h2>\n")
			if p = strings.TrimSpace(rest); p == "" {
				continue
			}
		}
		lines := strings.Split(p, "\n")
		switch {
		case !small && all(lines, func(x string) bool { return strings.HasPrefix(x, "• ") }):
			writeList(b, lines)
		case !small && len(lines) > 1 && all(lines, fact.MatchString):
			writeFacts(b, lines)
		default:
			for i, x := range lines {
				lines[i] = inline(strings.TrimRight(x, " "))
			}
			b.WriteString("<p " + para + ">" + strings.Join(lines, "<br>\n") + "</p>\n")
		}
	}
}

func all(lines []string, is func(string) bool) bool {
	for _, x := range lines {
		if !is(strings.TrimSpace(x)) {
			return false
		}
	}
	return true
}

func writeList(b *strings.Builder, lines []string) {
	b.WriteString(`<ul class="t" style="margin:0 0 16px;padding:0 0 0 20px;font-size:16px;line-height:1.55;color:#17171f">` + "\n")
	for _, x := range lines {
		b.WriteString(`<li style="margin:0 0 4px">` + inline(strings.TrimPrefix(strings.TrimSpace(x), "• ")) + "</li>\n")
	}
	b.WriteString("</ul>\n")
}

func writeFacts(b *strings.Builder, lines []string) {
	b.WriteString(`<table role="presentation" width="100%" cellpadding="0" cellspacing="0" border="0" style="margin:0 0 20px">` + "\n")
	for _, x := range lines {
		m := fact.FindStringSubmatch(strings.TrimSpace(x))
		b.WriteString(`<tr><td class="s l" valign="top" width="34%" style="padding:9px 12px 9px 0;border-top:1px solid #dedee8;font-size:14px;line-height:1.5;color:#5e5e6e">` + html.EscapeString(m[1]) +
			`</td><td class="t l" valign="top" style="padding:9px 0;border-top:1px solid #dedee8;font-size:15px;line-height:1.45;font-weight:600;color:#17171f">` + inline(m[2]) + "</td></tr>\n")
	}
	b.WriteString("</table>\n")
}
