package sources

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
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

// Each Workday data center is a lane with a slower gap of its own across every tenant host on it, the shared host of
// the data center included; other data centers do not wait for it (#768, #802).
func TestPacerWorkdayLanes(t *testing.T) {
	p := &pacer{gap: time.Second, next: map[string]time.Time{}}
	now := time.Date(2026, 12, 3, 12, 0, 0, 0, time.UTC)
	for i, u := range []string{"https://adobe.wd5.myworkdayjobs.com/x", "https://cisco.wd5.myworkdayjobs.com/y",
		"https://wd5.myworkdaysite.com/recruiting/x/y"} {
		if got, want := p.wait(site(u), now), time.Duration(i)*WorkdayGap; got != want {
			t.Errorf("request %d waits %v, want %v", i, got, want)
		}
	}
	if got := p.wait(site("https://bayer.wd103.myworkdayjobs.com/x"), now); got != 0 {
		t.Errorf("first request to another data center waits %v", got)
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
	p.answered(s, "")
	if g := p.slow[s].gap; g != MaxSlowGap*7/8 {
		t.Errorf("gap after an answer: %v", g)
	}
	for range 20 {
		p.answered(s, "")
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
		"https://adobe.wd5.myworkdayjobs.com/wday/cxs/adobe/External/jobs": "wd5.workday",
		"https://wd1.myworkdaysite.com/wday/cxs/snap/External/jobs":        "wd1.workday",
		"https://myworkdayjobs.com/x":                                      "myworkdayjobs.com",
		"https://www.myworkdayjobs.com/x":                                  "myworkdayjobs.com",
		"https://acme.wdx.myworkdayjobs.com/x":                             "myworkdayjobs.com",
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
	if _, err := c.GetBytes(ctx, "workday:b", "https://b.wd5.myworkdayjobs.com/jobs", nil, "application/json"); err != nil {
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

// A challenge page is a bot check: reported as such and never retried. The host and its lane rest: their next
// requests are not sent (site_paused), while another Workday data center is still asked (ADR 0015, #802).
func TestBotCheckRestsHostAndLane(t *testing.T) {
	rt := &challenge{}
	c := NewClient(&http.Client{Transport: rt}).WithHostGap(time.Second)
	c.sleep = func(context.Context, time.Duration) error { return nil }
	ctx := context.Background()
	for i, tc := range []struct{ url, code string }{
		{"https://a.wd5.myworkdayjobs.com/jobs", BotCheck},
		{"https://a.wd5.myworkdayjobs.com/jobs?offset=20", discovery.SitePaused},
		{"https://b.wd5.myworkdayjobs.com/jobs", discovery.SitePaused},
		{"https://c.wd1.myworkdayjobs.com/jobs", BotCheck},
	} {
		_, err := c.GetBytes(ctx, "workday", tc.url, nil, "application/json")
		var se *discovery.SourceError
		if !errors.As(err, &se) || se.Code != tc.code {
			t.Errorf("request %d: %v, want %s", i+1, err, tc.code)
		}
	}
	if rt.calls != 2 {
		t.Errorf("%d requests sent, want 2 (one per data center)", rt.calls)
	}
	lanes := c.Lanes(time.Now())
	if len(lanes) != 2 || lanes[0].Lane != "wd1" || lanes[0].Checks != 1 || lanes[1].Lane != "wd5" ||
		lanes[1].RestUntil.IsZero() {
		t.Errorf("lanes %+v", lanes)
	}
}

// A lane rests LanePause after a bot check, twice as long when it checks again soon after a rest, up to MaxLanePause,
// and LanePause again after a quiet while; a check of a request sent before the rest changes nothing.
func TestLaneRest(t *testing.T) {
	p := &pacer{}
	now := time.Date(2026, 12, 18, 12, 0, 0, 0, time.UTC)
	const lane = "wd5.workday"
	rested := func() time.Duration { return p.off[lane].length }
	p.rest(lane, now, LanePause, MaxLanePause, LaneRepeat)
	if !p.resting(lane, now.Add(LanePause-time.Second)) || p.resting(lane, now.Add(LanePause)) {
		t.Fatalf("rest %+v", p.off[lane])
	}
	p.rest(lane, now.Add(time.Minute), LanePause, MaxLanePause, LaneRepeat)
	if rested() != LanePause {
		t.Errorf("check during the rest: %v", rested())
	}
	at, want := now.Add(LanePause+time.Second), LanePause
	for range 6 {
		want = min(2*want, MaxLanePause)
		p.rest(lane, at, LanePause, MaxLanePause, LaneRepeat)
		if rested() != want {
			t.Errorf("repeated check: rest %v, want %v", rested(), want)
		}
		at = p.off[lane].until.Add(time.Minute)
	}
	if rested() != MaxLanePause {
		t.Errorf("rest after many checks: %v", rested())
	}
	p.rest(lane, p.off[lane].until.Add(LaneRepeat), LanePause, MaxLanePause, LaneRepeat)
	if rested() != LanePause {
		t.Errorf("check after a quiet while: rest %v", rested())
	}
}

// A request to a lane that rests for less than MaxSiteWait waits out the rest in line and then goes out; a longer
// rest sends nothing.
func TestShortLaneRestWaited(t *testing.T) {
	calls := 0
	c := NewClient(&http.Client{Transport: roundTrip(func(r *http.Request) (*http.Response, error) {
		calls++
		return &http.Response{StatusCode: http.StatusOK, Header: http.Header{}, Body: io.NopCloser(strings.NewReader("x")), Request: r}, nil
	})}).WithHostGap(time.Second)
	var waited time.Duration
	c.sleep = func(_ context.Context, d time.Duration) error { waited += d; return nil }
	const lane = "wd3.workday"
	c.pace.rest(lane, time.Now().Add(-LanePause+time.Second), LanePause, MaxLanePause, LaneRepeat) // a second left
	time.Sleep(1100 * time.Millisecond)                                                            // over by now
	if _, err := c.GetBytes(context.Background(), "workday", "https://a.wd3.myworkdayjobs.com/x", nil, "*/*"); err != nil || calls != 1 {
		t.Fatalf("after a short rest: %v, %d calls", err, calls)
	}
	c.pace.rest(lane, time.Now().Add(-time.Hour), LanePause, MaxLanePause, LaneRepeat) // a fresh rest of LanePause
	c.pace.rest(lane, time.Now(), LanePause, MaxLanePause, LaneRepeat)
	waited, calls = 0, 0
	_, err := c.GetBytes(context.Background(), "workday", "https://b.wd3.myworkdayjobs.com/x", nil, "*/*")
	var se *discovery.SourceError
	// the stubbed sleep does not pass the rest: the request finds the lane still resting after its wait
	if !errors.As(err, &se) || se.Code != discovery.SitePaused || calls != 0 || waited < LanePause-time.Second {
		t.Errorf("in a short rest: %v, %d calls, waited %v", err, calls, waited)
	}
	long := &pacer{}
	long.rest(lane, time.Now(), MaxSiteWait+time.Minute, MaxLanePause, LaneRepeat)
	c.pace.off[lane] = long.off[lane]
	if _, err := c.GetBytes(context.Background(), "workday", "https://c.wd3.myworkdayjobs.com/x", nil, "*/*"); calls != 0 ||
		!errors.As(err, &se) || se.Code != discovery.SitePaused {
		t.Errorf("in a long rest: %v, %d calls", err, calls)
	}
}

// An answer ends a host's bot check record: its next check starts again at HostPause.
func TestHostRestEndsWithAnswer(t *testing.T) {
	p := &pacer{}
	now := time.Date(2026, 12, 18, 12, 0, 0, 0, time.UTC)
	const host = "a.wd5.myworkdayjobs.com"
	p.rest(host, now, HostPause, MaxHostPause, MaxHostPause)
	p.rest(host, now.Add(HostPause+time.Minute), HostPause, MaxHostPause, MaxHostPause)
	if got := p.off[host].length; got != 2*HostPause {
		t.Fatalf("second check: %v", got)
	}
	p.answered("wd5.workday", host)
	p.rest(host, now.Add(4*HostPause), HostPause, MaxHostPause, MaxHostPause)
	if got := p.off[host].length; got != HostPause {
		t.Errorf("check after an answer: %v", got)
	}
}

// A background request takes only a slot nobody holds: it never queues ahead of the others, which then wait at most
// one gap for it (#802).
func TestBackgroundTakesFreeSlots(t *testing.T) {
	p := &pacer{gap: time.Second, next: map[string]time.Time{}}
	now := time.Date(2026, 12, 18, 12, 0, 0, 0, time.UTC)
	const lane = "wd3.workday"
	if d, ok := p.free(lane, now); !ok || d != 0 {
		t.Fatalf("free lane: %v %v", d, ok)
	}
	if d, ok := p.free(lane, now); ok || d != WorkdayGap {
		t.Errorf("held slot: %v %v, want to wait %v", d, ok, WorkdayGap)
	}
	if got := p.wait(lane, now); got != WorkdayGap {
		t.Errorf("request after a background one waits %v", got)
	}
	if d, ok := p.free(lane, now.Add(WorkdayGap)); ok || d != WorkdayGap {
		t.Errorf("background behind a queued request: %v %v", d, ok)
	}
}

// A background request that finds no free slot within MaxBackgroundWait is not sent: site_busy, no failure.
func TestBackgroundGivesUp(t *testing.T) {
	c := NewClient(&http.Client{Transport: roundTrip(func(r *http.Request) (*http.Response, error) {
		return &http.Response{StatusCode: http.StatusOK, Header: http.Header{}, Body: io.NopCloser(strings.NewReader("x")), Request: r}, nil
	})}).WithHostGap(time.Second)
	c.pace.hold("wd3.workday", time.Now(), MaxBackgroundWait+time.Minute)
	slept := 0
	c.sleep = func(context.Context, time.Duration) error { slept++; return nil }
	_, err := c.GetBytes(Background(context.Background()), "workday", "https://a.wd3.myworkdayjobs.com/x", nil, "*/*")
	var se *discovery.SourceError
	if !errors.As(err, &se) || se.Code != discovery.SiteBusy || slept != 0 {
		t.Errorf("%v after %d sleeps, want %s at once", err, slept, discovery.SiteBusy)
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

// With the cookie switch on, cookies a Workday site sets go back to it, and no other site's are kept (#802).
func TestWorkdayCookies(t *testing.T) {
	var sent []string
	c := NewClient(&http.Client{Transport: roundTrip(func(r *http.Request) (*http.Response, error) {
		sent = append(sent, r.URL.Host+"="+r.Header.Get("Cookie"))
		h := http.Header{"Set-Cookie": {"__cf_bm=abc; Path=/"}}
		return &http.Response{StatusCode: http.StatusOK, Header: h, Body: io.NopCloser(strings.NewReader("x")), Request: r}, nil
	})}).WithoutWaiting().WithWorkdayCookies()
	ctx := context.Background()
	for _, u := range []string{"https://a.wd5.myworkdayjobs.com/x", "https://a.wd5.myworkdayjobs.com/y",
		"https://acme.jobs.personio.de/xml", "https://acme.jobs.personio.de/xml"} {
		if _, err := c.GetBytes(ctx, "s", u, nil, "*/*"); err != nil {
			t.Fatal(err)
		}
	}
	want := []string{"a.wd5.myworkdayjobs.com=", "a.wd5.myworkdayjobs.com=__cf_bm=abc", "acme.jobs.personio.de=",
		"acme.jobs.personio.de="}
	if strings.Join(sent, " ") != strings.Join(want, " ") {
		t.Errorf("sent %v, want %v", sent, want)
	}
}

// Workday's "Posted …" labels give days; a search lists newest first when no label is younger than the one before.
func TestNewestFirst(t *testing.T) {
	for label, want := range map[string]int{"Posted Today": 0, "Posted Yesterday": 1, "Posted 3 Days Ago": 3,
		"Posted 30+ Days Ago": 30} {
		if d, ok := postedDays(label); !ok || d != want {
			t.Errorf("%q: %d %v", label, d, ok)
		}
	}
	if _, ok := postedDays("Gestern"); ok {
		t.Error("unknown label read")
	}
	var o newestFirst
	for _, l := range []string{"Posted Today", "Posted Today", "Posted 2 Days Ago", "Posted 30+ Days Ago"} {
		o.add(l)
	}
	if o.seen != 4 || o.against != 0 {
		t.Errorf("ordered %+v", o)
	}
	o.add("Posted Yesterday")
	if o.against != 1 {
		t.Errorf("younger after older %+v", o)
	}
}

// With a reader, a Workday request that met a bot check goes through it, and so do the next ones to the resting data
// center; a request to another site or another data center goes out as before (ADR 0041).
func TestReaderAfterBotCheck(t *testing.T) {
	direct := 0
	c := NewClient(&http.Client{Transport: roundTrip(func(r *http.Request) (*http.Response, error) {
		direct++
		h := http.Header{}
		if strings.Contains(r.URL.Host, ".wd1.") {
			h.Set("Cf-Mitigated", "challenge")
			return &http.Response{StatusCode: http.StatusForbidden, Header: h, Body: io.NopCloser(strings.NewReader("")), Request: r}, nil
		}
		return &http.Response{StatusCode: http.StatusOK, Header: h, Body: io.NopCloser(strings.NewReader(`{"total":3}`)), Request: r}, nil
	})}).WithHostGap(time.Second)
	c.sleep = func(context.Context, time.Duration) error { return nil }
	var asked []string
	up := true
	rd := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var req struct{ Method, URL string }
		_ = json.NewDecoder(r.Body).Decode(&req)
		if !up || r.Header.Get("Authorization") != "Bearer "+strings.Repeat("s", 32) {
			w.WriteHeader(http.StatusBadGateway)
			return
		}
		asked = append(asked, req.Method+" "+req.URL)
		_, _ = io.WriteString(w, `{"status":200,"body":"{\"total\":7}"}`)
	}))
	defer rd.Close()
	u, _ := url.Parse(rd.URL)
	c = c.WithReader(u, strings.Repeat("s", 32))
	ctx := context.Background()
	var out struct{ Total int }
	if err := c.PostJSON(ctx, "workday:a", "https://a.wd1.myworkdayjobs.com/wday/cxs/a/X/jobs", nil, map[string]int{"limit": 20}, &out); err != nil || out.Total != 7 {
		t.Fatalf("after a bot check: %+v, %v", out, err)
	}
	if err := c.GetJSON(ctx, "workday:b", "https://b.wd1.myworkdayjobs.com/wday/cxs/b/X/job/R-1", nil, nil, &out); err != nil || out.Total != 7 {
		t.Fatalf("resting data center: %+v, %v", out, err)
	}
	if direct != 1 || len(asked) != 2 || asked[0] != "POST https://a.wd1.myworkdayjobs.com/wday/cxs/a/X/jobs" {
		t.Errorf("%d direct requests, reader asked %v", direct, asked)
	}
	if err := c.PostJSON(ctx, "workday:c", "https://c.wd3.myworkdayjobs.com/wday/cxs/c/X/jobs", nil, nil, &out); err != nil || out.Total != 3 || direct != 2 {
		t.Errorf("other data center: %+v, %v, %d direct", out, err, direct)
	}
	up = false
	err := c.PostJSON(ctx, "workday:d", "https://d.wd1.myworkdayjobs.com/wday/cxs/d/X/jobs", nil, nil, &out)
	var se *discovery.SourceError
	if !errors.As(err, &se) || se.Code != discovery.SitePaused {
		t.Errorf("reader down: %v, want %s", err, discovery.SitePaused)
	}
	if l := c.Lanes(time.Now()); len(l) == 0 || l[0].Lane != "wd1" || l[0].Browser != 2 {
		t.Errorf("lanes %+v", l)
	}
}
