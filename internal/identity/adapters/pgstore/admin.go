package pgstore

import (
	"context"
	"slices"
	"time"

	"github.com/google/uuid"

	"github.com/1xxn/getafjob/internal/identity"
	"github.com/1xxn/getafjob/internal/identity/adapters/pgstore/q"
)

var _ identity.AdminStore = (*Store)(nil)

// Users lists every account with its activity.
func (s *Store) Users(ctx context.Context, now time.Time) ([]identity.UserSummary, error) {
	var out []identity.UserSummary
	err := s.system(ctx, func(qs *q.Queries) error {
		rows, err := qs.ListUsers(ctx, q.ListUsersParams{Now: now, IdleSince: now.Add(-identity.SessionIdle)})
		for _, r := range rows {
			out = append(out, identity.UserSummary{User: toUser(r.ID, r.Email, r.DisplayName, r.Role, r.Locale, r.DisabledAt),
				CreatedAt: r.CreatedAt, LastSeen: r.LastSeen, Sessions: int(r.Sessions), Passkey: r.HasPasskey})
		}
		return err
	})
	return out, err
}

// PendingInvites lists the invitations that can still be accepted.
func (s *Store) PendingInvites(ctx context.Context, now time.Time) ([]identity.PendingInvite, error) {
	var out []identity.PendingInvite
	err := s.system(ctx, func(qs *q.Queries) error {
		rows, err := qs.PendingInvitations(ctx, now)
		for _, r := range rows {
			out = append(out, identity.PendingInvite{ID: r.ID, Email: r.Email, Role: identity.Role(r.Role), CreatedAt: r.CreatedAt,
				ExpiresAt: r.ExpiresAt})
		}
		return err
	})
	return out, err
}

// RevokeInvite deletes an open invitation.
func (s *Store) RevokeInvite(ctx context.Context, id uuid.UUID) (ok bool, err error) {
	err = s.system(ctx, func(qs *q.Queries) error {
		n, err := qs.RevokeInvitation(ctx, id)
		ok = n > 0
		return err
	})
	return ok, err
}

// SetRole changes a role; the active admins are locked first so two demotions cannot both pass the check.
func (s *Store) SetRole(ctx context.Context, userID uuid.UUID, role identity.Role, e identity.AuditEvent) error {
	return s.system(ctx, func(qs *q.Queries) error {
		admins, err := qs.LockAdmins(ctx)
		if err != nil {
			return err
		}
		if role != identity.RoleOwner && len(admins) == 1 && slices.Contains(admins, userID) {
			return identity.ErrLastAdmin
		}
		n, err := qs.SetUserRole(ctx, q.SetUserRoleParams{ID: userID, Role: string(role)})
		if err != nil {
			return err
		}
		if n == 0 {
			return identity.ErrNotFound
		}
		return audit(ctx, qs, e)
	})
}

// LastAdmin reports whether userID is the only active admin.
func (s *Store) LastAdmin(ctx context.Context, userID uuid.UUID) (last bool, err error) {
	err = s.system(ctx, func(qs *q.Queries) error {
		admins, err := qs.LockAdmins(ctx)
		last = len(admins) == 1 && admins[0] == userID
		return err
	})
	return last, err
}

// SetDisabled disables (at set) or enables (at nil) an account. Disabling ends all its sessions and refuses the last
// active admin (ErrLastAdmin).
func (s *Store) SetDisabled(ctx context.Context, userID uuid.UUID, at *time.Time, e identity.AuditEvent) error {
	return s.system(ctx, func(qs *q.Queries) error {
		if at != nil {
			admins, err := qs.LockAdmins(ctx)
			if err != nil {
				return err
			}
			if len(admins) == 1 && admins[0] == userID {
				return identity.ErrLastAdmin
			}
		}
		n, err := qs.SetUserDisabled(ctx, q.SetUserDisabledParams{ID: userID, DisabledAt: at})
		if err != nil {
			return err
		}
		if n == 0 {
			return identity.ErrNotFound
		}
		if at != nil {
			if _, err := qs.DeleteUserSessions(ctx, userID); err != nil {
				return err
			}
		}
		return audit(ctx, qs, e)
	})
}

// ResetPasskeys removes every passkey and session of an account.
func (s *Store) ResetPasskeys(ctx context.Context, userID uuid.UUID, e identity.AuditEvent) (n int, err error) {
	err = s.system(ctx, func(qs *q.Queries) error {
		rows, err := qs.DeletePasskeys(ctx, userID)
		if err != nil {
			return err
		}
		n = int(rows)
		if _, err := qs.DeleteUserSessions(ctx, userID); err != nil {
			return err
		}
		return audit(ctx, qs, e)
	})
	return n, err
}

// Audit records one event.
func (s *Store) Audit(ctx context.Context, e identity.AuditEvent) error {
	return s.system(ctx, func(qs *q.Queries) error { return audit(ctx, qs, e) })
}
