package mail

import (
	"html"
	"net/url"
	"strings"

	"github.com/1xxn/getafjob/internal/platform/i18n"
)

// Notice is a mail to a person. Text is the one source of both versions: paragraphs stand apart by a blank line, a
// paragraph that is only a link becomes the button, lines starting with a bullet a list and "# " a heading.
type Notice struct {
	Kind        string // what the mail is, for the log
	Locale      i18n.Locale
	Subject     string
	Text        string
	Button      string // label of links that stand alone; empty: "Open"
	Reason      string // last line: why they get this mail
	Unsubscribe string // link that switches mails of this kind off; empty: a mail they cannot switch off
	ReplyTo     string // answers go there; empty: to the sender
	Appendix    string // long text below the notice, such as the terms of a contract; written like Text
}

// Message renders the notice for an address.
func (l Notice) Message(to string) Message {
	return Message{Kind: l.Kind, To: to, Subject: l.Subject, Text: l.plain(), HTML: l.html(), Unsubscribe: l.Unsubscribe, ReplyTo: l.ReplyTo}
}

func (l Notice) foot() string {
	lines := []string{}
	if l.Reason != "" {
		lines = append(lines, l.Reason)
	}
	if l.Unsubscribe != "" {
		lines = append(lines, i18n.T(l.Locale, "mail.off", nil)+": "+l.Unsubscribe)
	}
	return strings.Join(lines, "\n")
}

func (l Notice) plain() string {
	parts := []string{strings.TrimSpace(l.Text)}
	if f := l.foot(); f != "" {
		parts = append(parts, "-- \n"+f)
	}
	if l.Appendix != "" {
		parts = append(parts, strings.Repeat("=", 60), strings.TrimSpace(l.Appendix))
	}
	out := strings.Join(parts, "\n\n") + "\n"
	return strings.ReplaceAll(strings.TrimPrefix(out, "# "), "\n# ", "\n")
}

// Colors and sizes are written into the elements: many mail programs drop style sheets. The sheet only adds the dark
// colors where it is understood.
const (
	noticeHead = `<!DOCTYPE html>
<html lang="{lang}"><head><meta charset="utf-8"><meta name="viewport" content="width=device-width, initial-scale=1">
<meta name="color-scheme" content="light dark"><meta name="supported-color-schemes" content="light dark"><title>{subject}</title>
<style>@media (prefers-color-scheme:dark){.g{background:#131318!important}.c{background:#1c1c23!important}.t,.t a{color:#ececf2!important}.s,.s a{color:#c0c0cc!important}.l{border-color:#34343f!important}.b{background:#6660e0!important;color:#ffffff!important}}</style></head>
<body class="g" style="margin:0;padding:0;background:#f4f4f8">
<table role="presentation" class="g" width="100%" cellpadding="0" cellspacing="0" style="background:#f4f4f8"><tr><td align="center" style="padding:32px 16px">
<table role="presentation" width="100%" cellpadding="0" cellspacing="0" style="max-width:560px;font-family:'Segoe UI',system-ui,-apple-system,Roboto,Helvetica,Arial,sans-serif">
<tr><td class="t" style="padding:0 4px 16px;font-size:18px;font-weight:700;letter-spacing:-0.02em;color:#17171f">getafjob</td></tr>
<tr><td class="c" style="background:#ffffff;border-radius:14px;padding:28px 28px 12px">
`
	noticeFoot = `</td></tr></table></td></tr></table></body></html>
`
	paraStyle   = `margin:0 0 16px;font-size:16px;line-height:1.55;color:#17171f`
	smallStyle  = `margin:0 0 8px;font-size:13px;line-height:1.5;color:#5e5e6e`
	buttonStyle = `display:inline-block;background:#4a46c8;color:#ffffff;border-radius:10px;padding:13px 22px;font-size:16px;font-weight:600;text-decoration:none`
)

func (l Notice) html() string {
	var b strings.Builder
	b.WriteString(strings.NewReplacer("{lang}", html.EscapeString(string(l.Locale)), "{subject}", html.EscapeString(l.Subject)).Replace(noticeHead))
	label := l.Button
	if label == "" {
		label = i18n.T(l.Locale, "mail.open_page", nil)
	}
	writeText(&b, l.Text, label, false)
	b.WriteString("</td></tr>\n")
	if l.Reason != "" || l.Unsubscribe != "" {
		b.WriteString(`<tr><td style="padding:18px 4px 0">`)
		if l.Reason != "" {
			b.WriteString(`<p class="s" style="` + smallStyle + `">` + html.EscapeString(l.Reason) + "</p>")
		}
		if l.Unsubscribe != "" {
			b.WriteString(`<p class="s" style="` + smallStyle + `"><a href="` + html.EscapeString(l.Unsubscribe) + `" style="color:#5e5e6e">` +
				html.EscapeString(i18n.T(l.Locale, "mail.off", nil)) + "</a></p>")
		}
		b.WriteString("</td></tr>\n")
	}
	if l.Appendix != "" {
		b.WriteString(`<tr><td class="l" style="padding:24px 4px 0;border-top:1px solid #dedee8">`)
		writeText(&b, l.Appendix, label, true)
		b.WriteString("</td></tr>\n")
	}
	b.WriteString("<tr><td>" + noticeFoot)
	return b.String()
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

// writeText turns paragraphs into elements; small is for an appendix.
func writeText(b *strings.Builder, text, button string, small bool) {
	para, head := `class="t" style="`+paraStyle+`"`, "20px"
	if small {
		para, head = `class="s" style="`+smallStyle+`"`, "15px"
	}
	for _, p := range strings.Split(strings.TrimSpace(text), "\n\n") {
		p = strings.TrimSpace(p)
		if p == "" {
			continue
		}
		if to := link(p); to != "" {
			b.WriteString(`<p style="margin:6px 0 22px"><a class="b" href="` + html.EscapeString(to) + `" style="` + buttonStyle + `">` +
				html.EscapeString(button) + "</a></p>\n")
			continue
		}
		if h, ok := strings.CutPrefix(p, "# "); ok {
			title, rest, _ := strings.Cut(h, "\n")
			b.WriteString(`<h2 class="t" style="margin:22px 0 8px;font-size:` + head + `;line-height:1.3;color:#17171f">` +
				html.EscapeString(title) + "</h2>\n")
			if p = strings.TrimSpace(rest); p == "" {
				continue
			}
		}
		lines := strings.Split(p, "\n")
		for i, x := range lines {
			lines[i] = html.EscapeString(strings.TrimRight(x, " "))
		}
		b.WriteString("<p " + para + ">" + strings.Join(lines, "<br>\n") + "</p>\n")
	}
}
