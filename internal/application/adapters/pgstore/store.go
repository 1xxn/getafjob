// Package pgstore implements application.Store on PostgreSQL; every call runs in the user's own transaction.
package pgstore

//go:generate go tool sqlc generate -f ../../../../sqlc.yaml

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"slices"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/1xxn/getafjob/internal/application"
	"github.com/1xxn/getafjob/internal/application/adapters/pgstore/q"
	"github.com/1xxn/getafjob/internal/platform/applymode"
	"github.com/1xxn/getafjob/internal/platform/db"
)

// Store is the PostgreSQL application store.
type Store struct {
	pool   *pgxpool.Pool
	sealer application.Sealer // nil: steps keep only their outline (tools that never show them)
}

var _ application.Store = (*Store)(nil)

// New returns a store on pool (application role).
func New(pool *pgxpool.Pool) *Store { return &Store{pool: pool} }

// WithSealer keeps the page data of run steps, sealed with the user's key.
func (s *Store) WithSealer(sealer application.Sealer) *Store { s.sealer = sealer; return s }

func stepPurpose(runID uuid.UUID) string { return "step:" + runID.String() }

// SealSteps seals steps stored in the clear by older versions and returns how many; 0: none are left.
func (s *Store) SealSteps(ctx context.Context) (n int, err error) {
	if s.sealer == nil {
		return 0, nil
	}
	var rows []q.UnsealedCheckpointsRow
	if err := db.InSystemTx(ctx, s.pool, func(tx pgx.Tx) error {
		rows, err = q.New(tx).UnsealedCheckpoints(ctx)
		return err
	}); err != nil {
		return 0, err
	}
	for _, r := range rows {
		sealed, err := s.sealer.Seal(ctx, r.UserID, stepPurpose(r.RunID), r.Data)
		if err != nil {
			return n, err
		}
		if err := s.user(ctx, r.UserID, func(qs *q.Queries) error {
			return qs.SealCheckpoint(ctx, q.SealCheckpointParams{ID: r.ID, UserID: r.UserID, Data: application.Outline(r.Data), Sealed: sealed})
		}); err != nil {
			return n, err
		}
		n++
	}
	return n, nil
}

// PurgeSteps removes the steps of runs before a time, except what was sent (system role).
func (s *Store) PurgeSteps(ctx context.Context, before time.Time) (n int64, err error) {
	err = db.InSystemTx(ctx, s.pool, func(tx pgx.Tx) error {
		n, err = q.New(tx).PurgeCheckpoints(ctx, before)
		return err
	})
	return n, err
}

func (s *Store) user(ctx context.Context, userID uuid.UUID, fn func(*q.Queries) error) error {
	return db.InUserTx(ctx, s.pool, userID, func(tx pgx.Tx) error { return fn(q.New(tx)) })
}

// Create returns the application of the user for the job, creating it if needed.
func (s *Store) Create(ctx context.Context, userID uuid.UUID, jobID int64, state application.State, at time.Time) (
	id uuid.UUID, err error,
) {
	err = s.user(ctx, userID, func(qs *q.Queries) error {
		id, err = qs.CreateApplication(ctx, q.CreateApplicationParams{UserID: userID, JobID: jobID, State: string(state), CreatedAt: at})
		return err
	})
	return id, err
}

// Get loads an application of the user.
func (s *Store) Get(ctx context.Context, userID, id uuid.UUID) (a application.App, err error) {
	err = s.user(ctx, userID, func(qs *q.Queries) error {
		r, err := qs.GetApplication(ctx, q.GetApplicationParams{ID: id, UserID: userID})
		if errors.Is(err, pgx.ErrNoRows) {
			return application.ErrNotFound
		}
		var reasons []application.Reason
		for _, re := range r.ApprovalReasons {
			reasons = append(reasons, application.Reason(re))
		}
		a = application.App{
			ID:              r.ID,
			JobID:           r.JobID,
			State:           application.State(r.State),
			Version:         r.Version,
			UpdatedAt:       r.UpdatedAt,
			ApprovalAsked:   r.ApprovalAskedAt,
			ApprovalReasons: reasons,
			Approved:        r.ApprovedAt,
			CvDocumentID:    r.CvDocumentID,
			Attempted:       r.Attempted,
			HandedOver:      r.HandedOver,
			Wanted:          r.WantedAt,
			Retries:         int(r.Retries),
			RetryAt:         r.RetryAt,
			PlaceAt:         r.PlaceAt,
		}
		return err
	})
	return a, err
}

// ByJob returns the user's application for a specific job if one exists.
func (s *Store) ByJob(ctx context.Context, userID uuid.UUID, jobID int64) (a application.App, err error) {
	err = s.user(ctx, userID, func(qs *q.Queries) error {
		r, err := qs.GetApplicationByJob(ctx, q.GetApplicationByJobParams{JobID: jobID, UserID: userID})
		if errors.Is(err, pgx.ErrNoRows) {
			return application.ErrNotFound
		}
		if err != nil {
			return err
		}
		var reasons []application.Reason
		for _, re := range r.ApprovalReasons {
			reasons = append(reasons, application.Reason(re))
		}
		a = application.App{
			ID:              r.ID,
			JobID:           r.JobID,
			State:           application.State(r.State),
			Version:         r.Version,
			UpdatedAt:       r.UpdatedAt,
			ApprovalAsked:   r.ApprovalAskedAt,
			ApprovalReasons: reasons,
			Approved:        r.ApprovedAt,
			CvDocumentID:    r.CvDocumentID,
			Attempted:       r.Attempted,
			HandedOver:      r.HandedOver,
			Wanted:          r.WantedAt,
			Retries:         int(r.Retries),
			RetryAt:         r.RetryAt,
			PlaceAt:         r.PlaceAt,
		}
		return nil
	})
	return a, err
}

// SetCvDocument sets or clears the chosen CV variant for an application.
func (s *Store) SetCvDocument(ctx context.Context, userID, appID uuid.UUID, cvID *uuid.UUID, at time.Time) error {
	return s.user(ctx, userID, func(qs *q.Queries) error {
		n, err := qs.SetCvDocument(ctx, q.SetCvDocumentParams{
			ID:           appID,
			UserID:       userID,
			CvDocumentID: cvID,
			Now:          at,
		})
		if err != nil {
			return err
		}
		if n == 0 {
			return application.ErrNotFound
		}
		return nil
	})
}

// SetJobCvDocument sets or creates an application for the job with the chosen CV variant.
func (s *Store) SetJobCvDocument(ctx context.Context, userID uuid.UUID, jobID int64, cvID *uuid.UUID, at time.Time) (id uuid.UUID, err error) {
	err = s.user(ctx, userID, func(qs *q.Queries) error {
		id, err = qs.SetJobCvDocument(ctx, q.SetJobCvDocumentParams{
			UserID:       userID,
			JobID:        jobID,
			CvDocumentID: cvID,
			Now:          at,
		})
		return err
	})
	return id, err
}

// Questions returns the questions from the latest ask event of the application.
func (s *Store) Questions(ctx context.Context, userID, id uuid.UUID) (out []application.Question, err error) {
	err = s.user(ctx, userID, func(qs *q.Queries) error {
		evs, err := qs.Events(ctx, q.EventsParams{ApplicationID: id, UserID: userID})
		if err != nil {
			return err
		}
		for i := len(evs) - 1; i >= 0; i-- {
			if evs[i].Event != string(application.EvAsk) {
				continue
			}
			out, err = questionsOf(evs[i].Detail)
			return err
		}
		return nil
	})
	return out, err
}

// questionsOf reads the questions of an ask event.
func questionsOf(detail []byte) ([]application.Question, error) {
	var d struct {
		Questions []application.Question `json:"questions"`
	}
	err := json.Unmarshal(detail, &d)
	return d.Questions, err
}

// Waiting lists the user's applications whose last run asked something, oldest first.
func (s *Store) Waiting(ctx context.Context, userID uuid.UUID) (out []application.Waiting, err error) {
	err = s.user(ctx, userID, func(qs *q.Queries) error {
		rows, err := qs.WaitingQuestions(ctx, userID)
		if err != nil {
			return err
		}
		for _, r := range rows {
			questions, err := questionsOf(r.Asked)
			if err != nil {
				return err
			}
			w := application.Waiting{ID: r.ID, UserID: userID, JobID: r.JobID, State: application.State(r.State), Title: r.Title,
				Company: r.Company, Since: r.UpdatedAt, HandoffUntil: r.HandoffUntil, Questions: questions}
			if w.State == application.Parked {
				w.Stop = application.StopOf(r.Reason)
			}
			out = append(out, w)
		}
		return nil
	})
	return out, err
}

// account reads what the right to send and the plan of a user rest on.
func account(ctx context.Context, qs *q.Queries, userID uuid.UUID) (a application.Account, err error) {
	r, err := qs.Account(ctx, userID)
	if errors.Is(err, pgx.ErrNoRows) {
		return a, nil // the account is gone: it may not send
	}
	a = application.Account{Created: r.CreatedAt, MaySend: r.MaySend, SentBefore: int(r.SentBefore), BeforeUntil: r.BeforeUntil}
	if r.PerMonth != nil {
		a.Plan = &application.Plan{PerMonth: int(*r.PerMonth), Until: r.Until}
	}
	return a, err
}

func places(ctx context.Context, qs *q.Queries, userID uuid.UUID, a application.Account, lim application.Limits, now time.Time) (p application.Places, err error) {
	n, since := lim.Allowance(a, now)
	r, err := qs.PlaceCounts(ctx, q.PlaceCountsParams{UserID: userID, Since: since, UnderWay: application.SubmitUnderWay(now)})
	p = application.Places{PerMonth: n, Sent: int(r.Sent), Held: int(r.Held), Waiting: int(r.Waiting)}
	if a.Plan == nil && a.BeforeUntil != nil && now.Before(*a.BeforeUntil) && a.SentBefore > 0 {
		p.Sent += a.SentBefore
		if r.Sent == 0 {
			p.FreeAt = a.BeforeUntil
			return p, err
		}
	}
	if p.Sent > 0 {
		at := r.Oldest.Add(application.PlanWindow)
		// The first month may have its own number; after it the count starts anew.
		if first := a.Created.Add(application.PlanWindow); a.Plan == nil && lim.FirstMonth > 0 && now.Before(first) && first.Before(at) {
			at = first
		}
		p.FreeAt = &at
	}
	return p, err
}

// Places counts the places of the user's plan.
func (s *Store) Places(ctx context.Context, userID uuid.UUID, lim application.Limits, now time.Time) (p application.Places, err error) {
	err = s.user(ctx, userID, func(qs *q.Queries) error {
		a, err := account(ctx, qs, userID)
		if err != nil {
			return err
		}
		p, err = places(ctx, qs, userID, a, lim, now)
		return err
	})
	return p, err
}

// GivePlaces gives free places to queued applications that wait for one.
func (s *Store) GivePlaces(ctx context.Context, userID uuid.UUID, lim application.Limits, now time.Time) (n int, err error) {
	err = s.user(ctx, userID, func(qs *q.Queries) error {
		if err := qs.LockAccount(ctx, userID); err != nil {
			return err
		}
		a, err := account(ctx, qs, userID)
		if err != nil {
			return err
		}
		p, err := places(ctx, qs, userID, a, lim, now)
		if err != nil || p.Waiting == 0 {
			return err
		}
		give := p.Waiting
		if left, limited := p.Left(); limited {
			give = min(give, left)
		}
		c, err := qs.GivePlaces(ctx, q.GivePlacesParams{UserID: userID, Now: now, N: int32(give)}) //nolint:gosec // a user's applications
		n = int(c)
		return err
	})
	return n, err
}

// SetSendingStopped stops everything for an account since at, or allows it again (system role).
func (s *Store) SetSendingStopped(ctx context.Context, userID uuid.UUID, at *time.Time) error {
	return s.mark(ctx, func(qs *q.Queries) (int64, error) {
		return qs.SetSendingStopped(ctx, q.SetSendingStoppedParams{UserID: userID, At: at})
	})
}

// SetDeleting stops everything for an account that is being deleted since at, or allows it again (system role).
func (s *Store) SetDeleting(ctx context.Context, userID uuid.UUID, at *time.Time) error {
	return s.mark(ctx, func(qs *q.Queries) (int64, error) {
		return qs.SetDeleting(ctx, q.SetDeletingParams{UserID: userID, At: at})
	})
}

func (s *Store) mark(ctx context.Context, set func(*q.Queries) (int64, error)) error {
	return db.InSystemTx(ctx, s.pool, func(tx pgx.Tx) error {
		n, err := set(q.New(tx))
		if err == nil && n == 0 {
			return application.ErrNotFound
		}
		return err
	})
}

// SetPlan stores a user's plan (system role: users cannot change their own).
func (s *Store) SetPlan(ctx context.Context, userID uuid.UUID, p application.Plan, at time.Time) error {
	return db.InSystemTx(ctx, s.pool, func(tx pgx.Tx) error {
		return q.New(tx).SetUserPlan(ctx, q.SetUserPlanParams{UserID: userID, PerMonth: int32(p.PerMonth), Until: p.Until, UpdatedAt: at}) //nolint:gosec // checked by the service
	})
}

// RetryDue lists stopped applications whose next automatic try is due (system role).
func (s *Store) RetryDue(ctx context.Context, now time.Time) (refs []application.Ref, err error) {
	err = db.InSystemTx(ctx, s.pool, func(tx pgx.Tx) error {
		rows, err := q.New(tx).RetryDue(ctx, now)
		for _, r := range rows {
			refs = append(refs, application.Ref{ID: r.ID, UserID: r.UserID})
		}
		return err
	})
	return refs, err
}

// Apply writes state, event and submit register in one transaction.
func (s *Store) Apply(ctx context.Context, userID uuid.UUID, a application.App, c application.Change) error {
	detail := []byte("{}")
	if len(c.Detail) > 0 {
		var err error
		if detail, err = json.Marshal(c.Detail); err != nil {
			return err
		}
	}
	return s.user(ctx, userID, func(qs *q.Queries) error {
		place, err := allowed(ctx, qs, userID, a, c)
		if err != nil {
			return err
		}
		n, err := qs.SetState(ctx, q.SetStateParams{ToState: string(c.To), At: c.At, ID: a.ID, UserID: userID,
			FromState: string(c.From), Version: a.Version, HandoffUntil: c.HandoffUntil, Urgent: c.Urgent,
			Retries: int16(min(max(c.Retries, 0), 100)), RetryAt: c.RetryAt, WantedAt: c.Wanted, StartAt: c.StartAt,
			Place: string(place)})
		if err != nil {
			return err
		}
		if n != 1 {
			return application.ErrConflict
		}
		if err := qs.InsertEvent(ctx, q.InsertEventParams{ApplicationID: a.ID, UserID: userID, Event: string(c.Event),
			FromState: string(c.From), ToState: string(c.To), Actor: string(c.Actor), Detail: detail, At: c.At}); err != nil {
			return err
		}
		if len(c.Approval) > 0 {
			reasons := make([]string, len(c.Approval))
			for i, r := range c.Approval {
				reasons[i] = string(r)
			}
			if err := qs.AskApproval(ctx, q.AskApprovalParams{ID: a.ID, UserID: userID, At: &c.At, Reasons: reasons}); err != nil {
				return err
			}
		}
		if c.BeginSubmit {
			n, err := qs.InsertSubmitAttempt(ctx, q.InsertSubmitAttemptParams{ApplicationID: a.ID, UserID: userID, StartedAt: c.At})
			if err != nil {
				return err
			}
			if n != 1 {
				return application.ErrAlreadySubmitted
			}
		}
		if c.From.InRun() && !c.To.InRun() && c.To != application.Submitting {
			outcome := "parked"
			if c.To == application.Submitted {
				outcome = "submitted"
			} else if c.From == application.NeedsInput && (c.To == application.Queued ||
				c.To == application.Parked && waitingForUserDetail(c.Detail)) {
				outcome = "asked"
			}
			if err := qs.FinishAppRuns(ctx, q.FinishAppRunsParams{ApplicationID: a.ID, UserID: userID,
				FinishedAt: &c.At, Outcome: &outcome}); err != nil {
				return err
			}
		}
		if c.Outcome != "" {
			return qs.FinishSubmitAttempt(ctx, q.FinishSubmitAttemptParams{ApplicationID: a.ID, UserID: userID,
				Outcome: &c.Outcome, FinishedAt: &c.At})
		}
		return nil
	})
}

// allowed checks what a change needs of the account and returns what becomes of the application's place. What counts
// against the plan changes only behind the lock, so that parallel runs never overdraw it.
func allowed(ctx context.Context, qs *q.Queries, userID uuid.UUID, a application.App, c application.Change) (application.Place, error) {
	submit := c.Event == application.EvBeginSubmit
	ask := c.Place == application.PlaceAsk
	if ask && a.PlaceAt != nil {
		return application.PlaceKeep, nil
	}
	if !submit && !ask && c.Event != application.EvStart {
		return c.Place, nil
	}
	if err := qs.LockAccount(ctx, userID); err != nil {
		return "", err
	}
	acc, err := account(ctx, qs, userID)
	if err != nil {
		return "", err
	}
	if !ask && !acc.MaySend {
		return "", application.ErrStopped
	}
	if c.Event == application.EvStart {
		return c.Place, nil
	}
	p, err := places(ctx, qs, userID, acc, c.Limits, c.At)
	if err != nil {
		return "", err
	}
	if submit {
		if p.PerMonth > 0 && p.Sent >= p.PerMonth {
			return "", application.ErrPlan
		}
		return c.Place, nil
	}
	left, limited := p.Left()
	if !limited || left > 0 {
		return application.PlaceTake, nil
	}
	if c.Wanted != nil || a.Wanted != nil || c.Actor == application.ActorUser {
		if n, err := qs.FreePlannedPlace(ctx, userID); err != nil || n == 1 {
			return application.PlaceTake, err
		}
	}
	return application.PlaceKeep, nil // it has none: it waits
}

// origin is scheme://host of a page URL; a URL without one stays as it is, so it never matches a vetted origin.
func origin(raw string) string {
	u, err := url.Parse(raw)
	if err != nil || u.Scheme == "" || u.Host == "" {
		return raw
	}
	return strings.ToLower(u.Scheme + "://" + u.Host)
}

func waitingForUserDetail(detail map[string]any) bool {
	r, _ := detail["reason"].(string)
	return application.IsWaitingForUserPark(r)
}

// Candidate collects the guard inputs for a job of the user.
func (s *Store) Candidate(ctx context.Context, userID uuid.UUID, jobID int64) (c application.Candidate, err error) {
	err = s.user(ctx, userID, func(qs *q.Queries) error {
		if c.Excluded, err = qs.HardSkipped(ctx, q.HardSkippedParams{UserID: userID, JobID: jobID}); err != nil {
			return err
		}
		if c.Closed, err = qs.JobClosed(ctx, jobID); err != nil {
			return err
		}
		states, err := qs.SameJobStates(ctx, q.SameJobStatesParams{UserID: userID, JobID: jobID})
		if err != nil {
			return err
		}
		for _, st := range states {
			c.SameJob = append(c.SameJob, application.State(st))
		}
		if c.CompanyApplied, err = qs.CompanySubmits(ctx, q.CompanySubmitsParams{UserID: userID, JobID: jobID}); err != nil {
			return err
		}
		n, err := qs.CompanyOpen(ctx, q.CompanyOpenParams{UserID: userID, JobID: jobID})
		c.CompanyOpen = int(n)
		return err
	})
	return c, err
}

// StaleSubmitting lists applications stuck in submitting (system role).
func (s *Store) StaleSubmitting(ctx context.Context, before time.Time) (refs []application.Ref, err error) {
	err = db.InSystemTx(ctx, s.pool, func(tx pgx.Tx) error {
		rows, err := q.New(tx).StaleSubmitting(ctx, before)
		for _, r := range rows {
			refs = append(refs, application.Ref{ID: r.ID, UserID: r.UserID})
		}
		return err
	})
	return refs, err
}

// UnfinishedRuns lists runs whose application still waits on its runner (system role).
func (s *Store) UnfinishedRuns(ctx context.Context) (out []application.UnfinishedRun, err error) {
	err = db.InSystemTx(ctx, s.pool, func(tx pgx.Tx) error {
		rows, err := q.New(tx).UnfinishedRuns(ctx)
		for _, r := range rows {
			out = append(out, application.UnfinishedRun{
				RunRef:   application.RunRef{RunID: r.ID, AppID: r.ApplicationID, UserID: r.UserID},
				LeasedAt: r.LeasedAt,
			})
		}
		return err
	})
	return out, err
}

// SubmittingRuns counts the runs that have been submitting since a time or later (system role).
func (s *Store) SubmittingRuns(ctx context.Context, since time.Time) (n int, err error) {
	err = db.InSystemTx(ctx, s.pool, func(tx pgx.Tx) error {
		c, err := q.New(tx).SubmittingRuns(ctx, since)
		n = int(c)
		return err
	})
	return n, err
}

// HandoffsDue lists waiting applications whose window ends before the given time (system role).
func (s *Store) HandoffsDue(ctx context.Context, before time.Time) (hs []application.Handoff, err error) {
	err = db.InSystemTx(ctx, s.pool, func(tx pgx.Tx) error {
		rows, err := q.New(tx).HandoffsDue(ctx, &before)
		for _, r := range rows {
			if r.HandoffUntil != nil {
				hs = append(hs, application.Handoff{Ref: application.Ref{ID: r.ID, UserID: r.UserID}, Until: *r.HandoffUntil,
					Warned: r.HandoffWarned})
			}
		}
		return err
	})
	return hs, err
}

// MarkWarned records the handoff notice once, with an event.
func (s *Store) MarkWarned(ctx context.Context, r application.Ref, at time.Time) (ok bool, err error) {
	err = s.user(ctx, r.UserID, func(qs *q.Queries) error {
		n, err := qs.MarkHandoffWarned(ctx, q.MarkHandoffWarnedParams{ID: r.ID, UserID: r.UserID})
		if err != nil || n != 1 {
			return err
		}
		ok = true
		return qs.InsertEvent(ctx, q.InsertEventParams{ApplicationID: r.ID, UserID: r.UserID, Event: "handoff_warning",
			FromState: string(application.NeedsInput), ToState: string(application.NeedsInput), Actor: string(application.ActorSystem),
			Detail: []byte("{}"), At: at})
	})
	return ok, err
}

// Evidence assembles the filled fields, screenshots, confirmation page, and timeline of an application.
func (s *Store) Evidence(ctx context.Context, userID, id uuid.UUID) (ev application.Evidence, err error) {
	var evs []q.EventsRow
	var cps []q.ApplicationCheckpointsRow
	if err := s.user(ctx, userID, func(qs *q.Queries) error {
		var err error
		if evs, err = qs.Events(ctx, q.EventsParams{ApplicationID: id, UserID: userID}); err != nil {
			return err
		}
		cps, err = qs.ApplicationCheckpoints(ctx, q.ApplicationCheckpointsParams{ApplicationID: id, UserID: userID})
		return err
	}); err != nil {
		return ev, err
	}
	for i, c := range cps {
		if len(c.Sealed) > 0 && s.sealer != nil {
			if cps[i].Data, err = s.sealer.Open(ctx, userID, stepPurpose(c.RunID), c.Sealed); err != nil {
				return ev, err
			}
		}
	}
	sawSubmit := false
	for _, c := range cps {
		if c.Step == application.StepKept {
			continue // it shows where it was filled in
		}
		var d struct {
			Filled []struct {
				ID     string `json:"field_id"`
				Label  string `json:"label"`
				Shown  string `json:"shown"`
				Source string `json:"source"`
				Kind   string `json:"kind"`
			} `json:"filled"`
		}
		_ = json.Unmarshal(c.Data, &d)
		for _, f := range d.Filled {
			ef := application.EvidenceField{
				Page:   int(c.Page),
				ID:     f.ID,
				Label:  cmp.Or(f.Label, f.ID),
				Value:  f.Shown,
				Source: f.Source,
				Kind:   f.Kind,
			}
			idx := slices.IndexFunc(ev.Fields, func(existing application.EvidenceField) bool {
				return existing.Page == ef.Page && ef.ID != "" && existing.ID == ef.ID
			})
			if idx >= 0 {
				ev.Fields[idx] = ef
			} else {
				ev.Fields = append(ev.Fields, ef)
			}
		}
		if c.Step == "submit" {
			sawSubmit = true
			if c.Screenshot != "" {
				ev.BeforeSubmitCheckpointID = c.ID
			}
		}
		if c.Step == "verify" && sawSubmit {
			if c.Screenshot != "" {
				ev.ConfirmationCheckpointID = c.ID
			}
			if c.Url != "" {
				ev.ConfirmationURL = c.Url
			}
		}
		var shotID int64
		if c.Screenshot != "" {
			shotID = c.ID
		}
		ev.Timeline = append(ev.Timeline, application.TimelineEntry{
			At:           c.At,
			Kind:         "checkpoint",
			Step:         c.Step,
			Page:         int(c.Page),
			URL:          c.Url,
			CheckpointID: shotID,
		})
	}
	for _, e := range evs {
		if e.Event == string(application.EvConfirm) || e.Event == string(application.EvReconciled) ||
			e.ToState == string(application.Confirmed) {
			ev.Confirmed = true
		}
		var d struct {
			Reason string `json:"reason"`
			Guard  string `json:"guard"`
			Via    string `json:"via"`
		}
		_ = json.Unmarshal(e.Detail, &d)
		ev.Timeline = append(ev.Timeline, application.TimelineEntry{
			At:        e.At,
			Kind:      "event",
			Step:      e.Event,
			FromState: application.State(e.FromState),
			ToState:   application.State(e.ToState),
			Actor:     application.Actor(e.Actor),
			Detail:    cmp.Or(d.Reason, d.Guard, d.Via),
		})
	}
	slices.SortStableFunc(ev.Timeline, func(a, b application.TimelineEntry) int {
		return a.At.Compare(b.At)
	})
	return ev, nil
}

// Kept returns what the user typed into the forms of earlier runs, the latest value of each question.
func (s *Store) Kept(ctx context.Context, userID, appID uuid.UUID) (out []application.Kept, err error) {
	var rows []q.KeptStepsRow
	if err := s.user(ctx, userID, func(qs *q.Queries) (err error) {
		rows, err = qs.KeptSteps(ctx, q.KeptStepsParams{ApplicationID: appID, UserID: userID})
		return err
	}); err != nil {
		return nil, err
	}
	for _, r := range rows {
		if len(r.Sealed) > 0 && s.sealer != nil {
			if r.Data, err = s.sealer.Open(ctx, userID, stepPurpose(r.RunID), r.Sealed); err != nil {
				return nil, err
			}
		}
		var d struct {
			Kept []application.Kept `json:"kept"`
		}
		if err := json.Unmarshal(r.Data, &d); err != nil {
			return nil, err
		}
		for _, k := range d.Kept {
			out = slices.DeleteFunc(out, func(x application.Kept) bool { return x.Question == k.Question })
			out = append(out, k)
		}
	}
	return out, nil
}

// CheckpointScreenshot returns the blob key of a checkpoint screenshot belonging to an application of the user.
func (s *Store) CheckpointScreenshot(ctx context.Context, userID, appID uuid.UUID, checkpointID int64) (key string, err error) {
	err = s.user(ctx, userID, func(qs *q.Queries) error {
		shot, err := qs.CheckpointScreenshot(ctx, q.CheckpointScreenshotParams{
			ApplicationID: appID,
			ID:            checkpointID,
			UserID:        userID,
		})
		if errors.Is(err, pgx.ErrNoRows) || (err == nil && shot == "") {
			return application.ErrNotFound
		}
		key = shot
		return err
	})
	return key, err
}

// ExpiredScreenshots lists checkpoint screenshots older than before (system role).
func (s *Store) ExpiredScreenshots(ctx context.Context, before time.Time) (out []application.ExpiredScreenshot, err error) {
	err = db.InSystemTx(ctx, s.pool, func(tx pgx.Tx) error {
		rows, err := q.New(tx).ExpiredCheckpointScreenshots(ctx, before)
		for _, r := range rows {
			out = append(out, application.ExpiredScreenshot{
				CheckpointID: r.ID,
				UserID:       r.UserID,
				Key:          r.Screenshot,
			})
		}
		return err
	})
	return out, err
}

// ClearScreenshot clears the screenshot blob reference on a checkpoint after its blob was deleted.
func (s *Store) ClearScreenshot(ctx context.Context, userID uuid.UUID, checkpointID int64) error {
	return s.user(ctx, userID, func(qs *q.Queries) error {
		return qs.ClearCheckpointScreenshot(ctx, q.ClearCheckpointScreenshotParams{ID: checkpointID, UserID: userID})
	})
}

var _ application.RunStore = (*Store)(nil)

// LeaseNext leases the next application in the system role: one lease at a time (advisory lock), so the
// per-host check holds across runners.
func (s *Store) LeaseNext(ctx context.Context, runnerID string, tokenHash []byte, runnerChoice string, userID *uuid.UUID,
	lim application.LeaseLimits,
) (l application.Lease, ok bool, err error) {
	systems, err := json.Marshal(application.SystemIndex(lim.Systems))
	if err != nil {
		return l, false, err
	}
	err = db.InSystemTx(ctx, s.pool, func(tx pgx.Tx) error {
		qs := q.New(tx)
		if err := qs.LockLeases(ctx); err != nil {
			return err
		}
		c, err := qs.LeaseCandidate(ctx, q.LeaseCandidateParams{Now: lim.Now, GapStart: lim.GapStart,
			PortalGapStart: lim.PortalGapStart, HostParallel: int64(lim.HostParallel), RunnerChoice: runnerChoice, UserID: userID,
			Systems: systems, ExpressLimit: int64(lim.ExpressLimit), Rules: int32(lim.Rules)}) //nolint:gosec // a small version number
		if errors.Is(err, pgx.ErrNoRows) {
			return nil
		}
		if err != nil {
			return err
		}
		id, err := qs.InsertRun(ctx, q.InsertRunParams{ApplicationID: c.ID, UserID: c.UserID, RunnerID: runnerID,
			Host: c.Host, TokenHash: tokenHash, LeasedAt: lim.Now, ExpiresAt: lim.Expires, Portal: c.Portal,
			System: c.System, Picked: c.Urgent, Home: runnerChoice != string(application.RunnerServer)})
		if err != nil {
			return err
		}
		l = application.Lease{RunID: id, AppID: c.ID, UserID: c.UserID, JobID: c.JobID, Host: c.Host, ExpiresAt: lim.Expires}
		ok = true
		return nil
	})
	return l, ok, err
}

// RunByToken finds the run of a token (system role: the caller is a runner, not a user).
func (s *Store) RunByToken(ctx context.Context, tokenHash []byte) (ref application.RunRef, expires time.Time, finished *time.Time, err error) {
	err = db.InSystemTx(ctx, s.pool, func(tx pgx.Tx) error {
		r, err := q.New(tx).RunByToken(ctx, tokenHash)
		if errors.Is(err, pgx.ErrNoRows) {
			return application.ErrNoRun
		}
		if err != nil {
			return err
		}
		ref = application.RunRef{RunID: r.ID, AppID: r.ApplicationID, UserID: r.UserID}
		expires, finished = r.ExpiresAt, r.FinishedAt
		return nil
	})
	return ref, expires, finished, err
}

// FinishRun ends a run with its outcome.
func (s *Store) FinishRun(ctx context.Context, r application.RunRef, outcome string, at time.Time) error {
	return s.user(ctx, r.UserID, func(qs *q.Queries) error {
		return qs.FinishRun(ctx, q.FinishRunParams{ID: r.RunID, UserID: r.UserID, FinishedAt: &at, Outcome: &outcome})
	})
}

// AddCheckpoint stores a step of a run.
func (s *Store) AddCheckpoint(ctx context.Context, r application.RunRef, c application.Checkpoint) error {
	data := c.Data
	if len(data) == 0 {
		data = []byte("{}")
	}
	var sealed []byte
	if s.sealer != nil {
		var err error
		if sealed, err = s.sealer.Seal(ctx, r.UserID, stepPurpose(r.RunID), data); err != nil {
			return err
		}
	}
	data = application.Outline(data)
	return s.user(ctx, r.UserID, func(qs *q.Queries) error {
		return qs.InsertCheckpoint(ctx, q.InsertCheckpointParams{RunID: r.RunID, UserID: r.UserID, Step: c.Step,
			Page: int32(min(max(c.Page, 0), 100)), Url: c.URL, Data: data, Screenshot: c.Screenshot, At: c.At, Sealed: sealed})
	})
}

// Job reads a job of the global index.
func (s *Store) Job(ctx context.Context, id int64) (application.Job, error) {
	r, err := q.New(s.pool).GetJob(ctx, id)
	if errors.Is(err, pgx.ErrNoRows) {
		return application.Job{}, application.ErrNotFound
	}
	return application.Job{ID: r.ID, Source: r.Source, Company: r.Company, Title: r.Title, Location: r.Location,
		URL: r.Url, Apply: r.ApplyUrl, Description: r.Description}, err
}

// Settings returns the user's autonomy settings, DefaultSettings if they saved none.
func (s *Store) Settings(ctx context.Context, userID uuid.UUID) (st application.Settings, err error) {
	err = s.user(ctx, userID, func(qs *q.Queries) error {
		r, err := qs.GetSettings(ctx, userID)
		if errors.Is(err, pgx.ErrNoRows) {
			st = application.DefaultSettings
			return nil
		}
		if err != nil {
			return err
		}
		choice := application.RunnerChoice(r.RunnerChoice)
		if choice == "" {
			choice = application.RunnerServer
		}
		st = application.Settings{
			Level:                    application.Level(r.Level),
			MinScore:                 int(r.MinScore),
			DailyLimit:               int(r.DailyLimit),
			RunnerChoice:             choice,
			EasyApplyEnabled:         r.EasyApplyEnabled,
			EasyApplyTermsAcceptedAt: r.EasyApplyTermsAcceptedAt,
			Mandate:                  r.MandateAt,
			Assist:                   r.AssistAt,
			Accounts:                 r.Accounts,
			FirstLook:                int(r.FirstLook),
			Saved:                    true,
		}
		if r.PausedAt != nil && !r.PauseOver {
			st.Paused, st.PausedUntil = r.PausedAt, r.PausedUntil
		}
		return nil
	})
	return st, err
}

// SaveSettings validates and stores the user's autonomy settings.
func (s *Store) SaveSettings(ctx context.Context, userID uuid.UUID, st application.Settings, at time.Time) error {
	if err := st.Validate(); err != nil {
		return err
	}
	if st.MinScore < 0 || st.MinScore > 100 {
		return fmt.Errorf("%w: min_score out of range", application.ErrInvalidSettings)
	}
	if st.DailyLimit < 0 || st.DailyLimit > application.MaxDailyLimit {
		return fmt.Errorf("%w: daily_limit out of range", application.ErrInvalidSettings)
	}
	choice := string(st.RunnerChoice)
	if choice == "" {
		choice = string(application.RunnerServer)
	}
	minScore := int16(st.MinScore)
	dailyLimit := int16(st.DailyLimit)
	if st.Paused == nil {
		st.PausedUntil = nil
	}
	return s.user(ctx, userID, func(qs *q.Queries) error {
		return qs.SaveSettings(ctx, q.SaveSettingsParams{
			UserID:                   userID,
			Level:                    string(st.Level),
			MinScore:                 minScore,
			DailyLimit:               dailyLimit,
			RunnerChoice:             choice,
			EasyApplyEnabled:         st.EasyApplyEnabled,
			EasyApplyTermsAcceptedAt: st.EasyApplyTermsAcceptedAt,
			MandateAt:                st.Mandate,
			PausedAt:                 st.Paused,
			PausedUntil:              st.PausedUntil,
			AssistAt:                 st.Assist,
			Accounts:                 st.Accounts,
			FirstLook:                int16(st.FirstLook), //nolint:gosec // Validate bounds it
			UpdatedAt:                at,
		})
	})
}

// LookedAt counts one of the first applications the user wanted to see.
func (s *Store) LookedAt(ctx context.Context, userID uuid.UUID) error {
	return s.user(ctx, userID, func(qs *q.Queries) error { return qs.LookedAt(ctx, userID) })
}

// SaveHomeRunnerToken stores the home runner token hash for the user.
func (s *Store) SaveHomeRunnerToken(ctx context.Context, userID uuid.UUID, hash []byte, at time.Time) error {
	return s.user(ctx, userID, func(qs *q.Queries) error {
		return qs.SaveHomeRunnerToken(ctx, q.SaveHomeRunnerTokenParams{UserID: userID, HomeRunnerTokenHash: hash, UpdatedAt: at})
	})
}

// UserByHomeRunnerToken finds the user ID associated with a home runner token hash (system role).
func (s *Store) UserByHomeRunnerToken(ctx context.Context, hash []byte) (userID uuid.UUID, err error) {
	err = db.InSystemTx(ctx, s.pool, func(tx pgx.Tx) error {
		id, err := q.New(tx).UserByHomeRunnerToken(ctx, hash)
		if errors.Is(err, pgx.ErrNoRows) {
			return application.ErrNotFound
		}
		if err != nil {
			return err
		}
		userID = id
		return nil
	})
	return userID, err
}

// RuleInput collects what the rule needs before the submit of a run.
func (s *Store) RuleInput(ctx context.Context, userID uuid.UUID, app application.App, runID uuid.UUID, now time.Time) (
	in application.RuleInput, err error,
) {
	st, err := s.Settings(ctx, userID)
	if err != nil {
		return in, err
	}
	in.Settings = st

	cand, err := s.Candidate(ctx, userID, app.JobID)
	if err != nil {
		return in, err
	}
	in.Candidate = cand

	err = s.user(ctx, userID, func(qs *q.Queries) error {
		score, err := qs.MatchScore(ctx, q.MatchScoreParams{UserID: userID, JobID: app.JobID})
		if err == nil {
			in.Matched = true
			in.Score = int(score)
		} else if !errors.Is(err, pgx.ErrNoRows) {
			return err
		}

		submits, err := qs.SubmitsSince(ctx, q.SubmitsSinceParams{UserID: userID, StartedAt: now.Add(-application.QuotaWindow)})
		if err != nil {
			return err
		}
		in.Submits = int(submits)

		adapter, err := qs.RunAdapter(ctx, q.RunAdapterParams{ID: runID, UserID: userID})
		if err != nil && !errors.Is(err, pgx.ErrNoRows) {
			return err
		}
		in.Adapter = adapter

		ids, err := qs.ResolutionIDs(ctx, q.ResolutionIDsParams{ApplicationID: app.ID, UserID: userID})
		if err != nil {
			return err
		}
		in.Resolved = make(map[string]bool, len(ids))
		for _, id := range ids {
			in.Resolved[id.String()] = true
		}

		cps, err := qs.RunCheckpoints(ctx, q.RunCheckpointsParams{RunID: runID, UserID: userID})
		if err != nil {
			return err
		}
		type pageField struct {
			page int32
			id   string
		}
		fieldKind := make(map[pageField]string)
		filledMap := make(map[pageField]string)
		var filledOrder []pageField
		for _, cp := range cps {
			var d struct {
				Fields []struct {
					ID       string `json:"id"`
					Kind     string `json:"kind"`
					Required bool   `json:"required"`
					Value    string `json:"value"`
					Invalid  bool   `json:"invalid"`
				} `json:"fields"`
				Filled []struct {
					FieldID string `json:"field_id"`
					Source  string `json:"source"`
				} `json:"filled"`
				Errors []string `json:"errors"`
			}
			if err := json.Unmarshal(cp.Data, &d); err != nil {
				continue
			}
			for _, f := range d.Fields {
				if f.Kind != "" {
					fieldKind[pageField{page: cp.Page, id: f.ID}] = f.Kind
				}
			}
			for _, f := range d.Filled {
				k := pageField{page: cp.Page, id: f.FieldID}
				if _, exists := filledMap[k]; !exists {
					filledOrder = append(filledOrder, k)
				}
				filledMap[k] = f.Source
			}
			if len(d.Filled) > 0 || cp.Step == "submit" {
				if o := origin(cp.Url); !slices.Contains(in.FormOrigins, o) {
					in.FormOrigins = append(in.FormOrigins, o)
				}
			}
			if cp.Step == "submit" {
				open := 0
				formErrors := len(d.Errors)
				for _, f := range d.Fields {
					if f.Required && strings.TrimSpace(f.Value) == "" {
						open++
					}
					if f.Invalid {
						formErrors++
					}
				}
				in.OpenFields = open
				in.FormErrors = formErrors
			}
		}
		for _, k := range filledOrder {
			in.Filled = append(in.Filled, application.SubmitField{
				Kind:   fieldKind[k],
				Source: filledMap[k],
			})
		}
		return nil
	})
	if err != nil {
		return in, err
	}

	if in.Adapter != "" {
		err = db.InSystemTx(ctx, s.pool, func(tx pgx.Tx) error {
			row, err := q.New(tx).AdapterSubmits(ctx, q.AdapterSubmitsParams{Adapter: in.Adapter,
				StartedAt: now.Add(-application.TroubleWindow)})
			in.AdapterSubmits, in.AdapterFailed = int(row.Submits), int(row.Failed)
			return err
		})
	}
	return in, err
}

// Approve records the user's approval if the application is still at app.Version; ErrConflict otherwise.
func (s *Store) Approve(ctx context.Context, userID uuid.UUID, app application.App, at time.Time) error {
	return s.user(ctx, userID, func(qs *q.Queries) error {
		n, err := qs.ApproveApplication(ctx, q.ApproveApplicationParams{
			ID:      app.ID,
			UserID:  userID,
			Version: app.Version,
			At:      &at,
		})
		if err != nil {
			return err
		}
		if n != 1 {
			return application.ErrConflict
		}
		return qs.InsertEvent(ctx, q.InsertEventParams{
			ApplicationID: app.ID,
			UserID:        userID,
			Event:         "approve",
			FromState:     string(app.State),
			ToState:       string(app.State),
			Actor:         string(application.ActorUser),
			Detail:        []byte("{}"),
			At:            at,
		})
	})
}

// Approvals lists the applications on the user's approval list, oldest request first.
func (s *Store) Approvals(ctx context.Context, userID uuid.UUID) (out []application.Approval, err error) {
	err = s.user(ctx, userID, func(qs *q.Queries) error {
		rows, err := qs.Approvals(ctx, userID)
		if err != nil {
			return err
		}
		for _, r := range rows {
			var reasons []application.Reason
			for _, re := range r.ApprovalReasons {
				reasons = append(reasons, application.Reason(re))
			}
			out = append(out, application.Approval{
				ID:           r.ID,
				JobID:        r.JobID,
				State:        application.State(r.State),
				Title:        r.Title,
				Company:      r.Company,
				Score:        int(r.Score),
				Reasons:      reasons,
				Asked:        r.AskedAt,
				CvDocumentID: r.CvDocumentID,
			})
		}
		return nil
	})
	return out, err
}

// SetAdapter records the ATS adapter of a run.
func (s *Store) SetAdapter(ctx context.Context, r application.RunRef, adapter string) error {
	return s.user(ctx, r.UserID, func(qs *q.Queries) error {
		return qs.SetRunAdapter(ctx, q.SetRunAdapterParams{
			ID:      r.RunID,
			UserID:  r.UserID,
			Adapter: adapter,
		})
	})
}

// PlanUsers lists the users of a slot whom the planner has something to do for (system role).
func (s *Store) PlanUsers(ctx context.Context, slot, of int) (ids []uuid.UUID, err error) {
	err = db.InSystemTx(ctx, s.pool, func(tx pgx.Tx) error {
		ids, err = q.New(tx).PlanUsers(ctx, q.PlanUsersParams{Slot: int32(slot), Slots: int32(of)}) //nolint:gosec // a share of the users
		return err
	})
	return ids, err
}

// ActiveApplicationsCount counts applications in queued, running, or submitting for the user.
func (s *Store) ActiveApplicationsCount(ctx context.Context, userID uuid.UUID) (n int, err error) {
	err = s.user(ctx, userID, func(qs *q.Queries) error {
		c, err := qs.ActiveApplicationsCount(ctx, userID)
		if err != nil {
			return err
		}
		n = int(c)
		return nil
	})
	return n, err
}

// PlannerPace returns what the autopilot did and planned for the user.
func (s *Store) PlannerPace(ctx context.Context, userID uuid.UUID) (st application.PaceState, err error) {
	err = s.user(ctx, userID, func(qs *q.Queries) error {
		r, err := qs.PlannerPace(ctx, userID)
		st = application.PaceState{Sent: int(r.Sent), Planned: int(r.Planned), Last: r.LastStart}
		return err
	})
	return st, err
}

// PlannerCandidates returns the jobs the autopilot may choose, in the order it should.
func (s *Store) PlannerCandidates(ctx context.Context, userID uuid.UUID, c application.Choice) (out []application.PlannerCandidate, err error) {
	if c.MinScore < 0 || c.MinScore > 100 || c.StrongScore < 0 || c.StrongScore > 100 {
		return nil, fmt.Errorf("%w: min_score out of range", application.ErrInvalidSettings)
	}
	params := q.PlannerCandidatesParams{UserID: userID, MinScore: int16(c.MinScore), StrongScore: int16(c.StrongScore), Accounts: c.Accounts, Portals: applymode.Portals(), Rules: int32(c.Rules)} //nolint:gosec // a small version number
	err = s.user(ctx, userID, func(qs *q.Queries) error {
		rows, err := qs.PlannerCandidates(ctx, params)
		if err != nil {
			return err
		}
		out = make([]application.PlannerCandidate, len(rows))
		for i, r := range rows {
			out[i] = application.PlannerCandidate{JobID: r.JobID, Score: int(r.Score), Standing: r.Standing}
		}
		return nil
	})
	return out, err
}

// PutBackPlanned drops planned applications whose jobs c does not allow any more.
func (s *Store) PutBackPlanned(ctx context.Context, userID uuid.UUID, c application.Choice, now time.Time) error {
	if c.MinScore < 0 || c.MinScore > 100 || c.StrongScore < 0 || c.StrongScore > 100 {
		return fmt.Errorf("%w: min_score out of range", application.ErrInvalidSettings)
	}
	return s.user(ctx, userID, func(qs *q.Queries) error {
		_, err := qs.PutBackPlanned(ctx, q.PutBackPlannedParams{UserID: userID, MinScore: int16(c.MinScore), StrongScore: int16(c.StrongScore), Accounts: c.Accounts, Now: now}) //nolint:gosec // 0 to 100, checked above
		return err
	})
}

// PlannerReach counts the open matching jobs the planner could choose from at minScore.
func (s *Store) PlannerReach(ctx context.Context, userID uuid.UUID, minScore int) (n int, err error) {
	if minScore < 0 || minScore > 100 {
		return 0, fmt.Errorf("%w: min_score out of range", application.ErrInvalidSettings)
	}
	score := int16(minScore)
	err = s.user(ctx, userID, func(qs *q.Queries) error {
		c, err := qs.PlannerReach(ctx, q.PlannerReachParams{UserID: userID, MinScore: score, Portals: applymode.Portals()})
		n = int(c)
		return err
	})
	return n, err
}

// SubmitsSince counts the submit attempts of the user started since at.
func (s *Store) SubmitsSince(ctx context.Context, userID uuid.UUID, since time.Time) (n int, err error) {
	err = s.user(ctx, userID, func(qs *q.Queries) error {
		c, err := qs.SubmitsSince(ctx, q.SubmitsSinceParams{UserID: userID, StartedAt: since})
		if err != nil {
			return err
		}
		n = int(c)
		return nil
	})
	return n, err
}

// UserApplications returns all applications of the user, ordered by creation descending.
func (s *Store) UserApplications(ctx context.Context, userID uuid.UUID) (out []application.ApplicationSummary, err error) {
	err = s.user(ctx, userID, func(qs *q.Queries) error {
		rows, err := qs.UserApplications(ctx, userID)
		if err != nil {
			return err
		}
		out = make([]application.ApplicationSummary, len(rows))
		for i, r := range rows {
			var reasons []application.Reason
			for _, re := range r.ApprovalReasons {
				reasons = append(reasons, application.Reason(re))
			}
			evs, err := qs.Events(ctx, q.EventsParams{ApplicationID: r.ID, UserID: userID})
			if err != nil {
				return err
			}
			events := make([]application.EventRecord, len(evs))
			for j, e := range evs {
				var detail map[string]any
				if len(e.Detail) > 0 {
					_ = json.Unmarshal(e.Detail, &detail)
				}
				events[j] = application.EventRecord{
					Event:  application.Event(e.Event),
					From:   application.State(e.FromState),
					To:     application.State(e.ToState),
					Actor:  application.Actor(e.Actor),
					Detail: detail,
					At:     e.At,
				}
			}
			out[i] = application.ApplicationSummary{
				ID:              r.ID,
				JobID:           r.JobID,
				State:           application.State(r.State),
				Version:         r.Version,
				CreatedAt:       r.CreatedAt,
				UpdatedAt:       r.UpdatedAt,
				ApprovalAsked:   r.ApprovalAskedAt,
				ApprovalReasons: reasons,
				Approved:        r.ApprovedAt,
				Company:         r.Company,
				Title:           r.Title,
				Location:        r.Location,
				URL:             r.Url,
				ApplyURL:        r.ApplyUrl,
				Events:          events,
			}
		}
		return nil
	})
	return out, err
}

// UserScreenshots returns all distinct screenshot blob keys belonging to the user's run checkpoints.
func (s *Store) UserScreenshots(ctx context.Context, userID uuid.UUID) (out []string, err error) {
	err = s.user(ctx, userID, func(qs *q.Queries) error {
		out, err = qs.UserRunScreenshots(ctx, userID)
		return err
	})
	return out, err
}

// GetNotes returns the private notes for an application.
func (s *Store) GetNotes(ctx context.Context, userID, appID uuid.UUID) (out application.NoteData, err error) {
	err = s.user(ctx, userID, func(qs *q.Queries) error {
		if _, err := qs.GetApplication(ctx, q.GetApplicationParams{ID: appID, UserID: userID}); err != nil {
			if errors.Is(err, pgx.ErrNoRows) {
				return application.ErrNotFound
			}
			return err
		}
		row, err := qs.GetNotes(ctx, q.GetNotesParams{
			ApplicationID: appID,
			UserID:        userID,
		})
		if errors.Is(err, pgx.ErrNoRows) {
			out = application.NoteData{
				ApplicationID: appID,
			}
			return nil
		}
		if err != nil {
			return err
		}
		out = application.NoteData{
			ID:              row.ID,
			ApplicationID:   row.ApplicationID,
			Notes:           row.Notes,
			SalaryDiscussed: row.SalaryDiscussed,
			InterviewAt:     row.InterviewAt,
			FollowUpAt:      row.FollowUpAt,
			UpdatedAt:       row.UpdatedAt,
		}
		return nil
	})
	return out, err
}

// SaveNotes updates or creates private notes for an application.
func (s *Store) SaveNotes(ctx context.Context, userID, appID uuid.UUID, notes, salary string, interviewAt, followUpAt *time.Time, now time.Time) error {
	return s.user(ctx, userID, func(qs *q.Queries) error {
		if _, err := qs.GetApplication(ctx, q.GetApplicationParams{ID: appID, UserID: userID}); err != nil {
			if errors.Is(err, pgx.ErrNoRows) {
				return application.ErrNotFound
			}
			return err
		}
		_, err := qs.UpsertNotes(ctx, q.UpsertNotesParams{
			UserID:          userID,
			ApplicationID:   appID,
			Notes:           notes,
			SalaryDiscussed: salary,
			InterviewAt:     interviewAt,
			FollowUpAt:      followUpAt,
			Now:             now,
		})
		return err
	})
}

// AnswerUsage counts per answer bank entry the applications that used it.
func (s *Store) AnswerUsage(ctx context.Context, userID uuid.UUID) (out map[string]int, err error) {
	err = s.user(ctx, userID, func(qs *q.Queries) error {
		rows, err := qs.AnswerUsage(ctx, userID)
		if err != nil {
			return err
		}
		out = make(map[string]int, len(rows))
		for _, r := range rows {
			out[r.AnswerID] = int(r.N)
		}
		return nil
	})
	return out, err
}

// PipelineApplications returns all applications for a user with their pipeline information.
func (s *Store) PipelineApplications(ctx context.Context, userID uuid.UUID) (out []application.PipelineApplication, err error) {
	err = s.user(ctx, userID, func(qs *q.Queries) error {
		rows, err := qs.UserApplicationsWithPipeline(ctx, userID)
		if err != nil {
			return err
		}
		out = make([]application.PipelineApplication, len(rows))
		for i, r := range rows {
			var reasons []application.Reason
			for _, re := range r.ApprovalReasons {
				reasons = append(reasons, application.Reason(re))
			}
			out[i] = application.PipelineApplication{
				ID:              r.ID,
				JobID:           r.JobID,
				State:           application.State(r.State),
				Version:         r.Version,
				CreatedAt:       r.CreatedAt,
				UpdatedAt:       r.UpdatedAt,
				ApprovalAskedAt: r.ApprovalAskedAt,
				ApprovalReasons: reasons,
				ApprovedAt:      r.ApprovedAt,
				CvDocumentID:    r.CvDocumentID,
				HandoffUntil:    r.HandoffUntil,
				Wanted:          r.WantedAt,
				RetryAt:         r.RetryAt,
				StartAt:         r.StartAt,
				NoPlace:         r.NoPlace,
				Company:         r.Company,
				Title:           r.Title,
				Location:        r.Location,
				Workplace:       r.Workplace,
				URL:             r.Url,
				ApplyURL:        r.ApplyUrl,
				Score:           int(r.Score),
				Notes:           r.Notes,
				SalaryDiscussed: r.SalaryDiscussed,
				InterviewAt:     r.InterviewAt,
				FollowUpAt:      r.FollowUpAt,
			}
		}
		return nil
	})
	return out, err
}

// BookmarkJob saves a job to the user's applications in matched state.
func (s *Store) BookmarkJob(ctx context.Context, userID uuid.UUID, jobID int64, now time.Time) (id uuid.UUID, err error) {
	err = s.user(ctx, userID, func(qs *q.Queries) error {
		row, err := qs.SaveBookmark(ctx, q.SaveBookmarkParams{
			UserID: userID,
			JobID:  jobID,
			Now:    now,
		})
		if err != nil {
			return err
		}
		id = row.ID
		return nil
	})
	return id, err
}

// NavCounts counts the user's waiting and running applications in one query, by the rule of NavCounts.Count.
func (s *Store) NavCounts(ctx context.Context, userID uuid.UUID) (c application.NavCounts, err error) {
	err = s.user(ctx, userID, func(qs *q.Queries) error {
		rows, err := qs.NavRows(ctx, userID)
		for _, r := range rows {
			c.Count(application.State(r.State), r.Review, r.Reason, r.Retrying)
		}
		return err
	})
	return c, err
}

// ParkReasons returns the reason of the last stop per parked or failed application.
func (s *Store) ParkReasons(ctx context.Context, userID uuid.UUID) (map[uuid.UUID]string, error) {
	out := map[uuid.UUID]string{}
	err := s.user(ctx, userID, func(qs *q.Queries) error {
		rows, err := qs.ParkReasons(ctx, userID)
		for _, r := range rows {
			out[r.ApplicationID] = r.Reason
		}
		return err
	})
	return out, err
}

// Outcomes lists every application that went out with when the company did what, the newest first.
func (s *Store) Outcomes(ctx context.Context, userID uuid.UUID) (out []application.Outcome, err error) {
	err = s.user(ctx, userID, func(qs *q.Queries) error {
		rows, err := qs.Outcomes(ctx, userID)
		for _, r := range rows {
			out = append(out, application.Outcome{ID: r.ID, State: application.State(r.State), Title: r.Title, Company: r.Company, Workplace: r.Workplace, Score: int(r.Score),
				Appeared: r.Appeared, Sent: r.SentAt, Confirmed: r.ConfirmedAt, Invited: r.InvitedAt, Declined: r.DeclinedAt})
		}
		return err
	})
	return out, err
}

// SubmitsPerDay counts submitted applications per UTC day since the given time.
func (s *Store) SubmitsPerDay(ctx context.Context, userID uuid.UUID, since time.Time) (map[time.Time]int, error) {
	out := map[time.Time]int{}
	err := s.user(ctx, userID, func(qs *q.Queries) error {
		rows, err := qs.SubmitsPerDay(ctx, q.SubmitsPerDayParams{UserID: userID, At: since})
		for _, r := range rows {
			if r.Day.Valid {
				t := r.Day.Time
				out[time.Date(t.Year(), t.Month(), t.Day(), 0, 0, 0, 0, time.UTC)] = int(r.N)
			}
		}
		return err
	})
	return out, err
}

// StatesByJob returns the state of the user's application per job.
// Briefs returns the applications with the given IDs and their job titles.
func (s *Store) Briefs(ctx context.Context, userID uuid.UUID, ids []uuid.UUID) ([]application.Brief, error) {
	var out []application.Brief
	err := s.user(ctx, userID, func(qs *q.Queries) error {
		rows, err := qs.ApplicationBriefs(ctx, q.ApplicationBriefsParams{UserID: userID, Ids: ids})
		for _, r := range rows {
			out = append(out, application.Brief{ID: r.ID, JobID: r.JobID, State: application.State(r.State), Title: r.Title,
				Company: r.Company, Location: r.Location})
		}
		return err
	})
	return out, err
}

// QueueItems lists the user's queued applications in queue order.
func (s *Store) QueueItems(ctx context.Context, userID uuid.UUID) ([]application.QueueItem, error) {
	var out []application.QueueItem
	err := s.user(ctx, userID, func(qs *q.Queries) error {
		rows, err := qs.QueuedApplications(ctx, userID)
		for _, r := range rows {
			out = append(out, application.QueueItem{ID: r.ID, JobID: r.JobID, Title: r.Title, Company: r.Company,
				Paused: r.QueuePaused, StartAt: r.StartAt, NoPlace: r.NoPlace})
		}
		return err
	})
	return out, err
}

// MoveQueued swaps a queued application with its neighbor.
func (s *Store) MoveQueued(ctx context.Context, userID, id uuid.UUID, up bool) (bool, error) {
	var n int64
	err := s.user(ctx, userID, func(qs *q.Queries) error {
		var err error
		n, err = qs.MoveQueued(ctx, q.MoveQueuedParams{UserID: userID, ID: id, Up: up})
		return err
	})
	return n > 0, err
}

// PauseQueued pauses or resumes a queued application.
func (s *Store) PauseQueued(ctx context.Context, userID, id uuid.UUID, paused bool) (bool, error) {
	var n int64
	err := s.user(ctx, userID, func(qs *q.Queries) error {
		var err error
		n, err = qs.SetQueuePaused(ctx, q.SetQueuePausedParams{UserID: userID, ID: id, QueuePaused: paused})
		return err
	})
	return n > 0, err
}

// StatesByJob returns the state per job.
func (s *Store) StatesByJob(ctx context.Context, userID uuid.UUID, jobIDs []int64) (map[int64]application.State, error) {
	out := map[int64]application.State{}
	err := s.user(ctx, userID, func(qs *q.Queries) error {
		rows, err := qs.StatesByJob(ctx, q.StatesByJobParams{UserID: userID, JobIds: jobIDs})
		for _, r := range rows {
			out[r.JobID] = application.State(r.State)
		}
		return err
	})
	return out, err
}
