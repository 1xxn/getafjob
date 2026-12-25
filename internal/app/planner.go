package app

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"log/slog"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/riverqueue/river"
	"github.com/riverqueue/river/rivertype"

	"github.com/1xxn/getafjob/internal/application"
	"github.com/1xxn/getafjob/internal/foresight"
	"github.com/1xxn/getafjob/internal/platform/config"
	"github.com/1xxn/getafjob/internal/platform/db"
	"github.com/1xxn/getafjob/internal/platform/queue"
)

// PlanArgs starts the next applications: due retries and new matches of every user whose autopilot is on, or of one
// user after something changed for them.
type PlanArgs struct {
	UserID uuid.UUID `json:"user_id,omitzero"`
	// Answered: the user gave an answer or changed what answers rest on, so waiting applications may go on.
	Answered bool `json:"answered,omitempty"`
}

// Kind implements river.JobArgs.
func (PlanArgs) Kind() string { return "application_plan" }

// InsertOpts: at most one planner run waits or runs, per user one more.
func (PlanArgs) InsertOpts() river.InsertOpts {
	return river.InsertOpts{Queue: queue.Apply, MaxAttempts: 3, UniqueOpts: river.UniqueOpts{ByArgs: true,
		ByState: []rivertype.JobState{rivertype.JobStateAvailable, rivertype.JobStatePending, rivertype.JobStateRunning,
			rivertype.JobStateRetryable, rivertype.JobStateScheduled}}}
}

type planWorker struct {
	river.WorkerDefaults[PlanArgs]
	svc    *application.Service
	desk   *answerDesk
	forms  *foresight.Service                                        // nil: forms are not checked first
	rating func(ctx context.Context, userID uuid.UUID) (bool, error) // nil: ratings are never on their way
	logger *slog.Logger
}

// ratingWait is how long a user's plan waits before it looks again whether their jobs are rated.
const ratingWait = 2 * time.Second

func (w *planWorker) Timeout(*river.Job[PlanArgs]) time.Duration { return 15 * time.Minute }

func (w *planWorker) Work(ctx context.Context, job *river.Job[PlanArgs]) error {
	var st application.PlanStats
	var again int
	var err, planErr error
	if u := job.Args.UserID; u != uuid.Nil {
		if job.Args.Answered && w.desk != nil {
			again, err = w.desk.Continue(ctx, u)
		}
		if w.rating != nil && err == nil {
			if busy, err := w.rating(ctx, u); err != nil || busy {
				return cmp.Or(err, river.JobSnooze(ratingWait))
			}
		}
		w.check(ctx, u)
		if c, cerr := river.ClientFromContextSafely[pgx.Tx](ctx); cerr == nil { // new wishes bring jobs with forms nobody has read
			_, _ = c.Insert(ctx, FormsArgs{}, nil)
		}
		st, planErr = w.svc.PlanFor(ctx, u)
	} else {
		again, err = w.svc.RetryDue(ctx)
		var users []uuid.UUID
		if users, planErr = w.svc.PlanUsers(ctx); planErr == nil {
			w.check(ctx, users...)
			st, planErr = w.svc.PlanFor(ctx, users...)
		}
	}
	if st.JobsPlanned > 0 || again > 0 {
		w.logger.InfoContext(ctx, "planner finished", "users", st.UsersEligible, "planned", st.JobsPlanned, "continued", again)
	}
	return errors.Join(err, planErr)
}

// check looks at the known forms of the users' jobs again where something changed. Without it a form counts as unknown.
func (w *planWorker) check(ctx context.Context, users ...uuid.UUID) {
	if w.forms == nil {
		return
	}
	for _, u := range users {
		if n, err := w.forms.Refresh(ctx, u); err != nil {
			w.logger.WarnContext(ctx, "forms not checked", "checked", n, "err", err)
		}
	}
}

// planNext queues planner runs for one user. A failed insert is only logged: the periodic run catches up.
type planNext struct {
	ins    *river.Client[pgx.Tx]
	logger *slog.Logger
}

// Ended plans the user's next applications after a run.
func (p planNext) Ended(ctx context.Context, userID uuid.UUID) {
	p.insert(ctx, PlanArgs{UserID: userID})
}

// Answered also continues applications that waited for an answer.
func (p planNext) Answered(ctx context.Context, userID uuid.UUID) {
	p.insert(ctx, PlanArgs{UserID: userID, Answered: true})
}

func (p planNext) insert(ctx context.Context, args PlanArgs) {
	if _, err := p.ins.Insert(context.WithoutCancel(ctx), args, nil); err != nil {
		p.logger.WarnContext(ctx, "planner not queued", "err", err)
	}
}

// adminPlan queues a plan run now; the worker runs it.
func adminPlan(ctx context.Context, args []string, env Env) int {
	if len(args) != 0 {
		_, _ = fmt.Fprintln(env.Stderr, "usage: getafjob admin plan")
		return ExitUsage
	}
	cfg, err := config.Load(env.Config)
	if err != nil {
		_, _ = fmt.Fprintf(env.Stderr, "configuration error:\n%v\n", err)
		return ExitUsage
	}
	pool, err := db.Open(ctx, cfg.DatabaseURL, cfg.DatabasePassword, "getafjob-admin")
	if err != nil {
		_, _ = fmt.Fprintln(env.Stderr, err)
		return ExitError
	}
	defer pool.Close()
	ins, err := queue.NewInserter(pool, nil)
	if err != nil {
		_, _ = fmt.Fprintln(env.Stderr, err)
		return ExitError
	}
	if _, err := ins.Insert(ctx, PlanArgs{}, nil); err != nil {
		_, _ = fmt.Fprintln(env.Stderr, err)
		return ExitError
	}
	_, _ = fmt.Fprintln(env.Stdout, "planning queued")
	return ExitOK
}
