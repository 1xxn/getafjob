package cvimport

import (
	"testing"
	"time"
)

// The CV of the audit: seven years and a student job before them, which made it nine.
func TestYearsWithoutStudentJobs(t *testing.T) {
	const jobs = `Erfahrung
Senior Backend Engineer, Beispiel AG    09/2020 - heute
- Dienste in Go
Backend Engineer, Muster GmbH    01/2020 - 08/2020
- Dienste in Go
Werkstudent Softwareentwicklung, Beispiel Labor GmbH    04/2017 - 07/2018
- Tests in Python
`
	now := time.Date(2026, 12, 25, 0, 0, 0, 0, time.UTC)
	for _, c := range []struct{ name, summary, want string }{
		{"counted", "", "7"},
		{"stated", "Profil\nBackend-Entwickler mit sechs Jahren Berufserfahrung.\n\n", "6"},
		{"stated with a technology", "Profil\nBackend-Entwickler mit sechs Jahren Erfahrung in Go.\n\n", "6"},
		{"one technology is not the career", "Profil\nBackend-Entwickler mit zwei Jahren Erfahrung in Rust.\n\n", "7"},
	} {
		cv := parse(plainLayout("Max Mustermann\nmax@example.org\n20095 Hamburg\n\n"+c.summary+jobs), now)
		if got := cv.Profile.Work.YearsTotal; got != c.want || len(cv.Experiences) != 3 {
			t.Errorf("%s: %q years from %d stations, want %s", c.name, got, len(cv.Experiences), c.want)
		}
		if got := cv.Profile.Personal.Country; got != "Deutschland" {
			t.Errorf("%s: country %q", c.name, got)
		}
	}
}
