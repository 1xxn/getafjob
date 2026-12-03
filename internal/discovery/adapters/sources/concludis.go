package sources

import (
	"context"
	"regexp"

	"github.com/1xxn/getafjob/internal/discovery"
)

// maxConcludisJobs bounds the jobs of one list.
const maxConcludisJobs = 2000

// concludisJob is a job link of a concludis list
// ("https://acme.concludis.de/prj/shw/<32 hex digits>_0/6912/Automation_und_IT_Expert.htm"). Some lists write their
// links into scripts, so the page is searched as text.
var concludisJob = regexp.MustCompile(`https?://([a-z0-9-]{1,63})\.concludis\.de/prj/shw/([0-9a-f]{32}_0)/([0-9]{1,9})/([A-Za-z0-9_.-]{1,200})\.htm`)

// Concludis reads the full list of open positions of a concludis portal (#678). The list only names the jobs (its
// links carry the title without umlauts), so they come as stubs and the job pages' JobPostings fill them (Details).
type Concludis struct {
	c             *Client
	slug, company string
}

// Name implements discovery.Source.
func (s *Concludis) Name() string { return "concludis:" + s.slug }

// Fetch implements discovery.Source.
func (s *Concludis) Fetch(ctx context.Context) (discovery.Batch, error) {
	host := s.slug + ".concludis.de"
	// The list name is the same for every portal.
	b, err := s.c.GetBytes(ctx, s.Name(), "https://"+host+"/prj/lst/a181a603769c1f98ad927e7367c7aa51/GesamtlisteOffenePositionen.htm",
		nil, "text/html")
	if err != nil {
		return discovery.Batch{}, err
	}
	var out []discovery.Posting
	seen := map[string]bool{}
	for _, m := range concludisJob.FindAllSubmatch(b, -1) {
		id := string(m[3])
		if string(m[1]) != s.slug || seen[id] {
			continue
		}
		seen[id] = true
		out = append(out, discovery.Posting{Source: s.Name(), ExternalID: id, Company: s.company, Stub: true,
			URL: "https://" + host + "/prj/shw/" + string(m[2]) + "/" + id + "/" + string(m[4]) + ".htm"})
		if len(out) >= maxConcludisJobs {
			return discovery.Batch{Postings: out}, nil
		}
	}
	return discovery.Batch{Postings: out, Complete: true}, nil
}

// Details implements discovery.Detailer: the job page's JobPosting names title, employer, place and text.
func (s *Concludis) Details(ctx context.Context, p *discovery.Posting) error {
	return ldDetails(ctx, s.c, s.Name(), s.company, s.slug, p)
}
