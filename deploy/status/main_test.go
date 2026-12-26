package main

import (
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestCheck(t *testing.T) {
	for want, answers := range map[string][]int{up: {502, 200}, down: {502, 502, 500}, planned: {503, 503, 503}} {
		n := 0
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			w.Header().Set("Retry-After", "60")
			w.WriteHeader(answers[n])
			n++
		}))
		if got := check(t.Context(), srv.URL, 0); got != want {
			t.Errorf("answers %v: %s, want %s", answers, got, want)
		}
		srv.Close()
		if want == up && check(t.Context(), srv.URL, 0) != down {
			t.Error("nobody answers, and it is not down")
		}
	}
}

func TestHistoryGrowsAndIsCut(t *testing.T) {
	var s Status
	at := time.Date(2026, 8, 1, 0, 0, 0, 0, time.UTC)
	for i := range 100 {
		state := up
		if i == 99 {
			state = down
		}
		s = s.next(state, at.AddDate(0, 0, i))
	}
	if len(s.Days) != kept || s.State != down || s.Bad != 1 || !s.Since.Equal(at.AddDate(0, 0, 99)) {
		t.Fatalf("%d days, %+v", len(s.Days), s)
	}
	if got := s.share(); got != "98.89" {
		t.Errorf("share = %s", got)
	}
	bars := s.bars(s.Checked)
	if len(bars) != kept || bars[kept-1].Class != "bad" || bars[0].Class != "ok" {
		t.Errorf("bars: first %+v, last %+v", bars[0], bars[kept-1])
	}
	if s = s.next(down, s.Checked.Add(time.Minute)); s.Bad != 2 || len(s.Days) != kept {
		t.Errorf("second bad check: %+v", s.Bad)
	}
}

// Texts of issues are shown as text, and only those of the people who run the project.
func TestPage(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.HasSuffix(r.URL.Path, "status.json") {
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer srv.Close()
	dir := t.TempDir()
	issues := filepath.Join(dir, "issues.json")
	if err := os.WriteFile(issues, []byte(`[
		{"title":"Mail is late","body":"<script>x</script> soon fixed","created_at":"2026-12-24T10:00:00Z","closed_at":null,"author_association":"OWNER"},
		{"title":"Not ours","body":"","created_at":"2026-12-24T11:00:00Z","closed_at":null,"author_association":"NONE"},
		{"title":"Long ago","body":"","created_at":"2026-10-01T10:00:00Z","closed_at":"2026-10-02T10:00:00Z","author_association":"OWNER"}]`), 0o600); err != nil {
		t.Fatal(err)
	}
	out := filepath.Join(dir, "page")
	alarm, err := run(t.Context(), srv.URL, srv.URL, issues, "../../internal/web/static/ui.css", out, time.Date(2026, 12, 25, 9, 0, 0, 0, time.UTC))
	if err != nil || alarm {
		t.Fatalf("alarm %v, %v", alarm, err)
	}
	b, err := os.ReadFile(filepath.Join(out, "index.html"))
	if err != nil {
		t.Fatal(err)
	}
	html := string(b)
	for text, want := range map[string]bool{"getafjob is running": true, "Mail is late": true, "&lt;script&gt;": true, "<script>": false,
		"Not ours": false, "Long ago": false, "ZgotmplZ": false, "--accent:": true} {
		if strings.Contains(html, text) != want {
			t.Errorf("%q in the page: %v", text, !want)
		}
	}
}
