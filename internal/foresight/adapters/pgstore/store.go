// Package pgstore implements foresight.Store on PostgreSQL. Known forms are public; what a user is asked belongs to them
// and is read in their own transaction.
package pgstore

//go:generate go tool sqlc generate -f ../../../../sqlc.yaml

import (
	"context"
	"encoding/json"
	"errors"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/1xxn/getafjob/internal/foresight"
	"github.com/1xxn/getafjob/internal/foresight/adapters/pgstore/q"
	"github.com/1xxn/getafjob/internal/platform/applymode"
	"github.com/1xxn/getafjob/internal/platform/db"
)

// Store is the PostgreSQL store.
type Store struct{ pool *pgxpool.Pool }

var _ foresight.Store = (*Store)(nil)

// New returns a store on pool (application role).
func New(pool *pgxpool.Pool) *Store { return &Store{pool: pool} }

func (s *Store) user(ctx context.Context, userID uuid.UUID, fn func(*q.Queries) error) error {
	return db.InUserTx(ctx, s.pool, userID, func(tx pgx.Tx) error { return fn(q.New(tx)) })
}

func small(n int) int16 { return int16(min(max(n, 0), 100)) } // a score

func rows(n int) int32 { return int32(min(max(n, 0), 10_000)) }

// Unread implements foresight.Store.
func (s *Store) Unread(ctx context.Context, now time.Time, limit int) (out []foresight.Job, err error) {
	err = db.InSystemTx(ctx, s.pool, func(tx pgx.Tx) error {
		list, err := q.New(tx).UnreadForms(ctx, q.UnreadFormsParams{Now: now, Portals: applymode.Portals(), MaxRows: rows(limit)})
		for _, r := range list {
			out = append(out, foresight.Job{ID: r.ID, Source: r.Source, ExternalID: r.ExternalID, Company: r.Company, Title: r.Title, Location: r.Location,
				URL: r.Url, ApplyURL: r.ApplyUrl, Score: int(r.Score)})
		}
		return err
	})
	return out, err
}

func missing(err error) error {
	if errors.Is(err, pgx.ErrNoRows) {
		return foresight.ErrNotFound
	}
	return err
}

// Form implements foresight.Store.
func (s *Store) Form(ctx context.Context, jobID int64) (foresight.Form, error) {
	r, err := q.New(s.pool).GetForm(ctx, jobID)
	if err != nil {
		return foresight.Form{}, missing(err)
	}
	f := foresight.Form{JobID: r.JobID, State: foresight.State(r.State), ReadAt: r.ReadAt, Hash: r.Hash, Seen: r.Seen}
	return f, json.Unmarshal(r.Fields, &f.Fields)
}

// Job implements foresight.Store.
func (s *Store) Job(ctx context.Context, jobID int64) (foresight.Job, error) {
	r, err := q.New(s.pool).GetJob(ctx, jobID)
	return foresight.Job{ID: r.ID, Source: r.Source, ExternalID: r.ExternalID, Company: r.Company, Title: r.Title, Location: r.Location, URL: r.Url,
		ApplyURL: r.ApplyUrl, Description: r.Description}, missing(err)
}

// SaveForm implements foresight.Store.
func (s *Store) SaveForm(ctx context.Context, f foresight.Form, next time.Time) error {
	fields := f.Fields
	if fields == nil {
		fields = []foresight.Field{}
	}
	b, err := json.Marshal(fields)
	if err != nil {
		return err
	}
	n, err := q.New(s.pool).SaveForm(ctx, q.SaveFormParams{JobID: f.JobID, State: string(f.State), Fields: b, Hash: f.Hash, Seen: f.Seen, ReadAt: f.ReadAt, NextRead: next})
	if err == nil && n == 0 {
		return foresight.ErrNotFound
	}
	return err
}

// Unchecked implements foresight.Store.
func (s *Store) Unchecked(ctx context.Context, userID uuid.UUID, basis string, limit int) (out []foresight.Pending, err error) {
	err = s.user(ctx, userID, func(qs *q.Queries) error {
		list, err := qs.UncheckedForms(ctx, q.UncheckedFormsParams{UserID: userID, Basis: basis, MaxRows: rows(limit)})
		if err != nil {
			return err
		}
		for _, r := range list {
			p := foresight.Pending{Job: foresight.Job{ID: r.ID, Source: r.Source, ExternalID: r.ExternalID, Company: r.Company, Title: r.Title, Location: r.Location,
				URL: r.Url, ApplyURL: r.ApplyUrl, Description: r.Description, Score: int(r.Score)}, Form: foresight.Form{JobID: r.ID, State: foresight.Read, Hash: r.Hash}}
			if err := json.Unmarshal(r.Fields, &p.Form.Fields); err != nil {
				return err
			}
			out = append(out, p)
		}
		return nil
	})
	return out, err
}

// SaveChecks implements foresight.Store.
func (s *Store) SaveChecks(ctx context.Context, userID uuid.UUID, basis string, cs []foresight.Check, at time.Time) error {
	type row struct {
		JobID    int64                `json:"job_id"`
		FormHash string               `json:"form_hash"`
		Misfit   string               `json:"misfit"`
		Open     []foresight.Question `json:"open"`
	}
	list := make([]row, len(cs))
	for i, c := range cs {
		list[i] = row{JobID: c.JobID, FormHash: c.FormHash, Misfit: c.Fit.Misfit, Open: c.Fit.Open}
		if c.Fit.Open == nil {
			list[i].Open = []foresight.Question{}
		}
	}
	b, err := json.Marshal(list)
	if err != nil {
		return err
	}
	return s.user(ctx, userID, func(qs *q.Queries) error {
		return qs.SaveChecks(ctx, q.SaveChecksParams{UserID: userID, Basis: basis, Checks: b, At: at})
	})
}

// Standings implements foresight.Store.
func (s *Store) Standings(ctx context.Context, userID uuid.UUID, strong int) (map[foresight.Standing]foresight.Count, error) {
	out := map[foresight.Standing]foresight.Count{}
	err := s.user(ctx, userID, func(qs *q.Queries) error {
		list, err := qs.CountStandings(ctx, q.CountStandingsParams{UserID: userID, StrongScore: small(strong), Portals: applymode.Portals()})
		for _, r := range list {
			out[foresight.Standing(r.Standing)] = foresight.Count{Jobs: int(r.Jobs), Strong: int(r.Strong)}
		}
		return err
	})
	return out, err
}

// Candidates implements foresight.Store.
func (s *Store) Candidates(ctx context.Context, userID uuid.UUID, of []foresight.Standing, minScore, limit int) (out []foresight.Candidate, err error) {
	names := make([]string, len(of))
	for i, x := range of {
		names[i] = string(x)
	}
	err = s.user(ctx, userID, func(qs *q.Queries) error {
		list, err := qs.Candidates(ctx, q.CandidatesParams{UserID: userID, MinScore: small(minScore), Standings: names, Portals: applymode.Portals(), MaxRows: rows(limit)})
		for _, r := range list {
			out = append(out, foresight.Candidate{JobID: r.JobID, Title: r.Title, Company: r.Company, Location: r.Location, URL: r.Url, Score: int(r.Score),
				Standing: foresight.Standing(r.Standing), Misfit: r.Misfit, Questions: int(r.OpenCount), FirstSeen: r.FirstSeen})
		}
		return err
	})
	return out, err
}

// Asked implements foresight.Store.
func (s *Store) Asked(ctx context.Context, userID uuid.UUID) (out []foresight.Asked, err error) {
	err = s.user(ctx, userID, func(qs *q.Queries) error {
		list, err := qs.OpenQuestions(ctx, userID)
		if err != nil {
			return err
		}
		for _, r := range list {
			a := foresight.Asked{JobID: r.JobID, Company: r.Company, Score: int(r.Score)}
			if err := json.Unmarshal(r.Open, &a.Open); err != nil {
				return err
			}
			out = append(out, a)
		}
		return nil
	})
	return out, err
}

// Undecided implements foresight.Store.
func (s *Store) Undecided(ctx context.Context, userID uuid.UUID) (on bool, err error) {
	err = s.user(ctx, userID, func(qs *q.Queries) error {
		var err error
		on, err = qs.Undecided(ctx, q.UndecidedParams{UserID: userID, Portals: applymode.Portals()})
		return err
	})
	return on, err
}

// Lacking implements foresight.Store.
func (s *Store) Lacking(ctx context.Context, userID uuid.UUID) (out []foresight.SkillAsk, err error) {
	err = s.user(ctx, userID, func(qs *q.Queries) error {
		list, err := qs.LackingSkills(ctx, userID)
		for _, r := range list {
			out = append(out, foresight.SkillAsk{Name: r.Name, Jobs: int(r.Jobs)})
		}
		return err
	})
	return out, err
}

// Planned implements foresight.Store.
func (s *Store) Planned(ctx context.Context, userID uuid.UUID) (out []foresight.Planned, err error) {
	err = s.user(ctx, userID, func(qs *q.Queries) error {
		list, err := qs.PlannedApplications(ctx, userID)
		if err != nil {
			return err
		}
		for _, r := range list {
			p := foresight.Planned{AppID: r.ID, JobID: r.JobID, Title: r.Title, Company: r.Company, Location: r.Location, URL: r.Url, Score: int(r.Score),
				Start: r.StartAt, Standing: foresight.Unknown, Questions: int(r.OpenCount), FirstSeen: r.FirstSeen}
			switch {
			case r.Checked && r.OpenCount == 0:
				p.Standing = foresight.Ready
			case r.Checked:
				p.Standing = foresight.Waiting
			}
			if err := json.Unmarshal(r.Reasons, &p.Reasons); err != nil {
				return err
			}
			out = append(out, p)
		}
		return nil
	})
	return out, err
}

// ClaimQuestion implements foresight.Store.
func (s *Store) ClaimQuestion(ctx context.Context, userID uuid.UUID, since, at time.Time) (claimed bool, err error) {
	err = s.user(ctx, userID, func(qs *q.Queries) error {
		n, err := qs.ClaimQuestion(ctx, q.ClaimQuestionParams{UserID: userID, At: at, Since: since})
		claimed = n == 1
		return err
	})
	return claimed, err
}

// Dismissed implements foresight.Store.
func (s *Store) Dismissed(ctx context.Context, userID uuid.UUID) (sealed []byte, err error) {
	err = s.user(ctx, userID, func(qs *q.Queries) error {
		var err error
		if sealed, err = qs.Dismissed(ctx, userID); errors.Is(err, pgx.ErrNoRows) {
			return nil
		}
		return err
	})
	return sealed, err
}

// SaveDismissed implements foresight.Store.
func (s *Store) SaveDismissed(ctx context.Context, userID uuid.UUID, sealed []byte) error {
	return s.user(ctx, userID, func(qs *q.Queries) error {
		return qs.SaveDismissed(ctx, q.SaveDismissedParams{UserID: userID, Sealed: sealed})
	})
}
