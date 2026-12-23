package pgstore

import (
	"context"
	"time"

	"github.com/1xxn/getafjob/internal/identity"
	"github.com/1xxn/getafjob/internal/identity/adapters/pgstore/q"
	"github.com/1xxn/getafjob/internal/platform/i18n"
)

// AddSignUp stores a request unless the address or the client reached its limit; old requests go with it.
func (s *Store) AddSignUp(ctx context.Context, r identity.NewSignUp, since time.Time, perEmail, perClient int) (ok bool, err error) {
	err = s.system(ctx, func(qs *q.Queries) error {
		if err := qs.DeleteOldSignUps(ctx, since); err != nil {
			return err
		}
		n, err := qs.CountSignUps(ctx, q.CountSignUpsParams{Email: r.Email, Client: r.Client[:], Since: since})
		if err != nil || n.ByEmail >= int64(perEmail) || n.ByClient >= int64(perClient) {
			return err
		}
		ok = true
		return qs.InsertSignUp(ctx, q.InsertSignUpParams{Email: r.Email, Client: r.Client[:], CreatedAt: r.At})
	})
	return ok, err
}

// JoinWaitlist adds an address; a known one stays where it is.
func (s *Store) JoinWaitlist(ctx context.Context, email string, locale i18n.Locale, at time.Time) error {
	return s.system(ctx, func(qs *q.Queries) error {
		return qs.JoinWaitlist(ctx, q.JoinWaitlistParams{Email: email, Locale: string(locale), CreatedAt: at})
	})
}

// Waitlist lists the waiting addresses, oldest first.
func (s *Store) Waitlist(ctx context.Context) (out []identity.Waiting, err error) {
	err = s.system(ctx, func(qs *q.Queries) error {
		rows, err := qs.Waitlist(ctx)
		for _, r := range rows {
			out = append(out, identity.Waiting{Email: r.Email, Locale: i18n.Parse(r.Locale), Since: r.CreatedAt, Invited: r.InvitedAt})
		}
		return err
	})
	return out, err
}

// MarkInvited records when a waiting address got its invitation.
func (s *Store) MarkInvited(ctx context.Context, email string, at time.Time) error {
	return s.system(ctx, func(qs *q.Queries) error {
		return qs.MarkInvited(ctx, q.MarkInvitedParams{Email: email, InvitedAt: &at})
	})
}
