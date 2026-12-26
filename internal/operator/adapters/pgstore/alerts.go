package pgstore

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/1xxn/getafjob/internal/operator"
)

// alert is one question to the database: how many, since when, and whether it is worse than usual. No row with a
// number above zero: nothing to tell. $1 is now.
type alert struct {
	code, href    string
	mild, serious int
	query         string
}

var alerts = []alert{
	// Somebody waits for a runner and none is there.
	{operator.AlertRunner, "/admin/operation#runners", operator.Soon, operator.Urgent, `SELECT (last_at < $1::timestamptz - interval '5 minutes')::int, last_at,
			EXISTS (SELECT 1 FROM applications a JOIN users u ON u.id = a.user_id WHERE a.state = 'queued' AND NOT a.queue_paused AND a.place_at IS NOT NULL AND u.disabled_at IS NULL AND coalesce(a.start_at, a.updated_at) < $1)
		FROM runners WHERE kind = 'server' ORDER BY last_at DESC LIMIT 1`},
	{operator.AlertQueue, "/admin/operation#work", operator.Soon, operator.Urgent, `SELECT count(*), min(scheduled_at), min(scheduled_at) < $1::timestamptz - interval '1 hour' FROM river_job
		WHERE state = 'available' AND scheduled_at < $1::timestamptz - interval '15 minutes'`},
	{operator.AlertGivenUp, "/admin/operation#failed", operator.Soon, operator.Soon, `SELECT count(*), min(finalized_at), false FROM river_job
		WHERE state = 'discarded' AND finalized_at > $1::timestamptz - interval '1 day'`},
	{operator.AlertNothingSent, "/admin/applications", operator.Urgent, operator.Urgent, `SELECT count(*), min(coalesce(a.start_at, a.updated_at)), true FROM applications a
			JOIN users u ON u.id = a.user_id JOIN autonomy_settings s ON s.user_id = a.user_id
		WHERE a.state = 'queued' AND NOT a.queue_paused AND a.place_at IS NOT NULL AND coalesce(a.start_at, a.updated_at) < $1::timestamptz - interval '2 hours' AND u.disabled_at IS NULL
		  AND (s.paused_at IS NULL OR s.paused_until < $1)
		  AND (SELECT count(*) FROM submit_attempts t WHERE t.user_id = a.user_id AND t.started_at >= $1::timestamptz - interval '1 day' AND t.outcome IS DISTINCT FROM 'void') < s.daily_limit
		  AND NOT EXISTS (SELECT 1 FROM submit_attempts WHERE outcome = 'submitted' AND started_at > $1::timestamptz - interval '3 hours')`},
	{operator.AlertPayment, "/admin/customers?state=help", operator.Note, operator.Soon, `SELECT count(*), min(synced_at), count(*) >= 5 FROM billing_subscriptions WHERE status = 'past_due' AND $1::timestamptz IS NOT NULL`},
	{operator.AlertWebhook, "/admin/money", operator.Urgent, operator.Urgent, `SELECT count(*), min(received_at), true FROM billing_events
		WHERE processed_at IS NULL AND received_at < $1::timestamptz - interval '30 minutes'`},
	// Those without an account wait for a person; after two days they are late.
	{operator.AlertDeclared, "/admin/money", operator.Soon, operator.Urgent, `SELECT count(*), min(received_at), min(received_at) < $1::timestamptz - interval '2 days' FROM billing_declarations
		WHERE mailed_at IS NULL AND received_at < $1::timestamptz - interval '10 minutes'`},
	{operator.AlertRefund, "/admin/money", operator.Soon, operator.Soon, `SELECT count(*), min(failed_at), false FROM billing_refunds WHERE failed_at > $1::timestamptz - interval '7 days'`},
	{operator.AlertSources, "/admin/jobs/sources?state=failing", operator.Note, operator.Soon, `SELECT count(*) FILTER (WHERE bad), NULL::timestamptz, count(*) FILTER (WHERE bad) * 5 > count(*) FROM (
		SELECT failures >= 3 AND coalesce(last_error, '') <> '' AS bad FROM boards WHERE enabled AND it_state = 'it' AND $1::timestamptz IS NOT NULL) b`},
	{operator.AlertCrawl, "/admin/jobs/crawler", operator.Soon, operator.Urgent, `SELECT (max(started_at) < $1::timestamptz - interval '1 day')::int, max(started_at), max(started_at) < $1::timestamptz - interval '3 days'
		FROM crawl_runs HAVING max(started_at) IS NOT NULL`},
	// Kinds of backups whose last success is too long ago, or that never worked.
	{operator.AlertBackup, "/admin/operation#backup", operator.Soon, operator.Urgent, `SELECT count(*), min(at), bool_or(at < $1::timestamptz - interval '3 days') FROM (
			SELECT late, (SELECT max(finished_at) FROM backups b WHERE b.kind = k.kind AND b.error = '') AS at
			FROM (VALUES ('base', interval '28 hours'), ('dump', interval '28 hours'), ('check', interval '52 hours'), ('wal', interval '1 hour')) k (kind, late)) x
		WHERE coalesce(at, '-infinity') < $1::timestamptz - late`},
	{operator.AlertHeld, "/admin/operation", operator.Soon, operator.Urgent, `SELECT count(*), min(since), min(since) < $1::timestamptz - interval '6 hours' FROM sending_holds`},
	{operator.AlertMail, "/admin/operation/mails?bad=1", operator.Soon, operator.Urgent, `SELECT CASE WHEN count(*) FILTER (WHERE result = 'failed') >= 3 THEN count(*) FILTER (WHERE result = 'failed') ELSE 0 END,
			min(at) FILTER (WHERE result = 'failed'), count(*) FILTER (WHERE result = 'failed') > count(*) FILTER (WHERE result = 'sent')
		FROM mail_log WHERE at > $1::timestamptz - interval '1 hour'`},
	{operator.AlertErrors, "/admin/operation/errors", operator.Note, operator.Soon, `SELECT count(*), min(first_at), (SELECT count(*) FROM error_hits WHERE at > $1::timestamptz - interval '1 hour') >= 20
		FROM errors WHERE done_at IS NULL AND last_at > $1::timestamptz - interval '1 day'`},
	{operator.AlertHelp, "/admin/customers?state=help", operator.Soon, operator.Soon, `SELECT count(*), min(since), false FROM customer_help WHERE reason <> 'payment' AND $1::timestamptz IS NOT NULL`},
	{operator.AlertAbuse, "/admin/customers", operator.Note, operator.Soon, `SELECT count(*), min(since), max(n) >= 10 FROM (
		SELECT count(DISTINCT email) AS n, min(created_at) AS since FROM signups WHERE created_at > $1::timestamptz - interval '1 day' GROUP BY client HAVING count(DISTINCT email) >= 5) x`},
	{operator.AlertMaintenance, "/admin/operation#maintenance", operator.Soon, operator.Urgent, `SELECT count(*), min(since), min(since) < $1::timestamptz - interval '6 hours' FROM maintenance WHERE since < $1::timestamptz - interval '2 hours'`},
}

// Alerts asks every question at once. When one cannot be answered it asks them one by one, so that the others are not
// hidden.
func (s *Store) Alerts(ctx context.Context, now time.Time) (out []operator.Alert, err error) {
	err = s.tx(ctx, func(tx pgx.Tx) error {
		b := &pgx.Batch{}
		for _, a := range alerts {
			b.Queue(a.query, now)
		}
		answers := tx.SendBatch(ctx, b)
		defer func() { _ = answers.Close() }()
		for _, a := range alerts {
			x, ok, err := a.read(answers.QueryRow())
			if err != nil {
				return err
			}
			if ok {
				out = append(out, x)
			}
		}
		return nil
	})
	if err == nil || ctx.Err() != nil {
		return out, err
	}
	out = nil
	var errs []error
	for _, a := range alerts {
		errs = append(errs, s.tx(ctx, func(tx pgx.Tx) error {
			x, ok, err := a.read(tx.QueryRow(ctx, a.query, now))
			if ok {
				out = append(out, x)
			}
			return err
		}))
	}
	return out, errors.Join(errs...)
}

// read turns the answer into an alert; false when there is nothing to tell.
func (a alert) read(row pgx.Row) (x operator.Alert, ok bool, err error) {
	var n int
	var since *time.Time
	var worse *bool
	if err := row.Scan(&n, &since, &worse); errors.Is(err, pgx.ErrNoRows) {
		return x, false, nil
	} else if err != nil {
		return x, false, fmt.Errorf("alert %s: %w", a.code, err)
	}
	x = operator.Alert{Code: a.code, Href: a.href, Severity: a.mild, Count: n}
	if worse != nil && *worse {
		x.Severity = a.serious
	}
	if since != nil {
		x.Since = *since
	}
	return x, n > 0, nil
}

// Tell marks an alert as sent for a day.
func (s *Store) Tell(ctx context.Context, a operator.Alert, day time.Time) (fresh bool, err error) {
	err = s.tx(ctx, func(tx pgx.Tx) error {
		n, err := tx.Exec(ctx, "INSERT INTO alert_notices (day, code, subject) VALUES ($1, $2, left($3, 200)) ON CONFLICT DO NOTHING", day, a.Code, a.Subject)
		fresh = n.RowsAffected() > 0
		return err
	})
	return fresh, err
}

// Untell takes the mark back.
func (s *Store) Untell(ctx context.Context, a operator.Alert, day time.Time) error {
	return s.tx(ctx, func(tx pgx.Tx) error {
		_, err := tx.Exec(ctx, "DELETE FROM alert_notices WHERE day = $1 AND code = $2 AND subject = left($3, 200)", day, a.Code, a.Subject)
		return err
	})
}

// Owners returns the owners who can sign in.
func (s *Store) Owners(ctx context.Context) (out []operator.Owner, err error) {
	err = s.tx(ctx, func(tx pgx.Tx) error {
		rows, err := tx.Query(ctx, "SELECT id, email::text, locale FROM users WHERE role = 'owner' AND disabled_at IS NULL ORDER BY created_at")
		if err != nil {
			return err
		}
		out, err = pgx.CollectRows(rows, func(r pgx.CollectableRow) (o operator.Owner, err error) {
			err = r.Scan(&o.ID, &o.Email, &o.Locale)
			return o, err
		})
		return err
	})
	return out, err
}
