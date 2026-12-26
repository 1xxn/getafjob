//go:build browser

package engine

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/go-rod/rod"
	"github.com/go-rod/rod/lib/proto"

	"github.com/1xxn/getafjob/internal/runner/browser"
	"github.com/1xxn/getafjob/internal/runner/executor"
)

// site serves the fixtures and records POST /submit.
type site struct {
	*httptest.Server
	mu   sync.Mutex
	subs []map[string]any
}

func newSite(t *testing.T) *site {
	t.Helper()
	dir := os.Getenv("GETAFJOB_FIXTURES_DIR")
	if dir == "" {
		dir = filepath.Join("..", "..", "..", "testdata", "fixtures", "site")
	}
	s := &site{}
	mux := http.NewServeMux()
	mux.Handle("GET /", http.FileServer(http.Dir(dir)))
	mux.HandleFunc("POST /submit", func(w http.ResponseWriter, r *http.Request) {
		var body map[string]any
		_ = json.NewDecoder(r.Body).Decode(&body)
		s.mu.Lock()
		s.subs = append(s.subs, body)
		s.mu.Unlock()
		w.WriteHeader(http.StatusNoContent)
	})
	s.Server = httptest.NewServer(mux)
	t.Cleanup(s.Close)
	return s
}

func (s *site) submissions() []map[string]any {
	s.mu.Lock()
	defer s.mu.Unlock()
	return slices.Clone(s.subs)
}

// coord records what the engine reports.
type coord struct {
	mu        sync.Mutex
	calls     []string
	refuse    error
	asked     []Question
	confirmed bool
	pages     []int // form page of each checkpoint
}

func (c *coord) log(s string) { c.mu.Lock(); c.calls = append(c.calls, s); c.mu.Unlock() }

func (c *coord) Checkpoint(_ context.Context, cp Checkpoint) error {
	if len(cp.Screenshot) == 0 {
		return errors.New("checkpoint without screenshot")
	}
	c.log("checkpoint:" + string(cp.Step))
	c.mu.Lock()
	c.pages = append(c.pages, cp.Page)
	c.mu.Unlock()
	return nil
}
func (c *coord) Ask(_ context.Context, qs []Question) error { c.asked = qs; c.log("ask"); return nil }
func (c *coord) BeginSubmit(context.Context) error          { c.log("begin_submit"); return c.refuse }
func (c *coord) Submitted(_ context.Context, confirmed bool, _ browser.Effect) error {
	c.confirmed = confirmed
	c.log("submitted")
	return nil
}
func (c *coord) Bounced(_ context.Context, reason string) error {
	c.log("bounced:" + reason)
	return nil
}
func (c *coord) Unclear(context.Context, browser.Effect) error { c.log("unclear"); return nil }
func (c *coord) Park(_ context.Context, reason string, _ []byte) error {
	c.log("park:" + reason)
	return nil
}

// planner answers fields by label prefix; required fields it does not know become questions.
type planner map[string]executor.Value

func (pl planner) Plan(_ context.Context, st *browser.State) (executor.Plan, []Question, error) {
	plan := executor.Plan{Origins: []string{originOf(st.Frames[0].URL)}}
	var qs []Question
	for _, f := range st.Fields() {
		if IsSecurityCode(f) {
			if strings.TrimSpace(f.Value) == "" {
				qs = append(qs, Question{Kind: "security_code", FieldID: f.ID, Label: f.Label})
			}
			continue
		}
		matched := false
		for prefix, v := range pl {
			if strings.HasPrefix(f.Label, prefix) {
				v.FieldID, v.Label = f.ID, f.Label
				plan.Values = append(plan.Values, v)
				matched = true
				break
			}
		}
		if !matched && f.Required {
			qs = append(qs, Question{Kind: "field", FieldID: f.ID, Label: f.Label})
		}
	}
	return plan, qs, nil
}

func originOf(raw string) string {
	u, _ := url.Parse(raw)
	return u.Scheme + "://" + u.Host
}

type run struct {
	site  *site
	page  *rod.Page
	docs  *browser.Documents
	coord *coord
}

func start(t *testing.T, fixture string) *run {
	t.Helper()
	s := newSite(t)
	b, err := browser.Launch(context.Background(), browser.Options{Bin: os.Getenv("GETAFJOB_BROWSER_BIN")})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = b.Close(context.Background()) })
	p, err := b.Page(proto.TargetCreateTarget{})
	if err != nil {
		t.Fatal(err)
	}
	p = p.Timeout(90 * time.Second)
	if err := p.Navigate(s.URL + "/" + fixture); err != nil {
		t.Fatal(err)
	}
	if err := p.WaitLoad(); err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "Max_Mustermann_CV.pdf"), []byte("%PDF-1.4\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	docs, err := browser.NewDocuments(dir)
	if err != nil {
		t.Fatal(err)
	}
	return &run{site: s, page: p, docs: docs, coord: &coord{}}
}

func (r *run) engine(pl planner) *Engine {
	return &Engine{Exec: &executor.Executor{Docs: r.docs}, Planner: pl, Coord: r.coord, Wait: 5 * time.Second}
}

var cv = executor.Value{Files: []string{"Max_Mustermann_CV.pdf"}, Source: "document#0192f3a4-5b6c-7d8e-9f01-23456789abcd"}

func TestMultiPageApplication(t *testing.T) {
	r := start(t, "step1.html")
	pl := planner{
		"Vorname":           {Text: "Max", Source: "profile.personal.first_name"},
		"Nachname":          {Text: "Mustermann", Source: "profile.personal.last_name"},
		"E-Mail":            {Text: "max.mustermann@example.org", Source: "profile.personal.email"},
		"Telefonnummer":     {Text: "+49 30 1234567", Source: "profile.personal.phone"},
		"Lebenslauf":        cv,
		"Ich willige":       {Text: "true", Source: "answer#1"},
		"Ich möchte in den": {Text: "false", Source: "profile.talent_pool"},
	}
	if err := r.engine(pl).Run(t.Context(), browser.Of(r.page)); err != nil {
		t.Fatalf("run: %v (calls %v)", err, r.coord.calls)
	}
	subs := r.site.submissions()
	if len(subs) != 1 || subs[0]["vorname"] != "Max" || subs[0]["tel"] != "+49 30 1234567" || subs[0]["cv"] != "Max_Mustermann_CV.pdf" ||
		subs[0]["datenschutz"] != true || subs[0]["talentpool"] != false {
		t.Fatalf("submissions = %v", subs)
	}
	if !r.coord.confirmed {
		t.Fatal("confirmation page not recognized")
	}
	begin := slices.Index(r.coord.calls, "begin_submit")
	if begin < 0 || slices.Index(r.coord.calls, "submitted") < begin {
		t.Fatalf("calls = %v", r.coord.calls)
	}
}

// A question on page 2 hands the run to the user; after the answer the next Run continues on page 2.
func TestPageContinuesAfterTheAnswer(t *testing.T) {
	r := start(t, "step1.html")
	pl := planner{
		"Vorname":           {Text: "Max", Source: "profile.personal.first_name"},
		"Nachname":          {Text: "Mustermann", Source: "profile.personal.last_name"},
		"E-Mail":            {Text: "max.mustermann@example.org", Source: "profile.personal.email"},
		"Telefonnummer":     {Text: "+49 30 1234567", Source: "profile.personal.phone"},
		"Lebenslauf":        cv,
		"Ich möchte in den": {Text: "false", Source: "profile.talent_pool"},
	}
	e := r.engine(pl)
	if err := e.Run(t.Context(), browser.Of(r.page)); !errors.Is(err, ErrAsked) {
		t.Fatalf("run: %v (calls %v)", err, r.coord.calls)
	}
	asked := len(r.coord.pages)
	pl["Ich willige"] = executor.Value{Text: "true", Source: "answer#1"}
	if err := e.Run(t.Context(), browser.Of(r.page)); err != nil {
		t.Fatalf("run after the answer: %v (calls %v)", err, r.coord.calls)
	}
	if got := r.coord.pages[asked-1]; got != 2 {
		t.Fatalf("question asked on page %d, want 2 (pages %v)", got, r.coord.pages)
	}
	if got := r.coord.pages[asked]; got != 2 {
		t.Fatalf("after the answer the run continued on page %d, want 2 (pages %v)", got, r.coord.pages)
	}
}

// A page that does not go on because of a field it did not mark as required asks for that field.
func TestNextPageNamesAMissingField(t *testing.T) {
	r := start(t, "next_refused.html")
	pl := planner{"First Name": {Text: "Max", Source: "profile.personal.first_name"}}
	e := r.engine(pl)
	if err := e.Run(t.Context(), browser.Of(r.page)); !errors.Is(err, ErrAsked) {
		t.Fatalf("run: %v (calls %v)", err, r.coord.calls)
	}
	if len(r.coord.asked) != 1 || r.coord.asked[0].Label != "Favorite editor" || !r.coord.asked[0].Required || r.coord.asked[0].Hint != "Please tell us your editor" {
		t.Fatalf("asked %+v", r.coord.asked)
	}
	pl["Favorite editor"] = executor.Value{Text: "vim", Source: "answer#1"}
	if err := e.Run(t.Context(), browser.Of(r.page)); err != nil || !r.coord.confirmed {
		t.Fatalf("after the answer: %v (calls %v)", err, r.coord.calls)
	}
}

// A form that always sends to one more page parks after maxPages pages, without a submit (threat D2).
func TestFormPageLimit(t *testing.T) {
	r := start(t, "endless.html")
	err := r.engine(planner{"Vorname": {Text: "Max", Source: "profile.personal.first_name"}}).Run(t.Context(), browser.Of(r.page))
	if !errors.Is(err, ErrParked) {
		t.Fatalf("run: %v, want parked (calls %v)", err, r.coord.calls)
	}
	if want := "park:more than 12 form pages"; !slices.Contains(r.coord.calls, want) {
		t.Fatalf("calls %v, want %q", r.coord.calls, want)
	}
	if slices.Contains(r.coord.calls, "begin_submit") || len(r.site.submissions()) != 0 {
		t.Fatalf("submitted: calls %v", r.coord.calls)
	}
	if last := r.coord.pages[len(r.coord.pages)-1]; last != maxPages {
		t.Fatalf("last page %d, want %d (pages %v)", last, maxPages, r.coord.pages)
	}
}

func TestSubmitUsesTheButtonInsideTheForm(t *testing.T) {
	r := start(t, "greenhouse_header_submit.html")
	pl := planner{
		"First Name": {Text: "Max", Source: "profile.personal.first_name"},
		"Last Name":  {Text: "Mustermann", Source: "profile.personal.last_name"},
		"Email":      {Text: "max.mustermann@example.org", Source: "profile.personal.email"},
		"Resume/CV":  cv,
	}
	if err := r.engine(pl).Run(t.Context(), browser.Of(r.page)); err != nil {
		t.Fatalf("run: %v (calls %v)", err, r.coord.calls)
	}
	if subs := r.site.submissions(); len(subs) != 1 || subs[0]["resume"] != "Max_Mustermann_CV.pdf" {
		t.Fatalf("submissions = %v", subs)
	}
	if !r.coord.confirmed {
		t.Fatal("confirmation page not recognized")
	}
}

// A submit that waits for the user's approval parks with its own reason, without a click and without an error.
func TestApprovalParksWithoutAClick(t *testing.T) {
	r := start(t, "greenhouse_header_submit.html")
	r.coord.refuse = errors.Join(ErrNeedsApproval, errors.New("aborted"))
	pl := planner{
		"First Name": {Text: "Max", Source: "profile.personal.first_name"},
		"Last Name":  {Text: "Mustermann", Source: "profile.personal.last_name"},
		"Email":      {Text: "max.mustermann@example.org", Source: "profile.personal.email"},
		"Resume/CV":  cv,
	}
	if err := r.engine(pl).Run(t.Context(), browser.Of(r.page)); !errors.Is(err, ErrParked) {
		t.Fatalf("run: %v, want parked", err)
	}
	if !slices.Contains(r.coord.calls, "park:"+ParkApproval) {
		t.Fatalf("calls = %v", r.coord.calls)
	}
	time.Sleep(time.Second)
	if subs := r.site.submissions(); len(subs) != 0 {
		t.Fatalf("submitted anyway: %v", subs)
	}
}

func TestNoClickWithoutRegisteredSubmit(t *testing.T) {
	r := start(t, "greenhouse_header_submit.html")
	r.coord.refuse = errors.New("already submitted")
	pl := planner{
		"First Name": {Text: "Max", Source: "profile.personal.first_name"},
		"Last Name":  {Text: "Mustermann", Source: "profile.personal.last_name"},
		"Email":      {Text: "max.mustermann@example.org", Source: "profile.personal.email"},
		"Resume/CV":  cv,
	}
	if err := r.engine(pl).Run(t.Context(), browser.Of(r.page)); err == nil {
		t.Fatal("run went on without a registered submit")
	}
	time.Sleep(time.Second)
	if subs := r.site.submissions(); len(subs) != 0 {
		t.Fatalf("submitted anyway: %v", subs)
	}
}

func TestUnknownRequiredFieldAsksTheUser(t *testing.T) {
	r := start(t, "greenhouse_header_submit.html")
	pl := planner{"First Name": {Text: "Max", Source: "profile.personal.first_name"}}
	if err := r.engine(pl).Run(t.Context(), browser.Of(r.page)); !errors.Is(err, ErrAsked) {
		t.Fatalf("run: %v", err)
	}
	if len(r.coord.asked) != 3 || slices.Contains(r.coord.calls, "begin_submit") {
		t.Fatalf("asked %v, calls %v", r.coord.asked, r.coord.calls)
	}
	if v := r.page.MustEval(`() => document.getElementById("first_name").value`).Str(); v != "" {
		t.Fatalf("filled before asking: %q", v)
	}
}

// With FillBeforeAsk the known fields are filled before the question, so the user takes over a nearly full form.
func TestFillBeforeAskFillsKnownFields(t *testing.T) {
	r := start(t, "greenhouse_header_submit.html")
	pl := planner{"First Name": {Text: "Max", Source: "profile.personal.first_name"}}
	e := r.engine(pl)
	e.FillBeforeAsk = true
	if err := e.Run(t.Context(), browser.Of(r.page)); !errors.Is(err, ErrAsked) {
		t.Fatalf("run: %v", err)
	}
	if v := r.page.MustEval(`() => document.getElementById("first_name").value`).Str(); v != "Max" {
		t.Fatalf("first name = %q, want Max before the question", v)
	}
	if slices.Contains(r.coord.calls, "begin_submit") {
		t.Fatalf("calls %v", r.coord.calls)
	}
}

func TestPrepareReachesTheForm(t *testing.T) {
	cases := map[string]string{
		"posting.html":                  "/apply.html",                    // link opens a new tab with an embedded form
		"lazy_embed.html":               "/lazy_embed.html",               // lazy iframe below the fold
		"popup_posting.html":            "/apply.html",                    // self-closing popup, the opener moves on
		"cookie_posting.html":           "/greenhouse_header_submit.html", // cookie banner over the page
		"external_posting.html":         "/greenhouse_header_submit.html", // external link to the employer form
		"jobboard_external.html":        "/greenhouse_header_submit.html", // shadow-DOM cookie modal + external link
		"greenhouse_header_submit.html": "/greenhouse_header_submit.html",
		"interested_posting.html":       "/greenhouse_header_submit.html", // "I'm interested" next to a job alert box
	}
	for fixture, want := range cases {
		t.Run(fixture, func(t *testing.T) {
			r := start(t, fixture)
			p, err := r.engine(nil).Prepare(t.Context(), browser.Of(r.page))
			if err != nil {
				t.Fatalf("prepare: %v", err)
			}
			info, err := p.Info()
			if err != nil || !strings.HasSuffix(info.URL, want) {
				t.Fatalf("at %v, want %s", info, want)
			}
			switch fixture {
			case "cookie_posting.html":
				if c := p.MustEval(`() => document.cookie`).Str(); c != "consent=necessary" {
					t.Fatalf("cookie = %q", c)
				}
			case "jobboard_external.html":
				if c := r.page.MustEval(`() => document.cookie`).Str(); c != "consent=declined" {
					t.Fatalf("opener cookie = %q", c)
				}
				if c := p.MustEval(`() => document.cookie`).Str(); c != "consent=declined" {
					t.Fatalf("target cookie = %q", c)
				}
			}
		})
	}
}

func TestPrepareGivesUpWithoutAForm(t *testing.T) {
	r := start(t, "clicks.html")
	if _, err := r.engine(nil).Prepare(t.Context(), browser.Of(r.page)); !errors.Is(err, ErrNoForm) {
		t.Fatalf("prepare: %v", err)
	}
}

func TestPrepareNamesASignIn(t *testing.T) {
	r := start(t, "signin_gate.html")
	if _, err := r.engine(nil).Prepare(t.Context(), browser.Of(r.page)); !errors.Is(err, ErrSignIn) {
		t.Fatalf("prepare: %v", err)
	}
	e := r.engine(planner{})
	if err := e.Run(t.Context(), browser.Of(r.page)); !errors.Is(err, ErrParked) || !strings.HasPrefix(r.coord.calls[len(r.coord.calls)-1], "park:account: ") {
		t.Fatalf("run: %v, calls %v", err, r.coord.calls)
	}
}

// A check for humans in front of the form goes to the user; Prepare goes on where they left the page.
func TestPrepareAsksForACaptchaOnTheWay(t *testing.T) {
	r := start(t, "captcha_gate.html")
	e := r.engine(nil)
	e.Wait = time.Second
	p, err := e.Prepare(t.Context(), browser.Of(r.page))
	if !errors.Is(err, ErrAsked) || len(r.coord.asked) != 1 || r.coord.asked[0].Kind != "captcha" {
		t.Fatalf("prepare: %v, asked %+v", err, r.coord.asked)
	}
	p.MustEval("() => window.solve()")
	_ = p.WaitLoad()
	if p, err = e.Prepare(t.Context(), p); err != nil {
		t.Fatalf("after the check: %v", err)
	}
	if info, err := p.Info(); err != nil || !strings.HasSuffix(info.URL, "/greenhouse_header_submit.html") {
		t.Fatalf("at %v", info)
	}
}

func TestPrepareStopsOnEmailApply(t *testing.T) {
	r := start(t, "email_posting.html")
	if _, err := r.engine(nil).Prepare(t.Context(), browser.Of(r.page)); !errors.Is(err, ErrEmailApply) {
		t.Fatalf("prepare: %v", err)
	}
}

func TestSilentAndDeadSubmits(t *testing.T) {
	pl := planner{
		"First Name": {Text: "Max", Source: "profile.personal.first_name"},
		"Last Name":  {Text: "Mustermann", Source: "profile.personal.last_name"},
		"Email":      {Text: "max.mustermann@example.org", Source: "profile.personal.email"},
	}

	t.Run("silent submit stays unclear", func(t *testing.T) {
		r := start(t, "silent_submit.html")
		e := r.engine(pl)
		e.Wait = 2 * time.Second
		if err := e.Run(t.Context(), browser.Of(r.page)); err != nil {
			t.Fatalf("run: %v (calls %v)", err, r.coord.calls)
		}
		if subs := r.site.submissions(); len(subs) != 1 || subs[0]["form"] != "silent_submit" {
			t.Fatalf("submissions = %v", subs)
		}
		if r.coord.confirmed || !slices.Contains(r.coord.calls, "unclear") {
			t.Fatalf("confirmed=%v, calls=%v", r.coord.confirmed, r.coord.calls)
		}
	})

	t.Run("dead submit retries once and parks", func(t *testing.T) {
		r := start(t, "dead_submit.html")
		e := r.engine(pl)
		e.Wait = 1500 * time.Millisecond
		if err := e.Run(t.Context(), browser.Of(r.page)); !errors.Is(err, ErrParked) {
			t.Fatalf("run: %v (calls %v)", err, r.coord.calls)
		}
		if !slices.Contains(r.coord.calls, "park:submit had no effect after one retry") {
			t.Fatalf("calls = %v", r.coord.calls)
		}
		if clicks := r.page.MustEval(`() => window.deadSubmitClicks || 0`).Int(); clicks != 2 {
			t.Fatalf("deadSubmitClicks = %d, want 2 (initial + 1 retry)", clicks)
		}
	})
}

func TestSecurityCodeAlwaysGoesToHuman(t *testing.T) {
	r := start(t, "security_code.html")
	// Even when the planner has an answer for the security code label, the engine asks the human first.
	pl := planner{
		"First Name":    {Text: "Max", Source: "profile.personal.first_name"},
		"Last Name":     {Text: "Mustermann", Source: "profile.personal.last_name"},
		"Email":         {Text: "max.mustermann@example.org", Source: "profile.personal.email"},
		"Security code": {Text: "STALE999", Source: "answer#1"},
	}
	if err := r.engine(pl).Run(t.Context(), browser.Of(r.page)); !errors.Is(err, ErrAsked) {
		t.Fatalf("first run: %v", err)
	}
	if len(r.coord.asked) != 1 || r.coord.asked[0].Kind != "security_code" {
		t.Fatalf("asked = %+v", r.coord.asked)
	}
	// Simulate the human entering the e-mail code in the remote browser during handoff.
	r.page.MustEval(`() => { document.getElementById("security_code").value = "73918462"; }`)
	delete(pl, "Security code")
	if err := r.engine(pl).Run(t.Context(), browser.Of(r.page)); err != nil {
		t.Fatalf("second run after human code entry: %v (calls %v)", err, r.coord.calls)
	}
	subs := r.site.submissions()
	if len(subs) != 1 || subs[0]["security_code"] != "73918462" {
		t.Fatalf("submissions = %v", subs)
	}
}

func TestCaptchaCountsAsSolvedOnlyWithToken(t *testing.T) {
	pl := planner{
		"First Name": {Text: "Max", Source: "profile.personal.first_name"},
		"Last Name":  {Text: "Mustermann", Source: "profile.personal.last_name"},
		"Email":      {Text: "max.mustermann@example.org", Source: "profile.personal.email"},
	}

	t.Run("turnstile requires token not just checkbox", func(t *testing.T) {
		r := start(t, "turnstile.html")
		r.page.MustEval(`() => { document.getElementById("cf-check").checked = true; }`)
		if err := r.engine(pl).Run(t.Context(), browser.Of(r.page)); !errors.Is(err, ErrAsked) {
			t.Fatalf("without token: %v", err)
		}
		if len(r.coord.asked) != 1 || r.coord.asked[0].Kind != "captcha" {
			t.Fatalf("asked = %+v", r.coord.asked)
		}
		r.page.MustEval(`() => { document.getElementById("cf-token").value = "XXXX.DUMMY.TOKEN.XXXX"; }`)
		if err := r.engine(pl).Run(t.Context(), browser.Of(r.page)); err != nil {
			t.Fatalf("with token: %v (calls %v)", err, r.coord.calls)
		}
		if subs := r.site.submissions(); len(subs) != 1 || subs[0]["turnstile"] != "XXXX.DUMMY.TOKEN.XXXX" {
			t.Fatalf("submissions = %v", subs)
		}
	})

	t.Run("recaptcha test key requires token", func(t *testing.T) {
		r := start(t, "recaptcha_testkey.html")
		if err := r.engine(pl).Run(t.Context(), browser.Of(r.page)); !errors.Is(err, ErrAsked) {
			t.Fatalf("without token: %v", err)
		}
		if len(r.coord.asked) != 1 || r.coord.asked[0].Kind != "captcha" {
			t.Fatalf("asked = %+v", r.coord.asked)
		}
		r.page.MustEval(`() => { document.getElementById("g-recaptcha-response").value = "03AGdBq24PBCbwiDRaS_test_token"; }`)
		if err := r.engine(pl).Run(t.Context(), browser.Of(r.page)); err != nil {
			t.Fatalf("with token: %v (calls %v)", err, r.coord.calls)
		}
		if subs := r.site.submissions(); len(subs) != 1 || subs[0]["recaptcha"] != "03AGdBq24PBCbwiDRaS_test_token" {
			t.Fatalf("submissions = %v", subs)
		}
	})
}

// What the page shows after the click decides: a refused form has sent nothing and the run goes on, a CAPTCHA script
// without anything to solve never stops it.
func TestAfterTheClick(t *testing.T) {
	pl := planner{
		"First Name": {Text: "Max", Source: "profile.personal.first_name"},
		"Last Name":  {Text: "Mustermann", Source: "profile.personal.last_name"},
		"Email":      {Text: "max.mustermann@example.org", Source: "profile.personal.email"},
	}
	run := func(t *testing.T, fixture string) (*run, *Engine, error) {
		t.Helper()
		r := start(t, fixture)
		e := r.engine(pl)
		e.Wait = 2 * time.Second
		return r, e, e.Run(t.Context(), browser.Of(r.page))
	}

	t.Run("invisible CAPTCHA script", func(t *testing.T) {
		r, _, err := run(t, "captcha_invisible.html")
		if err != nil || !r.coord.confirmed || len(r.site.submissions()) != 1 {
			t.Fatalf("run: %v, confirmed %v, asked %v, calls %v", err, r.coord.confirmed, r.coord.asked, r.coord.calls)
		}
	})

	t.Run("challenge after the click, solved by the user", func(t *testing.T) {
		r, e, err := run(t, "captcha_invisible.html?challenge")
		if !errors.Is(err, ErrAsked) || len(r.coord.asked) != 1 || r.coord.asked[0].Kind != "captcha" {
			t.Fatalf("run: %v, asked %v, calls %v", err, r.coord.asked, r.coord.calls)
		}
		if !slices.Contains(r.coord.calls, "bounced:it asks for a check that you are human") {
			t.Fatalf("calls %v", r.coord.calls)
		}
		r.page.MustEval("() => window.solve()") // the page sends the form itself
		if err := e.Run(t.Context(), browser.Of(r.page)); err != nil || !r.coord.confirmed {
			t.Fatalf("after solving: %v, confirmed %v, calls %v", err, r.coord.confirmed, r.coord.calls)
		}
		if n := len(r.site.submissions()); n != 1 {
			t.Fatalf("%d submissions, want 1", n)
		}
	})

	t.Run("CAPTCHA that checks by itself", func(t *testing.T) {
		r, _, err := run(t, "captcha_self.html")
		if err != nil && !errors.Is(err, ErrAsked) || len(r.coord.calls) == 0 {
			t.Fatalf("run: %v, calls %v", err, r.coord.calls)
		}
	})

	t.Run("code after the click", func(t *testing.T) {
		r, _, err := run(t, "code_after_click.html")
		if !errors.Is(err, ErrAsked) || len(r.coord.asked) != 1 || r.coord.asked[0].Kind != "security_code" {
			t.Fatalf("run: %v, asked %v, calls %v", err, r.coord.asked, r.coord.calls)
		}
		if slices.Contains(r.coord.calls, "submitted") || slices.Contains(r.coord.calls, "unclear") {
			t.Fatalf("a form that wants a code counts as sent: %v", r.coord.calls)
		}
	})

	t.Run("message after the click", func(t *testing.T) {
		r, _, err := run(t, "error_after_click.html")
		if !errors.Is(err, ErrParked) || slices.Contains(r.coord.calls, "submitted") {
			t.Fatalf("run: %v, calls %v", err, r.coord.calls)
		}
		if last := r.coord.calls[len(r.coord.calls)-1]; !strings.Contains(last, "upload your resume") {
			t.Fatalf("the form's message is lost: %s", last)
		}
	})
}
