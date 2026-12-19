// Package reader is the reader role (ADR 0041): a Chromium of its own that answers the worker's Workday requests
// when the crawler's own client met a bot check. It opens the board's public career page like any visitor and sends
// the request from that page, the way the page itself asks Workday's job API. It has nothing to do with applications:
// no gateway, no database, no queue, no documents; it reaches the web only through the egress proxy.
package reader

import (
	"context"
	"crypto/subtle"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"sync"
	"time"

	"github.com/go-rod/rod"
	"github.com/go-rod/rod/lib/proto"

	"github.com/1xxn/getafjob/internal/runner/browser"
)

// Request is one request to Workday's job API of a board: GET or POST with a JSON body.
type Request struct {
	Method string          `json:"method"`
	URL    string          `json:"url"`
	Body   json.RawMessage `json:"body,omitempty"`
}

// Response is Workday's answer: its status, whether it was a bot check (the page or the answer), and its body.
type Response struct {
	Status   int    `json:"status"`
	BotCheck bool   `json:"bot_check,omitempty"`
	Body     string `json:"body,omitempty"`
}

// Limits of one request.
const (
	MaxRequest  = 64 << 10
	MaxBody     = 32 << 20
	PageTimeout = 45 * time.Second
	CallTimeout = time.Minute
	MaxTabs     = 12              // career pages kept open, one per board; more only while all are in use
	TabIdle     = 3 * time.Minute // an unused page closes after it
	settle      = 2 * time.Second // after the page loaded, for its own first requests
)

// oneLine keeps a logged error on one line.
var oneLine = strings.NewReplacer("\n", " ", "\r", " ")

// workdayHost limits the reader to Workday's own sites: tenant hosts and the shared hosts of the data centers.
var workdayHost = regexp.MustCompile(`^([a-z0-9-]{1,63}\.)?wd[0-9]{1,3}\.(myworkdayjobs|myworkdaysite)\.com$`)

// apiPath is the job API of a board: /wday/cxs/<tenant>/<site>/...
var apiPath = regexp.MustCompile(`^/wday/cxs/([A-Za-z0-9_.-]{1,100})/([A-Za-z0-9_.-]{1,200})(/[^?#]*)?$`)

// Server answers POST /fetch with Response for a Request, authenticated with the reader secret.
type Server struct {
	Browser browser.Options
	Secret  string
	Logger  *slog.Logger
	// Allow decides the hosts the reader asks; nil: Workday's sites (tests serve their own).
	Allow func(host string) bool
	// Scheme is the scheme of the pages; empty: https (tests serve http).
	Scheme string

	mu   sync.Mutex
	b    *browser.Browser
	tabs map[string]*tab
}

type tab struct {
	mu   sync.Mutex
	page *rod.Page
	used time.Time
	busy int // requests that hold or wait for the page; guarded by Server.mu
}

// ServeHTTP implements http.Handler.
func (s *Server) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost || r.URL.Path != "/fetch" {
		http.NotFound(w, r)
		return
	}
	token := strings.TrimPrefix(r.Header.Get("Authorization"), "Bearer ")
	if s.Secret == "" || subtle.ConstantTimeCompare([]byte(token), []byte(s.Secret)) != 1 {
		http.Error(w, "unauthorized", http.StatusUnauthorized)
		return
	}
	var req Request
	if err := json.NewDecoder(io.LimitReader(r.Body, MaxRequest)).Decode(&req); err != nil {
		http.Error(w, "bad request", http.StatusBadRequest)
		return
	}
	pageURL, apiURL, err := s.check(req)
	if err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	resp, err := s.fetch(r.Context(), pageURL, apiURL, req)
	if err != nil {
		// No part of the request goes into the log: the error alone, on one line.
		s.Logger.WarnContext(r.Context(), "reader request failed", "err", oneLine.Replace(err.Error()))
		http.Error(w, "browser error", http.StatusBadGateway)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(resp)
}

// check validates a request and returns the career page to send it from: https://<host>/<site>, on a shared host
// https://<host>/recruiting/<tenant>/<site>.
func (s *Server) check(req Request) (page, api *url.URL, err error) {
	if req.Method != http.MethodGet && req.Method != http.MethodPost {
		return nil, nil, errors.New("method")
	}
	u, err := url.Parse(req.URL)
	scheme := s.Scheme
	if scheme == "" {
		scheme = "https"
	}
	if err != nil || u.Scheme != scheme || u.User != nil || u.Fragment != "" {
		return nil, nil, errors.New("url")
	}
	allow := s.Allow
	if allow == nil {
		allow = func(h string) bool { return workdayHost.MatchString(h) }
	}
	if !allow(strings.ToLower(u.Host)) {
		return nil, nil, errors.New("host")
	}
	m := apiPath.FindStringSubmatch(u.Path)
	if m == nil {
		return nil, nil, errors.New("path")
	}
	path := "/" + m[2]
	if strings.HasPrefix(u.Host, "wd") && strings.HasSuffix(u.Host, ".myworkdaysite.com") {
		path = "/recruiting/" + m[1] + "/" + m[2]
	}
	return &url.URL{Scheme: u.Scheme, Host: u.Host, Path: path}, u, nil
}

// fetch sends req from the career page, opening it first if it is not open.
func (s *Server) fetch(ctx context.Context, pageURL, apiURL *url.URL, req Request) (Response, error) {
	t, fresh, err := s.tab(ctx, pageURL.String())
	if err != nil {
		return Response{}, err
	}
	defer s.release(t)
	t.mu.Lock()
	defer t.mu.Unlock()
	if fresh {
		if err := t.page.Timeout(PageTimeout).Navigate(pageURL.String()); err != nil {
			s.drop(pageURL.String())
			return Response{}, fmt.Errorf("open page: %w", err)
		}
		_ = t.page.Timeout(PageTimeout).WaitLoad()
		time.Sleep(settle)
		if html, err := t.page.HTML(); err == nil && challenged(html) {
			s.drop(pageURL.String())
			return Response{Status: http.StatusForbidden, BotCheck: true}, nil
		}
	}
	t.used = time.Now()
	body := ""
	if req.Method == http.MethodPost && len(req.Body) > 0 && string(req.Body) != "null" {
		body = string(req.Body)
	}
	res, err := t.page.Context(ctx).Timeout(CallTimeout).Eval(call, apiURL.RequestURI(), req.Method, body, MaxBody)
	if err != nil {
		s.drop(pageURL.String())
		return Response{}, fmt.Errorf("request: %w", err)
	}
	var out Response
	if err := json.Unmarshal([]byte(res.Value.JSON("", "")), &out); err != nil {
		return Response{}, fmt.Errorf("answer: %w", err)
	}
	return out, nil
}

// call is the request as the career page sends it; a body over max is cut off (the worker reports it too large).
const call = `async (path, method, body, max) => {
  const opts = {method, headers: {'Accept': 'application/json', 'Accept-Language': 'en'}};
  if (body) { opts.body = body; opts.headers['Content-Type'] = 'application/json'; }
  const r = await fetch(path, opts);
  const text = await r.text();
  return {status: r.status, bot_check: !!r.headers.get('cf-mitigated'), body: text.length > max ? text.slice(0, max + 1) : text};
}`

// challenged reports a challenge page instead of the career page. Normal pages of some tenants load Cloudflare's
// detection script from /cdn-cgi/challenge-platform/scripts/jsd/; that alone is no challenge.
func challenged(html string) bool {
	return strings.Contains(html, "_cf_chl_opt") || strings.Contains(html, "/challenge-platform/h/") ||
		strings.Contains(html, "cf-chl-")
}

// tab returns the open page for pageURL, or a new one (fresh) after closing the least used when MaxTabs are open.
func (s *Server) tab(ctx context.Context, pageURL string) (*tab, bool, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.tabs == nil {
		s.tabs = map[string]*tab{}
	}
	if t, ok := s.tabs[pageURL]; ok {
		t.busy++
		return t, false, nil
	}
	if s.b == nil {
		b, err := browser.Launch(context.WithoutCancel(ctx), s.Browser)
		if err != nil {
			return nil, false, err
		}
		s.b = b
	}
	if len(s.tabs) >= MaxTabs { // close the least used page no request holds
		var oldest string
		for k, t := range s.tabs {
			if t.busy == 0 && (oldest == "" || t.used.Before(s.tabs[oldest].used)) {
				oldest = k
			}
		}
		if oldest != "" {
			_ = s.tabs[oldest].page.Close()
			delete(s.tabs, oldest)
		}
	}
	page, err := s.b.Page(proto.TargetCreateTarget{})
	if err != nil { // the browser went away: start a new one with the next request
		_ = s.b.Close(ctx)
		s.b, s.tabs = nil, map[string]*tab{}
		return nil, false, err
	}
	t := &tab{page: page, used: time.Now(), busy: 1}
	s.tabs[pageURL] = t
	return t, true, nil
}

// release gives t back after a request.
func (s *Server) release(t *tab) {
	s.mu.Lock()
	defer s.mu.Unlock()
	t.busy--
}

// drop closes the page for pageURL, which the caller holds; the next request opens it again.
func (s *Server) drop(pageURL string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if t, ok := s.tabs[pageURL]; ok {
		_ = t.page.Close()
		delete(s.tabs, pageURL)
	}
}

// Sweep closes the pages unused for TabIdle, and the browser once none is left, until ctx ends.
func (s *Server) Sweep(ctx context.Context) {
	tick := time.NewTicker(time.Minute)
	defer tick.Stop()
	for {
		select {
		case <-ctx.Done():
			s.mu.Lock()
			if s.b != nil {
				_ = s.b.Close(ctx)
				s.b = nil
			}
			s.mu.Unlock()
			return
		case <-tick.C:
		}
		s.mu.Lock()
		for k, t := range s.tabs {
			if t.busy == 0 && time.Since(t.used) > TabIdle {
				_ = t.page.Close()
				delete(s.tabs, k)
			}
		}
		if len(s.tabs) == 0 && s.b != nil {
			_ = s.b.Close(ctx)
			s.b = nil
		}
		s.mu.Unlock()
	}
}
