package agent

import (
	"context"
	"errors"
	"sync"
	"time"
)

// errStalled ends a run whose page hangs.
var errStalled = errors.New("the page stopped responding")

// maxWork bounds the time a run works, without the time it waits for somebody.
const maxWork = 15 * time.Minute

func (a *Agent) stall() time.Duration {
	if a.Stall > 0 {
		return a.Stall
	}
	return 2 * time.Minute
}

// pulse notices when a run makes no progress any more. Without it a page that hangs would hold its browser until the
// lease ends.
type pulse struct {
	mu      sync.Mutex
	last    time.Time
	worked  time.Duration
	resting bool
	cancel  context.CancelCauseFunc
}

// watch returns a context that ends with errStalled when no beat came for stall while the run works.
func watch(ctx context.Context, stall time.Duration) (context.Context, *pulse) {
	ctx, cancel := context.WithCancelCause(ctx)
	p := &pulse{last: time.Now(), cancel: cancel}
	every := max(stall/20, 50*time.Millisecond)
	go func() {
		t := time.NewTicker(every)
		defer t.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-t.C:
				if p.dead(stall, every) {
					cancel(errStalled)
				}
			}
		}
	}()
	return ctx, p
}

func (p *pulse) dead(stall, tick time.Duration) bool {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.resting {
		return false
	}
	p.worked += tick
	return time.Since(p.last) > stall || p.worked > maxWork
}

// beat records progress.
func (p *pulse) beat() {
	p.mu.Lock()
	p.last = time.Now()
	p.mu.Unlock()
}

// rest stops the clock while the run waits for somebody.
func (p *pulse) rest(on bool) {
	p.mu.Lock()
	p.resting, p.last = on, time.Now()
	p.mu.Unlock()
}

func (p *pulse) stop() { p.cancel(nil) }
