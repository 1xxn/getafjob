// Package pgstore implements wishes.Store on PostgreSQL; every call runs in the user's own transaction.
package pgstore

//go:generate go tool sqlc generate -f ../../../../sqlc.yaml

import (
	"context"
	"errors"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/1xxn/getafjob/internal/platform/db"
	"github.com/1xxn/getafjob/internal/wishes"
	"github.com/1xxn/getafjob/internal/wishes/adapters/pgstore/q"
)

// Store is the PostgreSQL store of wishes.
type Store struct{ pool *pgxpool.Pool }

var _ wishes.Store = (*Store)(nil)

// New returns a store on pool (application role).
func New(pool *pgxpool.Pool) *Store { return &Store{pool: pool} }

// Add stores a wish.
func (s *Store) Add(ctx context.Context, userID uuid.UUID, w wishes.Stored) error {
	return db.InUserTx(ctx, s.pool, userID, func(tx pgx.Tx) error {
		return q.New(tx).AddWish(ctx, q.AddWishParams{ID: w.ID, UserID: userID, Sealed: w.Sealed, SaidAt: w.At})
	})
}

// List returns the last wishes, newest first.
func (s *Store) List(ctx context.Context, userID uuid.UUID, limit int) (out []wishes.Stored, err error) {
	err = db.InUserTx(ctx, s.pool, userID, func(tx pgx.Tx) error {
		rows, err := q.New(tx).Wishes(ctx, q.WishesParams{UserID: userID, Limit: int32(min(max(limit, 0), 1000))})
		for _, r := range rows {
			out = append(out, wishes.Stored{ID: r.ID, Sealed: r.Sealed, At: r.SaidAt, Undone: r.UndoneAt})
		}
		return err
	})
	return out, err
}

// Get returns one wish.
func (s *Store) Get(ctx context.Context, userID, id uuid.UUID) (out wishes.Stored, err error) {
	err = db.InUserTx(ctx, s.pool, userID, func(tx pgx.Tx) error {
		r, err := q.New(tx).Wish(ctx, q.WishParams{UserID: userID, ID: id})
		out = wishes.Stored{ID: r.ID, Sealed: r.Sealed, At: r.SaidAt, Undone: r.UndoneAt}
		return err
	})
	if errors.Is(err, pgx.ErrNoRows) {
		return out, wishes.ErrNotFound
	}
	return out, err
}

// Undo marks a wish as undone; false when it was already.
func (s *Store) Undo(ctx context.Context, userID, id uuid.UUID, at time.Time) (ok bool, err error) {
	err = db.InUserTx(ctx, s.pool, userID, func(tx pgx.Tx) error {
		n, err := q.New(tx).UndoWish(ctx, q.UndoWishParams{UserID: userID, ID: id, UndoneAt: &at})
		ok = n > 0
		return err
	})
	return ok, err
}
