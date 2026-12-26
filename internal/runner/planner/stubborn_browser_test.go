//go:build browser

package planner

import (
	"context"
	"encoding/json"
	"errors"
	"maps"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"sync"
	"testing"
	"time"

	"github.com/go-rod/rod"
	"github.com/go-rod/rod/lib/proto"

	"github.com/1xxn/getafjob/internal/runner/browser"
	"github.com/1xxn/getafjob/internal/runner/engine"
	"github.com/1xxn/getafjob/internal/runner/executor"
)

// server answers the questions the planner leaves open, as the gateway does.
type server struct {
	coord
	answers map[string]string
	seen    []engine.Question
}

func (s *server) Resolve(_ context.Context, _ string, qs []engine.Question) ([]engine.Resolution, error) {
	s.seen = append(s.seen, qs...)
	var out []engine.Resolution
	for i, q := range qs {
		if a := s.answers[q.Label]; a != "" {
			out = append(out, engine.Resolution{Index: i, ID: "0192f3a4-5b6c-7d8e-9f01-0000000000aa", Answer: a})
		}
	}
	return out, nil
}

// startRun opens a fixture for an engine with the real planner and records what the page sends.
func startRun(t *testing.T, fixture string, k Knowledge, c engine.Coordinator) (*engine.Engine, *Planner, *rod.Page, func() map[string]any) {
	t.Helper()
	dir := os.Getenv("GETAFJOB_FIXTURES_DIR")
	if dir == "" {
		dir = filepath.Join("..", "..", "..", "testdata", "fixtures", "site")
	}
	var mu sync.Mutex
	var sub map[string]any
	mux := http.NewServeMux()
	mux.Handle("GET /", http.FileServer(http.Dir(dir)))
	mux.HandleFunc("POST /submit", func(_ http.ResponseWriter, r *http.Request) {
		mu.Lock()
		defer mu.Unlock()
		_ = json.NewDecoder(r.Body).Decode(&sub)
	})
	srv := httptest.NewServer(mux)
	t.Cleanup(srv.Close)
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
	if err := p.Navigate(srv.URL + "/" + fixture); err != nil {
		t.Fatal(err)
	}
	_ = p.WaitLoad()
	k.Origins, k.Answers = []string{srv.URL}, nil
	pl := &Planner{K: k}
	e := &engine.Engine{Exec: &executor.Executor{Wait: time.Second}, Planner: pl, Coord: c, Wait: 3 * time.Second, FillBeforeAsk: true}
	return e, pl, p, func() map[string]any { mu.Lock(); defer mu.Unlock(); return sub }
}

// One field never ends the run: optional ones that do not take their value stay empty, a required list without the
// value goes to the server and then to the user with its real choices, and a field that only appears with an answer is
// filled too.
func TestNoFieldEndsTheRun(t *testing.T) {
	k := know
	k.Profile = maps.Clone(know.Profile)
	k.Profile["work.drivers_license"] = "B"
	c := &server{}
	e, pl, p, sent := startRun(t, "stubborn.html", k, c)
	if err := e.Run(t.Context(), browser.Of(p)); !errors.Is(err, engine.ErrAsked) {
		t.Fatalf("run: %v", err)
	}
	if len(c.asked) != 1 || c.asked[0].Label != "Notice period" || !slices.Equal(c.asked[0].Options, []string{"Within two weeks", "Between one and two months", "Later than that"}) {
		t.Fatalf("asked %+v", c.asked)
	}
	if !slices.ContainsFunc(c.seen, func(q engine.Question) bool { return q.Label == "Notice period" && len(q.Options) == 3 }) {
		t.Fatalf("the server never saw the choices: %+v", c.seen)
	}
	got := p.MustEval(`() => ["name", "phone", "country", "visa", "since"].map((id) => document.getElementById(id).value).join("|")`).Str()
	if got != "Max Mustermann||||Berlin" && got != "Max Mustermann|||No|Berlin" {
		t.Fatalf("filled before asking: %q", got)
	}
	pl.K.Answers = append([]Answer{{Question: "Notice period *", Answer: "Later than that"}}, pl.K.Answers...)
	if err := e.Run(t.Context(), browser.Of(p)); err != nil || !c.submitted {
		t.Fatalf("after the answer: %v, asked %+v", err, c.asked)
	}
	want := map[string]any{"name": "Max Mustermann", "phone": "", "country": "", "notice": "Later than that", "visa": "No", "car": "y", "city": "Berlin"}
	if sub := sent(); !maps.Equal(sub, want) {
		t.Fatalf("sent %v, want %v", sub, want)
	}
}

// bouncing takes a refused submit and lets the run go on.
type bouncing struct{ server }

func (b *bouncing) Bounced(context.Context, string) error { return nil }

// The code from an e-mail is answered as text: it goes into the boxes of the form, once; a wrong one is asked again.
func TestSecurityCodeAsText(t *testing.T) {
	c := &bouncing{}
	e, pl, p, sent := startRun(t, "code_boxes.html", know, c)
	for i, code := range []string{"WRNG", "A1B2"} {
		if err := e.Run(t.Context(), browser.Of(p)); !errors.Is(err, engine.ErrAsked) || len(c.asked) != 1 || c.asked[0].Kind != "security_code" {
			t.Fatalf("run %d: %v, asked %+v", i, err, c.asked)
		}
		pl.K.Code = code
	}
	if err := e.Run(t.Context(), browser.Of(p)); err != nil || !c.submitted {
		t.Fatalf("with the code: %v, asked %+v", err, c.asked)
	}
	if got := sent()["tries"]; got != "WRNG,A1B2" {
		t.Fatalf("codes sent: %v", got)
	}
}
