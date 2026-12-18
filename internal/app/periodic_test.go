package app

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"testing"
	"time"

	"github.com/riverqueue/river"

	"github.com/1xxn/getafjob/internal/discovery"
	"github.com/1xxn/getafjob/internal/platform/config"
	"github.com/1xxn/getafjob/internal/platform/queue"
)

// A crawl interval of 0 (the development stack) schedules no crawl, index read, site check or backlog read; a watch
// interval of 0 no watch pass; every other periodic job stays.
func TestPeriodicJobsWithoutCrawl(t *testing.T) {
	with := periodicJobs(config.Config{CrawlInterval: 6 * time.Hour, WatchInterval: 10 * time.Minute})
	without := periodicJobs(config.Config{})
	if len(with) != len(without)+6 {
		t.Fatalf("jobs with crawl %d, without %d", len(with), len(without))
	}
}

// A watch pass does nothing before the first crawl someone started has finished (ADR 0028, 0039).
func TestWatchWaitsForTheFirstCrawl(t *testing.T) {
	readErr := error(nil)
	w := &watchWorker{logger: slog.New(slog.NewTextHandler(io.Discard, nil)),
		crawled: func(context.Context) (bool, error) { return false, readErr }}
	// svc and boards are nil: touching them would panic, so a nil error shows the pass was skipped.
	if err := w.Work(t.Context(), &river.Job[WatchArgs]{}); err != nil {
		t.Fatalf("pass before the first crawl: %v", err)
	}
	readErr = errors.New("db down")
	if err := w.Work(t.Context(), &river.Job[WatchArgs]{}); !errors.Is(err, readErr) {
		t.Fatalf("read error = %v", err)
	}
}

// A scheduled crawl does nothing before the first crawl someone started has finished (#507).
func TestScheduledCrawlWaitsForTheFirstOne(t *testing.T) {
	done, readErr := false, error(nil)
	w := &crawlWorker{logger: slog.New(slog.NewTextHandler(io.Discard, nil)),
		crawled: func(context.Context) (bool, error) { return done, readErr }}
	// svc is nil: touching it would panic, so a nil error shows the crawl was skipped.
	if err := w.Work(t.Context(), &river.Job[CrawlArgs]{Args: CrawlArgs{}}); err != nil {
		t.Fatalf("scheduled crawl before the first: %v", err)
	}
	readErr = errors.New("db down")
	if err := w.Work(t.Context(), &river.Job[CrawlArgs]{Args: CrawlArgs{}}); !errors.Is(err, readErr) {
		t.Fatalf("read error = %v", err)
	}
}

// The scheduled crawl is due an interval after the last crawl started, whenever the worker came up (#800): never
// before the first crawl, and not while one waits or runs.
func TestCrawlDue(t *testing.T) {
	now := time.Date(2026, 12, 18, 12, 0, 0, 0, time.UTC)
	cases := []struct {
		name       string
		last       time.Time
		ok, busy   bool
		wantInsert bool
	}{
		{"no crawl yet", time.Time{}, false, false, false},
		{"started recently", now.Add(-5 * time.Hour), true, false, false},
		{"due", now.Add(-6 * time.Hour), true, false, true},
		{"overdue after a restart", now.Add(-17 * time.Hour), true, false, true},
		{"crawl waits or runs", now.Add(-7 * time.Hour), true, true, false},
	}
	for _, c := range cases {
		var inserted []river.JobArgs
		w := &crawlDueWorker{interval: 6 * time.Hour, now: func() time.Time { return now },
			last:   func(context.Context) (time.Time, bool, error) { return c.last, c.ok, nil },
			busy:   func(context.Context) (bool, error) { return c.busy, nil },
			insert: func(_ context.Context, a river.JobArgs) error { inserted = append(inserted, a); return nil }}
		if err := w.Work(t.Context(), &river.Job[CrawlDueArgs]{}); err != nil {
			t.Fatalf("%s: %v", c.name, err)
		}
		if got := len(inserted) == 1 && inserted[0] == (CrawlArgs{}); got != c.wantInsert || len(inserted) > 1 {
			t.Errorf("%s: inserted %v", c.name, inserted)
		}
	}
	readErr := errors.New("db down")
	w := &crawlDueWorker{interval: time.Hour, now: time.Now,
		last: func(context.Context) (time.Time, bool, error) { return time.Time{}, false, readErr }}
	if err := w.Work(t.Context(), &river.Job[CrawlDueArgs]{}); !errors.Is(err, readErr) {
		t.Fatalf("read error = %v", err)
	}
}

// A job of the discover queue does not start while a crawl waits or runs: it comes back a minute later without
// using an attempt; otherwise it runs.
func TestBesideCrawl(t *testing.T) {
	ran := false
	work := func(context.Context) error { ran = true; return nil }
	busy := func(context.Context) (bool, error) { return true, nil }
	var snooze *river.JobSnoozeError
	if err := besideCrawl(t.Context(), busy, work); !errors.As(err, &snooze) || snooze.Duration != crawlWait || ran {
		t.Fatalf("crawl busy: %v, ran %v", err, ran)
	}
	idle := func(context.Context) (bool, error) { return false, nil }
	if err := besideCrawl(t.Context(), idle, work); err != nil || !ran {
		t.Fatalf("no crawl: %v, ran %v", err, ran)
	}
}

// A background job on the crawl queue stops for a waiting crawl and comes back after it without using an attempt;
// with no crawl waiting, or when the look fails, it runs to its end (#752).
func TestStepAside(t *testing.T) {
	waits := func(context.Context) (bool, error) { return true, nil }
	err := stepAside(t.Context(), waits, time.Millisecond, func(ctx context.Context) error {
		<-ctx.Done()
		return ctx.Err()
	})
	var snooze *river.JobSnoozeError
	if !errors.As(err, &snooze) || snooze.Duration != 0 {
		t.Fatalf("crawl waits: %v", err)
	}
	ended := errors.New("ended")
	fails := func(context.Context) (bool, error) { return false, errors.New("db down") }
	for _, look := range []func(context.Context) (bool, error){nil, fails} {
		err := stepAside(t.Context(), look, time.Millisecond, func(ctx context.Context) error {
			select {
			case <-ctx.Done():
				return ctx.Err()
			case <-time.After(20 * time.Millisecond):
				return ended
			}
		})
		if !errors.Is(err, ended) {
			t.Errorf("no crawl waits: %v", err)
		}
	}
}

// The index read and the career site checks wait for the first crawl someone started and do not hold it up (#507,
// #752).
func TestBackgroundJobsWaitForTheFirstCrawl(t *testing.T) {
	readErr := error(nil)
	crawled := func(context.Context) (bool, error) { return false, readErr }
	// index and sites are nil: touching them would panic, so a snooze shows the job waited.
	tenants := &tenantsWorker{crawled: crawled}
	sites := &careerSitesWorker{crawled: crawled}
	checks := &backlogWorker{crawled: crawled}
	for name, work := range map[string]func() error{
		"tenants": func() error { return tenants.Work(t.Context(), &river.Job[TenantsArgs]{}) },
		"sites":   func() error { return sites.Work(t.Context(), &river.Job[CareerSitesArgs]{}) },
		"checks":  func() error { return checks.Work(t.Context(), &river.Job[BacklogArgs]{}) },
	} {
		readErr = nil
		var snooze *river.JobSnoozeError
		if err := work(); !errors.As(err, &snooze) || snooze.Duration != firstCrawlWait {
			t.Errorf("%s before the first crawl: %v", name, err)
		}
		readErr = errors.New("db down")
		if err := work(); !errors.Is(err, readErr) {
			t.Errorf("%s read error = %v", name, err)
		}
	}
}

// A waiting crawl goes before every other job of the crawl queue (#752), and reading known boards before looking
// for new ones (#754); the index read and the career sites run on the discover queue beside them.
func TestCrawlsGoFirst(t *testing.T) {
	crawl := (CrawlArgs{}).InsertOpts()
	checks := (BacklogArgs{}).InsertOpts()
	for name, o := range map[string]river.InsertOpts{"board_backlog": checks, "ats_tenants": (TenantsArgs{}).InsertOpts(),
		"board_discovery": (BoardDiscoveryArgs{}).InsertOpts(), "career_sites": (CareerSitesArgs{}).InsertOpts()} {
		want := queue.Crawl
		if name == "ats_tenants" || name == "career_sites" {
			want = queue.Discover
		}
		if o.Queue != want || o.Priority <= max(crawl.Priority, 1) {
			t.Errorf("%s: queue %q priority %d, crawl priority %d", name, o.Queue, o.Priority, crawl.Priority)
		}
	}
	if (BoardDiscoveryArgs{}).InsertOpts().Priority <= checks.Priority || (CareerSitesArgs{}).InsertOpts().Priority <= checks.Priority {
		t.Error("searches for new boards go before backlog reads")
	}
}

// A backlog read ends when no board is due; a crawl reads the rest.
func TestBacklogEndsWithoutDueBoards(t *testing.T) {
	w := &backlogWorker{boards: noBoards{}, logger: slog.New(slog.NewTextHandler(io.Discard, nil))}
	// svc is nil: touching it would panic, so a nil error shows the job ended before reading.
	for _, slow := range []bool{false, true} {
		if err := w.Work(t.Context(), &river.Job[BacklogArgs]{Args: BacklogArgs{Slow: slow}}); err != nil {
			t.Fatalf("no due board (slow %v): %v", slow, err)
		}
	}
}

type noBoards struct{}

func (noBoards) DueBoards(context.Context, time.Time, discovery.Part) ([]discovery.Board, error) {
	return nil, nil
}

func TestJobQueueAssignments(t *testing.T) {
	cases := []struct {
		name string
		got  string
		want string
	}{
		{"inbox", (InboxArgs{}).InsertOpts().Queue, queue.Mail},
		{"board_backlog", (BacklogArgs{}).InsertOpts().Queue, queue.Crawl},
		{"board_backlog slow", (BacklogArgs{Slow: true}).InsertOpts().Queue, queue.Slow},
		{"daily_summary", (DailySummaryArgs{}).InsertOpts().Queue, queue.Mail},
		{"search_alert", (SearchAlertArgs{}).InsertOpts().Queue, queue.Mail},
		{"email_bundles", (EmailBundleArgs{}).InsertOpts().Queue, queue.Mail},
		{"plan", (PlanArgs{}).InsertOpts().Queue, queue.Apply},
		{"recover", (RecoverArgs{}).InsertOpts().Queue, queue.Apply},
		{"handoff", (HandoffArgs{}).InsertOpts().Queue, queue.Apply},
	}
	for _, tc := range cases {
		if tc.got != tc.want {
			t.Errorf("%s queue = %q, want %q", tc.name, tc.got, tc.want)
		}
	}
}
