package pgstore

import (
	"context"
	"errors"
	"strconv"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/1xxn/getafjob/internal/operator"
)

const month = 30 * 24 * time.Hour

// agentState is the state of the agent of u with the settings s; ? is now.
const agentState = `CASE WHEN u.disabled_at IS NOT NULL THEN 'blocked' WHEN s.user_id IS NULL OR s.level = 'suggest' THEN 'off'
	WHEN s.paused_at IS NOT NULL AND (s.paused_until IS NULL OR s.paused_until > ?) THEN 'paused' ELSE 'running' END`

// contracts is a running contract; the condition is the one billing ends a plan by.
const contract = `b.status <> 'ended'`

// Customers returns the rows after a position and how many the filter has in all.
func (s *Store) Customers(ctx context.Context, f operator.CustomerFilter, after *operator.Position, limit int, now time.Time) (out []operator.CustomerRow, total int, err error) {
	if f.State == operator.StateWaitlist || f.State == operator.StateInvited {
		return s.people(ctx, f, after, limit, now)
	}
	w := where{}
	if t := strings.TrimSpace(f.Query); t != "" {
		if id, err := uuid.Parse(t); err == nil {
			w.add("u.id = ?", id)
		} else {
			w.add("(u.email::text ILIKE ? OR u.display_name ILIKE ?)", like(t), like(t))
		}
	}
	switch f.Plan {
	case "":
	case operator.PlanFree:
		w.add("NOT EXISTS (SELECT 1 FROM billing_subscriptions b WHERE b.user_id = u.id AND " + contract + ")")
	case operator.PlanGift:
		w.add("EXISTS (SELECT 1 FROM user_plans g WHERE g.user_id = u.id AND g.source = 'admin' AND (g.until IS NULL OR g.until > ?))", now)
	default:
		w.add("EXISTS (SELECT 1 FROM billing_subscriptions b WHERE b.user_id = u.id AND "+contract+" AND b.granted = ?)", f.Plan)
	}
	switch f.State {
	case "":
	case operator.StateHelp:
		w.add("EXISTS (SELECT 1 FROM customer_help h WHERE h.user_id = u.id)")
	default:
		w.add(agentState+" = ?", now, f.State)
	}
	from := " FROM users u"
	if f.State != "" && f.State != operator.StateHelp {
		from += " LEFT JOIN autonomy_settings s ON s.user_id = u.id"
	}
	count, args := "SELECT count(*)"+from+w.sql(), w.args
	order := "u.created_at"
	switch f.Sort {
	case operator.SortSeen:
		order = "coalesce(u.last_seen_at, u.created_at)"
	case operator.SortSent:
		from += w.bind(" LEFT JOIN (SELECT user_id, count(*) AS n FROM submit_attempts WHERE outcome = 'submitted' AND started_at >= ? GROUP BY 1) m ON m.user_id = u.id", now.Add(-month))
		order = "coalesce(m.n, 0)"
	}
	if after != nil {
		id, err := uuid.Parse(after.Key)
		if err != nil {
			return nil, 0, operator.ErrNotFound
		}
		if f.Sort == operator.SortSent {
			n, _ := strconv.Atoi(after.Value)
			w.add("("+order+", u.id) < (?, ?)", n, id)
		} else {
			at, _ := time.Parse(time.RFC3339Nano, after.Value)
			w.add("("+order+", u.id) < (?, ?)", at, id)
		}
	}
	// First the accounts of the page, then what is shown of them: the rest of the accounts costs nothing.
	page := "SELECT u.id, " + order + " AS pos" + from + w.sql() + " ORDER BY 2 DESC, 1 DESC" + w.limit(limit)
	query := `SELECT u.id, u.email::text, u.display_name, u.role, u.created_at, u.last_seen_at, coalesce(b.granted, 'free'), ` +
		w.bind(agentState, now) + `, coalesce(h.reason, ''),
			(SELECT count(*) FROM submit_attempts t WHERE t.user_id = u.id AND t.outcome = 'submitted' AND t.started_at >= ` + w.bind("?", now.Add(-month)) + `)
		FROM (` + page + `) p JOIN users u ON u.id = p.id
		LEFT JOIN autonomy_settings s ON s.user_id = u.id
		LEFT JOIN billing_subscriptions b ON b.user_id = u.id AND ` + contract + `
		LEFT JOIN customer_help h ON h.user_id = u.id
		ORDER BY p.pos DESC, p.id DESC`
	err = s.tx(ctx, func(tx pgx.Tx) error {
		if err := tx.QueryRow(ctx, count, args...).Scan(&total); err != nil {
			return err
		}
		rows, err := tx.Query(ctx, query, w.args...)
		if err != nil {
			return err
		}
		out, err = pgx.CollectRows(rows, customerRow)
		return err
	})
	return out, total, err
}

func customerRow(r pgx.CollectableRow) (x operator.CustomerRow, err error) {
	err = r.Scan(&x.ID, &x.Email, &x.Name, &x.Role, &x.Since, &x.LastSeen, &x.Plan, &x.State, &x.Help, &x.SentMonth)
	return x, err
}

// people are those without an account: on the waitlist, or invited.
func (s *Store) people(ctx context.Context, f operator.CustomerFilter, after *operator.Position, limit int, now time.Time) (out []operator.CustomerRow, total int, err error) {
	w := where{}
	from := " FROM waitlist x"
	role := "'user'"
	if f.State == operator.StateWaitlist {
		w.add("x.invited_at IS NULL")
	} else {
		from, role = " FROM invitations x", "x.role"
		w.add("x.accepted_at IS NULL AND x.expires_at > ?", now)
	}
	if t := strings.TrimSpace(f.Query); t != "" {
		w.add("x.email::text ILIKE ?", like(t))
	}
	count, args := "SELECT count(*)"+from+w.sql(), w.args
	if after != nil {
		at, _ := time.Parse(time.RFC3339Nano, after.Value)
		w.add("(x.created_at, x.email::text) < (?, ?)", at, after.Key)
	}
	err = s.tx(ctx, func(tx pgx.Tx) error {
		if err := tx.QueryRow(ctx, count, args...).Scan(&total); err != nil {
			return err
		}
		rows, err := tx.Query(ctx, "SELECT x.email::text, "+role+", x.created_at"+from+w.sql()+" ORDER BY x.created_at DESC, x.email::text DESC"+w.limit(limit), w.args...)
		if err != nil {
			return err
		}
		out, err = pgx.CollectRows(rows, func(r pgx.CollectableRow) (operator.CustomerRow, error) {
			x := operator.CustomerRow{State: f.State}
			err := r.Scan(&x.Email, &x.Role, &x.Since)
			return x, err
		})
		return err
	})
	return out, total, err
}

// Accounts counts accounts and open sign-ups.
func (s *Store) Accounts(ctx context.Context, since, now time.Time) (all, fresh int, err error) {
	err = s.tx(ctx, func(tx pgx.Tx) error {
		return tx.QueryRow(ctx, `SELECT a.n + i.n, a.fresh + i.fresh FROM
			(SELECT count(*) AS n, count(*) FILTER (WHERE created_at >= $1) AS fresh FROM users) a,
			(SELECT count(DISTINCT email) AS n, count(DISTINCT email) FILTER (WHERE created_at >= $1) AS fresh FROM invitations
				WHERE created_by IS NULL AND accepted_at IS NULL AND expires_at > $2) i`, since, now).Scan(&all, &fresh)
	})
	return all, fresh, err
}

// Give stores an allowance over whatever the user had.
func (s *Store) Give(ctx context.Context, userID uuid.UUID, g operator.Gift, e operator.Entry) error {
	return s.tx(ctx, func(tx pgx.Tx) error {
		n, err := tx.Exec(ctx, `INSERT INTO user_plans (user_id, per_month, until, updated_at, source, reason, given_by)
			SELECT u.id, $2, $3, $4, 'admin', $5, coalesce((SELECT coalesce(nullif(display_name, ''), email::text) FROM users WHERE id = $6), $7)
			FROM users u WHERE u.id = $1
			ON CONFLICT (user_id) DO UPDATE SET per_month = excluded.per_month, until = excluded.until, updated_at = excluded.updated_at,
				source = excluded.source, reason = excluded.reason, given_by = excluded.given_by`, userID, g.PerMonth, g.Until, g.At, g.Reason, e.Actor, e.ActorName)
		if err != nil {
			return err
		}
		if n.RowsAffected() == 0 {
			return operator.ErrNotFound
		}
		return addEntry(ctx, tx, e)
	})
}

// contractPlans writes the allowances of running contracts where no row is left. A plan outlives its period by three
// days, so that a late call of the payment provider takes nothing away (as billing.renewalMargin).
func contractPlans(ctx context.Context, tx pgx.Tx, now time.Time) error {
	_, err := tx.Exec(ctx, `INSERT INTO user_plans (user_id, per_month, until, updated_at, source)
		SELECT b.user_id, p.per_month, coalesce(b.grace_until, b.ends_at, b.period_end + interval '3 days'), $1, 'billing'
		FROM billing_subscriptions b JOIN plans p ON p.key = b.granted AND p.version = b.granted_version
		WHERE b.status <> 'ended' ON CONFLICT (user_id) DO NOTHING`, now)
	return err
}

// EndGifts removes the allowances whose time is over.
func (s *Store) EndGifts(ctx context.Context, now time.Time) error {
	return s.tx(ctx, func(tx pgx.Tx) error {
		if _, err := tx.Exec(ctx, "DELETE FROM user_plans WHERE source = 'admin' AND until <= $1", now); err != nil {
			return err
		}
		return contractPlans(ctx, tx, now)
	})
}

// TakeBack removes an allowance.
func (s *Store) TakeBack(ctx context.Context, userID uuid.UUID, e operator.Entry) error {
	return s.tx(ctx, func(tx pgx.Tx) error {
		n, err := tx.Exec(ctx, "DELETE FROM user_plans WHERE user_id = $1 AND source = 'admin'", userID)
		if err != nil {
			return err
		}
		if n.RowsAffected() == 0 {
			return operator.ErrNotFound
		}
		if err := contractPlans(ctx, tx, e.At); err != nil {
			return err
		}
		return addEntry(ctx, tx, e)
	})
}

// lastApplications is how many applications the page of a customer shows.
const lastApplications = 20

// Customer reads one account.
func (s *Store) Customer(ctx context.Context, id uuid.UUID, now time.Time) (c operator.Customer, err error) {
	err = s.tx(ctx, func(tx pgx.Tx) error {
		w := where{}
		var g operator.Gift
		var gifted bool
		row := tx.QueryRow(ctx, `SELECT u.id, u.email::text, u.display_name, u.role, u.created_at, u.last_seen_at, coalesce(b.granted, 'free'), `+
			w.bind(agentState, now)+`, coalesce(h.reason, ''),
				(SELECT count(*) FROM submit_attempts t WHERE t.user_id = u.id AND t.outcome = 'submitted' AND t.started_at >= `+w.bind("?", now.Add(-month))+`),
				u.locale, (SELECT count(*) FROM passkeys k WHERE k.user_id = u.id),
				coalesce(s.level, 'suggest'), coalesce(s.daily_limit, 0), CASE WHEN s.paused_at IS NOT NULL THEN s.paused_until END,
				(SELECT max(started_at) FROM submit_attempts t WHERE t.user_id = u.id AND t.outcome = 'submitted'),
				(SELECT count(*) FROM submit_attempts t WHERE t.user_id = u.id AND t.outcome IS DISTINCT FROM 'void' AND t.started_at >= `+w.bind("?", now.Add(-24*time.Hour))+`),
				(SELECT count(*) FROM applications a WHERE a.user_id = u.id AND a.state = 'needs_input' AND a.approval_asked_at IS NOT NULL AND a.approved_at IS NULL),
				EXISTS (SELECT 1 FROM documents d WHERE d.user_id = u.id),
				g.user_id IS NOT NULL, coalesce(g.per_month, 0), coalesce(g.reason, ''), g.until, coalesce(g.given_by, ''), coalesce(g.updated_at, u.created_at)
			FROM users u LEFT JOIN autonomy_settings s ON s.user_id = u.id
			LEFT JOIN billing_subscriptions b ON b.user_id = u.id AND `+contract+`
			LEFT JOIN customer_help h ON h.user_id = u.id
			LEFT JOIN user_plans g ON g.user_id = u.id AND g.source = 'admin' AND (g.until IS NULL OR g.until > `+w.bind("?", now)+`)
			WHERE u.id = `+w.bind("?", id), w.args...)
		a := &c.Agent
		if err := row.Scan(&c.ID, &c.Email, &c.Name, &c.Role, &c.Since, &c.LastSeen, &c.Plan, &c.State, &c.Help, &c.SentMonth, &c.Locale, &c.Passkeys,
			&a.Level, &a.DailyLimit, &a.PausedUntil, &a.LastSent, &a.SentToday, &a.Approvals, &a.Profile,
			&gifted, &g.PerMonth, &g.Reason, &g.Until, &g.By, &g.At); err != nil {
			return found(err)
		}
		if gifted {
			c.Gift = &g
		}
		return errors.Join(s.waiting(ctx, tx, id, &c), s.sessions(ctx, tx, id, now, &c), s.money(ctx, tx, id, &c), s.last(ctx, tx, id, &c))
	})
	return c, err
}

func (s *Store) waiting(ctx context.Context, tx pgx.Tx, id uuid.UUID, c *operator.Customer) error {
	c.Agent.Waiting = map[string]int{}
	rows, err := tx.Query(ctx, `SELECT state, count(*) FROM applications WHERE user_id = $1
		AND state IN ('queued', 'running', 'needs_input', 'submitting', 'submit_unknown', 'parked', 'failed') GROUP BY 1`, id)
	if err != nil {
		return err
	}
	var state string
	var n int
	_, err = pgx.ForEachRow(rows, []any{&state, &n}, func() error { c.Agent.Waiting[state] = n; return nil })
	return err
}

// idle is how long a session works without use (identity.SessionIdle).
const idle = 7 * 24 * time.Hour

func (s *Store) sessions(ctx context.Context, tx pgx.Tx, id uuid.UUID, now time.Time, c *operator.Customer) error {
	rows, err := tx.Query(ctx, `SELECT method, created_at, last_seen_at FROM sessions
		WHERE user_id = $1 AND replaced_at IS NULL AND expires_at > $2 AND last_seen_at > $3 ORDER BY last_seen_at DESC LIMIT 20`, id, now, now.Add(-idle))
	if err != nil {
		return err
	}
	c.Sessions, err = pgx.CollectRows(rows, func(r pgx.CollectableRow) (x operator.CustomerSession, err error) {
		err = r.Scan(&x.Method, &x.Created, &x.LastSeen)
		return x, err
	})
	return err
}

func (s *Store) money(ctx context.Context, tx pgx.Tx, id uuid.UUID, c *operator.Customer) error {
	var x operator.Contract
	err := tx.QueryRow(ctx, `SELECT granted, granted_version, price_cents, status, started_at, period_end, ends_at, grace_until
		FROM billing_subscriptions WHERE user_id = $1`, id).Scan(&x.Plan, &x.Version, &x.PriceCents, &x.Status, &x.Started, &x.PeriodEnd, &x.EndsAt, &x.GraceUntil)
	if err == nil {
		c.Contract = &x
	} else if !errors.Is(err, pgx.ErrNoRows) {
		return err
	}
	rows, err := tx.Query(ctx, `SELECT id, plan, price_cents, created_at, completed_at, withdrawn_at FROM billing_orders
		WHERE user_id = $1 ORDER BY created_at DESC LIMIT 20`, id)
	if err != nil {
		return err
	}
	if c.Orders, err = pgx.CollectRows(rows, func(r pgx.CollectableRow) (x operator.Order, err error) {
		err = r.Scan(&x.ID, &x.Plan, &x.PriceCents, &x.At, &x.Completed, &x.Withdrawn)
		return x, err
	}); err != nil {
		return err
	}
	if rows, err = tx.Query(ctx, `SELECT id, kind, received_at, ends_at, refund_cents, mailed_at IS NOT NULL FROM billing_declarations
		WHERE user_id = $1 ORDER BY received_at DESC LIMIT 20`, id); err != nil {
		return err
	}
	c.Declarations, err = pgx.CollectRows(rows, func(r pgx.CollectableRow) (x operator.Declaration, err error) {
		err = r.Scan(&x.ID, &x.Kind, &x.At, &x.EndsAt, &x.RefundCents, &x.Done)
		return x, err
	})
	return err
}

func (s *Store) last(ctx context.Context, tx pgx.Tx, id uuid.UUID, c *operator.Customer) (err error) {
	c.Applications, err = applications(ctx, tx, operator.ApplicationFilter{UserID: &id}, nil, lastApplications)
	return err
}

// helpWindow is how far back a customer's last runs count, and help* what makes them need help.
const (
	helpWindow = 7 * 24 * time.Hour
	helpLate   = 2 * time.Hour
)

// FindHelp writes anew who needs the operator and why; who stays keeps the time it began.
func (s *Store) FindHelp(ctx context.Context, now time.Time) error {
	return s.tx(ctx, func(tx pgx.Tx) error {
		_, err := tx.Exec(ctx, `WITH found AS (SELECT DISTINCT ON (x.user_id) x.user_id, x.reason FROM (
				SELECT user_id, 'payment' AS reason, 1 AS rank FROM billing_subscriptions WHERE status = 'past_due'
				UNION ALL SELECT user_id, 'unclear', 2 FROM applications WHERE state = 'submit_unknown' AND updated_at > $1::timestamptz - $2::interval
				UNION ALL SELECT a.user_id, 'stuck', 3 FROM applications a JOIN autonomy_settings s ON s.user_id = a.user_id
					WHERE a.state = 'queued' AND NOT a.queue_paused AND a.place_at IS NOT NULL AND coalesce(a.start_at, a.updated_at) < $1::timestamptz - $3::interval
						AND (s.paused_at IS NULL OR s.paused_until < $1)
						AND (SELECT count(*) FROM submit_attempts t WHERE t.user_id = a.user_id AND t.started_at >= $1::timestamptz - interval '1 day'
							AND t.outcome IS DISTINCT FROM 'void') < s.daily_limit
				UNION ALL SELECT r.user_id, 'failing', 4 FROM (
					SELECT user_id, application_id, row_number() OVER (PARTITION BY user_id ORDER BY finished_at DESC) AS n, outcome
					FROM runs WHERE leased_at > $1::timestamptz - $2::interval AND finished_at IS NOT NULL) r
					WHERE r.n <= 3 GROUP BY r.user_id HAVING count(*) = 3 AND bool_and(r.outcome IN ('parked', 'expired')
						AND EXISTS (SELECT 1 FROM applications a WHERE a.id = r.application_id AND a.state IN ('parked', 'failed'))
						AND coalesce((SELECT e.detail ->> 'reason' FROM application_events e WHERE e.application_id = r.application_id
							AND e.to_state IN ('parked', 'failed') ORDER BY e.id DESC LIMIT 1), 'waiting') !~* '^(waiting|parked by user|check:|handoff|captcha|verification|account:|sign-in)')
				UNION ALL SELECT user_id, 'mail', 5 FROM (
					SELECT DISTINCT ON (user_id) user_id, result FROM mail_log WHERE user_id IS NOT NULL ORDER BY user_id, id DESC) m
					WHERE m.result IN ('refused', 'bounced')
			) x JOIN users u ON u.id = x.user_id AND u.disabled_at IS NULL ORDER BY x.user_id, x.rank),
			gone AS (DELETE FROM customer_help h WHERE NOT EXISTS (SELECT 1 FROM found f WHERE f.user_id = h.user_id))
			INSERT INTO customer_help (user_id, reason, since) SELECT user_id, reason, $1 FROM found
			ON CONFLICT (user_id) DO UPDATE SET reason = excluded.reason,
				since = CASE WHEN customer_help.reason = excluded.reason THEN customer_help.since ELSE excluded.since END`, now, helpWindow, helpLate)
		return err
	})
}
