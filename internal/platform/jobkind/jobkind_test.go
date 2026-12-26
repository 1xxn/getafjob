package jobkind

import (
	"fmt"
	"testing"
)

func TestOf(t *testing.T) {
	for _, c := range []struct {
		p    Posting
		want string
	}{
		{Posting{"Muster Personaldienstleistungen GmbH", "Java Entwickler", "Im Auftrag unseres Kunden suchen wir"}, "[temp_work]"},
		{Posting{"Acme Consulting GmbH", "Backend Engineer", "Go and Kubernetes"}, "[consulting]"},
		{Posting{"Beispiel AG", "IT-Berater SAP", ""}, "[consulting]"},
		{Posting{"Beispiel Software GmbH", "Security Engineer", "We build defense in depth. Our clients are banks. You consult teams on security."}, "[]"},
		{Posting{"Beispiel Software GmbH", "Site Reliability Engineer", "You take part in our on-call rotation"}, "[on_call]"},
		{Posting{"Beispiel Software GmbH", "Werkstudent Softwareentwicklung", ""}, "[student]"},
		{Posting{"Beispiel Games GmbH", "Backend Developer", "We run an online casino in twelve countries"}, "[gambling]"},
		{Posting{"Beispiel Versicherung AG", "Java Entwickler", ""}, "[finance]"},
		{Posting{"Volksbank Musterstadt eG", "Systemadministrator", ""}, "[finance]"},
		{Posting{"Beispiel Software GmbH", "Backend Engineer", "Our data bank serves banks and insurers. We are a team of ten."}, "[]"},
		{Posting{"Beispiel Money", "Backend Engineer", "We are a European neobank for freelancers"}, "[finance]"},
		{Posting{"Beispiel Labs", "Protocol Engineer", "Our blockchain protocol"}, "[crypto]"},
		{Posting{"Beispiel Labs", "Backend Engineer", "Experience with cryptography is a plus, we are no start-up"}, "[]"},
		{Posting{"Stadtverwaltung Beispielstadt", "Systemadministrator", "Vergütung nach TVöD"}, "[public]"},
		{Posting{"Beispiel AG", "Head of Platform", "You manage a team of 8"}, "[lead]"},
		{Posting{"Beispiel AG", "Tech Lead Backend", "Hands-on role"}, "[]"},
	} {
		if got := fmt.Sprint(Of(c.p)); got != c.want {
			t.Errorf("%s at %s: got %s, want %s", c.p.Title, c.p.Company, got, c.want)
		}
	}
}
