// Package queue sets up River, the job queue in PostgreSQL (ADR 0005): its schema, the queues and the client.
package queue

import (
	"context"
	"fmt"
	"log/slog"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/riverqueue/river"
	"github.com/riverqueue/river/riverdriver/riverpgxv5"
	"github.com/riverqueue/river/rivermigrate"
	"github.com/riverqueue/river/rivertype"
)

// Queues.
const (
	Crawl = "crawl" // one crawl at a time
	Watch = "watch" // one watch pass at a time, beside a crawl (ADR 0039)
	// Discover runs the index read and the career site search beside the backlog reads: they ask other sites. Never
	// beside a crawl.
	Discover = "discover"
	// Slow runs the backlog reads of the systems with a long request gap beside the others (discovery.SlowOnly).
	Slow  = "slow"
	Apply = "apply"
	Plan  = "plan" // chooses the next applications: a round over all users must not hold up what watches the runs
	Mail  = "mail"
	Post  = "post" // mails of the applications: a code must not wait behind a mailbox that does not answer
)

// Client is the River client used by the worker (and, for inserts only, by serve).
type Client = river.Client[pgx.Tx]

// Migrate brings River's tables up to date (role migrate, database owner). It returns the applied versions.
func Migrate(ctx context.Context, pool *pgxpool.Pool) ([]int, error) {
	m, err := rivermigrate.New(riverpgxv5.New(pool), nil)
	if err != nil {
		return nil, err
	}
	res, err := m.Migrate(ctx, rivermigrate.DirectionUp, nil)
	if err != nil {
		return nil, fmt.Errorf("river migrations: %w", err)
	}
	out := make([]int, 0, len(res.Versions))
	for _, v := range res.Versions {
		out = append(out, v.Version)
	}
	return out, nil
}

// Options configure a working client.
type Options struct {
	Workers  *river.Workers
	Periodic []*river.PeriodicJob
	Logger   *slog.Logger
	// Paused, when set and true, cancels every job before it runs (maintenance mode, #518): nothing started
	// meanwhile runs later on its own; periodic jobs come again at their next time.
	Paused func(ctx context.Context) bool
	// Failed hears of every job that ended with an error or a panic; nil: nobody.
	Failed func(ctx context.Context, kind string, err error)
}

// NewWorker returns a client that works the queues; start it with Start and stop it with Stop.
func NewWorker(pool *pgxpool.Pool, o Options) (*Client, error) {
	t, err := newTelemetry()
	if err != nil {
		return nil, err
	}
	if err := RegisterDepth(pool); err != nil {
		return nil, err
	}
	mw := []rivertype.Middleware{t}
	if o.Failed != nil {
		mw = append(mw, &failures{tell: o.Failed})
	}
	if o.Paused != nil {
		mw = append(mw, &pause{paused: o.Paused})
	}
	return river.NewClient(riverpgxv5.New(pool), &river.Config{
		Middleware: mw,
		Queues: map[string]river.QueueConfig{
			river.QueueDefault: {MaxWorkers: 4},
			Crawl:              {MaxWorkers: 1},
			Watch:              {MaxWorkers: 1},
			Discover:           {MaxWorkers: 1},
			Slow:               {MaxWorkers: 1},
			Apply:              {MaxWorkers: 2},
			Plan:               {MaxWorkers: 4},
			Mail:               {MaxWorkers: 2},
			Post:               {MaxWorkers: 4},
		},
		Workers:      o.Workers,
		PeriodicJobs: o.Periodic,
		Logger:       o.Logger,
	})
}

// NewInserter returns a client that only inserts jobs (serve, admin).
func NewInserter(pool *pgxpool.Pool, logger *slog.Logger) (*Client, error) {
	return river.NewClient(riverpgxv5.New(pool), &river.Config{Logger: logger})
}
