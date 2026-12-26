package pgstore

import (
	"context"
	"errors"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgconn"

	"github.com/1xxn/getafjob/internal/identity"
	"github.com/1xxn/getafjob/internal/identity/adapters/pgstore/q"
	"github.com/1xxn/getafjob/internal/platform/i18n"
)

// RequestAddress stores a request for another address.
func (s *Store) RequestAddress(ctx context.Context, userID uuid.UUID, c identity.AddressChange, h identity.Hash, at, since time.Time, limit int, e identity.AuditEvent) (ok bool, err error) {
	err = s.system(ctx, func(qs *q.Queries) error {
		n, err := qs.CountAuditEvents(ctx, q.CountAuditEventsParams{UserID: &userID, Code: e.Code, CreatedAt: since})
		if err != nil || n >= int64(limit) {
			return err
		}
		if err := qs.AddEmailChange(ctx, q.AddEmailChangeParams{UserID: userID, NewEmail: c.NewEmail, TokenHash: h[:], CreatedAt: at, ExpiresAt: c.ExpiresAt}); err != nil {
			return err
		}
		ok = true
		return audit(ctx, qs, e)
	})
	return ok, err
}

// WaitingAddress returns the request that waits for its link.
func (s *Store) WaitingAddress(ctx context.Context, userID uuid.UUID, now time.Time) (c identity.AddressChange, err error) {
	err = s.user(ctx, userID, func(qs *q.Queries) error {
		r, err := qs.WaitingEmailChange(ctx, q.WaitingEmailChangeParams{UserID: userID, ExpiresAt: now})
		c = identity.AddressChange{NewEmail: r.NewEmail, ExpiresAt: r.ExpiresAt}
		return notFound(err)
	})
	return c, err
}

// setEmail changes the address; ErrEmailTaken when another account has the mailbox.
func setEmail(ctx context.Context, qs *q.Queries, userID uuid.UUID, email string) error {
	r, err := qs.UserByMailbox(ctx, email)
	if err = notFound(err); err == nil && r.ID != userID {
		return identity.ErrEmailTaken
	}
	if err != nil && !errors.Is(err, identity.ErrNotFound) {
		return err
	}
	err = qs.SetEmail(ctx, q.SetEmailParams{ID: userID, Email: email})
	if pg := (*pgconn.PgError)(nil); errors.As(err, &pg) && pg.Code == "23505" { // taken in this moment
		return identity.ErrEmailTaken
	}
	return err
}

// ConfirmAddress changes the address behind a link.
func (s *Store) ConfirmAddress(ctx context.Context, userID uuid.UUID, h, keep, undo identity.Hash, at, undoUntil time.Time, notice func(identity.User, string) error, e identity.AuditEvent) error {
	return s.system(ctx, func(qs *q.Queries) error {
		c, err := qs.EmailChangeByToken(ctx, q.EmailChangeByTokenParams{TokenHash: h[:], UserID: userID, ExpiresAt: at})
		if err != nil {
			return notFound(err)
		}
		r, err := qs.GetUser(ctx, userID)
		if err != nil {
			return notFound(err)
		}
		// A new account under the old address goes on with what this one has used, as after a deletion.
		if err := s.leaving(ctx, qs, userID, at); err != nil {
			return err
		}
		if err := setEmail(ctx, qs, userID, c.NewEmail); err != nil {
			return err
		}
		if err := qs.ConfirmEmailChange(ctx, q.ConfirmEmailChangeParams{ID: c.ID, ConfirmedAt: &at, OldEmail: r.Email, UndoHash: undo[:], UndoUntil: &undoUntil}); err != nil {
			return err
		}
		if _, err := qs.DeleteOtherSessions(ctx, q.DeleteOtherSessionsParams{UserID: userID, Keep: keep[:]}); err != nil {
			return err
		}
		if err := errors.Join(qs.DeleteMagicLinks(ctx, userID), qs.DeleteRecovery(ctx, userID), audit(ctx, qs, e)); err != nil {
			return err
		}
		return notice(toUser(r.ID, r.Email, r.DisplayName, r.Role, r.Locale, r.DisabledAt), c.NewEmail)
	})
}

// UndoAddress brings the address back that a change replaced.
func (s *Store) UndoAddress(ctx context.Context, undo identity.Hash, at time.Time) (u identity.User, err error) {
	err = s.system(ctx, func(qs *q.Queries) error {
		c, err := qs.EmailChangeByUndo(ctx, q.EmailChangeByUndoParams{UndoHash: undo[:], UndoUntil: &at})
		if err != nil {
			return notFound(err)
		}
		if err := setEmail(ctx, qs, c.UserID, c.OldEmail); err != nil {
			return err
		}
		if _, err := qs.DeleteUserSessions(ctx, c.UserID); err != nil {
			return err
		}
		if _, err := qs.DeletePasskeysSince(ctx, q.DeletePasskeysSinceParams{UserID: c.UserID, CreatedAt: c.CreatedAt}); err != nil {
			return err
		}
		if err := errors.Join(qs.DeleteMagicLinks(ctx, c.UserID), qs.DeleteRecovery(ctx, c.UserID),
			qs.DeleteIdentitiesSince(ctx, q.DeleteIdentitiesSinceParams{UserID: c.UserID, CreatedAt: c.CreatedAt}),
			// This change and what followed it; an earlier one keeps its own way back.
			qs.DeleteEmailChangesSince(ctx, q.DeleteEmailChangesSinceParams{UserID: c.UserID, CreatedAt: c.CreatedAt})); err != nil {
			return err
		}
		r, err := qs.GetUser(ctx, c.UserID)
		if err != nil {
			return notFound(err)
		}
		u = toUser(r.ID, r.Email, r.DisplayName, r.Role, r.Locale, r.DisabledAt)
		return audit(ctx, qs, identity.AuditEvent{UserID: &c.UserID, Actor: "user", Code: "identity.address_undone"})
	})
	return u, err
}

// AcceptTerms stores that a user agreed to a text.
func (s *Store) AcceptTerms(ctx context.Context, userID uuid.UUID, t identity.Terms, h identity.Hash, at time.Time, e identity.AuditEvent) error {
	return s.system(ctx, func(qs *q.Queries) error {
		if err := qs.KeepTerms(ctx, q.KeepTermsParams{Hash: h[:], Version: t.Version, Locale: string(t.Locale), Body: t.Text, FirstAt: at}); err != nil {
			return err
		}
		n, err := qs.AcceptTerms(ctx, q.AcceptTermsParams{UserID: userID, Version: t.Version, Hash: h[:], At: at})
		if err != nil || n == 0 {
			return err
		}
		return audit(ctx, qs, e)
	})
}

// AcceptedTerms returns what a user agreed to, newest first.
func (s *Store) AcceptedTerms(ctx context.Context, userID uuid.UUID) (out []identity.AcceptedTerms, err error) {
	err = s.user(ctx, userID, func(qs *q.Queries) error {
		rows, err := qs.AcceptedTerms(ctx, userID)
		for _, r := range rows {
			out = append(out, identity.AcceptedTerms{At: r.At, Terms: identity.Terms{Version: r.Version, Locale: i18n.Locale(r.Locale), Text: r.Body}})
		}
		return err
	})
	return out, err
}
