package claude

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/1xxn/getafjob/internal/answers"
)

var _ answers.Model = (*Client)(nil)

const (
	key    = "test-key-not-real"
	secret = "Do you own a secret boat?"
)

type step struct {
	status int
	stop   string
	text   string
	wait   time.Duration
}

// api is a stand-in for the Messages API: it answers with one step after the other and keeps the requests.
type api struct {
	t      *testing.T
	steps  []step
	bodies []map[string]any
	heads  []http.Header
}

func (a *api) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	raw, _ := io.ReadAll(r.Body)
	var body map[string]any
	if err := json.Unmarshal(raw, &body); err != nil || r.Method != http.MethodPost || r.URL.Path != "/v1/messages" {
		a.t.Errorf("%s %s: %v", r.Method, r.URL.Path, err)
	}
	a.bodies, a.heads = append(a.bodies, body), append(a.heads, r.Header.Clone())
	s := a.steps[min(len(a.bodies), len(a.steps))-1]
	select {
	case <-time.After(s.wait):
	case <-r.Context().Done():
		return
	}
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Request-Id", "req_test")
	if s.status >= 400 {
		w.Header().Set("Retry-After-Ms", "1")
		w.WriteHeader(s.status)
		_, _ = fmt.Fprintf(w, `{"type":"error","error":{"type":"invalid_request_error","message":%q}}`, "cannot read: "+secret)
		return
	}
	content := []map[string]any{{"type": "thinking", "thinking": "", "signature": "x"}}
	if s.text != "" {
		content = append(content, map[string]any{"type": "text", "text": s.text})
	}
	_ = json.NewEncoder(w).Encode(map[string]any{"id": "msg_1", "type": "message", "role": "assistant", "model": "claude-opus-5-6", "content": content,
		"stop_reason": s.stop, "stop_sequence": nil, "usage": map[string]any{"input_tokens": 1200, "output_tokens": 340}})
}

func call(t *testing.T, o Options, steps ...step) (*api, []byte, string, error) {
	t.Helper()
	a := &api{t: t, steps: steps}
	srv := httptest.NewServer(a)
	t.Cleanup(srv.Close)
	var logs bytes.Buffer
	o.Key, o.Model, o.HTTP, o.BaseURL = key, "claude-opus-5-6", srv.Client(), srv.URL
	o.Logger = slog.New(slog.NewJSONHandler(&logs, nil))
	c, err := New(o)
	if err != nil {
		t.Fatal(err)
	}
	out, err := c.Complete(context.Background(), "the rules", []byte(`{"questions":[{"question":"`+secret+`"}]}`), map[string]any{"type": "object", "additionalProperties": false})
	if s := logs.String(); strings.Contains(s, "secret boat") || strings.Contains(s, key) || strings.Contains(s, "the rules") {
		t.Errorf("log holds the input: %s", s)
	}
	if err != nil && (strings.Contains(err.Error(), "secret boat") || strings.Contains(err.Error(), key)) {
		t.Errorf("error holds the input: %v", err)
	}
	return a, out, logs.String(), err
}

func TestComplete(t *testing.T) {
	t.Setenv("ANTHROPIC_API_KEY", "from-the-environment") // only the configuration counts
	t.Setenv("ANTHROPIC_BASE_URL", "http://127.0.0.1:1")
	a, out, logs, err := call(t, Options{Effort: "medium", Fallbacks: true}, step{stop: "end_turn", text: `{"answers":[]}`})
	if err != nil || string(out) != `{"answers":[]}` {
		t.Fatalf("out %s, err %v", out, err)
	}
	if len(a.bodies) != 1 {
		t.Fatalf("%d requests", len(a.bodies))
	}
	b, h := a.bodies[0], a.heads[0]
	format, _ := b["output_config"].(map[string]any)["format"].(map[string]any)
	if b["model"] != "claude-opus-5-6" || b["fallbacks"] != "default" || b["output_config"].(map[string]any)["effort"] != "medium" ||
		format["type"] != "json_schema" || format["schema"].(map[string]any)["type"] != "object" || b["thinking"].(map[string]any)["type"] != "adaptive" {
		t.Errorf("request = %v", b)
	}
	for _, gone := range []string{"temperature", "top_p", "top_k", "tools"} {
		if _, ok := b[gone]; ok {
			t.Errorf("request has %s", gone)
		}
	}
	if h.Get("Authorization") != "Bearer "+key || !strings.Contains(strings.Join(h.Values("Anthropic-Beta"), ","), "server-side-fallback-2026-07-01") {
		t.Errorf("headers = %v", h)
	}
	if !strings.Contains(logs, `"input_tokens":1200`) || !strings.Contains(logs, `"output_tokens":340`) {
		t.Errorf("usage missing: %s", logs)
	}
	a, _, _, _ = call(t, Options{Effort: "low"}, step{stop: "end_turn", text: "{}"})
	if _, ok := a.bodies[0]["fallbacks"]; ok || a.heads[0].Get("Anthropic-Beta") != "" {
		t.Errorf("fallbacks are off, but sent: %v", a.heads[0])
	}
}

func TestCompleteFailures(t *testing.T) {
	ok := step{stop: "end_turn", text: `{}`}
	for _, c := range []struct {
		name  string
		steps []step
		calls int
		good  bool
	}{
		{"overloaded, then fine", []step{{status: 529}, ok}, 2, true},
		{"always overloaded", []step{{status: 529}}, 2, false},
		{"bad request is not repeated", []step{{status: 400}}, 1, false},
		{"wrong key is not repeated", []step{{status: 401}}, 1, false},
		{"refused", []step{{stop: "refusal"}}, 1, false},
		{"cut off", []step{{stop: "max_tokens", text: `{"answers":[`}}, 1, false},
		{"schema missed once", []step{{stop: schemaFailed, text: `{"answers":`}, ok}, 2, true},
		{"schema missed twice", []step{{stop: schemaFailed}}, 2, false},
		{"no text", []step{{stop: "end_turn"}}, 1, false},
	} {
		a, out, _, err := call(t, Options{Effort: "medium", Fallbacks: true}, c.steps...)
		if len(a.bodies) != c.calls || (err == nil) != c.good || (out != nil) != c.good {
			t.Errorf("%s: %d calls, out %s, err %v", c.name, len(a.bodies), out, err)
		}
	}
}

func TestCompleteStopsWithTheCaller(t *testing.T) {
	a := &api{t: t, steps: []step{{stop: "end_turn", text: "{}", wait: 5 * time.Second}}}
	srv := httptest.NewServer(a)
	defer srv.Close()
	c, err := New(Options{Key: key, Model: "claude-opus-5-6", HTTP: srv.Client(), BaseURL: srv.URL})
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 50*time.Millisecond)
	defer cancel()
	start := time.Now()
	if _, err := c.Complete(ctx, "r", []byte("{}"), map[string]any{"type": "object"}); err == nil || time.Since(start) > 2*time.Second {
		t.Errorf("err %v after %s", err, time.Since(start))
	}
}

func TestNewNeedsAKey(t *testing.T) {
	t.Setenv("ANTHROPIC_API_KEY", "from-the-environment")
	if _, err := New(Options{Model: "claude-opus-5-6", HTTP: http.DefaultClient}); err == nil {
		t.Error("client without a configured key")
	}
}
