package web

import (
	"context"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/1xxn/getafjob/internal/application"
	"github.com/1xxn/getafjob/internal/gateway"
	"github.com/1xxn/getafjob/internal/identity"
)

type recordingAppStore struct {
	fakeAppStore
	changes []application.Change
}

func (r *recordingAppStore) Apply(_ context.Context, _ uuid.UUID, _ application.App, c application.Change) error {
	r.changes = append(r.changes, c)
	r.app.State = c.To
	return nil
}

func TestScreenEventResumeGuardsFieldQuestions(t *testing.T) {
	ctx := t.Context()
	userID := uuid.New()
	appID := uuid.New()
	u := &identity.User{ID: userID}

	if ev := (&Server{}).screenEvent(ctx, u, appID, screenInputMsg{Type: "resume"}); ev == nil || !ev.GetResume() {
		t.Fatalf("screenEvent without Apps = %v, want resume event", ev)
	}

	st := &recordingAppStore{fakeAppStore: fakeAppStore{
		userID: userID,
		app:    application.App{ID: appID, State: application.NeedsInput},
		qs:     []application.Question{{Kind: application.QuestionField, Label: "Salary"}},
	}}
	srv := &Server{Apps: application.NewService(st)}
	if ev := srv.screenEvent(ctx, u, appID, screenInputMsg{Type: "resume"}); ev != nil {
		t.Fatalf("screenEvent with open field questions = %v, want nil", ev)
	}
	if len(st.changes) != 0 {
		t.Fatalf("unexpected state changes: %+v", st.changes)
	}

	st.qs = []application.Question{{Kind: "captcha", Label: "Solve CAPTCHA"}}
	if ev := srv.screenEvent(ctx, u, appID, screenInputMsg{Type: "resume"}); ev == nil || !ev.GetResume() {
		t.Fatalf("screenEvent with login question = %v, want resume event", ev)
	}
	if len(st.changes) != 1 || st.changes[0].Event != application.EvAnswer {
		t.Fatalf("changes = %+v, want single EvAnswer", st.changes)
	}
}

func TestApplicationAnswerRaceFallback(t *testing.T) {
	userID := uuid.New()
	appID := uuid.New()
	u := &identity.User{ID: userID}

	// Simulate race: sess still looks interactive when lookup happens, but app already parked on timeout.
	sess := gateway.NewHandoffSession(userID)
	sess.MarkWaiting()
	st := &recordingAppStore{fakeAppStore: fakeAppStore{
		userID: userID,
		app:    application.App{ID: appID, State: application.Parked},
	}}
	srv := &Server{
		Apps:     application.NewService(st),
		Handoffs: fakeHub{sess: sess},
	}

	form := url.Values{
		"question-0": {"Work authorization"},
		"input-0":    {"text"},
		"answer-0":   {"Yes"},
		"save-0":     {"0", "1"},
	}
	req := httptest.NewRequest(http.MethodPost, "/applications/"+appID.String()+"/answer", strings.NewReader(form.Encode()))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.SetPathValue("id", appID.String())
	rec := httptest.NewRecorder()
	srv.applicationAnswer(rec, req, u)

	if rec.Code != http.StatusSeeOther {
		t.Fatalf("status = %d, want 303", rec.Code)
	}
	select {
	case ev := <-sess.Input:
		t.Fatalf("unexpected live input pushed after failed EvAnswer: %+v", ev)
	default:
	}
	if len(st.changes) != 1 || st.changes[0].Event != application.EvRequeue || st.app.State != application.Queued {
		t.Fatalf("changes = %+v, state = %s; want single EvRequeue to queued", st.changes, st.app.State)
	}
}

// Consent goes to the bank for its application only, or for all employers when the switch is on; other answers
// follow the switch while a run waits (#625).
func TestBankAnswer(t *testing.T) {
	app := uuid.New()
	const consent = "I agree to the processing of personal data *"
	for _, tt := range []struct {
		q           string
		save        []string
		live        bool
		keep        bool
		scoped, all bool
	}{
		{consent, []string{"0"}, true, true, true, false},
		{consent, nil, false, true, true, false},
		{consent, []string{"0", "1"}, true, true, false, true},
		{"Notice period", []string{"0"}, true, false, false, false},
		{"Notice period", []string{"0", "1"}, true, true, false, false},
		{"Notice period", []string{"0"}, false, true, false, false},
		{"Notice period", nil, true, true, false, false},
	} {
		a, keep := bankAnswer(app, tt.q, "Yes", tt.save, tt.live)
		if keep != tt.keep || (a.Application == app.String()) != tt.scoped || a.AllEmployers != tt.all {
			t.Errorf("%q save=%v live=%v: %+v keep=%v", tt.q, tt.save, tt.live, a, keep)
		}
	}
}
