// Package pgstore implements tracking.Store on PostgreSQL.
package pgstore

//go:generate go tool sqlc generate -f ../../../../sqlc.yaml

import (
	"context"
	"errors"
	"math"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/1xxn/getafjob/internal/platform/db"
	"github.com/1xxn/getafjob/internal/tracking"
	"github.com/1xxn/getafjob/internal/tracking/adapters/pgstore/q"
)

// Store is the PostgreSQL tracking store.
type Store struct {
	pool *pgxpool.Pool
}

var _ tracking.Store = (*Store)(nil)

// New returns a new tracking store.
func New(pool *pgxpool.Pool) *Store {
	return &Store{pool: pool}
}

func (s *Store) user(ctx context.Context, userID uuid.UUID, fn func(*q.Queries) error) error {
	return found(db.InUserTx(ctx, s.pool, userID, func(tx pgx.Tx) error { return fn(q.New(tx)) }))
}

func (s *Store) system(ctx context.Context, fn func(*q.Queries) error) error {
	return found(db.InSystemTx(ctx, s.pool, func(tx pgx.Tx) error { return fn(q.New(tx)) }))
}

func found(err error) error {
	if errors.Is(err, pgx.ErrNoRows) {
		return tracking.ErrNotFound
	}
	return err
}

// one turns a count of changed rows into ErrNotFound when there was none.
func one(n int64, err error) error {
	if err == nil && n == 0 {
		return tracking.ErrNotFound
	}
	return err
}

func uid(n int64) uint32 { return uint32(max(0, min(n, math.MaxUint32))) }

// GetMailbox returns the settings of the user's own mailbox.
func (s *Store) GetMailbox(ctx context.Context, userID uuid.UUID) (acc tracking.MailboxAccount, err error) {
	err = s.user(ctx, userID, func(qs *q.Queries) error {
		r, err := qs.GetMailbox(ctx, userID)
		if err != nil {
			return err
		}
		acc = tracking.MailboxAccount{UserID: r.UserID, Host: r.Host, Port: int(r.Port), TLS: r.Tls, Username: r.Username,
			EncryptedPassword: r.EncryptedPassword, Enabled: r.Enabled, LastUID: uid(r.LastUid), UIDValidity: uid(r.UidValidity),
			LastCheckedAt: r.LastCheckedAt, CreatedAt: r.CreatedAt}
		if r.LastError != nil {
			acc.LastError = *r.LastError
		}
		return nil
	})
	return acc, err
}

// SaveMailbox stores or updates the settings of the user's own mailbox.
func (s *Store) SaveMailbox(ctx context.Context, acc tracking.MailboxAccount) error {
	port := acc.Port
	if port < 1 || port > 65535 {
		port = 993
	}
	return s.user(ctx, acc.UserID, func(qs *q.Queries) error {
		return qs.SaveMailbox(ctx, q.SaveMailboxParams{UserID: acc.UserID, Host: acc.Host,
			Port: int32(port), //nolint:gosec // G115: bounded between 1 and 65535
			Tls:  acc.TLS, Username: acc.Username, EncryptedPassword: acc.EncryptedPassword, Enabled: acc.Enabled, CreatedAt: acc.CreatedAt})
	})
}

// UpdateMailboxCursor remembers how far a mailbox was read.
func (s *Store) UpdateMailboxCursor(ctx context.Context, userID uuid.UUID, lastUID, uidValidity uint32, at time.Time, lastErr string) error {
	var e *string
	if lastErr != "" {
		e = &lastErr
	}
	return s.user(ctx, userID, func(qs *q.Queries) error {
		return qs.UpdateMailboxCursor(ctx, q.UpdateMailboxCursorParams{UserID: userID, LastUid: int64(lastUID),
			UidValidity: int64(uidValidity), LastCheckedAt: &at, LastError: e})
	})
}

// EnabledMailboxes lists the users whose own mailbox is checked.
func (s *Store) EnabledMailboxes(ctx context.Context, waitingSince *time.Time) (out []uuid.UUID, err error) {
	err = s.system(ctx, func(qs *q.Queries) error {
		out, err = qs.EnabledMailboxes(ctx, waitingSince)
		return err
	})
	return out, err
}

// Address returns the user's address for employers.
func (s *Store) Address(ctx context.Context, userID uuid.UUID) (a tracking.Address, err error) {
	err = s.user(ctx, userID, func(qs *q.Queries) error {
		r, err := qs.Address(ctx, userID)
		a = tracking.Address{UserID: r.UserID, Local: r.LocalPart, InForms: r.InForms, AutoFollowUp: r.AutoFollowUp}
		return err
	})
	return a, err
}

// CreateAddress takes an address for good.
func (s *Store) CreateAddress(ctx context.Context, userID uuid.UUID, local string, at time.Time) (ok bool, err error) {
	taken := errors.New("taken")
	err = s.system(ctx, func(qs *q.Queries) error {
		n, err := qs.UseAddress(ctx, tracking.AddressHash(local))
		if err == nil && n == 1 {
			n, err = qs.CreateAddress(ctx, q.CreateAddressParams{UserID: userID, LocalPart: local, CreatedAt: at})
		}
		if err == nil && n == 0 {
			return taken // the hash goes with the transaction when the user has an address by now
		}
		return err
	})
	if errors.Is(err, taken) {
		return false, nil
	}
	return err == nil, err
}

// SetAddress stores the switches of the user's address.
func (s *Store) SetAddress(ctx context.Context, a tracking.Address) error {
	return s.user(ctx, a.UserID, func(qs *q.Queries) error {
		return one(qs.SetAddress(ctx, q.SetAddressParams{UserID: a.UserID, InForms: a.InForms, AutoFollowUp: a.AutoFollowUp}))
	})
}

// AddressOwner finds the user of an address.
func (s *Store) AddressOwner(ctx context.Context, local string) (u uuid.UUID, err error) {
	err = s.system(ctx, func(qs *q.Queries) error {
		u, err = qs.AddressOwner(ctx, local)
		return err
	})
	return u, err
}

// FollowUpUsers lists the users whose follow-ups go out by themselves.
func (s *Store) FollowUpUsers(ctx context.Context) (out []uuid.UUID, err error) {
	err = s.system(ctx, func(qs *q.Queries) error {
		out, err = qs.FollowUpUsers(ctx)
		return err
	})
	return out, err
}

// Applications lists what a mail can belong to, the last changed first.
func (s *Store) Applications(ctx context.Context, userID uuid.UUID) (out []tracking.Application, err error) {
	err = s.user(ctx, userID, func(qs *q.Queries) error {
		rows, err := qs.Applications(ctx, userID)
		for _, r := range rows {
			out = append(out, tracking.Application{ID: r.ID, State: r.State, Company: r.Company, Title: r.Title, URL: r.Url, CreatedAt: r.CreatedAt, UpdatedAt: r.UpdatedAt})
		}
		return err
	})
	return out, err
}

// SilentApplications lists applications without a word since before.
func (s *Store) SilentApplications(ctx context.Context, userID uuid.UUID, before time.Time) (out []uuid.UUID, err error) {
	err = s.user(ctx, userID, func(qs *q.Queries) error {
		out, err = qs.SilentApplications(ctx, q.SilentApplicationsParams{UserID: userID, Before: before})
		return err
	})
	return out, err
}

func full[T any](l []T) []T {
	if l == nil {
		return []T{} // the columns are never null
	}
	return l
}

// AddMessage stores a new mail.
func (s *Store) AddMessage(ctx context.Context, r tracking.Record) (added bool, err error) {
	err = s.user(ctx, r.UserID, func(qs *q.Queries) error {
		n, err := qs.AddMessage(ctx, q.AddMessageParams{ID: r.ID, UserID: r.UserID, ApplicationID: r.Application,
			Candidates: full(r.Candidates), Outgoing: r.Out, Via: r.Via, Folder: r.Folder, Kind: string(r.Kind), Unsure: r.Unsure,
			Slots: full(r.Slots), Deadline: r.Deadline, AgreedAt: r.Agreed, State: r.State, PreviousState: r.Before, Hash: r.Hash,
			Sealed: r.Sealed, HasFile: r.HasFile, IsRead: r.Read, CodeWaits: r.CodeWaits, Delivery: r.Delivery, At: r.At, CreatedAt: r.CreatedAt})
		added = n == 1
		return err
	})
	return added, err
}

// UpdateMessage stores a changed mail.
func (s *Store) UpdateMessage(ctx context.Context, r tracking.Record) error {
	return s.user(ctx, r.UserID, func(qs *q.Queries) error {
		return one(qs.UpdateMessage(ctx, q.UpdateMessageParams{ID: r.ID, UserID: r.UserID, ApplicationID: r.Application,
			Candidates: full(r.Candidates), Folder: r.Folder, Kind: string(r.Kind), Unsure: r.Unsure, Slots: full(r.Slots),
			Deadline: r.Deadline, AgreedAt: r.Agreed, State: r.State, PreviousState: r.Before, Hash: r.Hash, Sealed: r.Sealed,
			HasFile: r.HasFile, IsRead: r.Read, CodeWaits: r.CodeWaits, Delivery: r.Delivery, At: r.At, Outgoing: r.Out}))
	})
}

// DeleteMessage forgets a mail.
func (s *Store) DeleteMessage(ctx context.Context, userID, id uuid.UUID) error {
	return s.user(ctx, userID, func(qs *q.Queries) error {
		return qs.DeleteMessage(ctx, q.DeleteMessageParams{ID: id, UserID: userID})
	})
}

func record(r q.MailMessage) tracking.Record {
	return tracking.Record{ID: r.ID, UserID: r.UserID, Application: r.ApplicationID, Candidates: r.Candidates, Out: r.Outgoing,
		Via: r.Via, Folder: r.Folder, Kind: tracking.Category(r.Kind), Unsure: r.Unsure, Slots: r.Slots, Deadline: r.Deadline,
		Agreed: r.AgreedAt, State: r.State, Before: r.PreviousState, Hash: r.Hash, Sealed: r.Sealed, HasFile: r.HasFile,
		Read: r.IsRead, CodeWaits: r.CodeWaits, Delivery: r.Delivery, At: r.At, CreatedAt: r.CreatedAt}
}

func records(rows []q.MailMessage, err error) ([]tracking.Record, error) {
	out := make([]tracking.Record, 0, len(rows))
	for _, r := range rows {
		out = append(out, record(r))
	}
	return out, err
}

// Message returns one mail.
func (s *Store) Message(ctx context.Context, userID, id uuid.UUID) (r tracking.Record, err error) {
	err = s.user(ctx, userID, func(qs *q.Queries) error {
		row, err := qs.Message(ctx, q.MessageParams{ID: id, UserID: userID})
		r = record(row)
		return err
	})
	return r, err
}

// MessageOwner finds the user of a mail.
func (s *Store) MessageOwner(ctx context.Context, id uuid.UUID) (u uuid.UUID, err error) {
	err = s.system(ctx, func(qs *q.Queries) error {
		u, err = qs.MessageOwner(ctx, id)
		return err
	})
	return u, err
}

// Known reports that the user has another mail with this hash.
func (s *Store) Known(ctx context.Context, userID uuid.UUID, hash []byte, but uuid.UUID) (known bool, err error) {
	if hash == nil {
		return false, nil
	}
	err = s.user(ctx, userID, func(qs *q.Queries) error {
		known, err = qs.KnownHash(ctx, q.KnownHashParams{UserID: userID, Hash: hash, ID: but})
		return err
	})
	return known, err
}

// ByHash returns the newest mail of an application with one of the hashes.
func (s *Store) ByHash(ctx context.Context, userID uuid.UUID, hashes [][]byte) (r tracking.Record, err error) {
	err = s.user(ctx, userID, func(qs *q.Queries) error {
		row, err := qs.ByHash(ctx, q.ByHashParams{UserID: userID, Hashes: hashes})
		r = record(row)
		return err
	})
	return r, err
}

// Thread returns the mails of an application, the oldest first.
func (s *Store) Thread(ctx context.Context, userID, appID uuid.UUID) (out []tracking.Record, err error) {
	err = s.user(ctx, userID, func(qs *q.Queries) error {
		out, err = records(qs.Thread(ctx, q.ThreadParams{UserID: userID, ApplicationID: &appID}))
		return err
	})
	return out, err
}

// Messages returns the newest mails of the user.
func (s *Store) Messages(ctx context.Context, userID uuid.UUID, limit int) (out []tracking.Record, err error) {
	err = s.user(ctx, userID, func(qs *q.Queries) error {
		out, err = records(qs.Messages(ctx, q.MessagesParams{UserID: userID, Lim: int32(min(limit, 10_000))})) //nolint:gosec // G115: bounded
		return err
	})
	return out, err
}

// OpenMessages lists the mails that wait for a word of the user, the newest first.
func (s *Store) OpenMessages(ctx context.Context, userID uuid.UUID, limit int) (out []tracking.Record, err error) {
	err = s.user(ctx, userID, func(qs *q.Queries) error {
		out, err = records(qs.OpenMessages(ctx, q.OpenMessagesParams{UserID: userID, Lim: int32(min(limit, 10_000))})) //nolint:gosec // G115: bounded
		return err
	})
	return out, err
}

// CountOpen counts the mails that wait for a word of the user.
func (s *Store) CountOpen(ctx context.Context, userID uuid.UUID) (n int, err error) {
	err = s.user(ctx, userID, func(qs *q.Queries) error {
		c, err := qs.CountOpenMessages(ctx, userID)
		n = int(c)
		return err
	})
	return n, err
}

// WaitingCodes lists the mails with a code or link no form has taken yet.
func (s *Store) WaitingCodes(ctx context.Context) (out []tracking.Ref, err error) {
	err = s.system(ctx, func(qs *q.Queries) error {
		rows, err := qs.WaitingCodes(ctx)
		for _, r := range rows {
			out = append(out, tracking.Ref{UserID: r.UserID, ID: r.ID, At: r.At, Read: true})
		}
		return err
	})
	return out, err
}

// CountSent counts the mails the user has written since a time.
func (s *Store) CountSent(ctx context.Context, userID uuid.UUID, since time.Time) (n int, err error) {
	err = s.user(ctx, userID, func(qs *q.Queries) error {
		c, err := qs.CountSent(ctx, q.CountSentParams{UserID: userID, CreatedAt: since})
		n = int(c)
		return err
	})
	return n, err
}

// Undone lists mails stored before a time that are not read or not sent on yet.
func (s *Store) Undone(ctx context.Context, before time.Time) (out []tracking.Ref, err error) {
	err = s.system(ctx, func(qs *q.Queries) error {
		rows, err := qs.Undone(ctx, before)
		for _, r := range rows {
			out = append(out, tracking.Ref{UserID: r.UserID, ID: r.ID, Read: r.IsRead})
		}
		return err
	})
	return out, err
}

// OldFiles lists mails whose original has been kept since before a time.
func (s *Store) OldFiles(ctx context.Context, before time.Time) (out []tracking.Ref, err error) {
	err = s.system(ctx, func(qs *q.Queries) error {
		rows, err := qs.OldFiles(ctx, before)
		for _, r := range rows {
			out = append(out, tracking.Ref{UserID: r.UserID, ID: r.ID, Read: true})
		}
		return err
	})
	return out, err
}

// UserFiles lists the mails of a user whose original is kept.
func (s *Store) UserFiles(ctx context.Context, userID uuid.UUID) (out []uuid.UUID, err error) {
	err = s.user(ctx, userID, func(qs *q.Queries) error {
		out, err = qs.UserFiles(ctx, userID)
		return err
	})
	return out, err
}
