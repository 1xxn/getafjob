package notify_test

import (
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/1xxn/getafjob/internal/notify"
	"github.com/1xxn/getafjob/internal/platform/i18n"
)

func TestQuietHours(t *testing.T) {
	prefs := notify.Preferences{
		QuietHoursEnabled: true,
		QuietHoursStart:   "22:00",
		QuietHoursEnd:     "08:00",
	}

	tests := []struct {
		time string
		want bool
	}{
		{"2026-11-08T23:30:00Z", true},
		{"2026-11-08T03:15:00Z", true},
		{"2026-11-08T07:59:00Z", true},
		{"2026-11-08T08:00:00Z", false},
		{"2026-11-08T12:00:00Z", false},
		{"2026-11-08T21:59:00Z", false},
		{"2026-11-08T22:00:00Z", true},
	}

	for _, tc := range tests {
		parsed, err := time.Parse(time.RFC3339, tc.time)
		if err != nil {
			t.Fatal(err)
		}
		got := prefs.InQuietHours(parsed)
		if got != tc.want {
			t.Errorf("InQuietHours(%v) = %v, want %v", tc.time, got, tc.want)
		}
	}
}

func TestSummaryDue(t *testing.T) {
	u := uuid.New()
	prefs := notify.DefaultPreferences(u, "user@example.com")
	prefs.DailySummaryEnabled = true
	prefs.DailySummaryTime = "18:00"

	// Before 18:00 -> not due
	before := time.Date(2026, 11, 8, 17, 30, 0, 0, time.UTC)
	if prefs.IsSummaryDue(before) {
		t.Errorf("expected not due before 18:00")
	}

	// At 18:05 -> due
	atTime := time.Date(2026, 11, 8, 18, 5, 0, 0, time.UTC)
	if !prefs.IsSummaryDue(atTime) {
		t.Errorf("expected due at 18:05")
	}

	// Sent 2 hours ago -> not due
	lastSent := atTime.Add(-2 * time.Hour)
	prefs.LastSummaryAt = &lastSent
	if prefs.IsSummaryDue(atTime) {
		t.Errorf("expected not due if sent recently")
	}

	// Sent 22 hours ago -> due again
	lastSentOld := atTime.Add(-22 * time.Hour)
	prefs.LastSummaryAt = &lastSentOld
	if !prefs.IsSummaryDue(atTime) {
		t.Errorf("expected due if sent >20h ago")
	}
}

func TestFormatSummary(t *testing.T) {
	stats := notify.DailyStats{
		NewJobs:            12,
		SubmittedCount:     3,
		PendingApprovals:   2,
		NeedsInputCount:    1,
		PendingSuggestions: 4,
		Confirmations:      2,
		Invitations:        1,
		Rejections:         0,
	}

	title, body := stats.FormatSummary(i18n.EN)
	for _, want := range []string{"New jobs that fit: 12", "Applications sent: 3", "To review and send: 2", "Waiting for your answer: 1",
		"Status suggestions from your mailbox: 4", "1 interview, 2 confirmations, 0 rejections"} {
		if !strings.Contains(body, want) {
			t.Errorf("summary lacks %q: %s", want, body)
		}
	}
	if title != "getafjob: your day" {
		t.Errorf("title = %q", title)
	}
	if title, body := stats.FormatSummary(i18n.DE); title != "getafjob: dein Tag" || !strings.Contains(body, "Gesendete Bewerbungen: 3") {
		t.Errorf("German summary: %q %q", title, body)
	}
}

// Only the mails without which an application stops are on for a new user.
func TestDefaultPreferencesOptInEmail(t *testing.T) {
	p := notify.DefaultPreferences(uuid.New(), "user@example.org")
	if p.EmailEnabled {
		t.Errorf("DefaultPreferences.EmailEnabled = true, want false")
	}
	if p.DailySummaryEnabled {
		t.Errorf("DefaultPreferences.DailySummaryEnabled = true, want false")
	}
	for ev, want := range map[notify.Event]bool{notify.EventNeedsInput: true, notify.EventApprovalQueued: true,
		notify.EventSearchAlert: false, notify.EventNewJobs: false, notify.EventDailySummary: false} {
		if got := p.EmailFor(ev); got != want {
			t.Errorf("mail for %s = %v, want %v", ev, got, want)
		}
	}
}
