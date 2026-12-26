package web

import (
	"net/http"
	"net/http/httptest"
	"net/url"
	"regexp"
	"slices"
	"strings"
	"testing"

	"github.com/1xxn/getafjob/internal/application"
	"github.com/1xxn/getafjob/internal/platform/i18n"
	"github.com/1xxn/getafjob/internal/profile/cvimport"
)

var (
	badgeRx = regexp.MustCompile(`(?s)class="nav-count"[^>]*>\s*(\d+)`)
	leadRx  = regexp.MustCompile(`<p>(\d+) (wait|warten)`)
)

// checkCounts: the number in the navigation and the page say the same, and the agent asks for one thing at a time.
func checkCounts(t *testing.T, page, body string) {
	t.Helper()
	if lead, badge := leadRx.FindStringSubmatch(body), badgeRx.FindStringSubmatch(body); lead != nil && (badge == nil || badge[1] != lead[1]) {
		t.Errorf("%s: the page counts %v, the navigation %v", page, lead, badge)
	}
	if n := strings.Count(body, "data-card="); n > 1 {
		t.Errorf("%s: asks for %d things at once", page, n)
	}
}

// The agent says what it can send alone, which jobs it leaves out and why, and proposes strong fits for the user's own hands.
func TestWhatTheFormsSay(t *testing.T) {
	s := newScenery("week", i18n.EN)
	home := s.get("/", false).Body.String()
	for _, want := range []string{"61 of them I can send without asking you.", "12 jobs left out", "Only for students."} {
		if !strings.Contains(home, want) {
			t.Errorf("the agent page lacks %q", want)
		}
	}
	list := s.get("/applications", false).Body.String()
	if !strings.Contains(list, `href="/jobs/5"`) || !strings.Contains(list, "Gipfelwind AG") {
		t.Error("no very good fit to apply to by hand")
	}
	if new := newScenery("new", i18n.EN).get("/", false).Body.String(); strings.Contains(new, "left out") {
		t.Error("a new user reads about jobs left out")
	}
	for _, code := range misfits {
		if w := misfitWords(t.Context(), code); w == "" || strings.HasPrefix(w, "agent.") {
			t.Errorf("no words for the misfit %s", code)
		}
	}
	if w := misfitWords(t.Context(), "nonsense"); w != "" {
		t.Errorf("an unknown reason shows as %q", w)
	}
}

// A planned application shows what the company will get and starts earlier when the user wants that.
func TestPlannedApplication(t *testing.T) {
	s := newScenery("week", i18n.EN)
	id := s.apps.queue[1].ID.String()
	page := s.get("/applications/"+id, false).Body.String()
	for _, want := range []string{"I start ", `action="/applications/` + id + `/start"`, "What they will get from you", "5 answers"} {
		if !strings.Contains(page, want) {
			t.Errorf("the planned application lacks %q", want)
		}
	}
	if rec := s.post("/applications/"+id+"/start", url.Values{"back": {"/applications/" + id}}, false); rec.Code != http.StatusSeeOther || !strings.Contains(rec.Header().Get("Set-Cookie"), "flash.jobs.started") {
		t.Errorf("start: %d %s", rec.Code, rec.Header().Get("Set-Cookie"))
	}
	gone := s.apps.byKey("sent").String()
	if rec := s.post("/applications/"+gone+"/start", url.Values{}, false); !strings.Contains(rec.Header().Get("Set-Cookie"), "flash.apps.moved_on_failed") {
		t.Errorf("start of one that is out: %d %s", rec.Code, rec.Header().Get("Set-Cookie"))
	}
}

// "Do not apply" can be taken back: the job is planned again.
func TestJobComesBack(t *testing.T) {
	s := newScenery("week", i18n.EN)
	state := func() application.State {
		for _, a := range s.apps.list {
			if a.JobID == 2 {
				return a.State
			}
		}
		return ""
	}
	for _, c := range []struct {
		form url.Values
		want application.State
	}{{url.Values{}, application.Skipped}, {url.Values{"undo": {"1"}}, application.Queued}, {url.Values{}, application.Skipped}} {
		if rec := s.post("/jobs/2/leave", c.form, false); rec.Code != http.StatusSeeOther {
			t.Fatalf("status %d", rec.Code)
		}
		if got := state(); got != c.want {
			t.Fatalf("%v leaves the job %q, want %s", c.form, got, c.want)
		}
	}
}

// A part of the page that leads to the page it stands on loads it again: a new address would only move to the anchor.
func TestLeadsOnFromAPart(t *testing.T) {
	for at, want := range map[string]string{"https://jobs.example.org/me?q=go": "HX-Refresh", "https://jobs.example.org/jobs": "HX-Redirect"} {
		req := httptest.NewRequest(http.MethodPost, "/me/station/work/new", nil)
		req.Header.Set("HX-Request", "true")
		req.Header.Set("HX-Current-URL", at)
		rec := httptest.NewRecorder()
		seeOther(rec, req, "/me#cv")
		if rec.Header().Get(want) == "" || rec.Code != http.StatusNoContent {
			t.Errorf("from %s: %d %v", at, rec.Code, rec.Header())
		}
	}
}

var (
	formRx   = regexp.MustCompile(`(?s)<form([^>]*)>(.*?)</form>`)
	buttonRx = regexp.MustCompile(`<button[^>]*formaction=[^>]*>`)
)

// checkOwnAddress finds buttons with an address of their own in a form with hx-post: htmx sends the form to its hx-post
// whatever the button says, so "delete" would save.
func checkOwnAddress(t *testing.T, page, body string) {
	t.Helper()
	for _, f := range formRx.FindAllStringSubmatch(body, -1) {
		for _, b := range buttonRx.FindAllString(f[2], -1) {
			if strings.Contains(f[1], "hx-post") && !strings.Contains(b, ` form="`) {
				t.Errorf("%s: the form ignores the address of %s", page, b)
			}
		}
	}
}

// Moving and deleting a station have a form of their own, and work.
func TestStationSteps(t *testing.T) {
	s := newScenery("week", i18n.EN)
	first := "/me/station/work/" + labID(700).String()
	part := s.get(first+"?edit=1", false).Body.String()
	checkOwnAddress(t, "station", part)
	if !strings.Contains(part, `id="steps-`+labID(700).String()+`" method="post" action="`+first+`/delete"`) {
		t.Errorf("no form to delete the station: %s", part)
	}
	if rec := s.post(first+"/delete", url.Values{}, false); rec.Code != http.StatusSeeOther {
		t.Fatalf("delete: %d", rec.Code)
	}
	if page := s.get("/me", false).Body.String(); strings.Contains(page, "Beispiel Cloud, since") || !strings.Contains(page, "Muster IT, 02/2019") {
		t.Error("the wrong station is gone")
	}
}

// What the reader was not sure of is kept as keys, never as values, and the setup shows the stations for a look.
func TestUnsureValuesOfTheCV(t *testing.T) {
	cv := cvimport.ParsedCV{Fields: []cvimport.Field{{Key: "phone", State: cvimport.Missing}, {Key: "city", State: cvimport.Sure}, {Key: "experience.1.dates", State: cvimport.Unsure},
		{Key: "experience.1.title", State: cvimport.Unsure}, {Key: "experience.0.company", State: cvimport.Missing}}}
	rec := httptest.NewRecorder()
	keepUnsure(rec, cv)
	req := httptest.NewRequest(http.MethodGet, "/setup/found", nil)
	for _, c := range rec.Result().Cookies() {
		req.AddCookie(c)
	}
	if got := unsureValues(req); !slices.Equal(got, []string{"phone", "experience.1"}) {
		t.Errorf("kept %v", got)
	}
	s := newScenery("week", i18n.EN)
	req.AddCookie(&http.Cookie{Name: SessionCookie, Value: s.token})
	page := httptest.NewRecorder()
	s.handler().ServeHTTP(page, req)
	body := page.Body.String()
	if !strings.Contains(body, `name="phone"`) || strings.Contains(body, `name="city"`) || strings.Count(body, "Please check this one") != 1 || !strings.Contains(body, "Beispiel Cloud, since 04/2022") {
		t.Error("the look at the CV lacks a value to check or the stations")
	}
}

// After the yes of the user the application is on its way out, on every page: no longer planned, and nothing to wait for.
func TestSendingAfterTheYes(t *testing.T) {
	s := newScenery("sending", i18n.EN)
	id := s.apps.byKey("yes").String()
	if page := s.get("/applications/"+id, false).Body.String(); !strings.Contains(page, `data-key="sending"`) || strings.Contains(page, "is planned") {
		t.Error("the page of the application does not say that it is being sent")
	}
	if page := s.get("/applications", false).Body.String(); !strings.Contains(page, `data-app="`+id+`" data-key="sending"`) {
		t.Error("the list hides the application among the planned ones")
	}
	page := s.get("/", false).Body.String()
	if _, now, _ := strings.Cut(page, "data-now"); !strings.Contains(now, "Holunder Health") {
		t.Error("the agent does not show what it sends")
	}
}

// The reviews of the card are not counted a second time below it.
func TestCardCountsWhatItDoesNotCover(t *testing.T) {
	page := newScenery("waits", i18n.EN).get("/", false).Body.String()
	if !strings.Contains(page, `data-card="review"`) || !strings.Contains(page, "3 more things wait") {
		t.Error("the card counts its own applications again")
	}
}
