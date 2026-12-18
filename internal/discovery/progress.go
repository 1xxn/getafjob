package discovery

import (
	"slices"
	"sync"
	"time"
)

// Progress is how far a run is, for an admin to watch live (#755).
type Progress struct {
	Run         int64       `json:"run"`
	Kind        string      `json:"kind"`  // crawl, watch or backlog
	Phase       string      `json:"phase"` // read, details, close or done
	Sources     int         `json:"sources"`
	Read        int         `json:"read"`   // sources answered or failed
	Failed      int         `json:"failed"` // of them failed
	Active      []string    `json:"active,omitempty"`
	Listed      int         `json:"listed"`       // postings the read sources listed
	DetailsTodo int         `json:"details_todo"` // detail requests planned so far
	Details     int         `json:"details"`      // of them done, loaded or failed
	Stored      int         `json:"stored"`       // postings stored
	New         int         `json:"new"`
	Started     time.Time   `json:"started"`
	At          time.Time   `json:"at"`
	Lanes       []LaneState `json:"lanes,omitempty"` // the Workday lanes when this was saved
}

// LaneState is what one Workday data center did lately (#802): requests sent in the last 10 minutes, bot checks met
// in the last hour, and until when it rests after one.
type LaneState struct {
	Lane      string    `json:"lane"`
	Requests  int       `json:"requests"`
	Checks    int       `json:"checks"`
	RestUntil time.Time `json:"rest_until,omitzero"`
	// Workday searches of the last hour: their pages, and of those with more than one page how many listed their
	// jobs newest first by the "Posted …" labels and how many did not.
	Searches  int `json:"searches,omitempty"`
	Pages     int `json:"pages,omitempty"`
	Ordered   int `json:"ordered,omitempty"`
	Unordered int `json:"unordered,omitempty"`
	// Requests the reader answered after a bot check (last 10 minutes) and bot checks it met (last hour), ADR 0041.
	Browser       int `json:"browser,omitempty"`
	BrowserChecks int `json:"browser_checks,omitempty"`
}

// Progress phases: sources are read and stored one by one, then the details they left are loaded, then gone jobs
// are closed.
const (
	PhaseRead    = "read"
	PhaseDetails = "details"
	PhaseClose   = "close"
	PhaseDone    = "done"
)

// ProgressFunc receives a copy of a run's progress after every step, one call at a time and often: it must return
// at once (keep the latest, write it elsewhere).
type ProgressFunc func(Progress)

// WithProgress hands the progress of each run to f.
func (s *Service) WithProgress(f ProgressFunc) *Service { s.progress = f; return s }

// tracker keeps a run's progress; a nil tracker does nothing.
type tracker struct {
	mu  sync.Mutex
	p   Progress
	now func() time.Time
	out ProgressFunc
}

func newTracker(out ProgressFunc, now func() time.Time, p Progress) *tracker {
	if out == nil {
		return nil
	}
	t := &tracker{p: p, now: now, out: out}
	t.update(func(*Progress) {})
	return t
}

func (t *tracker) update(f func(*Progress)) {
	if t == nil {
		return
	}
	t.mu.Lock()
	defer t.mu.Unlock()
	f(&t.p)
	t.p.At = t.now()
	p := t.p
	p.Active = slices.Clone(t.p.Active)
	t.out(p)
}

func (t *tracker) start(name string) {
	t.update(func(p *Progress) { p.Active = append(p.Active, name) })
}

func (t *tracker) read(name string, listed int, err error) {
	t.update(func(p *Progress) {
		if i := slices.Index(p.Active, name); i >= 0 {
			p.Active = slices.Delete(p.Active, i, i+1)
		}
		p.Read++
		p.Listed += listed
		if err != nil && !Deferred(errorCode(err)) { // a source without a turn did not fail
			p.Failed++
		}
	})
}

func (t *tracker) phase(phase string) {
	t.update(func(p *Progress) { p.Phase = phase })
}
