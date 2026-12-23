package web

import (
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/google/uuid"

	"github.com/1xxn/getafjob/internal/application"
	"github.com/1xxn/getafjob/internal/web/views"
	"github.com/1xxn/getafjob/internal/web/views/ui"
)

// parkReasons covers every park reason the runner and the service write.
var parkReasons = map[string]string{
	"parked by user": "dash.park.user",
	"waiting for your answers; the browser was closed to free the runner": "dash.park.answers",
	"handoff window closed": "dash.park.timeout",
	"open the posting: navigation failed: net::ERR_TUNNEL_CONNECTION_FAILED": "dash.park.unreachable",
	"run: submit not registered, no click: unknown":                          "dash.park.no_confirm",
	"captcha needs a human":                         "dash.park.check",
	"submit had no effect after one retry":          "dash.park.no_confirm",
	"waiting for your approval":                     "dash.park.approval",
	application.RunnerLost:                          "dash.park.runner_lost",
	"the form rejected the submit: [email]":         "dash.park.form_rejected",
	application.ErrExcluded.Error():                 "dash.park.excluded",
	application.ErrDuplicate.Error():                "dash.park.duplicate",
	application.ErrCompanyWindow.Error():            "dash.park.company",
	"":                                              "dash.park.other",
	"external: apply by email to jobs@example.org":  "dash.park.email",
	"external: the posting has no application form": "dash.park.external",
	application.ParkedForMaintenance:                "dash.park.maintenance",
}

func TestParkReasonKey(t *testing.T) {
	for reason, want := range parkReasons {
		if got := parkReasonKey(reason); got != want {
			t.Errorf("%q: %s, want %s", reason, got, want)
		}
	}
}

// The Start badge counts a parked application exactly when the "Needs you" list shows it (#661).
func TestBadgeCountsWhatStartLists(t *testing.T) {
	for reason, key := range parkReasons {
		var c application.NavCounts
		c.Count(application.Parked, false, reason, false)
		_, listed := needsKind(application.Parked, key)
		listed = listed && key != "dash.park.approval" // reviewed meanwhile: the list skips it
		if counted := c.NeedsYou() == 1; counted != listed {
			t.Errorf("%q: counted %v, listed %v", reason, counted, listed)
		}
	}
	for _, st := range []application.State{application.NeedsInput, application.SubmitUnknown} {
		var c application.NavCounts
		c.Count(st, false, "", false)
		if _, listed := needsKind(st, ""); c.NeedsYou() != 1 || !listed {
			t.Errorf("%s: counted %d, listed %v", st, c.NeedsYou(), listed)
		}
	}
	var c application.NavCounts
	c.Count(application.Parked, true, "waiting for your approval", false)
	c.Count(application.Running, false, "", false)
	if c.Approvals != 1 || c.Running != 1 || c.NeedsYou() != 1 {
		t.Errorf("review and running = %+v", c)
	}
}

// The start page shows what waits for the user and what is in progress; paused and deliberately unsent
// applications need nobody (ADR 0036).
func TestNeedsKind(t *testing.T) {
	for _, c := range []struct {
		st     application.State
		reason string
		want   views.NeedKind
		ok     bool
	}{
		{application.NeedsInput, "", views.NeedQuestion, true},
		{application.SubmitUnknown, "", views.NeedUnclear, true},
		{application.Failed, "", "", false},
		{application.Running, "", views.NeedRunning, true},
		{application.Submitting, "", views.NeedRunning, true},
		{application.Parked, "dash.park.answers", views.NeedQuestion, true},
		{application.Parked, "dash.park.approval", views.NeedReview, true},
		{application.Parked, "dash.park.timeout", views.NeedStopped, true},
		{application.Parked, "dash.park.check", views.NeedStopped, true},
		{application.Parked, "dash.park.unreachable", "", false},
		{application.Parked, "dash.park.user", "", false},
		{application.Parked, "dash.park.external", "", false},
		{application.Queued, "", "", false},
		{application.Submitted, "", "", false},
	} {
		if got, ok := needsKind(c.st, c.reason); got != c.want || ok != c.ok {
			t.Errorf("%s %s: %q %v, want %q %v", c.st, c.reason, got, ok, c.want, c.ok)
		}
	}
}

// Old pages land on the start page with the open application.
func TestStartRedirect(t *testing.T) {
	id := uuid.New().String()
	for path, want := range map[string]string{
		"/needs-input?app=" + id: "/?app=" + id,
		"/live?run=" + id:        "/?app=" + id,
		"/approvals":             "/",
		"/inbox?app=nonsense":    "/",
	} {
		rec := httptest.NewRecorder()
		startRedirect(rec, httptest.NewRequest(http.MethodGet, path, nil))
		if got := rec.Header().Get("Location"); rec.Code != http.StatusMovedPermanently || got != want {
			t.Errorf("%s: %d %s, want %s", path, rec.Code, got, want)
		}
	}
}

// A parked application with a submit attempt offers marking it as applied, never a retry (#336).
func TestAppActionsAfterSubmitAttempt(t *testing.T) {
	d := views.AppDetailData{Attempted: true}
	d.AppID, d.JobID, d.ApplyMode, d.ExternalURL = "a1", 7, "form", "https://jobs.example.org/7"
	var keys []string
	for _, a := range appActions(d, application.Parked) {
		keys = append(keys, a.Key)
	}
	if len(keys) != 2 || keys[0] != "apply.mark_applied" || keys[1] != "apps.action.open_external" {
		t.Fatalf("actions = %v, want mark applied and open posting", keys)
	}
	d.Attempted = false
	if a := appActions(d, application.Parked); len(a) == 0 || a[0].Key != "apps.action.retry" {
		t.Fatalf("without attempt = %+v, want retry first", a)
	}
}

// A saved job offers Apply only when its form can be filled; otherwise it opens the employer's site (#626).
func TestAppActionsForSavedJob(t *testing.T) {
	d := views.AppDetailData{}
	d.AppID, d.JobID, d.ExternalURL = "a1", 7, "https://jobs.example.org/7"
	for mode, want := range map[string]string{"form": "apps.action.apply", "email": "apps.action.open_external",
		"portal": "apps.action.open_external"} {
		d.ApplyMode = mode
		if a := appActions(d, application.Matched); len(a) != 1 || a[0].Key != want {
			t.Errorf("%s: actions = %+v, want %s", mode, a, want)
		}
	}
}

// One color scale for applications (#639): orange only for what waits for the user.
func TestAppToneFollowsNeedsYou(t *testing.T) {
	for _, c := range []struct {
		st     application.State
		reason string
		want   ui.Tone
	}{
		{application.Parked, "dash.park.user", ui.Neutral},
		{application.Parked, "dash.park.excluded", ui.Neutral},
		{application.Parked, "dash.park.runner_lost", ui.Neutral}, // tried again on its own
		{application.Parked, "dash.park.timeout", ui.Warning},
		{application.Failed, "", ui.Neutral},
		{application.SubmitUnknown, "", ui.Warning},
		{application.NeedsInput, "", ui.Warning},
		{application.Running, "", ui.Info},
		{application.Offer, "", ui.Success},
		{application.Rejected, "", ui.Neutral},
	} {
		if got := appTone(c.st, c.reason); got != c.want {
			t.Errorf("%s %s: %v, want %v", c.st, c.reason, got, c.want)
		}
	}
}
