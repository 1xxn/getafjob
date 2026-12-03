package sources

import (
	"context"
	"regexp"
	"strings"

	"github.com/1xxn/getafjob/internal/discovery"
)

// maxHeyrecruitJobs bounds the jobs of one career page.
const maxHeyrecruitJobs = 1000

// heyrecruitJob is a job link of a heyrecruit career page ("?page=job&id=137062&location=16530").
var heyrecruitJob = regexp.MustCompile(`^\?page=job&id=([0-9]{1,9})&location=([0-9]{1,9})$`)

// Heyrecruit reads the career page of a heyrecruit company (#678). Its job links carry no title, so the jobs come
// as stubs and the job pages' JobPostings fill them (Details).
type Heyrecruit struct {
	c             *Client
	slug, company string
}

// Name implements discovery.Source.
func (s *Heyrecruit) Name() string { return "heyrecruit:" + s.slug }

// Fetch implements discovery.Source.
func (s *Heyrecruit) Fetch(ctx context.Context) (discovery.Batch, error) {
	base := "https://" + s.slug + ".heyrecruit.de/"
	b, err := s.c.GetBytes(ctx, s.Name(), base, nil, "text/html")
	if err != nil {
		return discovery.Batch{}, err
	}
	var out []discovery.Posting
	seen := map[string]bool{}
	for _, l := range pageLinks(b) {
		href := strings.TrimPrefix(strings.TrimPrefix(l.href, base), "/")
		m := heyrecruitJob.FindStringSubmatch(href)
		// A job open in several places is listed once per place; the first stands for it.
		if m == nil || seen[m[1]] {
			continue
		}
		seen[m[1]] = true
		out = append(out, discovery.Posting{Source: s.Name(), ExternalID: m[1], Company: s.company, Stub: true,
			URL: base + href})
		if len(out) >= maxHeyrecruitJobs {
			return discovery.Batch{Postings: out}, nil
		}
	}
	return discovery.Batch{Postings: out, Complete: true}, nil
}

// Details implements discovery.Detailer.
func (s *Heyrecruit) Details(ctx context.Context, p *discovery.Posting) error {
	return ldDetails(ctx, s.c, s.Name(), s.company, s.slug, p)
}
