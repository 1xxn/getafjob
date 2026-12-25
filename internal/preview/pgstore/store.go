// Package pgstore keeps previews in PostgreSQL. Everything runs as the system role: a visitor is no user.
package pgstore

//go:generate go tool sqlc generate -f ../../../sqlc.yaml

import (
	"context"
	"errors"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/1xxn/getafjob/internal/matching"
	"github.com/1xxn/getafjob/internal/platform/db"
	"github.com/1xxn/getafjob/internal/preview"
	"github.com/1xxn/getafjob/internal/preview/pgstore/q"
)

// Store is the PostgreSQL store of previews.
type Store struct{ pool *pgxpool.Pool }

var _ preview.Store = (*Store)(nil)

// New returns a store.
func New(pool *pgxpool.Pool) *Store { return &Store{pool: pool} }

func (s *Store) tx(ctx context.Context, fn func(*q.Queries) error) error {
	err := db.InSystemTx(ctx, s.pool, func(tx pgx.Tx) error { return fn(q.New(tx)) })
	if errors.Is(err, pgx.ErrNoRows) {
		return preview.ErrGone
	}
	return err
}

// Add stores a preview unless as many as most are kept.
func (s *Store) Add(ctx context.Context, id []byte, r preview.Row, now time.Time, most int) (added bool, err error) {
	err = s.tx(ctx, func(qs *q.Queries) error {
		n, err := qs.AddPreview(ctx, q.AddPreviewParams{ID: id, State: r.State, File: r.File, ExpiresAt: r.Expires, Now: now, MaxRows: int64(most)})
		added = n == 1
		return err
	})
	return added, err
}

// State returns the part a page needs.
func (s *Store) State(ctx context.Context, id []byte, now time.Time) (b []byte, err error) {
	err = s.tx(ctx, func(qs *q.Queries) error {
		b, err = qs.PreviewState(ctx, q.PreviewStateParams{ID: id, Now: now})
		return err
	})
	return b, err
}

// SetState replaces that part.
func (s *Store) SetState(ctx context.Context, id, state []byte, now time.Time) error {
	return s.tx(ctx, func(qs *q.Queries) error {
		n, err := qs.SetPreviewState(ctx, q.SetPreviewStateParams{ID: id, State: state, Now: now})
		if err == nil && n == 0 {
			return preview.ErrGone
		}
		return err
	})
}

// Get returns a whole preview.
func (s *Store) Get(ctx context.Context, id []byte, now time.Time) (r preview.Row, err error) {
	err = s.tx(ctx, func(qs *q.Queries) error {
		x, err := qs.PreviewFile(ctx, q.PreviewFileParams{ID: id, Now: now})
		r = preview.Row{State: x.State, File: x.File, Expires: x.ExpiresAt}
		return err
	})
	return r, err
}

// Delete deletes a preview.
func (s *Store) Delete(ctx context.Context, id []byte) error {
	return s.tx(ctx, func(qs *q.Queries) error { return qs.DeletePreview(ctx, id) })
}

// DeleteOld deletes what ran out.
func (s *Store) DeleteOld(ctx context.Context, now time.Time) error {
	return s.tx(ctx, func(qs *q.Queries) error { _, err := qs.DeleteOldPreviews(ctx, now); return err })
}

// OpenJobs counts the open postings.
func (s *Store) OpenJobs(ctx context.Context) (n int, err error) {
	err = s.tx(ctx, func(qs *q.Queries) error {
		c, err := qs.CountOpenJobs(ctx)
		n = int(c)
		return err
	})
	return n, err
}

// OpenTitles lists the open postings.
func (s *Store) OpenTitles(ctx context.Context) (out []preview.Title, err error) {
	err = s.tx(ctx, func(qs *q.Queries) error {
		rows, err := qs.OpenTitles(ctx)
		out = make([]preview.Title, len(rows))
		for i, r := range rows {
			out[i] = preview.Title(r)
		}
		return err
	})
	return out, err
}

// Jobs returns open postings with their text.
func (s *Store) Jobs(ctx context.Context, ids []int64) (out []matching.Job, err error) {
	err = s.tx(ctx, func(qs *q.Queries) error {
		rows, err := qs.JobsByID(ctx, ids)
		for _, r := range rows {
			j := matching.Job{ID: r.ID, Company: r.Company, Title: r.Title, Location: r.Location, Workplace: r.Workplace, Description: r.Description,
				SalaryMin: int(r.SalaryMin), SalaryMax: int(r.SalaryMax), SalaryCurrency: r.SalaryCurrency, FirstSeen: r.FirstSeen}
			if r.Posted.Valid {
				j.Posted = r.Posted.Time
			}
			out = append(out, j)
		}
		return err
	})
	return out, err
}
