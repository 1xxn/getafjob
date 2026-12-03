package sources

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/url"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/1xxn/getafjob/internal/discovery"
)

var (
	_ discovery.Source   = (*XING)(nil)
	_ discovery.Detailer = (*XING)(nil)
)

// xingPageSize is how many jobs one result page of the public XING search shows.
const xingPageSize = 20

var (
	reXINGCrate     = regexp.MustCompile(`<script id="runtime-config">window\.crate=([\s\S]*?)</script>`)
	reJSUndefined   = regexp.MustCompile(`:undefined([,}\]])`)
	xingCountryName = map[string]string{"Deutschland": "Germany", "Österreich": "Austria", "Schweiz": "Switzerland"}
)

// XING reads the public job search of xing.com, which needs no login (#675). Nearly every job carries the employer's
// own application link: the job becomes fillable, and board discovery learns the board behind it.
type XING struct {
	c         *Client
	Queries   []string
	Locations []string // search locations as XING names them: Deutschland, Österreich, Schweiz
	MaxPages  int      // XING serves up to 1000 results, 50 pages
	Pause     time.Duration
	Budget    time.Duration // reading stops after it with what it has; 0: no limit
}

// NewXING returns the XING source.
func NewXING(c *Client, queries, locations []string) *XING {
	return &XING{c: c, Queries: queries, Locations: locations, MaxPages: 50, Pause: 1500 * time.Millisecond,
		Budget: PortalBudget}
}

// Name implements discovery.Source.
func (s *XING) Name() string { return "xing" }

// Fetch implements discovery.Source: every result page of every query and location, until a page comes up short.
func (s *XING) Fetch(ctx context.Context) (discovery.Batch, error) {
	seen := map[string]int{}
	var out []discovery.Posting
	first := true
	deadline := budgetEnd(s.Budget)
	for _, loc := range s.Locations {
		for _, q := range s.Queries {
			for page := 1; page <= s.MaxPages; page++ {
				if overBudget(deadline) {
					return discovery.Batch{Postings: out}, nil
				}
				if !first {
					if err := s.c.sleep(ctx, s.Pause); err != nil {
						return discovery.Batch{}, err
					}
				}
				first = false
				vals := url.Values{"keywords": {q}, "location": {loc}}
				if page > 1 {
					vals.Set("page", strconv.Itoa(page))
				}
				b, err := s.c.GetBytes(ctx, s.Name(), "https://www.xing.com/jobs/search/ki", vals, "text/html")
				if Status(err) == http.StatusTooManyRequests && len(out) > 0 {
					return discovery.Batch{Postings: out}, nil // throttled: keep what we have
				}
				if err != nil {
					return discovery.Batch{}, err
				}
				postings := parseXING(b, s.Name(), xingCountryName[loc])
				for _, p := range postings {
					if i, dup := seen[p.ExternalID]; dup {
						out[i] = p
						continue
					}
					seen[p.ExternalID] = len(out)
					out = append(out, p)
				}
				if len(postings) < xingPageSize {
					break
				}
			}
		}
	}
	return discovery.Batch{Postings: out}, nil // search results are capped
}

// Details implements discovery.Detailer: the job page's JobPosting gives the full description.
func (s *XING) Details(ctx context.Context, p *discovery.Posting) error {
	return portalDetails(ctx, s.c, s.Name(), p)
}

// xingJob is a job in the Apollo cache that the search page embeds.
type xingJob struct {
	ID          string `json:"id"`
	Title       string `json:"title"`
	URL         string `json:"url"`
	RefreshedAt string `json:"refreshedAt"`
	Locations   []struct {
		City string `json:"city"`
	} `json:"locations"`
	CompanyInfo struct {
		Name string `json:"companyNameOverride"`
	} `json:"companyInfo"`
	Salary *struct {
		Currency string  `json:"currency"`
		Minimum  float64 `json:"minimum"`
		Maximum  float64 `json:"maximum"`
	} `json:"salary"`
	Application *struct {
		Type     string `json:"__typename"`
		ApplyURL string `json:"applyUrl"`
	} `json:"application"`
	Summary struct {
		Content struct {
			Responsibilities []string `json:"keyResponsibilities"`
		} `json:"content"`
	} `json:"summaryV2"`
}

// parseXING reads the jobs of one result page. The page states them in window.crate, a JavaScript object with an
// Apollo cache; its undefined values become null so it reads as JSON. country is added to the cities.
func parseXING(page []byte, src, country string) []discovery.Posting {
	m := reXINGCrate.FindSubmatch(page)
	if m == nil {
		return nil
	}
	raw := bytes.TrimRight(bytes.TrimSpace(m[1]), ";")
	raw = reJSUndefined.ReplaceAll(raw, []byte(":null$1"))
	var crate struct {
		ServerData struct {
			Apollo map[string]json.RawMessage `json:"APOLLO_STATE"`
		} `json:"serverData"`
	}
	if json.Unmarshal(raw, &crate) != nil {
		return nil
	}
	var out []discovery.Posting
	for key, v := range crate.ServerData.Apollo {
		if !strings.HasPrefix(key, "VisibleJob:") {
			continue
		}
		var j xingJob
		if json.Unmarshal(v, &j) != nil {
			continue
		}
		id, _, _ := strings.Cut(j.ID, ".")
		name := strings.TrimSpace(j.CompanyInfo.Name)
		if id == "" || name == "" || strings.TrimSpace(j.Title) == "" {
			continue
		}
		var cities []string
		for _, l := range j.Locations {
			if c := strings.TrimSpace(l.City); c != "" && !slices.Contains(cities, c) {
				cities = append(cities, c)
			}
		}
		p := discovery.Posting{
			Source: src, ExternalID: id, Company: name, Title: strings.TrimSpace(j.Title),
			Location: join(", ", strings.Join(cities, "; "), country), URL: or(j.URL, "https://www.xing.com/jobs/"+id),
			Posted: day(j.RefreshedAt), Description: strings.Join(j.Summary.Content.Responsibilities, "\n"),
			Workplace: portalWorkplace(j.Title),
		}
		if a := j.Application; a != nil && a.Type == "UrlApplication" && strings.HasPrefix(a.ApplyURL, "https://") {
			p.ApplyURL = a.ApplyURL // the employer's own form, outside XING
		}
		if sal := j.Salary; sal != nil && sal.Minimum > 0 {
			p.SalaryMin, p.SalaryMax, p.SalaryCurrency = int(sal.Minimum), int(sal.Maximum), sal.Currency
		}
		out = append(out, p)
	}
	slices.SortFunc(out, func(a, b discovery.Posting) int { return strings.Compare(a.ExternalID, b.ExternalID) })
	return out
}

// portalDetails fills a portal posting's description from the JobPosting markup of its own page; a page without
// one leaves the short text from the result list.
func portalDetails(ctx context.Context, c *Client, src string, p *discovery.Posting) error {
	b, err := c.GetBytes(ctx, src, p.URL, nil, "text/html")
	if err != nil {
		return err
	}
	jobs := JobPostings(b)
	if len(jobs) == 0 || strings.TrimSpace(jobs[0].Description) == "" {
		return &discovery.SourceError{Source: src, Code: "no_jobposting"}
	}
	p.Description = jobs[0].Description
	if p.Posted == "" {
		p.Posted = jobs[0].Posted
	}
	return nil
}
