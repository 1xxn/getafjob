package web

import (
	"context"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/1xxn/getafjob/internal/application"
	"github.com/1xxn/getafjob/internal/identity"
	"github.com/1xxn/getafjob/internal/profile"
)

// plainSealer keeps the plaintext; the tests here are about the review, not about sealing.
type plainSealer struct{}

func (plainSealer) Seal(_ context.Context, _ uuid.UUID, _ string, p []byte) ([]byte, error) {
	return append([]byte(nil), p...), nil
}

func (plainSealer) Open(_ context.Context, _ uuid.UUID, _ string, c []byte) ([]byte, error) {
	return append([]byte(nil), c...), nil
}

type fakeItemStore struct {
	items map[string][]profile.StoredItem
}

func (f *fakeItemStore) Items(_ context.Context, _ uuid.UUID, kind string) ([]profile.StoredItem, error) {
	return f.items[kind], nil
}

func (f *fakeItemStore) CountItems(_ context.Context, _ uuid.UUID, kind string) (int, error) {
	return len(f.items[kind]), nil
}

func (f *fakeItemStore) InsertItem(_ context.Context, _ uuid.UUID, kind string, it profile.StoredItem) error {
	f.items[kind] = append(f.items[kind], it)
	return nil
}

func (f *fakeItemStore) UpdateItem(_ context.Context, _ uuid.UUID, kind string, it profile.StoredItem) (bool, error) {
	for i := range f.items[kind] {
		if f.items[kind][i].ID == it.ID {
			f.items[kind][i] = it
			return true, nil
		}
	}
	return false, nil
}

func (f *fakeItemStore) DeleteItem(context.Context, uuid.UUID, string, uuid.UUID) (bool, error) {
	return false, nil
}

// parkingStore records the transitions the review fires.
type parkingStore struct {
	*fakeAutonomyStore
	events []application.Event
}

func (p *parkingStore) Apply(_ context.Context, _ uuid.UUID, _ application.App, c application.Change) error {
	p.events = append(p.events, c.Event)
	return nil
}

// A reviewed value is changed at its source, the profile or the answer bank; a waiting run is parked (#624).
func TestApprovalFieldChangesTheSource(t *testing.T) {
	ctx := t.Context()
	u := &identity.User{ID: uuid.New(), DisplayName: "Max Mustermann"}
	appID := uuid.New()
	asked := time.Now().Add(-time.Hour)

	profiles := profile.NewService(&fakeProfileStore{}, plainSealer{})
	if err := profiles.SaveProfile(ctx, u.ID, profile.Profile{Personal: profile.Personal{City: "Hamburg"},
		Work: profile.Work{WorkAuthorizedEU: profile.Yes}}, 0); err != nil {
		t.Fatal(err)
	}
	items := profile.NewItems(&fakeItemStore{items: map[string][]profile.StoredItem{}}, plainSealer{})
	ansID, err := items.SaveAnswer(ctx, u.ID, profile.Answer{Question: "Notice period", Answer: "3 months"})
	if err != nil {
		t.Fatal(err)
	}
	st := &parkingStore{fakeAutonomyStore: &fakeAutonomyStore{fakeAppStore: fakeAppStore{
		userID: u.ID,
		app:    application.App{ID: appID, JobID: 42, State: application.NeedsInput, Version: 3, ApprovalAsked: &asked},
		ev: application.Evidence{Fields: []application.EvidenceField{
			{Page: 1, ID: "city", Label: "City", Value: "Berlin", Source: "profile.personal.city", Kind: "text"},
			{Page: 1, ID: "eu", Label: "Allowed to work in the EU", Value: "checked", Source: "profile.work.work_authorized_eu", Kind: "checkbox"},
			{Page: 1, ID: "notice", Label: "Notice period", Value: "3 months", Source: "answer#" + ansID.String(), Kind: "text"},
			{Page: 2, ID: "employer", Label: "Employer", Value: "Muster GmbH", Source: "profile.work_experience.0.company", Kind: "text"},
		}},
	}, approvals: []application.Approval{{ID: appID, JobID: 42, State: application.NeedsInput, Title: "Go Developer",
		Company: "Muster GmbH", Asked: asked}}}}
	srv := &Server{Apps: application.NewService(st), Profile: profiles, Items: items, Logger: slog.Default()}

	// The review opens on Start.
	rec := httptest.NewRecorder()
	srv.home(rec, httptest.NewRequest(http.MethodGet, "/?app="+appID.String(), nil), u)
	body := rec.Body.String()
	for _, want := range []string{
		`action="/approvals/` + appID.String() + `/field"`,
		`data-source="profile.personal.city" data-changed`, // the profile says Hamburg by now
		`value="Hamburg"`, `value="3 months"`,
		`href="/profile#stations" class="jd-field-edit"`, // a station is changed on the profile page
	} {
		if !strings.Contains(body, want) {
			t.Errorf("review misses %q", want)
		}
	}
	for _, same := range []string{"answer#" + ansID.String(), "profile.work.work_authorized_eu"} {
		if strings.Contains(body, `data-source="`+same+`" data-changed`) {
			t.Errorf("unchanged %s is marked changed", same)
		}
	}

	post := func(source, value string, htmx bool) *httptest.ResponseRecorder {
		t.Helper()
		form := url.Values{"source": {source}, "value": {value}}
		rec := httptest.NewRecorder()
		req := httptest.NewRequest(http.MethodPost, "/approvals/"+appID.String()+"/field", strings.NewReader(form.Encode()))
		req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		if htmx {
			req.Header.Set("HX-Request", "true")
		}
		req.SetPathValue("id", appID.String())
		srv.approvalField(rec, req, u)
		return rec
	}

	// The same value again changes nothing and leaves the run alone.
	if rec := post("answer#"+ansID.String(), "3 months", true); rec.Code != http.StatusOK || len(st.events) != 0 ||
		!strings.Contains(rec.Body.String(), `data-source="answer#`+ansID.String()+`" data-saved`) {
		t.Fatalf("same value: %d, events %v", rec.Code, st.events)
	}
	if rec := post("profile.personal.city", " München ", true); rec.Code != http.StatusOK ||
		!strings.Contains(rec.Body.String(), `data-source="profile.personal.city" data-changed data-saved`) ||
		!strings.Contains(rec.Body.String(), `value="München"`) {
		t.Fatalf("city: %d %s", rec.Code, rec.Body.String())
	}
	if snap, _ := profiles.Get(ctx, u.ID); snap.Profile.Personal.City != "München" {
		t.Errorf("city = %q", snap.Profile.Personal.City)
	}
	if len(st.events) != 1 || st.events[0] != application.EvPark {
		t.Errorf("events = %v, want the waiting run parked", st.events)
	}

	if rec := post("profile.work.work_authorized_eu", "false", false); rec.Code != http.StatusSeeOther ||
		rec.Header().Get("Location") != "/?app="+appID.String() {
		t.Fatalf("yes/no: %d %q", rec.Code, rec.Header().Get("Location"))
	}
	if snap, _ := profiles.Get(ctx, u.ID); snap.Profile.Work.WorkAuthorizedEU != profile.No {
		t.Error("work authorization still yes")
	}

	if rec := post("answer#"+ansID.String(), "1 month", true); rec.Code != http.StatusOK {
		t.Fatalf("answer: %d", rec.Code)
	}
	if bank, _ := items.Answers(ctx, u.ID); len(bank) != 1 || bank[0].Answer != "1 month" || bank[0].Question != "Notice period" {
		t.Errorf("bank = %+v", bank)
	}

	// The profile's own checks still apply, and only the review's own sources can be changed.
	if rec := post("profile.personal.city", strings.Repeat("x", 300), true); rec.Code != http.StatusUnprocessableEntity ||
		!strings.Contains(rec.Body.String(), "The value was not saved") {
		t.Errorf("too long: %d", rec.Code)
	}
	for _, source := range []string{"profile.personal.email", "profile.work_experience.0.company", "answer#" + uuid.NewString()} {
		if rec := post(source, "x", true); rec.Code != http.StatusBadRequest {
			t.Errorf("%s: %d, want 400", source, rec.Code)
		}
	}

	st.app.ApprovalAsked = nil // no longer waits for the approval
	if rec := post("profile.personal.city", "Köln", true); rec.Code != http.StatusNotFound {
		t.Errorf("without approval: %d, want 404", rec.Code)
	}
}
