package backup

import (
	"context"
	"os"
	"path/filepath"
	"sync"
	"time"
)

const (
	// night is when the copy, the dump and the check are made: little is sent and crawled then.
	night = 2*time.Hour + 30*time.Minute
	// hourly is how often keys and files are saved.
	hourly = time.Hour
	// again is how long a failed backup waits for the next try.
	again = 15 * time.Minute
)

// Run follows the log of changes and makes every backup when it is due, until ctx ends. A target that cannot be reached
// is tried again: the journal and the alerts tell the operator.
func (s *Service) Run(ctx context.Context) error {
	// What a check left behind that was cut off.
	if left, err := filepath.Glob(filepath.Join(s.set.Dir, checkDir+"*")); err == nil {
		for _, dir := range left {
			_ = os.RemoveAll(dir)
		}
	}
	last := map[Kind]time.Time{}
	for {
		created, err := s.Open(ctx)
		if err == nil && !created {
			last, err = s.journal.Last(ctx)
		}
		if err == nil {
			break
		}
		if ctx.Err() != nil {
			return nil
		}
		s.logger.ErrorContext(ctx, "the place for backups cannot be used", "err", err)
		_ = s.journal.Done(ctx, WAL, Result{}, err)
		if !wait(ctx, time.Minute) {
			return nil
		}
	}

	var wg sync.WaitGroup
	defer wg.Wait()
	wg.Go(func() {
		for ctx.Err() == nil {
			if err := s.receive(ctx); err != nil && ctx.Err() == nil {
				s.logger.WarnContext(ctx, "following the log of changes stopped", "err", err)
			}
			wait(ctx, 5*time.Second)
		}
	})
	// The log goes out on its own beat, also while a long copy runs.
	wg.Go(func() {
		for wait(ctx, s.set.Every) {
			_, _ = s.Now(ctx, WAL) // logged and noted there
		}
	})
	s.nights(ctx, last)
	return nil
}

func (s *Service) nights(ctx context.Context, last map[Kind]time.Time) {
	tried := map[Kind]time.Time{}
	for {
		if s.anew.Swap(false) {
			delete(last, Base)
			delete(tried, Base)
		}
		forget := false
		for _, k := range Kinds {
			if k == WAL || !due(k, last[k], tried[k], s.now().In(s.set.Zone)) {
				continue
			}
			tried[k] = s.now()
			if k == Check { // it needs the log up to the end of the new copy
				_, _ = s.Now(ctx, WAL)
			}
			if _, err := s.Now(ctx, k); err == nil {
				last[k] = s.now()
				forget = forget || k == Check
			}
			if ctx.Err() != nil {
				return
			}
		}
		if forget {
			if err := s.Forget(ctx); err != nil && ctx.Err() == nil {
				s.logger.WarnContext(ctx, "old backups were not removed", "err", err)
			}
		}
		if !wait(ctx, 30*time.Second) {
			return
		}
	}
}

// due reports whether a backup of the kind has to be made now; last is its last success, tried its last try.
func due(k Kind, last, tried, now time.Time) bool {
	if !tried.IsZero() && last.Before(tried) && now.Sub(tried) < again {
		return false
	}
	if k == Keys || k == Files {
		return now.Sub(last) >= hourly
	}
	y, m, d := now.Date()
	begin := time.Date(y, m, d, 0, 0, 0, 0, now.Location()).Add(night)
	if now.Before(begin) {
		begin = time.Date(y, m, d-1, 0, 0, 0, 0, now.Location()).Add(night)
	}
	return last.Before(begin)
}

// wait sleeps for d; false when ctx ended.
func wait(ctx context.Context, d time.Duration) bool {
	select {
	case <-ctx.Done():
		return false
	case <-time.After(d):
		return true
	}
}
