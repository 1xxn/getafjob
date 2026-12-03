package sources

import (
	"context"
	"errors"
	"io"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/1xxn/getafjob/internal/discovery"
)

func TestPacerSlots(t *testing.T) {
	p := &pacer{gap: time.Second, next: map[string]time.Time{}}
	now := time.Date(2026, 12, 3, 12, 0, 0, 0, time.UTC)
	for i, want := range []time.Duration{0, time.Second, 2 * time.Second} {
		if got := p.slot("boards-api.greenhouse.io", now); got != want {
			t.Errorf("request %d waits %v, want %v", i, got, want)
		}
	}
	if got := p.slot("api.ashbyhq.com", now); got != 0 {
		t.Errorf("other host waits %v", got)
	}
	if got := p.slot("boards-api.greenhouse.io", now.Add(5*time.Second)); got != 0 {
		t.Errorf("after a pause waits %v", got)
	}
}

func TestSite(t *testing.T) {
	for u, want := range map[string]string{
		"https://adobe.wd5.myworkdayjobs.com/wday/cxs/adobe/External/jobs": "myworkdayjobs.com",
		"https://acme.jobs.personio.de/xml":                                "personio.de",
		"https://boards-api.greenhouse.io/v1/boards/acme/jobs":             "greenhouse.io",
		"http://127.0.0.1:8080/jobs":                                       "127.0.0.1:8080",
		"http://localhost:9/jobs":                                          "localhost:9",
	} {
		if got := site(u); got != want {
			t.Errorf("site(%s) = %s, want %s", u, got, want)
		}
	}
}

func TestPacerHold(t *testing.T) {
	p := &pacer{gap: time.Second, next: map[string]time.Time{}}
	now := time.Date(2026, 12, 3, 12, 0, 0, 0, time.UTC)
	p.hold("myworkdayjobs.com", now, 8*time.Second)
	if got := p.slot("myworkdayjobs.com", now); got != 8*time.Second {
		t.Errorf("held site waits %v, want 8s", got)
	}
	p.hold("myworkdayjobs.com", now, time.Second) // a shorter hold keeps the later slot
	if got := p.slot("myworkdayjobs.com", now); got != 9*time.Second {
		t.Errorf("next request waits %v, want 9s", got)
	}
}

type statusSeq []int

func (s *statusSeq) RoundTrip(r *http.Request) (*http.Response, error) {
	code := (*s)[0]
	*s = (*s)[1:]
	h := http.Header{}
	if code == http.StatusTooManyRequests {
		h.Set("Retry-After", "5")
	}
	return &http.Response{StatusCode: code, Header: h, Body: io.NopCloser(strings.NewReader("{}")), Request: r}, nil
}

// A 429 from one tenant holds back the other tenants of the job system.
func TestRateLimitHoldsSite(t *testing.T) {
	seq := statusSeq{http.StatusTooManyRequests, http.StatusOK}
	c := NewClient(&http.Client{Transport: &seq}).WithHostGap(time.Second)
	c.attempts = 1
	var waits []time.Duration
	c.sleep = func(_ context.Context, d time.Duration) error {
		waits = append(waits, d)
		return nil
	}
	ctx := context.Background()
	if _, err := c.GetBytes(ctx, "workday:a", "https://a.wd5.myworkdayjobs.com/jobs", nil, "application/json"); Status(err) != http.StatusTooManyRequests {
		t.Fatalf("first request: %v", err)
	}
	if _, err := c.GetBytes(ctx, "workday:b", "https://b.wd1.myworkdayjobs.com/jobs", nil, "application/json"); err != nil {
		t.Fatalf("second request: %v", err)
	}
	if len(waits) != 1 || waits[0] < 4*time.Second || waits[0] > 5*time.Second {
		t.Errorf("waits = %v, want one of about 5s", waits)
	}
}

type challenge struct{ calls int }

func (c *challenge) RoundTrip(r *http.Request) (*http.Response, error) {
	c.calls++
	h := http.Header{"Cf-Mitigated": {"challenge"}, "Content-Type": {"text/html"}}
	return &http.Response{StatusCode: http.StatusTooManyRequests, Header: h, Body: io.NopCloser(strings.NewReader("<!DOCTYPE html>")), Request: r}, nil
}

// A challenge page is a bot check: reported as such, never retried, and the host is not asked again for
// BotCheckPause; other tenants of the system still are (ADR 0015, 0038).
func TestBotCheckStopsHost(t *testing.T) {
	rt := &challenge{}
	c := NewClient(&http.Client{Transport: rt}).WithHostGap(time.Second)
	c.sleep = func(context.Context, time.Duration) error { return nil }
	ctx := context.Background()
	for i, u := range []string{"https://a.wd5.myworkdayjobs.com/jobs", "https://a.wd5.myworkdayjobs.com/jobs?offset=20",
		"https://b.wd1.myworkdayjobs.com/jobs"} {
		_, err := c.GetBytes(ctx, "workday", u, nil, "application/json")
		var se *discovery.SourceError
		if !errors.As(err, &se) || se.Code != BotCheck {
			t.Errorf("request %d: %v, want %s", i+1, err, BotCheck)
		}
	}
	if rt.calls != 2 {
		t.Errorf("%d requests sent, want 2 (one per host)", rt.calls)
	}
}
