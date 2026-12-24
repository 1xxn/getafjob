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

// One field never ends the run: optional ones that do not take their value stay empty, a required list without the
// value goes to the server and then to the user with its real choices, and a field that only appears with an answer is
// filled too.
func TestNoFieldEndsTheRun(t *testing.T) {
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
	defer srv.Close()
	b, err := browser.Launch(context.Background(), browser.Options{Bin: os.Getenv("GETAFJOB_BROWSER_BIN")})
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = b.Close(context.Background()) }()
	k := know
	k.Origins, k.Answers = []string{srv.URL}, nil
	k.Profile = maps.Clone(know.Profile)
	k.Profile["work.drivers_license"] = "B"
	p, err := b.Page(proto.TargetCreateTarget{})
	if err != nil {
		t.Fatal(err)
	}
	p = p.Timeout(90 * time.Second)
	if err := p.Navigate(srv.URL + "/stubborn.html"); err != nil {
		t.Fatal(err)
	}
	_ = p.WaitLoad()
	c := &server{}
	pl := &Planner{K: k}
	e := &engine.Engine{Exec: &executor.Executor{Wait: time.Second}, Planner: pl, Coord: c, Wait: 3 * time.Second, FillBeforeAsk: true}
	if err := e.Run(t.Context(), p); !errors.Is(err, engine.ErrAsked) {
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
	if err := e.Run(t.Context(), p); err != nil || !c.submitted {
		t.Fatalf("after the answer: %v, asked %+v", err, c.asked)
	}
	mu.Lock()
	defer mu.Unlock()
	want := map[string]any{"name": "Max Mustermann", "phone": "", "country": "", "notice": "Later than that", "visa": "No", "car": "y", "city": "Berlin"}
	if !maps.Equal(sub, want) {
		t.Fatalf("sent %v, want %v", sub, want)
	}
}
