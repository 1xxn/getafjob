package sources

import (
	"context"
	"regexp"
	"strconv"

	"github.com/1xxn/getafjob/internal/discovery"
)

// maxCovetoPages bounds the list pages of one portal (25 jobs each).
const maxCovetoPages = 40

// covetoJob is a job page of a coveto portal ("https://k59791.coveto.de/job-backend-entwickler-w-m-d-koeln-1268.html").
var covetoJob = regexp.MustCompile(`^https://([a-z0-9-]{1,63})\.coveto\.de/job-[a-z0-9-]{1,300}-([0-9]{1,9})\.html$`)

// Coveto reads the job list of a coveto portal page by page (#678); the job pages' JobPostings add the rest (Details).
type Coveto struct {
	c             *Client
	slug, company string
}

// Name implements discovery.Source.
func (s *Coveto) Name() string { return "coveto:" + s.slug }

// Fetch implements discovery.Source.
func (s *Coveto) Fetch(ctx context.Context) (discovery.Batch, error) {
	list := "https://" + s.slug + ".coveto.de/public/jobs/"
	var out []discovery.Posting
	seen := map[string]bool{}
	for page := 1; page <= maxCovetoPages; page++ {
		u := list
		if page > 1 {
			u += "?page=" + strconv.Itoa(page)
		}
		b, err := s.c.GetBytes(ctx, s.Name(), u, nil, "text/html")
		if err != nil {
			return discovery.Batch{}, err
		}
		added := 0
		// The title link comes before the apply link of the same job.
		for _, l := range pageLinks(b) {
			m := covetoJob.FindStringSubmatch(l.href)
			if m == nil || m[1] != s.slug || l.text == "" || len(l.text) > 300 || seen[m[2]] {
				continue
			}
			seen[m[2]] = true
			added++
			out = append(out, discovery.Posting{Source: s.Name(), ExternalID: m[2], Company: s.company, Title: l.text,
				URL: l.href})
		}
		// A page past the last one lists nothing new.
		if added == 0 {
			return discovery.Batch{Postings: out, Complete: true}, nil
		}
	}
	return discovery.Batch{Postings: out}, nil
}

// Details implements discovery.Detailer: the job page's JobPosting adds employer, place, text and date.
func (s *Coveto) Details(ctx context.Context, p *discovery.Posting) error {
	return ldDetails(ctx, s.c, s.Name(), s.company, s.slug, p)
}

// ldDetails fills a posting from the first JobPosting of its page; the title from the list stays if the page has
// none, the company configured for the board wins over the page's.
func ldDetails(ctx context.Context, c *Client, source, company, slug string, p *discovery.Posting) error {
	b, err := c.GetBytes(ctx, source, p.URL, nil, "text/html")
	if err != nil {
		return err
	}
	jobs := JobPostings(b)
	if len(jobs) == 0 {
		return &discovery.SourceError{Source: source, Code: "no_jobposting"}
	}
	title := p.Title
	jobs[0].fill(p, company)
	p.Title = or(p.Title, title)
	p.Company = or(p.Company, pretty(slug))
	return nil
}
