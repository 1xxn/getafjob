package sources

import (
	"context"
	"encoding/json"
	"net/http"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/1xxn/getafjob/internal/discovery"
	"github.com/1xxn/getafjob/internal/platform/vocab"
)

var (
	_ discovery.Source   = (*StepStone)(nil)
	_ discovery.Detailer = (*StepStone)(nil)
)

var (
	reStepStoneState     = regexp.MustCompile(`window\.__PRELOADED_STATE__\["app-unifiedResultlist"\]\s*=\s*`)
	stepStoneSiteCountry = map[string]string{"www.stepstone.de": "Germany", "www.stepstone.at": "Austria"}
)

// StepStone reads the public result lists of StepStone (Germany and Austria), which need no login (#675). Only the
// main results count; the related jobs StepStone appends are left out.
type StepStone struct {
	c        *Client
	Queries  []string
	Sites    []string // hosts: www.stepstone.de, www.stepstone.at
	MaxPages int      // 25 jobs a page
	Pause    time.Duration
	Budget   time.Duration // reading stops after it with what it has; 0: no limit
}

// NewStepStone returns the StepStone source.
func NewStepStone(c *Client, queries, sites []string) *StepStone {
	return &StepStone{c: c, Queries: queries, Sites: sites, MaxPages: 40, Pause: 1500 * time.Millisecond,
		Budget: PortalBudget}
}

// Name implements discovery.Source.
func (s *StepStone) Name() string { return "stepstone" }

// Fetch implements discovery.Source: every result page of every query and site, until the last page.
func (s *StepStone) Fetch(ctx context.Context) (discovery.Batch, error) {
	seen := map[string]int{}
	var out []discovery.Posting
	first := true
	deadline := budgetEnd(s.Budget)
	for _, site := range s.Sites {
		for _, q := range s.Queries {
			slug := stepStoneSlug(q)
			if slug == "" {
				continue
			}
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
				var vals url.Values
				if page > 1 {
					vals = url.Values{"page": {strconv.Itoa(page)}}
				}
				b, err := s.c.GetBytes(ctx, s.Name(), "https://"+site+"/jobs/"+slug, vals, "text/html")
				if Status(err) == http.StatusTooManyRequests && len(out) > 0 {
					return discovery.Batch{Postings: out}, nil // throttled: keep what we have
				}
				if err != nil {
					return discovery.Batch{}, err
				}
				if !reStepStoneState.Match(b) {
					// Every result page carries its state, also one without results: this is a check page. Reading it as
					// "no jobs" would hide that the source is down.
					if len(out) > 0 {
						return discovery.Batch{Postings: out}, nil
					}
					return discovery.Batch{}, &discovery.SourceError{Source: s.Name(), Code: BotCheck}
				}
				postings, pages := parseStepStone(b, s.Name(), stepStoneSiteCountry[site])
				for _, p := range postings {
					if i, dup := seen[p.ExternalID]; dup {
						out[i] = p
						continue
					}
					seen[p.ExternalID] = len(out)
					out = append(out, p)
				}
				if len(postings) == 0 || page >= pages {
					break
				}
			}
		}
	}
	return discovery.Batch{Postings: out}, nil // search results are capped
}

// Details implements discovery.Detailer: the job page's JobPosting gives the full description.
func (s *StepStone) Details(ctx context.Context, p *discovery.Posting) error {
	return portalDetails(ctx, s.c, s.Name(), p)
}

// stepStoneSlug is the path of a search: "Platform Engineer" becomes "platform-engineer".
func stepStoneSlug(q string) string {
	return strings.Join(strings.Fields(vocab.Normalize(q)), "-")
}

// stepStoneItem is a job of the result list StepStone embeds in the page.
type stepStoneItem struct {
	ID           int64  `json:"id"`
	Title        string `json:"title"`
	URL          string `json:"url"`
	CompanyName  string `json:"companyName"`
	Location     string `json:"location"`
	DatePosted   string `json:"datePosted"`
	TextSnippet  string `json:"textSnippet"`
	WorkFromHome any    `json:"workFromHome"`
	Section      string `json:"section"`
}

// parseStepStone reads the main results of one result page and the number of pages; country is added to the
// locations.
func parseStepStone(page []byte, src, country string) ([]discovery.Posting, int) {
	loc := reStepStoneState.FindIndex(page)
	if loc == nil {
		return nil, 0
	}
	var state struct {
		SearchResults struct {
			Items      []stepStoneItem `json:"items"`
			Pagination struct {
				PageCount int `json:"pageCount"`
			} `json:"unifiedPagination"`
		} `json:"searchResults"`
	}
	if json.NewDecoder(strings.NewReader(string(page[loc[1]:]))).Decode(&state) != nil {
		return nil, 0
	}
	var out []discovery.Posting
	for _, it := range state.SearchResults.Items {
		name, title := strings.TrimSpace(it.CompanyName), strings.TrimSpace(it.Title)
		if it.Section != "main" || it.ID == 0 || name == "" || title == "" {
			continue
		}
		jobURL := it.URL
		if u, err := url.Parse(it.URL); err == nil {
			u.RawQuery = "" // tracking parameters of the result list
			jobURL = u.String()
		}
		wp := portalWorkplace(title + " " + it.Location)
		if wp == discovery.WorkplaceUnknown && it.WorkFromHome != nil {
			wp = discovery.WorkplaceHybrid // "partly from home"
		}
		out = append(out, discovery.Posting{
			Source: src, ExternalID: strconv.FormatInt(it.ID, 10), Company: name, Title: title,
			Location: join(", ", strings.TrimSpace(it.Location), country), URL: jobURL, Posted: day(it.DatePosted), PostedAt: stamp(it.DatePosted),
			Description: strings.TrimSpace(it.TextSnippet), Workplace: wp,
		})
	}
	return out, state.SearchResults.Pagination.PageCount
}
