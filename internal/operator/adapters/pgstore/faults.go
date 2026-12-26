package pgstore

import (
	"context"
	"strconv"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/1xxn/getafjob/internal/operator"
)

// AddFault counts an error under its place and cause; one marked as solved opens again.
func (s *Store) AddFault(ctx context.Context, f operator.Fault, number string, userID *uuid.UUID) error {
	return s.tx(ctx, func(tx pgx.Tx) error {
		var id int64
		if err := tx.QueryRow(ctx, `INSERT INTO errors (kind, place, cause, first_at, last_at, version) VALUES ($1, left($2, 200), $3, $4, $5, left($6, 100))
			ON CONFLICT (kind, place, md5(cause)) DO UPDATE SET count = errors.count + 1, last_at = excluded.last_at, version = excluded.version, done_at = NULL
			RETURNING id`, f.Kind, f.Place, f.Cause, f.First, f.Last, f.Version).Scan(&id); err != nil || number == "" {
			return err
		}
		_, err := tx.Exec(ctx, `INSERT INTO error_hits (number, error_id, user_id, at)
			SELECT $1, $2, (SELECT id FROM users WHERE id = $3), $4 ON CONFLICT (number) DO NOTHING`, number, id, userID, f.Last)
		return err
	})
}

// shownNumbers is how many request numbers an error shows.
const shownNumbers = 5

// Faults returns errors after a position, latest first.
func (s *Store) Faults(ctx context.Context, f operator.FaultFilter, after *operator.Position, limit int) (out []operator.Fault, err error) {
	w := where{}
	if f.Kind != "" {
		w.add("e.kind = ?", f.Kind)
	}
	if f.Open {
		w.add("e.done_at IS NULL")
	}
	if t := strings.TrimSpace(f.Query); t != "" {
		w.add("(e.place ILIKE ? OR e.cause ILIKE ? OR e.id IN (SELECT error_id FROM error_hits WHERE number = upper(?)))", like(t), like(t), t)
	}
	if after != nil {
		at, _ := time.Parse(time.RFC3339Nano, after.Value)
		id, _ := strconv.ParseInt(after.Key, 10, 64)
		w.add("(e.last_at, e.id) < (?, ?)", at, id)
	}
	err = s.tx(ctx, func(tx pgx.Tx) error {
		rows, err := tx.Query(ctx, `SELECT e.id, e.kind, e.place, e.cause, e.count, e.first_at, e.last_at, e.version, e.done_at,
				(SELECT count(DISTINCT user_id) FROM error_hits h WHERE h.error_id = e.id),
				ARRAY(SELECT number FROM error_hits h WHERE h.error_id = e.id ORDER BY at DESC`+w.limit(shownNumbers)+`)
			FROM errors e`+w.sql()+" ORDER BY e.last_at DESC, e.id DESC"+w.limit(limit), w.args...)
		if err != nil {
			return err
		}
		out, err = pgx.CollectRows(rows, func(r pgx.CollectableRow) (x operator.Fault, err error) {
			err = r.Scan(&x.ID, &x.Kind, &x.Place, &x.Cause, &x.Count, &x.First, &x.Last, &x.Version, &x.Done, &x.People, &x.Numbers)
			return x, err
		})
		return err
	})
	return out, err
}

// SolveFault marks an error as solved.
func (s *Store) SolveFault(ctx context.Context, id int64, at time.Time, e operator.Entry) error {
	return s.tx(ctx, func(tx pgx.Tx) error {
		n, err := tx.Exec(ctx, "UPDATE errors SET done_at = $2 WHERE id = $1 AND done_at IS NULL", id, at)
		if err != nil {
			return err
		}
		if n.RowsAffected() == 0 {
			return operator.ErrNotFound
		}
		return addEntry(ctx, tx, e)
	})
}

// AddMail stores that a mail went out; the address only finds the account.
func (s *Store) AddMail(ctx context.Context, m operator.MailEntry, messageHash []byte) error {
	return s.tx(ctx, func(tx pgx.Tx) error {
		_, err := tx.Exec(ctx, `INSERT INTO mail_log (user_id, kind, at, result, detail, message_hash)
			VALUES ((SELECT id FROM users WHERE email = $1::citext), $2, $3, $4, $5, $6)`, m.Address, m.Kind, m.At, m.Result, m.Detail, messageHash)
		return err
	})
}

// Bounced marks a mail that came back.
func (s *Store) Bounced(ctx context.Context, messageHash []byte, detail string) (ok bool, err error) {
	err = s.tx(ctx, func(tx pgx.Tx) error {
		n, err := tx.Exec(ctx, "UPDATE mail_log SET result = 'bounced', detail = left($2, 100) WHERE message_hash = $1", messageHash, detail)
		ok = n.RowsAffected() > 0
		return err
	})
	return ok, err
}

// Mails returns the mails below an ID, newest first.
func (s *Store) Mails(ctx context.Context, f operator.MailFilter, before int64, limit int) (out []operator.MailEntry, err error) {
	w := where{}
	w.add("m.id < ?", before)
	if f.UserID != nil {
		w.add("m.user_id = ?", *f.UserID)
	}
	if f.Kind != "" {
		w.add("m.kind = ?", f.Kind)
	}
	if f.Bad {
		w.add("m.result <> 'sent'")
	}
	err = s.tx(ctx, func(tx pgx.Tx) error {
		rows, err := tx.Query(ctx, `SELECT m.id, m.user_id, coalesce(u.email::text, ''), m.kind, m.at, m.result, m.detail
			FROM mail_log m LEFT JOIN users u ON u.id = m.user_id`+w.sql()+" ORDER BY m.id DESC"+w.limit(limit), w.args...)
		if err != nil {
			return err
		}
		out, err = pgx.CollectRows(rows, func(r pgx.CollectableRow) (x operator.MailEntry, err error) {
			err = r.Scan(&x.ID, &x.UserID, &x.Address, &x.Kind, &x.At, &x.Result, &x.Detail)
			return x, err
		})
		return err
	})
	return out, err
}

// SignOfLife writes down that a runner is there. What it does not say this time stays.
func (s *Store) SignOfLife(ctx context.Context, r operator.RunnerSign, at time.Time) error {
	return s.tx(ctx, func(tx pgx.Tx) error {
		_, err := tx.Exec(ctx, `INSERT INTO runners (id, kind, version, places, first_at, last_at) VALUES ($1, $2, left($3, 100), $4, $5, $5)
			ON CONFLICT (id) DO UPDATE SET kind = excluded.kind, version = coalesce(nullif(excluded.version, ''), runners.version),
				places = CASE WHEN excluded.places > 0 THEN excluded.places ELSE runners.places END,
				last_at = greatest(runners.last_at, excluded.last_at)`,
			r.ID, r.Kind, r.Version, r.Places, at)
		return err
	})
}

// Runners returns the runners seen since a time with what they did in the last day.
func (s *Store) Runners(ctx context.Context, since, now time.Time) (out []operator.Runner, err error) {
	err = s.tx(ctx, func(tx pgx.Tx) error {
		rows, err := tx.Query(ctx, `SELECT x.id, x.kind, x.version, x.places, coalesce(r.working, 0), coalesce(r.waiting, 0), x.first_at, x.last_at, coalesce(r.sent, 0), coalesce(r.stopped, 0)
			FROM runners x LEFT JOIN (SELECT runner_id, count(*) FILTER (WHERE outcome = 'submitted') AS sent, count(*) FILTER (WHERE outcome IN ('parked', 'expired')) AS stopped,
					count(*) FILTER (WHERE finished_at IS NULL AND expires_at > $2) AS working,
					count(*) FILTER (WHERE finished_at IS NULL AND expires_at > $2 AND EXISTS (SELECT 1 FROM applications a WHERE a.id = application_id AND a.state = 'needs_input')) AS waiting
				FROM runs WHERE leased_at >= $2::timestamptz - interval '1 day' GROUP BY 1) r ON r.runner_id = x.id
			WHERE x.last_at >= $1 ORDER BY x.last_at DESC LIMIT 200`, since, now)
		if err != nil {
			return err
		}
		out, err = pgx.CollectRows(rows, func(r pgx.CollectableRow) (x operator.Runner, err error) {
			err = r.Scan(&x.ID, &x.Kind, &x.Version, &x.Places, &x.Working, &x.Waiting, &x.First, &x.Last, &x.Sent24h, &x.Stopped24h)
			return x, err
		})
		return err
	})
	return out, err
}

// Purge removes what has served its time.
func (s *Store) Purge(ctx context.Context, before time.Time) error {
	return s.tx(ctx, func(tx pgx.Tx) error {
		for _, q := range []string{
			"DELETE FROM error_hits WHERE at < $1",
			"DELETE FROM errors WHERE last_at < $1::timestamptz - interval '60 days'",
			"DELETE FROM mail_log WHERE at < $1",
			"DELETE FROM runners WHERE last_at < $1",
			"DELETE FROM deleted_addresses WHERE deleted_at < $1",
			"DELETE FROM alert_notices WHERE day < $1::timestamptz::date",
		} {
			if _, err := tx.Exec(ctx, q, before); err != nil {
				return err
			}
		}
		return nil
	})
}
