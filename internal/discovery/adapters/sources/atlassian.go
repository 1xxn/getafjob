package sources

import (
	"bytes"
	"context"
	"encoding/json"
	"net/url"
	"strings"

	"github.com/1xxn/getafjob/internal/discovery"
)

// Atlassian reads Atlassian's careers page, which embeds every open job as JSON: id, title, locations, category
// and the application link on its iCIMS portals (#768). The list is complete; it carries no description.
type Atlassian struct{ c *Client }

// NewAtlassian returns the Atlassian source.
func NewAtlassian(c *Client) *Atlassian { return &Atlassian{c: c} }

const atlassianJobs = "https://www.atlassian.com/company/careers/all-jobs"

// atlassianGallery marks the embedded job list.
var atlassianGallery = []byte(`"careersGallery","parameters":{"data":{"type":"json","value":`)

// Name implements discovery.Source.
func (s *Atlassian) Name() string { return "atlassian" }

// Fetch implements discovery.Source.
func (s *Atlassian) Fetch(ctx context.Context) (discovery.Batch, error) {
	page, err := s.c.GetBytes(ctx, s.Name(), atlassianJobs, nil, "text/html")
	if err != nil {
		return discovery.Batch{}, err
	}
	i := bytes.Index(page, atlassianGallery)
	if i < 0 {
		return discovery.Batch{}, &discovery.SourceError{Source: s.Name(), Code: "decode"}
	}
	var jobs []struct {
		Fields struct {
			ID        string   `json:"id"`
			Title     string   `json:"title"`
			Locations []string `json:"locations"`
			Category  string   `json:"category"`
			ApplyURL  string   `json:"applyUrl"`
		} `json:"fields"`
	}
	if err := json.NewDecoder(bytes.NewReader(page[i+len(atlassianGallery):])).Decode(&jobs); err != nil {
		return discovery.Batch{}, &discovery.SourceError{Source: s.Name(), Code: "decode"}
	}
	out := make([]discovery.Posting, 0, len(jobs))
	for _, j := range jobs {
		f := j.Fields
		if f.ID == "" || strings.TrimSpace(f.Title) == "" {
			continue
		}
		locs := make([]string, 0, len(f.Locations))
		for _, l := range f.Locations {
			locs = append(locs, strings.Join(strings.Fields(l), " "))
		}
		apply := ""
		if strings.HasPrefix(f.ApplyURL, "https://") {
			apply = f.ApplyURL
		}
		out = append(out, discovery.Posting{
			Source: s.Name(), ExternalID: f.ID, Company: "Atlassian", Title: strings.TrimSpace(f.Title),
			Location: join("; ", locs...), URL: "https://www.atlassian.com/company/careers/details/" + url.PathEscape(f.ID),
			ApplyURL: apply,
		})
	}
	return discovery.Batch{Postings: out, Complete: len(out) > 0}, nil
}
