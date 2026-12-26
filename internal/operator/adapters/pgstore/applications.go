package pgstore

import (
	"context"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/1xxn/getafjob/internal/operator"
)

// systemKept is how far back applications of one system are listed.
const systemKept = 90 * 24 * time.Hour

// Applications returns applications after a position, the last changed first.
func (s *Store) Applications(ctx context.Context, f operator.ApplicationFilter, after *operator.Position, limit int) (out []operator.ApplicationRow, err error) {
	err = s.tx(ctx, func(tx pgx.Tx) error {
		out, err = applications(ctx, tx, f, after, limit)
		return err
	})
	return out, err
}

func applications(ctx context.Context, tx pgx.Tx, f operator.ApplicationFilter, after *operator.Position, limit int) ([]operator.ApplicationRow, error) {
	w := where{}
	// What was never queued is a suggestion, not an application.
	if f.Failed {
		w.add("a.state IN ('parked', 'failed', 'submit_unknown')")
	} else {
		w.add("a.state NOT IN ('discovered', 'matched', 'skipped')")
	}
	if f.UserID != nil {
		w.add("a.user_id = ?", *f.UserID)
	}
	if f.System != "" {
		w.add("a.id IN (SELECT application_id FROM runs WHERE adapter = ? AND leased_at > now() - ?::interval)", system(f.System), systemKept)
	}
	if after != nil {
		at, _ := time.Parse(time.RFC3339Nano, after.Value)
		id, err := uuid.Parse(after.Key)
		if err != nil {
			return nil, operator.ErrNotFound
		}
		w.add("(a.updated_at, a.id) < (?, ?)", at, id)
	}
	page := "SELECT a.id FROM applications a" + w.sql() + " ORDER BY a.updated_at DESC, a.id DESC" + w.limit(limit)
	rows, err := tx.Query(ctx, applicationColumns+" WHERE a.id IN ("+page+") ORDER BY a.updated_at DESC, a.id DESC", w.args...)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, func(r pgx.CollectableRow) (x operator.ApplicationRow, err error) {
		err = r.Scan(row(&x)...)
		return x, err
	})
}

// applicationColumns reads an application with its last run, the last step of it and the reason of the last stop.
const applicationColumns = `SELECT a.id, a.user_id, j.company, j.title, coalesce(nullif(r.adapter, ''), 'other'), a.state, coalesce(e.reason, ''), coalesce(c.step, ''), a.updated_at
	FROM applications a JOIN jobs j ON j.id = a.job_id
	LEFT JOIN LATERAL (SELECT id, adapter FROM runs WHERE application_id = a.id ORDER BY leased_at DESC LIMIT 1) r ON true
	LEFT JOIN LATERAL (SELECT step FROM run_checkpoints WHERE run_id = r.id ORDER BY id DESC LIMIT 1) c ON true
	LEFT JOIN LATERAL (SELECT coalesce(detail ->> 'reason', detail ->> 'guard') AS reason FROM application_events
		WHERE application_id = a.id AND a.state IN ('parked', 'failed', 'submit_unknown') ORDER BY id DESC LIMIT 1) e ON true`

func row(x *operator.ApplicationRow) []any {
	return []any{&x.ID, &x.UserID, &x.Company, &x.Title, &x.System, &x.State, &x.Reason, &x.Step, &x.At}
}

// system is how runs name an application system; the ones without a name are called other.
func system(name string) string {
	if name == "other" {
		return ""
	}
	return name
}

// Application reads one application: states, times, systems and codes.
func (s *Store) Application(ctx context.Context, id uuid.UUID) (a operator.Application, err error) {
	err = s.tx(ctx, func(tx pgx.Tx) error {
		if err := tx.QueryRow(ctx, applicationColumns+" WHERE a.id = $1", id).Scan(row(&a.ApplicationRow)...); err != nil {
			return found(err)
		}
		if err := tx.QueryRow(ctx, `SELECT a.job_id, j.url, a.created_at, a.wanted_at IS NOT NULL,
				(SELECT coalesce(finished_at, started_at) FROM submit_attempts t WHERE t.application_id = a.id AND t.outcome = 'submitted')
			FROM applications a JOIN jobs j ON j.id = a.job_id WHERE a.id = $1`, id).Scan(&a.JobID, &a.JobURL, &a.Created, &a.Picked, &a.Sent); err != nil {
			return err
		}
		rows, err := tx.Query(ctx, `SELECT at, from_state, to_state, actor, coalesce(detail ->> 'reason', detail ->> 'guard', '')
			FROM application_events WHERE application_id = $1 ORDER BY id DESC LIMIT 200`, id)
		if err != nil {
			return err
		}
		if a.Events, err = pgx.CollectRows(rows, func(r pgx.CollectableRow) (x operator.ApplicationEvent, err error) {
			err = r.Scan(&x.At, &x.From, &x.To, &x.Actor, &x.Reason)
			return x, err
		}); err != nil {
			return err
		}
		if rows, err = tx.Query(ctx, `SELECT r.id, r.runner_id, r.adapter, r.host, coalesce(r.outcome, ''), r.leased_at, r.finished_at,
				(SELECT count(*) FROM run_checkpoints c WHERE c.run_id = r.id),
				coalesce((SELECT step FROM run_checkpoints c WHERE c.run_id = r.id ORDER BY id DESC LIMIT 1), '')
			FROM runs r WHERE r.application_id = $1 ORDER BY r.leased_at DESC LIMIT 50`, id); err != nil {
			return err
		}
		a.Runs, err = pgx.CollectRows(rows, func(r pgx.CollectableRow) (x operator.Run, err error) {
			err = r.Scan(&x.ID, &x.Runner, &x.System, &x.Host, &x.Outcome, &x.Started, &x.Finished, &x.Steps, &x.LastStep)
			return x, err
		})
		return err
	})
	return a, err
}
