package places

import "testing"

// Each combination of what an address says about the country, first the one of the audit: a town in Germany, no country.
func TestLiving(t *testing.T) {
	for _, c := range []struct {
		name, city, postcode, phone, want string
		sure                              bool
	}{
		{"all three", "Hamburg", "20095", "+49 40 1234567", "DE", true},
		{"town and code", "Hamburg", "20095", "040 1234567", "DE", true},
		{"town and phone", "Hamburg", "", "+49 40 1234567", "DE", true},
		{"town alone", "Hamburg", "", "", "DE", true},
		{"code and phone", "", "20095", "0049 40 1234567", "DE", true},
		{"code alone, many countries", "", "20095", "", "", false},
		{"code alone, one country", "", "1012 AB", "", "NL", true},
		{"code with its letter", "", "A-1010", "", "AT", true},
		{"phone alone", "", "", "+43 1 2345678", "AT", false},
		{"nothing", "", "", "", "", false},
		{"unknown town, code and phone", "Beispielhausen", "12345", "+49 30 123456", "DE", true},
		{"unknown town and phone", "Beispielhausen", "", "+49 30 123456", "DE", false},
		{"unknown town", "Beispielhausen", "", "", "", false},
		{"town in two countries, code decides", "Linz", "4020", "", "AT", true},
		{"town in two countries, other code", "Linz", "53545", "", "DE", true},
		{"foreign phone, town and code win", "Zürich", "8001", "+49 171 1234567", "CH", true},
		{"foreign phone, town wins", "Wien", "", "+49 171 1234567", "AT", true},
		{"other country", "Warszawa", "00-001", "+48 22 1234567", "PL", true},
		{"town against code", "Hamburg", "1012 AB", "", "", false},
		{"+1 is two countries", "", "", "+1 212 5550100", "", false},
		{"+1 and a town", "Toronto", "", "+1 416 5550100", "CA", true},
	} {
		if got, sure := Living(c.city, c.postcode, c.phone); got != c.want || sure != c.sure {
			t.Errorf("%s: Living(%q, %q, %q) = %q %v, want %q %v", c.name, c.city, c.postcode, c.phone, got, sure, c.want, c.sure)
		}
	}
}
