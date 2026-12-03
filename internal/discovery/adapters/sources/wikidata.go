package sources

import (
	"context"
	"fmt"
	"net/url"
	"strings"
	"time"

	"golang.org/x/net/publicsuffix"

	"github.com/1xxn/getafjob/internal/discovery"
	"github.com/1xxn/getafjob/internal/platform/netguard"
)

// Wikidata (ADR 0038, #680): companies in Germany, Austria and Switzerland with an official website and no end
// date, read once a month from the public query service. The website's registrable domain is checked; the
// company's label names the boards found there. One query per country and kind of company keeps each well within
// the service's time limit.

const (
	wdSource   = "wikidata"
	wdEndpoint = "https://query.wikidata.org/sparql"
	wdQuery    = `SELECT ?site ?de ?en WHERE {
  ?item wdt:P31 wd:%s; wdt:P17 wd:%s; wdt:P856 ?site .
  FILTER NOT EXISTS { ?item wdt:P576 ?end }
  OPTIONAL { ?item rdfs:label ?de FILTER(LANG(?de) = "de") }
  OPTIONAL { ?item rdfs:label ?en FILTER(LANG(?en) = "en") }
}`
	maxCompanyName = 300
)

var (
	wdCountries = []string{"Q183", "Q40", "Q39"}                         // Germany, Austria, Switzerland
	wdKinds     = []string{"Q4830453", "Q6881511", "Q783794", "Q891723"} // business, enterprise, company, public company
)

// Wikidata implements discovery.SiteList.
type Wikidata struct {
	c        *Client
	endpoint string
	now      func() time.Time
}

// NewWikidata reads the public query service.
func NewWikidata(c *Client) *Wikidata { return &Wikidata{c: c, endpoint: wdEndpoint, now: time.Now} }

// WithBase points the reader at another endpoint and clock (tests).
func (w *Wikidata) WithBase(endpoint string, now func() time.Time) *Wikidata {
	w.endpoint, w.now = endpoint, now
	return w
}

var _ discovery.SiteList = (*Wikidata)(nil)

// Name implements discovery.SiteList.
func (w *Wikidata) Name() string { return "wikidata" }

// Release implements discovery.SiteList: the data changes all the time, so every month is a release.
func (w *Wikidata) Release(context.Context) (string, error) {
	return w.now().UTC().Format("2006-01"), nil
}

// Sites implements discovery.SiteList: one site per registrable domain, named by the first company that has it.
func (w *Wikidata) Sites(ctx context.Context, _ string) ([]discovery.Site, error) {
	var out []discovery.Site
	seen := map[string]bool{}
	for _, country := range wdCountries {
		for _, kind := range wdKinds {
			var res struct {
				Results struct {
					Bindings []struct {
						Site, De, En struct {
							Value string `json:"value"`
						}
					} `json:"bindings"`
				} `json:"results"`
			}
			q := url.Values{"query": {fmt.Sprintf(wdQuery, kind, country)}, "format": {"json"}}
			if err := w.c.GetJSON(ctx, wdSource, w.endpoint, q, nil, &res); err != nil {
				return nil, err
			}
			for _, b := range res.Results.Bindings {
				d := siteDomain(b.Site.Value)
				if d == "" || seen[d] {
					continue
				}
				seen[d] = true
				name := strings.TrimSpace(or(b.De.Value, b.En.Value))
				if len(name) > maxCompanyName {
					name = ""
				}
				out = append(out, discovery.Site{Domain: d, Company: name})
			}
		}
	}
	if len(out) == 0 {
		return nil, &discovery.SourceError{Source: wdSource, Code: "empty"}
	}
	return out, nil
}

// siteDomain is the registrable domain of a public website address, or "".
func siteDomain(raw string) string {
	u, err := url.Parse(strings.TrimSpace(raw))
	if err != nil || (u.Scheme != "https" && u.Scheme != "http") || !netguard.PublicURL(u.String()) {
		return ""
	}
	d, err := publicsuffix.EffectiveTLDPlusOne(strings.ToLower(u.Hostname()))
	if err != nil || !hostName.MatchString(d) {
		return ""
	}
	return d
}
