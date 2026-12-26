//go:build browser

package ats

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/go-rod/rod"
	"github.com/go-rod/rod/lib/proto"

	"github.com/1xxn/getafjob/internal/runner/browser"
	"github.com/1xxn/getafjob/internal/runner/engine"
	"github.com/1xxn/getafjob/internal/runner/executor"
	"github.com/1xxn/getafjob/internal/runner/planner"
)

// server stands in for the gateway: it allows every submit, answers consents as the user's mandate would, and keeps
// accounts when they are allowed.
type server struct {
	allowed   bool
	account   *engine.Login
	works     bool
	created   int
	asked     []engine.Question
	parked    string
	confirmed bool
	bounced   int
	states    []engine.FormState
	form      []browser.Field
}

func (s *server) Checkpoint(_ context.Context, cp engine.Checkpoint) error {
	b, err := json.Marshal(cp)
	if err == nil && s.account != nil && strings.Contains(string(b), s.account.Password) {
		err = errors.New("a checkpoint carries the password")
	}
	return err
}
func (s *server) Ask(_ context.Context, qs []engine.Question) error { s.asked = qs; return nil }
func (s *server) BeginSubmit(context.Context) error                 { return nil }
func (s *server) Bounced(context.Context, string) error             { s.bounced++; return nil }
func (s *server) Unclear(context.Context, browser.Effect) error     { return errors.New("unclear") }
func (s *server) Park(_ context.Context, reason string, _ []byte) error {
	s.parked = reason
	return nil
}
func (s *server) Submitted(_ context.Context, confirmed bool, _ browser.Effect) error {
	s.confirmed = confirmed
	return nil
}
func (s *server) FormSeen(_ context.Context, state engine.FormState, _ string, fields []browser.Field) error {
	s.states, s.form = append(s.states, state), slices.Clone(fields)
	return nil
}

func (s *server) Account(context.Context, string) (engine.Login, error) {
	if !s.allowed {
		return engine.Login{}, engine.ErrSignIn
	}
	if s.account == nil {
		s.created++
		s.account = &engine.Login{Name: "max.mustermann@example.org", Password: "Kx7-pQ2mVt9_bRwz"}
	}
	l := *s.account
	l.Known = s.works
	return l, nil
}
func (s *server) AccountWorks(context.Context, string) error { s.works = true; return nil }

var consentRx = regexp.MustCompile(`(?i)datenschutz|privacy|einverstanden|willige`)

func (s *server) Resolve(_ context.Context, _ string, qs []engine.Question) ([]engine.Resolution, error) {
	var out []engine.Resolution
	for i, q := range qs {
		answer := ""
		switch {
		case strings.Contains(q.Label, "andere Stellen"):
			answer = "Nein"
		case !consentRx.MatchString(q.Label):
		case len(q.Options) == 0:
			answer = "true"
		default:
			answer = q.Options[slices.IndexFunc(q.Options, func(o string) bool { return !strings.Contains(o, "nicht") })]
		}
		if answer != "" {
			out = append(out, engine.Resolution{Index: i, ID: "0192f3a4-5b6c-7d8e-9f01-0000000000a1", Answer: answer})
		}
	}
	return out, nil
}

type bench struct {
	url  string
	docs *browser.Documents
	b    *browser.Browser
	subs chan map[string]any
}

func newBench(t *testing.T) *bench {
	t.Helper()
	dir := os.Getenv("GETAFJOB_FIXTURES_DIR")
	if dir == "" {
		dir = filepath.Join("..", "..", "..", "testdata", "fixtures", "site")
	}
	x := &bench{subs: make(chan map[string]any, 10)}
	mux := http.NewServeMux()
	mux.Handle("GET /", http.FileServer(http.Dir(dir)))
	mux.HandleFunc("GET /Vacancies/{id}/Application/{rest...}", func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, "/umantis_form.html?free=1", http.StatusFound)
	})
	mux.HandleFunc("GET /unnamed/apply", func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, "/umantis_form.html?free=1", http.StatusFound)
	})
	var stumbled atomic.Bool
	mux.HandleFunc("GET /stumbles/{page}", func(w http.ResponseWriter, r *http.Request) { // a server error, then the page
		if stumbled.CompareAndSwap(false, true) {
			http.Error(w, "An error occurred while processing your request.", http.StatusServiceUnavailable)
			return
		}
		http.Redirect(w, r, "/"+r.PathValue("page"), http.StatusFound)
	})
	mux.HandleFunc("POST /submit", func(_ http.ResponseWriter, r *http.Request) {
		var b map[string]any
		_ = json.NewDecoder(r.Body).Decode(&b)
		x.subs <- b
	})
	srv := httptest.NewServer(mux)
	t.Cleanup(srv.Close)
	x.url = srv.URL
	b, err := browser.Launch(t.Context(), browser.Options{Bin: os.Getenv("GETAFJOB_BROWSER_BIN")})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = b.Close(context.Background()) })
	x.b = b
	files := t.TempDir()
	if err := os.WriteFile(filepath.Join(files, "Max_Mustermann_CV.pdf"), []byte("%PDF-1.4\n%%EOF\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if x.docs, err = browser.NewDocuments(files); err != nil {
		t.Fatal(err)
	}
	return x
}

func (x *bench) knowledge() planner.Knowledge {
	return planner.Knowledge{Origins: []string{x.url}, Language: "de", CV: "0192f3a4-5b6c-7d8e-9f01-000000000001",
		Profile: map[string]string{
			"personal.full_name": "Max Mustermann", "personal.first_name": "Max", "personal.last_name": "Mustermann", "personal.salutation": "mr",
			"personal.email": "max.mustermann@example.org", "personal.phone": "+49 30 1234567", "personal.city": "Berlin", "personal.postal_code": "10115",
			"personal.country": "Deutschland", "work.salary_expectation": "85000", "work.notice_period": "3 Monate", "work.earliest_start": "01.04.2027",
			"preferences.talent_pool": "false",
		},
		// What the planner does not know by itself is answered as the user did.
		Answers: []planner.Answer{
			{ID: "0192f3a4-5b6c-7d8e-9f01-0000000000b1", Question: "Bevorzugter Standort", Answer: "Berlin"},
			{ID: "0192f3a4-5b6c-7d8e-9f01-0000000000b2", Question: "Aufenthaltsland", Answer: "Deutschland"},
			{ID: "0192f3a4-5b6c-7d8e-9f01-0000000000b3", Question: "Vorname / First name", Answer: "Max"},
			{ID: "0192f3a4-5b6c-7d8e-9f01-0000000000b4", Question: "Nachname / Last name", Answer: "Mustermann"},
			{ID: "0192f3a4-5b6c-7d8e-9f01-0000000000b5", Question: "Anrede / Title:", Answer: "Herr"},
		},
		Documents: []planner.Document{{ID: "0192f3a4-5b6c-7d8e-9f01-000000000001", File: "Max_Mustermann_CV.pdf", Kind: "cv", Language: "de"}},
	}
}

// apply runs a posting to the end; it returns the page and the outcome of the last step.
func (x *bench) apply(t *testing.T, s *server, k planner.Knowledge, path string) (*engine.Engine, *rod.Page, error) {
	t.Helper()
	p, err := x.b.Page(proto.TargetCreateTarget{URL: x.url + "/" + path})
	if err != nil {
		t.Fatal(err)
	}
	if err := p.WaitLoad(); err != nil {
		t.Fatal(err)
	}
	e := For("", p.MustInfo().URL).NewEngine(&executor.Executor{Docs: x.docs}, &planner.Planner{K: k}, s, 5*time.Second)
	e.Logger = slog.New(slog.NewTextHandler(t.Output(), nil))
	return e, p, x.finish(t, e, p)
}

func (x *bench) finish(t *testing.T, e *engine.Engine, p *rod.Page) error {
	t.Helper()
	ctx, cancel := context.WithTimeout(t.Context(), 2*time.Minute)
	defer cancel()
	tab, err := e.Prepare(ctx, browser.Of(p))
	if err != nil {
		return err
	}
	return e.Run(ctx, tab)
}

func (x *bench) sent(t *testing.T) map[string]any {
	t.Helper()
	select {
	case s := <-x.subs:
		return s
	case <-time.After(time.Second):
		t.Fatal("nothing was sent")
		return nil
	}
}

const cv = "[Max_Mustermann_CV.pdf]"

// The systems common in Germany, Austria and Switzerland, each from its posting or form up to the confirmation.
func TestSystemsUpToTheConfirmation(t *testing.T) {
	x := newBench(t)
	for _, tc := range []struct {
		page string
		want map[string]string // what arrives
	}{
		{"consent_fade.html", map[string]string{"firstName": "Max", "location": "Berlin", "salutation": "Herr", "cv:upload:row": cv}},
		{"softgarden_steps.html", map[string]string{"cv-file": cv, "firstname": "Max", "privacy": "true"}},
		{"join_apply.html", map[string]string{"email": "max.mustermann@example.org", "lastName": "Mustermann", "cv": cv, "consent": "true"}},
		{"rexx_form.html", map[string]string{"bewerbung_form[vorname]": "Max", "bewerbung_form[country]": "Deutschland", "bewerbung_form[gender]": "Herr", "lebenslauf": cv, "agbs_check": "true"}},
		{"dvinci_posting.html", map[string]string{"salutation": "Herr", "countryIsoA2": "Deutschland", "attachmentFile": cv, "privacy": "yes"}},
		{"onlyfy_apply.html", map[string]string{"personal_details[country]": "Deutschland", "cv[cv]": cv, "questions[pool]": "Nein", "finish[privacy]": "true"}},
		{"prescreen_steps.html", map[string]string{"email": "max.mustermann@example.org", "last_name": "Mustermann", "privacy": "true", "cv": cv}},
		{"board_posting.html", map[string]string{"form_data6": "Max", "form_data33": cv}},
		{"unnamed_posting.html", map[string]string{"form_data6": "Max", "form_data33": cv}},
		{"concludis_ways.html", map[string]string{"FirstName": "Max", "cv": cv}},
		{"stumbles/heyrecruit_posting.html", map[string]string{"first_name": "Max", "cv": cv}},
		{"umantis_form.html?free=1", map[string]string{"form_data6": "Max", "t": "Herr", "form_data23": "0", "form_data33": cv}},
		{"concludis_apply.html", map[string]string{"FirstName": "Max", "sex": "Herr", "cv": cv, "dsgvo": "true"}},
		{"coveto_apply.html", map[string]string{"bw_anrede": "Herr", "dokumente": cv, "fotos": "[]", "dse": "ja", "freitextfeld3": "2027-04-01"}},
		{"heyrecruit_posting.html", map[string]string{"first_name": "Max", "cv": cv, "consent_form_accepted": "true"}},
	} {
		t.Run(tc.page, func(t *testing.T) {
			s, start := &server{}, time.Now()
			_, _, err := x.apply(t, s, x.knowledge(), tc.page)
			if err != nil || !s.confirmed || len(s.asked) > 0 {
				t.Fatalf("run: %v, confirmed %v, asked %+v, parked %q", err, s.confirmed, s.asked, s.parked)
			}
			got := x.sent(t)
			for k, v := range tc.want {
				if fmt.Sprint(got[k]) != v {
					t.Errorf("%s = %v, want %s", k, got[k], v)
				}
			}
			if len(s.states) == 0 || slices.ContainsFunc(s.states, func(f engine.FormState) bool { return f != engine.FormRead }) {
				t.Errorf("form reported as %v", s.states)
			}
			for _, f := range s.form {
				if f.Value != "" || f.Kind == "password" {
					t.Errorf("the reported form carries %+v", f)
				}
			}
			t.Logf("%s in %.1f s, %d fields", tc.page, time.Since(start).Seconds(), len(s.form))
		})
	}
}

// A page that lets only people through is a check, whatever its buttons say.
func TestGateGoesToTheUser(t *testing.T) {
	x := newBench(t)
	s := &server{}
	_, _, err := x.apply(t, s, x.knowledge(), "gate.html")
	if !errors.Is(err, engine.ErrAsked) || len(s.asked) != 1 || s.asked[0].Kind != "captcha" || !slices.Equal(s.states, []engine.FormState{engine.FormBlocked}) {
		t.Fatalf("run: %v, asked %+v, states %v", err, s.asked, s.states)
	}
}

// The letters of a picture are for a person: everything else is filled in, then the run asks.
func TestLettersOfAPictureGoToTheUser(t *testing.T) {
	x := newBench(t)
	s := &server{}
	e, p, err := x.apply(t, s, x.knowledge(), "dvinci_form.html?letters=1")
	if !errors.Is(err, engine.ErrAsked) || len(s.asked) != 1 || s.asked[0].Kind != "captcha" || s.states[len(s.states)-1] != engine.FormBlocked {
		t.Fatalf("run: %v, asked %+v, states %v", err, s.asked, s.states)
	}
	p.MustElement("#captcha").MustInput("X7K2P") // the user
	if err := e.Run(t.Context(), e.Page()); err != nil || !s.confirmed {
		t.Fatalf("after the letters: %v, parked %q", err, s.parked)
	}
	if got := x.sent(t); got["captcha"] != "X7K2P" || got["firstName"] != "Max" {
		t.Fatalf("sent %v", got)
	}
}

// A site that wants an account: the run creates one, uses it for the next application, and proves the address by the
// link from the mail where the site asks for that.
func TestAccountsAtTheEmployer(t *testing.T) {
	x := newBench(t)
	s := &server{}
	_, _, err := x.apply(t, s, x.knowledge(), "successfactors_careers.html")
	if !errors.Is(err, engine.ErrSignIn) || s.created != 0 || !slices.Equal(s.states, []engine.FormState{engine.FormAccount}) {
		t.Fatalf("without permission: %v, %d accounts, states %v", err, s.created, s.states)
	}

	s = &server{allowed: true}
	for i, what := range []string{"first application", "second application"} {
		s.confirmed = false
		_, _, err := x.apply(t, s, x.knowledge(), "successfactors_careers.html")
		if err != nil || !s.confirmed || s.created != 1 || !s.works {
			t.Fatalf("%s: %v, confirmed %v, parked %q, asked %+v, %d accounts, works %v", what, err, s.confirmed, s.parked, s.asked, s.created, s.works)
		}
		if got := x.sent(t); got["account"] != "max.mustermann@example.org" || got["phone"] == "" {
			t.Fatalf("%s: sent %v", what, got)
		}
		if i == 0 && s.bounced != 0 {
			t.Fatal("the sign-up counted as a submit")
		}
	}
}

func TestAccountWithALinkFromTheMail(t *testing.T) {
	x := newBench(t)
	s := &server{allowed: true}
	e, p, err := x.apply(t, s, x.knowledge(), "successfactors_careers.html?mail=1")
	if !errors.Is(err, engine.ErrAsked) || len(s.asked) != 1 || s.asked[0].Kind != engine.QuestionLink {
		t.Fatalf("run: %v, asked %+v, parked %q", err, s.asked, s.parked)
	}
	if err := e.OpenConfirmation(t.Context(), browser.Of(p), x.url+"/successfactors_careers.html?mail=1&confirm=8f3a"); err != nil {
		t.Fatal(err)
	}
	if err := x.finish(t, e, p); err != nil || !s.confirmed || !s.works {
		t.Fatalf("after the link: %v, parked %q, asked %+v, works %v", err, s.parked, s.asked, s.works)
	}
}

// Somebody has an account there already, and not with our password: the user has to look.
func TestAccountThatIsTaken(t *testing.T) {
	x := newBench(t)
	s := &server{allowed: true}
	if _, _, err := x.apply(t, s, x.knowledge(), "successfactors_careers.html?taken=1"); !errors.Is(err, engine.ErrSignIn) || s.confirmed {
		t.Fatalf("run: %v, asked %+v, parked %q", err, s.asked, s.parked)
	}
}

// An application form that creates an account along the way.
func TestPasswordInTheApplicationForm(t *testing.T) {
	x := newBench(t)
	s := &server{}
	if _, _, err := x.apply(t, s, x.knowledge(), "umantis_form.html"); !errors.Is(err, engine.ErrParked) || !strings.HasPrefix(s.parked, engine.ParkAccount) {
		t.Fatalf("without permission: %v, parked %q", err, s.parked)
	}
	s = &server{allowed: true}
	if _, _, err := x.apply(t, s, x.knowledge(), "umantis_form.html"); err != nil || !s.confirmed {
		t.Fatalf("run: %v, asked %+v, parked %q", err, s.asked, s.parked)
	}
	if got := x.sent(t); fmt.Sprint(got["form_data23"]) != fmt.Sprint(len(s.account.Password)) {
		t.Fatalf("sent %v", got)
	}
}
