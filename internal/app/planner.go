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

// PlanArgs starts the next applications of one user after something changed for them.
type PlanArgs struct {
	UserID uuid.UUID `json:"user_id"`
	// Answered: the user gave an answer or changed what answers rest on, so waiting applications may go on.
	Answered bool `json:"answered,omitempty"`
}

// PlanRoundArgs looks at everybody: it starts due retries and spreads the users over the time until the next round.
type PlanRoundArgs struct{}

// PlanSlotArgs plans for the users of one slot of a round, by the hash of their ID.
type PlanSlotArgs struct {
	Slot int `json:"slot"`
	Of   int `json:"of"`
}

// Kind implements river.JobArgs.
func (PlanArgs) Kind() string { return "application_plan" }

// Kind implements river.JobArgs.
func (PlanRoundArgs) Kind() string { return "application_plan_round" }

// Kind implements river.JobArgs.
func (PlanSlotArgs) Kind() string { return "application_plan_slot" }

// planOnce: the same plan never waits twice, so a slow database gets no pile of rounds.
var planOnce = river.UniqueOpts{ByArgs: true, ByState: []rivertype.JobState{rivertype.JobStateAvailable, rivertype.JobStatePending,
	rivertype.JobStateRunning, rivertype.JobStateRetryable, rivertype.JobStateScheduled}}

// InsertOpts: at most one run per user waits or runs. Somebody may be watching, so it goes before the round.
func (PlanArgs) InsertOpts() river.InsertOpts {
	return river.InsertOpts{Queue: queue.Plan, MaxAttempts: 3, UniqueOpts: planOnce}
}

// InsertOpts: at most one round waits or runs.
func (PlanRoundArgs) InsertOpts() river.InsertOpts {
	return river.InsertOpts{Queue: queue.Plan, MaxAttempts: 3, Priority: 2, UniqueOpts: planOnce}
}

// InsertOpts: a slot that has not had its turn when the next round comes is not queued again.
func (PlanSlotArgs) InsertOpts() river.InsertOpts {
	return river.InsertOpts{Queue: queue.Plan, MaxAttempts: 1, Priority: 3, UniqueOpts: planOnce}
}

const (
	planEvery   = 5 * time.Minute // a round
	planSpread  = 4 * time.Minute // of it, over which the slots start
	planPerSlot = 25              // users
	planTimeout = time.Minute     // for one user
	// ratingWait is how long a user's plan waits before it looks again whether their jobs are rated.
	ratingWait = 2 * time.Second
)

// userPlanner plans for users, each on their own.
type userPlanner struct {
	svc    *application.Service
	desk   *answerDesk
	forms  *foresight.Service                                        // nil: forms are not checked first
	rating func(ctx context.Context, userID uuid.UUID) (bool, error) // nil: ratings are never on their way
	logger *slog.Logger
}

// user gives waiting applications their place in the plan and chooses the next ones.
func (p *userPlanner) user(ctx context.Context, u uuid.UUID) (planned int, err error) {
	ctx, cancel := context.WithTimeout(ctx, planTimeout)
	defer cancel()
	if _, err := p.svc.GivePlaces(ctx, u); err != nil {
		return 0, err
	}
	p.check(ctx, u)
	st, err := p.svc.PlanFor(ctx, u)
	return st.JobsPlanned, err
}

type planWorker struct {
	river.WorkerDefaults[PlanArgs]
	*userPlanner
}

func (w *planWorker) Timeout(*river.Job[PlanArgs]) time.Duration { return 2 * planTimeout }

func (w *planWorker) Work(ctx context.Context, job *river.Job[PlanArgs]) error {
	u, again := job.Args.UserID, 0
	var err error
	if job.Args.Answered && w.desk != nil {
		again, err = w.desk.Continue(ctx, u)
	}
	if w.rating != nil && err == nil {
		if busy, err := w.rating(ctx, u); err != nil || busy {
			return cmp.Or(err, river.JobSnooze(ratingWait))
		}
	}
	if c, cerr := river.ClientFromContextSafely[pgx.Tx](ctx); cerr == nil { // new wishes bring jobs with forms nobody has read
		_, _ = c.Insert(ctx, FormsArgs{}, nil)
	}
	planned, planErr := w.user(ctx, u)
	if planned > 0 || again > 0 {
		w.logger.InfoContext(ctx, "planner finished", "planned", planned, "continued", again)
	}
	return errors.Join(err, planErr)
}

type planRoundWorker struct {
	river.WorkerDefaults[PlanRoundArgs]
	svc    *application.Service
	insert func(ctx context.Context, slots []river.InsertManyParams) error
	logger *slog.Logger
}

func (w *planRoundWorker) Work(ctx context.Context, _ *river.Job[PlanRoundArgs]) error {
	again, err := w.svc.RetryDue(ctx)
	if again > 0 {
		w.logger.InfoContext(ctx, "stopped applications tried again", "count", again)
	}
	users, uerr := w.svc.PlanUsers(ctx, 0, 1)
	if uerr != nil || len(users) == 0 {
		return errors.Join(err, uerr)
	}
	return errors.Join(err, w.insert(ctx, planSlots(len(users), time.Now())))
}

// planSlots spreads n users over the time of a round, in slots of about planPerSlot.
func planSlots(n int, now time.Time) []river.InsertManyParams {
	of := (n + planPerSlot - 1) / planPerSlot
	out := make([]river.InsertManyParams, of)
	for i := range out {
		opts := PlanSlotArgs{}.InsertOpts()
		opts.ScheduledAt = now.Add(planSpread * time.Duration(i) / time.Duration(of))
		out[i] = river.InsertManyParams{Args: PlanSlotArgs{Slot: i, Of: of}, InsertOpts: &opts}
	}
	return out
}

// insertSlots queues the slots with the client of the job.
func insertSlots(ctx context.Context, slots []river.InsertManyParams) error {
	_, err := river.ClientFromContext[pgx.Tx](ctx).InsertMany(ctx, slots)
	return err
}

type planSlotWorker struct {
	river.WorkerDefaults[PlanSlotArgs]
	*userPlanner
}

func (w *planSlotWorker) Timeout(*river.Job[PlanSlotArgs]) time.Duration { return 15 * time.Minute }

// Work plans for one user after the other. Whoever fails is logged and gets their turn in the next round.
func (w *planSlotWorker) Work(ctx context.Context, job *river.Job[PlanSlotArgs]) error {
	users, err := w.svc.PlanUsers(ctx, job.Args.Slot, max(job.Args.Of, 1))
	if err != nil {
		return err
	}
	planned := 0
	for _, u := range users {
		n, err := w.user(ctx, u)
		if ctx.Err() != nil {
			return ctx.Err()
		}
		if planned += n; err != nil {
			w.logger.ErrorContext(ctx, "user not planned", "user", u, "err", err)
		}
	}
	if planned > 0 {
		w.logger.InfoContext(ctx, "planner finished", "slot", job.Args.Slot, "users", len(users), "planned", planned)
	}
	return nil
}

// check looks at the known forms of the user's jobs again where something changed. Without it a form counts as unknown.
func (p *userPlanner) check(ctx context.Context, u uuid.UUID) {
	if p.forms == nil {
		return
	}
	if n, err := p.forms.Refresh(ctx, u); err != nil {
		p.logger.WarnContext(ctx, "forms not checked", "checked", n, "err", err)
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

// adminPlan queues a planning round now; the worker runs it.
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
	if _, err := ins.Insert(ctx, PlanRoundArgs{}, nil); err != nil {
		_, _ = fmt.Fprintln(env.Stderr, err)
		return ExitError
	}
	_, _ = fmt.Fprintln(env.Stdout, "planning queued")
	return ExitOK
}
