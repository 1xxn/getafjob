// Package pgstore implements answers.Store on PostgreSQL; every call runs in the user's own transaction.
package pgstore

//go:generate go tool sqlc generate -f ../../../../sqlc.yaml

import (
	"context"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/1xxn/getafjob/internal/answers"
	"github.com/1xxn/getafjob/internal/answers/adapters/pgstore/q"
	"github.com/1xxn/getafjob/internal/platform/db"
)

// Store is the PostgreSQL store of resolutions.
type Store struct{ pool *pgxpool.Pool }

var _ answers.Store = (*Store)(nil)

// New returns a store on pool (application role).
func New(pool *pgxpool.Pool) *Store { return &Store{pool: pool} }

// Resolutions lists the stored answers of an application, oldest first.
func (s *Store) Resolutions(ctx context.Context, userID, appID uuid.UUID) (out []answers.Stored, err error) {
	err = db.InUserTx(ctx, s.pool, userID, func(tx pgx.Tx) error {
		rows, err := q.New(tx).Resolutions(ctx, q.ResolutionsParams{ApplicationID: appID, UserID: userID})
		for _, r := range rows {
			out = append(out, answers.Stored{ID: r.ID, Method: answers.Method(r.Method), Sealed: r.Sealed, At: r.CreatedAt})
		}
		return err
	})
	return out, err
}

// AddResolutions stores answers of an application, all or none.
func (s *Store) AddResolutions(ctx context.Context, userID, appID uuid.UUID, rs []answers.Stored) error {
	return db.InUserTx(ctx, s.pool, userID, func(tx pgx.Tx) error {
		qs := q.New(tx)
		for _, r := range rs {
			if err := qs.AddResolution(ctx, q.AddResolutionParams{ID: r.ID, UserID: userID, ApplicationID: appID,
				Method: string(r.Method), Sealed: r.Sealed, CreatedAt: r.At}); err != nil {
				return err
			}
		}
		return nil
	})
}
