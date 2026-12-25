package web

import (
	"log/slog"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/a-h/templ"
	"github.com/google/uuid"

	"github.com/1xxn/getafjob/internal/application"
	"github.com/1xxn/getafjob/internal/foresight"
	"github.com/1xxn/getafjob/internal/gateway"
	"github.com/1xxn/getafjob/internal/identity"
	"github.com/1xxn/getafjob/internal/profile"
	"github.com/1xxn/getafjob/internal/web/views"
)

func newItems() *profile.Items {
	return profile.NewItems(&fakeItemStore{items: map[string][]profile.StoredItem{}}, plainSealer{})
}

func field(label, input string, options ...string) application.Question {
	return application.Question{Kind: application.QuestionField, Label: label, Input: input, Options: options}
}

// postForm sends a form to a handler as the user, with the path values of its route.
func postForm(h func(http.ResponseWriter, *http.Request, *identity.User), u *identity.User, form url.Values, path map[string]string) *httptest.ResponseRecorder {
	req := httptest.NewRequest(http.MethodPost, "/x", strings.NewReader(form.Encode()))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	for k, v := range path {
		req.SetPathValue(k, v)
	}
	rec := httptest.NewRecorder()
	h(rec, req, u)
	return rec
}

// The same question of several applications is one entry; consent stays with each employer, and pages only a person can
// pass come apart from the questions.
func TestNeedsAskEachQuestionOnce(t *testing.T) {
	u := &identity.User{ID: uuid.New()}
	parked := func(company string, stop application.Stop, qs ...application.Question) application.Waiting {
		return application.Waiting{ID: uuid.New(), State: application.Parked, Stop: stop, Title: "Go Developer", Company: company, Since: time.Now().Add(-time.Hour), Questions: qs}
	}
	until := time.Now().Add(10*time.Minute + 30*time.Second)
	live := parked("Kranich AG", application.StopNone, application.Question{Kind: "security_code", Label: "Code"})
	live.State, live.HandoffUntil = application.NeedsInput, &until
	st := &fakeAppStore{userID: u.ID, waiting: []application.Waiting{
		parked("Muster GmbH", application.StopAnswers, field("Years of Go experience *", "number"), field("I agree to the privacy notice", "checkbox")),
		parked("Beispiel AG", application.StopAnswers, field("Years of Go experience", "number"), field("Why Beispiel?", "textarea"), field("Are you authorized to work in the country of this job?", "radio", "Yes", "No"), field("I agree to the privacy notice", "checkbox")),
		parked("Alt GmbH", application.StopCheck, application.Question{Kind: "captcha", Label: "captcha"}),
		parked("Weg GmbH", application.StopUser, field("Stopped by the user", "text")),
		live,
	}}
	srv := &Server{Apps: application.NewService(st), Items: newItems()}
	n, err := srv.needs(t.Context(), u)
	if err != nil {
		t.Fatal(err)
	}
	if len(n.Questions) != 5 || len(n.Questions[0].Apps) != 2 || !n.Questions[0].Everywhere {
		t.Fatalf("questions = %+v", n.Questions)
	}
	for _, q := range n.Questions[1:] { // two consents, one about the employer and one about the job
		if len(q.Apps) != 1 || q.Everywhere {
			t.Errorf("%q is shared: %+v", q.Label, q)
		}
	}
	if len(n.Checks) != 2 || n.Checks[0].Kind != "code" || !n.Checks[0].Live || n.Checks[0].LeftMin != 10 || n.Checks[1].Live || n.Checks[1].Kind != "captcha" {
		t.Errorf("checks = %+v", n.Checks)
	}
}

// One answer lets every application go on that has all of its answers: the open browser gets it, the others are queued.
// One that still lacks an answer keeps waiting and no longer asks what was answered.
func TestAnswersContinueEveryApplication(t *testing.T) {
	u := &identity.User{ID: uuid.New()}
	sess := gateway.NewHandoffSession(u.ID)
	sess.MarkWaiting()
	asked := time.Now().Add(-time.Hour)
	q := field("Years of Go experience", "number")
	live := application.Waiting{ID: uuid.New(), State: application.NeedsInput, Since: asked, Questions: []application.Question{q}}
	more := application.Waiting{ID: uuid.New(), State: application.Parked, Stop: application.StopAnswers, Since: asked, Questions: []application.Question{q, field("Notice period", "text")}}
	st := &fakeAppStore{userID: u.ID, app: application.App{ID: live.ID, State: application.NeedsInput}, waiting: []application.Waiting{live, more}}
	srv := &Server{Apps: application.NewService(st), Items: newItems(), Handoffs: fakeHub{sess: sess}, Logger: slog.Default()}

	rec := postForm(srv.answersSave, u, url.Values{"question-0": {q.Label}, "input-0": {"number"}, "answer-0": {"7"}, "everywhere-0": {"1"},
		"question-1": {"Notice period"}, "input-1": {"text"}, "answer-1": {""}, "back": {"/applications/x"}}, nil)
	if rec.Code != http.StatusSeeOther || rec.Header().Get("Location") != "/applications/x" {
		t.Fatalf("%d %s", rec.Code, rec.Header().Get("Location"))
	}
	select {
	case ev := <-sess.Input:
		if !ev.GetResume() || len(ev.GetAnswers()) != 1 || ev.GetAnswers()[0].GetAnswer() != "7" {
			t.Fatalf("event = %+v", ev)
		}
	default:
		t.Fatal("the waiting browser got nothing")
	}
	if len(st.changes) != 1 || st.changes[0].Event != application.EvAnswer {
		t.Fatalf("changes = %+v", st.changes)
	}
	st.waiting = []application.Waiting{more}
	n, err := srv.needs(t.Context(), u)
	if err != nil || len(n.Questions) != 1 || n.Questions[0].Label != "Notice period" {
		t.Fatalf("still asks %+v %v", n.Questions, err)
	}
	// The form asked again after the answer: it did not take it, so the user sees the question once more.
	more.Since = time.Now().Add(time.Hour)
	st.waiting = []application.Waiting{more}
	if n, _ := srv.needs(t.Context(), u); len(n.Questions) != 2 {
		t.Fatalf("a refused answer is not asked again: %+v", n.Questions)
	}
}

// A code goes to the browser that waits for it and nowhere else: it is no answer to keep.
func TestCodeGoesToTheBrowserOnly(t *testing.T) {
	u := &identity.User{ID: uuid.New()}
	sess := gateway.NewHandoffSession(u.ID)
	until := time.Now().Add(10 * time.Minute)
	w := application.Waiting{ID: uuid.New(), State: application.NeedsInput, HandoffUntil: &until, Questions: []application.Question{{Kind: "security_code", Label: "Security code"}}}
	st := &fakeAppStore{userID: u.ID, app: application.App{ID: w.ID, State: application.NeedsInput}, qs: w.Questions, waiting: []application.Waiting{w}}
	srv := &Server{Apps: application.NewService(st), Items: newItems(), Handoffs: fakeHub{sess: sess}, Logger: slog.Default()}
	send := func(code string) string {
		rec := postForm(srv.appDo(srv.appCode, "flash.apps.code"), u, url.Values{"code": {code}}, map[string]string{"id": w.ID.String()})
		return rec.Header().Get("Set-Cookie")
	}
	if got := send("AB12CD"); !strings.Contains(got, "moved_on") || len(sess.Input) != 0 {
		t.Fatalf("a code was taken although no browser waits: %s", got)
	}
	sess.MarkWaiting()
	if got := send("  "); !strings.Contains(got, "moved_on") || len(sess.Input) != 0 {
		t.Fatalf("an empty code was sent: %s", got)
	}
	n, err := srv.needs(t.Context(), u)
	if err != nil {
		t.Fatal(err)
	}
	if page := render(t, views.AppBody(views.AppDetail{ID: w.ID.String(), Key: "waiting", Needs: n})); !strings.Contains(page, `action="/applications/`+w.ID.String()+`/code"`) {
		t.Fatalf("no field for the code: %s", page)
	}
	if got := send(" AB12CD "); !strings.Contains(got, "flash.apps.code") {
		t.Fatalf("code: %s", got)
	}
	ev := <-sess.Input
	if a := ev.GetAnswers(); !ev.GetResume() || len(a) != 1 || a[0].GetAnswer() != "AB12CD" || a[0].GetQuestion() != "Security code" {
		t.Fatalf("event = %+v", ev)
	}
	if bank, _ := srv.Items.Answers(t.Context(), u.ID); len(bank) != 0 {
		t.Fatalf("the code was kept: %+v", bank)
	}
}

// The browser may be gone although its application still says it waits: then a new run uses the answers.
func TestAnswersWithoutTheBrowserQueueAgain(t *testing.T) {
	u := &identity.User{ID: uuid.New()}
	for _, state := range []application.State{application.NeedsInput, application.Parked} {
		w := application.Waiting{ID: uuid.New(), State: state, Since: time.Now().Add(-time.Hour), Questions: []application.Question{field("Work permit", "text")}}
		if state == application.Parked {
			w.Stop = application.StopAnswers
		}
		st := &fakeAppStore{userID: u.ID, app: application.App{ID: w.ID, State: state}, waiting: []application.Waiting{w}}
		srv := &Server{Apps: application.NewService(st), Items: newItems(), Handoffs: fakeHub{sess: gateway.NewHandoffSession(u.ID)}, Logger: slog.Default()}
		postForm(srv.answersSave, u, url.Values{"question-0": {"Work permit"}, "input-0": {"text"}, "answer-0": {"Yes"}, "everywhere-0": {"1"}}, nil)
		if len(st.changes) != 1 || st.changes[0].Event != application.EvRequeue || st.app.State != application.Queued {
			t.Errorf("%s: changes = %+v, state %s", state, st.changes, st.app.State)
		}
	}
}

// Consent is kept for the applications that asked unless the user gives it to every employer; other answers follow the
// same switch (#625).
func TestToSave(t *testing.T) {
	a, b := uuid.NewString(), uuid.NewString()
	const consent = "I agree to the processing of personal data *"
	for _, tt := range []struct {
		q          string
		everywhere []string
		apps       []string
		n          int
		scoped     bool
		all        bool
	}{
		{consent, nil, []string{a}, 1, true, false},
		{consent, []string{"1"}, []string{a}, 1, false, true},
		{"Why us?", nil, []string{a, b, "nonsense"}, 2, true, false},
		{"Notice period", []string{"1"}, []string{a, b}, 1, false, false},
	} {
		got := toSave(tt.q, "Yes", tt.everywhere, tt.apps)
		if len(got) != tt.n || (got[0].Application != "") != tt.scoped || got[0].AllEmployers != tt.all {
			t.Errorf("%q %v: %+v", tt.q, tt.everywhere, got)
		}
	}
}

func TestSimilarAnswer(t *testing.T) {
	bank := []profile.Answer{
		{Question: "Do you need a visa sponsorship to work in Germany?", Answer: "No"},
		{Question: "What are your salary expectations?", Answer: "70000"},
	}
	for _, c := range []struct {
		q, want string
		ok      bool
	}{
		{"Will you need visa sponsorship to work in Germany?", "No", true},
		{"Salary expectations (EUR per year)", "70000", true},
		{"What is your favorite color?", "", false},
		{"", "", false},
	} {
		got, ok := similarAnswer(c.q, bank)
		if ok != c.ok || (ok && got.Answer != c.want) {
			t.Errorf("%q: got %q %v, want %q %v", c.q, got.Answer, ok, c.want, c.ok)
		}
	}
}

func TestTakes(t *testing.T) {
	for _, c := range []struct {
		q      application.Question
		answer string
		want   bool
	}{
		{field("", "checkbox"), "Yes", true}, {field("", "checkbox"), "maybe", false},
		{field("", "select", "Germany", "Austria"), "Austria", true}, {field("", "select", "Germany", "Austria"), "France", false},
		{field("", "checkbox_group", "Go", "Rust"), "Go; Rust", true}, {field("", "checkbox_group", "Go", "Rust"), "Go; Java", false},
		{field("", "text"), "anything", true}, {field("", "text"), "", false},
		{application.Question{Input: "text", MaxLength: 3}, "four", false},
	} {
		if got := takes(c.q, c.answer); got != c.want {
			t.Errorf("%+v %q: %v", c.q, c.answer, got)
		}
	}
}

func TestFormAnswerPerControl(t *testing.T) {
	cases := []struct {
		input  string
		values []string
		want   string
	}{
		{"checkbox", []string{"No"}, "No"},
		{"checkbox", []string{"No", "Yes"}, "Yes"},
		{"checkbox_group", []string{"Go", "Kubernetes"}, "Go; Kubernetes"},
		{"select", []string{""}, ""},
		{"radio", []string{"Berlin"}, "Berlin"},
		{"text", []string{"  Max  "}, "Max"},
		{"text", []string{string([]byte{'g', 'e', 'm', 0xe4, 0xdf})}, "gem"}, // invalid UTF-8 never reaches the runner
	}
	for _, c := range cases {
		if got := formAnswer(c.input, c.values); got != c.want {
			t.Errorf("%s %v = %q, want %q", c.input, c.values, got, c.want)
		}
	}
}

// render returns a part of a page.
func render(t *testing.T, c templ.Component) string {
	t.Helper()
	var b strings.Builder
	if err := c.Render(t.Context(), &b); err != nil {
		t.Fatal(err)
	}
	return b.String()
}

func TestQuestionsRenderMatchingControls(t *testing.T) {
	app := []views.AppRef{{ID: uuid.NewString(), Company: "Muster GmbH"}}
	html := render(t, views.AnswerForm([]views.OpenQuestion{
		{Label: "I agree to the privacy policy*", Input: "checkbox", Consent: true, Apps: app},
		{Label: "Work permit?", Input: "radio", Options: []string{"Yes", "No"}, Everywhere: true, Apps: app},
		{Label: "Country", Input: "select", Options: []string{"Germany", "Austria", "Switzerland", "France", "Spain", "Italy", "Poland", "Belgium", "Denmark"}, Everywhere: true, Apps: app},
		{Label: "Start date", Input: "date", Everywhere: true, Apps: app},
		{Label: "Resume", Input: "file", Apps: app},
		{Label: "Ready to travel", Input: "checkbox", Everywhere: true, Apps: app},
	}, "/"))
	for _, want := range []string{`type="checkbox" id="q-0" name="answer-0" value="Yes"`, `type="radio" id="q-1-0" name="answer-1" value="Yes"`,
		`<select class="ui-input" id="q-2" name="answer-2"`, `id="q-3" name="answer-3" type="date"`, `href="/me#documents"`, `type="radio" id="q-5-1" name="answer-5" value="No"`,
		// Consent is given to one employer: the switch for all of them starts off. Other answers count everywhere.
		`type="checkbox" id="everywhere-0" name="everywhere-0" value="1">`, "Use this answer for other companies, too", `type="hidden" name="everywhere-1" value="1"`} {
		if !strings.Contains(html, want) {
			t.Errorf("missing %s", want)
		}
	}
	if strings.Contains(html, "<textarea") {
		t.Error("no question here is free text")
	}
}

// Questions that many jobs ask come with the ones applications wait for, the most useful first, and none twice.
func TestUnlocksJoinTheQuestions(t *testing.T) {
	list := withUnlocks([]views.OpenQuestion{openQuestion(field("Notice period?", "text"), nil)}, []foresight.Unlock{
		{Question: foresight.Question{Label: "Have you been on call?", Input: "text"}, Jobs: 14, Suggestion: "Yes, two years."}, {Question: foresight.Question{Label: "notice period", Input: "text"}, Jobs: 3},
		{Question: foresight.Question{Label: "Country", Input: "select", Options: []string{"Germany", "Austria"}}, Jobs: 2, Suggestion: "France"}})
	if len(list) != 3 || list[0].Jobs != 14 || list[0].Draft != "Yes, two years." || !list[0].Everywhere || list[1].Jobs != 3 {
		t.Fatalf("%+v", list)
	}
	if list[2].Draft != "" {
		t.Error("suggests an answer the form does not offer")
	}
}

// "Not now" puts a question off for a while, without a way to write anything else into the cookie.
func TestPutAside(t *testing.T) {
	s := newScenery("week", "en")
	key := questionKey("Have you been on call before?")
	home := s.get("/", false).Body.String()
	if !strings.Contains(home, "Read and reply") {
		t.Fatal("an invitation does not come first")
	}
	rec := s.post("/later", url.Values{"key": {key}, "back": {"/round"}}, false)
	if c := rec.Header().Get("Set-Cookie"); rec.Header().Get("Location") != "/round" || !strings.Contains(c, laterCookie+"="+key) {
		t.Fatalf("%s %s", rec.Header().Get("Location"), c)
	}
	if c := s.post("/later", url.Values{"key": {"a;b"}}, false).Header().Get("Set-Cookie"); strings.Contains(c, laterCookie) {
		t.Errorf("kept %q", c)
	}
}

// Field questions are answered on their form: the live view's Continue would send no answer.
func TestScreenEventResumeGuardsFieldQuestions(t *testing.T) {
	ctx, appID := t.Context(), uuid.New()
	u := &identity.User{ID: uuid.New()}
	if ev := (&Server{}).screenEvent(ctx, u, appID, screenInputMsg{Type: "resume"}); ev == nil || !ev.GetResume() {
		t.Fatalf("screenEvent without Apps = %v, want resume event", ev)
	}
	st := &fakeAppStore{userID: u.ID, app: application.App{ID: appID, State: application.NeedsInput}, qs: []application.Question{field("Salary", "text")}}
	srv := &Server{Apps: application.NewService(st)}
	if ev := srv.screenEvent(ctx, u, appID, screenInputMsg{Type: "resume"}); ev != nil || len(st.changes) != 0 {
		t.Fatalf("screenEvent with open field questions = %v, changes %+v", ev, st.changes)
	}
	st.qs = []application.Question{{Kind: "captcha", Label: "Solve CAPTCHA"}}
	if ev := srv.screenEvent(ctx, u, appID, screenInputMsg{Type: "resume"}); ev == nil || !ev.GetResume() {
		t.Fatalf("screenEvent with a CAPTCHA = %v, want resume event", ev)
	}
	if len(st.changes) != 1 || st.changes[0].Event != application.EvAnswer {
		t.Fatalf("changes = %+v, want single EvAnswer", st.changes)
	}
}
