package operator

import (
	"context"
	"errors"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/google/uuid"
)

// Kinds of an announcement.
const (
	KindNews  = "news"
	KindTerms = "terms" // a change of the terms: goes to everybody, by mail, some weeks before it starts
)

// AudienceAll is everybody; any other audience is the key of a plan (free, plus, pro).
const AudienceAll = "all"

// Announcement goes to all customers or those of a plan. Title and Text are by language (en, de); both are required.
type Announcement struct {
	ID          uuid.UUID
	Kind        string // KindNews when empty
	Title, Text map[string]string
	Audience    string
	Banner      bool // shown in the app from From until Until, until the customer closes it
	Mail        bool // sent from From on, in batches
	From        time.Time
	Until       time.Time // zero: until it is stopped
	Effective   time.Time // KindTerms: when the new terms start
	// Read only:
	By      string
	Created time.Time
	Stopped *time.Time
	People  int // who gets the mail
	Mailed  int
	Failed  int
}

// Banner is an announcement as one customer sees it.
type Banner struct {
	ID          uuid.UUID
	Kind        string
	Title, Text string
}

// AnnouncementStore keeps announcements.
type AnnouncementStore interface {
	AddAnnouncement(ctx context.Context, a Announcement, by *uuid.UUID, e Entry) error
	Announcements(ctx context.Context, limit int) ([]Announcement, error)
	StopAnnouncement(ctx context.Context, id uuid.UUID, at time.Time, e Entry) error
	Banners(ctx context.Context, userID uuid.UUID, locale string, now time.Time) ([]Banner, error)
	CloseBanner(ctx context.Context, userID, id uuid.UUID, now time.Time) error
	// TakeMails takes the next people who have no mail yet and marks them, so that nobody gets two.
	TakeMails(ctx context.Context, now time.Time, limit int) ([]AnnouncementMail, error)
	// MailResult says how it went; an empty result hands the person back to the next batch.
	MailResult(ctx context.Context, id, userID uuid.UUID, result string) error
}

// AnnouncementMail is one mail to send.
type AnnouncementMail struct {
	ID, UserID    uuid.UUID
	Email, Locale string
	Kind          string
	Title, Text   string
	Effective     time.Time
}

// TermsNotice is how long before new terms start their announcement has to begin.
const TermsNotice = 30 * 24 * time.Hour

// Languages an announcement needs.
var languages = []string{"en", "de"}

// Bounds of an announcement, in characters.
const (
	maxTitle  = 120
	maxNotice = 4000
)

// Codes of the log.
const (
	CodeAnnounced = "admin.announced"
	CodeStopped   = "admin.announcement_stopped"
)

func (s *Service) checkAnnouncement(a *Announcement) error {
	now := s.now()
	if a.Kind == "" {
		a.Kind = KindNews
	}
	if a.From.IsZero() || a.From.Before(now) {
		a.From = now
	}
	if a.Audience == "" {
		a.Audience = AudienceAll
	}
	title, text := map[string]string{}, map[string]string{}
	for _, l := range languages {
		title[l], text[l] = strings.Join(strings.Fields(a.Title[l]), " "), strings.TrimSpace(a.Text[l])
		switch {
		case title[l] == "":
			return &InvalidError{"title." + l, ReasonMissing}
		case text[l] == "":
			return &InvalidError{"text." + l, ReasonMissing}
		case utf8.RuneCountInString(title[l]) > maxTitle:
			return &InvalidError{"title." + l, ReasonRange}
		case utf8.RuneCountInString(text[l]) > maxNotice:
			return &InvalidError{"text." + l, ReasonRange}
		}
	}
	a.Title, a.Text = title, text
	switch {
	case a.Kind != KindNews && a.Kind != KindTerms:
		return &InvalidError{"kind", ReasonUnknown}
	case !a.Banner && !a.Mail:
		return &InvalidError{"channel", ReasonMissing}
	case a.Mail && !s.o.Mail:
		return &InvalidError{"mail", ReasonMail}
	case !a.Until.IsZero() && !a.Until.After(a.From):
		return &InvalidError{"until", ReasonOrder}
	}
	if a.Kind == KindTerms {
		// The terms promise a mail to everybody in good time.
		switch {
		case !a.Mail:
			return &InvalidError{"mail", ReasonMissing}
		case a.Audience != AudienceAll:
			return &InvalidError{"audience", ReasonUnknown}
		case a.Effective.Before(a.From.Add(TermsNotice)):
			return &InvalidError{"effective", ReasonOrder}
		}
	}
	return nil
}

// Announce saves an announcement and writes the log; banner and mail follow by themselves.
func (s *Service) Announce(ctx context.Context, actor uuid.UUID, a Announcement) error {
	if err := s.checkAnnouncement(&a); err != nil {
		return err
	}
	id, err := uuid.NewV7()
	if err != nil {
		return err
	}
	a.ID, a.Created = id, s.now()
	return s.store.AddAnnouncement(ctx, a, known(actor), s.entry(Entry{Actor: known(actor), Code: CodeAnnounced, Details: map[string]any{
		"announcement": id.String(), "kind": a.Kind, "title": a.Title["en"], "audience": a.Audience, "banner": a.Banner, "mail": a.Mail}}))
}

// shownAnnouncements is how many announcements the console lists.
const shownAnnouncements = 50

// Announcements returns the latest ones with how far their mail is.
func (s *Service) Announcements(ctx context.Context) ([]Announcement, error) {
	return s.store.Announcements(ctx, shownAnnouncements)
}

// StopAnnouncement takes the banner away and sends no further mail; ErrNotFound when it has stopped already.
func (s *Service) StopAnnouncement(ctx context.Context, actor, id uuid.UUID) error {
	return s.store.StopAnnouncement(ctx, id, s.now(), s.entry(Entry{Actor: known(actor), Code: CodeStopped, Details: map[string]any{"announcement": id.String()}}))
}

// Banners returns what a customer sees now.
func (s *Service) Banners(ctx context.Context, userID uuid.UUID, locale string) ([]Banner, error) {
	return s.store.Banners(ctx, userID, locale, s.now())
}

// CloseBanner hides a banner from the customer for good.
func (s *Service) CloseBanner(ctx context.Context, userID, id uuid.UUID) error {
	return s.store.CloseBanner(ctx, userID, id, s.now())
}

// SendAnnouncements sends the next mails, at most limit, and reports whether more wait. A mail that fails is not tried
// again, because it is not known whether it arrived; the console shows how many.
func (s *Service) SendAnnouncements(ctx context.Context, limit int, send func(context.Context, AnnouncementMail) error) (more bool, err error) {
	list, err := s.store.TakeMails(ctx, s.now(), limit)
	if err != nil {
		return false, err
	}
	var errs []error
	for _, m := range list {
		result := "" // the service stops: the next batch takes them
		if ctx.Err() == nil {
			if result = MailSent; send(ctx, m) != nil {
				result = MailFailed
			}
		}
		errs = append(errs, s.store.MailResult(context.WithoutCancel(ctx), m.ID, m.UserID, result))
	}
	return len(list) == limit, errors.Join(errs...)
}
