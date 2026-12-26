package identity

import (
	"context"
	"errors"
	"time"

	"github.com/google/uuid"
)

// ErrLastAdmin refuses a change that would leave no active admin.
var ErrLastAdmin = errors.New("identity: the last admin must stay")

// ErrSelf refuses an admin action on the admin's own account (use the account page instead).
var ErrSelf = errors.New("identity: not on the own account")

// UserSummary is one row of the admin user list.
type UserSummary struct {
	User
	CreatedAt time.Time
	LastSeen  time.Time
	Sessions  int
	Passkey   bool
}

// PendingInvite is an invitation not yet accepted and not expired.
type PendingInvite struct {
	ID        uuid.UUID
	Email     string
	Role      Role
	CreatedAt time.Time
	ExpiresAt time.Time
}

// AuditEntry is an audit event with its time.
type AuditEntry struct {
	AuditEvent
	At time.Time
}

// AdminStore holds what the admin console reads and changes; all in system context.
type AdminStore interface {
	Users(ctx context.Context, now time.Time) ([]UserSummary, error)
	PendingInvites(ctx context.Context, now time.Time) ([]PendingInvite, error)
	RevokeInvite(ctx context.Context, id uuid.UUID) (bool, error)
	// SetRole changes the role unless it would leave no active admin (ErrLastAdmin).
	SetRole(ctx context.Context, userID uuid.UUID, role Role, audit AuditEvent) error
	// ResetPasskeys removes every passkey and session of an account.
	ResetPasskeys(ctx context.Context, userID uuid.UUID, audit AuditEvent) (int, error)
	// SetDisabled disables (at set) or enables (at nil) an account; disabling ends its sessions and refuses the last
	// active admin (ErrLastAdmin).
	SetDisabled(ctx context.Context, userID uuid.UUID, at *time.Time, audit AuditEvent) error
	// LastAdmin reports whether userID is the only active admin.
	LastAdmin(ctx context.Context, userID uuid.UUID) (bool, error)
}

func (s *Service) admin() AdminStore { return s.store.(AdminStore) }

// byAdmin is what an account's own log says about something an operator did with it. What operators do is in their own
// log (package operator), written by the console and the command line.
func byAdmin(userID uuid.UUID, code string, params map[string]any) AuditEvent {
	return AuditEvent{UserID: &userID, Actor: "admin", Code: code, Params: params}
}

// Users lists every account for the admin console.
func (s *Service) Users(ctx context.Context) ([]UserSummary, error) {
	return s.admin().Users(ctx, s.now())
}

// PendingInvites lists the open invitations.
func (s *Service) PendingInvites(ctx context.Context) ([]PendingInvite, error) {
	return s.admin().PendingInvites(ctx, s.now())
}

// RevokeInvite deletes an open invitation; the link stops working.
func (s *Service) RevokeInvite(ctx context.Context, id uuid.UUID) error {
	ok, err := s.admin().RevokeInvite(ctx, id)
	if err == nil && !ok {
		return ErrNotFound
	}
	return err
}

// ErrNoPasskey refuses to make somebody an operator who could not open the console safely.
var ErrNoPasskey = errors.New("identity: an operator needs a passkey first")

// ErrLastPasskey refuses to remove the only passkey of an operator.
var ErrLastPasskey = errors.New("identity: an operator needs a passkey")

// SetRole gives an account another role; nobody changes their own. An operator has to have a passkey already.
func (s *Service) SetRole(ctx context.Context, by, userID uuid.UUID, role Role) error {
	if by == userID {
		return ErrSelf
	}
	if !role.Valid() {
		return ErrInvalidRole
	}
	if role.Operator() {
		has, _, err := s.store.RecoveryState(ctx, userID)
		if err != nil {
			return err
		}
		if !has {
			return ErrNoPasskey
		}
	}
	return s.admin().SetRole(ctx, userID, role, byAdmin(userID, "identity.role_changed", map[string]any{"role": role}))
}

// SignOutAccount ends every session of an account and records who did it on both sides.
func (s *Service) SignOutAccount(ctx context.Context, by, userID uuid.UUID) (int, error) {
	if by == userID {
		return 0, ErrSelf
	}
	return s.store.DeleteUserSessions(ctx, userID, byAdmin(userID, "identity.signed_out_by_admin", nil))
}

// SetDisabled disables or enables an account from the admin console; a disabled account cannot sign in and its
// sessions end. An admin cannot disable their own account.
func (s *Service) SetDisabled(ctx context.Context, by, userID uuid.UUID, disabled bool) error {
	if by == userID {
		return ErrSelf
	}
	return s.setDisabled(ctx, userID, disabled)
}

// SetDisabledByEmail disables or enables the account with email (admin command).
func (s *Service) SetDisabledByEmail(ctx context.Context, email string, disabled bool) error {
	u, err := s.UserByEmail(ctx, email)
	if err != nil {
		return err
	}
	return s.setDisabled(ctx, u.ID, disabled)
}

func (s *Service) setDisabled(ctx context.Context, userID uuid.UUID, disabled bool) error {
	var at *time.Time
	code := "identity.enabled_by_admin"
	if disabled {
		now := s.now()
		at, code = &now, "identity.disabled_by_admin"
	}
	return s.admin().SetDisabled(ctx, userID, at, byAdmin(userID, code, nil))
}

// CheckDeletion allows users to delete their own account only from a fresh session (ErrReauthRequired), so a
// stolen session cannot wipe it, and never as the last admin (ErrLastAdmin).
func (s *Service) CheckDeletion(ctx context.Context, userID uuid.UUID, token string) error {
	if _, err := s.freshSession(ctx, userID, token); err != nil {
		return err
	}
	last, err := s.admin().LastAdmin(ctx, userID)
	if err != nil {
		return err
	}
	if last {
		return ErrLastAdmin
	}
	return nil
}

// ResetPasskeys removes every passkey and session of an account (admin command), for an operator who lost theirs: the
// next sign-in by mail sets up a new one.
func (s *Service) ResetPasskeys(ctx context.Context, email string) (User, int, error) {
	u, err := s.UserByEmail(ctx, email)
	if err != nil {
		return u, 0, err
	}
	n, err := s.admin().ResetPasskeys(ctx, u.ID, byAdmin(u.ID, "identity.passkeys_reset", nil))
	return u, n, err
}
