package app

import (
	"context"
	"sync"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	gotel "go.opentelemetry.io/otel"
	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/metric"

	"github.com/1xxn/getafjob/internal/billing"
	"github.com/1xxn/getafjob/internal/platform/db"
)

// businessStat is how the instance does. Weeks are the last seven days, everything else the last 30.
type businessStat struct {
	Accounts, New, Seen, Agents  int // accounts; made and used in the last week; agents that are on
	SentWeek, SentMonth, Senders int
	SentLately                   int // in the last three hours
	Alone                        int // of SentMonth: sent without asking anybody
	Confirmed, Invited, Declined int
	Overdue                      int // planned applications that wait far beyond their time
	Forms                        []formStat
}

// formStat is what became of the last day's applications on one job system.
type formStat struct {
	System       string
	Sent, Failed int
}

// business sums up how the instance does: who uses it, what went out, and what only a person could finish.
func business(ctx context.Context, pool *pgxpool.Pool, now time.Time) (b businessStat, err error) {
	week, month := now.AddDate(0, 0, -7), now.AddDate(0, 0, -30)
	err = db.InSystemTx(ctx, pool, func(tx pgx.Tx) error {
		if err := tx.QueryRow(ctx, `SELECT count(*), count(*) FILTER (WHERE created_at >= $1),
				count(*) FILTER (WHERE last_seen_at >= $1)
			FROM users WHERE disabled_at IS NULL`, week).Scan(&b.Accounts, &b.New, &b.Seen); err != nil {
			return err
		}
		// An agent works for a user who switched it on and has not paused it.
		if err := tx.QueryRow(ctx, `SELECT count(*) FROM autonomy_settings s JOIN users u ON u.id = s.user_id
			WHERE u.disabled_at IS NULL AND s.level <> 'suggest' AND (s.paused_at IS NULL OR s.paused_until < $1)`, now).Scan(&b.Agents); err != nil {
			return err
		}
		if err := tx.QueryRow(ctx, `SELECT count(*) FILTER (WHERE started_at >= $1), count(*), count(*) FILTER (WHERE started_at >= $3),
				count(DISTINCT user_id)
			FROM submit_attempts WHERE outcome = 'submitted' AND started_at >= $2`, week, month, now.Add(-sentWindow)).
			Scan(&b.SentWeek, &b.SentMonth, &b.SentLately, &b.Senders); err != nil {
			return err
		}
		if err := tx.QueryRow(ctx, `SELECT count(DISTINCT e.application_id) FILTER (WHERE e.to_state = 'confirmed'),
				count(DISTINCT e.application_id) FILTER (WHERE e.to_state = 'interview'), count(DISTINCT e.application_id) FILTER (WHERE e.to_state = 'rejected')
			FROM application_events e WHERE e.at >= $1 AND e.from_state <> e.to_state`, month).Scan(&b.Confirmed, &b.Invited, &b.Declined); err != nil {
			return err
		}
		// Without a hand: nobody was asked anything and nobody had to approve.
		if err := tx.QueryRow(ctx, `SELECT count(*) FROM submit_attempts t JOIN applications a ON a.id = t.application_id
			WHERE t.outcome = 'submitted' AND t.started_at >= $1 AND a.approval_asked_at IS NULL
			  AND NOT EXISTS (SELECT 1 FROM application_events e WHERE e.application_id = a.id AND e.to_state = 'needs_input')`, month).Scan(&b.Alone); err != nil {
			return err
		}
		if err := tx.QueryRow(ctx, `SELECT count(*) FROM applications a
				JOIN users u ON u.id = a.user_id JOIN autonomy_settings s ON s.user_id = a.user_id
			WHERE a.state = 'queued' AND NOT a.queue_paused AND coalesce(a.start_at, a.updated_at) < $1 AND u.disabled_at IS NULL
			  AND (s.paused_at IS NULL OR s.paused_until < $2)
			  AND (SELECT count(*) FROM submit_attempts t WHERE t.user_id = a.user_id AND t.started_at >= $3 AND t.outcome IS DISTINCT FROM 'void') < s.daily_limit`,
			now.Add(-overdueAfter), now, now.AddDate(0, 0, -1)).Scan(&b.Overdue); err != nil {
			return err
		}
		rows, err := tx.Query(ctx, `SELECT x.adapter, count(*) FILTER (WHERE x.outcome = 'submitted'), count(*) FILTER (WHERE x.state IN ('failed', 'submit_unknown'))
			FROM (SELECT DISTINCT ON (r.application_id) coalesce(r.adapter, '') AS adapter, r.outcome, a.state
				FROM runs r JOIN applications a ON a.id = r.application_id
				WHERE r.finished_at >= $1 ORDER BY r.application_id, r.finished_at DESC) x
			WHERE x.adapter <> '' GROUP BY 1 ORDER BY 2 DESC, 1`, now.AddDate(0, 0, -1))
		if err != nil {
			return err
		}
		b.Forms, err = pgx.CollectRows(rows, func(r pgx.CollectableRow) (formStat, error) {
			var f formStat
			err := r.Scan(&f.System, &f.Sent, &f.Failed)
			return f, err
		})
		return err
	})
	return b, err
}

const (
	// overdueAfter is how long a planned application may wait beyond its time.
	overdueAfter = 2 * time.Hour
	// sentWindow is the time in which at least something should go out while applications are overdue.
	sentWindow = 3 * time.Hour
	// businessEvery is how often the numbers are counted for the metrics.
	businessEvery = time.Minute
)

// gauge is one measured value.
type gauge struct {
	value int64
	attrs []attribute.KeyValue
}

// registerBusiness measures what the alert rules in deploy/observability/alerts.yaml watch.
func registerBusiness(pool *pgxpool.Pool, plans *billing.Service) error {
	m := gotel.Meter("github.com/1xxn/getafjob/internal/app")
	names := map[string]string{
		"getafjob.accounts":             "Accounts, by kind: all, agents, paying.",
		"getafjob.applications.sent":    "Applications the form took, by window.",
		"getafjob.applications.overdue": "Planned applications that wait far beyond their time.",
		"getafjob.forms.day":            "Applications of the last 24 hours by job system and result.",
		"getafjob.queue.oldest.age":     "Seconds the longest waiting job of a queue is overdue.",
		"getafjob.queue.given.up":       "Jobs given up in the last hour, by kind.",
		"getafjob.backup.age":           "Seconds since the last backup that worked, by kind.",
		"getafjob.billing":              "Contracts and calls of the payment provider, by state.",
	}
	gauges, list := map[string]metric.Int64ObservableGauge{}, []metric.Observable{}
	for n, text := range names {
		g, err := m.Int64ObservableGauge(n, metric.WithDescription(text))
		if err != nil {
			return err
		}
		gauges[n], list = g, append(list, g)
	}
	var mu sync.Mutex
	var last map[string][]gauge
	var at time.Time
	_, err := m.RegisterCallback(func(ctx context.Context, o metric.Observer) error {
		mu.Lock()
		defer mu.Unlock()
		if now := time.Now(); now.Sub(at) >= businessEvery {
			values, err := measure(ctx, pool, plans, now)
			if err != nil {
				return err
			}
			last, at = values, now
		}
		for n, vs := range last {
			for _, v := range vs {
				o.ObserveInt64(gauges[n], v.value, metric.WithAttributes(v.attrs...))
			}
		}
		return nil
	}, list...)
	return err
}

// measure reads the values of the gauges.
func measure(ctx context.Context, pool *pgxpool.Pool, plans *billing.Service, now time.Time) (map[string][]gauge, error) {
	b, err := business(ctx, pool, now)
	if err != nil {
		return nil, err
	}
	out := map[string][]gauge{}
	add := func(name string, value int64, attrs ...string) {
		g := gauge{value: value}
		for i := 0; i+1 < len(attrs); i += 2 {
			g.attrs = append(g.attrs, attribute.String(attrs[i], attrs[i+1]))
		}
		out[name] = append(out[name], g)
	}
	add("getafjob.accounts", int64(b.Accounts), "kind", "all")
	add("getafjob.accounts", int64(b.Agents), "kind", "agents")
	add("getafjob.applications.sent", int64(b.SentLately), "window", "3h")
	add("getafjob.applications.sent", int64(b.SentWeek), "window", "7d")
	add("getafjob.applications.overdue", int64(b.Overdue))
	for _, f := range b.Forms {
		add("getafjob.forms.day", int64(f.Sent), "system", f.System, "result", "sent")
		add("getafjob.forms.day", int64(f.Failed), "system", f.System, "result", "failed")
	}
	if plans.Enabled() {
		n, err := plans.Numbers(ctx)
		if err != nil {
			return nil, err
		}
		paying := 0
		for _, c := range n.Paying {
			paying += c
		}
		add("getafjob.accounts", int64(paying), "kind", "paying")
		add("getafjob.billing", int64(n.PastDue), "state", "past_due")
		add("getafjob.billing", int64(n.Stuck), "state", "stuck")
		add("getafjob.billing", int64(len(n.Declared)), "state", "declared")
	}
	err = db.InSystemTx(ctx, pool, func(tx pgx.Tx) error {
		for _, x := range []struct{ name, label, query string }{
			{"getafjob.queue.oldest.age", "queue", `SELECT queue, extract(epoch FROM $1 - min(scheduled_at))::bigint FROM river_job
				WHERE state = 'available' AND scheduled_at < $1 GROUP BY 1`},
			{"getafjob.backup.age", "kind", `SELECT kind, extract(epoch FROM $1 - max(finished_at))::bigint FROM backups WHERE error = '' GROUP BY 1`},
			{"getafjob.queue.given.up", "job_kind", `SELECT kind, count(*) FROM river_job
				WHERE state = 'discarded' AND finalized_at > $1::timestamptz - interval '1 hour' GROUP BY 1`},
		} {
			rows, err := tx.Query(ctx, x.query, now)
			if err != nil {
				return err
			}
			var label string
			var n int64
			if _, err := pgx.ForEachRow(rows, []any{&label, &n}, func() error { add(x.name, n, x.label, label); return nil }); err != nil {
				return err
			}
		}
		return nil
	})
	return out, err
}
