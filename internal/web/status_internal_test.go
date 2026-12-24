package web

import (
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/1xxn/getafjob/internal/application"
	"github.com/1xxn/getafjob/internal/web/views/ui"
)

// stopReasons covers every reason the runner and the service write, with the status and the sentence it leads to.
var stopReasons = []struct{ reason, key, why string }{
	{"parked by user", "stopped", ""},
	{"waiting for your answers; the browser was closed to free the runner", "answers", ""},
	{"handoff window closed", "check", ""},
	{"captcha needs a human", "check", ""},
	{"open the posting: navigation failed: net::ERR_TUNNEL_CONNECTION_FAILED", "unfinished", "The page of the job did not open."},
	{"run: submit not registered, no click: unknown", "unfinished", "There was a technical problem."},
	{application.RunnerLost, "unfinished", "There was a technical problem."},
	{application.ParkedForMaintenance, "unfinished", "There was a technical problem."},
	{"submit had no effect after one retry", "unfinished", "The form did not accept the application."},
	{"the form rejected the submit: [email]", "unfinished", "The form did not accept the application."},
	{"next page: no button", "unfinished", "The form could not be filled in to the end."},
	{application.ErrExcluded.Error(), "left_out", "Your wishes leave this job out."},
	{application.ErrDuplicate.Error(), "left_out", "You already applied for the same job through another site."},
	{application.ErrCompanyWindow.Error(), "left_out", "You already sent two applications to this company in the last 30 days."},
	{"external: apply by email to jobs@example.org", "by_hand", "This job takes applications by mail."},
	{"external: the posting has no application form", "by_hand", "This job has no form that can be filled in from here."},
}

func TestStopsInWords(t *testing.T) {
	for _, c := range stopReasons {
		s := stand{State: application.Parked, Reason: c.reason}
		if _, key, _ := s.status(); key != c.key || s.why(t.Context()) != c.why {
			t.Errorf("%q: %s %q, want %s %q", c.reason, key, s.why(t.Context()), c.key, c.why)
		}
		if w := s.words(t.Context()); strings.HasPrefix(w, "apps.") {
			t.Errorf("%q: no words for it: %s", c.reason, w)
		}
	}
}

// The badge counts an application exactly when its phase is "Needs you" (#661).
func TestBadgeCountsWhatNeedsYou(t *testing.T) {
	soon := time.Now().Add(time.Hour)
	var all []stand
	for _, c := range stopReasons {
		all = append(all, stand{State: application.Parked, Reason: c.reason}, stand{State: application.Parked, Reason: c.reason, RetryAt: &soon},
			stand{State: application.Failed, Reason: c.reason})
	}
	for _, st := range []application.State{application.NeedsInput, application.SubmitUnknown, application.Failed, application.Running, application.Submitting,
		application.Queued, application.Submitted, application.Offer, application.Skipped} {
		all = append(all, stand{State: st})
	}
	all = append(all, stand{State: application.Parked, Reason: "waiting for your approval", Review: true}, stand{State: application.NeedsInput, Review: true})
	for _, s := range all {
		var c application.NavCounts
		c.Count(s.State, s.Review, s.Reason, s.RetryAt != nil)
		phase, _, tone := s.status()
		if counted := c.NeedsYou() == 1; counted != (phase == phaseNeeds) || counted != (tone == ui.Warning) {
			t.Errorf("%+v: counted %v, phase %s, tone %s", s, counted, phase, tone)
		}
	}
}

// A stop that is tried again says when, today by the time of day.
func TestRetryInWords(t *testing.T) {
	at := time.Now().UTC().Add(time.Minute)
	s := stand{State: application.Parked, Reason: application.RunnerLost, RetryAt: &at}
	if phase, key, _ := s.status(); phase != phaseWorking || key != "retry" || !strings.Contains(s.words(t.Context()), at.Format("15:04")) {
		t.Errorf("%s %s %q", phase, key, s.words(t.Context()))
	}
}

func TestMovesFollowTheStateMachine(t *testing.T) {
	for st, want := range map[application.State]string{
		application.Submitted: "interview offer rejected withdrawn",
		application.Interview: "offer rejected withdrawn submitted",
		application.Offer:     "interview rejected withdrawn",
		application.Withdrawn: "interview submitted",
		application.Matched:   "", // a job the user only saved is not in the list
		application.Queued:    "",
	} {
		if got := strings.Join(movesFrom(st), " "); got != want {
			t.Errorf("%s: moves %q, want %q", st, got, want)
		}
	}
	for _, m := range moves {
		if w := T(t.Context(), "apps.move."+m.Key); strings.HasPrefix(w, "apps.") {
			t.Errorf("no words for the move %s", m.Key)
		}
	}
}

// Every phase and every state in the history has words.
func TestPhasesAndHistoryHaveWords(t *testing.T) {
	keys := []string{"apps.phase.all"}
	for _, p := range phases {
		keys = append(keys, "apps.phase."+p)
	}
	for _, st := range []application.State{application.Matched, application.Queued, application.Running, application.NeedsInput, application.Submitting, application.Submitted,
		application.Confirmed, application.Interview, application.Rejected, application.Offer, application.Withdrawn, application.Skipped, application.Parked,
		application.Failed, application.SubmitUnknown} {
		keys = append(keys, "apps.history."+string(st))
		if _, key, _ := (stand{State: st}).status(); key != "" {
			keys = append(keys, "apps.is."+key, "apps.now."+key)
		}
	}
	for _, k := range slices.Compact(keys) {
		if T(t.Context(), k) == k {
			t.Errorf("no text for %s", k)
		}
	}
}

// Notifications and earlier pages name an application: they lead to its page.
func TestOldAddressesLeadToTheApplication(t *testing.T) {
	id := uuid.New().String()
	for path, want := range map[string]string{
		"/needs-input?app=" + id: "/applications/" + id,
		"/live?run=" + id:        "/applications/" + id,
		"/approvals":             "/",
		"/inbox?app=nonsense":    "/",
	} {
		rec := httptest.NewRecorder()
		oldInbox(rec, httptest.NewRequest(http.MethodGet, path, nil))
		if got := rec.Header().Get("Location"); rec.Code != http.StatusMovedPermanently || got != want {
			t.Errorf("%s: %d %s, want %s", path, rec.Code, got, want)
		}
	}
}

func TestInterviewICS(t *testing.T) {
	at := time.Date(2026, 11, 20, 13, 30, 0, 0, time.UTC)
	ics := interviewICS("a1", "Go, Platform; Lead, Initech", at, at)
	for _, want := range []string{"BEGIN:VCALENDAR\r\n", "DTSTART:20261120T133000Z\r\n", "UID:a1@getafjob\r\n",
		`SUMMARY:Interview: Go\, Platform\; Lead\, Initech`} {
		if !strings.Contains(ics, want) {
			t.Errorf("ics missing %q in %q", want, ics)
		}
	}
}
