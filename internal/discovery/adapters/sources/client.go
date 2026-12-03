// Package sources implements discovery.Source for public job APIs: applicant tracking systems (one board per
// company), job boards and the career sites of large companies.
//
// Every request goes through Client: an honest User-Agent, the egress proxy, bounded bodies and retries, and short
// error codes instead of response bodies.
package sources

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/1xxn/getafjob/internal/discovery"
	"github.com/1xxn/getafjob/internal/platform/buildinfo"
	"github.com/1xxn/getafjob/internal/platform/netguard"
)

// MaxBody bounds one response.
const MaxBody = 32 << 20

// Client fetches source data.
type Client struct {
	http      *http.Client
	userAgent string
	attempts  int
	backoff   func(attempt int) time.Duration
	sleep     func(ctx context.Context, d time.Duration) error
	pace      *pacer // nil: no pause between requests to one host
}

// HostGap is the least time between two requests to one host (ADR 0038): many boards share the host of their system.
const HostGap = time.Second

// pacer spaces requests per host: each request takes the next free slot of its host.
type pacer struct {
	mu   sync.Mutex
	gap  time.Duration
	next map[string]time.Time
}

// maxPacedHosts bounds the slots kept; past slots are dropped when it is reached.
const maxPacedHosts = 10000

// slot reserves the next request to host and returns how long to wait for it.
func (p *pacer) slot(host string, now time.Time) time.Duration {
	p.mu.Lock()
	defer p.mu.Unlock()
	if len(p.next) >= maxPacedHosts {
		for h, t := range p.next {
			if !t.After(now) {
				delete(p.next, h)
			}
		}
	}
	t := p.next[host]
	if t.Before(now) {
		t = now
	}
	p.next[host] = t.Add(p.gap)
	return t.Sub(now)
}

// waitHost waits for the next free slot of the host of u.
func (c *Client) waitHost(ctx context.Context, u string) error {
	if c.pace == nil {
		return nil
	}
	host := u // an address that does not parse fails in the request; it still takes a slot
	if p, err := url.Parse(u); err == nil {
		host = strings.ToLower(p.Host)
	}
	if d := c.pace.slot(host, time.Now()); d > 0 {
		return c.sleep(ctx, d)
	}
	return nil
}

// WithHostGap spaces the requests to one host by gap, across every copy of the client (Once).
func (c *Client) WithHostGap(gap time.Duration) *Client {
	c.pace = &pacer{gap: gap, next: map[string]time.Time{}}
	return c
}

// NewClient returns a client on hc (netguard.NewClient with the egress proxy in production).
func NewClient(hc *http.Client) *Client {
	return &Client{
		http:      hc,
		userAgent: "getafjob/" + buildinfo.Get().Version + " (+https://github.com/1xxn/getafjob)",
		attempts:  3,
		backoff:   func(a int) time.Duration { return min(time.Second<<a, 8*time.Second) },
		sleep:     sleep,
	}
}

// WithoutWaiting disables backoff pauses (tests).
func (c *Client) WithoutWaiting() *Client {
	c.sleep = func(ctx context.Context, _ time.Duration) error { return ctx.Err() }
	return c
}

// Once returns a client that does not retry (guessed addresses: a failure just means "not there").
func (c *Client) Once() *Client {
	cp := *c
	cp.attempts = 1
	return &cp
}

func sleep(ctx context.Context, d time.Duration) error {
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-t.C:
		return nil
	}
}

// request describes one call.
type request struct {
	method  string
	url     string
	query   url.Values
	header  http.Header
	body    any // JSON
	accept  string
	maxBody int64
	since   *discovery.Validators // conditional request; 304 is then an answer
	span    *[2]int64             // byte range, both ends included; only 206 is then an answer
}

// GetJSON fetches u with query and decodes the JSON answer into out.
func (c *Client) GetJSON(ctx context.Context, src, u string, query url.Values, header http.Header, out any) error {
	b, err := c.do(ctx, src, request{method: http.MethodGet, url: u, query: query, header: header, accept: "application/json"})
	if err != nil {
		return err
	}
	return decode(src, b, out)
}

// PostJSON sends body as JSON and decodes the answer into out.
func (c *Client) PostJSON(ctx context.Context, src, u string, body, out any) error {
	b, err := c.do(ctx, src, request{method: http.MethodPost, url: u, body: body, accept: "application/json"})
	if err != nil {
		return err
	}
	return decode(src, b, out)
}

// GetRange fetches the bytes from through to of u (both included) and the full size of u from Content-Range.
// A server that ignores the range is an error: the whole file may be large.
func (c *Client) GetRange(ctx context.Context, src, u string, from, to int64) (b []byte, size int64, err error) {
	a, err := c.fetch(ctx, src, request{method: http.MethodGet, url: u, accept: "*/*", span: &[2]int64{from, to}})
	if err != nil {
		return nil, 0, err
	}
	cr := a.header.Get("Content-Range") // "bytes 0-99/1234"
	_, total, ok := strings.Cut(cr, "/")
	if size, err = strconv.ParseInt(total, 10, 64); !ok || err != nil {
		return nil, 0, &discovery.SourceError{Source: src, Code: "bad_range"}
	}
	return a.body, size, nil
}

// GetBytes fetches u (XML feeds, HTML pages).
func (c *Client) GetBytes(ctx context.Context, src, u string, query url.Values, accept string) ([]byte, error) {
	return c.do(ctx, src, request{method: http.MethodGet, url: u, query: query, accept: accept})
}

func decode(src string, b []byte, out any) error {
	if err := json.Unmarshal(b, out); err != nil {
		return &discovery.SourceError{Source: src, Code: "decode"}
	}
	return nil
}

// statusError keeps the status for the retry decision.
type statusError struct {
	code       int
	retryAfter time.Duration
}

func (e *statusError) Error() string { return "http " + strconv.Itoa(e.code) }

// maxValidator bounds a stored ETag or Last-Modified; longer ones are not kept.
const maxValidator = 256

// GetConditional fetches u unless it is unchanged since the validators v (304: no body, notModified). It returns
// the validators of the answer; on 304 those of v where the server repeats none.
func (c *Client) GetConditional(ctx context.Context, src, u string, query url.Values, accept string, v discovery.Validators) (
	b []byte, next discovery.Validators, notModified bool, err error,
) {
	a, err := c.fetch(ctx, src, request{method: http.MethodGet, url: u, query: query, accept: accept, since: &v})
	if err != nil {
		return nil, discovery.Validators{}, false, err
	}
	next = discovery.Validators{ETag: validator(a.header.Get("ETag")), LastModified: validator(a.header.Get("Last-Modified"))}
	if a.notModified {
		next.ETag, next.LastModified = or(next.ETag, v.ETag), or(next.LastModified, v.LastModified)
	}
	return a.body, next, a.notModified, nil
}

// GetJSONConditional is GetConditional with a JSON answer decoded into out (left alone on 304).
func (c *Client) GetJSONConditional(ctx context.Context, src, u string, query url.Values, v discovery.Validators, out any) (
	next discovery.Validators, notModified bool, err error,
) {
	b, next, notModified, err := c.GetConditional(ctx, src, u, query, "application/json", v)
	if err != nil || notModified {
		return next, notModified, err
	}
	return next, false, decode(src, b, out)
}

func validator(s string) string {
	if s = strings.TrimSpace(s); len(s) > maxValidator {
		return ""
	}
	return s
}

// answer is a successful response: a body, or nothing on 304.
type answer struct {
	body        []byte
	header      http.Header
	notModified bool
}

func (c *Client) do(ctx context.Context, src string, r request) ([]byte, error) {
	a, err := c.fetch(ctx, src, r)
	return a.body, err
}

func (c *Client) fetch(ctx context.Context, src string, r request) (answer, error) {
	if r.maxBody == 0 {
		r.maxBody = MaxBody
	}
	if len(r.query) > 0 {
		r.url += "?" + r.query.Encode()
	}
	var last error
	for attempt := range c.attempts {
		if attempt > 0 {
			wait := c.backoff(attempt - 1)
			var se *statusError
			if errors.As(last, &se) && se.retryAfter > 0 {
				wait = se.retryAfter
			}
			if err := c.sleep(ctx, wait); err != nil {
				return answer{}, err
			}
		}
		if err := c.waitHost(ctx, r.url); err != nil {
			return answer{}, &discovery.SourceError{Source: src, Code: code(ctx, err)}
		}
		a, err := c.once(ctx, r)
		if err == nil {
			return a, nil
		}
		last = err
		if !retryable(err) || ctx.Err() != nil {
			break
		}
	}
	return answer{}, &discovery.SourceError{Source: src, Code: code(ctx, last)}
}

func (c *Client) once(ctx context.Context, r request) (answer, error) {
	if !netguard.PublicURL(r.url) {
		return answer{}, netguard.ErrBlocked
	}
	var body io.Reader
	if r.body != nil {
		b, err := json.Marshal(r.body)
		if err != nil {
			return answer{}, err
		}
		body = bytes.NewReader(b)
	}
	req, err := http.NewRequestWithContext(ctx, r.method, r.url, body)
	if err != nil {
		return answer{}, err
	}
	for k, v := range r.header {
		req.Header[k] = v
	}
	req.Header.Set("User-Agent", c.userAgent)
	req.Header.Set("Accept", r.accept)
	if r.body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	want := http.StatusOK
	if r.span != nil {
		req.Header.Set("Range", "bytes="+strconv.FormatInt(r.span[0], 10)+"-"+strconv.FormatInt(r.span[1], 10))
		want = http.StatusPartialContent
	}
	if v := r.since; v != nil {
		if v.ETag != "" {
			req.Header.Set("If-None-Match", v.ETag)
		}
		if v.LastModified != "" {
			req.Header.Set("If-Modified-Since", v.LastModified)
		}
	}
	resp, err := c.http.Do(req)
	if err != nil {
		return answer{}, err
	}
	defer func() { _ = resp.Body.Close() }()
	if r.since != nil && resp.StatusCode == http.StatusNotModified {
		return answer{header: resp.Header, notModified: true}, nil
	}
	if resp.StatusCode != want {
		_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 64<<10))
		return answer{}, &statusError{code: resp.StatusCode, retryAfter: retryAfter(resp.Header.Get("Retry-After"))}
	}
	b, err := netguard.ReadLimited(resp.Body, r.maxBody)
	return answer{body: b, header: resp.Header}, err
}

// retryAfter reads a Retry-After in seconds, capped at 30s (a longer wait means "try in the next crawl").
func retryAfter(v string) time.Duration {
	n, err := strconv.Atoi(v)
	if err != nil || n <= 0 {
		return 0
	}
	return min(time.Duration(n)*time.Second, 30*time.Second)
}

func retryable(err error) bool {
	var se *statusError
	if errors.As(err, &se) {
		return se.code == http.StatusTooManyRequests || se.code >= 500
	}
	return !errors.Is(err, netguard.ErrBlocked) && !errors.Is(err, netguard.ErrTooLarge)
}

func code(ctx context.Context, err error) string {
	var se *statusError
	switch {
	case errors.As(err, &se):
		return fmt.Sprintf("http_%d", se.code)
	case errors.Is(err, netguard.ErrBlocked):
		return "blocked"
	case errors.Is(err, netguard.ErrTooLarge):
		return "too_large"
	case errors.Is(err, context.DeadlineExceeded) || ctx.Err() != nil:
		return "timeout"
	default:
		return "network"
	}
}

// Status returns the HTTP status behind a source error from this client, or 0.
func Status(err error) int {
	var se *discovery.SourceError
	if !errors.As(err, &se) {
		return 0
	}
	var n int
	if _, e := fmt.Sscanf(se.Code, "http_%d", &n); e != nil {
		return 0
	}
	return n
}
