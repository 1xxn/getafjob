package sources

import (
	"bufio"
	"bytes"
	"context"
	"errors"
	"strconv"
	"strings"
	"time"

	"github.com/1xxn/getafjob/internal/discovery"
	"github.com/1xxn/getafjob/internal/platform/netguard"
)

// Web Data Commons (ADR 0038, #680): the domains whose pages carry schema.org JobPosting markup, from the yearly
// extraction of Common Crawl ("2024-12", out about ten months later). Only domains under .de, .at and .ch are
// taken: the list says nothing else about where a company is.

const (
	wdcSource = "webdatacommons"
	wdcBase   = "https://data.dws.informatik.uni-mannheim.de/structureddata/"
	wdcLookup = "/quads/classspecific/JobPosting/JobPosting_lookup.csv"
	wdcYears  = 3 // releases tried back from the current year
)

// wdcCountries are the top-level domains taken.
var wdcCountries = map[string]bool{"de": true, "at": true, "ch": true}

// WebDataCommons implements discovery.SiteList.
type WebDataCommons struct {
	c    *Client
	base string
	now  func() time.Time
}

// NewWebDataCommons reads the public extraction.
func NewWebDataCommons(c *Client) *WebDataCommons {
	return &WebDataCommons{c: c, base: wdcBase, now: time.Now}
}

// WithBase points the reader at another host and clock (tests).
func (w *WebDataCommons) WithBase(base string, now func() time.Time) *WebDataCommons {
	w.base, w.now = base, now
	return w
}

var _ discovery.SiteList = (*WebDataCommons)(nil)

// Name implements discovery.SiteList.
func (w *WebDataCommons) Name() string { return "jobposting" }

// Release implements discovery.SiteList: the newest release whose JobPosting list is out. A release not out yet
// answers 403 or 404.
func (w *WebDataCommons) Release(ctx context.Context) (string, error) {
	year := w.now().Year()
	for y := year; y > year-wdcYears; y-- {
		r := strconv.Itoa(y) + "-12"
		_, _, err := w.c.GetRange(ctx, wdcSource, w.base+r+wdcLookup, 0, 0)
		if err == nil {
			return r, nil
		}
		var se *discovery.SourceError
		if !errors.As(err, &se) || (se.Code != "http_403" && se.Code != "http_404") {
			return "", err
		}
	}
	return "", &discovery.SourceError{Source: wdcSource, Code: "no_release"}
}

// Sites implements discovery.SiteList: the domains of the release under the taken top-level domains, in list order.
func (w *WebDataCommons) Sites(ctx context.Context, release string) ([]discovery.Site, error) {
	if y, ok := strings.CutSuffix(release, "-12"); !ok || len(y) != 4 || strings.Trim(y, "0123456789") != "" {
		return nil, &discovery.SourceError{Source: wdcSource, Code: "config"}
	}
	b, err := w.c.GetBytes(ctx, wdcSource, w.base+release+wdcLookup, nil, "text/csv")
	if err != nil {
		return nil, err
	}
	var out []discovery.Site
	seen := map[string]bool{}
	sc := bufio.NewScanner(bytes.NewReader(b))
	for sc.Scan() {
		f := strings.Split(sc.Text(), ",") // pld,tld,file_lookup
		if len(f) < 2 || !wdcCountries[strings.TrimSpace(f[1])] {
			continue
		}
		d := strings.ToLower(strings.TrimSpace(f[0]))
		if seen[d] || !hostName.MatchString(d) || !netguard.PublicURL("https://"+d+"/") {
			continue
		}
		seen[d] = true
		out = append(out, discovery.Site{Domain: d})
	}
	if err := sc.Err(); err != nil {
		return nil, &discovery.SourceError{Source: wdcSource, Code: "decode"}
	}
	if len(out) == 0 {
		return nil, &discovery.SourceError{Source: wdcSource, Code: "empty"}
	}
	return out, nil
}
