// Package notify dispatches user notifications across multiple channels
// (Web Push, Mail/SMTP, ntfy) and schedules daily application summaries (#38).
package notify

import (
	"errors"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/google/uuid"

	"github.com/1xxn/getafjob/internal/platform/i18n"
)

// ErrInvalidPreferences reports validation failure in notification preferences.
var ErrInvalidPreferences = errors.New("invalid notification preferences")

// ErrNotFound indicates notification preferences were not found.
var ErrNotFound = errors.New("notification preferences not found")

// Event classifies the trigger for a notification.
type Event string

const (
	EventHandoffClosing Event = "handoff_closing"
	EventNeedsInput     Event = "needs_input"
	EventMail           Event = "mail" // a company invites or offers the job
	EventApprovalQueued Event = "approval_queued"
	EventDailySummary   Event = "daily_summary"
	EventSearchAlert    Event = "search_alert"
	EventNewJobs        Event = "new_jobs" // new jobs at or above the user's minimum fit (#717)
	EventSupport        Event = "support"  // an answer of support; support mails it itself
	EventTest           Event = "test"
)

// Priority levels for notifications.
type Priority int

const (
	PriorityLow    Priority = 2
	PriorityNormal Priority = 3
	PriorityHigh   Priority = 4
	PriorityUrgent Priority = 5
)

// Notification is an outbound message to a user. With Key set, Title and Body come from the catalog
// ("notify.<key>.title", "notify.<key>.body") in the user's language, filled with Params.
type Notification struct {
	UserID    uuid.UUID
	Event     Event
	Key       string
	Params    map[string]any
	Title     string
	Body      string
	URL       string // relative or absolute click link
	Priority  Priority
	Tags      []string
	CreatedAt time.Time
}

// Preferences holds user notification settings.
type Preferences struct {
	UserID              uuid.UUID
	EmailEnabled        bool
	EmailNeedsInput     bool
	EmailApprovals      bool
	EmailSearchAlerts   bool
	EmailDailySummary   bool
	EmailAddress        string // unused: mail goes to the verified account address only
	WebPushEnabled      bool
	NtfyEnabled         bool
	NtfyURL             string
	NtfyTopic           string
	NtfyToken           string
	DailySummaryEnabled bool
	DailySummaryTime    string // "HH:MM", defaults to "18:00"
	LastSummaryAt       *time.Time
	QuietHoursEnabled   bool
	QuietHoursStart     string // "HH:MM", defaults to "22:00"
	QuietHoursEnd       string // "HH:MM", defaults to "08:00"
	NewJobs             bool   // new fitting jobs by Web Push and ntfy (on by default)
	EmailNewJobs        bool   // new fitting jobs in the mail bundle
	EmailNews           bool   // announcements of the operator
	EmailWeekly         bool   // what the agent did in a week, on Mondays
	CreatedAt           time.Time
	UpdatedAt           time.Time
}

// BundleWindow is the minimum interval between non-urgent bundled digest emails of the same kind (#515).
const BundleWindow = 15 * time.Minute

// Email bundle kinds stored in notify_email_pending / notify_email_sent.
const (
	EmailKindNeedsInput   = "needs_input"
	EmailKindApprovals    = "approvals"
	EmailKindSearchAlerts = "search_alerts"
	EmailKindDailySummary = "daily_summary"
	EmailKindNewJobs      = "new_jobs"
	EmailKindWeekly       = "weekly"
	EmailKindNews         = "news" // announcements of the operator
)

// waitsForUser reports events that cost the user something when they come late: the first mail goes out at once, only
// more of them within BundleWindow are bundled.
func waitsForUser(ev Event) bool { return ev == EventNeedsInput || ev == EventApprovalQueued }

// EmailBundleKind classifies an event into its email digest kind and whether it bypasses bundling.
func EmailBundleKind(ev Event) (kind string, immediate bool) {
	switch ev {
	case EventApprovalQueued:
		return EmailKindApprovals, false
	case EventSearchAlert:
		return EmailKindSearchAlerts, false
	case EventNewJobs:
		return EmailKindNewJobs, false
	case EventNeedsInput:
		return EmailKindNeedsInput, false
	case EventDailySummary:
		return EmailKindDailySummary, true
	case EventHandoffClosing, EventTest:
		return EmailKindNeedsInput, true
	default:
		return EmailKindNeedsInput, true
	}
}

// AnyEmailEvent reports whether at least one per-event email opt-in flag is enabled.
func (p Preferences) AnyEmailEvent() bool {
	return p.EmailNeedsInput || p.EmailApprovals || p.EmailSearchAlerts || p.EmailDailySummary || p.EmailNewJobs
}

// EmailForKind reports whether the user opted in to emails for the given bundle kind.
func (p Preferences) EmailForKind(kind string) bool {
	if !p.AnyEmailEvent() {
		return p.EmailEnabled
	}
	switch kind {
	case EmailKindNeedsInput:
		return p.EmailNeedsInput
	case EmailKindApprovals:
		return p.EmailApprovals
	case EmailKindSearchAlerts:
		return p.EmailSearchAlerts
	case EmailKindDailySummary:
		return p.EmailDailySummary
	case EmailKindNewJobs:
		return p.EmailNewJobs
	default:
		return false
	}
}

// EmailFor reports whether the user opted in to email notifications for ev.
func (p Preferences) EmailFor(ev Event) bool {
	if ev == EventTest {
		return p.AnyEmailEvent() || p.EmailEnabled
	}
	if ev == EventMail || ev == EventSupport {
		return false // the mail itself is in the user's mailbox already
	}
	kind, _ := EmailBundleKind(ev)
	return p.EmailForKind(kind)
}

// ntfyTopicRx is the topic shape ntfy accepts; it keeps the topic one path segment of the server URL.
var ntfyTopicRx = regexp.MustCompile(`^[A-Za-z0-9_-]{1,64}$`)

// Invalid lists the fields that cannot be saved: an enabled ntfy channel needs a topic of letters, digits, - and _,
// and the summary and quiet hour times are HH:MM.
func (p Preferences) Invalid() []string {
	var bad []string
	if t := strings.TrimSpace(p.NtfyTopic); (p.NtfyEnabled && t == "") || (t != "" && !ntfyTopicRx.MatchString(t)) {
		bad = append(bad, "ntfy_topic")
	}
	for _, f := range []struct{ name, v string }{
		{"daily_summary_time", p.DailySummaryTime}, {"quiet_hours_start", p.QuietHoursStart}, {"quiet_hours_end", p.QuietHoursEnd},
	} {
		if _, _, err := parseHourMinute(f.v); err != nil {
			bad = append(bad, f.name)
		}
	}
	return bad
}

// DefaultPreferences returns standard preferences for a user.
func DefaultPreferences(userID uuid.UUID, fallbackEmail string) Preferences {
	now := time.Now()
	return Preferences{
		UserID:         userID,
		EmailEnabled:   false,
		EmailAddress:   fallbackEmail,
		WebPushEnabled: true,
		// An application that needs the user stops without them, so these two mails are on until switched off.
		EmailNeedsInput:     true,
		EmailApprovals:      true,
		NewJobs:             true,
		EmailWeekly:         true,
		EmailNews:           true,
		NtfyEnabled:         false,
		NtfyURL:             "https://ntfy.sh",
		NtfyTopic:           "",
		NtfyToken:           "",
		DailySummaryEnabled: false,
		DailySummaryTime:    "18:00",
		QuietHoursEnabled:   false,
		QuietHoursStart:     "22:00",
		QuietHoursEnd:       "08:00",
		CreatedAt:           now,
		UpdatedAt:           now,
	}
}

// InQuietHours returns true if the given time falls within the configured quiet hours.
func (p Preferences) InQuietHours(t time.Time) bool {
	if !p.QuietHoursEnabled {
		return false
	}
	return isTimeBetween(t, p.QuietHoursStart, p.QuietHoursEnd)
}

// IsSummaryDue returns true if daily summary is enabled and due at current time.
func (p Preferences) IsSummaryDue(now time.Time) bool {
	if !p.DailySummaryEnabled && !p.EmailDailySummary {
		return false
	}
	targetHour, targetMin, err := parseHourMinute(p.DailySummaryTime)
	if err != nil {
		targetHour, targetMin = 18, 0
	}
	if p.LastSummaryAt != nil && now.Sub(*p.LastSummaryAt) < 20*time.Hour {
		return false
	}
	currentHour, currentMin := now.Hour(), now.Minute()
	if currentHour > targetHour || (currentHour == targetHour && currentMin >= targetMin) {
		return true
	}
	return false
}

// DailyStats represents aggregated statistics for a user's 24h summary.
type DailyStats struct {
	UserID           uuid.UUID
	PeriodStart      time.Time
	PeriodEnd        time.Time
	NewJobs          int64 // that fit
	SubmittedCount   int64
	NeedsInputCount  int64
	OpenMails        int64
	PendingApprovals int64
	Confirmations    int64
	Invitations      int64
	Rejections       int64
}

// FormatSummary formats the daily summary in the given language for email or push notifications.
func (s DailyStats) FormatSummary(l i18n.Locale) (title, body string) {
	title = i18n.T(l, "notify.summary.title", nil)
	lines := []string{i18n.T(l, "notify.summary.intro", nil), i18n.T(l, "notify.summary.found", map[string]any{"n": s.NewJobs}),
		i18n.T(l, "notify.summary.submitted", map[string]any{"n": s.SubmittedCount})}
	if s.PendingApprovals > 0 {
		lines = append(lines, i18n.T(l, "notify.summary.approvals", map[string]any{"n": s.PendingApprovals}))
	}
	if s.NeedsInputCount > 0 {
		lines = append(lines, i18n.T(l, "notify.summary.needs_input", map[string]any{"n": s.NeedsInputCount}))
	}
	if s.OpenMails > 0 {
		lines = append(lines, i18n.T(l, "notify.summary.mails", map[string]any{"n": s.OpenMails}))
	}
	if s.Invitations > 0 || s.Confirmations > 0 || s.Rejections > 0 {
		lines = append(lines, i18n.T(l, "notify.summary.responses", map[string]any{"invitations": s.Invitations,
			"confirmations": s.Confirmations, "rejections": s.Rejections}))
	}
	return title, strings.Join(lines, "\n")
}

func parseHourMinute(s string) (hour, minute int, err error) {
	parts := strings.Split(strings.TrimSpace(s), ":")
	if len(parts) != 2 {
		return 0, 0, errors.New("invalid format, expected HH:MM")
	}
	hour, err = strconv.Atoi(parts[0])
	if err != nil || hour < 0 || hour > 23 {
		return 0, 0, errors.New("invalid hour")
	}
	minute, err = strconv.Atoi(parts[1])
	if err != nil || minute < 0 || minute > 59 {
		return 0, 0, errors.New("invalid minute")
	}
	return hour, minute, nil
}

func isTimeBetween(t time.Time, startStr, endStr string) bool {
	startHour, startMin, err := parseHourMinute(startStr)
	if err != nil {
		startHour, startMin = 22, 0
	}
	endHour, endMin, err := parseHourMinute(endStr)
	if err != nil {
		endHour, endMin = 8, 0
	}

	startMinutes := startHour*60 + startMin
	endMinutes := endHour*60 + endMin
	currentMinutes := t.Hour()*60 + t.Minute()

	if startMinutes <= endMinutes {
		return currentMinutes >= startMinutes && currentMinutes < endMinutes
	}
	// Wraps around midnight (e.g. 22:00 to 08:00)
	return currentMinutes >= startMinutes || currentMinutes < endMinutes
}
