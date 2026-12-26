// Package legal puts together the terms, the privacy policy and the withdrawal notice from the message catalog. Pages
// and mails show the same texts. They are a starting point for the operator, who has them checked by a lawyer.
package legal

import (
	"slices"
	"strconv"
	"strings"

	"github.com/1xxn/getafjob/internal/platform/i18n"
)

// Version names the terms, the privacy policy and the withdrawal notice people agree to; change it with their texts.
const Version = "2026-12-26"

// Operator is who runs the instance.
type Operator struct {
	Name, Email, Phone string
	Address, Details   []string
	Processors         []string // companies that process data for them, such as hosting and mail
}

// Known reports whether the texts can name the operator.
func (o Operator) Known() bool { return o.Name != "" && o.Email != "" && len(o.Address) > 0 }

// Facts are what the texts depend on: who runs the instance and which parts of it are on.
type Facts struct {
	Operator Operator
	Billing  bool // plans are sold
	Tax      bool // the prices include VAT
	Model    bool // a language model helps with form questions
	Google   bool // sign-in with Google
	Inbox    bool // every user gets an address for replies
	Mailbox  bool // users may connect a mailbox of their own
	Computer bool // applications can go out from the user\'s own computer
	Years    int  // how long the record of contracts stays after an account is gone
}

// Section is a numbered part of a text.
type Section struct{ Title, Text string }

func (f Facts) sections(l i18n.Locale, doc string, keys ...string) []Section {
	o := f.Operator
	processors := strings.Join(o.Processors, "\n")
	if processors == "" {
		processors = i18n.T(l, "legal.privacy.processors", nil)
	}
	params := map[string]any{"name": o.Name, "email": o.Email, "address": strings.Join(o.Address, ", "), "processors": processors, "years": f.Years}
	out := make([]Section, len(keys))
	for i, k := range keys {
		out[i] = Section{Title: i18n.T(l, "legal."+doc+"."+k+".title", nil), Text: i18n.T(l, "legal."+doc+"."+k+".text", params)}
	}
	return out
}

// without drops the keys whose part of the instance is off.
func without(keys []string, off map[string]bool) []string {
	return slices.DeleteFunc(keys, func(k string) bool { return off[k] })
}

// Terms are the terms of service, numbered so that a mail or a letter can name a part.
func Terms(l i18n.Locale, f Facts) []Section {
	out := f.sections(l, "terms", without([]string{"service", "account", "mandate", "duties", "plans", "term", "limits", "liability", "end", "law"},
		map[string]bool{"plans": !f.Billing, "term": !f.Billing})...)
	for i := range out {
		out[i].Title = strconv.Itoa(i+1) + ". " + out[i].Title
	}
	return out
}

// Privacy is the privacy policy.
func Privacy(l i18n.Locale, f Facts) []Section {
	return f.sections(l, "privacy", without([]string{"visit", "preview", "data", "purpose", "employers", "recipients", "inbox", "mailbox", "computer", "accounts",
		"model", "payment", "google", "support", "sources", "decisions", "retention", "security", "rights"},
		map[string]bool{"model": !f.Model, "payment": !f.Billing, "google": !f.Google, "inbox": !f.Inbox, "mailbox": !f.Mailbox, "computer": !f.Computer})...)
}

// Withdrawal is the notice about the right to withdraw from a contract, with the model form.
func Withdrawal(l i18n.Locale, f Facts) []Section {
	return f.sections(l, "withdrawal", "right", "effects", "start", "form")
}

// Accessibility says how far the pages can be used by everybody.
func Accessibility(l i18n.Locale, f Facts) []Section {
	return f.sections(l, "accessibility", "state", "checked", "gaps", "tell")
}

// Text writes sections one below the other for a mail; "# " marks a heading (mail.Notice).
func Text(title string, sections []Section) string {
	var b strings.Builder
	b.WriteString("# " + title + "\n\n")
	for _, s := range sections {
		b.WriteString("# " + s.Title + "\n\n" + s.Text + "\n\n")
	}
	return strings.TrimSpace(b.String())
}
