package app

import (
	"context"
	"log/slog"
	"sync"
	"time"

	"github.com/1xxn/getafjob/internal/discovery"
)

// progressEvery is how often the progress of running crawls reaches the database (#755).
const progressEvery = 2 * time.Second

// progressSink keeps the latest progress per run and writes it every so often: runs report on every step, the
// database sees one write per run and interval (#755).
type progressSink struct {
	mu     sync.Mutex
	latest map[int64]discovery.Progress
	save   func(context.Context, discovery.Progress) error
	logger *slog.Logger
}

func newProgressSink(save func(context.Context, discovery.Progress) error, logger *slog.Logger) *progressSink {
	return &progressSink{latest: map[int64]discovery.Progress{}, save: save, logger: logger}
}

// report keeps p as the latest progress of its run; it never waits for the database.
func (s *progressSink) report(p discovery.Progress) {
	s.mu.Lock()
	s.latest[p.Run] = p
	s.mu.Unlock()
}

// flush writes what came in since the last flush; a failed write only costs a live update.
func (s *progressSink) flush(ctx context.Context) {
	s.mu.Lock()
	pending := s.latest
	s.latest = map[int64]discovery.Progress{}
	s.mu.Unlock()
	for _, p := range pending {
		if err := s.save(ctx, p); err != nil {
			s.logger.WarnContext(ctx, "crawl progress not saved", "run", p.Run, "err", err)
		}
	}
}

// run flushes every interval until ctx ends, then once more.
func (s *progressSink) run(ctx context.Context, every time.Duration) {
	t := time.NewTicker(every)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			s.flush(context.WithoutCancel(ctx))
			return
		case <-t.C:
			s.flush(ctx)
		}
	}
}
