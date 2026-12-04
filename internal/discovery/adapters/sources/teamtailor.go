package sources

import (
	"bytes"
	"context"
	"encoding/json"
	"strings"

	"github.com/1xxn/getafjob/internal/discovery"
)

// maxTeamtailorPages bounds the pages of one feed.
const maxTeamtailorPages = 20

// Teamtailor reads the JSON Feed of a Teamtailor career site (#678): every job comes with its schema.org
// JobPosting, so no job page is loaded.
type Teamtailor struct {
	c             *Client
	slug, company string
}

// Name implements discovery.Source.
func (s *Teamtailor) Name() string { return "teamtailor:" + s.slug }

// Fetch implements discovery.Source.
func (s *Teamtailor) Fetch(ctx context.Context) (discovery.Batch, error) {
	base := "https://" + s.slug + ".teamtailor.com/"
	next := base + "jobs.json"
	var out []discovery.Posting
	for range maxTeamtailorPages {
		var feed struct {
			Title   string `json:"title"`
			NextURL string `json:"next_url"`
			Items   []struct {
				ID        string          `json:"id"`
				Title     string          `json:"title"`
				URL       string          `json:"url"`
				Published string          `json:"date_published"`
				Posting   json.RawMessage `json:"_jobposting"`
			} `json:"items"`
		}
		if err := s.c.GetJSON(ctx, s.Name(), next, nil, nil, &feed); err != nil {
			return discovery.Batch{}, err
		}
		company := boardCompany(s.company, strings.TrimSpace(feed.Title), s.slug, pretty(s.slug))
		for _, it := range feed.Items {
			p := discovery.Posting{Source: s.Name(), ExternalID: it.ID, Company: company, Title: strings.TrimSpace(it.Title),
				URL: it.URL, Posted: day(it.Published), PostedAt: stamp(it.Published)}
			var m map[string]any
			dec := json.NewDecoder(bytes.NewReader(it.Posting))
			dec.UseNumber()
			if dec.Decode(&m) == nil {
				if j, ok := jobPosting(m); ok {
					j.fill(&p, company)
				}
			}
			out = append(out, p)
		}
		// Only pages of the same site are followed.
		if next = feed.NextURL; next == "" || !strings.HasPrefix(next, base) {
			return discovery.Batch{Postings: out, Complete: next == ""}, nil
		}
	}
	return discovery.Batch{Postings: out}, nil
}
