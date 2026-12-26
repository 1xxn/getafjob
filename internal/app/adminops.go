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
	"github.com/1xxn/getafjob/internal/operator"
	"github.com/1xxn/getafjob/internal/platform/db"
	"github.com/1xxn/getafjob/internal/platform/queue"
	"github.com/1xxn/getafjob/internal/web"
)

// adminOps reads sources, the work in the background and the parts of the service for the console; all in system context.
type adminOps struct {
	pool  *pgxpool.Pool
	queue *queue.Client
}

var _ web.AdminOps = adminOps{}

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

// sourceViews are the conditions of the views; fixed fragments, values travel as parameters. A source that is gone
// has a view of its own and does not count as failing.
var sourceViews = map[string]string{
	web.SourcesActive:  "enabled AND it_state = 'it'",
	web.SourcesFailing: "enabled AND last_error IS NOT NULL AND last_error <> '' AND it_state <> 'gone'",
	web.SourcesOwn:     "origin = 'admin'",
	web.SourcesQuiet:   "enabled AND it_state = 'none'",
	web.SourcesNew:     "enabled AND it_state = 'unknown'",
	web.SourcesGone:    "enabled AND it_state = 'gone'",
	web.SourcesOff:     "NOT enabled",
	web.SourcesAll:     "true",
}

const sourceColumns = `id, ats, slug, company, enabled, greatest(last_crawled_at, nullif(watched_at, 'epoch'::timestamptz)), coalesce(last_error, ''),
	it_state, it_jobs, failures`

func scanSource(r pgx.CollectableRow) (web.SourceStat, error) {
	var s web.SourceStat
	err := r.Scan(&s.ID, &s.ATS, &s.Slug, &s.Company, &s.Enabled, &s.LastRead, &s.LastError, &s.State, &s.Jobs, &s.Failures)
	return s, err
}

// Sources lists the sources of a view by name, a page at a time.
func (o adminOps) Sources(ctx context.Context, f web.SourceFilter) (p web.SourcePage, err error) {
	where, args := []string{cmp.Or(sourceViews[f.View], "true")}, []any{}
	if q := strings.TrimSpace(f.Query); q != "" {
		args = append(args, "%"+strings.NewReplacer(`\`, `\\`, "%", `\%`, "_", `\_`).Replace(q)+"%")
		where = append(where, "(company ILIKE $1 OR slug ILIKE $1)")
	}
	if f.System != "" {
		args = append(args, f.System)
		where = append(where, "ats = $"+strconv.Itoa(len(args)))
	}
	limit, from := min(max(f.Limit, 1), 100), 0
	if n, err := strconv.Atoi(f.Cursor); err == nil {
		from = max(n, 0)
	}
	cond := strings.Join(where, " AND ")
	err = db.InSystemTx(ctx, o.pool, func(tx pgx.Tx) error {
		if err := tx.QueryRow(ctx, "SELECT count(*) FROM boards WHERE "+cond, args...).Scan(&p.Total); err != nil {
			return err
		}
		n := len(args)
		rows, err := tx.Query(ctx, "SELECT "+sourceColumns+" FROM boards WHERE "+cond+
			" ORDER BY lower(coalesce(nullif(company, ''), slug)), id LIMIT $"+strconv.Itoa(n+1)+" OFFSET $"+strconv.Itoa(n+2), append(args, limit, from)...)
		if err != nil {
			return err
		}
		p.Rows, err = pgx.CollectRows(rows, scanSource)
		return err
	})
	if from+len(p.Rows) < p.Total {
		p.Next = strconv.Itoa(from + len(p.Rows))
	}
	return p, err
}

// Source is one source with its last 30 days and its newest jobs.
func (o adminOps) Source(ctx context.Context, id int64, now time.Time) (d web.SourceDetail, ok bool, err error) {
	err = db.InSystemTx(ctx, o.pool, func(tx pgx.Tx) error {
		rows, err := tx.Query(ctx, "SELECT "+sourceColumns+" FROM boards WHERE id = $1", id)
		if err != nil {
			return err
		}
		if d.SourceStat, err = pgx.CollectExactlyOneRow(rows, scanSource); err != nil {
			return err
		}
		if err := tx.QueryRow(ctx, "SELECT origin = 'admin', created_at, new_at, next_check_at FROM boards WHERE id = $1", id).
			Scan(&d.Own, &d.Added, &d.LastNew, &d.NextCheck); err != nil {
			return err
		}
		if rows, err = tx.Query(ctx, "SELECT day, reads, failed, jobs, error FROM board_days WHERE board_id = $1 AND day > $2::date ORDER BY day", id, now.AddDate(0, 0, -30)); err != nil {
			return err
		}
		if d.Days, err = pgx.CollectRows(rows, pgx.RowToStructByPos[web.SourceDay]); err != nil {
			return err
		}
		rows, err = tx.Query(ctx, `SELECT id, title, first_seen, coalesce(location, '') FROM jobs
			WHERE source = $1 AND status = 'open' ORDER BY first_seen DESC LIMIT 6`, d.ATS+":"+d.Slug)
		if err != nil {
			return err
		}
		d.Newest, err = pgx.CollectRows(rows, pgx.RowToStructByPos[web.SourceJob])
		return err
	})
	if errors.Is(err, pgx.ErrNoRows) {
		return d, false, nil
	}
	return d, err == nil, err
}

// SourceCounts counts the sources per view.
func (o adminOps) SourceCounts(ctx context.Context) (map[string]int, error) {
	parts, dest := make([]string, len(web.SourceViews)), make([]any, len(web.SourceViews))
	counts := make([]int, len(web.SourceViews))
	for i, v := range web.SourceViews {
		parts[i], dest[i] = "count(*) FILTER (WHERE "+sourceViews[v]+")", &counts[i]
	}
	err := db.InSystemTx(ctx, o.pool, func(tx pgx.Tx) error {
		return tx.QueryRow(ctx, "SELECT "+strings.Join(parts, ", ")+" FROM boards").Scan(dest...)
	})
	out := make(map[string]int, len(counts))
	for i, v := range web.SourceViews {
		out[v] = counts[i]
	}
	return out, err
}

// Systems lists the job systems of all sources.
func (o adminOps) Systems(ctx context.Context) (list []string, err error) {
	err = db.InSystemTx(ctx, o.pool, func(tx pgx.Tx) error {
		rows, err := tx.Query(ctx, "SELECT DISTINCT ats FROM boards ORDER BY 1")
		if err != nil {
			return err
		}
		list, err = pgx.CollectRows(rows, pgx.RowTo[string])
		return err
	})
	return list, err
}

// ReadNext makes a source the longest unread one, so the next pass begins with it; false when there is none that is
// switched on.
func (o adminOps) ReadNext(ctx context.Context, id int64, now time.Time) (bool, error) {
	var n int64
	err := db.InSystemTx(ctx, o.pool, func(tx pgx.Tx) error {
		tag, err := tx.Exec(ctx, "UPDATE boards SET watched_at = 'epoch', next_check_at = $2 WHERE id = $1 AND enabled", id, now)
		n = tag.RowsAffected()
		return err
	})
	return n > 0, err
}

// Work counts what waits, runs and was finished or given up in the last day, by kind.
func (o adminOps) Work(ctx context.Context, now time.Time) (list []web.Work, err error) {
	err = db.InSystemTx(ctx, o.pool, func(tx pgx.Tx) error {
		rows, err := tx.Query(ctx, `SELECT kind,
				count(*) FILTER (WHERE state = 'available' OR (state IN ('scheduled', 'retryable') AND scheduled_at <= $1)),
				count(*) FILTER (WHERE state = 'running'),
				count(*) FILTER (WHERE state IN ('scheduled', 'retryable') AND scheduled_at > $1),
				count(*) FILTER (WHERE state = 'discarded'),
				count(*) FILTER (WHERE state = 'completed'),
				min(scheduled_at) FILTER (WHERE state = 'available' OR (state IN ('scheduled', 'retryable') AND scheduled_at <= $1))
			FROM river_job WHERE finalized_at IS NULL OR finalized_at > $2 GROUP BY 1 ORDER BY 1`, now, now.Add(-24*time.Hour))
		if err != nil {
			return err
		}
		list, err = pgx.CollectRows(rows, func(r pgx.CollectableRow) (web.Work, error) {
			var w web.Work
			var oldest *time.Time
			err := r.Scan(&w.Kind, &w.Waiting, &w.Running, &w.Later, &w.Failed, &w.Done, &oldest)
			if oldest != nil {
				w.Oldest = *oldest
			}
			return w, err
		})
		return err
	})
	return list, err
}

// Failures lists the work that was given up or is tried again, newest first.
func (o adminOps) Failures(ctx context.Context, limit int) (list []web.WorkFailure, err error) {
	err = db.InSystemTx(ctx, o.pool, func(tx pgx.Tx) error {
		rows, err := tx.Query(ctx, `SELECT id, kind, state = 'discarded', attempt, coalesce(errors[array_length(errors, 1)]->>'error', ''),
			coalesce(finalized_at, attempted_at, created_at) FROM river_job
			WHERE state IN ('discarded', 'retryable') ORDER BY state = 'discarded' DESC, id DESC LIMIT $1`, limit)
		if err != nil {
			return err
		}
		list, err = pgx.CollectRows(rows, pgx.RowToStructByPos[web.WorkFailure])
		return err
	})
	return list, err
}

// PlanNow plans the next applications of everybody.
func (o adminOps) PlanNow(ctx context.Context) error {
	_, err := o.queue.Insert(ctx, PlanRoundArgs{}, nil)
	return err
}

// Parts counts the open connections to the database by role: a role that runs has at least one.
func (o adminOps) Parts(ctx context.Context) (map[string]int, error) {
	out := map[string]int{}
	err := db.InSystemTx(ctx, o.pool, func(tx pgx.Tx) error {
		rows, err := tx.Query(ctx, "SELECT substr(application_name, 10), count(*) FROM pg_stat_activity WHERE datname = current_database() AND application_name LIKE 'getafjob-%' GROUP BY 1")
		if err != nil {
			return err
		}
		var name string
		var n int
		_, err = pgx.ForEachRow(rows, []any{&name, &n}, func() error { out[name] = n; return nil })
		return err
	})
	return out, err
}

// Load is what the runs of the last seven days took.
func (o adminOps) Load(ctx context.Context, now time.Time) (l web.RunLoad, err error) {
	var seconds float64
	err = db.InSystemTx(ctx, o.pool, func(tx pgx.Tx) error {
		return tx.QueryRow(ctx, `SELECT count(*), coalesce(avg(extract(epoch FROM finished_at - leased_at)), 0)::float8, count(DISTINCT user_id)
			FROM runs WHERE finished_at IS NOT NULL AND leased_at > $1`, now.AddDate(0, 0, -7)).Scan(&l.Runs, &seconds, &l.Customers)
	})
	l.Average = time.Duration(seconds * float64(time.Second))
	return l, err
}

// jobFigures counts what the search brings, per day. How many jobs are open and which sources can be read is known only
// of now, so past days keep what was counted then.
func jobFigures(pool *pgxpool.Pool) operator.FigureSource {
	return func(ctx context.Context, from, to time.Time) (map[string]int, error) {
		out := map[string]int{}
		err := db.InSystemTx(ctx, pool, func(tx pgx.Tx) error {
			var found, timed int
			var delay float64
			if err := tx.QueryRow(ctx, `SELECT count(*), count(*) FILTER (WHERE found_by IS NOT NULL AND posted_at >= $1::timestamptz - interval '7 days'),
					coalesce(percentile_cont(0.5) WITHIN GROUP (ORDER BY greatest(extract(epoch FROM first_seen - posted_at), 0) / 60)
						FILTER (WHERE found_by IS NOT NULL AND posted_at >= $1::timestamptz - interval '7 days'), 0)::float8
				FROM jobs WHERE first_seen >= $1 AND first_seen < $2`, from, to).Scan(&found, &timed, &delay); err != nil {
				return err
			}
			out[operator.FigureJobsNew] = found
			if timed > 0 {
				out[operator.FigureJobsDelay] = int(delay)
			}
			if now := time.Now(); now.Before(from) || !now.Before(to) {
				return nil
			}
			var open, read, failing int
			if err := tx.QueryRow(ctx, "SELECT count(*) FROM jobs WHERE status = 'open'").Scan(&open); err != nil {
				return err
			}
			if err := tx.QueryRow(ctx, "SELECT count(*), count(*) FILTER (WHERE coalesce(last_error, '') <> '') FROM boards WHERE enabled AND it_state = 'it'").Scan(&read, &failing); err != nil {
				return err
			}
			out[operator.FigureJobsOpen] = open
			if read > 0 {
				out[operator.FigureSourcesOK] = (100*(read-failing) + read/2) / read
			}
			return nil
		})
		return out, err
	}
}
