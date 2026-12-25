package foresight

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"runtime"
	"sync"
	"time"

	"github.com/google/uuid"
)

// How long a known form is used before it is read again. A changed posting is read again at once.
const (
	againRead    = 7 * 24 * time.Hour
	againNone    = 14 * 24 * time.Hour
	againBlocked = 30 * 24 * time.Hour
	againFailed  = 6 * time.Hour // the site did not answer, or its form was not understood
	// A site that refuses is left alone: it may see many readers, and this one is not worth its trouble.
	restRefused = 3 * time.Hour
)

// A reading run looks at jobsPerRun jobs and asks for at most formsPerRun forms, of one site at most formsPerSite, within
// readBudget.
const (
	jobsPerRun   = 2000
	formsPerRun  = 400
	formsPerSite = 120
	readBudget   = 10 * time.Minute
)

// checksPerRound is how many forms are checked and stored at once; the best fitting jobs come first.
const checksPerRound = 300

// Store keeps known forms, and per user what of them is open (row-level security).
type Store interface {
	// Unread lists the jobs that agents of any user could choose and whose form is not known, or due again: the best fit
	// first (system role).
	Unread(ctx context.Context, now time.Time, limit int) ([]Job, error)
	// Form returns the known form of a job; ErrNotFound without one.
	Form(ctx context.Context, jobID int64) (Form, error)
	// Job returns a job; ErrNotFound without one.
	Job(ctx context.Context, jobID int64) (Job, error)
	// SaveForm stores the form of a job as it is posted now, to be read again at next.
	SaveForm(ctx context.Context, f Form, next time.Time) error

	// Unchecked lists the user's jobs with a known form that was not checked, or checked on another basis or form.
	Unchecked(ctx context.Context, userID uuid.UUID, basis string, limit int) ([]Pending, error)
	SaveChecks(ctx context.Context, userID uuid.UUID, basis string, cs []Check, at time.Time) error

	// Standings counts how the user's jobs stand, all of them and those with at least strong.
	Standings(ctx context.Context, userID uuid.UUID, strong int) (map[Standing]Count, error)
	// Candidates lists the user's jobs of some standings with at least minScore, best first.
	Candidates(ctx context.Context, userID uuid.UUID, s []Standing, minScore, limit int) ([]Candidate, error)
	// Asked lists the user's jobs with open questions, best first.
	Asked(ctx context.Context, userID uuid.UUID) ([]Asked, error)
	// Undecided reports a user for whom no form is ready although some were never looked at.
	Undecided(ctx context.Context, userID uuid.UUID) (bool, error)
	// Lacking counts the technologies that jobs with the user's titles ask for and the profile does not name.
	Lacking(ctx context.Context, userID uuid.UUID) ([]SkillAsk, error)
	Planned(ctx context.Context, userID uuid.UUID) ([]Planned, error)

	// ClaimQuestion records at as the time a question was pushed, unless one was pushed since.
	ClaimQuestion(ctx context.Context, userID uuid.UUID, since, at time.Time) (bool, error)
	// Dismissed is what the user does not want to be asked, sealed; nil without anything.
	Dismissed(ctx context.Context, userID uuid.UUID) ([]byte, error)
	SaveDismissed(ctx context.Context, userID uuid.UUID, sealed []byte) error
}

// Count counts jobs, and the strong fits among them.
type Count struct{ Jobs, Strong int }

// Pending is a form to check.
type Pending struct {
	Job  Job
	Form Form
}

// Check is the result for one form.
type Check struct {
	JobID    int64
	FormHash string
	Fit      Fit
}

// Asked is a job with open questions.
type Asked struct {
	JobID   int64
	Company string
	Score   int
	Open    []Question
}

// Parts are what the service works with.
type Parts struct {
	Store   Store
	Reader  Reader // only ReadForms needs it
	Checker Checker
	Sealer  Sealer
	// Stopped lists the applications of a user that stopped for questions.
	Stopped func(ctx context.Context, userID uuid.UUID) ([]Asked, error)
	// Accounts reports whether the agent may open accounts with employers for the user. Without that, jobs that need one
	// are left to them.
	Accounts func(ctx context.Context, userID uuid.UUID) (bool, error)
}

// Service reads forms and tells what they mean for a user.
type Service struct {
	Parts
	now func() time.Time

	mu   sync.Mutex
	rest map[string]time.Time // sites left alone until then
}

// NewService returns the service.
func NewService(p Parts) *Service {
	return &Service{Parts: p, now: time.Now, rest: map[string]time.Time{}}
}

// WithClock sets the clock (tests).
func (s *Service) WithClock(now func() time.Time) *Service { s.now = now; return s }

// ReadStats counts a reading run.
type ReadStats struct {
	Read, Known, Failed int // Known: settled without a request
	Refused             int // sites that did not want to be read, or not now
}

// ReadForms reads the forms of the jobs that agents could choose, each site one request after the other and all sites
// beside each other, until the budget is used up.
func (s *Service) ReadForms(ctx context.Context) (ReadStats, error) {
	var st ReadStats
	jobs, err := s.Store.Unread(ctx, s.now(), jobsPerRun)
	if err != nil {
		return st, err
	}
	sites, chosen := map[string][]Job{}, 0
	var errs []error
	for _, j := range jobs {
		site, known := s.Reader.Plan(j)
		if site == "" {
			next := againBlocked
			if known == None {
				next = againNone
			}
			errs = append(errs, s.Store.SaveForm(ctx, Form{JobID: j.ID, State: known, ReadAt: s.now()}, s.now().Add(next)))
			st.Known++
			continue
		}
		if chosen < formsPerRun && len(sites[site]) < formsPerSite && !s.resting(site) {
			sites[site] = append(sites[site], j)
			chosen++
		}
	}
	budget, cancel := context.WithTimeout(ctx, readBudget)
	defer cancel()
	var wg sync.WaitGroup
	var mu sync.Mutex
	for site, list := range sites {
		wg.Go(func() {
			for _, j := range list {
				if budget.Err() != nil {
					return
				}
				err := s.read(budget, ctx, site, j)
				mu.Lock()
				switch {
				case err == nil:
					st.Read++
				case errors.Is(err, ErrRefused), errors.Is(err, ErrBusy):
					st.Refused++
				case budget.Err() != nil:
				default:
					st.Failed++
				}
				mu.Unlock()
				if errors.Is(err, ErrRefused) || errors.Is(err, ErrBusy) {
					return
				}
			}
		})
	}
	wg.Wait()
	return st, errors.Join(append(errs, ctx.Err())...)
}

// read reads one form within ctx and stores what came of it within keep.
func (s *Service) read(ctx, keep context.Context, site string, j Job) error {
	fields, err := s.Reader.Fields(ctx, j)
	now := s.now()
	f, next := Form{JobID: j.ID, State: Read, ReadAt: now, Fields: clean(fields)}, againRead
	switch {
	case errors.Is(err, ErrRefused):
		s.mu.Lock()
		s.rest[site] = now.Add(restRefused)
		s.mu.Unlock()
		return err
	case errors.Is(err, ErrBusy):
		return err
	case ctx.Err() != nil:
		return ctx.Err()
	case errors.Is(err, ErrGone):
		f, next, err = Form{JobID: j.ID, State: None, ReadAt: now}, againNone, nil
	case errors.Is(err, ErrCheck):
		f, next, err = Form{JobID: j.ID, State: Blocked, ReadAt: now}, againBlocked, nil
	case err != nil:
		f, next = Form{JobID: j.ID, State: None, ReadAt: now}, againFailed
	case len(f.Fields) == 0:
		f.State, next, err = None, againFailed, fmt.Errorf("foresight: %s: no fields", site)
	}
	f.Hash = hashOf(f.Fields)
	return errors.Join(err, s.Store.SaveForm(keep, f, now.Add(next)))
}

func (s *Service) resting(site string) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.rest[site].After(s.now())
}

// FormSeen records what a run saw of a form, page by page, so that forms no reader reaches become known by use. A form a
// reader knows is complete already and stays; that a site wants a person or an account counts always. ErrNotFound reports
// a job that is gone.
func (s *Service) FormSeen(ctx context.Context, jobID int64, state string, fields []Field) error {
	f := Form{JobID: jobID, State: State(state), ReadAt: s.now(), Seen: true}
	switch f.State {
	case Read, Blocked, Account:
	default:
		return nil // that a run saw no form says nothing about the next one
	}
	before, err := s.Store.Form(ctx, jobID)
	if err != nil && !errors.Is(err, ErrNotFound) {
		return err
	}
	next := againBlocked
	if f.State == Read {
		if before.State == Read && !before.Seen {
			return nil
		}
		f.Fields = clean(fields)
		if before.State == Read {
			f.Fields = clean(merge(before.Fields, f.Fields))
		}
		if f.Hash = hashOf(f.Fields); f.Hash == "" || before.State == Read && f.Hash == before.Hash {
			return nil
		}
	}
	return s.Store.SaveForm(ctx, f, s.now().Add(next))
}

// Refresh checks the known forms of the jobs the user's agent could choose, as far as the user's answers or a form
// changed since, and returns how many it checked.
func (s *Service) Refresh(ctx context.Context, userID uuid.UUID) (int, error) {
	a, err := s.Checker.Applicant(ctx, userID)
	if err != nil {
		return 0, err
	}
	n := 0
	for {
		todo, err := s.Store.Unchecked(ctx, userID, a.Basis(), checksPerRound)
		if err != nil || len(todo) == 0 {
			return n, err
		}
		checks, errs := make([]Check, len(todo)), make([]error, len(todo))
		var wg sync.WaitGroup
		slots := make(chan struct{}, runtime.GOMAXPROCS(0))
		for i, p := range todo {
			slots <- struct{}{}
			wg.Go(func() {
				defer func() { <-slots }()
				fit, err := a.Fit(ctx, p.Job, p.Form.Fields)
				checks[i], errs[i] = Check{JobID: p.Job.ID, FormHash: p.Form.Hash, Fit: fit}, err
			})
		}
		wg.Wait()
		if err := errors.Join(errs...); err != nil {
			return n, err
		}
		if err := s.Store.SaveChecks(ctx, userID, a.Basis(), checks, s.now()); err != nil {
			return n, err
		}
		if n += len(todo); len(todo) < checksPerRound {
			return n, nil
		}
	}
}

// Undecided reports a user for whom reading more forms may still find one the agent can fill in alone.
func (s *Service) Undecided(ctx context.Context, userID uuid.UUID) (bool, error) {
	return s.Store.Undecided(ctx, userID)
}

// Outlook counts how the jobs of the user stand.
func (s *Service) Outlook(ctx context.Context, userID uuid.UUID) (Outlook, error) {
	accounts, err := s.Accounts(ctx, userID)
	if err != nil {
		return Outlook{}, err
	}
	n, err := s.Store.Standings(ctx, userID, StrongFit)
	if err != nil {
		return Outlook{}, err
	}
	o := Outlook{Ready: n[Ready].Jobs, Unknown: n[Unknown].Jobs, Waiting: n[Waiting].Jobs, Misfit: n[Misfit].Jobs, ByHand: n[ByHand].Strong}
	if accounts {
		o.Unknown += n[NeedsSite].Jobs
	} else {
		o.ByHand += n[NeedsSite].Strong
	}
	return o, nil
}

// ByHand lists the strong fits only the user gets through to: behind a bot check, or with an account the agent may not
// open.
func (s *Service) ByHand(ctx context.Context, userID uuid.UUID, limit int) ([]Candidate, error) {
	accounts, err := s.Accounts(ctx, userID)
	if err != nil {
		return nil, err
	}
	of := []Standing{ByHand}
	if !accounts {
		of = append(of, NeedsSite)
	}
	return s.Store.Candidates(ctx, userID, of, StrongFit, limit)
}

// LeftOut lists the jobs that are not for the user although they looked like it, with the reason.
func (s *Service) LeftOut(ctx context.Context, userID uuid.UUID, limit int) ([]Candidate, error) {
	return s.Store.Candidates(ctx, userID, []Standing{Misfit}, 0, limit)
}

// Planned lists the applications the agent starts next on its own.
func (s *Service) Planned(ctx context.Context, userID uuid.UUID) ([]Planned, error) {
	return s.Store.Planned(ctx, userID)
}

// Preview is what an application to the job would carry, as far as its form is known; ErrNotFound when it is not.
func (s *Service) Preview(ctx context.Context, userID uuid.UUID, jobID int64) ([]Entry, error) {
	f, err := s.Store.Form(ctx, jobID)
	if err != nil {
		return nil, err
	}
	if f.State != Read {
		return nil, ErrNotFound
	}
	j, err := s.Store.Job(ctx, jobID)
	if err != nil {
		return nil, err
	}
	a, err := s.Checker.Applicant(ctx, userID)
	if err != nil {
		return nil, err
	}
	return a.Preview(ctx, j, f.Fields)
}

// questionEvery is how often a question may reach the user as a notification.
const questionEvery = 24 * time.Hour

// MayPush reports whether a question may go to the user as a notification now, and counts it: at most one a day, the
// others wait quietly.
func (s *Service) MayPush(ctx context.Context, userID uuid.UUID) (bool, error) {
	now := s.now()
	return s.Store.ClaimQuestion(ctx, userID, now.Add(-questionEvery), now)
}

const dismissPurpose = "foresight"

// Dismiss remembers that the user does not want to hear of an Unlock or SkillAsk again.
func (s *Service) Dismiss(ctx context.Context, userID uuid.UUID, key string) error {
	keys, err := s.dismissed(ctx, userID)
	if err != nil || keys[key] || key == "" || len(key) > 100 {
		return err
	}
	keys[key] = true
	b, err := json.Marshal(keys)
	if err != nil {
		return err
	}
	sealed, err := s.Sealer.Seal(ctx, userID, dismissPurpose, b)
	if err != nil {
		return err
	}
	return s.Store.SaveDismissed(ctx, userID, sealed)
}

func (s *Service) dismissed(ctx context.Context, userID uuid.UUID) (map[string]bool, error) {
	out := map[string]bool{}
	sealed, err := s.Store.Dismissed(ctx, userID)
	if err != nil || len(sealed) == 0 {
		return out, err
	}
	b, err := s.Sealer.Open(ctx, userID, dismissPurpose, sealed)
	if err != nil {
		return nil, err
	}
	return out, json.Unmarshal(b, &out)
}
