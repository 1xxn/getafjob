package i18n

import (
	"testing"
	"time"
)

func TestStamp(t *testing.T) {
	berlin, err := time.LoadLocation("Europe/Berlin")
	if err != nil {
		t.Skip("no time zone data:", err)
	}
	winter := time.Date(2026, 12, 9, 21, 0, 0, 0, time.UTC).In(berlin)
	summer := time.Date(2027, 7, 1, 8, 5, 0, 0, time.UTC).In(berlin)
	for _, c := range []struct {
		l    Locale
		t    time.Time
		want string
	}{
		{EN, winter, "December 9, 2026, 22:00 CET"},
		{DE, winter, "9. Dezember 2026, 22:00 Uhr MEZ"},
		{DE, summer, "1. Juli 2027, 10:05 Uhr MESZ"},
		{DE, winter.UTC(), "9. Dezember 2026, 21:00 Uhr UTC"},
	} {
		if got := Stamp(c.l, c.t); got != c.want {
			t.Errorf("Stamp(%s, %v) = %q, want %q", c.l, c.t, got, c.want)
		}
	}
}

func TestDateAndEuro(t *testing.T) {
	day := time.Date(2026, 12, 9, 22, 0, 0, 0, time.UTC)
	for got, want := range map[string]string{
		Date(EN, day): "December 9, 2026", Date(DE, day): "9. Dezember 2026",
		Euro(EN, 1900): "€19", Euro(DE, 1900): "19\u00a0€", Euro(EN, 843): "€8.43", Euro(DE, 5): "0,05\u00a0€",
	} {
		if got != want {
			t.Errorf("%q, want %q", got, want)
		}
	}
}
