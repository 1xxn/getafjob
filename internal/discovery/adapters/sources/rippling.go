package sources

import (
	"context"
	"net/url"
	"strings"

	"github.com/1xxn/getafjob/internal/discovery"
	"github.com/1xxn/getafjob/internal/platform/htmltext"
)

// Rippling reads a job board on Rippling's applicant tracking system through its public board API (#768). The
// list names a job once per work location; the job's role description comes with Details.
type Rippling struct {
	c             *Client
	slug, company string
}

// Name implements discovery.Source.
func (s *Rippling) Name() string { return "rippling:" + s.slug }

func (s *Rippling) api() string {
	return "https://api.rippling.com/platform/api/ats/v1/board/" + url.PathEscape(s.slug) + "/jobs"
}

// Fetch implements discovery.Source.
func (s *Rippling) Fetch(ctx context.Context) (discovery.Batch, error) {
	var jobs []struct {
		UUID         string `json:"uuid"`
		Name         string `json:"name"`
		URL          string `json:"url"`
		WorkLocation struct {
			Label string `json:"label"`
		} `json:"workLocation"`
	}
	if err := s.c.GetJSON(ctx, s.Name(), s.api(), nil, english, &jobs); err != nil {
		return discovery.Batch{}, err
	}
	at := map[string]int{}
	var out []discovery.Posting
	for _, j := range jobs {
		if j.UUID == "" || strings.TrimSpace(j.Name) == "" {
			continue
		}
		loc := strings.TrimSpace(j.WorkLocation.Label)
		if i, ok := at[j.UUID]; ok {
			if loc != "" && !strings.Contains("; "+out[i].Location+";", "; "+loc+";") {
				out[i].Location = join("; ", out[i].Location, loc)
			}
			continue
		}
		u := j.URL
		if !strings.HasPrefix(u, "https://") {
			u = "https://ats.rippling.com/" + url.PathEscape(s.slug) + "/jobs/" + url.PathEscape(j.UUID)
		}
		at[j.UUID] = len(out)
		out = append(out, discovery.Posting{Source: s.Name(), ExternalID: j.UUID, Company: s.company,
			Title: strings.TrimSpace(j.Name), Location: loc, URL: u})
	}
	return discovery.Batch{Postings: out, Complete: true}, nil
}

// Details implements discovery.Detailer.
func (s *Rippling) Details(ctx context.Context, p *discovery.Posting) error {
	var data struct {
		Description struct {
			Role    string `json:"role"`
			Company string `json:"company"`
		} `json:"description"`
		CreatedOn string `json:"createdOn"`
	}
	if err := s.c.GetJSON(ctx, s.Name(), s.api()+"/"+url.PathEscape(p.ExternalID), nil, english, &data); err != nil {
		return err
	}
	p.Description = join("\n\n", htmltext.Text(data.Description.Role), htmltext.Text(data.Description.Company))
	p.Posted = or(p.Posted, day(data.CreatedOn))
	return nil
}
