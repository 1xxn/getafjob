package sources

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/1xxn/getafjob/internal/discovery"
	"github.com/1xxn/getafjob/internal/platform/netguard"
)

// readerClient asks the reader role (ADR 0041): its Chromium sends a Workday request from the board's career page.
type readerClient struct {
	url    string
	secret string
	http   *http.Client
}

// WithReader lets the requests to a Workday site that met a bot check go through the reader at u while the site
// rests: only then, every other request goes out as before. The reader sits on an internal network of its own.
func (c *Client) WithReader(u *url.URL, secret string) *Client {
	if u == nil || secret == "" {
		return c
	}
	c.reader = &readerClient{url: strings.TrimSuffix(u.String(), "/") + "/fetch", secret: secret,
		http: &http.Client{Timeout: 3 * time.Minute}}
	return c
}

// readable reports whether r can go through the reader: a plain GET or POST to Workday's job API.
func (c *Client) readable(r request) bool {
	if c.reader == nil || r.read != nil || r.span != nil || r.since != nil ||
		(r.method != http.MethodGet && r.method != http.MethodPost) {
		return false
	}
	u, err := url.Parse(r.url)
	return err == nil && workdayDC(strings.ToLower(u.Hostname())) != "" && strings.HasPrefix(u.Path, "/wday/cxs/")
}

// readerAnswer is the reader's Response.
type readerAnswer struct {
	Status   int    `json:"status"`
	BotCheck bool   `json:"bot_check"`
	Body     string `json:"body"`
}

// viaReader sends r through the reader, WorkdayGap apart per data center like the crawler's own requests. A reader
// that cannot be reached leaves the source for later (site_paused): nothing failed at the site.
func (c *Client) viaReader(ctx context.Context, src string, r request, lane string) (answer, error) {
	key := "browser." + lane
	if c.pace != nil {
		d, ok := c.pace.slot(key, time.Now())
		if !ok {
			return answer{}, &discovery.SourceError{Source: src, Code: discovery.SiteBusy}
		}
		if err := c.sleep(ctx, d); err != nil {
			return answer{}, &discovery.SourceError{Source: src, Code: code(ctx, err)}
		}
	}
	var body json.RawMessage
	if r.body != nil {
		b, err := json.Marshal(r.body)
		if err != nil {
			return answer{}, err
		}
		body = b
	}
	msg := map[string]any{"method": r.method, "url": r.url}
	if body != nil {
		msg["body"] = body
	}
	req, err := json.Marshal(msg)
	if err != nil {
		return answer{}, err
	}
	hreq, err := http.NewRequestWithContext(ctx, http.MethodPost, c.reader.url, bytes.NewReader(req))
	if err != nil {
		return answer{}, err
	}
	hreq.Header.Set("Content-Type", "application/json")
	hreq.Header.Set("Authorization", "Bearer "+c.reader.secret)
	resp, err := c.reader.http.Do(hreq)
	if err != nil {
		return answer{}, &discovery.SourceError{Source: src, Code: discovery.SitePaused}
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != http.StatusOK {
		_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 64<<10))
		return answer{}, &discovery.SourceError{Source: src, Code: discovery.SitePaused}
	}
	var a readerAnswer
	if err := json.NewDecoder(io.LimitReader(resp.Body, MaxBody+1<<20)).Decode(&a); err != nil {
		return answer{}, &discovery.SourceError{Source: src, Code: "decode"}
	}
	if c.pace != nil {
		c.pace.logBrowser(lane, time.Now(), a.BotCheck)
	}
	switch {
	case a.BotCheck:
		return answer{}, &discovery.SourceError{Source: src, Code: BotCheck}
	case a.Status != http.StatusOK:
		return answer{}, &discovery.SourceError{Source: src, Code: fmt.Sprintf("http_%d", a.Status)}
	case int64(len(a.Body)) > r.maxBody:
		return answer{}, &discovery.SourceError{Source: src, Code: code(ctx, netguard.ErrTooLarge)}
	}
	return answer{body: []byte(a.Body), header: http.Header{}, final: r.url}, nil
}
