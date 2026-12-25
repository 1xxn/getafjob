// Package presence knows whether a user is in front of the app right now: a run that needs a person only keeps its
// browser open while somebody is there.
package presence

import (
	"sync"
	"time"

	"github.com/google/uuid"
)

// How long after a request a user counts as there: a page that is still open may be read for a while, without one they
// have probably left.
const (
	afterRequest = 2 * time.Minute
	withPage     = 10 * time.Minute
)

// Tracker follows the requests and open pages of users. The zero value is ready.
type Tracker struct {
	mu    sync.Mutex
	last  map[uuid.UUID]time.Time
	pages map[uuid.UUID]int
	now   func() time.Time // nil: time.Now
}

func (t *Tracker) clock() time.Time {
	if t.now != nil {
		return t.now()
	}
	return time.Now()
}

// Seen records that the user did something.
func (t *Tracker) Seen(user uuid.UUID) {
	t.mu.Lock()
	defer t.mu.Unlock()
	now := t.clock()
	if t.last == nil {
		t.last = map[uuid.UUID]time.Time{}
	}
	for u, at := range t.last {
		if now.Sub(at) > withPage {
			delete(t.last, u)
		}
	}
	t.last[user] = now
}

// Open records an open page of the user until the returned func is called.
func (t *Tracker) Open(user uuid.UUID) (closed func()) {
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.pages == nil {
		t.pages = map[uuid.UUID]int{}
	}
	t.pages[user]++
	return sync.OnceFunc(func() {
		t.mu.Lock()
		defer t.mu.Unlock()
		if t.pages[user]--; t.pages[user] <= 0 {
			delete(t.pages, user)
		}
	})
}

// Here reports whether the user is in front of the app: they did something a moment ago, or a while ago with a page
// still open.
func (t *Tracker) Here(user uuid.UUID) bool {
	t.mu.Lock()
	defer t.mu.Unlock()
	at, ok := t.last[user]
	if !ok {
		return false
	}
	idle := t.clock().Sub(at)
	return idle < afterRequest || t.pages[user] > 0 && idle < withPage
}
