package web

import (
	"net/http"
	"net/url"
	"slices"
	"strings"
	"testing"

	"github.com/google/uuid"

	"github.com/1xxn/getafjob/internal/application"
	"github.com/1xxn/getafjob/internal/identity"
	"github.com/1xxn/getafjob/internal/platform/i18n"
	"github.com/1xxn/getafjob/internal/profile"
	"github.com/1xxn/getafjob/internal/web/views"
)

// The setup shows a letter and the CV for a real job and suggests both; only the user's yes turns them on.
func TestSetupShowsTheDocuments(t *testing.T) {
	s := newScenery("week", i18n.EN)
	s.apps.settings.Saved = false
	page := s.get("/setup/papers", false).Body.String()
	for _, want := range []string{"That is what I did last at Beispiel Cloud", "Moved to the front: Go and Kubernetes", "Older points left out: 2", `/cv" target="_blank"`, `name="letters"`, `name="tailor_cv"`} {
		if !strings.Contains(page, want) {
			t.Errorf("the screen lacks %q", want)
		}
	}
	if n := strings.Count(page, " checked"); n != 2 {
		t.Errorf("%d of 2 are suggested", n)
	}
	if len(s.apps.did) > 0 {
		t.Fatalf("looking changed something: %v", s.apps.did)
	}
	if rec := s.post("/setup/papers", url.Values{"letters": {"on"}}, false); rec.Header().Get("Location") != "/setup/apply" || strings.Join(s.apps.did, "") != "options {TailorCV:false Letters:true}" {
		t.Errorf("%s, %v", rec.Header().Get("Location"), s.apps.did)
	}
}

// Before it starts the letter can be changed for this one company, and the draft comes back; the browser that fills in
// the form has it already; and a sent application shows what went out, not what would be written today.
func TestLetterOfAnApplication(t *testing.T) {
	s := newScenery("week", i18n.EN)
	planned := "/applications/" + s.apps.queue[0].ID.String()
	if page := s.get(planned, false).Body.String(); !strings.Contains(page, `id="letter-form"`) || strings.Contains(page, "Back to my draft") {
		t.Fatal("the letter of a planned application cannot be changed")
	}
	s.post(planned+"/letter", url.Values{"text": {"My own words."}}, false)
	page := s.get(planned, false).Body.String()
	if !strings.Contains(page, "My own words.") || !strings.Contains(page, "In your own words") || !strings.Contains(page, "Back to my draft") {
		t.Error("the own words are not kept")
	}
	s.post(planned+"/letter", url.Values{"text": {"x"}, "reset": {"1"}}, false)
	if page = s.get(planned, false).Body.String(); strings.Contains(page, "My own words.") {
		t.Error("the draft does not come back")
	}
	running := "/applications/" + s.apps.byKey("run").String()
	if page = s.get(running, false).Body.String(); strings.Contains(page, `id="letter-form"`) || !strings.Contains(page, "can no longer be changed") {
		t.Error("a running application offers its letter for a change")
	}
	if rec := s.post(running+"/letter", url.Values{"text": {"late"}}, false); !strings.Contains(rec.Header().Get("Set-Cookie"), "flash.apps.letter_locked_failed") || len(s.apps.letters) > 0 {
		t.Errorf("changed while it runs: %s", rec.Header().Get("Set-Cookie"))
	}
	sent := "/applications/" + s.apps.byKey("sent").String()
	if page = s.get(sent, false).Body.String(); !strings.Contains(page, "This is the letter as it went out.") || strings.Contains(page, "That is what I did last") {
		t.Error("a sent application does not show the letter that went out")
	}
	s.post(sent+"/letter", url.Values{"text": {"late"}}, false)
	if len(s.apps.letters) > 0 {
		t.Error("the letter of a sent application was changed")
	}
	cv := s.get(sent+"/cv", false)
	if cv.Code != http.StatusOK || !strings.HasPrefix(cv.Header().Get("Content-Security-Policy"), "sandbox; default-src 'none'") {
		t.Errorf("CV: %d %s", cv.Code, cv.Header().Get("Content-Security-Policy"))
	}
}

// Many forms have no place for a letter: then the company does not have it, whatever the browser was handed.
func TestLetterNoFormTook(t *testing.T) {
	s := newScenery("week", i18n.EN).srv
	yes := []views.SentField{{Source: "profile.personal.email", Value: "x"}, {Source: "document#1", Value: "Max_Mustermann_CV.pdf"}, {Source: "textblock#1", Value: "Dear"}}
	asFile := []views.SentField{{Source: "document#2", Value: "Max_Mustermann_Cover_letter.pdf"}, {Source: "document#1", Value: "Max_Mustermann_CV.pdf"}}
	for _, c := range []struct {
		name               string
		state              application.State
		key                string
		fields             []views.SentField
		letter, unsure, cv bool
	}{
		{"planned, the form asks", application.Queued, "", yes, true, false, true},
		{"planned, the form does not ask", application.Queued, "", yes[:2], false, false, true},
		{"planned, the form asks for nothing but a name", application.Queued, "", yes[:1], false, false, false},
		{"planned, nobody has read the form", application.Queued, "", nil, true, true, true},
		{"filled in, as a file", application.NeedsInput, "review", asFile, true, false, true},
		{"filled in, no place for it", application.NeedsInput, "review", yes[:2], false, false, true},
		{"halfway", application.NeedsInput, "answers", yes[:2], true, true, true},
		{"sent, no place for it", application.Submitted, "sent", yes[:2], false, false, true},
	} {
		d := views.AppDetail{Key: c.key, Fields: c.fields}
		s.appPapers(t.Context(), &identity.User{ID: uuid.New()}, application.App{ID: uuid.New(), JobID: 1, State: c.state}, &d)
		if d.Letter == "" || d.LetterLeft == c.letter || d.LetterIfAsked != c.unsure || d.CVLeft == c.cv {
			t.Errorf("%s: letter %v, left out %v, if asked %v, CV left out %v", c.name, d.Letter != "", d.LetterLeft, d.LetterIfAsked, d.CVLeft)
		}
		if d.CVFile == "Max_Mustermann_Cover_letter.pdf" {
			t.Errorf("%s: the letter counts as the CV", c.name)
		}
	}
}

// What nobody but the agent has said comes first and open; the rest is folded. A correction counts for later forms: before
// the application goes out for this one, too, afterwards only for those, and the page still shows what went out.
func TestConcludedAnswers(t *testing.T) {
	s := newScenery("many", i18n.EN)
	groups := func(app string) (open, folded string) {
		t.Helper()
		_, body, _ := strings.Cut(s.get("/applications/"+app, false).Body.String(), `class="sent"`)
		open, folded, ok := strings.Cut(body, "data-own-answers")
		if !ok {
			t.Fatal("the answers are not grouped")
		}
		folded, _, _ = strings.Cut(folded, "</dl>")
		return open, folded
	}
	review, sent := s.apps.byKey("review").String(), s.apps.byKey("sent").String()
	for _, app := range []string{review, sent} {
		open, folded := groups(app)
		for _, want := range []string{"What I concluded", "Which project are you proud of?", "Years of experience with Rust", "Have you worked with SAP?", "Your profile does not name it"} {
			if !strings.Contains(open, want) {
				t.Errorf("%s: open lacks %q", app, want)
			}
		}
		for _, want := range []string{"First name", "Country of residence", "I have read the privacy notice"} {
			if strings.Contains(open, want) || !strings.Contains(folded, want) {
				t.Errorf("%s: %q is not folded", app, want)
			}
		}
	}
	rust := url.Values{"source": {labFound[2].source()}, "label": {"Years of experience with Rust"}, "value": {"2"}}
	if part := s.post("/applications/"+sent+"/field", rust, true).Body.String(); !strings.Contains(part, "From now on: 2") || !strings.Contains(part, `<span class="sent-value">0</span>`) {
		t.Errorf("after a correction: %.600s", part)
	}
	list, err := s.srv.Items.Answers(t.Context(), s.user)
	if err != nil || !slices.ContainsFunc(list, func(a profile.Answer) bool {
		return a.Question == "Years of experience with Rust" && a.Answer == "2" && a.Application == ""
	}) {
		t.Errorf("the correction is no answer of the user: %v", err)
	}
	if open, _ := groups(review); !strings.Contains(open, `<span class="sent-value">2</span>`) {
		t.Error("the one that waits does not take the correction")
	}
	sap := url.Values{"source": {labFound[3].source()}, "label": {"Have you worked with SAP?"}, "value": {"Perhaps"}}
	if rec := s.post("/applications/"+review+"/field", sap, true); rec.Code != http.StatusUnprocessableEntity {
		t.Errorf("a choice the form does not offer: %d", rec.Code)
	}
	name := url.Values{"source": {"profile.personal.first_name"}, "label": {"First name"}, "value": {"Maximilian"}}
	s.post("/applications/"+sent+"/field", name, true)
	if snap, err := s.srv.Profile.Get(t.Context(), s.user); err != nil || snap.Profile.Personal.FirstName != "Maximilian" {
		t.Errorf("the profile is not corrected: %v", err)
	}
	if rec := s.post("/applications/"+s.apps.byKey("run").String()+"/field", name, true); rec.Code != http.StatusNotFound {
		t.Errorf("changed under the browser: %d", rec.Code)
	}
}

// Every reason why an application waits for a look has words.
func TestReviewReasonsHaveWords(t *testing.T) {
	for _, r := range []application.Reason{application.ReasonFirstLook, application.ReasonScore, application.ReasonExcluded, application.ReasonDuplicate, application.ReasonCompanyLimit, application.ReasonProvenance,
		application.ReasonFreeText, application.ReasonOpenQuestion, application.ReasonFormErrors, application.ReasonQuota, application.ReasonTrouble, application.ReasonOrigin} {
		if key := "rule.reason." + string(r); T(t.Context(), key) == key {
			t.Errorf("no words for %s", r)
		}
	}
}

// The preparation says what fits, what is missing and what to ask, from the comparison of the posting.
func TestPreparation(t *testing.T) {
	s := newScenery("week", i18n.EN)
	page := s.get("/applications/"+s.apps.byKey("invite").String(), false).Body.String()
	for _, want := range []string{"Go, Kubernetes, PostgreSQL, English C1 and 5 years", "Istio", "Moved the payment service", "Is there on-call duty"} {
		if !strings.Contains(page, want) {
			t.Errorf("the preparation lacks %q", want)
		}
	}
	for _, k := range []string{"salary", "office_days", "on_call", "team_size", "contract"} {
		if T(t.Context(), "app.ask."+k) == "app.ask."+k {
			t.Errorf("no question about %s", k)
		}
	}
	if inBrowser(application.Queued) || !inBrowser(application.NeedsInput) {
		t.Error("wrong idea of a running application")
	}
}
