package matching

import (
	"slices"
	"testing"
	"time"
)

func TestDoubt(t *testing.T) {
	for text, want := range map[string]string{
		"You will need to pay a refundable registration fee of 50 euros.":                                        "doubt.fee",
		"Vor dem Start überweist du eine Schulungsgebühr von 200 Euro.":                                          "doubt.fee",
		"We send payments to your bank account and you forward them to our clients.":                             "doubt.account",
		"Du nimmst Zahlungen auf dein Konto an und überweist sie weiter.":                                        "doubt.account",
		"Als App-Tester prüfst du das Video-Ident einer Bank.":                                                   "doubt.ident",
		"To apply, message our hiring manager on Telegram @example_hiring.":                                      "doubt.chat",
		"Schreib uns per WhatsApp unter +49 30 1234567.":                                                         "",
		"Earn up to €900 per week from home, no experience needed!":                                              "doubt.quick",
		"Example Corp never charges application fees. You will not have to pay a deposit for equipment.":         "",
		"Beware of scams: nobody from us will contact you on Telegram @example_hiring.":                          "",
		"You build the service that sends messages over WhatsApp and SMS.":                                       "",
		"We improve the signal of our alerts. You reconcile payment processing fees.":                            "",
		"Du verantwortest die Integration von Video-Ident und Zahlungen auf das Konto unserer Kunden.":           "",
		"You earn one extra day off per year, and 20 euros a day for lunch.":                                     "",
		"Wir testen automatisiert. Unser Produkt bietet Post-Ident, Video-Ident und die Signatur von Verträgen.": "",
	} {
		if got := doubt(text); got != want {
			t.Errorf("%q: %q, want %q", text, got, want)
		}
	}
	m := NewMatcher(Criteria{Titles: []string{"Go Developer"}, Skills: []string{"Go"}, YearsTotal: "4", Locations: []string{"Berlin"}}, nil)
	for _, c := range []struct {
		text   string
		posted time.Time
		want   Decision
		code   string
	}{
		{"Go", now.AddDate(0, -2, 0), Match, ""},
		{"Go", now.AddDate(-1, -1, 0), Maybe, "doubt.old"},
		{"Go. You need to pay a small training fee.", now, Maybe, "doubt.fee"},
	} {
		r := m.Evaluate(Job{Title: "Go Developer", Description: c.text, Location: "Berlin", Posted: c.posted}, now)
		if r.Decision != c.want || c.code != "" && !slices.ContainsFunc(r.Reasons, func(x Reason) bool { return x.Code == c.code }) {
			t.Errorf("%q from %v: %s %+v", c.text, c.posted, r.Decision, r.Reasons)
		}
	}
}
