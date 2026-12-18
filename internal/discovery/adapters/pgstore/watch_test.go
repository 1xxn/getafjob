package pgstore_test

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/1xxn/getafjob/internal/discovery"
	"github.com/1xxn/getafjob/internal/discovery/adapters/pgstore"
	"github.com/1xxn/getafjob/internal/platform/db/dbtest"
)

// A watch pass adds new jobs and closes the gone jobs of a board it read in full; a capped search closes nothing,
// and crawl status and schedule keep following the full crawls (ADR 0039).
func TestWatch(t *testing.T) {
	pool := dbtest.AppPool(t)
	ctx := context.Background()
	now := time.Date(2026, 12, 4, 12, 0, 0, 0, time.UTC)
	st := pgstore.New(pool)
	svc := discovery.NewService(st).WithClock(func() time.Time { return now })

	acme := &source{name: "greenhouse:acme", batch: discovery.Batch{Complete: true, Postings: []discovery.Posting{
		posting("greenhouse:acme", "1", "ACME GmbH", "Backend Engineer", "Berlin"),
		posting("greenhouse:acme", "2", "ACME GmbH", "Site Reliability Engineer", "Hamburg"),
	}}}
	search := &source{name: "arbeitnow", batch: discovery.Batch{Postings: []discovery.Posting{
		posting("arbeitnow", "a1", "Globex AG", "Data Engineer", "Köln"),
	}}}
	crawl, err := svc.Crawl(ctx, []discovery.Source{search, acme})
	if err != nil {
		t.Fatal(err)
	}

	// Long after the crawl: a full crawl would close the stale search job, a pass leaves it.
	now = now.Add(discovery.StaleAfter + time.Hour)
	acme.batch.Postings = []discovery.Posting{
		posting("greenhouse:acme", "2", "ACME GmbH", "Site Reliability Engineer", "Hamburg"),
		posting("greenhouse:acme", "3", "ACME GmbH", "Platform Engineer", "Berlin"),
	}
	search.batch.Postings = []discovery.Posting{posting("arbeitnow", "a2", "Initech", "Frontend Engineer", "München")}
	latest, err := st.LatestJobID(ctx)
	if err != nil || latest == 0 {
		t.Fatalf("latest job = %d, %v", latest, err)
	}
	rep, err := svc.Watch(ctx, []discovery.Source{search, acme})
	if err != nil {
		t.Fatal(err)
	}
	var added int
	if err := pool.QueryRow(ctx, "SELECT count(*) FROM jobs WHERE id > $1", latest).Scan(&added); err != nil || added != 2 {
		t.Fatalf("jobs after the latest one: %d, %v", added, err)
	}
	if rep.Stats.Changes[discovery.ChangeNew] != 2 || rep.Stats.Closed != 1 || rep.Outcomes["greenhouse:acme"].New != 1 {
		t.Fatalf("pass: stats %+v, outcomes %+v", rep.Stats, rep.Outcomes)
	}
	for id, want := range map[string]string{"1": "closed", "2": "open", "3": "open"} {
		if j := mustLoad(t, pool, "greenhouse:acme", id); j.Status != want {
			t.Errorf("acme %s: %s, want %s", id, j.Status, want)
		}
	}
	if mustLoad(t, pool, "arbeitnow", "a1").Status != "open" || mustLoad(t, pool, "arbeitnow", "a2").Status != "open" {
		t.Error("the pass closed a search job or missed a new one")
	}
	run, err := st.LatestCrawlRun(ctx)
	if err != nil || run == nil || run.ID != crawl.RunID {
		t.Fatalf("latest crawl = %+v, %v; want run %d, not the pass", run, err, crawl.RunID)
	}
	if _, err := st.StartWatch(ctx, []string{}, now); err != nil {
		t.Fatal(err)
	}
	if active, err := st.ActiveCrawlRun(ctx, now.Add(-time.Hour)); err != nil || active != nil {
		t.Fatalf("a running pass shows as a crawl: %+v, %v", active, err)
	}
}

// A pass starts no source after WatchBudget: it reports it not reached and closes none of its jobs, so its
// read is not cut short and it comes first in the next pass.
func TestWatchNotReached(t *testing.T) {
	pool := dbtest.AppPool(t)
	ctx := context.Background()
	start := time.Date(2026, 12, 4, 12, 0, 0, 0, time.UTC)
	var clock atomic.Int64
	clock.Store(start.UnixNano())
	st := pgstore.New(pool)
	svc := discovery.NewService(st).WithParallelism(1).WithClock(func() time.Time { return time.Unix(0, clock.Load()).UTC() })
	acme := &source{name: "greenhouse:acme", batch: discovery.Batch{Complete: true, Postings: []discovery.Posting{
		posting("greenhouse:acme", "1", "ACME GmbH", "Backend Engineer", "Berlin"),
	}}}
	if _, err := svc.Crawl(ctx, []discovery.Source{acme}); err != nil {
		t.Fatal(err)
	}
	long := &clockSource{source: source{name: "greenhouse:long", batch: discovery.Batch{Complete: true}},
		advance: func() { clock.Store(start.Add(discovery.WatchBudget + time.Minute).UnixNano()) }}
	acme.batch.Postings = nil // would close job 1 if read
	rep, err := svc.Watch(ctx, []discovery.Source{long, acme})
	if err != nil {
		t.Fatal(err)
	}
	if rep.Errors["greenhouse:long"] != "" || rep.Errors["greenhouse:acme"] != discovery.NotReached || rep.Stats.Closed != 0 {
		t.Fatalf("pass: errors %v, stats %+v", rep.Errors, rep.Stats)
	}
	if mustLoad(t, pool, "greenhouse:acme", "1").Status != "open" {
		t.Error("a source not reached closed its jobs")
	}
}

// clockSource moves the clock while it is read.
type clockSource struct {
	source
	advance func()
}

func (s *clockSource) Fetch(ctx context.Context) (discovery.Batch, error) {
	s.advance()
	return s.source.Fetch(ctx)
}

// A backlog read adds the jobs of the boards it reads and close the gone ones; crawl status and schedule keep
// following the full crawls (#754).
func TestBacklogRun(t *testing.T) {
	pool := dbtest.AppPool(t)
	ctx := context.Background()
	st := pgstore.New(pool)
	svc := discovery.NewService(st)
	acme := &source{name: "greenhouse:acme", batch: discovery.Batch{Complete: true, Postings: []discovery.Posting{
		posting("greenhouse:acme", "1", "ACME GmbH", "Backend Engineer", "Berlin"),
	}}}
	crawl, err := svc.Crawl(ctx, []discovery.Source{acme})
	if err != nil {
		t.Fatal(err)
	}
	acme.batch.Postings = []discovery.Posting{posting("greenhouse:acme", "2", "ACME GmbH", "Platform Engineer", "Berlin")}
	rep, err := svc.ReadBacklog(ctx, []discovery.Source{acme})
	if err != nil {
		t.Fatal(err)
	}
	if rep.Stats.Changes[discovery.ChangeNew] != 1 || rep.Stats.Closed != 1 {
		t.Fatalf("backlog: stats %+v", rep.Stats)
	}
	if run, err := st.LatestCrawlRun(ctx); err != nil || run == nil || run.ID != crawl.RunID {
		t.Fatalf("latest crawl = %+v, %v; want run %d, not the backlog read", run, err, crawl.RunID)
	}
}

// seenDuring marks a job seen while it is being fetched, as a pass running beside the crawl does.
type seenDuring struct {
	source
	st *pgstore.Store
	fp string
	at time.Time
}

func (s *seenDuring) Fetch(ctx context.Context) (discovery.Batch, error) {
	if _, err := s.st.Seen(ctx, []string{s.fp}, s.at); err != nil {
		return discovery.Batch{}, err
	}
	return s.batch, s.err
}

// A crawl does not close a job that a pass beside it listed after the crawl began.
func TestCrawlKeepsJobsSeenBesideIt(t *testing.T) {
	pool := dbtest.AppPool(t)
	ctx := context.Background()
	now := time.Date(2026, 12, 4, 12, 0, 0, 0, time.UTC)
	st := pgstore.New(pool)
	svc := discovery.NewService(st).WithClock(func() time.Time { return now })
	acme := &source{name: "greenhouse:acme", batch: discovery.Batch{Complete: true, Postings: []discovery.Posting{
		posting("greenhouse:acme", "1", "ACME GmbH", "Backend Engineer", "Berlin"),
	}}}
	if _, err := svc.Crawl(ctx, []discovery.Source{acme}); err != nil {
		t.Fatal(err)
	}
	now = now.Add(time.Hour)
	late := &seenDuring{source: source{name: "greenhouse:acme", batch: discovery.Batch{Complete: true}}, st: st,
		fp: discovery.Fingerprint("greenhouse:acme", "1"), at: now.Add(time.Minute)}
	if _, err := svc.Crawl(ctx, []discovery.Source{late}); err != nil {
		t.Fatal(err)
	}
	if j := mustLoad(t, pool, "greenhouse:acme", "1"); j.Status != "open" {
		t.Fatalf("job seen beside the crawl: %s", j.Status)
	}
}

// Every board with IT jobs comes up at least every WatchEvery, busy boards in every pass; a failed read keeps the
// validators.
func TestWatchBoards(t *testing.T) {
	pool := dbtest.AppPool(t)
	ctx := context.Background()
	st := pgstore.New(pool)
	if _, _, err := st.ImportBoards(ctx, []discovery.Board{{ATS: "greenhouse", Slug: "busy"},
		{ATS: "greenhouse", Slug: "calm"}, {ATS: "greenhouse", Slug: "none"}}); err != nil {
		t.Fatal(err)
	}
	all, err := st.EnabledBoards(ctx)
	if err != nil || len(all) != 3 {
		t.Fatalf("boards = %+v, %v", all, err)
	}
	id := map[string]int64{}
	for _, b := range all {
		id[b.Slug] = b.ID
	}
	now := time.Date(2026, 12, 4, 12, 0, 0, 0, time.UTC)
	it := discovery.RegistryEntry{State: discovery.ITListed, ITJobs: 3}
	if err := st.SaveBoardStates(ctx, []discovery.BoardState{{ID: id["busy"], Registry: it, New: true},
		{ID: id["calm"], Registry: it}, {ID: id["none"], Registry: discovery.RegistryEntry{State: discovery.ITNone}}},
		now.Add(-12*time.Hour)); err != nil { // within BusyFor
		t.Fatal(err)
	}
	slugs := func(at time.Time) []string {
		t.Helper()
		list, err := st.WatchBoards(ctx, at, discovery.MaxWatchBoards)
		if err != nil {
			t.Fatal(err)
		}
		out := make([]string, len(list))
		for i, b := range list {
			out[i] = b.Slug
		}
		return out
	}
	if got := slugs(now); !equal(got, []string{"busy", "calm"}) {
		t.Fatalf("never read: %v", got)
	}
	v := discovery.Validators{ETag: `W/"7"`}
	if err := st.SaveWatched(ctx, []discovery.BoardState{{ID: id["busy"], Validators: v}, {ID: id["calm"], Validators: v}},
		now); err != nil {
		t.Fatal(err)
	}
	if got := slugs(now.Add(10 * time.Minute)); !equal(got, []string{"busy"}) {
		t.Fatalf("ten minutes later: %v", got)
	}
	if got := slugs(now.Add(discovery.WatchEvery)); !equal(got, []string{"busy", "calm"}) {
		t.Fatalf("an hour later: %v", got)
	}
	if err := st.SaveWatched(ctx, []discovery.BoardState{{ID: id["calm"], Error: "http_503"}}, now.Add(time.Hour)); err != nil {
		t.Fatal(err)
	}
	list, err := st.WatchBoards(ctx, now.Add(3*time.Hour), discovery.MaxWatchBoards)
	if err != nil {
		t.Fatal(err)
	}
	for _, b := range list {
		if b.Validators != v {
			t.Errorf("%s: validators %+v, want %+v", b.Slug, b.Validators, v)
		}
	}
}

// Boards come up longest unread first, busy ones BusyLead ahead of their turn: due boards are not held back by busy
// ones, and busy ones come up in every pass, taking turns among themselves. A board no pass read yet counts from its
// last crawl (#802).
func TestWatchBoardsTurns(t *testing.T) {
	pool := dbtest.AppPool(t)
	ctx := context.Background()
	st := pgstore.New(pool)
	names := []string{"busy1", "busy2", "busy3", "calm1", "calm2", "fresh"}
	var boards []discovery.Board
	for _, n := range names {
		boards = append(boards, discovery.Board{ATS: "greenhouse", Slug: n})
	}
	if _, _, err := st.ImportBoards(ctx, boards); err != nil {
		t.Fatal(err)
	}
	all, err := st.EnabledBoards(ctx)
	if err != nil {
		t.Fatal(err)
	}
	now := time.Date(2026, 12, 4, 12, 0, 0, 0, time.UTC)
	it := discovery.RegistryEntry{State: discovery.ITListed, ITJobs: 3}
	id := map[string]int64{}
	var states, busy, calm []discovery.BoardState
	for _, b := range all {
		id[b.Slug] = b.ID
		states = append(states, discovery.BoardState{ID: b.ID, Registry: it})
		switch {
		case strings.HasPrefix(b.Slug, "busy"):
			busy = append(busy, discovery.BoardState{ID: b.ID, New: true})
		case strings.HasPrefix(b.Slug, "calm"):
			calm = append(calm, discovery.BoardState{ID: b.ID})
		}
	}
	if err := st.SaveBoardStates(ctx, states, now.Add(-48*time.Hour)); err != nil {
		t.Fatal(err)
	}
	if err := st.SaveWatched(ctx, calm, now.Add(-2*time.Hour)); err != nil {
		t.Fatal(err)
	}
	if err := st.SaveWatched(ctx, busy, now); err != nil {
		t.Fatal(err)
	}
	// fresh: found by a backlog read five minutes ago, with new jobs, never watched
	if err := st.SaveBoardStates(ctx, []discovery.BoardState{{ID: id["fresh"], Registry: it, New: true}},
		now.Add(-5*time.Minute)); err != nil {
		t.Fatal(err)
	}
	slugs := func(at time.Time, n int) []string {
		t.Helper()
		list, err := st.WatchBoards(ctx, at, n)
		if err != nil {
			t.Fatal(err)
		}
		out := make([]string, len(list))
		for i, b := range list {
			out[i] = b.Slug
		}
		return out
	}
	if got := slugs(now.Add(10*time.Minute), 6); !equal(got, []string{"calm1", "calm2", "fresh", "busy1", "busy2", "busy3"}) {
		t.Fatalf("first pass: %v", got)
	}
	if got := slugs(now.Add(10*time.Minute), 3); !equal(got, []string{"calm1", "calm2", "fresh"}) {
		t.Fatalf("pass of three: %v", got)
	}
	if err := st.SaveWatched(ctx, []discovery.BoardState{{ID: id["calm1"]}, {ID: id["calm2"]}, {ID: id["fresh"]}},
		now.Add(10*time.Minute)); err != nil {
		t.Fatal(err)
	}
	if got := slugs(now.Add(20*time.Minute), 3); !equal(got, []string{"busy1", "busy2", "busy3"}) {
		t.Fatalf("next pass: %v", got)
	}
}

// A pass reads at most MaxWatchPerLane boards of one lane, so the boards of other systems still fit in it; the rest
// of the lane comes up in the next pass. Each Workday data center is a lane of its own (#802).
func TestWatchBoardsPerLane(t *testing.T) {
	pool := dbtest.AppPool(t)
	ctx := context.Background()
	st := pgstore.New(pool)
	n := discovery.MaxWatchPerLane + 5
	boards := []discovery.Board{{ATS: "greenhouse", Slug: "other"}}
	for i := range n {
		boards = append(boards, discovery.Board{ATS: "personio", Slug: fmt.Sprintf("p%03d", i)},
			discovery.Board{ATS: "workday", Slug: fmt.Sprintf("w%03d", i),
				Config: []byte(fmt.Sprintf(`{"host":"w%03d.wd5.myworkdayjobs.com","site":"External"}`, i))})
	}
	for i := range 2 {
		boards = append(boards, discovery.Board{ATS: "workday", Slug: fmt.Sprintf("v%03d", i),
			Config: []byte(fmt.Sprintf(`{"host":"v%03d.wd3.myworkdayjobs.com","site":"External"}`, i))})
	}
	if _, _, err := st.ImportBoards(ctx, boards); err != nil {
		t.Fatal(err)
	}
	all, err := st.EnabledBoards(ctx)
	if err != nil {
		t.Fatal(err)
	}
	now := time.Date(2026, 12, 4, 12, 0, 0, 0, time.UTC)
	it := discovery.RegistryEntry{State: discovery.ITListed, ITJobs: 3}
	states := make([]discovery.BoardState, 0, len(all))
	for _, b := range all {
		states = append(states, discovery.BoardState{ID: b.ID, Registry: it, New: true})
	}
	if err := st.SaveBoardStates(ctx, states, now.Add(-time.Hour)); err != nil {
		t.Fatal(err)
	}
	list, err := st.WatchBoards(ctx, now, discovery.MaxWatchBoards)
	if err != nil {
		t.Fatal(err)
	}
	per := map[string]int{}
	var read []discovery.BoardState
	for _, b := range list {
		per[b.ATS+":"+b.Slug[:1]]++
		read = append(read, discovery.BoardState{ID: b.ID})
	}
	if per["personio:p"] != discovery.MaxWatchPerLane || per["greenhouse:o"] != 1 ||
		per["workday:w"] != discovery.MaxWatchPerLane || per["workday:v"] != 2 {
		t.Fatalf("first pass: %v", per)
	}
	if err := st.SaveWatched(ctx, read, now); err != nil {
		t.Fatal(err)
	}
	list, err = st.WatchBoards(ctx, now.Add(10*time.Minute), discovery.MaxWatchBoards)
	if err != nil {
		t.Fatal(err)
	}
	if len(list) < 10 {
		t.Fatalf("next pass: %d boards", len(list))
	}
	for _, b := range list[:10] {
		if b.Slug[1:] < fmt.Sprintf("%03d", discovery.MaxWatchPerLane) {
			t.Errorf("next pass reads %s again before the rest", b.Slug)
		}
	}
}

// A board keeps the memo of its last read that gave one; a read without one keeps it, a gone board loses it (#802).
func TestBoardMemo(t *testing.T) {
	pool := dbtest.AppPool(t)
	ctx := context.Background()
	st := pgstore.New(pool)
	if _, _, err := st.ImportBoards(ctx, []discovery.Board{{ATS: "workday", Slug: "muster",
		Config: []byte(`{"host":"muster.wd3.myworkdayjobs.com","site":"External"}`)}}); err != nil {
		t.Fatal(err)
	}
	all, err := st.EnabledBoards(ctx)
	if err != nil || len(all) != 1 {
		t.Fatalf("boards %+v, %v", all, err)
	}
	id, now := all[0].ID, time.Date(2026, 12, 18, 12, 0, 0, 0, time.UTC)
	it := discovery.RegistryEntry{State: discovery.ITListed, ITJobs: 2}
	memo := func() string {
		t.Helper()
		list, err := st.CrawlBoards(ctx, now)
		if err != nil || len(list) != 1 {
			t.Fatalf("crawl boards %+v, %v", list, err)
		}
		return string(list[0].Memo)
	}
	m1, m2 := `{"at": "2026-12-18T12:00:00Z", "queries": [{"locationCountry": ["de"]}]}`, `{"at": "2026-12-18T13:00:00Z"}`
	if err := st.SaveBoardStates(ctx, []discovery.BoardState{{ID: id, Registry: it, Memo: []byte(m1)}}, now); err != nil {
		t.Fatal(err)
	}
	if got := memo(); got != m1 {
		t.Fatalf("after a crawl: %s", got)
	}
	if err := st.SaveWatched(ctx, []discovery.BoardState{{ID: id}}, now); err != nil {
		t.Fatal(err)
	}
	if got := memo(); got != m1 {
		t.Errorf("a pass without a memo: %s", got)
	}
	if err := st.SaveWatched(ctx, []discovery.BoardState{{ID: id, Memo: []byte(m2)}}, now); err != nil {
		t.Fatal(err)
	}
	if got := memo(); got != m2 {
		t.Errorf("a pass with one: %s", got)
	}
	gone := discovery.RegistryEntry{State: discovery.ITGone}
	if err := st.SaveBoardStates(ctx, []discovery.BoardState{{ID: id, Registry: gone, Error: "http_404"}}, now); err != nil {
		t.Fatal(err)
	}
	var left *string
	if err := pool.QueryRow(ctx, `SELECT memo::text FROM boards WHERE id = $1`, id).Scan(&left); err != nil || left != nil {
		t.Errorf("gone board keeps %v, %v", left, err)
	}
}

// A board not read for want of a turn keeps when it was read last and its last error; its registry state moves on
// (#802).
func TestDeferredBoardKeepsLastRead(t *testing.T) {
	pool := dbtest.AppPool(t)
	ctx := context.Background()
	st := pgstore.New(pool)
	if _, _, err := st.ImportBoards(ctx, []discovery.Board{{ATS: "greenhouse", Slug: "acme"}}); err != nil {
		t.Fatal(err)
	}
	all, err := st.EnabledBoards(ctx)
	if err != nil || len(all) != 1 {
		t.Fatalf("boards %+v, %v", all, err)
	}
	id, now := all[0].ID, time.Date(2026, 12, 18, 12, 0, 0, 0, time.UTC)
	first := discovery.RegistryEntry{State: discovery.ITUnknown, Failures: 1, NextCheck: &now}
	if err := st.SaveBoardStates(ctx, []discovery.BoardState{{ID: id, Registry: first, Error: discovery.BotCheck}}, now); err != nil {
		t.Fatal(err)
	}
	later, next := now.Add(time.Hour), now.Add(80*time.Minute)
	deferred := discovery.RegistryEntry{State: discovery.ITUnknown, Failures: 1, NextCheck: &next}
	if err := st.SaveBoardStates(ctx, []discovery.BoardState{{ID: id, Registry: deferred, Error: discovery.SitePaused}},
		later); err != nil {
		t.Fatal(err)
	}
	var crawled, check time.Time
	var lastErr string
	if err := pool.QueryRow(ctx, `SELECT last_crawled_at, last_error, next_check_at FROM boards WHERE id = $1`, id).
		Scan(&crawled, &lastErr, &check); err != nil {
		t.Fatal(err)
	}
	if !crawled.Equal(now) || lastErr != discovery.BotCheck || !check.Equal(next) {
		t.Errorf("crawled %v, error %s, next check %v", crawled, lastErr, check)
	}
}

// slow lists its batch only once released.
type slow struct {
	source
	release chan struct{}
}

func (s *slow) Fetch(ctx context.Context) (discovery.Batch, error) {
	select {
	case <-s.release:
		return s.batch, s.err
	case <-ctx.Done():
		return discovery.Batch{}, ctx.Err()
	}
}

// A crawl stores each source as soon as it is read: the jobs of a fast board are in the index while a slow source
// is still loading (#757).
func TestCrawlStoresEachSourceAtOnce(t *testing.T) {
	pool := dbtest.AppPool(t)
	ctx := context.Background()
	svc := discovery.NewService(pgstore.New(pool))
	fast := &source{name: "greenhouse:acme", batch: discovery.Batch{Complete: true, Postings: []discovery.Posting{
		posting("greenhouse:acme", "1", "ACME GmbH", "Backend Engineer", "Berlin"),
	}}}
	late := &slow{source: source{name: "arbeitnow", batch: discovery.Batch{Postings: []discovery.Posting{
		posting("arbeitnow", "a1", "Globex AG", "Data Engineer", "Köln"),
	}}}, release: make(chan struct{})}
	done := make(chan error, 1)
	go func() {
		_, err := svc.Crawl(ctx, []discovery.Source{late, fast})
		done <- err
	}()
	deadline := time.Now().Add(10 * time.Second)
	for {
		var n int
		if err := pool.QueryRow(ctx, "SELECT count(*) FROM jobs").Scan(&n); err != nil {
			t.Fatal(err)
		}
		if n == 1 {
			break
		}
		if time.Now().After(deadline) {
			close(late.release)
			t.Fatalf("jobs while the slow source loads: %d", n)
		}
		time.Sleep(50 * time.Millisecond)
	}
	close(late.release)
	if err := <-done; err != nil {
		t.Fatal(err)
	}
	if mustLoad(t, pool, "arbeitnow", "a1").Status != "open" {
		t.Error("slow source not stored")
	}
}

// A crawl reports how far it is after every step and ends with every source read and stored (#755); the progress
// is saved with its run.
func TestCrawlProgress(t *testing.T) {
	pool := dbtest.AppPool(t)
	ctx := context.Background()
	st := pgstore.New(pool)
	var mu sync.Mutex
	var seen []discovery.Progress
	svc := discovery.NewService(st).WithProgress(func(p discovery.Progress) {
		mu.Lock()
		seen = append(seen, p)
		mu.Unlock()
	})
	acme := &source{name: "greenhouse:acme", batch: discovery.Batch{Complete: true, Postings: []discovery.Posting{
		posting("greenhouse:acme", "1", "ACME GmbH", "Backend Engineer", "Berlin"),
		posting("greenhouse:acme", "2", "ACME GmbH", "Platform Engineer", "Berlin"),
	}}}
	broken := &source{name: "lever:gone", err: errors.New("down")}
	rep, err := svc.Crawl(ctx, []discovery.Source{acme, broken})
	if err != nil {
		t.Fatal(err)
	}
	last := seen[len(seen)-1]
	if last.Run != rep.RunID || last.Kind != "crawl" || last.Phase != discovery.PhaseDone || last.Sources != 2 ||
		last.Read != 2 || last.Failed != 1 || last.Listed != 2 || last.Stored != 2 || last.New != 2 || len(last.Active) != 0 {
		t.Fatalf("last progress %+v", last)
	}
	if err := st.SaveRunProgress(ctx, last); err != nil {
		t.Fatal(err)
	}
	var phase string
	if err := pool.QueryRow(ctx, "SELECT progress->>'phase' FROM crawl_runs WHERE id = $1", rep.RunID).Scan(&phase); err != nil || phase != "done" {
		t.Fatalf("saved phase %q, %v", phase, err)
	}
}

// A job without its description is stored as soon as its source is read; the description follows after every
// source is read, and the job counts once as new (#757).
func TestDescriptionsAfterReading(t *testing.T) {
	pool := dbtest.AppPool(t)
	ctx := context.Background()
	svc := discovery.NewService(pgstore.New(pool))
	p := posting("arbeitsagentur", "30001", "Musterfirma GmbH", "Platform Engineer", "Berlin, Deutschland")
	p.Description = ""
	board := &detailed{source: source{name: "arbeitsagentur", batch: discovery.Batch{Postings: []discovery.Posting{p}}}}
	late := &slow{source: source{name: "arbeitnow", batch: discovery.Batch{Postings: []discovery.Posting{
		posting("arbeitnow", "a1", "Globex AG", "Data Engineer", "Köln"),
	}}}, release: make(chan struct{})}
	done := make(chan struct{})
	var rep discovery.Report
	var err error
	go func() {
		rep, err = svc.Crawl(ctx, []discovery.Source{late, board})
		close(done)
	}()
	deadline := time.Now().Add(10 * time.Second)
	for {
		var desc string
		if qerr := pool.QueryRow(ctx, "SELECT description FROM jobs WHERE external_id = '30001'").Scan(&desc); qerr == nil {
			if desc != "" || board.calls.Load() != 0 {
				close(late.release)
				t.Fatalf("details before every source was read: %q, %d calls", desc, board.calls.Load())
			}
			break
		}
		if time.Now().After(deadline) {
			close(late.release)
			t.Fatal("job not stored while another source loads")
		}
		time.Sleep(50 * time.Millisecond)
	}
	close(late.release)
	<-done
	if err != nil {
		t.Fatal(err)
	}
	var desc string
	if err := pool.QueryRow(ctx, "SELECT description FROM jobs WHERE external_id = '30001'").Scan(&desc); err != nil ||
		desc != "Details for Platform Engineer" {
		t.Errorf("description %q, %v", desc, err)
	}
	if rep.Stats.Changes[discovery.ChangeNew] != 2 || rep.Stats.Changes[discovery.ChangeUpdated] != 0 || rep.Stats.Details != 1 {
		t.Errorf("stats %+v", rep.Stats)
	}
}
