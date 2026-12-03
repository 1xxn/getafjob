package sources

import (
	"bytes"
	"context"
	"regexp"
	"strings"

	xhtml "golang.org/x/net/html"

	"github.com/1xxn/getafjob/internal/discovery"
)

// maxRexxJobs bounds the jobs of one portal.
const maxRexxJobs = 2000

// rexxJob is the path of a job page on a rexx portal ("/Backend-Engineer-mwd-de-j3808.html"): the number names
// the job.
var rexxJob = regexp.MustCompile(`^/[^/?#]+-([jf][0-9]{1,9})\.html$`)

// Rexx reads the job list of a rexx systems portal (#678): every job is a link with its title; descriptions come
// from the schema.org JobPosting of each job page (Details).
type Rexx struct {
	c             *Client
	slug, company string
}

// Name implements discovery.Source.
func (s *Rexx) Name() string { return "rexx:" + s.slug }

// Fetch implements discovery.Source.
func (s *Rexx) Fetch(ctx context.Context) (discovery.Batch, error) {
	host := s.slug + ".rexx-systems.com"
	b, err := s.c.GetBytes(ctx, s.Name(), "https://"+host+"/stellenangebote.html", nil, "text/html")
	if err != nil {
		return discovery.Batch{}, err
	}
	company := or(s.company, pretty(strings.TrimSuffix(s.slug, "-portal")))
	var out []discovery.Posting
	seen := map[string]bool{}
	z := xhtml.NewTokenizer(bytes.NewReader(b))
	var href string
	var title strings.Builder
	for {
		tt := z.Next()
		switch tt {
		case xhtml.ErrorToken:
			return discovery.Batch{Postings: out, Complete: len(out) < maxRexxJobs}, nil
		case xhtml.StartTagToken:
			if name, attrs := z.TagName(); string(name) == "a" && attrs {
				href, title = tagAttr(z, "href"), strings.Builder{}
			}
		case xhtml.TextToken:
			if href != "" {
				title.Write(z.Text())
			}
		case xhtml.EndTagToken:
			if name, _ := z.TagName(); string(name) != "a" || href == "" {
				continue
			}
			u, t := href, strings.Join(strings.Fields(title.String()), " ")
			href = ""
			path, ok := strings.CutPrefix(u, "https://"+host)
			if !ok {
				continue
			}
			path, _, _ = strings.Cut(path, "?") // drop the session id
			m := rexxJob.FindStringSubmatch(path)
			if m == nil || t == "" || len(t) > 300 || seen[m[1]] {
				continue
			}
			seen[m[1]] = true
			out = append(out, discovery.Posting{Source: s.Name(), ExternalID: m[1], Company: company, Title: t,
				URL: "https://" + host + path})
			if len(out) >= maxRexxJobs {
				return discovery.Batch{Postings: out}, nil
			}
		case xhtml.SelfClosingTagToken, xhtml.CommentToken, xhtml.DoctypeToken:
		}
	}
}

// Details implements discovery.Detailer: the job page's JobPosting adds description, place and date.
func (s *Rexx) Details(ctx context.Context, p *discovery.Posting) error {
	b, err := s.c.GetBytes(ctx, s.Name(), p.URL, nil, "text/html")
	if err != nil {
		return err
	}
	jobs := JobPostings(b)
	if len(jobs) == 0 {
		return &discovery.SourceError{Source: s.Name(), Code: "no_jobposting"}
	}
	title := p.Title
	jobs[0].fill(p, p.Company)
	p.Title = or(p.Title, title)
	return nil
}

// tagAttr returns the value of the named attribute of the current tag.
func tagAttr(z *xhtml.Tokenizer, name string) string {
	for {
		k, v, more := z.TagAttr()
		if string(k) == name {
			return string(v)
		}
		if !more {
			return ""
		}
	}
}
