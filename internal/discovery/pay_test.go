package discovery

import "testing"

// A pay range in the text keeps its currency; a monthly figure, a stray price or the company's revenue is no salary.
func TestPayInText(t *testing.T) {
	for text, want := range map[string][3]any{
		"We pay $100k - $150k plus equity.":                        {100000, 150000, "USD"},
		"Gehalt: EUR 65.000 – 80.000 brutto":                       {65000, 80000, "EUR"},
		"Du bekommst 72.000 bis 90.000 Euro im Jahr.":              {72000, 90000, "EUR"},
		"Salary: 70,000€ - 85,000€":                                {70000, 85000, "EUR"},
		"CHF 110'000 - 130'000, plus pension":                      {110000, 130000, "CHF"},
		"€72,000 per year":                                         {72000, 72000, "EUR"},
		"Dein Jahresgehalt: 68.000 € brutto":                       {68000, 68000, "EUR"},
		"Monthly €4.500 - €5.500":                                  {0, 0, ""},
		"Get a €5 voucher for your first coffee":                   {0, 0, ""},
		"A budget of €50,000 to €80,000 for tools":                 {0, 0, ""},
		"We grew our revenue from €40,000 to €90,000 a year":       {0, 0, ""},
		"We serve 20.000 to 30.000 customers":                      {0, 0, ""},
		"The laptop costs €30,000 for the whole team":              {0, 0, ""},
		"Between 2019 and 2023 we moved 10000 to 90000 € of loans": {0, 0, ""},
	} {
		lo, hi, cur := PayInText(text)
		if got := [3]any{lo, hi, cur}; got != want {
			t.Errorf("%q: got %v, want %v", text, got, want)
		}
	}
}
