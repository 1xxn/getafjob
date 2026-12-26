package app

import (
	"cmp"
	"context"
	"errors"
	"log/slog"
	"slices"
	"sync/atomic"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/riverqueue/river"
	"github.com/riverqueue/river/rivertype"
	"go.opentelemetry.io/contrib/instrumentation/net/http/otelhttp"
	"go.opentelemetry.io/otel/propagation"

	"github.com/1xxn/getafjob/internal/application"
	applicationstore "github.com/1xxn/getafjob/internal/application/adapters/pgstore"
	"github.com/1xxn/getafjob/internal/discovery"
	"github.com/1xxn/getafjob/internal/discovery/adapters/sources"
	"github.com/1xxn/getafjob/internal/operator"
	"github.com/1xxn/getafjob/internal/platform/config"
	"github.com/1xxn/getafjob/internal/platform/events"
	"github.com/1xxn/getafjob/internal/platform/netguard"
	"github.com/1xxn/getafjob/internal/platform/queue"
	"github.com/1xxn/getafjob/internal/privacy"
)

// CrawlArgs starts a crawl of all sources. Manual crawls (admin crawl) are unique apart from scheduled ones, so one
// can wait while a scheduled crawl runs.
type CrawlArgs struct {
	Manual bool `json:"manual,omitempty"`
}

// Kind implements river.JobArgs.
func (CrawlArgs) Kind() string { return "crawl" }

// InsertOpts puts crawls on their own queue (one runs at a time); per kind of trigger at most one waits or runs.
func (CrawlArgs) InsertOpts() river.InsertOpts {
	return river.InsertOpts{Queue: queue.Crawl, MaxAttempts: 3, UniqueOpts: river.UniqueOpts{ByArgs: true,
		ByState: []rivertype.JobState{rivertype.JobStateAvailable, rivertype.JobStatePending, rivertype.JobStateRunning,
			rivertype.JobStateRetryable, rivertype.JobStateScheduled}}}
}

// CrawlDueArgs checks whether the scheduled crawl is due (#800): the interval counts from the start of the last
// crawl, so restarts and deploys do not push it back as a periodic job of its own would.
type CrawlDueArgs struct{}

// Kind implements river.JobArgs.
func (CrawlDueArgs) Kind() string { return "crawl_due" }

// InsertOpts: at most one check waits or runs.
func (CrawlDueArgs) InsertOpts() river.InsertOpts {
	return river.InsertOpts{MaxAttempts: 3, UniqueOpts: river.UniqueOpts{ByState: []rivertype.JobState{
		rivertype.JobStateAvailable, rivertype.JobStatePending, rivertype.JobStateRunning, rivertype.JobStateRetryable,
		rivertype.JobStateScheduled}}}
}

// crawlDueWorker queues a scheduled crawl once interval has passed since the last crawl started. The first crawl
// starts as soon as a user says what they look for. While a crawl waits or runs it does nothing.
type crawlDueWorker struct {
	river.WorkerDefaults[CrawlDueArgs]
	interval time.Duration
	last     func(context.Context) (time.Time, bool, error)
	wanted   func(context.Context) (bool, error) // whether a user looks for anything yet
	busy     func(context.Context) (bool, error)
	insert   func(context.Context, river.JobArgs) error // nil: the client of the job
	now      func() time.Time
}

func (w *crawlDueWorker) Work(ctx context.Context, _ *river.Job[CrawlDueArgs]) error {
	at, ok, err := w.last(ctx)
	if err != nil {
		return err
	}
	if !ok {
		if want, err := w.wanted(ctx); err != nil || !want {
			return err
		}
	} else if w.now().Sub(at) < w.interval {
		return nil
	}
	if busy, err := w.busy(ctx); err != nil || busy {
		return err
	}
	if w.insert != nil {
		return w.insert(ctx, CrawlArgs{})
	}
	c, err := river.ClientFromContextSafely[pgx.Tx](ctx)
	if err != nil {
		return err
	}
	_, err = c.Insert(ctx, CrawlArgs{}, nil)
	return err
}

// crawlWorker runs a crawl over the built-in sources and every enabled board.
type crawlWorker struct {
	river.WorkerDefaults[CrawlArgs]
	svc     *discovery.Service
	boards  discovery.Registry
	states  discovery.BoardStates
	client  *sources.Client
	terms   func(context.Context) (searchTerms, error)
	logger  *slog.Logger
	timeout time.Duration
	metrics *crawlMetrics
	notify  notifier
	// portals are the job portals whose public search the crawl reads (settings source.*).
	portals func(context.Context) []string
	// catalog receives the built-in board catalog before the first crawl of the process (#694).
	catalog discovery.Boards
	// latest returns the newest job of the index: the jobs after it are new to the users (#717); nil: none.
	latest   func(context.Context) (int64, error)
	imported atomic.Bool
}

// notifier tells open pages about progress (crawl, rating); uuid.Nil reaches every user.
type notifier func(ctx context.Context, topic, event string, user uuid.UUID)

// pageNotifier sends progress over the event channel; a failure only costs a live refresh, so it is logged.
func pageNotifier(pool *pgxpool.Pool, logger *slog.Logger) notifier {
	return func(ctx context.Context, topic, event string, user uuid.UUID) {
		if err := events.Notify(context.WithoutCancel(ctx), pool, topic, event, user); err != nil {
			logger.WarnContext(ctx, "page event not sent", "topic", topic, "err", err)
		}
	}
}

// Timeout bounds one crawl (a crawl with detail requests takes minutes, not hours).
func (w *crawlWorker) Timeout(*river.Job[CrawlArgs]) time.Duration { return w.timeout }

func (w *crawlWorker) Work(ctx context.Context, _ *river.Job[CrawlArgs]) error {
	start := time.Now()
	if w.notify != nil {
		w.notify(ctx, events.TopicCrawl, "started", uuid.Nil)
		defer w.notify(ctx, events.TopicCrawl, "finished", uuid.Nil)
	}
	if w.catalog != nil && !w.imported.Load() {
		// A failed import only leaves the boards as they were; the next crawl tries again.
		if added, updated, err := importCatalog(ctx, w.catalog); err != nil {
			w.logger.WarnContext(ctx, "board catalog not imported", "err", err)
		} else {
			w.imported.Store(true)
			w.logger.InfoContext(ctx, "board catalog imported", "added", added, "updated", updated)
		}
	}
	terms, err := w.terms(ctx)
	if err != nil {
		return err
	}
	terms.Queries = inTurn(terms.Queries, crawlQueries, uint64(start.Unix()/int64(time.Hour/time.Second))) //nolint:gosec // after 1970
	srcs, boards, err := crawlSources(ctx, w.client, w.boards, terms, w.portals(ctx), w.logger)
	if err != nil {
		return err
	}
	var before int64
	if w.latest != nil {
		if before, err = w.latest(ctx); err != nil {
			return err
		}
	}
	stopRating := rateWhileRunning(ctx, w.latest, before, rateEvery, w.logger)
	rep, err := w.svc.Crawl(ctx, srcs)
	stopRating()
	if err != nil {
		return err // validators stay as they were, so the next crawl fetches everything again
	}
	w.metrics.crawl(ctx, rep, len(srcs), time.Since(start))
	now := time.Now()
	if err := w.states.SaveBoardStates(ctx, boardStates(boards, rep, now), now); err != nil {
		return err
	}
	w.logger.InfoContext(ctx, "crawl finished", "run", rep.RunID, "sources", len(srcs), "fetched", rep.Stats.Fetched,
		"new", rep.Stats.Changes[discovery.ChangeNew], "updated", rep.Stats.Changes[discovery.ChangeUpdated],
		"closed", rep.Stats.Closed, "not_modified", rep.Stats.NotModified, "details", rep.Stats.Details,
		"details_left", rep.Stats.DetailsLeft, "failed_sources", len(rep.Errors))
	queueBacklog(ctx, w.logger)
	if c, err := river.ClientFromContextSafely[pgx.Tx](ctx); err == nil {
		if _, err := c.Insert(ctx, BoardDiscoveryArgs{}, nil); err != nil {
			w.logger.WarnContext(ctx, "board discovery not queued", "err", err)
		}
		if _, err := c.Insert(ctx, MatchArgs{NewAfter: before}, nil); err != nil {
			w.logger.WarnContext(ctx, "matching not queued", "err", err)
		}
	}
	return nil
}

// rateEvery is how often a running crawl has its new jobs rated (#757).
const rateEvery = time.Minute

// rateWhileRunning queues, every so often while a crawl stores what it reads, the rating of the jobs that came in
// since (#757): they reach the lists during the crawl, like the jobs of a watch pass. The crawl's own rating at the
// end covers the rest. The returned func stops it.
func rateWhileRunning(ctx context.Context, latest func(context.Context) (int64, error), after int64, every time.Duration,
	logger *slog.Logger,
) func() {
	c, err := river.ClientFromContextSafely[pgx.Tx](ctx)
	if latest == nil || err != nil {
		return func() {}
	}
	ctx, cancel := context.WithCancel(ctx)
	done := make(chan struct{})
	go func() {
		defer close(done)
		t := time.NewTicker(every)
		defer t.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-t.C:
				newest, err := latest(ctx)
				if err != nil || newest <= after {
					continue
				}
				if _, err := c.Insert(ctx, MatchArgs{AfterJob: after}, nil); err != nil {
					logger.WarnContext(ctx, "matching not queued", "err", err)
					continue
				}
				after = newest
			}
		}
	}()
	return func() { cancel(); <-done }
}

// BoardDiscoveryArgs looks for the own boards of companies seen only on job boards; queued after each crawl.
type BoardDiscoveryArgs struct{}

// Kind implements river.JobArgs.
func (BoardDiscoveryArgs) Kind() string { return "board_discovery" }

// InsertOpts runs discovery on the crawl queue (never alongside a crawl, after a waiting one); at most one waits or
// runs.
func (BoardDiscoveryArgs) InsertOpts() river.InsertOpts {
	return river.InsertOpts{Queue: queue.Crawl, Priority: backgroundPriority, MaxAttempts: 2, UniqueOpts: river.UniqueOpts{
		ByState: []rivertype.JobState{rivertype.JobStateAvailable, rivertype.JobStatePending, rivertype.JobStateRunning,
			rivertype.JobStateRetryable, rivertype.JobStateScheduled}}}
}

// Background jobs on the crawl queue (backlog reads, index read, board discovery, career sites) never hold up a crawl
// (#752).
const (
	// backlogPriority ranks backlog reads and the index read after crawls (River runs priority 1, the default, first)
	// and before the searches for new boards: reading known boards finds more jobs (#754).
	backlogPriority = 2
	// backgroundPriority ranks board discovery and career sites last.
	backgroundPriority = 3
	// yieldPoll is how often a running one looks for a waiting crawl.
	yieldPoll = 5 * time.Second
	// firstCrawlWait is how long one waits before it looks again whether the first crawl has finished.
	firstCrawlWait = 10 * time.Minute
)

// crawlWait is how long a job of the discover queue waits while a crawl waits or runs.
const crawlWait = time.Minute

// besideCrawl runs work of the discover queue unless a crawl waits or runs (busy); a crawl that comes stops it. The
// job then comes back after the crawl: a snooze uses no attempt.
func besideCrawl(ctx context.Context, busy func(context.Context) (bool, error), work func(context.Context) error) error {
	if busy != nil {
		if b, err := busy(ctx); err == nil && b {
			return river.JobSnooze(crawlWait)
		}
	}
	return stepAside(ctx, busy, yieldPoll, work)
}

// errCrawlWaits ends the context of a background job when a crawl waits for the crawl queue.
var errCrawlWaits = errors.New("a crawl waits")

// stepAside runs work and stops it once waiting reports a crawl waiting for the crawl queue. The job then comes back
// after that crawl: a snooze uses no attempt, and crawls go first. A failed look only skips that look.
func stepAside(ctx context.Context, waiting func(context.Context) (bool, error), every time.Duration,
	work func(context.Context) error,
) error {
	if waiting == nil {
		return work(ctx)
	}
	ctx, cancel := context.WithCancelCause(ctx)
	defer cancel(nil)
	go func() {
		t := time.NewTicker(every)
		defer t.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-t.C:
				if ok, err := waiting(ctx); err == nil && ok {
					cancel(errCrawlWaits)
					return
				}
			}
		}
	}()
	err := work(ctx)
	if err != nil && errors.Is(context.Cause(ctx), errCrawlWaits) {
		return river.JobSnooze(0)
	}
	return err
}

// afterFirstCrawl holds a background job back until the first crawl has finished: that crawl must not wait for the
// job (#752).
func afterFirstCrawl(ctx context.Context, crawled func(context.Context) (bool, error)) error {
	if crawled == nil {
		return nil
	}
	done, err := crawled(ctx)
	if err != nil {
		return err
	}
	if !done {
		return river.JobSnooze(firstCrawlWait)
	}
	return nil
}

type boardDiscoveryWorker struct {
	river.WorkerDefaults[BoardDiscoveryArgs]
	discovery *discovery.BoardDiscovery
	logger    *slog.Logger
	metrics   *crawlMetrics
	waiting   func(context.Context) (bool, error)
}

// Timeout bounds one run: its budget and the checks under way when the budget ends.
func (w *boardDiscoveryWorker) Timeout(*river.Job[BoardDiscoveryArgs]) time.Duration {
	return discovery.DiscoveryBudget + 15*time.Minute
}

func (w *boardDiscoveryWorker) Work(ctx context.Context, _ *river.Job[BoardDiscoveryArgs]) error {
	return stepAside(ctx, w.waiting, yieldPoll, w.run)
}

func (w *boardDiscoveryWorker) run(ctx context.Context) error {
	st, err := w.discovery.Run(ctx)
	if err != nil {
		return err
	}
	w.metrics.boards(ctx, st)
	w.logger.InfoContext(ctx, "board discovery finished", "checked", st.Checked, "found", st.Found, "added", st.Added,
		"errors", st.Errors)
	if st.Added > 0 {
		queueBacklog(ctx, w.logger)
	}
	return nil
}

// TenantsArgs reads the newest Common Crawl URL index once it is out (ADR 0038, #677): boards of the supported
// systems join the registry, the tenant counts of all systems replace the last ones. Checked daily; a new index
// comes about monthly.
type TenantsArgs struct{}

// Kind implements river.JobArgs.
func (TenantsArgs) Kind() string { return "ats_tenants" }

// InsertOpts runs on the discover queue, beside the backlog reads but never beside a crawl; at most one waits or runs.
func (TenantsArgs) InsertOpts() river.InsertOpts {
	return river.InsertOpts{Queue: queue.Discover, Priority: backlogPriority, MaxAttempts: 3, UniqueOpts: river.UniqueOpts{
		ByState: []rivertype.JobState{rivertype.JobStateAvailable, rivertype.JobStatePending, rivertype.JobStateRunning,
			rivertype.JobStateRetryable, rivertype.JobStateScheduled}}}
}

// tenantIndex reads a public URL index (sources.CommonCrawl).
type tenantIndex interface {
	Latest(ctx context.Context) (string, error)
	Tenants(ctx context.Context, crawl string, systems []sources.TenantSystem) (sources.Tenants, error)
}

type tenantsWorker struct {
	river.WorkerDefaults[TenantsArgs]
	index   tenantIndex
	store   discovery.Tenants
	logger  *slog.Logger
	crawled func(context.Context) (bool, error)
	waiting func(context.Context) (bool, error)
}

// Timeout bounds one read: a few hundred paced requests.
func (w *tenantsWorker) Timeout(*river.Job[TenantsArgs]) time.Duration { return 2 * time.Hour }

func (w *tenantsWorker) Work(ctx context.Context, _ *river.Job[TenantsArgs]) error {
	if err := afterFirstCrawl(ctx, w.crawled); err != nil {
		return err
	}
	return besideCrawl(ctx, w.waiting, w.read)
}

func (w *tenantsWorker) read(ctx context.Context) error {
	crawl, err := w.index.Latest(ctx)
	if err != nil {
		return err
	}
	if last, err := w.store.TenantCrawl(ctx); err != nil || last == crawl {
		return err
	}
	t, err := w.index.Tenants(ctx, crawl, sources.TenantSystems)
	if err != nil {
		return err
	}
	boards := make([]discovery.Board, 0, len(t.Boards))
	for _, b := range t.Boards {
		boards = append(boards, discovery.Board{ATS: b.ATS, Slug: b.Slug, Config: b.Config})
	}
	var counts []discovery.TenantCount
	for _, sys := range sources.TenantSystems {
		if !slices.ContainsFunc(counts, func(c discovery.TenantCount) bool { return c.System == sys.Name }) {
			counts = append(counts, discovery.TenantCount{System: sys.Name, Supported: sys.Supported, Tenants: t.Counts[sys.Name]})
		}
	}
	added, err := w.store.SaveTenants(ctx, crawl, boards, counts, time.Now())
	if err != nil {
		return err
	}
	w.logger.InfoContext(ctx, "tenants read", "crawl", crawl, "boards", len(boards), "added", added)
	if added > 0 {
		queueBacklog(ctx, w.logger)
	}
	return nil
}

// CareerSitesArgs checks company websites for careers pages (ADR 0038, #680): new releases of the site lists are
// read first, then the due sites until the budget is spent. Daily, never alongside a crawl.
type CareerSitesArgs struct{}

// Kind implements river.JobArgs.
func (CareerSitesArgs) Kind() string { return "career_sites" }

// InsertOpts runs on the discover queue, beside the backlog reads but never beside a crawl; at most one waits or runs.
func (CareerSitesArgs) InsertOpts() river.InsertOpts {
	return river.InsertOpts{Queue: queue.Discover, Priority: backgroundPriority, MaxAttempts: 3, UniqueOpts: river.UniqueOpts{
		ByState: []rivertype.JobState{rivertype.JobStateAvailable, rivertype.JobStatePending, rivertype.JobStateRunning,
			rivertype.JobStateRetryable, rivertype.JobStateScheduled}}}
}

type careerSitesWorker struct {
	river.WorkerDefaults[CareerSitesArgs]
	sites   *discovery.SiteDiscovery
	logger  *slog.Logger
	crawled func(context.Context) (bool, error)
	waiting func(context.Context) (bool, error)
}

// Timeout bounds one run: the check budget and the list downloads.
func (w *careerSitesWorker) Timeout(*river.Job[CareerSitesArgs]) time.Duration {
	return discovery.SiteBudget + 15*time.Minute
}

func (w *careerSitesWorker) Work(ctx context.Context, _ *river.Job[CareerSitesArgs]) error {
	if err := afterFirstCrawl(ctx, w.crawled); err != nil {
		return err
	}
	return besideCrawl(ctx, w.waiting, w.run)
}

func (w *careerSitesWorker) run(ctx context.Context) error {
	st, err := w.sites.Run(ctx)
	if err != nil {
		return err
	}
	w.logger.InfoContext(ctx, "career sites checked", "listed", st.Listed, "list_errors", st.ListErrors,
		"checked", st.Checked, "found", st.Found, "added", st.Added, "errors", st.Errors)
	if st.Added > 0 {
		queueBacklog(ctx, w.logger)
	}
	return nil
}

// BacklogArgs reads the due boards outside the IT state between crawls (#754), a batch at a time until none is
// due: a crawl reads only MaxBoardChecks of them, so a fresh index read would take dozens of crawls. Queued after
// each crawl and whenever boards join the registry.
type BacklogArgs struct {
	Slow bool `json:"slow,omitempty"` // the SlowSystems alone, on their own queue (discovery.SlowOnly)
}

// Kind implements river.JobArgs.
func (BacklogArgs) Kind() string { return "board_backlog" }

// InsertOpts runs backlog reads on the crawl queue, after a waiting crawl, and those of the slow systems on their own
// queue beside them; at most one of each waits or runs.
func (a BacklogArgs) InsertOpts() river.InsertOpts {
	q := queue.Crawl
	if a.Slow {
		q = queue.Slow
	}
	return river.InsertOpts{Queue: q, Priority: backlogPriority, MaxAttempts: 3, UniqueOpts: river.UniqueOpts{ByArgs: true,
		ByState: []rivertype.JobState{rivertype.JobStateAvailable, rivertype.JobStatePending, rivertype.JobStateRunning,
			rivertype.JobStateRetryable, rivertype.JobStateScheduled}}}
}

// queueBacklog queues a backlog read from a running job; a failure only leaves the boards to the next crawl.
func queueBacklog(ctx context.Context, logger *slog.Logger) {
	if c, err := river.ClientFromContextSafely[pgx.Tx](ctx); err == nil {
		for _, a := range []BacklogArgs{{}, {Slow: true}} {
			if _, err := c.Insert(ctx, a, nil); err != nil {
				logger.WarnContext(ctx, "backlog read not queued", "err", err)
			}
		}
	}
}

type backlogWorker struct {
	river.WorkerDefaults[BacklogArgs]
	svc     *discovery.Service
	boards  discovery.Backlog
	states  discovery.BoardStates
	client  *sources.Client
	latest  func(context.Context) (int64, error)
	crawled func(context.Context) (bool, error)
	waiting func(context.Context) (bool, error)
	busy    func(context.Context) (bool, error)
	logger  *slog.Logger
}

// Timeout bounds one batch: at most MaxChecksPerSystem boards of a system one HostGap apart, and the details.
func (w *backlogWorker) Timeout(*river.Job[BacklogArgs]) time.Duration {
	return 45 * time.Minute
}

func (w *backlogWorker) Work(ctx context.Context, job *river.Job[BacklogArgs]) error {
	if err := afterFirstCrawl(ctx, w.crawled); err != nil {
		return err
	}
	if job.Args.Slow { // beside the other backlog reads, but never beside a crawl: it reads due boards too
		return besideCrawl(ctx, w.busy, func(ctx context.Context) error { return w.batch(ctx, discovery.SlowOnly) })
	}
	return stepAside(ctx, w.waiting, yieldPoll, func(ctx context.Context) error {
		return w.batch(ctx, discovery.FastSystems)
	})
}

// batch reads one batch of due boards of part and comes back for the next (a snooze uses no attempt) while the batch
// moved boards out of the due ones; boards that stay due (details left) wait for the next crawl.
func (w *backlogWorker) batch(ctx context.Context, part discovery.Part) error {
	list, err := w.boards.DueBoards(ctx, time.Now(), part)
	if err != nil {
		return err
	}
	srcs, boards := boardSources(ctx, w.client, list, w.logger)
	srcs, wake := w.awake(srcs, time.Now())
	if len(srcs) == 0 {
		if !wake.IsZero() { // every due board waits for its lane: come back when the first one may be asked
			return river.JobSnooze(time.Until(wake) + time.Second)
		}
		return nil
	}
	var before int64
	if w.latest != nil {
		if before, err = w.latest(ctx); err != nil {
			return err
		}
	}
	rep, err := w.svc.ReadBacklog(sources.Background(ctx), srcs) // a watch pass goes first on every lane (#802)
	if err != nil {
		return err
	}
	now := time.Now()
	states := boardStates(boards, rep, now)
	if err := w.states.SaveBoardStates(ctx, states, now); err != nil {
		return err
	}
	read := 0
	for _, st := range states {
		if st.Registry.State == discovery.ITListed || st.Registry.NextCheck != nil {
			read++
		}
	}
	added := rep.Stats.Changes[discovery.ChangeNew]
	w.logger.InfoContext(ctx, "backlog read", "run", rep.RunID, "boards", len(srcs), "read", read,
		"new", added, "details_left", rep.Stats.DetailsLeft, "failed_sources", len(rep.Errors))
	if added > 0 {
		if c, err := river.ClientFromContextSafely[pgx.Tx](ctx); err == nil {
			if _, err := c.Insert(ctx, MatchArgs{AfterJob: before}, nil); err != nil {
				w.logger.WarnContext(ctx, "matching not queued", "err", err)
			}
		}
	}
	if read == 0 {
		return nil
	}
	return river.JobSnooze(0)
}

// awake drops the sources whose lane rests after a bot check: asking would send nothing and only defer them. They
// stay due; wake is when the first of them may be asked (zero: none dropped).
func (w *backlogWorker) awake(srcs []discovery.Source, now time.Time) (out []discovery.Source, wake time.Time) {
	out = srcs[:0:0]
	for _, src := range srcs {
		until, resting := w.client.Resting(src, now)
		if !resting {
			out = append(out, src)
			continue
		}
		if wake.IsZero() || until.Before(wake) {
			wake = until
		}
	}
	return out, wake
}

// linkedInEmployers are large employers no board, careers site or sitemap reaches (#768): LinkedIn's public search
// by their name brings their DACH and remote jobs until a direct source exists; a company board copy found later
// replaces the portal entry. CrowdStrike, GlobalFoundries and Workday answer their Workday boards with a bot check,
// which getafjob does not get around (ADR 0015).
var linkedInEmployers = []string{"Uber", "Tesla", "Dell Technologies", "AMD", "JPMorganChase", "Cursor", "GitHub",
	"Klarna", "Revolut", "Accenture", "Dynatrace", "CrowdStrike", "GlobalFoundries", "Workday"}

// crawlSources lists what a crawl reads: career sites and job boards, search-based sources when users gave search
// terms (job portals only as configured in portals, read to the last page, #675), and the company boards of the
// registry that are due (ADR 0038). A board that cannot be built is skipped and logged. byName maps the source name
// of each board to the board.
func crawlSources(ctx context.Context, c *sources.Client, boards discovery.Registry, terms searchTerms, portals []string, logger *slog.Logger) (
	out []discovery.Source, byName map[string]discovery.Board, err error,
) {
	// The Bundesagentur lists every IT job of Germany by occupational field; the users' titles and cities add the
	// jobs filed under other fields.
	ba := sources.NewArbeitsagentur(c, terms.Queries, terms.Cities)
	ba.Fields = sources.ITFields
	// Apple, Amazon and AWS in Germany, Austria and Switzerland: Amazon by every IT category and the users' titles (#768).
	out = []discovery.Source{sources.NewGoogle(c), sources.NewApple(c, "germany-DEU"),
		sources.NewApple(c, "switzerland-CHE"), sources.NewApple(c, "austria-AUT"), sources.NewArbeitnow(c, 10),
		sources.NewAmazon(c, terms.Queries, "DEU", "AUT", "CHE"), sources.NewAtlassian(c),
		sources.NewIBM(c, "Germany", "Austria", "Switzerland"),
		sources.NewBerlinStartupJobs(c), ba, sources.NewServiceBund(c)}
	if len(terms.Queries) > 0 {
		out = append(out, sources.NewHimalayas(c, terms.Queries, "Germany"))
		locs := []string{"Germany"}
		if len(terms.Cities) > 0 {
			n := min(len(terms.Cities), 5)
			locs = make([]string, n)
			for i, city := range terms.Cities[:n] {
				locs[i] = city + ", Germany"
			}
		}
		for _, p := range portals {
			switch p {
			case "linkedin":
				// The whole of DACH and remote jobs open to the EU, whatever the cities: missing a job costs more
				// than reading a page (ADR 0038).
				li := sources.NewLinkedIn(c, terms.Queries, "Germany")
				li.Locations = []string{"Germany", "Austria", "Switzerland"}
				li.Remote = []string{"European Union"}
				li.Employers, li.EmployerPages = linkedInEmployers, 3
				out = append(out, li)
			case "xing":
				out = append(out, sources.NewXING(c, terms.Queries, []string{"Deutschland", "Österreich", "Schweiz"}))
			case "stepstone":
				out = append(out, sources.NewStepStone(c, terms.Queries, []string{"www.stepstone.de", "www.stepstone.at"}))
			case "indeed":
				in := sources.NewIndeed(c, terms.Queries, locs[0])
				in.Locations = locs
				out = append(out, in)
			case "glassdoor":
				gd := sources.NewGlassdoor(c, terms.Queries, locs[0])
				gd.Locations = locs
				out = append(out, gd)
			}
		}
	}
	list, err := boards.CrawlBoards(ctx, time.Now())
	if err != nil {
		return nil, nil, err
	}
	srcs, byName := boardSources(ctx, c, list, logger)
	return append(out, srcs...), byName, nil
}

// boardSources turns boards into sources that send the validators of their last answer and get their memo, by source
// name.
func boardSources(ctx context.Context, c *sources.Client, list []discovery.Board, logger *slog.Logger) (
	out []discovery.Source, byName map[string]discovery.Board,
) {
	byName = map[string]discovery.Board{}
	for _, b := range list {
		src, err := sources.FromBoard(c, sources.Board{ATS: b.ATS, Slug: b.Slug, Company: b.Company, Config: b.Config})
		if err != nil {
			logger.WarnContext(ctx, "board skipped", "board", b.ID, "err", err)
			continue
		}
		if cs, ok := src.(discovery.Conditional); ok {
			cs.SetValidators(b.Validators)
		}
		if m, ok := src.(discovery.Memoizer); ok {
			m.SetMemo(b.Memo)
		}
		byName[src.Name()] = b
		out = append(out, src)
	}
	return out, byName
}

// boardStates turns a crawl report into the state of each board: its error code or the validators of its answer, and
// its registry state after the crawl at at.
func boardStates(boards map[string]discovery.Board, rep discovery.Report, at time.Time) []discovery.BoardState {
	out := make([]discovery.BoardState, 0, len(boards))
	for name, b := range boards {
		reg := b.Registry
		if o, ok := rep.Outcomes[name]; ok {
			reg = reg.Next(o, at)
		}
		out = append(out, discovery.BoardState{ID: b.ID, Company: rep.Companies[name], Error: rep.Errors[name],
			Validators: rep.Validators[name], Memo: rep.Memos[name], Registry: reg, New: rep.Outcomes[name].New > 0})
	}
	slices.SortFunc(out, func(a, b discovery.BoardState) int { return cmp.Compare(a.ID, b.ID) })
	return out
}

// sourceClient fetches through the egress proxy when one is configured.
func sourceClient(cfg config.Config) *sources.Client {
	hc := netguard.NewClient(netguard.ClientOptions{Proxy: cfg.EgressProxy, Timeout: 2 * time.Minute})
	// Client spans only: no trace headers go to third-party sites; netguard still checks every connection.
	hc.Transport = otelhttp.NewTransport(hc.Transport, otelhttp.WithPropagators(propagation.NewCompositeTextMapPropagator()))
	slow := netguard.NewClient(netguard.ClientOptions{Proxy: cfg.EgressProxy, Timeout: 4 * time.Minute,
		HeaderTimeout: 3 * time.Minute})
	slow.Transport = otelhttp.NewTransport(slow.Transport, otelhttp.WithPropagators(propagation.NewCompositeTextMapPropagator()))
	c := sources.NewClient(hc).WithHostGap(sources.HostGap).WithSlowClient(slow)
	if cfg.SourceCookies {
		c = c.WithWorkdayCookies()
	}
	return c.WithReader(cfg.ReaderURL, cfg.ReaderSecret.Reveal())
}

// CleanupArgs removes expired sign-in tokens, sessions, invitations, and screenshots past retention, and seals
// career stations stored before sealing (#559).
type CleanupArgs struct{}

// Kind implements river.JobArgs.
func (CleanupArgs) Kind() string { return "identity_cleanup" }

type cleanupWorker struct {
	river.WorkerDefaults[CleanupArgs]
	privacy *privacy.Service
	steps   *applicationstore.Store
	ops     *operator.Service
	logger  *slog.Logger
}

func (w *cleanupWorker) Work(ctx context.Context, _ *river.Job[CleanupArgs]) error {
	var errs []error
	if w.privacy != nil {
		errs = append(errs, w.privacy.Cleanup(ctx))
	}
	if w.ops != nil {
		errs = append(errs, w.ops.Clean(ctx))
	}
	if w.steps != nil {
		sealed := 0
		for {
			n, err := w.steps.SealSteps(ctx)
			sealed += n
			if err != nil {
				errs = append(errs, err)
			}
			if err != nil || n == 0 {
				break
			}
		}
		if sealed > 0 {
			w.logger.InfoContext(ctx, "steps of older runs sealed", "count", sealed)
		}
		_, err := w.steps.PurgeSteps(ctx, time.Now().Add(-application.ScreenshotRetention))
		errs = append(errs, err)
	}
	return errors.Join(errs...)
}

// crawlDueEvery is how often the worker checks whether the scheduled crawl is due.
const crawlDueEvery = 5 * time.Minute

// formsEvery is how often forms that are due again are read; new jobs bring their own reading.
const formsEvery = 15 * time.Minute

// periodicJobs schedules the crawl and the watch pass (unless their interval is 0), the cleanup, the recovery of stuck submits and the handoff watch; all also run
// once at start.
func periodicJobs(cfg config.Config) []*river.PeriodicJob {
	start := &river.PeriodicJobOpts{RunOnStart: true}
	jobs := []*river.PeriodicJob{
		river.NewPeriodicJob(river.PeriodicInterval(15*time.Minute),
			func() (river.JobArgs, *river.InsertOpts) { return CleanupArgs{}, nil }, start),
		river.NewPeriodicJob(river.PeriodicInterval(5*time.Minute),
			func() (river.JobArgs, *river.InsertOpts) { return RecoverArgs{}, nil }, start),
		river.NewPeriodicJob(river.PeriodicInterval(time.Minute),
			func() (river.JobArgs, *river.InsertOpts) { return HandoffArgs{}, nil }, start),
		river.NewPeriodicJob(river.PeriodicInterval(planEvery),
			func() (river.JobArgs, *river.InsertOpts) { return PlanRoundArgs{}, nil }, start),
		river.NewPeriodicJob(river.PeriodicInterval(formsEvery),
			func() (river.JobArgs, *river.InsertOpts) { return FormsArgs{}, nil }, start),
		river.NewPeriodicJob(river.PeriodicInterval(5*time.Minute),
			func() (river.JobArgs, *river.InsertOpts) { return MailSweepArgs{}, nil }, start),
		river.NewPeriodicJob(river.PeriodicInterval(time.Hour),
			func() (river.JobArgs, *river.InsertOpts) { return DailySummaryArgs{}, nil }, start),
		river.NewPeriodicJob(river.PeriodicInterval(15*time.Minute),
			func() (river.JobArgs, *river.InsertOpts) { return BillingSweepArgs{}, nil }, start),
		river.NewPeriodicJob(river.PeriodicInterval(time.Hour),
			func() (river.JobArgs, *river.InsertOpts) { return SearchAlertArgs{}, nil }, start),
		river.NewPeriodicJob(river.PeriodicInterval(time.Minute),
			func() (river.JobArgs, *river.InsertOpts) { return EmailBundleArgs{}, nil }, start),
		river.NewPeriodicJob(river.PeriodicInterval(time.Minute),
			func() (river.JobArgs, *river.InsertOpts) { return SupportSweepArgs{}, nil }, start),
		river.NewPeriodicJob(river.PeriodicInterval(15*time.Minute),
			func() (river.JobArgs, *river.InsertOpts) { return InboxArgs{}, nil }, start),
		// A form waits for a code for minutes only.
		river.NewPeriodicJob(river.PeriodicInterval(30*time.Second),
			func() (river.JobArgs, *river.InsertOpts) { return InboxArgs{Waiting: true}, nil }, start),
	}
	jobs = append(jobs, operatorPeriodic(start)...)
	if cfg.CrawlInterval > 0 {
		// The crawl is due CrawlInterval after the last one started, checked every few minutes and on start; the
		// first one as soon as a user has a search.
		jobs = append(jobs, river.NewPeriodicJob(river.PeriodicInterval(crawlDueEvery),
			func() (river.JobArgs, *river.InsertOpts) { return CrawlDueArgs{}, nil }, start),
			// On start too: it only reads the index when there is a new one, and restarts must not starve it.
			river.NewPeriodicJob(river.PeriodicInterval(24*time.Hour),
				func() (river.JobArgs, *river.InsertOpts) { return TenantsArgs{}, nil }, start),
			// On start too: a run checks only due sites within its budget.
			river.NewPeriodicJob(river.PeriodicInterval(24*time.Hour),
				func() (river.JobArgs, *river.InsertOpts) { return CareerSitesArgs{}, nil }, start),
			// On start and every hour: every restart cancels the running backlog read and costs it an attempt, so
			// after three it was discarded until the next crawl. At most one waits or runs; with no due board it ends.
			river.NewPeriodicJob(river.PeriodicInterval(time.Hour),
				func() (river.JobArgs, *river.InsertOpts) { return BacklogArgs{}, nil }, start),
			river.NewPeriodicJob(river.PeriodicInterval(time.Hour),
				func() (river.JobArgs, *river.InsertOpts) { return BacklogArgs{Slow: true}, nil }, start))
	}
	if cfg.WatchInterval > 0 {
		// A pass does nothing before the first crawl (ADR 0028). On start too: a restart must not leave the boards a
		// whole interval unread (#802).
		jobs = append(jobs, river.NewPeriodicJob(river.PeriodicInterval(cfg.WatchInterval),
			func() (river.JobArgs, *river.InsertOpts) { return WatchArgs{}, nil }, start))
	}
	return jobs
}
