//go:build browser

package reader

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"

	"github.com/1xxn/getafjob/internal/runner/browser"
)

// The reader opens the career page and sends the request from it, with the page's cookies; the page is kept for the
// next request (#807).
func TestReaderFetchesFromThePage(t *testing.T) {
	pages, posts := 0, 0
	site := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.URL.Path == "/External":
			pages++
			http.SetCookie(w, &http.Cookie{Name: "wd-browser-id", Value: "v", Path: "/"})
			_, _ = io.WriteString(w, "<!DOCTYPE html><title>Search for Jobs</title><p>jobs</p>")
		case r.URL.Path == "/wday/cxs/acme/External/jobs" && r.Method == http.MethodPost:
			posts++
			c, err := r.Cookie("wd-browser-id")
			b, _ := io.ReadAll(r.Body)
			if err != nil || c.Value != "v" || !bytes.Contains(b, []byte(`"offset":20`)) || r.Header.Get("Accept-Language") != "en" {
				w.WriteHeader(http.StatusForbidden)
				return
			}
			w.Header().Set("Content-Type", "application/json")
			_, _ = io.WriteString(w, `{"total":1,"jobPostings":[{"title":"Engineer"}]}`)
		case r.URL.Path == "/wday/cxs/acme/External/job/Berlin/Engineer_R-1" && r.Method == http.MethodGet:
			_, _ = io.WriteString(w, `{"jobPostingInfo":{"jobDescription":"Go"}}`)
		default:
			http.NotFound(w, r)
		}
	}))
	defer site.Close()
	host := strings.TrimPrefix(site.URL, "http://")
	s := &Server{Browser: browser.Options{Bin: os.Getenv("GETAFJOB_BROWSER_BIN")}, Secret: strings.Repeat("s", 32),
		Logger: slog.New(slog.DiscardHandler), Allow: func(h string) bool { return h == host }, Scheme: "http"}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	defer s.Sweep(ctx) // closes the browser
	for range 2 {
		body, _ := json.Marshal(Request{Method: "POST", URL: site.URL + "/wday/cxs/acme/External/jobs",
			Body: json.RawMessage(`{"limit":20,"offset":20}`)})
		req := httptest.NewRequest(http.MethodPost, "/fetch", bytes.NewReader(body))
		req.Header.Set("Authorization", "Bearer "+strings.Repeat("s", 32))
		rec := httptest.NewRecorder()
		s.ServeHTTP(rec, req)
		var got Response
		if err := json.Unmarshal(rec.Body.Bytes(), &got); err != nil || got.Status != 200 || got.BotCheck ||
			!strings.Contains(got.Body, "Engineer") {
			t.Fatalf("answer %d %s: %+v, %v", rec.Code, rec.Body, got, err)
		}
	}
	// a detail is a GET without a body, even when the worker sends "null"
	body, _ := json.Marshal(Request{Method: "GET", URL: site.URL + "/wday/cxs/acme/External/job/Berlin/Engineer_R-1",
		Body: json.RawMessage("null")})
	req := httptest.NewRequest(http.MethodPost, "/fetch", bytes.NewReader(body))
	req.Header.Set("Authorization", "Bearer "+strings.Repeat("s", 32))
	rec := httptest.NewRecorder()
	s.ServeHTTP(rec, req)
	if !strings.Contains(rec.Body.String(), "jobDescription") {
		t.Errorf("detail: %d %s", rec.Code, rec.Body)
	}
	if pages != 1 || posts != 2 {
		t.Errorf("%d page loads, %d requests; want 1 and 2", pages, posts)
	}
}
