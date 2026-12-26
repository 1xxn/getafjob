package app

import (
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/1xxn/getafjob/internal/platform/i18n"
)

func TestClockUsesTheInstanceZone(t *testing.T) {
	berlin, err := time.LoadLocation("Europe/Berlin")
	if err != nil {
		t.Skip("no tzdata:", err)
	}
	until := time.Date(2026, 11, 14, 13, 30, 0, 0, time.UTC)
	if got := clock(until, berlin); got != "14:30 CET" {
		t.Fatalf("clock = %q, want 14:30 CET", got)
	}
	if got := clock(until, time.UTC); got != "13:30 UTC" {
		t.Fatalf("clock = %q, want 13:30 UTC", got)
	}
}

// Every notice about an application is a sentence for any title and company, in both languages: neither the title nor the
// company does what only a person or an application does, and both are named.
func TestNoticesAreSentences(t *testing.T) {
	for _, l := range []i18n.Locale{i18n.DE, i18n.EN} {
		for _, x := range []struct{ company, title string }{{"Beispiel GmbH", "Backend Engineer (m/w/d)"}, {"Example Inc.", "IT-Support"}, {"Muster & Söhne", "Praktikum Softwareentwicklung"}, {"", "Go Developer"}, {"Beispiel AG", " "}} {
			p := named(x.company, x.title)
			p["time"], p["n"], p["question"], p["fit"] = "14:30 CET", 1, "Wann kannst du anfangen?", "passt gut"
			for _, key := range []string{"mail.invitation", "mail.offer", "need.check", "need.captcha", "need.code", "need.signin", "need.answers", "need.unclear", "need.look", "approval", "handoff_closing", "new_jobs"} {
				title, body := i18n.T(l, "notify."+key+".title", p), i18n.T(l, "notify."+key+".body", p)
				if text := title + body; !strings.Contains(text, fmt.Sprint(p["company"])) || !strings.Contains(text, fmt.Sprint(p["title"])) || strings.Contains(text, "{") || strings.Contains(text, "..") {
					t.Errorf("%s %s: %q, %q", l, key, title, body)
				}
				if strings.HasPrefix(body, fmt.Sprint(p["title"])) {
					t.Errorf("%s %s begins with the title as if it were the application: %q", l, key, body)
				}
				if strings.Contains(body, "100") || strings.Contains(body, "getafjob") && key != "need.check" {
					t.Errorf("%s %s does not speak like the app: %q", l, key, body)
				}
			}
		}
		if got := about("approval", map[string]any{}); i18n.T(l, "notify."+got+".title", nil) == "notify."+got+".title" {
			t.Errorf("%s: no words for an application without a name", l)
		}
	}
}
