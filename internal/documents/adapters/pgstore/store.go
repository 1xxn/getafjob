// Package pgstore implements documents.Store on PostgreSQL; every call runs in the user's own transaction.
package pgstore

//go:generate go tool sqlc generate -f ../../../../sqlc.yaml

import (
	"context"
	"errors"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/1xxn/getafjob/internal/documents"
	"github.com/1xxn/getafjob/internal/documents/adapters/pgstore/q"
	"github.com/1xxn/getafjob/internal/platform/db"
)

// Store is the PostgreSQL store of documents.
type Store struct{ pool *pgxpool.Pool }

var _ documents.Store = (*Store)(nil)

// New returns a store on pool (application role).
func New(pool *pgxpool.Pool) *Store { return &Store{pool: pool} }

// Options returns what the user allowed; nothing before they chose.
func (s *Store) Options(ctx context.Context, userID uuid.UUID) (out documents.Options, err error) {
	err = db.InUserTx(ctx, s.pool, userID, func(tx pgx.Tx) error {
		r, err := q.New(tx).Options(ctx, userID)
		out = documents.Options{TailorCV: r.TailorCv, Letters: r.Letters}
		return err
	})
	if errors.Is(err, pgx.ErrNoRows) {
		return documents.Options{}, nil
	}
	return out, err
}

// SetOptions stores what the user allows.
func (s *Store) SetOptions(ctx context.Context, userID uuid.UUID, o documents.Options) error {
	return db.InUserTx(ctx, s.pool, userID, func(tx pgx.Tx) error {
		return q.New(tx).SetOptions(ctx, q.SetOptionsParams{UserID: userID, TailorCv: o.TailorCV, Letters: o.Letters})
	})
}

// Edits returns the user's own versions of letters, sealed, by job.
func (s *Store) Edits(ctx context.Context, userID uuid.UUID) (map[int64][]byte, error) {
	out := map[int64][]byte{}
	err := db.InUserTx(ctx, s.pool, userID, func(tx pgx.Tx) error {
		rows, err := q.New(tx).Edits(ctx, userID)
		for _, r := range rows {
			out[r.JobID] = r.Sealed
		}
		return err
	})
	return out, err
}

// SaveEdit stores the user's version for a job; without one it is removed.
func (s *Store) SaveEdit(ctx context.Context, userID uuid.UUID, jobID int64, sealed []byte, at time.Time) error {
	return db.InUserTx(ctx, s.pool, userID, func(tx pgx.Tx) error {
		if sealed == nil {
			return q.New(tx).DeleteEdit(ctx, q.DeleteEditParams{UserID: userID, JobID: jobID})
		}
		return q.New(tx).SaveEdit(ctx, q.SaveEditParams{UserID: userID, JobID: jobID, Sealed: sealed, UpdatedAt: at})
	})
}

// Keep stores what an application of the user goes out with.
func (s *Store) Keep(ctx context.Context, userID, appID uuid.UUID, sealed []byte, at time.Time) error {
	return db.InUserTx(ctx, s.pool, userID, func(tx pgx.Tx) error {
		return q.New(tx).KeepSent(ctx, q.KeepSentParams{ApplicationID: appID, UserID: userID, Sealed: sealed, UpdatedAt: at})
	})
}

// Sent returns what an application went out with.
func (s *Store) Sent(ctx context.Context, userID, appID uuid.UUID) (sealed []byte, at time.Time, err error) {
	err = db.InUserTx(ctx, s.pool, userID, func(tx pgx.Tx) error {
		r, err := q.New(tx).Sent(ctx, q.SentParams{UserID: userID, ApplicationID: appID})
		sealed, at = r.Sealed, r.UpdatedAt
		return err
	})
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, at, documents.ErrNotFound
	}
	return sealed, at, err
}
