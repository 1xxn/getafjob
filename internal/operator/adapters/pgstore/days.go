package pgstore

import (
	"context"
	"errors"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/1xxn/getafjob/internal/operator"
)

// counted are the figures of a span; $1 and $2 are its begin and end.
var counted = map[string]string{
	operator.FigureSignUps:   `SELECT count(*) FROM users WHERE created_at >= $1 AND created_at < $2`,
	operator.FigureDeleted:   `SELECT count(*) FROM deleted_addresses WHERE deleted_at >= $1 AND deleted_at < $2`,
	operator.FigureActivated: `SELECT count(*) FROM autonomy_settings WHERE mandate_at >= $1 AND mandate_at < $2`,
	operator.FigureSent:      `SELECT count(*) FROM submit_attempts WHERE outcome = 'submitted' AND started_at >= $1 AND started_at < $2`,
	operator.FigureFirstSent: `SELECT count(DISTINCT t.user_id) FROM submit_attempts t WHERE t.outcome = 'submitted' AND t.started_at >= $1 AND t.started_at < $2
		AND NOT EXISTS (SELECT 1 FROM submit_attempts o WHERE o.user_id = t.user_id AND o.outcome = 'submitted' AND o.started_at < $1)`,
	operator.FigureConfirmed: reached("confirmed"),
	operator.FigureInvited:   reached("interview"),
	operator.FigureDeclined:  reached("rejected"),
	operator.FigureAlone: `SELECT count(*) FROM submit_attempts t JOIN applications a ON a.id = t.application_id
		WHERE t.outcome = 'submitted' AND t.started_at >= $1 AND t.started_at < $2 AND a.approval_asked_at IS NULL
		  AND NOT EXISTS (SELECT 1 FROM application_events e WHERE e.application_id = a.id AND e.to_state = 'needs_input')`,
	operator.FigureFast: `SELECT count(*) FROM ` + chosen + ` AND t.started_at < coalesce(j.posted_at, j.first_seen) + interval '1 day'`,
	operator.FigureOrdered: `SELECT count(*) FROM billing_orders o WHERE o.completed_at >= $1 AND o.completed_at < $2
		AND NOT EXISTS (SELECT 1 FROM billing_orders p WHERE p.subscription_id = o.subscription_id AND p.completed_at < o.completed_at)`,
	operator.FigureCanceled: `SELECT (SELECT count(*) FROM billing_declarations WHERE kind = 'cancel' AND user_id IS NOT NULL AND received_at >= $1 AND received_at < $2)
		+ (SELECT count(*) FROM billing_subscriptions b WHERE b.status = 'ended' AND b.ends_at IS NULL AND b.synced_at >= $1 AND b.synced_at < $2
			AND NOT EXISTS (SELECT 1 FROM billing_declarations d WHERE d.user_id = b.user_id AND d.received_at >= b.started_at))`,
	operator.FigureWithdrawn: `SELECT count(*) FROM billing_declarations WHERE kind = 'withdraw' AND user_id IS NOT NULL AND received_at >= $1 AND received_at < $2`,
	operator.FigureRefunded:  `SELECT coalesce(sum(cents), 0) FROM billing_refunds WHERE failed_at IS NULL AND created_at >= $1 AND created_at < $2`,
	// Accounts and contracts as they were at the end of the span, as far as they are still there.
	operator.FigureAccounts: `SELECT count(*) FROM users WHERE created_at < $2 AND $1::timestamptz IS NOT NULL`,
	operator.FigurePaying:   `SELECT count(*) FROM billing_subscriptions WHERE ` + ran,
	operator.FigureRevenue:  `SELECT coalesce(sum(month_cents), 0) FROM billing_subscriptions WHERE ` + ran,
}

const (
	// ran is a contract that ran when the span ended.
	ran = `started_at < $2 AND $1::timestamptz IS NOT NULL AND (status <> 'ended' OR coalesce(ends_at, synced_at) >= $2)`
	// chosen are the applications of the span the agent picked itself, with their job.
	chosen = `submit_attempts t JOIN applications a ON a.id = t.application_id JOIN jobs j ON j.id = a.job_id
		WHERE t.outcome = 'submitted' AND t.started_at >= $1 AND t.started_at < $2 AND a.wanted_at IS NULL`
)

func reached(state string) string {
	return `SELECT count(DISTINCT application_id) FROM application_events WHERE at >= $1 AND at < $2 AND from_state <> to_state AND to_state = '` + state + `'`
}

// medians are in minutes; without a case there is no figure.
var medians = map[string]string{
	operator.FigureToSent: `SELECT percentile_cont(0.5) WITHIN GROUP (ORDER BY extract(epoch FROM t.started_at - coalesce(j.posted_at, j.first_seen)) / 60) FROM ` + chosen,
	operator.FigureToFirst: `SELECT percentile_cont(0.5) WITHIN GROUP (ORDER BY extract(epoch FROM x.first - u.created_at) / 60) FROM (
		SELECT user_id, min(started_at) AS first FROM submit_attempts WHERE outcome = 'submitted' AND user_id IN (
			SELECT user_id FROM submit_attempts WHERE outcome = 'submitted' AND started_at >= $1 AND started_at < $2) GROUP BY 1) x
		JOIN users u ON u.id = x.user_id WHERE x.first >= $1 AND x.first < $2`,
}

// bySystem are the figures per application system: the runs of the span, and what became of their applications in it.
const bySystem = `WITH ran AS (SELECT DISTINCT ON (application_id) application_id, id, coalesce(nullif(adapter, ''), 'other') AS system
		FROM runs WHERE leased_at >= $1 AND leased_at < $2 ORDER BY application_id, leased_at DESC),
	last AS (SELECT DISTINCT ON (e.application_id, e.to_state) e.application_id, e.to_state, e.event
		FROM application_events e WHERE e.at >= $1 AND e.at < $2 AND e.to_state IN ('submitting', 'submitted', 'confirmed', 'submit_unknown'))
	SELECT 'system_reached', system, count(*) FROM ran WHERE EXISTS (SELECT 1 FROM run_checkpoints c WHERE c.run_id = ran.id) GROUP BY 2
	UNION ALL SELECT 'system_filled', system, count(*) FROM ran JOIN applications a ON a.id = ran.application_id
		WHERE a.approval_asked_at >= $1 OR EXISTS (SELECT 1 FROM last WHERE last.application_id = ran.application_id AND to_state IN ('submitting', 'submitted')) GROUP BY 2
	UNION ALL SELECT CASE to_state WHEN 'submitted' THEN 'system_sent' WHEN 'confirmed' THEN 'system_confirmed' ELSE 'system_unclear' END,
		coalesce(nullif(r.adapter, ''), 'other'), count(*)
		FROM last JOIN LATERAL (SELECT adapter FROM runs WHERE application_id = last.application_id ORDER BY leased_at DESC LIMIT 1) r ON true
		WHERE to_state <> 'submitting' GROUP BY 1, 2`

// stops are the applications that stopped in the span and were not taken up again in it.
const stops = `SELECT coalesce(nullif(r.adapter, ''), 'other'), coalesce(e.detail ->> 'reason', e.detail ->> 'guard', ''), count(*)
	FROM (SELECT DISTINCT ON (application_id) application_id, to_state, detail FROM application_events
		WHERE at >= $1 AND at < $2 ORDER BY application_id, id DESC) e
	JOIN LATERAL (SELECT adapter FROM runs WHERE application_id = e.application_id ORDER BY leased_at DESC LIMIT 1) r ON true
	WHERE e.to_state IN ('parked', 'failed') GROUP BY 1, 2`

// Measure counts the figures of a span.
func (s *Store) Measure(ctx context.Context, from, to, now time.Time) (list []operator.Figure, out []operator.Stopped, err error) {
	err = s.tx(ctx, func(tx pgx.Tx) error {
		for metric, query := range counted {
			f := operator.Figure{Metric: metric}
			if err := tx.QueryRow(ctx, query, from, to).Scan(&f.Value); err != nil {
				return errors.Join(errors.New("figure "+metric), err)
			}
			list = append(list, f)
		}
		for metric, query := range medians {
			var v *float64
			if err := tx.QueryRow(ctx, query, from, to).Scan(&v); err != nil {
				return errors.Join(errors.New("figure "+metric), err)
			}
			if v != nil {
				list = append(list, operator.Figure{Metric: metric, Value: max(int(*v), 0)})
			}
		}
		// Which agents ran is only known now.
		if !now.Before(from) && now.Before(to) {
			f := operator.Figure{Metric: operator.FigureAgents}
			if err := tx.QueryRow(ctx, `SELECT count(*) FROM autonomy_settings s JOIN users u ON u.id = s.user_id
				WHERE u.disabled_at IS NULL AND s.level <> 'suggest' AND (s.paused_at IS NULL OR s.paused_until < $1)`, now).Scan(&f.Value); err != nil {
				return err
			}
			list = append(list, f)
		}
		rows, err := tx.Query(ctx, bySystem, from, to)
		if err != nil {
			return err
		}
		systems, err := pgx.CollectRows(rows, func(r pgx.CollectableRow) (f operator.Figure, err error) {
			err = r.Scan(&f.Metric, &f.Label, &f.Value)
			return f, err
		})
		if err != nil {
			return err
		}
		list = append(list, systems...)
		if rows, err = tx.Query(ctx, stops, from, to); err != nil {
			return err
		}
		out, err = pgx.CollectRows(rows, func(r pgx.CollectableRow) (x operator.Stopped, err error) {
			err = r.Scan(&x.System, &x.Reason, &x.Count)
			return x, err
		})
		return err
	})
	return list, out, err
}

// SaveDay writes the figures of a day anew. The state of a figure that was not measured this time stays.
func (s *Store) SaveDay(ctx context.Context, day time.Time, list []operator.Figure) error {
	return s.tx(ctx, func(tx pgx.Tx) error {
		if _, err := tx.Exec(ctx, "DELETE FROM metrics_daily WHERE day = $1 AND label <> ''", day); err != nil {
			return err
		}
		return saveFigures(ctx, tx, day, list)
	})
}

// SaveFigures writes some figures of a day.
func (s *Store) SaveFigures(ctx context.Context, day time.Time, list []operator.Figure) error {
	return s.tx(ctx, func(tx pgx.Tx) error { return saveFigures(ctx, tx, day, list) })
}

func saveFigures(ctx context.Context, tx pgx.Tx, day time.Time, list []operator.Figure) error {
	b := &pgx.Batch{}
	for _, f := range list {
		b.Queue(`INSERT INTO metrics_daily (day, metric, label, value) VALUES ($1, $2, $3, $4)
			ON CONFLICT (day, metric, label) DO UPDATE SET value = excluded.value`, day, f.Metric, f.Label, f.Value)
	}
	return tx.SendBatch(ctx, b).Close()
}

// AddCounts adds to figures that are counted as they happen.
func (s *Store) AddCounts(ctx context.Context, day time.Time, counts map[string]int) error {
	return s.tx(ctx, func(tx pgx.Tx) error {
		for metric, n := range counts {
			if _, err := tx.Exec(ctx, `INSERT INTO metrics_daily (day, metric, value) VALUES ($1, $2, $3)
				ON CONFLICT (day, metric, label) DO UPDATE SET value = metrics_daily.value + excluded.value`, day, metric, n); err != nil {
				return err
			}
		}
		return nil
	})
}

// Figures returns stored figures by day.
func (s *Store) Figures(ctx context.Context, from, to time.Time, prefix string) (out []operator.Figure, err error) {
	err = s.tx(ctx, func(tx pgx.Tx) error {
		rows, err := tx.Query(ctx, `SELECT day, metric, label, value FROM metrics_daily WHERE day BETWEEN $1 AND $2 AND starts_with(metric, $3)
			ORDER BY day, metric, label`, from, to, prefix)
		if err != nil {
			return err
		}
		out, err = pgx.CollectRows(rows, func(r pgx.CollectableRow) (f operator.Figure, err error) {
			err = r.Scan(&f.Day, &f.Metric, &f.Label, &f.Value)
			return f, err
		})
		return err
	})
	return out, err
}

// Began returns when the first account was made and the last day that was measured (not only counted).
func (s *Store) Began(ctx context.Context) (began, last time.Time, err error) {
	var b, l *time.Time
	err = s.tx(ctx, func(tx pgx.Tx) error {
		return tx.QueryRow(ctx, "SELECT (SELECT min(created_at) FROM users), (SELECT max(day) FROM metrics_daily WHERE metric = $1)::timestamptz",
			operator.FigureAccounts).Scan(&b, &l)
	})
	if b != nil {
		began = *b
	}
	if l != nil {
		y, m, d := l.Date()
		last = time.Date(y, m, d, 0, 0, 0, 0, time.UTC)
	}
	return began, last, err
}

// Quality counts what the ten figures are computed from. Confirmations and invitations have a day to come in.
func (s *Store) Quality(ctx context.Context, since, now time.Time) (b operator.QualityBasis, err error) {
	settled := now.AddDate(0, 0, -1)
	err = s.tx(ctx, func(tx pgx.Tx) error {
		for _, q := range []struct {
			query string
			args  []any
			to    []any
		}{
			{`SELECT count(*), count(*) FILTER (WHERE open_count = 0) FROM form_checks WHERE checked_at >= $1 AND misfit = ''`, []any{since}, []any{&b.Forms, &b.FormsClear}},
			{`SELECT count(*) FILTER (WHERE state = 'read'), count(*) FROM job_forms WHERE read_at >= $1`, []any{since}, []any{&b.Read, &b.Reachable}},
			{`SELECT count(*), count(*) FILTER (WHERE EXISTS (SELECT 1 FROM application_events e WHERE e.application_id = t.application_id AND e.to_state = 'confirmed')),
					count(*) FILTER (WHERE EXISTS (SELECT 1 FROM application_events e WHERE e.application_id = t.application_id AND e.to_state = 'interview'))
				FROM submit_attempts t WHERE t.outcome = 'submitted' AND t.started_at >= $1 AND t.started_at < $2`, []any{since, settled}, []any{&b.Sent, &b.Confirmed, &b.Invited}},
			{`SELECT count(*), count(*) FILTER (WHERE t.started_at < coalesce(j.posted_at, j.first_seen) + interval '1 day'),
					coalesce(percentile_cont(0.5) WITHIN GROUP (ORDER BY extract(epoch FROM t.started_at - coalesce(j.posted_at, j.first_seen)) / 60), 0)::int
				FROM ` + chosen, []any{since, now}, []any{&b.Found, &b.Fast, &b.ToSent}},
			{`SELECT coalesce(sum(n - 1), 0) FROM (SELECT count(*) AS n FROM submit_attempts t JOIN applications a ON a.id = t.application_id JOIN jobs j ON j.id = a.job_id
				WHERE t.outcome = 'submitted' AND t.started_at >= $1 AND a.wanted_at IS NULL AND j.match_key <> '' GROUP BY a.user_id, j.match_key HAVING count(*) > 1) x`, []any{since}, []any{&b.Twice}},
			{`SELECT count(*) FROM (SELECT 1 FROM submit_attempts t JOIN applications a ON a.id = t.application_id JOIN jobs j ON j.id = a.job_id
				WHERE t.outcome = 'submitted' AND t.started_at >= $1 AND a.wanted_at IS NULL GROUP BY a.user_id, lower(j.company) HAVING count(*) > 2) x`, []any{since}, []any{&b.Crowded}},
			{`SELECT count(*), coalesce(percentile_cont(0.5) WITHIN GROUP (ORDER BY extract(epoch FROM x.first - u.created_at) / 60), 0)::int
				FROM (SELECT user_id, min(started_at) AS first FROM submit_attempts WHERE outcome = 'submitted' GROUP BY 1) x JOIN users u ON u.id = x.user_id
				WHERE x.first >= $1`, []any{since}, []any{&b.First, &b.ToFirst}},
			{`SELECT count(*), count(*) FILTER (WHERE NOT thrown) FROM (SELECT bool_or(e.event = 'skip') AS thrown FROM application_events e JOIN applications a ON a.id = e.application_id
				WHERE e.actor = 'user' AND e.at >= $1 AND a.wanted_at IS NULL AND (e.event = 'skip' OR e.detail ->> 'via' = 'approval') GROUP BY a.id) x`, []any{since}, []any{&b.Judged, &b.Kept}},
			{`SELECT count(*), count(*) FILTER (WHERE coalesce(mailed_at, $2) > received_at + interval '2 days') FROM billing_declarations
				WHERE kind = 'withdraw' AND received_at >= $1`, []any{since, now}, []any{&b.Withdrawn, &b.Slow}},
		} {
			if err := tx.QueryRow(ctx, q.query, q.args...).Scan(q.to...); err != nil {
				return err
			}
		}
		return nil
	})
	return b, err
}
