package forms

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"sync"
	"testing"
	"time"

	"golang.org/x/net/publicsuffix"

	"github.com/1xxn/getafjob/internal/foresight"
)

// TestLive reads the forms of public postings, one request a second per site, and stops at a site that refuses:
// FORMS_LIVE is a JSON list of jobs (Source, ExternalID, URL, ApplyURL, Title, Location), FORMS_OUT takes the fields read.
func TestLive(t *testing.T) {
	path := os.Getenv("FORMS_LIVE")
	if path == "" {
		t.Skip("FORMS_LIVE not set")
	}
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	var jobs []foresight.Job
	if err := json.Unmarshal(b, &jobs); err != nil {
		t.Fatal(err)
	}
	r := New(&politeClient{last: map[string]time.Time{}, refused: map[string]bool{}})
	type result struct {
		Job    foresight.Job
		Site   string
		Fields []foresight.Field
		Err    string
	}
	results := make([]result, len(jobs))
	sites := map[string][]int{}
	for i, j := range jobs {
		site, known := r.Plan(j)
		results[i] = result{Job: j, Site: site, Err: string(known)}
		if site != "" {
			sites[site] = append(sites[site], i)
		}
	}
	var wg sync.WaitGroup
	for _, list := range sites {
		wg.Go(func() {
			for _, i := range list {
				fields, err := r.Fields(t.Context(), jobs[i])
				results[i].Fields = fields
				if results[i].Err = ""; err != nil {
					results[i].Err = err.Error()
				}
			}
		})
	}
	wg.Wait()
	read, all := map[string]int{}, map[string]int{}
	for _, x := range results {
		site := x.Site
		if site == "" {
			site = x.Job.Source
		}
		all[site]++
		if len(x.Fields) > 0 {
			read[site]++
		} else {
			t.Logf("%s %s: %s", site, x.Job.URL, x.Err)
		}
	}
	for s, n := range all {
		t.Logf("%-20s %d of %d", s, read[s], n)
	}
	if out := os.Getenv("FORMS_OUT"); out != "" {
		b, _ := json.Marshal(results)
		if err := os.WriteFile(out, b, 0o600); err != nil {
			t.Fatal(err)
		}
	}
}

// politeClient is the fetcher of TestLive.
type politeClient struct {
	mu      sync.Mutex
	last    map[string]time.Time
	refused map[string]bool
}

func (c *politeClient) do(ctx context.Context, method, u string, body any) ([]byte, error) {
	p, err := url.Parse(u)
	if err != nil {
		return nil, err
	}
	site, err := publicsuffix.EffectiveTLDPlusOne(p.Hostname())
	if err != nil {
		return nil, err
	}
	c.mu.Lock()
	off, wait := c.refused[site], time.Until(c.last[site].Add(1200*time.Millisecond))
	c.last[site] = time.Now().Add(max(wait, 0))
	c.mu.Unlock()
	if off {
		return nil, foresight.ErrRefused
	}
	time.Sleep(wait)
	var rd io.Reader
	if body != nil {
		b, err := json.Marshal(body)
		if err != nil {
			return nil, err
		}
		rd = bytes.NewReader(b)
	}
	req, err := http.NewRequestWithContext(ctx, method, u, rd)
	if err != nil {
		return nil, err
	}
	req.Header.Set("User-Agent", "form-reader/1.0")
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return nil, err
	}
	defer func() { _ = resp.Body.Close() }()
	switch resp.StatusCode {
	case http.StatusOK:
		return io.ReadAll(io.LimitReader(resp.Body, maxPage))
	case http.StatusForbidden, http.StatusTooManyRequests:
		c.mu.Lock()
		c.refused[site] = true
		c.mu.Unlock()
		return nil, fmt.Errorf("%w: %d", foresight.ErrRefused, resp.StatusCode)
	case http.StatusNotFound, http.StatusGone:
		return nil, foresight.ErrGone
	}
	return nil, errors.New(resp.Status)
}

func (c *politeClient) GetPage(ctx context.Context, u string) ([]byte, error) {
	return c.do(ctx, http.MethodGet, u, nil)
}

func (c *politeClient) GetJSON(ctx context.Context, u string, out any) error {
	b, err := c.do(ctx, http.MethodGet, u, nil)
	if err != nil {
		return err
	}
	return json.Unmarshal(b, out)
}

func (c *politeClient) PostJSON(ctx context.Context, u string, body, out any) error {
	b, err := c.do(ctx, http.MethodPost, u, body)
	if err != nil {
		return err
	}
	return json.Unmarshal(b, out)
}
