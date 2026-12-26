package identity

import (
	"context"
	"errors"
	"slices"
	"strings"
	"time"

	"github.com/google/uuid"

	"github.com/1xxn/getafjob/internal/platform/i18n"
)

// Changing the address: the link in the new mailbox works for AddressTTL, the old one can take the change back for
// AddressUndo, and an account may ask addressPerDay times.
const (
	AddressTTL    = time.Hour
	AddressUndo   = 7 * 24 * time.Hour
	addressPerDay = 5
)

// AddressChange is a request for another address.
type AddressChange struct {
	NewEmail  string
	ExpiresAt time.Time
}

// AddressStore keeps the changes of addresses.
type AddressStore interface {
	// RequestAddress stores a request in place of one that waits; false: the account asked limit times since then.
	RequestAddress(ctx context.Context, userID uuid.UUID, c AddressChange, h Hash, at, since time.Time, limit int, audit AuditEvent) (bool, error)
	// WaitingAddress is the request that waits for its link; ErrNotFound.
	WaitingAddress(ctx context.Context, userID uuid.UUID, now time.Time) (AddressChange, error)
	// ConfirmAddress changes the address of the user the link belongs to and ends their other sessions. notice runs inside
	// the transaction with the account as it was and its new address; an error there rolls everything back. ErrNotFound: no
	// such link, ErrEmailTaken.
	ConfirmAddress(ctx context.Context, userID uuid.UUID, h, keep, undo Hash, at, undoUntil time.Time, notice func(old User, email string) error, audit AuditEvent) error
	// UndoAddress brings the old address back, ends all sessions and removes every way in added since the request.
	UndoAddress(ctx context.Context, undo Hash, at time.Time) (User, error)
}

// RequestAddress mails a link to a new address. Only a fresh session may ask (ErrReauthRequired). Whether the address has
// an account already stays unsaid; nothing is sent to it then.
func (s *Service) RequestAddress(ctx context.Context, userID uuid.UUID, session, email string) error {
	if s.mailer == nil {
		return ErrMailDisabled
	}
	if _, err := s.freshSession(ctx, userID, session); err != nil {
		return err
	}
	email, err := usable(email)
	if err != nil {
		return err
	}
	u, err := s.UserByID(ctx, userID)
	if err != nil {
		return err
	}
	if email == u.Email {
		return ErrInvalidEmail
	}
	now := s.now()
	token, hash := NewToken()
	ok, err := s.store.RequestAddress(ctx, userID, AddressChange{NewEmail: email, ExpiresAt: now.Add(AddressTTL)}, hash, now, now.Add(-24*time.Hour), addressPerDay,
		AuditEvent{UserID: &userID, Actor: "user", Code: "identity.address_requested"})
	if err != nil {
		return err
	}
	if !ok {
		return ErrTooMany
	}
	if x, err := s.store.UserByMailbox(ctx, email); err == nil && x.ID != userID {
		return nil
	} else if err != nil && !errors.Is(err, ErrNotFound) {
		return err
	}
	// The mail goes to the address as it was stored, never to the request's own text.
	c, err := s.store.WaitingAddress(ctx, userID, now)
	if err != nil {
		return err
	}
	l := u.Locale
	return s.mailer.Send(ctx, Mail{Kind: "address", To: c.NewEmail, Locale: l, Subject: i18n.T(l, "mail.address.subject", nil), Button: i18n.T(l, "address.submit", nil),
		Text: i18n.T(l, "mail.address.body", map[string]any{"name": u.DisplayName, "link": s.link("/address/", token), "expires": s.stamp(l, now.Add(AddressTTL))})})
}

// usable checks an address someone wants to have an account under.
func usable(email string) (string, error) {
	email, err := NormalizeEmail(email)
	if err != nil {
		return "", err
	}
	_, domain, _ := strings.Cut(email, "@")
	if slices.ContainsFunc(throwaway, func(d string) bool { return domain == d || strings.HasSuffix(domain, "."+d) }) {
		return "", ErrThrowaway
	}
	return email, nil
}

// WaitingAddress is the change that waits for its link; nil: none.
func (s *Service) WaitingAddress(ctx context.Context, userID uuid.UUID) (*AddressChange, error) {
	c, err := s.store.WaitingAddress(ctx, userID, s.now())
	if errors.Is(err, ErrNotFound) {
		return nil, nil
	}
	return &c, err
}

// ConfirmAddress uses the link. It counts only for the account that asked, signed in: a typing mistake must not hand the
// account to whoever owns that mailbox. The old address gets a notice with a way back.
func (s *Service) ConfirmAddress(ctx context.Context, userID uuid.UUID, session, token string) error {
	h, ok := ParseToken(token)
	if !ok {
		return ErrInvalidToken
	}
	keep, _ := ParseToken(session)
	now := s.now()
	undo, undoHash := NewToken()
	until := now.Add(AddressUndo)
	err := s.store.ConfirmAddress(ctx, userID, h, keep, undoHash, now, until, func(old User, email string) error {
		if s.mailer == nil {
			return nil
		}
		l := old.Locale
		return s.mailer.Send(ctx, Mail{Kind: "address_changed", To: old.Email, Locale: l, Subject: i18n.T(l, "mail.address_changed.subject", nil), Button: i18n.T(l, "address.undo.submit", nil),
			Text: i18n.T(l, "mail.address_changed.body", map[string]any{"name": old.DisplayName, "email": hideAddress(email), "time": s.stamp(l, now), "until": s.stamp(l, until),
				"link": s.link("/address/undo/", undo)})})
	}, AuditEvent{UserID: &userID, Actor: "user", Code: "identity.address_changed"})
	if errors.Is(err, ErrNotFound) {
		return ErrInvalidToken
	}
	return err
}

// hideAddress shows enough of an address to know it by, but not all: the old mailbox may be somebody else's by now.
func hideAddress(email string) string {
	local, domain, _ := strings.Cut(email, "@")
	return string([]rune(local)[:1]) + "***@" + domain
}

// UndoAddress takes a change back. Whoever holds the link reads the old mailbox, so it needs no session. ErrInvalidToken,
// ErrEmailTaken when the old address has another account by now.
func (s *Service) UndoAddress(ctx context.Context, token string) (User, error) {
	h, ok := ParseToken(token)
	if !ok {
		return User{}, ErrInvalidToken
	}
	u, err := s.store.UndoAddress(ctx, h, s.now())
	if errors.Is(err, ErrNotFound) {
		return u, ErrInvalidToken
	}
	return u, err
}
