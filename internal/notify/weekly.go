package notify

import (
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/google/uuid"

	"github.com/1xxn/getafjob/internal/platform/i18n"
)

// The weekly report goes out on Mondays from reportHour on, by mail only.
const (
	reportHour  = 8
	reportGap   = 6 * 24 * time.Hour
	FormMinutes = 10 // a person takes for one form, said in the mail and on the page of the week
)

// WeekStats is what an agent did in seven days.
type WeekStats struct {
	Found, Sent, Confirmed, Invited, Declined int
	Waiting                                   int // for the user, now
}

func (w WeekStats) empty() bool {
	return w.Found+w.Sent+w.Confirmed+w.Invited+w.Declined+w.Waiting == 0
}

// Format writes the report.
func (w WeekStats) Format(l i18n.Locale) (title, body string) {
	t := func(key string, n int) string { return i18n.T(l, "notify.weekly."+key, map[string]any{"n": n}) }
	lines := []string{t("found", w.Found), t("sent", w.Sent)}
	for _, x := range []struct {
		key string
		n   int
	}{{"confirmed", w.Confirmed}, {"invited", w.Invited}, {"declined", w.Declined}} {
		if x.n > 0 {
			lines = append(lines, t(x.key, x.n))
		}
	}
	parts := []string{i18n.T(l, "notify.weekly.intro", nil), strings.Join(lines, "\n")}
	if m := w.Sent * FormMinutes; m >= 60 {
		parts = append(parts, i18n.T(l, "notify.weekly.time", map[string]any{"time": t("hours", (m+30)/60)}))
	} else if m > 0 {
		parts = append(parts, i18n.T(l, "notify.weekly.time", map[string]any{"time": t("minutes", m)}))
	}
	if w.Waiting > 0 {
		parts = append(parts, t("waiting", w.Waiting))
	}
	return i18n.T(l, "notify.weekly.title", map[string]any{"sent": w.Sent}), strings.Join(parts, "\n\n")
}

// SendWeeklyReports mails the report to everybody whose agent worked or found something. It may run at any time and
// as often as it likes: each user gets one a week.
func (s *Service) SendWeeklyReports(ctx context.Context) (int, error) {
	now := s.now()
	if s.email == nil || now.Weekday() != time.Monday || now.Hour() < reportHour {
		return 0, nil
	}
	users, err := s.store.WeeklyUsers(ctx, now.Add(-reportGap))
	if err != nil {
		return 0, fmt.Errorf("listing weekly reports: %w", err)
	}
	sent := 0
	for _, u := range users {
		ok, err := s.weeklyReport(ctx, u, now)
		if err != nil {
			s.logger.WarnContext(ctx, "weekly report not sent", "user_id", u, "err", err)
		}
		if ok {
			sent++
		}
	}
	return sent, nil
}

func (s *Service) weeklyReport(ctx context.Context, userID uuid.UUID, now time.Time) (bool, error) {
	w, err := s.store.WeekStats(ctx, userID, now.AddDate(0, 0, -7))
	if err != nil || w.empty() {
		return false, err
	}
	to, err := s.store.GetUserEmail(ctx, userID)
	if err != nil || to == "" {
		return false, err
	}
	if first, err := s.store.ClaimEmail(ctx, userID, EmailKindWeekly, now, reportGap); err != nil || !first {
		return false, err
	}
	l := s.locale(ctx, userID)
	title, body := w.Format(l)
	err = s.email.SendEmail(ctx, Email{Kind: EmailKindWeekly, To: to, Locale: l, Subject: title, Body: body + "\n\n" + s.absURL("/report"), Button: button(l, EmailKindWeekly), Off: s.offURL(userID, EmailKindWeekly)})
	return err == nil, err
}

func (s *Service) locale(ctx context.Context, userID uuid.UUID) i18n.Locale {
	l, err := s.store.UserLocale(ctx, userID)
	if err != nil {
		return i18n.Default
	}
	return l
}
