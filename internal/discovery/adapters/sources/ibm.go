package sources

import (
	"context"
	"net/url"
	"strings"

	"github.com/1xxn/getafjob/internal/discovery"
	"github.com/1xxn/getafjob/internal/platform/htmltext"
)

// IBM reads IBM's careers search, country by country (#768). It lists the jobs of IBM's companies too: a title
// prefixed "Confluent - " or "HashiCorp - " names its employer.
type IBM struct {
	c         *Client
	Countries []string
}

// NewIBM returns the IBM source for countries as the search names them, e.g. Germany.
func NewIBM(c *Client, countries ...string) *IBM { return &IBM{c: c, Countries: countries} }

// ibmPage is the size of one search page; ibmMax caps one country.
const (
	ibmPage = 100
	ibmMax  = 1000
)

// ibmCompanies are IBM companies whose jobs carry their name before the title.
var ibmCompanies = []string{"Confluent", "HashiCorp", "Red Hat"}

// Name implements discovery.Source.
func (s *IBM) Name() string { return "ibm" }

// Fetch implements discovery.Source.
func (s *IBM) Fetch(ctx context.Context) (discovery.Batch, error) {
	var out []discovery.Posting
	seen := map[string]bool{}
	complete := true
	for _, country := range s.Countries {
		for from := 0; from < ibmMax; from += ibmPage {
			body := map[string]any{"appId": "careers", "scopes": []string{"careers2"},
				"query":       map[string]any{"bool": map[string]any{"must": []any{}}},
				"post_filter": map[string]any{"bool": map[string]any{"must": []any{map[string]any{"term": map[string]any{"field_keyword_05": country}}}}},
				"size":        ibmPage, "from": from, "lang": "zz", "localeSelector": map[string]any{},
				"sm":      map[string]any{"query": "", "lang": "zz"},
				"_source": []string{"_id", "title", "url", "description", "field_keyword_19", "field_keyword_05"}}
			var data struct {
				Hits struct {
					Total struct {
						Value int `json:"value"`
					} `json:"total"`
					Hits []struct {
						ID     string `json:"_id"`
						Source struct {
							Title       string `json:"title"`
							URL         string `json:"url"`
							Description string `json:"description"`
							City        string `json:"field_keyword_19"`
							Country     string `json:"field_keyword_05"`
						} `json:"_source"`
					} `json:"hits"`
				} `json:"hits"`
			}
			if err := s.c.PostJSON(ctx, s.Name(), "https://www-api.ibm.com/search/api/v2", nil, body, &data); err != nil {
				return partial(out, err)
			}
			for _, h := range data.Hits.Hits {
				j := h.Source
				id := ibmJobID(j.URL)
				if id == "" || seen[id] || strings.TrimSpace(j.Title) == "" {
					continue
				}
				seen[id] = true
				company, title := ibmEmployer(strings.TrimSpace(j.Title))
				place := j.City
				if strings.EqualFold(place, "Multiple Cities") {
					place = ""
				}
				out = append(out, discovery.Posting{Source: s.Name(), ExternalID: id, Company: company, Title: title,
					Location: join(", ", place, j.Country), URL: "https://careers.ibm.com/careers/JobDetail?jobId=" + id,
					Description: htmltext.Text(j.Description)})
			}
			if len(data.Hits.Hits) < ibmPage || from+ibmPage >= data.Hits.Total.Value {
				break
			}
			if from+ibmPage >= ibmMax {
				complete = false
			}
		}
	}
	return discovery.Batch{Postings: out, Complete: complete}, nil
}

// ibmJobID reads the job id of a careers.ibm.com job link.
func ibmJobID(raw string) string {
	u, err := url.Parse(raw)
	if err != nil || u.Host != "careers.ibm.com" {
		return ""
	}
	id := u.Query().Get("jobId")
	for _, r := range id {
		if r < '0' || r > '9' {
			return ""
		}
	}
	return id
}

// ibmEmployer splits "Confluent - Senior Software Engineer" into its employer and title; other titles are IBM's.
func ibmEmployer(title string) (company, rest string) {
	for _, c := range ibmCompanies {
		if r, ok := strings.CutPrefix(title, c+" - "); ok && strings.TrimSpace(r) != "" {
			return c, strings.TrimSpace(r)
		}
	}
	return "IBM", title
}
