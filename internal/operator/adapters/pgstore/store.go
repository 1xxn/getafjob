// Package pgstore keeps what the operator package needs in PostgreSQL. The queries are written by hand rather than with
// sqlc: most are lists with optional filters or sums over tables of several modules, read only and in one place.
package pgstore

import (
	"context"
	"errors"
	"strconv"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/1xxn/getafjob/internal/operator"
	"github.com/1xxn/getafjob/internal/platform/db"
)

// Store implements operator.Store.
type Store struct{ pool *pgxpool.Pool }

// New returns a store on the database of pool.
func New(pool *pgxpool.Pool) *Store { return &Store{pool: pool} }

func (s *Store) tx(ctx context.Context, fn func(pgx.Tx) error) error {
	return db.InSystemTx(ctx, s.pool, fn)
}

// settingsLock serializes changes of the settings.
const settingsLock = 870_001

// Settings returns what differs from the environment.
func (s *Store) Settings(ctx context.Context) (out []operator.Stored, err error) {
	err = s.tx(ctx, func(tx pgx.Tx) error {
		out, err = settings(ctx, tx)
		return err
	})
	return out, err
}

func settings(ctx context.Context, tx pgx.Tx) ([]operator.Stored, error) {
	rows, err := tx.Query(ctx, "SELECT key, value, changed_at, changed_by, by_name FROM settings ORDER BY key")
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, func(r pgx.CollectableRow) (x operator.Stored, err error) {
		err = r.Scan(&x.Key, &x.Value, &x.At, &x.By, &x.ByName)
		return x, err
	})
}

// ChangeSettings saves a change with its entry in the log.
func (s *Store) ChangeSettings(ctx context.Context, by *uuid.UUID, at time.Time, change func([]operator.Stored) ([]operator.Stored, operator.Entry, error)) error {
	return s.tx(ctx, func(tx pgx.Tx) error {
		if _, err := tx.Exec(ctx, "SELECT pg_advisory_xact_lock($1)", settingsLock); err != nil {
			return err
		}
		have, err := settings(ctx, tx)
		if err != nil {
			return err
		}
		rows, e, err := change(have)
		if err != nil || len(rows) == 0 {
			return err
		}
		for _, r := range rows {
			if r.Value == nil {
				_, err = tx.Exec(ctx, "DELETE FROM settings WHERE key = $1", r.Key)
			} else {
				_, err = tx.Exec(ctx, `INSERT INTO settings (key, value, changed_at, changed_by, by_name)
					VALUES ($1, $2, $3, $4, coalesce((SELECT coalesce(nullif(display_name, ''), email::text) FROM users WHERE id = $4), ''))
					ON CONFLICT (key) DO UPDATE SET value = excluded.value, changed_at = excluded.changed_at,
						changed_by = excluded.changed_by, by_name = excluded.by_name`, r.Key, []byte(r.Value), at, by)
			}
			if err != nil {
				return err
			}
		}
		return addEntry(ctx, tx, e)
	})
}

// AddEntry adds to the log.
func (s *Store) AddEntry(ctx context.Context, e operator.Entry) error {
	return s.tx(ctx, func(tx pgx.Tx) error { return addEntry(ctx, tx, e) })
}

// addEntry reads the name of who acted from their account unless the entry has one.
func addEntry(ctx context.Context, tx pgx.Tx, e operator.Entry) error {
	_, err := tx.Exec(ctx, `INSERT INTO operator_log (at, source, actor, actor_name, actor_email, code, subject, details)
		SELECT $1, $2, $3::uuid, coalesce(nullif($4, ''), u.display_name, ''), coalesce(nullif($5, ''), u.email::text, ''), $6, $7, $8
		FROM (SELECT 1) one LEFT JOIN users u ON u.id = $3::uuid`,
		e.At, e.Source, e.Actor, e.ActorName, e.ActorEmail, e.Code, e.Subject, e.Details)
	return err
}

// Entries returns the entries below an ID, newest first.
func (s *Store) Entries(ctx context.Context, f operator.EntryFilter, before int64, limit int) (out []operator.Entry, err error) {
	w := where{}
	w.add("l.id < ?", before)
	if f.Code != "" {
		w.add("l.code = ?", f.Code)
	}
	if f.Actor != nil {
		w.add("l.actor = ?", *f.Actor)
	}
	if f.Subject != nil {
		w.add("l.subject = ?", *f.Subject)
	}
	if !f.From.IsZero() {
		w.add("l.at >= ?", f.From)
	}
	if !f.To.IsZero() {
		w.add("l.at < ?", f.To)
	}
	if t := strings.TrimSpace(f.Query); t != "" {
		if id, err := uuid.Parse(t); err == nil {
			w.add("(l.subject = ? OR l.actor = ?)", id, id)
		} else {
			p := like(t)
			w.add("(l.actor_name ILIKE ? OR l.actor_email ILIKE ? OR l.code ILIKE ? OR u.email::text ILIKE ?)", p, p, p, p)
		}
	}
	err = s.tx(ctx, func(tx pgx.Tx) error {
		rows, err := tx.Query(ctx, `SELECT l.id, l.at, l.source, l.actor, l.actor_name, l.actor_email, l.code, l.subject, coalesce(u.email::text, ''), l.details
			FROM operator_log l LEFT JOIN users u ON u.id = l.subject`+w.sql()+" ORDER BY l.id DESC"+w.limit(limit), w.args...)
		if err != nil {
			return err
		}
		out, err = pgx.CollectRows(rows, func(r pgx.CollectableRow) (e operator.Entry, err error) {
			err = r.Scan(&e.ID, &e.At, &e.Source, &e.Actor, &e.ActorName, &e.ActorEmail, &e.Code, &e.Subject, &e.SubjectName, &e.Details)
			return e, err
		})
		return err
	})
	return out, err
}

// where collects conditions; each ? becomes the next argument.
type where struct {
	parts []string
	args  []any
}

func (w *where) add(cond string, args ...any) { w.parts = append(w.parts, w.bind(cond, args...)) }

func (w *where) bind(text string, args ...any) string {
	var b strings.Builder
	for _, a := range args {
		before, after, _ := strings.Cut(text, "?")
		w.args = append(w.args, a)
		b.WriteString(before)
		b.WriteString("$" + strconv.Itoa(len(w.args)))
		text = after
	}
	return b.String() + text
}

func (w *where) sql() string {
	if len(w.parts) == 0 {
		return ""
	}
	return " WHERE " + strings.Join(w.parts, " AND ")
}

func (w *where) limit(n int) string { return w.bind(" LIMIT ?", n) }

// like matches a text anywhere, taken literally.
func like(t string) string {
	return "%" + strings.NewReplacer(`\`, `\\`, "%", `\%`, "_", `\_`).Replace(t) + "%"
}

// found turns no rows into ErrNotFound.
func found(err error) error {
	if errors.Is(err, pgx.ErrNoRows) {
		return operator.ErrNotFound
	}
	return err
}
