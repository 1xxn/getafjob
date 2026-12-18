package app

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/1xxn/getafjob/internal/discovery"
	"github.com/1xxn/getafjob/internal/platform/db"
	"github.com/1xxn/getafjob/internal/platform/queue"
	"github.com/1xxn/getafjob/internal/web"
)

// adminOps reads runners, sources and the job queue for the admin console; all in system context.
type adminOps struct {
	pool  *pgxpool.Pool
	queue *queue.Client
}

var _ web.AdminOps = adminOps{}

// Runners summarizes the runs per runner: when it last took a run, what runs now, what the last day brought.
func (o adminOps) Runners(ctx context.Context, now time.Time) ([]web.RunnerStat, error) {
	var out []web.RunnerStat
	err := db.InSystemTx(ctx, o.pool, func(tx pgx.Tx) error {
		rows, err := tx.Query(ctx, `
			SELECT runner_id, max(leased_at),
			       count(*) FILTER (WHERE finished_at IS NULL AND expires_at > $1),
			       count(*) FILTER (WHERE leased_at > $2),
			       count(*) FILTER (WHERE leased_at > $2 AND outcome = 'submitted'),
			       count(*) FILTER (WHERE leased_at > $2 AND outcome IN ('parked', 'expired'))
			FROM runs GROUP BY runner_id ORDER BY max(leased_at) DESC LIMIT 100`, now, now.Add(-24*time.Hour))
		if err != nil {
			return err
		}
		out, err = pgx.CollectRows(rows, func(r pgx.CollectableRow) (web.RunnerStat, error) {
			var s web.RunnerStat
			err := r.Scan(&s.ID, &s.LastLease, &s.Active, &s.Runs24h, &s.Submitted24h, &s.Stopped24h)
			return s, err
		})
		return err
	})
	return out, err
}

// ServerRunnerUsers counts the people with runs since since whose applications go through the server runners (no
// home runner or extension chosen): all of them leave from the server's one address (#620).
func (o adminOps) ServerRunnerUsers(ctx context.Context, since time.Time) (n int, err error) {
	err = db.InSystemTx(ctx, o.pool, func(tx pgx.Tx) error {
		return tx.QueryRow(ctx, `SELECT count(DISTINCT r.user_id) FROM runs r
			LEFT JOIN autonomy_settings s ON s.user_id = r.user_id
			WHERE r.leased_at >= $1 AND coalesce(s.runner_choice, 'server') = 'server'`, since).Scan(&n)
	})
	return n, err
}

// Sources lists boards matching q (company or slug); state "failing" keeps boards with an error, "disabled" the
// switched off ones, "it", "none", "gone" and "unknown" the enabled boards in that registry state. total counts all matches, the list holds at most limit.
func (o adminOps) Sources(ctx context.Context, q, state string, limit, offset int) (list []web.SourceStat, total int, err error) {
	where := []string{"true"}
	args := []any{}
	if q = strings.TrimSpace(q); q != "" {
		args = append(args, "%"+strings.NewReplacer(`\`, `\\`, "%", `\%`, "_", `\_`).Replace(q)+"%")
		where = append(where, "(company ILIKE $1 OR slug ILIKE $1)")
	}
	switch state {
	case "failing": // a board that is gone has its own view
		where = append(where, "enabled AND last_error IS NOT NULL AND last_error <> '' AND it_state <> 'gone'")
	case "disabled":
		where = append(where, "NOT enabled")
	case "catalog": // the curated employers of the catalog and those an admin added (#768)
		where = append(where, "origin = 'admin'")
	case "it", "none", "gone", "unknown":
		args = append(args, state)
		where = append(where, "enabled AND it_state = $"+strconv.Itoa(len(args)))
	}
	cond := strings.Join(where, " AND ") // fixed fragments only; values travel as parameters
	args = append(args, min(max(limit, 1), 500), max(offset, 0))
	lim := "$" + strconv.Itoa(len(args)-1) + " OFFSET $" + strconv.Itoa(len(args))
	err = db.InSystemTx(ctx, o.pool, func(tx pgx.Tx) error {
		if err := tx.QueryRow(ctx, "SELECT count(*) FROM boards WHERE "+cond, args[:len(args)-2]...).Scan(&total); err != nil {
			return err
		}
		rows, err := tx.Query(ctx, `SELECT id, ats, slug, company, enabled, last_crawled_at, coalesce(last_error, ''),
			       it_state, it_jobs
			FROM boards WHERE `+cond+`
			ORDER BY origin = 'admin' DESC, (last_error IS NOT NULL AND last_error <> '' AND it_state <> 'gone') DESC,
			         it_state = 'it' DESC, company, slug LIMIT `+lim, args...)
		if err != nil {
			return err
		}
		list, err = pgx.CollectRows(rows, func(r pgx.CollectableRow) (web.SourceStat, error) {
			var s web.SourceStat
			err := r.Scan(&s.ID, &s.ATS, &s.Slug, &s.Company, &s.Enabled, &s.LastCrawled, &s.LastError, &s.ITState, &s.ITJobs)
			return s, err
		})
		return err
	})
	return list, total, err
}

// Tenants lists the job systems of the URL index read last, most tenants first (#677).
func (o adminOps) Tenants(ctx context.Context) (c web.TenantCensus, err error) {
	err = db.InSystemTx(ctx, o.pool, func(tx pgx.Tx) error {
		rows, err := tx.Query(ctx, `SELECT system, supported, tenants, crawl, counted_at FROM ats_tenants ORDER BY tenants DESC, system`)
		if err != nil {
			return err
		}
		c.Systems, err = pgx.CollectRows(rows, func(r pgx.CollectableRow) (web.TenantStat, error) {
			var s web.TenantStat
			err := r.Scan(&s.System, &s.Supported, &s.Tenants, &c.Crawl, &c.At)
			return s, err
		})
		return err
	})
	return c, err
}

// lagMinJobs is how many new jobs a board needs before it counts among the slowest.
const lagMinJobs = 3

// Lag is how long after publication the sources first found the jobs published since since (#718): per job system
// (slowest first), and the ten slowest boards. A job counts for the source that found it, and only when that source
// gave a time; jobs published before since stay out, so a board read for the first time does not report its old
// jobs as late.
func (o adminOps) Lag(ctx context.Context, since time.Time) (systems, slowest []web.SourceLag, err error) {
	scan := func(rows pgx.Rows) ([]web.SourceLag, error) {
		return pgx.CollectRows(rows, func(r pgx.CollectableRow) (web.SourceLag, error) {
			var s web.SourceLag
			var median, p90 float64
			err := r.Scan(&s.Source, &s.Jobs, &median, &p90)
			s.Median, s.P90 = time.Duration(median*float64(time.Second)), time.Duration(p90*float64(time.Second))
			return s, err
		})
	}
	err = db.InSystemTx(ctx, o.pool, func(tx pgx.Tx) error {
		rows, err := tx.Query(ctx, `SELECT split_part(found_by, ':', 1), count(*),
			       percentile_cont(0.5) WITHIN GROUP (ORDER BY greatest(extract(epoch FROM first_seen - posted_at), 0)),
			       percentile_cont(0.9) WITHIN GROUP (ORDER BY greatest(extract(epoch FROM first_seen - posted_at), 0))
			FROM jobs WHERE first_seen >= $1 AND posted_at >= $1 AND found_by IS NOT NULL
			GROUP BY 1 ORDER BY 3 DESC, 1`, since)
		if err != nil {
			return err
		}
		if systems, err = scan(rows); err != nil {
			return err
		}
		rows, err = tx.Query(ctx, `SELECT found_by, count(*),
			       percentile_cont(0.5) WITHIN GROUP (ORDER BY greatest(extract(epoch FROM first_seen - posted_at), 0)),
			       percentile_cont(0.9) WITHIN GROUP (ORDER BY greatest(extract(epoch FROM first_seen - posted_at), 0))
			FROM jobs WHERE first_seen >= $1 AND posted_at >= $1 AND found_by LIKE '%:%'
			GROUP BY 1 HAVING count(*) >= $2 ORDER BY 3 DESC, 1 LIMIT 10`, since, lagMinJobs)
		if err != nil {
			return err
		}
		slowest, err = scan(rows)
		return err
	})
	return systems, slowest, err
}

// SetSourceEnabled switches a board on or off; false when there is none with the ID.
func (o adminOps) SetSourceEnabled(ctx context.Context, id int64, enabled bool) (bool, error) {
	var n int64
	err := db.InSystemTx(ctx, o.pool, func(tx pgx.Tx) error {
		tag, err := tx.Exec(ctx, "UPDATE boards SET enabled = $2 WHERE id = $1", id, enabled)
		n = tag.RowsAffected()
		return err
	})
	return n > 0, err
}

// Queue counts the jobs per kind and state (finished ones of the last day only) and lists the newest failures.
func (o adminOps) Queue(ctx context.Context, now time.Time) (counts []web.QueueCount, failures []web.QueueFailure, err error) {
	err = db.InSystemTx(ctx, o.pool, func(tx pgx.Tx) error {
		rows, err := tx.Query(ctx, `SELECT kind, state::text, count(*) FROM river_job
			WHERE finalized_at IS NULL OR finalized_at > $1 GROUP BY 1, 2 ORDER BY 1, 2`, now.Add(-24*time.Hour))
		if err != nil {
			return err
		}
		counts, err = pgx.CollectRows(rows, func(r pgx.CollectableRow) (web.QueueCount, error) {
			var c web.QueueCount
			err := r.Scan(&c.Kind, &c.State, &c.Count)
			return c, err
		})
		if err != nil {
			return err
		}
		rows, err = tx.Query(ctx, `SELECT id, kind, state::text, attempt, coalesce(errors[array_length(errors, 1)]->>'error', ''),
			coalesce(finalized_at, attempted_at, created_at) FROM river_job
			WHERE state IN ('discarded', 'retryable') ORDER BY id DESC LIMIT 20`)
		if err != nil {
			return err
		}
		failures, err = pgx.CollectRows(rows, func(r pgx.CollectableRow) (web.QueueFailure, error) {
			var f web.QueueFailure
			err := r.Scan(&f.ID, &f.Kind, &f.State, &f.Attempt, &f.Error, &f.At)
			return f, err
		})
		return err
	})
	return counts, failures, err
}

// Retry puts a failed job back in the queue now.
func (o adminOps) Retry(ctx context.Context, id int64) error {
	_, err := o.queue.JobRetry(ctx, id)
	return err
}

// CrawlActivity lists what the crawl, watch, discover and slow queues run or hold and the progress of the runs under way (#755).
// A run without an update for hours is left out: its worker stopped.
func (o adminOps) CrawlActivity(ctx context.Context, now time.Time) (a web.CrawlActivity, err error) {
	err = db.InSystemTx(ctx, o.pool, func(tx pgx.Tx) error {
		rows, err := tx.Query(ctx, `SELECT kind, queue, state = 'running', coalesce(attempted_at, scheduled_at) FROM river_job
			WHERE queue = ANY($1) AND (state IN ('running', 'available') OR (state = 'scheduled' AND scheduled_at <= $2))
			ORDER BY state = 'running' DESC, priority, scheduled_at, id LIMIT 10`,
			[]string{queue.Crawl, queue.Watch, queue.Discover, queue.Slow}, now.Add(time.Minute))
		if err != nil {
			return err
		}
		if a.Jobs, err = pgx.CollectRows(rows, func(r pgx.CollectableRow) (web.CrawlJob, error) {
			var j web.CrawlJob
			err := r.Scan(&j.Kind, &j.Queue, &j.Running, &j.Since)
			return j, err
		}); err != nil {
			return err
		}
		rows, err = tx.Query(ctx, `SELECT progress FROM crawl_runs
			WHERE finished_at IS NULL AND progress IS NOT NULL AND started_at > $1 ORDER BY id DESC LIMIT 3`,
			now.Add(-3*time.Hour))
		if err != nil {
			return err
		}
		a.Runs, err = pgx.CollectRows(rows, func(r pgx.CollectableRow) (discovery.Progress, error) {
			var b []byte
			var p discovery.Progress
			if err := r.Scan(&b); err != nil {
				return p, err
			}
			return p, json.Unmarshal(b, &p)
		})
		if err != nil {
			return err
		}
		a.Lanes, err = crawlLanes(ctx, tx, a.Runs)
		return err
	})
	return a, err
}

// crawlLanes reports the Workday data centers with boards with IT jobs (#802): how many, the oldest read among them,
// and what the worker last reported of their request lanes (the newest run under way).
func crawlLanes(ctx context.Context, tx pgx.Tx, runs []discovery.Progress) ([]web.CrawlLane, error) {
	rows, err := tx.Query(ctx, `SELECT substring(lower(config->>'host') FROM '(wd[0-9]+)\.myworkday') AS lane, count(*),
			min(coalesce(watched_at, last_crawled_at)), count(*) FILTER (WHERE watched_at IS NULL AND last_crawled_at IS NULL)
		FROM boards
		WHERE enabled AND it_state = 'it' AND ats = 'workday' AND lower(config->>'host') ~ '(wd[0-9]+)\.myworkday'
		GROUP BY 1 ORDER BY 1`)
	if err != nil {
		return nil, err
	}
	reported := map[string]discovery.LaneState{}
	if len(runs) > 0 { // newest first
		for _, l := range runs[0].Lanes {
			reported[l.Lane] = l
		}
	}
	out, err := pgx.CollectRows(rows, func(r pgx.CollectableRow) (web.CrawlLane, error) {
		var l web.CrawlLane
		var oldest *time.Time
		var never int
		if err := r.Scan(&l.Lane, &l.Boards, &oldest, &never); err != nil {
			return l, err
		}
		if oldest != nil && never == 0 {
			l.Oldest = *oldest
		}
		st := reported[l.Lane]
		l.Requests, l.Checks, l.RestUntil, l.Browser = st.Requests, st.Checks, st.RestUntil, st.Browser
		return l, nil
	})
	return out, err
}

// FixedSources reports the sources of the last full crawl that are not registry boards (no "system:" prefix, and
// Apple by country): open jobs, the last time one was seen, the crawl's error. Without an open job or with an
// error first (#768).
func (o adminOps) FixedSources(ctx context.Context) (out []web.FixedSource, err error) {
	err = db.InSystemTx(ctx, o.pool, func(tx pgx.Tx) error {
		var names []string
		var errs []byte
		err := tx.QueryRow(ctx, `SELECT sources, coalesce(errors, '{}'::jsonb) FROM crawl_runs
			WHERE finished_at IS NOT NULL AND NOT watch ORDER BY id DESC LIMIT 1`).Scan(&names, &errs)
		if errors.Is(err, pgx.ErrNoRows) {
			return nil
		}
		if err != nil {
			return err
		}
		var codes map[string]string
		_ = json.Unmarshal(errs, &codes) // a malformed record only hides the codes
		var fixed []string
		for _, n := range names {
			if !strings.Contains(n, ":") || strings.HasPrefix(n, "apple:") {
				fixed = append(fixed, n)
			}
		}
		rows, err := tx.Query(ctx, `SELECT s, count(j.id) FILTER (WHERE j.status = 'open'), max(j.last_seen)
			FROM unnest($1::text[]) s LEFT JOIN jobs j ON j.source = s GROUP BY s`, fixed)
		if err != nil {
			return err
		}
		out, err = pgx.CollectRows(rows, func(r pgx.CollectableRow) (web.FixedSource, error) {
			var f web.FixedSource
			err := r.Scan(&f.Name, &f.Open, &f.LastSeen)
			f.Error = codes[f.Name]
			return f, err
		})
		return err
	})
	slices.SortFunc(out, func(a, b web.FixedSource) int {
		bad := func(f web.FixedSource) int {
			if f.Error != "" || f.Open == 0 {
				return 0
			}
			return 1
		}
		return cmp.Or(cmp.Compare(bad(a), bad(b)), cmp.Compare(a.Name, b.Name))
	})
	return out, err
}

// SourceCounts counts the boards per view of the sources page.
func (o adminOps) SourceCounts(ctx context.Context) (c web.SourceCounts, err error) {
	err = db.InSystemTx(ctx, o.pool, func(tx pgx.Tx) error {
		return tx.QueryRow(ctx, `SELECT count(*), count(*) FILTER (WHERE origin = 'admin'),
			count(*) FILTER (WHERE enabled AND it_state = 'it'), count(*) FILTER (WHERE enabled AND it_state = 'none'),
			count(*) FILTER (WHERE enabled AND it_state = 'unknown'), count(*) FILTER (WHERE enabled AND it_state = 'gone'),
			count(*) FILTER (WHERE enabled AND last_error IS NOT NULL AND last_error <> '' AND it_state <> 'gone'),
			count(*) FILTER (WHERE NOT enabled)
			FROM boards`).Scan(&c.All, &c.Catalog, &c.IT, &c.None, &c.Unknown, &c.Gone, &c.Failing, &c.Disabled)
	})
	return c, err
}
