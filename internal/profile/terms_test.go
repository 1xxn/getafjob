package profile

import "testing"

func TestReadSalary(t *testing.T) {
	for in, want := range map[string]string{
		"": "", "82.000": "82000", "82,000 €": "82000", "82 000 EUR brutto im Jahr": "82000", "82k": "82000", "75000": "75000", "82.000,00": "82000",
		"70.000 - 80.000 €": "70000-80000", "70-80k": "70000-80000", "70k bis 80k": "70000-80000",
		"verhandelbar": Negotiable, "Negotiable": Negotiable, "VHB": Negotiable,
	} {
		if got, ok := ReadSalary(in); got != want || !ok {
			t.Errorf("ReadSalary(%q) = %q %v, want %q", in, got, ok, want)
		}
	}
	for _, in := range []string{"verhandelbar abc", "abc", "82", "40 pro Stunde", "5000 im Monat", "80000-70000", "70000-80000-90000", "-1", "viel", "82000 abc"} {
		if got, ok := ReadSalary(in); ok {
			t.Errorf("ReadSalary(%q) = %q, want an error", in, got)
		}
	}
}

func TestValidTerms(t *testing.T) {
	for _, c := range []struct {
		name  string
		valid func(string) bool
		yes   []string
		no    []string
	}{
		{"notice", ValidNotice, []string{"", "3 months", "4 Wochen", "sechs Wochen zum Quartalsende", "sofort", "none", "ab sofort", "3-month"}, []string{"abc", "bald", "3", "nach Absprache"}},
		{"date", ValidDate, []string{"", "2027-04-01"}, []string{"abc", "April", "2027-13-01"}},
		{"years", ValidYears, []string{"", "7", "10+"}, []string{"abc", "sieben", "-1", "100"}},
	} {
		for _, v := range c.yes {
			if !c.valid(v) {
				t.Errorf("%s: %q refused", c.name, v)
			}
		}
		for _, v := range c.no {
			if c.valid(v) {
				t.Errorf("%s: %q accepted", c.name, v)
			}
		}
	}
}
