package notify

import (
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/google/uuid"

	"github.com/1xxn/getafjob/internal/platform/i18n"
)

// A push message has two lines, a mail has room: it says what happened, what it is about and what comes next.

// maybe returns a text of the catalog, "" when there is none under the key.
func maybe(l i18n.Locale, key string, params map[string]any) string {
	if s := i18n.T(l, key, params); s != key {
		return s
	}
	return ""
}

// mailText is the body of a notification as a mail: its long text and the application or job it is about.
func mailText(l i18n.Locale, n Notification) string {
	if n.Key == "" {
		return n.Body
	}
	params := plainParams(n.Params)
	text := maybe(l, "notify."+n.Key+".mail", params)
	if text == "" {
		return n.Body
	}
	if f := facts(l, params); f != "" {
		text += "\n\n" + f
	}
	return text
}

// foreign takes out of a text from a company's page or mail what a notice would show as a link, a heading or a list.
var foreign = strings.NewReplacer("://", " ", "[", "(", "]", ")", "• ", "", "# ", "")

func plainParams(params map[string]any) map[string]any {
	out := make(map[string]any, len(params))
	for k, v := range params {
		if t, ok := v.(string); ok {
			v = foreign.Replace(strings.Join(strings.Fields(t), " "))
		}
		out[k] = v
	}
	return out
}

// facts are the company, the job and the place, a line each (platform/mail makes a table of them).
func facts(l i18n.Locale, params map[string]any) string {
	var out []string
	seen := map[string]bool{}
	for _, k := range []string{"company", "title", "place"} {
		v, _ := params[k].(string)
		if v = strings.TrimSpace(v); v != "" && !seen[v] {
			seen[v] = true
			out = append(out, i18n.T(l, "notify.fact."+k, nil)+": "+v)
		}
	}
	return strings.Join(out, "\n")
}

// button is the label of the link of a mail; the kinds of one family share theirs.
func button(l i18n.Locale, key string) string {
	if b := maybe(l, "notify."+key+".button", nil); b != "" {
		return b
	}
	family, _, _ := strings.Cut(key, ".")
	return maybe(l, "notify."+family+".button", nil)
}

// bundleKeys are the notices whose button a bundled mail has.
var bundleKeys = map[string]string{EmailKindNeedsInput: "need", EmailKindApprovals: "approval", EmailKindNewJobs: "new_jobs", EmailKindSearchAlerts: "search_alert", EmailKindDailySummary: "summary"}

const (
	newUserSpan  = 14 * 24 * time.Hour // who is longer here is no new user any more
	startedSpan  = 48 * time.Hour      // a welcome later than that would be odd
	unfinishedAt = 20 * time.Hour      // after signing up, when the agent has not started
	unfinishedTo = 4 * 24 * time.Hour  // later nobody expects it
	once         = 100 * 365 * 24 * time.Hour
)

// Mails of the first days; each goes out once.
const (
	EmailKindWelcome    = "welcome"
	EmailKindUnfinished = "unfinished"
)

// NewUser is somebody in their first days.
type NewUser struct {
	ID      uuid.UUID
	Created time.Time
	Started *time.Time // when they allowed the agent to apply; nil: it has not started
	News    bool       // they take mails that are not about an application
}

// SendWelcomes writes to people in their first days: once when their agent has started, and once when they stopped on
// the way there. It may run as often as it likes.
func (s *Service) SendWelcomes(ctx context.Context) (int, error) {
	now := s.now()
	if s.email == nil || now.Hour() < 8 || now.Hour() >= 20 {
		return 0, nil
	}
	users, err := s.store.NewUsers(ctx, now.Add(-newUserSpan))
	if err != nil {
		return 0, fmt.Errorf("listing new users: %w", err)
	}
	sent := 0
	for _, u := range users {
		kind, path := "", ""
		switch age := now.Sub(u.Created); {
		case u.Started != nil && now.Sub(*u.Started) < startedSpan:
			kind, path = EmailKindWelcome, "/"
		case u.Started == nil && u.News && age > unfinishedAt && age < unfinishedTo:
			kind, path = EmailKindUnfinished, "/setup"
		default:
			continue
		}
		ok, err := s.welcome(ctx, u.ID, kind, path, now)
		if err != nil {
			s.logger.WarnContext(ctx, "mail to a new user not sent", "user_id", u.ID, "kind", kind, "err", err)
		}
		if ok {
			sent++
		}
	}
	return sent, nil
}

func (s *Service) welcome(ctx context.Context, userID uuid.UUID, kind, path string, now time.Time) (bool, error) {
	to, err := s.store.GetUserEmail(ctx, userID)
	if err != nil || to == "" {
		return false, err
	}
	if first, err := s.store.ClaimEmail(ctx, userID, kind, now, once); err != nil || !first {
		return false, err
	}
	l := s.locale(ctx, userID)
	m := Email{Kind: kind, To: to, Locale: l, Subject: i18n.T(l, "notify."+kind+".title", nil), Button: button(l, kind),
		Body: i18n.T(l, "notify."+kind+".mail", map[string]any{"link": s.absURL(path)})}
	if kind == EmailKindUnfinished {
		m.Off = s.offURL(userID, EmailKindNews)
	}
	return true, s.email.SendEmail(ctx, m)
}
