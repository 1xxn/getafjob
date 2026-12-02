package i18n

import (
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
