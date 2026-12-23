package views

import (
	"context"
	"strings"
)

// Operator is who runs the instance, for the legal pages.
type Operator struct {
	Name, Email, Phone string
	Address, Details   []string
}

// Known reports whether the legal pages can name the operator.
func (o Operator) Known() bool { return o.Name != "" && o.Email != "" && len(o.Address) > 0 }

// PublicData is what the pages for visitors show.
type PublicData struct {
	SignUp   string // closed, waitlist or open
	Operator Operator
	Model    bool
}

func (d PublicData) waitlist() bool { return d.SignUp == "waitlist" }

// signUpKey picks the wording for sign-up or waitlist.
func (d PublicData) signUpKey(key string) string {
	if d.waitlist() {
		return "signup.waitlist." + key
	}
	return "signup.open." + key
}

// otherLanguage is the language the visitor can switch to.
func otherLanguage(ctx context.Context) string {
	if Locale(ctx) == "de" {
		return "en"
	}
	return "de"
}

// legalSections are the numbered sections of a legal text in the catalog.
func legalSections(doc string, keys ...string) []string {
	out := make([]string, len(keys))
	for i, k := range keys {
		out[i] = "legal." + doc + "." + k
	}
	return out
}

func termsSections() []string {
	return legalSections("terms", "service", "account", "mandate", "duties", "limits", "liability", "end", "law")
}

func privacySections(model bool) []string {
	keys := []string{"data", "purpose", "recipients", "sources", "retention", "security", "rights"}
	if model {
		keys = []string{"data", "purpose", "recipients", "model", "sources", "retention", "security", "rights"}
	}
	return legalSections("privacy", keys...)
}

// paragraphs splits a catalog text at blank lines.
func paragraphs(s string) []string { return strings.Split(s, "\n\n") }
