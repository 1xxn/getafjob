// Package mail adapts platform/mail to notify.EmailClient.
package mail

import (
	"context"

	"github.com/1xxn/getafjob/internal/notify"
	"github.com/1xxn/getafjob/internal/platform/i18n"
	platformmail "github.com/1xxn/getafjob/internal/platform/mail"
)

// Sender delivers email notifications using platform/mail.Sender.
type Sender struct {
	sender *platformmail.Sender
}

// NewSender wraps a platform mail sender.
func NewSender(s *platformmail.Sender) *Sender {
	return &Sender{sender: s}
}

// SendEmail delivers a mail in the look of all mails.
func (s *Sender) SendEmail(ctx context.Context, m notify.Email) error {
	if s.sender == nil {
		return nil
	}
	return s.sender.Send(ctx, platformmail.Notice{Kind: m.Kind, Locale: m.Locale, Subject: m.Subject, Text: m.Body, Unsubscribe: m.Off,
		Reason: i18n.T(m.Locale, "mail.notify.reason", nil)}.Message(m.To))
}
