package pgstore

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"time"

	"github.com/google/uuid"

	"github.com/1xxn/getafjob/internal/identity"
	"github.com/1xxn/getafjob/internal/identity/adapters/pgstore/q"
)

// kept is how long a deleted address is remembered, which is also what the free allowance counts over.
const kept = 30 * 24 * time.Hour

// WithAddressKey sets the secret that hashes deleted addresses; without one nothing is remembered of them.
func (s *Store) WithAddressKey(key []byte) *Store { s.addressKey = key; return s }

func (s *Store) addressHash(mailbox string) []byte {
	m := hmac.New(sha256.New, s.addressKey)
	m.Write([]byte(mailbox))
	return m.Sum(nil)
}

// UserByMailbox looks up the account of a mailbox.
func (s *Store) UserByMailbox(ctx context.Context, email string) (u identity.User, err error) {
	err = s.system(ctx, func(qs *q.Queries) error {
		r, err := qs.UserByMailbox(ctx, email)
		if err != nil {
			return notFound(err)
		}
		u = toUser(r.ID, r.Email, r.DisplayName, r.Role, r.Locale, r.DisabledAt)
		return nil
	})
	return u, err
}

// leaving remembers what an account that is deleted had used, under a hash of its mailbox.
func (s *Store) leaving(ctx context.Context, qs *q.Queries, userID uuid.UUID, at time.Time) error {
	if s.addressKey == nil {
		return nil
	}
	r, err := qs.Leaving(ctx, q.LeavingParams{UserID: userID, At: at, CountedSince: at.Add(-kept)})
	if err != nil {
		return notFound(err)
	}
	return qs.KeepDeleted(ctx, q.KeepDeletedParams{Hash: s.addressHash(r.Mailbox), Since: r.Since, Sent: r.Sent, DeletedAt: at})
}

// returned lets a new account go on where a deleted one of the same mailbox stopped.
func (s *Store) returned(ctx context.Context, qs *q.Queries, userID uuid.UUID, at time.Time) error {
	if s.addressKey == nil {
		return nil
	}
	mailbox, err := qs.Mailbox(ctx, userID)
	if err != nil {
		return err
	}
	return qs.Returned(ctx, q.ReturnedParams{UserID: userID, Hash: s.addressHash(mailbox), KeptSince: at.Add(-kept)})
}
