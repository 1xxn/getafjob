package identity

import (
	"context"
	"time"

	"github.com/google/uuid"

	"github.com/1xxn/getafjob/internal/platform/i18n"
)

// Invitation is a pending invitation.
type Invitation struct {
	ID        uuid.UUID
	Email     string
	Role      Role
	ExpiresAt time.Time
	Accepted  bool
	CV        []byte // see NewInvitation
}

// NewInvitation is stored by Invite.
type NewInvitation struct {
	Email     string
	Role      Role
	Hash      Hash
	CreatedBy *uuid.UUID
	ExpiresAt time.Time
	CV        []byte // key to the CV of a visitor, sealed under the token of the invitation
}

// NewSession is stored when someone signs in.
type NewSession struct {
	Hash      Hash
	Method    Method
	CreatedAt time.Time
	ExpiresAt time.Time
}

// Challenge is the server state of a WebAuthn ceremony between options and response.
type Challenge struct {
	UserID    *uuid.UUID // nil for a sign-in (the user is not known yet)
	Kind      string     // register, login
	Data      []byte     // webauthn.SessionData as JSON
	ExpiresAt time.Time
}

// Passkey is a registered WebAuthn credential.
type Passkey struct {
	ID         []byte
	Name       string
	Credential []byte // webauthn.Credential as JSON
	CreatedAt  time.Time
	LastUsed   time.Time
}

// StoredSession is a session row as Sessions returns it.
type StoredSession struct {
	Hash Hash
	SessionInfo
}

// AuditEvent is an entry of the audit log: a code plus params, never personal data.
type AuditEvent struct {
	UserID *uuid.UUID
	Actor  string // user, admin, system
	Code   string
	Params map[string]any
}

// Store persists identity data. Methods that change several rows run in one transaction.
type Store interface {
	SignUpStore
	ExternalStore
	AddressStore
	TermsStore
	UserByEmail(ctx context.Context, email string) (User, error)
	// UserByMailbox finds the account of the mailbox behind an address: max+x@ is max@. ErrNotFound.
	UserByMailbox(ctx context.Context, email string) (User, error)
	CreateInvitation(ctx context.Context, inv NewInvitation, audit AuditEvent) error
	InvitationByHash(ctx context.Context, h Hash) (Invitation, error)
	// AcceptInvitation creates the user, marks the invitation used and creates the session atomically.
	AcceptInvitation(ctx context.Context, inv Invitation, u User, s NewSession, at time.Time) (User, error)
	// CreateMagicLink stores a link unless the user already got limit links since 'since'; returns false then.
	CreateMagicLink(ctx context.Context, userID uuid.UUID, h Hash, at, expires, since time.Time, limit int) (bool, error)
	// ConsumeMagicLink marks the link used and creates the session atomically. For an account with a passkey it
	// needs a ready recovery, which it uses up; otherwise ErrRecoveryWait and no session. After a
	// recovery it calls notice inside the transaction; an error there rolls everything back.
	ConsumeMagicLink(ctx context.Context, h Hash, s NewSession, at time.Time, notice func(User) error) (User, error)
	// RecoveryState tells whether the user has a passkey and returns a pending recovery (nil if none).
	RecoveryState(ctx context.Context, userID uuid.UUID) (hasPasskeys bool, r *Recovery, err error)
	// StartRecovery stores r unless a recovery is pending or ready; it returns the recovery in force.
	StartRecovery(ctx context.Context, userID uuid.UUID, r Recovery, audit AuditEvent) (Recovery, bool, error)
	CancelRecovery(ctx context.Context, userID uuid.UUID, audit AuditEvent) (bool, error)
	SessionByHash(ctx context.Context, h Hash) (User, Session, error)
	// SetDockLayout saves where the user's live dock sits and how large it is.
	SetDockLayout(ctx context.Context, userID uuid.UUID, layout string) error
	// SetLocale changes the user's UI language.
	SetLocale(ctx context.Context, userID uuid.UUID, locale string) error
	TouchSession(ctx context.Context, h Hash, at time.Time) error
	// RotateSession gives the session old the new token next and marks old replaced; false when another request
	// rotated it first.
	RotateSession(ctx context.Context, old, next Hash, at time.Time) (bool, error)
	// Sessions lists the user's current sessions with their token hashes: before the absolute limit and active
	// since idleSince.
	Sessions(ctx context.Context, userID uuid.UUID, now, idleSince time.Time) ([]StoredSession, error)
	// NameDevice notes on which browser and system a session is.
	NameDevice(ctx context.Context, h Hash, device string) error
	// DeleteUserSession ends one session of the user; false: there is none with this ID.
	DeleteUserSession(ctx context.Context, userID, id uuid.UUID, audit AuditEvent) (bool, error)
	// DeleteOtherSessions ends every session of the user except keep and returns how many ended.
	DeleteOtherSessions(ctx context.Context, userID uuid.UUID, keep Hash, audit AuditEvent) (int, error)
	// DeleteUserSessions ends every session of the user.
	DeleteUserSessions(ctx context.Context, userID uuid.UUID, audit AuditEvent) (int, error)

	// SaveChallenge stores the state of a WebAuthn ceremony; TakeChallenge returns and deletes it if it has the
	// kind and has not expired at now (ErrNotFound otherwise).
	SaveChallenge(ctx context.Context, c Challenge) (uuid.UUID, error)
	TakeChallenge(ctx context.Context, id uuid.UUID, kind string, now time.Time) (Challenge, error)
	// UserByID returns an account with its passkeys.
	UserByID(ctx context.Context, id uuid.UUID) (User, []Passkey, error)
	AddPasskey(ctx context.Context, userID uuid.UUID, p Passkey, audit AuditEvent) error
	// SignInWithPasskey stores the updated credential and creates the session atomically (no session for a
	// disabled user).
	SignInWithPasskey(ctx context.Context, userID uuid.UUID, id, credential []byte, s NewSession, at time.Time) (User, error)
	DeletePasskey(ctx context.Context, userID uuid.UUID, id []byte, audit AuditEvent) (bool, error)
	DeleteSession(ctx context.Context, h Hash, audit AuditEvent) error
	// DeleteExpired removes what ran out at now, including sessions without activity since idleSince.
	DeleteExpired(ctx context.Context, now, idleSince time.Time) error
	// DeleteUser permanently removes a user and their cascading tenant rows. A keyed hash of the address stays for 30
	// days with what was used, so that a new account does not start the free allowance again.
	DeleteUser(ctx context.Context, userID uuid.UUID, at time.Time) error
	// AuditEvents returns all audit log events recorded for a user.
	AuditEvents(ctx context.Context, userID uuid.UUID) ([]AuditEntry, error)
}

// Mail is a mail about an account.
type Mail struct {
	Kind    string // what the mail is, for the operator's log
	To      string
	Locale  i18n.Locale
	Subject string
	Text    string
	Button  string // label of the link in it
}

// Mailer sends mail.
type Mailer interface {
	Send(ctx context.Context, m Mail) error
}
