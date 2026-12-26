package agent

import (
	"cmp"
	"context"
	"sync"
	"time"
)

// slots counts the runs of an agent. A run waiting for the user keeps its browser but frees its slot, so other
// applications go on. Open browsers stay at twice the slots to bound memory: when all are taken and there is work, the
// run that waited longest is parked with what the user typed and goes on later.
type slots struct {
	mu       sync.Mutex
	parallel int
	yield    time.Duration // how long a waiting run's user did nothing before it may have to give its browser to other work
	open     int           // browsers, working or waiting
	moments  int           // how often a run began to wait or its user did something
	waits    map[*wait]struct{}
	changed  chan struct{}
}

// wait is a run that waits for its user.
type wait struct {
	slots   *slots
	touched time.Time // when it began to wait, or the user last did something
	order   int       // of these moments: a clock can give two the same time
	yield   func()    // parks it; nil once called
}

func newSlots(parallel int, yield time.Duration) *slots {
	return &slots{parallel: max(parallel, 1), yield: cmp.Or(yield, time.Minute), waits: map[*wait]struct{}{}, changed: make(chan struct{}, 1)}
}

// free reports whether another run may start.
func (s *slots) free() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.open-len(s.waits) < s.parallel && (s.open < 2*s.parallel || s.idle() != nil)
}

// idle is the run that waited longest without its user doing anything, if that is long enough.
func (s *slots) idle() *wait {
	var first *wait
	for w := range s.waits {
		if w.yield != nil && time.Since(w.touched) >= s.yield && (first == nil || w.order < first.order) {
			first = w
		}
	}
	return first
}

// start adds a run, and parks a waiting one if that makes one browser too many.
func (s *slots) start() {
	s.mu.Lock()
	s.open++
	var yield func()
	if s.open > 2*s.parallel {
		if w := s.idle(); w != nil {
			yield, w.yield = w.yield, nil
		}
	}
	s.mu.Unlock()
	if yield != nil {
		yield()
	}
}

func (s *slots) end() {
	s.mu.Lock()
	s.open--
	s.mu.Unlock()
	s.signal()
}

// room waits until the browser that was given up is closed, at most for limit.
func (s *slots) room(ctx context.Context, limit time.Duration) {
	ctx, cancel := context.WithTimeout(ctx, limit)
	defer cancel()
	t := time.NewTicker(100 * time.Millisecond)
	defer t.Stop()
	for {
		s.mu.Lock()
		ok := s.open <= 2*s.parallel
		s.mu.Unlock()
		if ok {
			return
		}
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		}
	}
}

func (s *slots) signal() {
	select {
	case s.changed <- struct{}{}:
	default:
	}
}

type waitKey struct{}

// startWaiting tells the agent's slots that the run waits for the user; yield parks it when its browser is needed.
func startWaiting(ctx context.Context, yield func()) *wait {
	s, ok := ctx.Value(waitKey{}).(*slots)
	if !ok {
		return nil
	}
	w := &wait{slots: s, touched: time.Now(), yield: yield}
	s.mu.Lock()
	s.moments++
	w.order = s.moments
	s.waits[w] = struct{}{}
	s.mu.Unlock()
	s.signal()
	return w
}

// touch records that the user did something.
func (w *wait) touch() {
	if w == nil {
		return
	}
	w.slots.mu.Lock()
	w.slots.moments++
	w.touched, w.order = time.Now(), w.slots.moments
	w.slots.mu.Unlock()
}

// done ends the wait: the run works again or is over.
func (w *wait) done() {
	if w == nil {
		return
	}
	w.slots.mu.Lock()
	delete(w.slots.waits, w)
	w.slots.mu.Unlock()
	w.slots.signal()
}
