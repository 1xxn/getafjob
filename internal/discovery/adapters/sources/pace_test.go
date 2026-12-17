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

// wait reserves a slot and returns its wait; -1 when the site's queue is too long.
func (p *pacer) wait(site string, now time.Time) time.Duration {
	d, ok := p.slot(site, now)
	if !ok {
		return -1
	}
	return d
}

func TestPacerSlots(t *testing.T) {
	p := &pacer{gap: time.Second, next: map[string]time.Time{}}
	now := time.Date(2026, 12, 3, 12, 0, 0, 0, time.UTC)
	for i, want := range []time.Duration{0, time.Second, 2 * time.Second} {
		if got := p.wait("boards-api.greenhouse.io", now); got != want {
			t.Errorf("request %d waits %v, want %v", i, got, want)
		}
	}
	if got := p.wait("api.ashbyhq.com", now); got != 0 {
		t.Errorf("other host waits %v", got)
	}
	if got := p.wait("boards-api.greenhouse.io", now.Add(5*time.Second)); got != 0 {
		t.Errorf("after a pause waits %v", got)
	}
}

// Workday's sites get a slower gap of their own across every tenant host (#768).
func TestPacerSiteGaps(t *testing.T) {
	p := &pacer{gap: time.Second, next: map[string]time.Time{}}
	now := time.Date(2026, 12, 3, 12, 0, 0, 0, time.UTC)
	for i, u := range []string{"https://adobe.wd5.myworkdayjobs.com/x", "https://cisco.wd5.myworkdayjobs.com/y"} {
		if got, want := p.wait(site(u), now), time.Duration(i)*3*time.Second; got != want {
			t.Errorf("request %d waits %v, want %v", i, got, want)
		}
	}
	if got := p.wait(site("https://wd1.myworkdaysite.com/recruiting/x/y"), now); got != 0 {
		t.Errorf("first request to the shared host waits %v", got)
	}
}

// A site that answers 429 gets a longer gap of its own; 429s within one gap count once, answers shorten it again,
// and a request whose slot is too far off is not queued.
func TestPacerSlowDown(t *testing.T) {
	p := &pacer{gap: time.Second, next: map[string]time.Time{}}
	now := time.Date(2026, 12, 3, 12, 0, 0, 0, time.UTC)
	const s = "eightfold.ai"
	if d := p.slowDown(s, now); d != MinSlowGap {
		t.Fatalf("first 429: %v", d)
	}
	if d := p.slowDown(s, now.Add(time.Second)); d != MinSlowGap {
		t.Fatalf("429 of a request sent before: %v", d)
	}
	if got := p.wait(s, now); got != time.Second+MinSlowGap {
		t.Errorf("held site waits %v", got)
	}
	if got := p.wait(s, now); got != time.Second+2*MinSlowGap {
		t.Errorf("next request waits %v, want the slow gap more", got)
	}
	at := now.Add(MinSlowGap)
	for range 5 {
		p.slowDown(s, at)
		at = at.Add(MaxSlowGap)
	}
	if g := p.slow[s].gap; g != MaxSlowGap {
		t.Fatalf("gap after many 429s: %v", g)
	}
	p.answered(s)
	if g := p.slow[s].gap; g != MaxSlowGap*7/8 {
		t.Errorf("gap after an answer: %v", g)
	}
	for range 20 {
		p.answered(s)
	}
	if _, ok := p.slow[s]; ok {
		t.Errorf("site still slowed: %+v", p.slow[s])
	}
	q := &pacer{gap: MaxSlowGap, next: map[string]time.Time{}}
	for i, want := range []time.Duration{0, MaxSlowGap, 2 * MaxSlowGap, -1} {
		if got := q.wait(s, now); got != want {
			t.Errorf("queued request %d waits %v, want %v", i, got, want)
		}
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
	p.hold("example-ats.com", now, 8*time.Second)
	if got := p.wait("example-ats.com", now); got != 8*time.Second {
		t.Errorf("held site waits %v, want 8s", got)
	}
	p.hold("example-ats.com", now, time.Second) // a shorter hold keeps the later slot
	if got := p.wait("example-ats.com", now); got != 9*time.Second {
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

// A 429 from one tenant slows down the other tenants of the job system too.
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
	if len(waits) != 1 || waits[0] < MinSlowGap-time.Second || waits[0] > MinSlowGap {
		t.Errorf("waits = %v, want one of about %v", waits, MinSlowGap)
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

// A streamed feed is read element by element up to a count; a broken one is a decode error and not asked again,
// an endless one stops at the stream limit (#768).
func TestStreamFeed(t *testing.T) {
	type item struct {
		Title string `xml:"title"`
	}
	var got []string
	if err := eachXML(strings.NewReader(`<rss><item><title>a</title></item><x/><item><title>b</title></item><item><title>c</title></item></rss>`),
		"item", 2, func(it item) bool { got = append(got, it.Title); return false }); err != nil || strings.Join(got, ",") != "a,b" {
		t.Fatalf("items %v, %v", got, err)
	}
	calls := 0
	c := NewClient(&http.Client{Transport: roundTrip(func(*http.Request) (*http.Response, error) {
		calls++
		return &http.Response{StatusCode: http.StatusOK, Header: http.Header{}, Body: io.NopCloser(strings.NewReader("<rss><item><title>")), Request: nil}, nil
	})}).WithoutWaiting()
	_, _, err := c.StreamConditional(context.Background(), "feed", "https://example.org/feed.xml", "application/xml",
		discovery.Validators{}, func(r io.Reader) error {
			return eachXML(r, "item", 10, func(item) bool { return false })
		})
	var se *discovery.SourceError
	if !errors.As(err, &se) || se.Code != "decode" || calls != 1 {
		t.Errorf("broken feed: %v after %d calls", err, calls)
	}
}

type roundTrip func(*http.Request) (*http.Response, error)

func (f roundTrip) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }
