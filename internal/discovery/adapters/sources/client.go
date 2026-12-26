// Package sources implements discovery.Source for public job APIs: applicant tracking systems (one board per
// company), job boards and the career sites of large companies.
//
// Every request goes through Client: an honest User-Agent, the egress proxy, bounded bodies and retries, and short
// error codes instead of response bodies.
package sources

import (
	"bytes"
	"context"
	"crypto/tls"
	"encoding/json"
	"encoding/xml"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"syscall"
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
	slow      *http.Client // nil: slow sources use http
	userAgent string
	attempts  int
	backoff   func(attempt int) time.Duration
	sleep     func(ctx context.Context, d time.Duration) error
	pace      *pacer        // nil: no pause between requests to one site
	reader    *readerClient // nil: no reader (ADR 0041)
}

// HostGap is the least time between two requests to one site (ADR 0038): many boards share the site of their
// system, and systems that give each tenant a host of its own limit requests per address across all of them.
const HostGap = time.Second

// WorkdayGap is the least time between two requests to one Workday data center (wd1, wd3, wd5, …): each serves many
// tenants behind a front end of its own, which answered a fresh registry read at HostGap with bot checks (#768).
const WorkdayGap = 3 * time.Second

// A site that answers 429 without a bot check gets a gap of its own: MinSlowGap at first, doubled with every further
// 429 up to MaxSlowGap, an eighth shorter with every answer, back to HostGap below MinSlowGap. A request that would
// wait more than MaxSiteWait for its slot is not sent and reports discovery.SiteBusy; the next read asks again.
const (
	MinSlowGap  = 15 * time.Second
	MaxSlowGap  = 2 * time.Minute
	MaxSiteWait = 4 * time.Minute
)

// pacer spaces requests per lane (a site, or a Workday data center): each request takes the next free slot of its
// lane. Hosts and lanes that showed a bot check rest (rest); lanes that answered 429 are slowed down.
type pacer struct {
	mu   sync.Mutex
	gap  time.Duration
	next map[string]time.Time
	off  map[string]rest     // hosts and lanes resting after a bot check
	slow map[string]slowed   // a lane's own gap after 429
	seen map[string]*laneLog // requests and bot checks of the Workday lanes, for the live panel
}

// slowed is a site's own gap and when it last grew.
type slowed struct {
	gap time.Duration
	at  time.Time
}

// maxPacedHosts bounds the slots kept; past slots are dropped when it is reached.
const maxPacedHosts = 10000

// slot reserves the next request to site and returns how long to wait for it; false (nothing reserved) when that
// is more than MaxSiteWait.
func (p *pacer) slot(site string, now time.Time) (time.Duration, bool) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.prune(now)
	t := p.next[site]
	if t.Before(now) {
		t = now
	}
	if t.Sub(now) > MaxSiteWait {
		return 0, false
	}
	p.next[site] = t.Add(p.gapOf(site))
	return t.Sub(now), true
}

// free reserves the slot of site at now if no request holds it; otherwise it returns how long until the reserved
// slots end. Background requests take only free slots, so they never queue ahead of others.
func (p *pacer) free(site string, now time.Time) (time.Duration, bool) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.prune(now)
	if t := p.next[site]; t.After(now) {
		return t.Sub(now), false
	}
	p.next[site] = now.Add(p.gapOf(site))
	return 0, true
}

// gapOf is the gap after a request to site; the caller holds mu.
func (p *pacer) gapOf(site string) time.Duration {
	g := max(p.gap, p.slow[site].gap)
	if strings.HasSuffix(site, workdayLane) {
		g = max(g, WorkdayGap)
	}
	return g
}

// prune drops past slots once maxPacedHosts are kept; the caller holds mu.
func (p *pacer) prune(now time.Time) {
	if len(p.next) < maxPacedHosts {
		return
	}
	for h, t := range p.next {
		if !t.After(now) {
			delete(p.next, h)
		}
	}
}

// slowDown lengthens the gap of a site that answered 429 and holds the site for it; it returns the gap. The 429s of
// requests sent within one gap count once.
func (p *pacer) slowDown(site string, now time.Time) time.Duration {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.slow == nil || len(p.slow) >= maxPacedHosts {
		p.slow = map[string]slowed{}
	}
	s := p.slow[site]
	if s.gap == 0 || now.Sub(s.at) >= s.gap {
		s = slowed{gap: min(max(2*s.gap, MinSlowGap), MaxSlowGap), at: now}
		p.slow[site] = s
	}
	if t := now.Add(s.gap); t.After(p.next[site]) {
		p.next[site] = t
	}
	return s.gap
}

// answered shortens the gap of a slowed site that answered and ends the bot check record of host.
func (p *pacer) answered(site, host string) {
	p.mu.Lock()
	defer p.mu.Unlock()
	delete(p.off, host)
	s, ok := p.slow[site]
	if !ok {
		return
	}
	if s.gap -= s.gap / 8; s.gap < MinSlowGap {
		delete(p.slow, site)
		return
	}
	p.slow[site] = s
}

// hold keeps the site free of requests until now+d: a 429 answers for all boards on it.
func (p *pacer) hold(site string, now time.Time, d time.Duration) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if t := now.Add(d); t.After(p.next[site]) {
		p.next[site] = t
	}
}

// errSiteBusy is a request not sent because its site's queue is longer than MaxSiteWait.
var errSiteBusy = errors.New("site busy")

// waitSite waits for the next free slot of lane: in line, or as a background request for a slot nobody holds, at
// most MaxBackgroundWait.
func (c *Client) waitSite(ctx context.Context, lane string) error {
	if c.pace == nil {
		return nil
	}
	if !isBackground(ctx) {
		d, ok := c.pace.slot(lane, time.Now())
		if !ok {
			return errSiteBusy
		}
		if d > 0 {
			return c.sleep(ctx, d)
		}
		return nil
	}
	start := time.Now()
	for {
		now := time.Now()
		d, ok := c.pace.free(lane, now)
		if ok {
			return nil
		}
		if now.Add(d).Sub(start) > MaxBackgroundWait {
			return errSiteBusy
		}
		if err := c.sleep(ctx, d); err != nil {
			return err
		}
	}
}

// WithHostGap spaces the requests to one site by gap, across every copy of the client (Once).
func (c *Client) WithHostGap(gap time.Duration) *Client {
	c.pace = &pacer{gap: gap, next: map[string]time.Time{}, off: map[string]rest{}, slow: map[string]slowed{},
		seen: map[string]*laneLog{}}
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

// WithSlowClient sets the client of sources whose server takes long to start its answer (see Patient).
func (c *Client) WithSlowClient(hc *http.Client) *Client {
	c.slow = hc
	return c
}

// Patient returns a client that waits longer for an answer to start: for exports a server builds on request.
func (c *Client) Patient() *Client {
	cp := *c
	if c.slow != nil {
		cp.http = c.slow
	}
	return &cp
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
	read    func(io.Reader) error // reads the body as it comes instead of keeping it (large feeds)
}

// GetJSON fetches u with query and decodes the JSON answer into out.
func (c *Client) GetJSON(ctx context.Context, src, u string, query url.Values, header http.Header, out any) error {
	b, err := c.do(ctx, src, request{method: http.MethodGet, url: u, query: query, header: header, accept: "application/json"})
	if err != nil {
		return err
	}
	return decode(src, b, out)
}

// PostJSON sends body as JSON with header and decodes the answer into out.
func (c *Client) PostJSON(ctx context.Context, src, u string, header http.Header, body, out any) error {
	b, err := c.do(ctx, src, request{method: http.MethodPost, url: u, header: header, body: body, accept: "application/json"})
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

// GetPage fetches the HTML page at u and returns it with the address it came from after redirects.
func (c *Client) GetPage(ctx context.Context, src, u string) (page []byte, final string, err error) {
	a, err := c.fetch(ctx, src, request{method: http.MethodGet, url: u, accept: "text/html"})
	return a.body, a.final, err
}

func decode(src string, b []byte, out any) error {
	if err := json.Unmarshal(b, out); err != nil {
		code := "decode"
		if bytes.HasPrefix(bytes.TrimSpace(b), []byte("<")) { // a page for people where data should be: a check, or the site is down
			code = BotCheck
		}
		return &discovery.SourceError{Source: src, Code: code}
	}
	return nil
}

// statusError keeps the status for the retry decision.
type statusError struct {
	code       int
	retryAfter time.Duration
	botCheck   bool // the site asks for a human (a challenge page): not retried, never solved (ADR 0015)
}

func (e *statusError) Error() string { return "http " + strconv.Itoa(e.code) }

// maxValidator bounds a stored ETag or Last-Modified; longer ones are not kept.
const maxValidator = 256

// GetConditional fetches u unless it is unchanged since the validators v (304: no body, notModified). It returns
// the validators of the answer; on 304 those of v where the server repeats none.
func (c *Client) GetConditional(ctx context.Context, src, u string, query url.Values, accept string, v discovery.Validators) (
	b []byte, next discovery.Validators, notModified bool, err error,
) {
	return c.getConditional(ctx, src, u, query, accept, v, 0)
}

func (c *Client) getConditional(ctx context.Context, src, u string, query url.Values, accept string, v discovery.Validators,
	maxBody int64,
) (b []byte, next discovery.Validators, notModified bool, err error) {
	a, err := c.fetch(ctx, src, request{method: http.MethodGet, url: u, query: query, accept: accept, since: &v, maxBody: maxBody})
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
	final       string // the address answered, after redirects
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
	host := strings.ToLower(r.url)
	if u, err := url.Parse(r.url); err == nil {
		host = strings.ToLower(u.Host)
	}
	lane := site(r.url)
	browser := c.readable(r)
	if c.pace != nil { // a host's rest is long; a lane's short rest is waited out in line (waitSite)
		now := time.Now()
		if browser && (c.pace.resting(host, now) || c.pace.resting(lane, now)) {
			return c.viaReader(ctx, src, r, lane) // the crawler met a bot check here: the reader asks instead
		}
		if c.pace.resting(host, now) || c.pace.restsBeyond(lane, now, now.Add(MaxSiteWait)) {
			return answer{}, &discovery.SourceError{Source: src, Code: discovery.SitePaused}
		}
	}
	var last error
	var wait time.Duration
	for attempt := range c.attempts {
		if attempt > 0 {
			if err := c.sleep(ctx, wait); err != nil {
				return answer{}, err
			}
		}
		if err := c.waitSite(ctx, lane); err != nil {
			return answer{}, &discovery.SourceError{Source: src, Code: code(ctx, err)}
		}
		if c.paused(host, lane) { // the lane rests again: a request just before this one met a bot check
			if browser {
				return c.viaReader(ctx, src, r, lane)
			}
			return answer{}, &discovery.SourceError{Source: src, Code: discovery.SitePaused}
		}
		a, err := c.once(ctx, r)
		var se *statusError
		status := errors.As(err, &se)
		if c.pace != nil {
			c.pace.logLane(lane, time.Now(), status && se.botCheck)
		}
		if err == nil {
			if c.pace != nil {
				c.pace.answered(lane, host)
			}
			return a, nil
		}
		last = err
		if status && se.botCheck && c.pace != nil {
			now := time.Now()
			c.pace.rest(host, now, HostPause, MaxHostPause, MaxHostPause)
			c.pace.rest(lane, now, LanePause, MaxLanePause, LaneRepeat)
			if browser {
				return c.viaReader(ctx, src, r, lane)
			}
		}
		if !retryable(err) || ctx.Err() != nil {
			break
		}
		wait = c.backoff(attempt)
		if status && se.retryAfter > 0 {
			wait = se.retryAfter
		}
		if status && se.code == http.StatusTooManyRequests && c.pace != nil {
			// The site asks for fewer requests: slow it down, and the other boards of the site wait too.
			wait = max(wait, c.pace.slowDown(lane, time.Now()))
			c.pace.hold(lane, time.Now(), wait)
		}
	}
	return answer{}, &discovery.SourceError{Source: src, Code: code(ctx, last)}
}

// paused reports whether host or lane rests after a bot check.
func (c *Client) paused(host, lane string) bool {
	if c.pace == nil {
		return false
	}
	now := time.Now()
	return c.pace.resting(host, now) || c.pace.resting(lane, now)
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
		return answer{}, &statusError{code: resp.StatusCode, retryAfter: retryAfter(resp.Header.Get("Retry-After")),
			botCheck: resp.Header.Get("Cf-Mitigated") == "challenge"}
	}
	final := r.url
	if resp.Request != nil && resp.Request.URL != nil {
		final = resp.Request.URL.String()
	}
	if r.read != nil {
		lr := &io.LimitedReader{R: resp.Body, N: r.maxBody + 1}
		err := r.read(lr)
		if lr.N <= 0 {
			return answer{}, netguard.ErrTooLarge
		}
		if err != nil {
			return answer{}, fmt.Errorf("%w: %w", errDecode, err)
		}
		return answer{header: resp.Header, final: final}, nil
	}
	b, err := netguard.ReadLimited(resp.Body, r.maxBody)
	return answer{body: b, header: resp.Header, final: final}, err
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
		return !se.botCheck && (se.code == http.StatusTooManyRequests || se.code >= 500)
	}
	return !errors.Is(err, netguard.ErrBlocked) && !errors.Is(err, netguard.ErrTooLarge) && !errors.Is(err, errDecode)
}

// errDecode is a streamed body that could not be read as expected; asking again does not help.
var errDecode = errors.New("decode")

// StreamLimit bounds a streamed body: far above any feed, it only stops an endless answer.
const StreamLimit = 1 << 30

// StreamConditional fetches u unless it is unchanged since v and hands the body to read as it arrives, so a large
// feed is never held whole in memory (StreamLimit bounds it). It returns the validators like GetConditional.
func (c *Client) StreamConditional(ctx context.Context, src, u, accept string, v discovery.Validators,
	read func(io.Reader) error,
) (next discovery.Validators, notModified bool, err error) {
	a, err := c.fetch(ctx, src, request{method: http.MethodGet, url: u, accept: accept, since: &v, maxBody: StreamLimit,
		read: read})
	if err != nil {
		return discovery.Validators{}, false, err
	}
	next = discovery.Validators{ETag: validator(a.header.Get("ETag")), LastModified: validator(a.header.Get("Last-Modified"))}
	if a.notModified {
		next.ETag, next.LastModified = or(next.ETag, v.ETag), or(next.LastModified, v.LastModified)
	}
	return next, a.notModified, nil
}

// eachXML decodes every element called name of an XML stream into a new value and hands it to each, at most max;
// stop ends the stream early without error.
func eachXML[T any](r io.Reader, name string, max int, each func(T) (stop bool)) error {
	d := xml.NewDecoder(r)
	d.Strict = false
	for n := 0; n < max; {
		tok, err := d.Token()
		if errors.Is(err, io.EOF) {
			return nil
		}
		if err != nil {
			return err
		}
		se, ok := tok.(xml.StartElement)
		if !ok || se.Name.Local != name {
			continue
		}
		var v T
		if err := d.DecodeElement(&v, &se); err != nil {
			return err
		}
		n++
		if each(v) {
			return nil
		}
	}
	return nil
}

func code(ctx context.Context, err error) string {
	var se *statusError
	switch {
	case errors.Is(err, errSiteBusy):
		return discovery.SiteBusy
	case errors.As(err, &se) && se.botCheck:
		return BotCheck
	case errors.As(err, &se):
		return fmt.Sprintf("http_%d", se.code)
	case errors.Is(err, netguard.ErrBlocked):
		return "blocked"
	case errors.Is(err, netguard.ErrTooLarge):
		return "too_large"
	case errors.Is(err, errDecode):
		return "decode"
	case errors.Is(err, context.DeadlineExceeded) || ctx.Err() != nil:
		return "timeout"
	default:
		return network(err)
	}
}

// network names a transport failure without its text (which carries the URL), so a site that drops our
// connections can be told from a broken resolver or certificate.
func network(err error) string {
	var dns *net.DNSError
	var cert *tls.CertificateVerificationError
	var alert tls.AlertError
	var record tls.RecordHeaderError
	msg := err.Error()
	switch {
	case errors.As(err, &dns):
		return "network_dns"
	case errors.As(err, &cert) || errors.As(err, &alert) || errors.As(err, &record):
		return "network_tls"
	case errors.Is(err, syscall.ECONNREFUSED):
		return "network_refused"
	// net/http keeps its HTTP/2 errors unexported; their text is stable.
	case errors.Is(err, syscall.ECONNRESET) || strings.Contains(msg, "stream error") || strings.Contains(msg, "GOAWAY"):
		return "network_reset"
	case errors.Is(err, io.EOF) || errors.Is(err, io.ErrUnexpectedEOF):
		return "network_closed"
	default:
		return "network"
	}
}

// BotCheck is the error code of a site that answered with a bot check instead of data.
const BotCheck = discovery.BotCheck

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
