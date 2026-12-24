package web

import (
	"bytes"
	"context"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/1xxn/getafjob/internal/answers"
	"github.com/1xxn/getafjob/internal/application"
	"github.com/1xxn/getafjob/internal/gateway"
	"github.com/1xxn/getafjob/internal/identity"
	"github.com/1xxn/getafjob/internal/profile"
	"github.com/1xxn/getafjob/internal/tracking"
	"github.com/1xxn/getafjob/internal/web/views"
)

func getPage(h func(http.ResponseWriter, *http.Request, *identity.User), u *identity.User, path string, values map[string]string) *httptest.ResponseRecorder {
	req := httptest.NewRequest(http.MethodGet, path, nil)
	for k, v := range values {
		req.SetPathValue(k, v)
	}
	rec := httptest.NewRecorder()
	h(rec, req, u)
	return rec
}

type foundAnswers []answers.Resolution

func (f foundAnswers) List(context.Context, uuid.UUID, uuid.UUID) ([]answers.Resolution, error) {
	return f, nil
}

// The page of an application says where it stands, what was sent and from where, and shows the proof.
func TestApplicationPage(t *testing.T) {
	u, other := &identity.User{ID: uuid.New(), DisplayName: "Max"}, &identity.User{ID: uuid.New(), DisplayName: "Erika"}
	appID, consent, derived := uuid.New(), uuid.New(), uuid.New()
	id := map[string]string{"id": appID.String()}
	now := time.Date(2026, 11, 8, 12, 0, 0, 0, time.UTC)
	st := &fakeAppStore{userID: u.ID, app: application.App{ID: appID, JobID: 42, State: application.Confirmed, Version: 5, UpdatedAt: now},
		ev: application.Evidence{Fields: []application.EvidenceField{
			{Page: 1, Label: "First name", Value: "Max", Source: "profile.personal.first_name"},
			{Page: 1, Label: "Salary expectation", Value: "95000", Source: "answer#0192f3a4"},
			{Page: 1, Label: "Privacy notice", Value: "checked", Kind: "checkbox", Source: "resolved#" + consent.String()},
			{Page: 1, Label: "Visa needed", Value: "No", Source: "resolved#" + derived.String()},
		}, BeforeSubmitCheckpointID: 10, ConfirmationCheckpointID: 11, ConfirmationURL: "https://jobs.example.org/apply/thanks", Confirmed: true,
			Timeline: []application.TimelineEntry{
				{At: now.Add(-2 * time.Minute), Kind: "checkpoint", Step: "execute", Page: 1, URL: "https://jobs.example.org/apply", CheckpointID: 9},
				{At: now.Add(-time.Minute), Kind: "event", Step: "submit", FromState: application.Submitting, ToState: application.Submitted},
				{At: now, Kind: "event", Step: "confirm", FromState: application.Submitted, ToState: application.Confirmed, Detail: "page"},
			}},
		shots: map[int64]string{10: "runs/1/submit.png", 11: "runs/1/confirm.png"}}
	png := []byte("\x89PNG\r\n\x1a\ntest-png")
	srv := &Server{Apps: application.NewService(st), Shots: fakeShots{"runs/1/submit.png": png}, Handoffs: fakeHub{sess: gateway.NewHandoffSession(u.ID)}, Logger: slog.Default(),
		Found: foundAnswers{{ID: consent, Answer: answers.Answer{Method: answers.MethodConsent}}, {ID: derived, Answer: answers.Answer{Method: answers.MethodDerived}}}}

	rec := getPage(srv.applicationPage, u, "/applications/"+appID.String(), id)
	body := rec.Body.String()
	for _, want := range []string{`data-state="confirmed"`, "Sent on Nov 8, 11:59 and confirmed by the company.", "From your profile", "Your answer", "Allowed by you", "Derived from your profile",
		"/screenshots/10", "/screenshots/11", "https://jobs.example.org/apply/thanks", "Picture of page 1", "Confirmed by the company", `value="interview"`} {
		if !strings.Contains(body, want) {
			t.Errorf("page lacks %q", want)
		}
	}
	// The hub still holds the browser of the finished run, but it is over; raw sources stay internal.
	for _, no := range []string{"data-live-view", "ui-pill-live", "resolved#", "answer#0192f3a4", "profile.personal"} {
		if strings.Contains(body, no) {
			t.Errorf("page shows %q", no)
		}
	}
	interview := time.Date(2026, 11, 25, 14, 0, 0, 0, time.UTC)
	st.notes, st.app.State = &application.NoteData{InterviewAt: &interview}, application.Interview
	if body := getPage(srv.applicationPage, u, "/", id).Body.String(); !strings.Contains(body, "Your interview is on Nov 25, 14:00.") || !strings.Contains(body, "/interview.ics") {
		t.Error("the interview is not on the page")
	}

	shot := getPage(srv.applicationScreenshot, u, "/", map[string]string{"id": appID.String(), "checkpoint": "10"})
	if shot.Code != http.StatusOK || shot.Header().Get("Content-Type") != "image/png" || !bytes.Equal(shot.Body.Bytes(), png) {
		t.Fatalf("screenshot %d %q", shot.Code, shot.Header().Get("Content-Type"))
	}
	for name, rec := range map[string]*httptest.ResponseRecorder{
		"page":       getPage(srv.applicationPage, other, "/", id),
		"screenshot": getPage(srv.applicationScreenshot, other, "/", map[string]string{"id": appID.String(), "checkpoint": "10"}),
	} {
		if rec.Code != http.StatusNotFound {
			t.Errorf("another user gets the %s: %d", name, rec.Code)
		}
	}
}

// A stopped application offers one way on: by hand after a submit attempt (#336), a new try otherwise.
func TestStoppedApplicationOffersAWayOn(t *testing.T) {
	u := &identity.User{ID: uuid.New()}
	for _, attempted := range []bool{false, true} {
		var b strings.Builder
		d := views.AppDetail{ID: "a1", JobID: 7, Key: "unfinished", Phase: phaseUnfinished, ApplyURL: "https://jobs.example.org/7", CanRetry: !attempted, Attempted: attempted, Name: u.DisplayName}
		if err := views.AppBody(d).Render(t.Context(), &b); err != nil {
			t.Fatal(err)
		}
		if strings.Contains(b.String(), `data-action="retry"`) == attempted || !strings.Contains(b.String(), `action="/jobs/7/applied"`) ||
			!strings.Contains(b.String(), `href="https://jobs.example.org/7"`) {
			t.Errorf("attempted %v: %s", attempted, b.String())
		}
	}
}

func TestApplicationsList(t *testing.T) {
	u := &identity.User{ID: uuid.New(), DisplayName: "Max"}
	now := time.Now()
	st := &fakeAppStore{userID: u.ID, reasons: map[uuid.UUID]string{}}
	add := func(state application.State, title, reason string) uuid.UUID {
		id := uuid.New()
		st.list = append(st.list, application.PipelineApplication{ID: id, JobID: int64(len(st.list) + 1), State: state, Title: title, Company: "Muster GmbH", UpdatedAt: now.Add(-time.Duration(len(st.list)) * time.Hour)})
		st.reasons[id] = reason
		return id
	}
	add(application.Submitted, "Cloud Architect", "")
	add(application.Matched, "Saved Job", "")
	add(application.Parked, "Waiting Job", "waiting for your answers")
	add(application.Interview, "Staff Engineer", "")
	add(application.Parked, "Failed Job", "next page: no button")
	srv := &Server{Apps: application.NewService(st), Logger: slog.Default()}

	// The empty list listens as well: the first application appears in it.
	none := &Server{Apps: application.NewService(&fakeAppStore{userID: u.ID}), Logger: slog.Default()}
	if body := getPage(none.applicationsPage, u, "/applications", nil).Body.String(); !strings.Contains(body, `id="apps"`) || !strings.Contains(body, "getafjob:app from:body") {
		t.Error("the empty list does not follow live changes")
	}

	body := getPage(srv.applicationsPage, u, "/applications", nil).Body.String()
	if strings.Contains(body, "Saved Job") {
		t.Error("a job the user only saved is in the list")
	}
	if wait, sent := strings.Index(body, "Waiting Job"), strings.Index(body, "Cloud Architect"); wait < 0 || wait > sent {
		t.Error("what needs the user does not come first")
	}
	for _, want := range []string{`data-phase="sent"`, `data-phase="unfinished"`, "Could not be completed", "Not completed", `/move"`} {
		if !strings.Contains(body, want) {
			t.Errorf("list lacks %q", want)
		}
	}
	// The earlier list called this phase "in_progress".
	for query, want := range map[string]string{"?phase=interview": "Staff Engineer", "?q=architect": "Cloud Architect", "?phase=needs_you": "Waiting Job"} {
		if body := getPage(srv.applicationsPage, u, "/applications"+query, nil).Body.String(); strings.Count(body, "data-app=") != 1 || !strings.Contains(body, want) {
			t.Errorf("%s: %s", query, body)
		}
	}
	if q := parseAppsQuery(url.Values{"phase": {"in_progress"}}); q.Phase != phaseWorking {
		t.Errorf("old filter = %q", q.Phase)
	}
	for range appsPageSize {
		add(application.Submitted, "Another Job", "")
	}
	if body := getPage(srv.applicationsPage, u, "/applications", nil).Body.String(); !strings.Contains(body, "page=2") || strings.Count(body, "data-app=") != appsPageSize {
		t.Error("the list is not cut into pages")
	}
}

func TestApplicationSteps(t *testing.T) {
	u := &identity.User{ID: uuid.New()}
	for _, c := range []struct {
		name string
		from application.State
		do   func(*Server) func(*http.Request, *identity.User, uuid.UUID) error
		form url.Values
		want application.State
	}{
		{"skip", application.Queued, func(s *Server) func(*http.Request, *identity.User, uuid.UUID) error { return s.appSkip }, nil, application.Skipped},
		{"stop", application.Running, func(s *Server) func(*http.Request, *identity.User, uuid.UUID) error { return s.appStop }, nil, application.Parked},
		{"open again", application.Parked, func(s *Server) func(*http.Request, *identity.User, uuid.UUID) error { return s.appResume }, nil, application.Queued},
		{"retry", application.Failed, func(s *Server) func(*http.Request, *identity.User, uuid.UUID) error { return s.appRetry }, nil, application.Queued},
		{"send", application.Parked, func(s *Server) func(*http.Request, *identity.User, uuid.UUID) error { return s.appSend }, nil, application.Queued},
		{"was sent", application.SubmitUnknown, func(s *Server) func(*http.Request, *identity.User, uuid.UUID) error { return s.appReconcile }, url.Values{"sent": {"yes"}}, application.Submitted},
		{"was not sent", application.SubmitUnknown, func(s *Server) func(*http.Request, *identity.User, uuid.UUID) error { return s.appReconcile }, url.Values{"sent": {"no"}}, application.Parked},
		{"interview", application.Submitted, func(s *Server) func(*http.Request, *identity.User, uuid.UUID) error { return s.appMove }, url.Values{"to": {"interview"}}, application.Interview},
		{"refused move", application.Queued, func(s *Server) func(*http.Request, *identity.User, uuid.UUID) error { return s.appMove }, url.Values{"to": {"offer"}}, application.Queued},
	} {
		st := &fakeAppStore{userID: u.ID, app: application.App{ID: uuid.New(), State: c.from}}
		srv := &Server{Apps: application.NewService(st), Logger: slog.Default()}
		rec := postForm(srv.appDo(c.do(srv), "flash.saved"), u, c.form, map[string]string{"id": st.app.ID.String()})
		if rec.Code != http.StatusSeeOther || rec.Header().Get("Location") != "/applications/"+st.app.ID.String() || st.app.State != c.want {
			t.Errorf("%s: %d %s, state %s, want %s", c.name, rec.Code, rec.Header().Get("Location"), st.app.State, c.want)
		}
		if refused := strings.Contains(rec.Header().Get("Set-Cookie"), "_failed"); refused != (c.name == "refused move") {
			t.Errorf("%s: message %q", c.name, rec.Header().Get("Set-Cookie"))
		}
	}
}

// Stopping a run also closes its browser.
func TestStopEndsTheBrowser(t *testing.T) {
	u := &identity.User{ID: uuid.New()}
	sess := gateway.NewHandoffSession(u.ID)
	st := &fakeAppStore{userID: u.ID, app: application.App{ID: uuid.New(), State: application.Running}}
	srv := &Server{Apps: application.NewService(st), Handoffs: fakeHub{sess: sess}, Logger: slog.Default()}
	postForm(srv.appDo(srv.appStop, "flash.saved"), u, nil, map[string]string{"id": st.app.ID.String()})
	if ev := <-sess.Input; !ev.GetPark() {
		t.Fatalf("event = %+v", ev)
	}
}

func TestApplicationNotes(t *testing.T) {
	u := &identity.User{ID: uuid.New()}
	st := &fakeAppStore{userID: u.ID, app: application.App{ID: uuid.New(), State: application.Interview}}
	srv := &Server{Apps: application.NewService(st), Logger: slog.Default()}
	berlin, err := time.LoadLocation("Europe/Berlin")
	if err != nil {
		t.Skip("no tzdata:", err)
	}
	inBerlin := func(h func(http.ResponseWriter, *http.Request, *identity.User)) func(http.ResponseWriter, *http.Request, *identity.User) {
		return func(w http.ResponseWriter, r *http.Request, u *identity.User) {
			h(w, r.WithContext(views.WithZone(r.Context(), berlin)), u)
		}
	}
	id := map[string]string{"id": st.app.ID.String()}
	postForm(inBerlin(srv.appDo(srv.appNotes, "flash.saved")), u, url.Values{"notes": {" Round 1 passed. "}, "salary": {"90.000 €"}, "interview": {"2026-11-15T14:30"}, "follow_up": {"2026-11-16"}}, id)
	// The form time is Berlin local time: 14:30 CET is 13:30 UTC, and the form shows 14:30 again.
	if n := st.notes; n == nil || n.Notes != "Round 1 passed." || n.SalaryDiscussed != "90.000 €" || n.InterviewAt.UTC().Format("2006-01-02T15:04") != "2026-11-15T13:30" ||
		n.FollowUpAt.Format(time.DateOnly) != "2026-11-16" {
		t.Fatalf("notes = %+v", n)
	}
	body := getPage(inBerlin(srv.applicationPage), u, "/", id).Body.String()
	for _, want := range []string{`value="2026-11-15T14:30"`, "Round 1 passed.", "90.000 €"} {
		if !strings.Contains(body, want) {
			t.Errorf("page lacks %q", want)
		}
	}
}

func TestMailSuggestsAStatus(t *testing.T) {
	u := &identity.User{ID: uuid.New()}
	st := &fakeAppStore{userID: u.ID, app: application.App{ID: uuid.New(), State: application.Submitted}}
	sug := tracking.StatusSuggestion{ID: uuid.New(), Status: tracking.SuggestionPending, Category: tracking.CategoryInvitation, SuggestedState: "interview", MessageFrom: "jobs@example.org", MessageSubject: "Invitation"}
	srv := &Server{Apps: application.NewService(st), Logger: slog.Default(), Tracking: &fakeTrackingSvc{suggestions: map[uuid.UUID][]tracking.StatusSuggestion{st.app.ID: {sug}}}}
	body := getPage(srv.applicationPage, u, "/", map[string]string{"id": st.app.ID.String()}).Body.String()
	if !strings.Contains(body, "A mail reads like: Interview") || !strings.Contains(body, "/mail/"+sug.ID.String()) {
		t.Errorf("no suggestion: %s", body)
	}
}

func TestAddOwnApplication(t *testing.T) {
	u := &identity.User{ID: uuid.New()}
	st := &fakeAppStore{userID: u.ID, app: application.App{ID: uuid.New(), State: application.Matched}}
	disc := &fakeDiscoverySvc{nextJobID: 123}
	srv := &Server{Apps: application.NewService(st), Discovery: disc, Logger: slog.Default()}
	rec := postForm(srv.applicationAdd, u, url.Values{"url": {" https://jobs.example.org/posting/123 "}}, nil)
	if rec.Code != http.StatusSeeOther || disc.importedURL != "https://jobs.example.org/posting/123" || st.app.State != application.Submitted {
		t.Fatalf("%d, imported %q, state %s", rec.Code, disc.importedURL, st.app.State)
	}
}

// A reviewed value is changed at its source, the profile or the saved answers; a run that waits is stopped (#624).
func TestReviewChangesTheSource(t *testing.T) {
	ctx := t.Context()
	u := &identity.User{ID: uuid.New(), DisplayName: "Max Mustermann"}
	asked := time.Now().Add(-time.Hour)
	profiles := profile.NewService(&fakeProfileStore{}, plainSealer{})
	if err := profiles.SaveProfile(ctx, u.ID, profile.Profile{Personal: profile.Personal{City: "Hamburg"}, Work: profile.Work{WorkAuthorizedEU: profile.Yes}}, 0); err != nil {
		t.Fatal(err)
	}
	items := newItems()
	ansID, err := items.SaveAnswer(ctx, u.ID, profile.Answer{Question: "Notice period", Answer: "3 months"})
	if err != nil {
		t.Fatal(err)
	}
	answer := "answer#" + ansID.String()
	appID := uuid.New()
	st := &fakeAppStore{userID: u.ID, app: application.App{ID: appID, JobID: 42, State: application.NeedsInput, Version: 3, ApprovalAsked: &asked, ApprovalReasons: []application.Reason{application.ReasonOrigin}},
		ev: application.Evidence{Fields: []application.EvidenceField{
			{Page: 1, Label: "City", Value: "Berlin", Source: "profile.personal.city", Kind: "text"},
			{Page: 1, Label: "Allowed to work in the EU", Value: "checked", Source: "profile.work.work_authorized_eu", Kind: "checkbox"},
			{Page: 1, Label: "Notice period", Value: "3 months", Source: answer, Kind: "text"},
			{Page: 2, Label: "Employer", Value: "Muster GmbH", Source: "profile.work_experience.0.company", Kind: "text"},
		}}, approvals: []application.Approval{{ID: appID, JobID: 42, State: application.NeedsInput, Title: "Go Developer", Company: "Muster GmbH", Asked: asked}}}
	srv := &Server{Apps: application.NewService(st), Profile: profiles, Items: items, Logger: slog.Default()}
	id := map[string]string{"id": appID.String()}

	// Today lists it with its two steps; its page shows every value, the changed one as the profile has it by now.
	if home := getPage(srv.home, u, "/", nil).Body.String(); !strings.Contains(home, `data-need="review" data-app="`+appID.String()) || !strings.Contains(home, "/send") {
		t.Error("Today lacks the application to look at")
	}
	body := getPage(srv.applicationPage, u, "/", id).Body.String()
	for _, want := range []string{`data-action="send"`, `value="Hamburg"`, `value="3 months"`, "Muster GmbH", "A form page is on a site the job does not name"} {
		if !strings.Contains(body, want) {
			t.Errorf("review lacks %q", want)
		}
	}
	if strings.Count(body, `name="source"`) != 3 {
		t.Errorf("%d values can be changed, want 3 (a position is changed in the profile)", strings.Count(body, `name="source"`))
	}

	post := func(source, value string, htmx bool) *httptest.ResponseRecorder {
		return postForm(func(w http.ResponseWriter, r *http.Request, u *identity.User) {
			if htmx {
				r.Header.Set("HX-Request", "true")
			}
			srv.appField(w, r, u)
		}, u, url.Values{"source": {source}, "value": {value}}, id)
	}
	// The same value again changes nothing and leaves the run alone.
	if rec := post(answer, "3 months", true); rec.Code != http.StatusOK || len(st.changes) != 0 || !strings.Contains(rec.Body.String(), "Changed, used when you send it") {
		t.Fatalf("same value: %d, changes %v", rec.Code, st.changes)
	}
	if rec := post("profile.personal.city", " München ", true); rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `value="München"`) {
		t.Fatalf("city: %d %s", rec.Code, rec.Body.String())
	}
	if snap, _ := profiles.Get(ctx, u.ID); snap.Profile.Personal.City != "München" {
		t.Errorf("city = %q", snap.Profile.Personal.City)
	}
	if len(st.changes) != 1 || st.changes[0].Event != application.EvPark {
		t.Errorf("changes = %+v, want the waiting run stopped", st.changes)
	}
	if rec := post("profile.work.work_authorized_eu", "false", false); rec.Code != http.StatusSeeOther || rec.Header().Get("Location") != "/applications/"+appID.String() {
		t.Fatalf("yes/no: %d %q", rec.Code, rec.Header().Get("Location"))
	}
	if snap, _ := profiles.Get(ctx, u.ID); snap.Profile.Work.WorkAuthorizedEU != profile.No {
		t.Error("work authorization still yes")
	}
	if rec := post(answer, "1 month", true); rec.Code != http.StatusOK {
		t.Fatalf("answer: %d", rec.Code)
	}
	if bank, _ := items.Answers(ctx, u.ID); len(bank) != 1 || bank[0].Answer != "1 month" || bank[0].Question != "Notice period" {
		t.Errorf("bank = %+v", bank)
	}
	// The profile's own checks still apply, and only the review's own sources can be changed.
	if rec := post("profile.personal.city", strings.Repeat("x", 300), true); rec.Code != http.StatusUnprocessableEntity || !strings.Contains(rec.Body.String(), "Not saved:") {
		t.Errorf("too long: %d", rec.Code)
	}
	for _, source := range []string{"profile.personal.email", "profile.work_experience.0.company", "answer#" + uuid.NewString()} {
		if rec := post(source, "x", true); rec.Code != http.StatusBadRequest {
			t.Errorf("%s: %d, want 400", source, rec.Code)
		}
	}
	st.app.ApprovalAsked = nil // no longer waits for the user
	if rec := post("profile.personal.city", "Köln", true); rec.Code != http.StatusNotFound {
		t.Errorf("not up for review: %d, want 404", rec.Code)
	}
}

// Sending is the user's yes: it is recorded and the application goes on, whether its run still waits or not.
func TestSendRecordsTheYes(t *testing.T) {
	u := &identity.User{ID: uuid.New()}
	for _, state := range []application.State{application.NeedsInput, application.Parked} {
		st := &fakeAppStore{userID: u.ID, app: application.App{ID: uuid.New(), State: state}}
		srv := &Server{Apps: application.NewService(st), Logger: slog.Default()}
		postForm(srv.appDo(srv.appSend, "flash.apps.sending"), u, nil, map[string]string{"id": st.app.ID.String()})
		if st.approved != st.app.ID || st.app.State != application.Queued {
			t.Errorf("%s: approved %v, state %s", state, st.approved == st.app.ID, st.app.State)
		}
	}
}

// Every source of a value has words; the raw one stays internal.
func TestSourceKey(t *testing.T) {
	for in, want := range map[string]string{"profile.personal.city": "profile", "answer#01ab": "answer", "document#x": "document", "textblock#x": "answer", "": "input", "user": "input", "resolved#x": "derived"} {
		if got := sourceKey(in, ""); got != "apps.from."+want || T(t.Context(), got) == got {
			t.Errorf("sourceKey(%q) = %q, want %s", in, got, want)
		}
	}
	for _, m := range []answers.Method{answers.MethodConsent, answers.MethodBank, answers.MethodAI, answers.MethodDerived} {
		if got := sourceKey("resolved#x", m); T(t.Context(), got) == got {
			t.Errorf("%s: no words for %q", m, got)
		}
	}
}
