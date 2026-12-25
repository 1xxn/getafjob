package i18n

import (
	"fmt"
	"strconv"
	"time"
)

var monthsDE = [12]string{"Januar", "Februar", "März", "April", "Mai", "Juni", "Juli", "August", "September",
	"Oktober", "November", "Dezember"}

// zonesDE are the German names of the zone abbreviations Go prints for Central Europe.
var zonesDE = map[string]string{"CET": "MEZ", "CEST": "MESZ"}

// Stamp is a point in time for mails, in t's zone with its abbreviation: "December 9, 2026, 22:00 CET" or
// "9. Dezember 2026, 22:00 Uhr MEZ".
func Stamp(l Locale, t time.Time) string {
	zone := t.Format("MST")
	if l == DE {
		if z, ok := zonesDE[zone]; ok {
			zone = z
		}
		return strconv.Itoa(t.Day()) + ". " + monthsDE[t.Month()-1] + " " + strconv.Itoa(t.Year()) + ", " +
			t.Format("15:04") + " Uhr " + zone
	}
	return t.Format("January 2, 2006, 15:04 ") + zone
}

// Date is a day for mails and contracts, in t's zone: "December 9, 2026" or "9. Dezember 2026".
func Date(l Locale, t time.Time) string {
	if l == DE {
		return strconv.Itoa(t.Day()) + ". " + monthsDE[t.Month()-1] + " " + strconv.Itoa(t.Year())
	}
	return t.Format("January 2, 2006")
}

// Euro is an amount of money: "€19" and "€8.43" or "19 €" and "8,43 €".
func Euro(l Locale, cents int) string {
	whole, rest := strconv.Itoa(cents/100), cents%100
	sep := "."
	if l == DE {
		sep = ","
	}
	if rest != 0 {
		whole += sep + strconv.Itoa(rest/10) + strconv.Itoa(rest%10)
	}
	if l == DE {
		return whole + "\u00a0€"
	}
	return "€" + whole
}

// Decimal is an amount of cents as computers write it: 19.00.
func Decimal(cents int) string { return fmt.Sprintf("%d.%02d", cents/100, cents%100) }

// Number writes a large number with separators: 11,619 or 11.619.
func Number(l Locale, n int) string {
	s := strconv.Itoa(n)
	sep := ","
	if l == DE {
		sep = "."
	}
	for i := len(s) - 3; i > 0; i -= 3 {
		s = s[:i] + sep + s[i:]
	}
	return s
}
