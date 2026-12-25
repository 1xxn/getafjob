package application_test

import (
	"context"
	"slices"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/1xxn/getafjob/internal/application"
)

// parkedStore holds stopped applications with their reasons; everything else of the store is not needed here.
type parkedStore struct {
	application.Store
	apps     map[uuid.UUID]application.App
	asked    map[uuid.UUID]*time.Time // when the approval was asked for
	reasons  map[uuid.UUID]string
	changes  []application.Change
	settings application.Settings
}

func (s *parkedStore) add(state application.State, reason string) uuid.UUID {
	id := uuid.New()
	s.apps[id] = application.App{ID: id, State: state}
	s.reasons[id] = reason
	return id
}

func (s *parkedStore) Get(_ context.Context, _, id uuid.UUID) (application.App, error) {
	return s.apps[id], nil
}

func (s *parkedStore) PipelineApplications(context.Context, uuid.UUID) ([]application.PipelineApplication, error) {
	var out []application.PipelineApplication
	for id, a := range s.apps {
		out = append(out, application.PipelineApplication{ID: id, State: a.State, ApprovalAskedAt: s.asked[id]})
	}
	return out, nil
}

func (s *parkedStore) ParkReasons(context.Context, uuid.UUID) (map[uuid.UUID]string, error) {
	return s.reasons, nil
}

func (s *parkedStore) Apply(_ context.Context, _ uuid.UUID, app application.App, c application.Change) error {
	app.State = c.To
	s.apps[app.ID] = app
	s.changes = append(s.changes, c)
	return nil
}

func (s *parkedStore) Settings(context.Context, uuid.UUID) (application.Settings, error) {
	return s.settings, nil
}

func (s *parkedStore) SaveSettings(_ context.Context, _ uuid.UUID, st application.Settings, _ time.Time) error {
	s.settings = st
	return nil
}

func newParkedStore() *parkedStore {
	return &parkedStore{apps: map[uuid.UUID]application.App{}, reasons: map[uuid.UUID]string{}, asked: map[uuid.UUID]*time.Time{},
		settings: application.DefaultSettings}
}

// A round starts everything that waits for a check, at once and first; nothing else.
func TestStartRound(t *testing.T) {
	st := newParkedStore()
	check := st.add(application.Parked, "check: a check for humans on jobs.example.org")
	old := st.add(application.Parked, "handoff window closed")
	st.add(application.Parked, "waiting for your answers")
	st.add(application.Parked, "account: an account is needed on jobs.example.org")
	st.add(application.NeedsInput, "check: a check for humans on live.example.org") // its browser is open
	sent := st.add(application.Parked, "check: a check for humans on sent.example.org")
	st.apps[sent] = application.App{ID: sent, State: application.Parked, Attempted: true}
	at := time.Now()
	st.asked[st.add(application.Parked, "check: a check for humans on review.example.org")] = &at // the user looks at it first

	svc, u := application.NewService(st), uuid.New()
	if n, err := svc.Checks(t.Context(), u); err != nil || n != 3 {
		t.Fatalf("checks: %d, %v", n, err)
	}
	n, err := svc.StartRound(t.Context(), u)
	if err != nil || n != 2 || st.apps[check].State != application.Queued || st.apps[old].State != application.Queued {
		t.Fatalf("round: %d, %v, apps %+v", n, err, st.apps)
	}
	if slices.ContainsFunc(st.changes, func(c application.Change) bool { return !c.Urgent || c.Actor != application.ActorUser }) {
		t.Fatalf("a round is urgent and the user's own step: %+v", st.changes)
	}
}

// Allowing accounts lets the applications go on that waited for it, and is recorded as a consent.
func TestAllowingAccountsContinuesWhatWaited(t *testing.T) {
	st := newParkedStore()
	id := st.add(application.Parked, "account: an account is needed on jobs.example.org")
	other := st.add(application.Parked, "check: a check for humans on jobs.example.org")
	var given []application.Consent
	svc := application.NewService(st).WithOnConsent(func(_ context.Context, _ uuid.UUID, c application.Consent, on bool) error {
		if on {
			given = append(given, c)
		}
		return nil
	})
	set, u := application.DefaultSettings, uuid.New()
	set.Accounts = true
	for range 2 { // saving again changes nothing
		if err := svc.SaveSettings(t.Context(), u, set); err != nil {
			t.Fatal(err)
		}
	}
	if st.apps[id].State != application.Queued || st.apps[other].State != application.Parked || len(st.changes) != 1 || st.changes[0].Urgent {
		t.Fatalf("apps %+v, changes %+v", st.apps, st.changes)
	}
	if !slices.Equal(given, []application.Consent{application.ConsentAccounts}) {
		t.Fatalf("consents: %v", given)
	}
}
