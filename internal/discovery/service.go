package discovery

import (
	"context"
	"errors"
	"sort"
	"strings"
	"sync"
	"time"
)

// Detail requests per crawl: as many as fit in DetailBudget, at most MaxDetails; the rest follow in the next
// crawls. Sources take turns and each gives its newest postings first, so one large source (the Bundesagentur, a
// sitemap of 1,400 stubs) does not starve the others, and the per-site pacing (sources.HostGap) sets its pace (#706).
const (
	DetailBudget = 15 * time.Minute
	MaxDetails   = 5000
)

// Sources and detail requests run SiteSlots at a time per site group and Parallelism at a time in all: the sources
// of one system share its site and its request gap (sources.HostGap), so each group keeps its site busy while the
// others read theirs, instead of all slots waiting in one site's line.
const (
	Parallelism = 32
	SiteSlots   = 4
)

// ownHost are the systems whose boards each have a site of their own.
var ownHost = map[string]bool{"careers": true, "sitemap": true}

// Laned is a source whose requests go to a lane of their own within its system: a Workday board to its data center
// (#802).
type Laned interface {
	Lane() string // e.g. "workday:wd5"
}

// siteGroup is the group of a source's requests: its lane, its system, or the source itself for ownHost systems.
func siteGroup(src Source) string {
	if l, ok := src.(Laned); ok {
		if lane := l.Lane(); lane != "" {
			return lane
		}
	}
	name := src.Name()
	system, _, _ := strings.Cut(name, ":")
	if ownHost[system] {
		return name
	}
	return system
}

// Service runs crawls.
type Service struct {
	store       Store
	imports     ImportChecker // nil: jobs added by URL are not rechecked
	now         func() time.Time
	parallelism int
	progress    ProgressFunc // nil: no progress reports
}

// NewService returns a crawl service.
func NewService(store Store) *Service {
	return &Service{store: store, now: time.Now, parallelism: Parallelism}
}

// WithParallelism sets how many sources and detail requests run at once; 1 reads sources in order (tests).
func (s *Service) WithParallelism(n int) *Service { s.parallelism = max(n, 1); return s }

// WithClock replaces the clock (tests).
func (s *Service) WithClock(now func() time.Time) *Service { s.now = now; return s }

// WithImportChecker lets each crawl recheck jobs added by URL with c.
func (s *Service) WithImportChecker(c ImportChecker) *Service { s.imports = c; return s }

// SourceError carries a short, stable reason per source (no response bodies, no URLs with secrets).
type SourceError struct {
	Source string
	Code   string // e.g. "http_404", "timeout", "decode"
}

func (e *SourceError) Error() string { return e.Source + ": " + e.Code }

// NotReached is the code of a source a watch pass did not start within WatchBudget.
const NotReached = "not_reached"

// Codes of the sources' clients: a request not sent because its site's line was too long (SiteBusy) or its site rests
// after a bot check (SitePaused), and a site that answered with a bot check instead of data (BotCheck).
const (
	SiteBusy   = "site_busy"
	SitePaused = "site_paused"
	BotCheck   = "bot_check"
)

// Deferred reports whether code means the source was not read for want of a turn: nothing failed, it comes up again
// soon (#802).
func Deferred(code string) bool {
	return code == SiteBusy || code == SitePaused || code == NotReached
}

// Report is the result of a crawl.
type Report struct {
	RunID  int64
	Stats  Stats
	Errors map[string]string
	// Validators per source that answered; save them only after the crawl succeeded, or the next crawl may skip
	// changes it never stored.
	Validators map[string]Validators
	// Memos per source that answered with one (Memoizer).
	Memos map[string][]byte
	// Companies records the first non-empty posting company per crawled source.
	Companies map[string]string
	// Outcomes records what the crawl saw of each source, for the board registry.
	Outcomes map[string]SourceOutcome
}

type fetched struct {
	src   Source
	batch Batch
	err   error
}

// item is a valid posting and the source that delivered it; stub marks one that came as a stub.
type item struct {
	src  Source
	p    Posting
	stub bool
}

// crawlFailed is the error key of a crawl that stopped before its end; source names never contain a space.
const crawlFailed = "crawl failed"

// Crawl fetches all sources, updates the index and closes jobs that disappeared. The run is finished on every exit;
// a crawl that stops early records why under crawlFailed, so the pages do not keep showing the last good run.
func (s *Service) Crawl(ctx context.Context, sources []Source) (Report, error) {
	return s.run(ctx, sources, runCrawl)
}

// Watch is a watch pass (ADR 0039): a crawl of the sources where new postings show up first, within WatchBudget and
// WatchDetailBudget. It closes only the jobs of sources it read in full and leaves jobs added by URL to the crawl.
func (s *Service) Watch(ctx context.Context, sources []Source) (Report, error) {
	return s.run(ctx, sources, runWatch)
}

// ReadBacklog reads due boards between crawls (#754): with the budgets of a crawl, recorded like a watch pass so crawl
// status and schedule leave it out. It closes only the jobs of sources it read in full.
func (s *Service) ReadBacklog(ctx context.Context, sources []Source) (Report, error) {
	return s.run(ctx, sources, runBacklog)
}

// runKind is what a run is: a crawl, a watch pass or a backlog read.
type runKind int

func (k runKind) String() string {
	switch k {
	case runWatch:
		return "watch"
	case runBacklog:
		return "backlog"
	default:
		return "crawl"
	}
}

const (
	runCrawl runKind = iota
	runWatch
	runBacklog
)

func (s *Service) run(ctx context.Context, sources []Source, kind runKind) (rep Report, err error) {
	names := make([]string, len(sources))
	for i, src := range sources {
		names[i] = src.Name()
	}
	start := s.now()
	var runID int64
	if kind != runCrawl {
		runID, err = s.store.StartWatch(ctx, names, start)
	} else {
		runID, err = s.store.StartRun(ctx, names, start)
	}
	if err != nil {
		return Report{}, err
	}
	rep = Report{RunID: runID, Stats: Stats{Changes: map[Change]int{}}, Errors: map[string]string{},
		Validators: map[string]Validators{}, Memos: map[string][]byte{}, Companies: map[string]string{},
		Outcomes: map[string]SourceOutcome{}}
	defer func() {
		if err == nil {
			return
		}
		rep.Errors[crawlFailed] = errorCode(err)
		err = errors.Join(err, s.store.FinishRun(context.WithoutCancel(ctx), runID, rep.Stats, rep.Errors, s.now()))
	}()
	fetchCtx, budget, startBy := ctx, DetailBudget, time.Time{}
	if kind == runWatch {
		// Sources start within WatchBudget and those started may finish within WatchGrace: a read cut short wastes
		// its requests, one not started comes first in the next pass.
		var cancel context.CancelFunc
		fetchCtx, cancel = context.WithTimeout(ctx, WatchBudget+WatchGrace)
		defer cancel()
		budget, startBy = WatchDetailBudget, start.Add(WatchBudget)
	}
	// Sources are fetched in parallel and each is stored as soon as it is read, by this goroutine alone (#757): the
	// first jobs are in the index within seconds, not after the slowest source. Order does not matter for
	// duplicates, a company board copy replaces a job board entry either way.
	t := newTracker(s.progress, s.now, Progress{Run: runID, Kind: kind.String(), Phase: PhaseRead,
		Sources: len(sources), Started: start})
	defer t.phase(PhaseDone)
	fetchCtx, stop := context.WithCancel(fetchCtx)
	defer stop()
	results := make(chan fetched)
	go func() {
		s.fetchAll(fetchCtx, sources, startBy, t, func(f fetched) { results <- f })
		close(results)
	}()
	st := &runState{runID: runID, rep: &rep, runs: map[string]SourceRun{}, listed: map[string]bool{},
		budget: budget, details: MaxDetails, t: t}
	var failed error
	for r := range results {
		if failed != nil {
			continue // drain: the fetches end once stopped
		}
		if failed = s.ingest(ctx, r, st); failed != nil {
			stop()
		}
	}
	if failed != nil {
		return rep, failed
	}
	t.phase(PhaseDetails)
	if err := s.detailsLater(ctx, st); err != nil {
		return rep, err
	}
	runs, listed, now := st.runs, st.listed, s.now()
	t.phase(PhaseClose)

	open, err := s.store.OpenJobs(ctx, names)
	if err != nil {
		return rep, err
	}
	var closing []int64
	for _, j := range open {
		switch {
		case j.LastSeen.After(start): // listed by a pass that ran beside this one
		case kind != runCrawl && !runs[j.Source].Complete:
		case ShouldClose(j, runs, listed, now):
			closing = append(closing, j.ID)
		}
	}
	if err := s.store.Close(ctx, runID, closing, now); err != nil {
		return rep, err
	}
	rep.Stats.Closed = len(closing)
	if kind == runCrawl {
		if err := s.recheckImports(ctx, runID, now, &rep.Stats); err != nil {
			return rep, err
		}
	}
	return rep, s.store.FinishRun(ctx, runID, rep.Stats, rep.Errors, s.now())
}

// sourceErrorCode is the error code of a failed fetch; empty when the source answered.
func sourceErrorCode(err error) string {
	if err == nil {
		return ""
	}
	return errorCode(err)
}

// runState is what a run keeps while its sources come in.
type runState struct {
	runID    int64
	rep      *Report
	runs     map[string]SourceRun
	listed   map[string]bool
	budget   time.Duration // for detail requests, from the first one on
	deadline time.Time
	details  int    // detail requests left (MaxDetails per run)
	later    []item // jobs whose details wait until every source is read
	t        *tracker
}

// ingest stores what one source listed: known jobs are marked seen, new and changed ones loaded in detail (newest
// first, within the run's budget) and stored.
func (s *Service) ingest(ctx context.Context, r fetched, st *runState) error {
	rep, name := st.rep, r.src.Name()
	if code := sourceErrorCode(r.err); code != "" { // a failed source is recorded, the run goes on
		rep.Errors[name] = code
		rep.Outcomes[name] = SourceOutcome{Error: code}
		st.runs[name] = SourceRun{Name: name}
		return nil
	}
	rep.Outcomes[name] = SourceOutcome{}
	if r.batch.Memo != nil {
		rep.Memos[name] = r.batch.Memo
	}
	_, detailer := r.src.(Detailer)
	if !detailer { // a detailer may leave jobs without details for later; a 304 would hide them
		rep.Validators[name] = r.batch.Validators
	}
	now := s.now()
	if r.batch.NotModified && !detailer {
		st.runs[name] = SourceRun{Name: name, OK: true} // not complete: closes nothing
		rep.Outcomes[name] = SourceOutcome{NotModified: true}
		rep.Stats.NotModified++
		return s.unchanged(ctx, []string{name}, st.listed, now, &rep.Stats)
	}
	st.runs[name] = SourceRun{Name: name, OK: true, Complete: r.batch.Complete}
	var items, stubs []item
	for _, p := range r.batch.Postings {
		rep.Stats.Fetched++
		if !ValidPosting(p) && (!detailer || !ValidStub(p)) {
			rep.Stats.Invalid++
			continue
		}
		st.listed[Fingerprint(p.Source, p.ExternalID)] = true
		if c := strings.TrimSpace(p.Company); c != "" && rep.Companies[name] == "" {
			rep.Companies[name] = c // also from jobs that are not stored
		}
		switch {
		case p.Stub:
			stubs = append(stubs, item{src: r.src, p: p, stub: true})
		case ITOnly(p.Source) && !InScope(p): // before details: their pages are not loaded
			rep.Stats.OutOfScope++
		default:
			items = append(items, item{src: r.src, p: p})
		}
	}
	newStubs, err := s.seen(ctx, stubs, now, rep)
	if err != nil {
		return err
	}
	// Jobs are stored at once, with or without their description; descriptions and stubs wait for the details after
	// every source is read, so a source with many detail pages holds up no other (#757).
	for _, it := range items {
		if err := s.storeItem(ctx, it, st, now, true); err != nil {
			return err
		}
		if detailer && it.p.Description == "" {
			st.later = append(st.later, it)
		}
	}
	st.later = append(st.later, newStubs...)
	return nil
}

// detailsLater loads the details the sources left for after reading, newest first and sources in turns within the
// run's budget, and stores what they filled: stubs as new jobs, descriptions into the jobs stored before.
func (s *Service) detailsLater(ctx context.Context, st *runState) error {
	if len(st.later) == 0 {
		return nil
	}
	rep, now := st.rep, s.now()
	if err := s.details(ctx, st.later, &rep.Stats, st); err != nil {
		return err
	}
	items, err := s.judgeStubs(ctx, st.later, now, rep)
	if err != nil {
		return err
	}
	for _, it := range items {
		if it.p.Stub || (!it.stub && it.p.Description == "") {
			continue // no details this time (cap or failure); the next crawl tries again
		}
		if err := s.storeItem(ctx, it, st, now, it.stub); err != nil {
			return err
		}
	}
	return nil
}

// storeItem stores a job; first counts it for the run (a job stored again with its description counts once).
func (s *Service) storeItem(ctx context.Context, it item, st *runState, now time.Time, first bool) error {
	rep, name := st.rep, it.src.Name()
	if c := strings.TrimSpace(it.p.Company); c != "" && rep.Companies[name] == "" {
		rep.Companies[name] = c
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	change, dup, err := s.store.Upsert(ctx, st.runID, it.p.withPay(), now)
	if err != nil || !first {
		return err
	}
	st.t.update(func(p *Progress) {
		p.Stored++
		if change == ChangeNew && !dup {
			p.New++
		}
	})
	if ITOnly(it.p.Source) {
		o := rep.Outcomes[name]
		o.ITJobs++
		rep.Outcomes[name] = o
	}
	if dup {
		rep.Stats.Duplicates++
		return nil
	}
	rep.Stats.Changes[change]++
	if change == ChangeNew {
		o := rep.Outcomes[name]
		o.New++
		rep.Outcomes[name] = o
	}
	return nil
}

// recheckImports looks at the pages of jobs added by URL that were not seen for ImportRecheck: a job still there is
// seen again, a gone one is closed, an unknown answer changes nothing.
func (s *Service) recheckImports(ctx context.Context, runID int64, now time.Time, st *Stats) error {
	if s.imports == nil {
		return nil
	}
	jobs, err := s.store.StaleImports(ctx, now.Add(-ImportRecheck), MaxImportChecks)
	if err != nil || len(jobs) == 0 {
		return err
	}
	states := make([]ImportState, len(jobs))
	s.parallel(len(jobs), func(i int) { states[i] = s.imports.CheckImport(ctx, jobs[i].URL) })
	if err := ctx.Err(); err != nil {
		return err
	}
	var seen []string
	var gone []int64
	for i, j := range jobs {
		switch states[i] {
		case ImportOpen:
			seen = append(seen, j.Fingerprint)
		case ImportGone:
			gone = append(gone, j.ID)
		case ImportUnknown:
			if now.Sub(j.LastSeen) >= StaleAfter {
				gone = append(gone, j.ID)
			}
		}
	}
	st.Rechecked += len(jobs)
	if _, err := s.store.Seen(ctx, seen, now); err != nil {
		return err
	}
	if err := s.store.Close(ctx, runID, gone, now); err != nil {
		return err
	}
	st.Closed += len(gone)
	return nil
}

// unchanged marks the open jobs of sources that answered 304 as seen and listed.
func (s *Service) unchanged(ctx context.Context, sources []string, listed map[string]bool, now time.Time, st *Stats) error {
	if len(sources) == 0 {
		return nil
	}
	open, err := s.store.OpenJobs(ctx, sources)
	if err != nil {
		return err
	}
	fps := make([]string, len(open))
	for i, j := range open {
		fps[i] = j.Fingerprint
		listed[j.Fingerprint] = true
	}
	known, err := s.store.Seen(ctx, fps, now)
	st.Seen += len(known)
	return err
}

// seen marks the known open jobs among stubs as seen and returns the stubs of jobs the index does not have yet,
// without those judged out of scope before. Known jobs of ITOnly sources count as their IT jobs.
func (s *Service) seen(ctx context.Context, stubs []item, now time.Time, rep *Report) ([]item, error) {
	if len(stubs) == 0 {
		return nil, nil
	}
	fps := make([]string, len(stubs))
	for i, it := range stubs {
		fps[i] = Fingerprint(it.p.Source, it.p.ExternalID)
	}
	known, err := s.store.Seen(ctx, fps, now)
	if err != nil {
		return nil, err
	}
	rep.Stats.Seen += len(known)
	var rest []string
	for i, it := range stubs {
		switch {
		case known[fps[i]] && ITOnly(it.p.Source):
			o := rep.Outcomes[it.src.Name()]
			o.ITJobs++
			rep.Outcomes[it.src.Name()] = o
		case !known[fps[i]] && ITOnly(it.p.Source):
			rest = append(rest, fps[i])
		}
	}
	skipped, err := s.store.Skipped(ctx, rest, now)
	if err != nil {
		return nil, err
	}
	rep.Stats.OutOfScope += len(skipped)
	var out []item
	for i, it := range stubs {
		if !known[fps[i]] && !skipped[fps[i]] {
			out = append(out, it)
		}
	}
	return out, nil
}

// judgeStubs drops the stubs of ITOnly sources that turned out out of scope (InScope) once their details came, and
// remembers them, so their pages are not loaded again. A stub left without details marks its source pending.
func (s *Service) judgeStubs(ctx context.Context, items []item, now time.Time, rep *Report) ([]item, error) {
	var skip []string
	out := items[:0]
	for _, it := range items {
		switch {
		case !it.stub || !ITOnly(it.p.Source):
		case it.p.Stub:
			o := rep.Outcomes[it.src.Name()]
			o.Pending = true
			rep.Outcomes[it.src.Name()] = o
		case !InScope(it.p):
			skip = append(skip, Fingerprint(it.p.Source, it.p.ExternalID))
			rep.Stats.OutOfScope++
			continue
		}
		out = append(out, it)
	}
	return out, s.store.Skip(ctx, skip, now)
}

// fetchAll reads the sources by site; with a startBy, a source not started by then is not read (NotReached).
func (s *Service) fetchAll(ctx context.Context, sources []Source, startBy time.Time, t *tracker, done func(fetched)) {
	groups := make([]string, len(sources))
	for i, src := range sources {
		groups[i] = siteGroup(src)
	}
	s.bySite(groups, func(i int) {
		if !startBy.IsZero() && s.now().After(startBy) {
			t.read(sources[i].Name(), 0, nil) // left for the next pass, not failed
			done(fetched{src: sources[i], err: &SourceError{Source: sources[i].Name(), Code: NotReached}})
			return
		}
		t.start(sources[i].Name())
		b, err := sources[i].Fetch(ctx)
		t.read(sources[i].Name(), len(b.Postings), err)
		done(fetched{src: sources[i], batch: b, err: err})
	})
}

// detailOrder orders the postings that need details: sources take turns, in the order they first appear, and each
// gives its newest postings first (Posted, undated last).
func detailOrder(items []item, need []int) []int {
	var names []string
	bySource := map[string][]int{}
	for _, i := range need {
		name := items[i].src.Name()
		if _, ok := bySource[name]; !ok {
			names = append(names, name)
		}
		bySource[name] = append(bySource[name], i)
	}
	for _, idx := range bySource {
		sort.SliceStable(idx, func(a, b int) bool { return items[idx[a]].p.Posted > items[idx[b]].p.Posted })
	}
	out := make([]int, 0, len(need))
	for round := 0; len(out) < len(need); round++ {
		for _, name := range names {
			if idx := bySource[name]; round < len(idx) {
				out = append(out, idx[round])
			}
		}
	}
	return out
}

// details loads missing descriptions, and whole postings for new stubs, for DetailBudget and at most MaxDetails per
// crawl. A failed request leaves the posting as it was (a stub is then skipped); the next crawl tries again.
func (s *Service) details(ctx context.Context, items []item, st *Stats, rs *runState) error {
	var need []int
	var fps []string
	for i, it := range items {
		if _, ok := it.src.(Detailer); ok && (it.p.Description == "" || it.p.Stub) {
			need = append(need, i)
			fps = append(fps, Fingerprint(it.p.Source, it.p.ExternalID))
		}
	}
	if len(need) == 0 {
		return nil
	}
	described, err := s.store.Described(ctx, fps)
	if err != nil {
		return err
	}
	var open []int
	for k, i := range need {
		if !described[fps[k]] {
			open = append(open, i)
		}
	}
	todo := detailOrder(items, open)
	if len(todo) > rs.details {
		st.DetailsLeft += len(todo) - rs.details
		todo = todo[:rs.details]
	}
	rs.details -= len(todo)
	if rs.deadline.IsZero() {
		rs.deadline = s.now().Add(rs.budget)
	}
	deadline := rs.deadline
	rs.t.update(func(p *Progress) { p.DetailsTodo += len(todo) })
	failed, left := make([]bool, len(todo)), make([]bool, len(todo))
	groups := make([]string, len(todo))
	for k, i := range todo {
		groups[k] = siteGroup(items[i].src)
	}
	s.bySite(groups, func(k int) {
		if s.now().After(deadline) {
			left[k] = true
			return
		}
		it := &items[todo[k]]
		p := it.p
		err := it.src.(Detailer).Details(ctx, &p)
		rs.t.update(func(pr *Progress) { pr.Details++ })
		if err != nil && Deferred(errorCode(err)) { // not sent: left for the next read, like one past the budget
			left[k] = true
			return
		}
		p.Stub = false // filled now, or dropped below
		if err != nil || !ValidPosting(p) || p.Source != it.p.Source || p.ExternalID != it.p.ExternalID {
			failed[k] = true
			return
		}
		it.p = p
	})
	for k, f := range failed {
		switch {
		case left[k]:
			st.DetailsLeft++
		case f:
			st.DetailsFailed++
		default:
			st.Details++
		}
	}
	return ctx.Err()
}

func (s *Service) parallel(n int, fn func(int)) { parallel(n, s.parallelism, fn) }

// bySite runs fn for every task, in order within each site group: at most SiteSlots of a group and s.parallelism in
// all at once. With a parallelism of 1 the tasks run one after the other in order (tests).
func (s *Service) bySite(groups []string, fn func(int)) {
	if s.parallelism == 1 {
		parallel(len(groups), 1, fn)
		return
	}
	var order []string
	tasks := map[string][]int{}
	for i, g := range groups {
		if _, ok := tasks[g]; !ok {
			order = append(order, g)
		}
		tasks[g] = append(tasks[g], i)
	}
	all := make(chan struct{}, s.parallelism)
	var wg sync.WaitGroup
	for _, g := range order {
		wg.Go(func() { // one dispatcher per group: a full group does not hold up the others
			slots := make(chan struct{}, SiteSlots)
			var run sync.WaitGroup
			for _, i := range tasks[g] {
				slots <- struct{}{}
				all <- struct{}{}
				run.Go(func() {
					defer func() { <-all; <-slots }()
					fn(i)
				})
			}
			run.Wait()
		})
	}
	wg.Wait()
}

// parallel runs fn for 0..n-1 with at most k at a time.
func parallel(n, k int, fn func(int)) {
	sem := make(chan struct{}, k)
	var wg sync.WaitGroup
	for i := range n {
		sem <- struct{}{} // taken before the start: tasks start in order, with k = 1 one after the other
		wg.Go(func() {
			defer func() { <-sem }()
			fn(i)
		})
	}
	wg.Wait()
}

func errorCode(err error) string {
	var se *SourceError
	switch {
	case errors.As(err, &se):
		return se.Code
	case errors.Is(err, context.DeadlineExceeded):
		return "timeout"
	case errors.Is(err, context.Canceled):
		return "canceled"
	default:
		return "error"
	}
}
