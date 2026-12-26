package agent

import (
	"context"
	"errors"
	"sync"
	"time"
)

// errDraining ends a run because the runner is told to stop.
var errDraining = errors.New("the runner is being stopped")

// runnerStopped is the park reason of such a run (application.RunnerStopped): the server queues it again, or leaves a
// question with its user.
const runnerStopped = "maintenance: the runner is being restarted"

// drain is the end of an agent: its runs, and the signal that no new one starts.
type drain struct {
	mu   sync.Mutex
	on   bool
	stop chan struct{} // closed once draining begins
	runs map[*coordinator]struct{}
}

func (d *drain) init() {
	if d.stop == nil {
		d.stop, d.runs = make(chan struct{}), map[*coordinator]struct{}{}
	}
}

func (d *drain) started() <-chan struct{} {
	d.mu.Lock()
	defer d.mu.Unlock()
	d.init()
	return d.stop
}

// join adds a run and returns how it leaves. One that was leased while draining began ends at once.
func (d *drain) join(c *coordinator) (leave func()) {
	d.mu.Lock()
	defer d.mu.Unlock()
	d.init()
	d.runs[c] = struct{}{}
	if d.on {
		c.interrupt()
	}
	return func() {
		d.mu.Lock()
		defer d.mu.Unlock()
		delete(d.runs, c)
	}
}

// begin interrupts all runs and reports how many are left.
func (d *drain) begin() int {
	d.mu.Lock()
	defer d.mu.Unlock()
	d.init()
	if !d.on {
		d.on = true
		close(d.stop)
		for c := range d.runs {
			c.interrupt()
		}
	}
	return len(d.runs)
}

// Working counts the runs that are going on.
func (a *Agent) Working() int {
	a.drain.mu.Lock()
	defer a.drain.mu.Unlock()
	return len(a.drain.runs)
}

// Drain prepares the end of the runner: it leases nothing more, runs that fill in a form or wait end and go on later, and
// one that is submitting finishes. It returns once no run is left; when ctx ends before, its error says that a submit has
// no result yet. Run returns by itself then. There is no way back.
func (a *Agent) Drain(ctx context.Context) error {
	t := time.NewTicker(100 * time.Millisecond)
	defer t.Stop()
	for a.drain.begin() > 0 {
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-t.C:
		}
	}
	return nil
}

// begin marks the run as submitting; false when it must not begin any more.
func (c *coordinator) begin() bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.submitting = !c.draining
	return c.submitting
}

// settled marks the end of a submit whose result the server knows.
func (c *coordinator) settled() {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.submitting = false
	if c.draining {
		c.stop(errDraining)
	}
}

func (c *coordinator) busy() bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.submitting
}

// interrupt ends the run now, or once its submit is settled.
func (c *coordinator) interrupt() {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.draining = true
	if !c.submitting && c.stop != nil {
		c.stop(errDraining)
	}
}
