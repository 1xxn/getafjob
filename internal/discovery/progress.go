package discovery

import (
	"slices"
	"sync"
	"time"
)

// Progress is how far a run is, for an admin to watch live (#755).
type Progress struct {
	Run         int64     `json:"run"`
	Kind        string    `json:"kind"`  // crawl, watch or backlog
	Phase       string    `json:"phase"` // read, details, close or done
	Sources     int       `json:"sources"`
	Read        int       `json:"read"`   // sources answered or failed
	Failed      int       `json:"failed"` // of them failed
	Active      []string  `json:"active,omitempty"`
	Listed      int       `json:"listed"`       // postings the read sources listed
	DetailsTodo int       `json:"details_todo"` // detail requests planned so far
	Details     int       `json:"details"`      // of them done, loaded or failed
	Stored      int       `json:"stored"`       // postings stored
	New         int       `json:"new"`
	Started     time.Time `json:"started"`
	At          time.Time `json:"at"`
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
		if err != nil {
			p.Failed++
		}
	})
}

func (t *tracker) phase(phase string) {
	t.update(func(p *Progress) { p.Phase = phase })
}
