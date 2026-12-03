package sources

import (
	"bytes"
	"context"
	"html"
	"regexp"
	"strconv"
	"strings"

	"github.com/1xxn/getafjob/internal/discovery"
	"github.com/1xxn/getafjob/internal/platform/htmltext"
)

// maxUmantisPages bounds the list pages of one portal (10 to 50 jobs each).
const maxUmantisPages = 100

var (
	// umantisJob is the path of a job page ("/Vacancies/2875/Description/1").
	umantisJob = regexp.MustCompile(`^/Vacancies/([0-9]{1,9})/Description/[0-9]{1,3}$`)
	// umantisPaging names the paging parameter of the job table ("?tc66856=p2").
	umantisPaging = regexp.MustCompile(`data-pagination-next-href="\?(tc[0-9]{1,9})=p`)
	// umantisTenant is the host label of a portal.
	umantisTenant = regexp.MustCompile(`^recruitingapp-[0-9]{1,6}$`)
	pageTitle     = regexp.MustCompile(`(?is)<title[^>]*>([^<]{1,300})</title>`)
)

// Umantis reads the job list of a Haufe umantis portal page by page (#678). Job pages are templates of each company
// without structured data, so their text becomes the description (Details).
type Umantis struct {
	c             *Client
	slug, company string
}

// Name implements discovery.Source.
func (s *Umantis) Name() string { return "umantis:" + s.slug }

// Fetch implements discovery.Source.
func (s *Umantis) Fetch(ctx context.Context) (discovery.Batch, error) {
	base := "https://" + s.slug + ".de.umantis.com"
	list := base + "/Jobs/1?lang=ger" // without the language the portal redirects to set a session cookie
	b, err := s.c.GetBytes(ctx, s.Name(), list, nil, "text/html")
	if err != nil {
		return discovery.Batch{}, err
	}
	// The page title is "<company> Stellen".
	var title string
	if m := pageTitle.FindSubmatch(b); m != nil {
		title = strings.Join(strings.Fields(html.UnescapeString(string(m[1]))), " ")
		title = strings.TrimSpace(strings.TrimSuffix(title, "Stellen"))
	}
	company := boardCompany(s.company, title, s.slug, pretty(s.slug))
	var paging string
	if m := umantisPaging.FindSubmatch(b); m != nil {
		paging = string(m[1])
	}
	var out []discovery.Posting
	seen := map[string]bool{}
	for page := 1; ; page++ {
		added := 0
		for _, l := range pageLinks(b) {
			m := umantisJob.FindStringSubmatch(l.href)
			if m == nil || l.text == "" || len(l.text) > 300 || seen[m[1]] {
				continue
			}
			seen[m[1]] = true
			added++
			out = append(out, discovery.Posting{Source: s.Name(), ExternalID: m[1], Company: company, Title: l.text,
				URL: base + l.href})
		}
		// The last page still links a next one, which lists nothing new.
		if added == 0 || paging == "" {
			return discovery.Batch{Postings: out, Complete: true}, nil
		}
		if page == maxUmantisPages {
			return discovery.Batch{Postings: out}, nil
		}
		if b, err = s.c.GetBytes(ctx, s.Name(), list+"&"+paging+"=p"+strconv.Itoa(page+1), nil, "text/html"); err != nil {
			return discovery.Batch{}, err
		}
	}
}

// Details implements discovery.Detailer: a JobPosting if the page has one, else the text of the page.
func (s *Umantis) Details(ctx context.Context, p *discovery.Posting) error {
	b, err := s.c.GetBytes(ctx, s.Name(), p.URL, nil, "text/html")
	if err != nil {
		return err
	}
	if jobs := JobPostings(b); len(jobs) > 0 {
		title := p.Title
		jobs[0].fill(p, p.Company)
		p.Title = or(p.Title, title)
		return nil
	}
	if i := bytes.Index(bytes.ToLower(b), []byte("<body")); i >= 0 {
		b = b[i:]
	}
	if p.Description = htmltext.Text(string(b)); p.Description == "" {
		return &discovery.SourceError{Source: s.Name(), Code: "no_description"}
	}
	return nil
}
