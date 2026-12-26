package pgstore

import (
	"context"
	"encoding/json"
	"errors"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/1xxn/getafjob/internal/application"
	"github.com/1xxn/getafjob/internal/application/adapters/pgstore/q"
	"github.com/1xxn/getafjob/internal/platform/db"
)

var _ application.DeviceStore = (*Store)(nil)

// SaveDeviceCode replaces the user's open code.
func (s *Store) SaveDeviceCode(ctx context.Context, userID uuid.UUID, hash []byte, until time.Time) error {
	return s.user(ctx, userID, func(qs *q.Queries) error {
		return qs.SaveDeviceCode(ctx, q.SaveDeviceCodeParams{UserID: userID, CodeHash: hash, ExpiresAt: until})
	})
}

// PairDevice redeems a code and adds the device in one step (system role: the caller is not signed in).
func (s *Store) PairDevice(ctx context.Context, code []byte, d application.Device, token []byte, most int) (application.Device, error) {
	err := db.InSystemTx(ctx, s.pool, func(tx pgx.Tx) error {
		qs := q.New(tx)
		u, err := qs.TakeDeviceCode(ctx, q.TakeDeviceCodeParams{CodeHash: code, Now: d.Created})
		if errors.Is(err, pgx.ErrNoRows) {
			return application.ErrDeviceCode
		}
		if err != nil {
			return err
		}
		d.UserID = u
		d.ID, err = qs.AddDevice(ctx, q.AddDeviceParams{UserID: u, Name: d.Name, System: d.System, Version: d.Version, Kind: string(d.Kind),
			TokenHash: token, Now: d.Created, Most: int64(most)})
		if errors.Is(err, pgx.ErrNoRows) {
			return application.ErrDeviceLimit
		}
		return err
	})
	return d, err
}

// DeviceByToken finds the device of a token (system role: the caller is a program, not a user).
func (s *Store) DeviceByToken(ctx context.Context, token []byte) (d application.Device, err error) {
	err = db.InSystemTx(ctx, s.pool, func(tx pgx.Tx) error {
		r, err := q.New(tx).DeviceByToken(ctx, token)
		if errors.Is(err, pgx.ErrNoRows) {
			return application.ErrNoDevice
		}
		d = application.Device{ID: r.ID, UserID: r.UserID, Name: r.Name, System: r.System, Version: r.Version,
			Created: r.CreatedAt, SeenAt: r.SeenAt, Paused: r.Paused, Kind: application.DeviceKind(r.Kind)}
		return err
	})
	return d, err
}

// SeeDevice saves when a device was there last, its version and whether it is paused.
func (s *Store) SeeDevice(ctx context.Context, d application.Device) error {
	return s.user(ctx, d.UserID, func(qs *q.Queries) error {
		return qs.SeeDevice(ctx, q.SeeDeviceParams{ID: d.ID, UserID: d.UserID, SeenAt: d.SeenAt, Paused: d.Paused, Version: d.Version})
	})
}

// Devices lists the user's devices, the first connected first.
func (s *Store) Devices(ctx context.Context, userID uuid.UUID) ([]application.Device, error) {
	var out []application.Device
	err := s.user(ctx, userID, func(qs *q.Queries) error {
		rows, err := qs.Devices(ctx, userID)
		for _, r := range rows {
			out = append(out, application.Device{ID: r.ID, UserID: r.UserID, Name: r.Name, System: r.System, Version: r.Version,
				Created: r.CreatedAt, SeenAt: r.SeenAt, Paused: r.Paused, Kind: application.DeviceKind(r.Kind)})
		}
		return err
	})
	return out, err
}

// RemoveDevice deletes a device; false when the user has none with the ID.
func (s *Store) RemoveDevice(ctx context.Context, userID, id uuid.UUID) (bool, error) {
	var n int64
	err := s.user(ctx, userID, func(qs *q.Queries) (err error) {
		n, err = qs.RemoveDevice(ctx, q.RemoveDeviceParams{ID: id, UserID: userID})
		return err
	})
	return n > 0, err
}

// LastOfDevice returns what the device worked on last, nil for nothing.
func (s *Store) LastOfDevice(ctx context.Context, d application.Device) (*application.DeviceWork, error) {
	var out *application.DeviceWork
	err := s.user(ctx, d.UserID, func(qs *q.Queries) error {
		r, err := qs.LastOfDevice(ctx, q.LastOfDeviceParams{DeviceID: &d.ID, UserID: d.UserID})
		if errors.Is(err, pgx.ErrNoRows) {
			return nil
		}
		out = &application.DeviceWork{Title: r.Title, Company: r.Company, State: application.State(r.State), At: r.LeasedAt,
			Running: r.FinishedAt == nil}
		if r.FinishedAt != nil {
			out.At = *r.FinishedAt
		}
		return err
	})
	if err != nil {
		return nil, err
	}
	return out, nil
}

// WithoutDevice lists the queued applications nothing can send (system role).
func (s *Store) WithoutDevice(ctx context.Context, systems map[string]application.System, now, away time.Time) ([]application.Ref, error) {
	strict, err := json.Marshal(systems)
	if err != nil {
		return nil, err
	}
	var out []application.Ref
	err = db.InSystemTx(ctx, s.pool, func(tx pgx.Tx) error {
		rows, err := q.New(tx).WithoutDevice(ctx, q.WithoutDeviceParams{Now: now, Strict: strict, Away: away})
		for _, r := range rows {
			out = append(out, application.Ref{ID: r.ID, UserID: r.UserID})
		}
		return err
	})
	return out, err
}

// DeviceOffered reports whether the user has seen the offer of the program.
func (s *Store) DeviceOffered(ctx context.Context, userID uuid.UUID) (seen bool, err error) {
	err = s.user(ctx, userID, func(qs *q.Queries) (err error) {
		seen, err = qs.DeviceOffered(ctx, userID)
		return err
	})
	return seen, err
}

// SaveDeviceOffered keeps that the user has seen the offer.
func (s *Store) SaveDeviceOffered(ctx context.Context, userID uuid.UUID, at time.Time) error {
	return s.user(ctx, userID, func(qs *q.Queries) error {
		return qs.SaveDeviceOffered(ctx, q.SaveDeviceOfferedParams{UserID: userID, At: at})
	})
}

// SentFromServer returns the system of the user's last application from the server to one of systems, "" for none.
func (s *Store) SentFromServer(ctx context.Context, userID uuid.UUID, systems []string, since time.Time) (system string, err error) {
	err = s.user(ctx, userID, func(qs *q.Queries) (err error) {
		system, err = qs.SentFromServer(ctx, q.SentFromServerParams{UserID: userID, LeasedAt: since, Systems: systems})
		if errors.Is(err, pgx.ErrNoRows) {
			return nil
		}
		return err
	})
	return system, err
}
