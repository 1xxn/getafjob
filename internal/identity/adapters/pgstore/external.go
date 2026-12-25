package pgstore

import (
	"context"
	"time"

	"github.com/google/uuid"

	"github.com/1xxn/getafjob/internal/identity"
	"github.com/1xxn/getafjob/internal/identity/adapters/pgstore/q"
)

// ExternalUser returns the user an account elsewhere belongs to.
func (s *Store) ExternalUser(ctx context.Context, provider, subject string) (u identity.User, err error) {
	err = s.system(ctx, func(qs *q.Queries) error {
		r, err := qs.UserByIdentity(ctx, q.UserByIdentityParams{Provider: provider, Subject: subject})
		if err != nil {
			return notFound(err)
		}
		u = toUser(r.ID, r.Email, r.DisplayName, r.Role, r.Locale, r.DisabledAt)
		return nil
	})
	return u, err
}

// LinkExternal remembers which account the one elsewhere opens.
func (s *Store) LinkExternal(ctx context.Context, userID uuid.UUID, provider, subject string, at time.Time) error {
	return s.system(ctx, func(qs *q.Queries) error {
		return qs.LinkIdentity(ctx, q.LinkIdentityParams{Provider: provider, Subject: subject, UserID: userID, CreatedAt: at})
	})
}

// SignInExternal links an account elsewhere to a user and signs them in.
func (s *Store) SignInExternal(ctx context.Context, userID uuid.UUID, provider, subject string, sess identity.NewSession, at time.Time) (u identity.User, err error) {
	err = s.system(ctx, func(qs *q.Queries) error {
		r, err := qs.GetUser(ctx, userID)
		if err != nil {
			return notFound(err)
		}
		u = toUser(r.ID, r.Email, r.DisplayName, r.Role, r.Locale, r.DisabledAt)
		if u.Disabled {
			return nil
		}
		hasKeys, err := qs.HasPasskeys(ctx, userID)
		if err != nil {
			return err
		}
		if hasKeys {
			return identity.ErrPasskeyRequired
		}
		if err := qs.LinkIdentity(ctx, q.LinkIdentityParams{Provider: provider, Subject: subject, UserID: userID, CreatedAt: at}); err != nil {
			return err
		}
		if err := qs.CreateSession(ctx, q.CreateSessionParams{TokenHash: sess.Hash[:], UserID: u.ID, Method: string(sess.Method),
			CreatedAt: sess.CreatedAt, ExpiresAt: sess.ExpiresAt}); err != nil {
			return err
		}
		return audit(ctx, qs, identity.AuditEvent{UserID: &u.ID, Actor: "user", Code: "identity.signed_in",
			Params: map[string]any{"method": sess.Method}})
	})
	return u, err
}
