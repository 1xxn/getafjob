package app

import (
	"cmp"
	"context"
	"log/slog"
	"slices"
	"sync/atomic"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/riverqueue/river"
	"github.com/riverqueue/river/rivertype"

	"github.com/1xxn/getafjob/internal/discovery"
	"github.com/1xxn/getafjob/internal/discovery/adapters/sources"
	"github.com/1xxn/getafjob/internal/platform/queue"
)

// WatchArgs starts a watch pass (ADR 0039): between full crawls it looks for new postings only.
type WatchArgs struct{}

// Kind implements river.JobArgs.
func (WatchArgs) Kind() string { return "watch" }

// InsertOpts puts passes on their own queue, beside the crawl; at most one waits or runs, and a failed pass is not
// repeated: the next one comes within minutes.
func (WatchArgs) InsertOpts() river.InsertOpts {
	return river.InsertOpts{Queue: queue.Watch, MaxAttempts: 1, UniqueOpts: river.UniqueOpts{
		ByState: []rivertype.JobState{rivertype.JobStateAvailable, rivertype.JobStatePending, rivertype.JobStateRunning,
			rivertype.JobStateRetryable, rivertype.JobStateScheduled}}}
}

// watchQueries is how many of the users' searches one pass asks LinkedIn for, in turns, so a pass stays a few dozen
// requests however many searches there are.
const watchQueries = 3

// watchWorker runs the watch passes.
type watchWorker struct {
	river.WorkerDefaults[WatchArgs]
	svc     *discovery.Service
	boards  discovery.Watchlist
	client  *sources.Client
	terms   func(context.Context) (searchTerms, error)
	portals []string
	// crawled reports whether a crawl has finished before; until then a pass does nothing (ADR 0028).
	crawled func(context.Context) (bool, error)
	logger  *slog.Logger
	pass    atomic.Uint64
}

// Timeout bounds one pass: reading and details have their budgets, the rest is the index.
func (w *watchWorker) Timeout(*river.Job[WatchArgs]) time.Duration { return 15 * time.Minute }

func (w *watchWorker) Work(ctx context.Context, _ *river.Job[WatchArgs]) error {
	if done, err := w.crawled(ctx); err != nil || !done {
		return err
	}
	terms, err := w.terms(ctx)
	if err != nil {
		return err
	}
	latest, err := w.boards.LatestJobID(ctx)
	if err != nil {
		return err
	}
	list, err := w.boards.WatchBoards(ctx, time.Now(), discovery.MaxWatchBoards)
	if err != nil {
		return err
	}
	srcs, boards := boardSources(ctx, w.client, list, w.logger)
	srcs = append(watchSearches(w.client, terms, w.portals, w.pass.Add(1)-1), srcs...)
	rep, err := w.svc.Watch(ctx, srcs)
	if err != nil {
		return err
	}
	if err := w.boards.SaveWatched(ctx, watchStates(boards, rep), time.Now()); err != nil {
		return err
	}
	added := rep.Stats.Changes[discovery.ChangeNew]
	w.logger.InfoContext(ctx, "watch pass finished", "run", rep.RunID, "sources", len(srcs), "boards", len(boards),
		"new", added, "not_modified", rep.Stats.NotModified, "closed", rep.Stats.Closed, "details", rep.Stats.Details,
		"failed_sources", len(rep.Errors))
	if added == 0 {
		return nil
	}
	// Only the new jobs are rated, so they reach the lists within seconds (ADR 0039).
	if c, err := river.ClientFromContextSafely[pgx.Tx](ctx); err == nil {
		if _, err := c.Insert(ctx, MatchArgs{AfterJob: latest}, nil); err != nil {
			w.logger.WarnContext(ctx, "matching not queued", "err", err)
		}
	}
	return nil
}

// watchSearches are the searches of a pass: the Bundesagentur's IT jobs of the last day, and the newest LinkedIn
// jobs of the last day for some of the users' searches, in turns by pass.
func watchSearches(c *sources.Client, terms searchTerms, portals []string, pass uint64) []discovery.Source {
	ba := sources.NewArbeitsagentur(c, nil, nil)
	ba.Fields, ba.Days, ba.FieldPages = sources.ITFields, 1, 10
	out := []discovery.Source{ba}
	if len(terms.Queries) > 0 && slices.Contains(portals, "linkedin") {
		li := sources.NewLinkedIn(c, inTurn(terms.Queries, watchQueries, pass), "Germany")
		li.Locations = []string{"Germany", "Austria", "Switzerland"}
		li.Remote = []string{"European Union"}
		li.Days, li.MaxPages, li.Budget = 1, 2, discovery.WatchBudget-time.Minute
		out = append(out, li)
	}
	return out
}

// inTurn returns the n entries of list that pass k reads, so consecutive passes go through the whole list.
func inTurn(list []string, n int, k uint64) []string {
	if len(list) <= n {
		return list
	}
	out := make([]string, n)
	start := int(k * uint64(n) % uint64(len(list))) //nolint:gosec // bounded by len(list)
	for i := range out {
		out[i] = list[(start+i)%len(list)]
	}
	return out
}

// watchStates is what a pass leaves on the boards it read; a board the budget cut off or that had no turn (its lane
// was busy or rested after a bot check, #802) was not read and comes up first in the next pass.
func watchStates(boards map[string]discovery.Board, rep discovery.Report) []discovery.BoardState {
	out := make([]discovery.BoardState, 0, len(boards))
	for name, b := range boards {
		if e := rep.Errors[name]; e == "timeout" || discovery.Deferred(e) {
			continue
		}
		out = append(out, discovery.BoardState{ID: b.ID, Error: rep.Errors[name], Validators: rep.Validators[name],
			Memo: rep.Memos[name], New: rep.Outcomes[name].New > 0})
	}
	slices.SortFunc(out, func(a, b discovery.BoardState) int { return cmp.Compare(a.ID, b.ID) })
	return out
}
