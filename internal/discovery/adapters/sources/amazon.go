package sources

import (
	"context"
	"encoding/json"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/1xxn/getafjob/internal/discovery"
	"github.com/1xxn/getafjob/internal/platform/htmltext"
)

// Amazon searches amazon.jobs (Amazon and AWS): every IT job category in each country, and the users' titles for
// jobs filed elsewhere (#768).
type Amazon struct {
	c          *Client
	Queries    []string
	Countries  []string // ISO 3166 alpha-3 as amazon.jobs uses it, e.g. DEU
	Categories []string // amazon.jobs job categories read in full
	// MaxPerQuery caps the results of one search; more make the source incomplete.
	MaxPerQuery int
}

// AmazonITCategories are the amazon.jobs categories of IT jobs.
var AmazonITCategories = []string{"software-development", "systems-quality-security-engineering", "solutions-architect",
	"operations-it-support-engineering", "data-science", "machine-learning-science", "database-administration",
	"hardware-development", "research-science"}

// NewAmazon returns the amazon.jobs source for the IT categories and queries in countries.
func NewAmazon(c *Client, queries []string, countries ...string) *Amazon {
	return &Amazon{c: c, Queries: queries, Countries: countries, Categories: AmazonITCategories, MaxPerQuery: 500}
}

// amazonSearch is one search of amazon.jobs: a category or a query, in a country.
type amazonSearch struct{ category, query, country string }

// Name implements discovery.Source.
func (s *Amazon) Name() string { return "amazon" }

// Fetch implements discovery.Source.
func (s *Amazon) Fetch(ctx context.Context) (discovery.Batch, error) {
	seen := map[string]bool{}
	var out []discovery.Posting
	var searches []amazonSearch
	countries := s.Countries
	if len(countries) == 0 {
		countries = []string{""}
	}
	for _, cc := range countries {
		for _, c := range s.Categories {
			searches = append(searches, amazonSearch{category: c, country: cc})
		}
		for _, q := range s.Queries {
			searches = append(searches, amazonSearch{query: q, country: cc})
		}
	}
	for _, q := range searches {
		offset := 0
		for {
			var data struct {
				Hits json.Number `json:"hits"`
				Jobs []struct {
					ICIMS       string `json:"id_icims"`
					ID          string `json:"id"`
					Company     string `json:"company_name"`
					Title       string `json:"title"`
					Normalized  string `json:"normalized_location"`
					Location    string `json:"location"`
					City        string `json:"city"`
					Path        string `json:"job_path"`
					Description string `json:"description"`
					Basic       string `json:"basic_qualifications"`
					Preferred   string `json:"preferred_qualifications"`
					PostedDate  string `json:"posted_date"`
					URLNextStep string `json:"url_next_step"`
				} `json:"jobs"`
			}
			params := url.Values{"result_limit": {"100"}, "offset": {strconv.Itoa(offset)}, "sort": {"recent"}}
			if q.query != "" {
				params.Set("base_query", q.query)
			}
			if q.category != "" {
				params.Set("category[]", q.category)
			}
			if q.country != "" {
				params.Set("normalized_country_code[]", q.country)
			}
			if err := s.c.GetJSON(ctx, s.Name(), "https://www.amazon.jobs/en/search.json", params, nil, &data); err != nil {
				return discovery.Batch{}, err
			}
			for _, j := range data.Jobs {
				ext := or(j.ICIMS, j.ID)
				if ext == "" || seen[ext] {
					continue
				}
				seen[ext] = true
				path := j.Path
				if !strings.HasPrefix(path, "/") {
					path = "/en/jobs/" + url.PathEscape(ext)
				}
				company := "Amazon"
				if c := strings.ToLower(j.Company + " " + j.Title); strings.Contains(c, "aws") || strings.Contains(c, "web services") {
					company = "AWS"
				}
				out = append(out, discovery.Posting{
					Source: s.Name(), ExternalID: ext, Company: company, Title: strings.TrimSpace(j.Title),
					Location: or(j.Normalized, or(j.Location, j.City)), URL: "https://www.amazon.jobs" + path,
					ApplyURL:    j.URLNextStep,
					Description: join("\n\n", htmltext.Text(j.Description), htmltext.Text(j.Basic), htmltext.Text(j.Preferred)),
					Posted:      amazonDay(j.PostedDate),
				})
			}
			offset += len(data.Jobs)
			hits, _ := strconv.Atoi(data.Hits.String())
			if len(data.Jobs) == 0 || offset >= hits {
				break
			}
			if offset >= s.MaxPerQuery {
				break
			}
		}
	}
	// Searches list only what they match, so a missing job is not a closed one.
	return discovery.Batch{Postings: out}, nil
}

// amazonDay reads "November 3, 2026".
func amazonDay(s string) string {
	t, err := time.Parse("January 2, 2006", strings.TrimSpace(s))
	if err != nil {
		return day(s)
	}
	return t.Format(time.DateOnly)
}
