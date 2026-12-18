package sources

import (
	"context"
	"net/http"
	"net/http/cookiejar"
	"net/url"
	"slices"
	"strings"
	"time"

	"golang.org/x/net/publicsuffix"

	"github.com/1xxn/getafjob/internal/discovery"
)

// Requests go out in lanes: one per site, and one per Workday data center. Workday's data centers (wd1, wd3, wd5, …)
// each have a front end of their own and check for bots on their own: on 18 December 2026 wd5 answered 43 % of the
// requests with a bot check, wd1 29 %, wd3 7 % and wd12, wd108 and the smaller ones none of about 480 (#802).
const workdayLane = ".workday"

// site returns the lane of u's requests: the data center of a Workday host ("cisco.wd5.myworkdayjobs.com":
// "wd5.workday"), else the registrable domain of the host ("acme.jobs.personio.de": "personio.de"); an address or a
// name without a public suffix stands for itself.
func site(u string) string {
	p, err := url.Parse(u)
	if err != nil {
		return u // an address that does not parse fails in the request; it still takes a slot
	}
	host := strings.ToLower(p.Hostname())
	if dc := workdayDC(host); dc != "" {
		return dc + workdayLane
	}
	if d, err := publicsuffix.EffectiveTLDPlusOne(host); err == nil {
		return d
	}
	return strings.ToLower(p.Host)
}

// workdayDC returns the data center of a Workday host ("wd5" of "cisco.wd5.myworkdayjobs.com" and of
// "wd5.myworkdaysite.com"); empty for other hosts.
func workdayDC(host string) string {
	d, err := publicsuffix.EffectiveTLDPlusOne(host)
	if err != nil || (d != "myworkdayjobs.com" && d != "myworkdaysite.com") || host == d {
		return ""
	}
	labels := strings.Split(strings.TrimSuffix(host, "."+d), ".")
	dc := labels[len(labels)-1]
	if len(dc) < 3 || len(dc) > 5 || !strings.HasPrefix(dc, "wd") || strings.Trim(dc[2:], "0123456789") != "" {
		return ""
	}
	return dc
}

// After a bot check its host rests for HostPause, twice as long after each further one up to MaxHostPause (an answer
// ends the record), and its lane rests for LanePause, twice as long when it checks again within LaneRepeat of the end
// of a rest, up to MaxLanePause. The checks come in runs: within 30 seconds of one, every second request of the lane
// was checked; after a minute none on wd3, after two 11 % and after five 4 % on wd1 (#802). Requests wait out a
// rest that ends within MaxSiteWait; the first one after it tells whether the lane rests again.
const (
	HostPause    = 30 * time.Minute
	MaxHostPause = 6 * time.Hour
	LanePause    = 2 * time.Minute
	MaxLanePause = 10 * time.Minute // wd1 checked three probes in a row and then answered eight requests in a row
	LaneRepeat   = 10 * time.Minute
)

// rest is when a host or lane may be asked again and how long its last rest was.
type rest struct {
	until  time.Time
	length time.Duration
}

// rest lets key rest after a bot check at now: base at first, twice the last rest when the check came within repeat of
// its end, at most most. A check while key rests (a request sent before) changes nothing.
func (p *pacer) rest(key string, now time.Time, base, most, repeat time.Duration) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.off == nil {
		p.off = map[string]rest{}
	}
	if len(p.off) >= maxPacedHosts {
		for k, r := range p.off {
			if now.Sub(r.until) > MaxHostPause {
				delete(p.off, k)
			}
		}
	}
	r := p.off[key]
	if r.until.After(now) {
		return
	}
	d := base
	if r.length > 0 && now.Sub(r.until) < repeat {
		d = min(2*r.length, most)
	}
	p.off[key] = rest{until: now.Add(d), length: d}
	if t := now.Add(d); t.After(p.next[key]) && p.next != nil { // the lane's next slot comes after the rest
		p.next[key] = t
	}
}

// resting reports whether key rests at now.
func (p *pacer) resting(key string, now time.Time) bool {
	return p.restsBeyond(key, now, now)
}

// restsBeyond reports whether key rests at now and beyond end.
func (p *pacer) restsBeyond(key string, now, end time.Time) bool {
	p.mu.Lock()
	defer p.mu.Unlock()
	u := p.off[key].until
	return u.After(now) && u.After(end)
}

// laneLog is when a Workday lane sent its recent requests and got its recent bot checks, oldest first, and its recent
// searches.
type laneLog struct {
	sent, checks []time.Time
	browser      []time.Time // requests the reader answered (ADR 0041)
	browserCheck []time.Time // and bot checks it met
	searches     []searchNote
}

// logBrowser records a request the reader sent for lane at now and whether it met a bot check.
func (p *pacer) logBrowser(lane string, now time.Time, checked bool) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.seen == nil {
		p.seen = map[string]*laneLog{}
	}
	l := p.seen[lane]
	if l == nil {
		l = &laneLog{}
		p.seen[lane] = l
	}
	l.browser = append(since(l.browser, now.Add(-LaneWindow)), now)
	if checked {
		l.browserCheck = append(since(l.browserCheck, now.Add(-LaneCheckWindow)), now)
	}
}

// searchNote is one Workday search: its pages and whether it listed its jobs newest first (#802).
type searchNote struct {
	at      time.Time
	pages   int
	ordered int // 1 newest first, -1 not, 0 one page or no labels
}

// noteSearch records a Workday search on host's lane: its pages and its order.
func (c *Client) noteSearch(host string, pages int, o newestFirst) {
	if c.pace == nil {
		return
	}
	lane := site("https://" + host)
	ordered := 0
	if pages > 1 && o.seen > 20 {
		ordered = 1
		if o.against > 0 {
			ordered = -1
		}
	}
	p := c.pace
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.seen == nil {
		p.seen = map[string]*laneLog{}
	}
	l := p.seen[lane]
	if l == nil {
		l = &laneLog{}
		p.seen[lane] = l
	}
	now := time.Now()
	i := 0
	for i < len(l.searches) && l.searches[i].at.Before(now.Add(-LaneCheckWindow)) {
		i++
	}
	l.searches = append(l.searches[i:], searchNote{at: now, pages: pages, ordered: ordered})
}

// Lane figures cover the requests of the last LaneWindow and the bot checks of the last LaneCheckWindow.
const (
	LaneWindow      = 10 * time.Minute
	LaneCheckWindow = time.Hour
)

// logLane records a request sent to lane at now and whether it met a bot check; only Workday lanes are kept.
func (p *pacer) logLane(lane string, now time.Time, checked bool) {
	if !strings.HasSuffix(lane, workdayLane) {
		return
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.seen == nil {
		p.seen = map[string]*laneLog{}
	}
	l := p.seen[lane]
	if l == nil {
		l = &laneLog{}
		p.seen[lane] = l
	}
	l.sent = append(since(l.sent, now.Add(-LaneWindow)), now)
	if checked {
		l.checks = append(since(l.checks, now.Add(-LaneCheckWindow)), now)
	}
}

// since drops the times before from.
func since(ts []time.Time, from time.Time) []time.Time {
	i := 0
	for i < len(ts) && ts[i].Before(from) {
		i++
	}
	return ts[i:]
}

// Lanes reports what each Workday lane did lately, by name: requests sent, bot checks met, the end of a rest.
func (c *Client) Lanes(now time.Time) []discovery.LaneState {
	if c.pace == nil {
		return nil
	}
	p := c.pace
	p.mu.Lock()
	defer p.mu.Unlock()
	out := make([]discovery.LaneState, 0, len(p.seen))
	for lane, l := range p.seen {
		st := discovery.LaneState{Lane: strings.TrimSuffix(lane, workdayLane),
			Requests: len(since(l.sent, now.Add(-LaneWindow))), Checks: len(since(l.checks, now.Add(-LaneCheckWindow)))}
		if r := p.off[lane]; r.until.After(now) {
			st.RestUntil = r.until
		}
		st.Browser = len(since(l.browser, now.Add(-LaneWindow)))
		st.BrowserChecks = len(since(l.browserCheck, now.Add(-LaneCheckWindow)))
		for _, n := range l.searches {
			if n.at.Before(now.Add(-LaneCheckWindow)) {
				continue
			}
			st.Searches++
			st.Pages += n.pages
			switch n.ordered {
			case 1:
				st.Ordered++
			case -1:
				st.Unordered++
			}
		}
		if st.Requests > 0 || st.Checks > 0 || st.Browser > 0 || !st.RestUntil.IsZero() {
			out = append(out, st)
		}
	}
	slices.SortFunc(out, func(a, b discovery.LaneState) int { return strings.Compare(a.Lane, b.Lane) })
	return out
}

// Resting reports until when src's requests rest after a bot check, for the sources whose host is known before they
// are read (Workday boards): a backlog read leaves them for later instead of asking for nothing. With a reader nothing
// rests: it reads them.
func (c *Client) Resting(src discovery.Source, now time.Time) (time.Time, bool) {
	w, ok := src.(*Workday)
	if !ok || c.pace == nil || c.reader != nil { // with a reader, a resting site is read by it
		return time.Time{}, false
	}
	p := c.pace
	p.mu.Lock()
	defer p.mu.Unlock()
	until := p.off[w.host].until
	if r := p.off[site("https://"+w.host)].until; r.After(until) {
		until = r
	}
	return until, until.After(now)
}

type backgroundKey struct{}

// Background marks the requests made with ctx as background reads (the backlog): they take only slots no other
// request holds, so a watch pass never waits for them (#802).
func Background(ctx context.Context) context.Context {
	return context.WithValue(ctx, backgroundKey{}, true)
}

func isBackground(ctx context.Context) bool {
	b, _ := ctx.Value(backgroundKey{}).(bool)
	return b
}

// MaxBackgroundWait bounds how long a background request waits for a free slot: longer than a watch pass reads.
const MaxBackgroundWait = 10 * time.Minute

// WithWorkdayCookies keeps the cookies Workday's sites set and sends them back, as any HTTP client may, and no others:
// a switch for a measured trial whether that changes the bot checks (#802); off unless GETAFJOB_SOURCE_COOKIES is set.
func (c *Client) WithWorkdayCookies() *Client {
	jar, err := cookiejar.New(&cookiejar.Options{PublicSuffixList: publicsuffix.List})
	if err == nil {
		c.http.Jar = workdayJar{jar}
	}
	return c
}

// workdayJar is a cookie jar for Workday hosts alone.
type workdayJar struct{ jar http.CookieJar }

func (j workdayJar) SetCookies(u *url.URL, cookies []*http.Cookie) {
	if workdayDC(strings.ToLower(u.Hostname())) != "" {
		j.jar.SetCookies(u, cookies)
	}
}

func (j workdayJar) Cookies(u *url.URL) []*http.Cookie {
	if workdayDC(strings.ToLower(u.Hostname())) == "" {
		return nil
	}
	return j.jar.Cookies(u)
}
