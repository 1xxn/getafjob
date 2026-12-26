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

// Errors of a sign-in with an account elsewhere.
var (
	// ErrPasskeyRequired: an account with a passkey is not opened by another provider.
	ErrPasskeyRequired = errors.New("identity: this account signs in with its passkey")
	// ErrNoAccount: there is none, and the instance takes no new users.
	ErrNoAccount = errors.New("identity: no account for this address")
	// ErrProveAddress: the provider cannot vouch for the address, so a link has to go there.
	ErrProveAddress = errors.New("identity: the address has to be confirmed by mail")
)

// External is an account elsewhere that a person signed in to.
type External struct {
	Provider, Subject string // the provider's own ID of the account
	Email, Name       string
	Verified          bool // the provider checked the address at some time
	Owner             bool // the provider runs the mailbox, so the address is certainly theirs now
	Locale            i18n.Locale
}

// ExternalStore keeps which accounts elsewhere open which account here.
type ExternalStore interface {
	// ExternalUser returns the user of an account elsewhere; ErrNotFound.
	ExternalUser(ctx context.Context, provider, subject string) (User, error)
	// LinkExternal remembers which account the one elsewhere opens.
	LinkExternal(ctx context.Context, userID uuid.UUID, provider, subject string, at time.Time) error
	// SignInExternal links the account elsewhere and creates the session atomically. ErrPasskeyRequired and no session
	// for a user with a passkey; no session for a disabled one.
	SignInExternal(ctx context.Context, userID uuid.UUID, provider, subject string, s NewSession, at time.Time) (User, error)
}

// SignInExternal opens the account that belongs to an account elsewhere. The first time the addresses decide, but only
// when the provider runs the mailbox: others keep an address as verified long after it went to somebody else. With
// open, someone without an account gets one; created says so.
func (s *Service) SignInExternal(ctx context.Context, x External, open bool) (u User, t Token, created bool, err error) {
	if x.Provider == "" || x.Subject == "" {
		return u, "", false, ErrInvalidToken
	}
	now := s.now()
	t, h := NewToken()
	sess := s.newSession(h, Method(x.Provider), now)
	known, err := s.store.ExternalUser(ctx, x.Provider, x.Subject)
	if errors.Is(err, ErrNotFound) {
		email, nerr := NormalizeEmail(x.Email)
		if nerr != nil || !x.Verified {
			return u, "", false, ErrInvalidEmail
		}
		if !x.Owner {
			return u, "", false, ErrProveAddress
		}
		if known, err = s.store.UserByMailbox(ctx, email); errors.Is(err, ErrNotFound) {
			if !open {
				return u, "", false, ErrNoAccount
			}
			u, err = s.createExternal(ctx, email, x, sess, now)
			return u, t, err == nil, err
		}
	}
	if err != nil {
		return u, "", false, err
	}
	u, err = s.store.SignInExternal(ctx, known.ID, x.Provider, x.Subject, sess, now)
	if err != nil {
		return u, "", false, err
	}
	if u.Disabled {
		return u, "", false, ErrUserDisabled
	}
	return u, t, created, nil
}

// createExternal makes the account the way every account is made: with an invitation, used at once.
func (s *Service) createExternal(ctx context.Context, email string, x External, sess NewSession, now time.Time) (User, error) {
	if _, domain, _ := strings.Cut(email, "@"); slices.Contains(throwaway, domain) {
		return User{}, ErrThrowaway
	}
	_, hash := NewToken()
	if err := s.store.CreateInvitation(ctx, NewInvitation{Email: email, Role: RoleUser, Hash: hash, ExpiresAt: now.Add(time.Minute)},
		AuditEvent{Actor: "user", Code: "identity.signup_requested"}); err != nil {
		return User{}, err
	}
	inv, err := s.store.InvitationByHash(ctx, hash)
	if err != nil {
		return User{}, err
	}
	name := CleanDisplayName(x.Name)
	if name == "" {
		name, _, _ = strings.Cut(email, "@")
	}
	u, err := s.store.AcceptInvitation(ctx, inv, User{Email: email, DisplayName: name, Role: RoleUser, Locale: i18n.Parse(string(x.Locale))}, sess, now)
	if err != nil {
		return u, err
	}
	return u, s.store.LinkExternal(ctx, u.ID, x.Provider, x.Subject, now)
}
