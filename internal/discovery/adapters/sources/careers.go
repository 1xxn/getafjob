package sources

import (
	"bytes"
	"context"
	"encoding/xml"
	"net/url"
	"regexp"
	"strings"

	xhtml "golang.org/x/net/html"

	"github.com/1xxn/getafjob/internal/discovery"
	"github.com/1xxn/getafjob/internal/platform/netguard"
)

// Career sites without an applicant tracking system API: a sitemap that lists job pages, or a careers page with
// schema.org JobPostings. Both read JSON-LD, never guess from page text.

// maxSitemapURLs caps the job URLs of one sitemap.
const maxSitemapURLs = 20000

// Sitemap lists the job pages of a sitemap as stubs; Details reads each new page's JobPosting.
type Sitemap struct {
	c                     *Client
	name, company, rawURL string
	pattern               *regexp.Regexp // job URLs; the first group, if any, is the job ID
	complete              bool
	// employers: a job platform's sitemap (BITE, #678); every job page names its own employer.
	employers bool
}

// employer is the company a job of the sitemap is filed under before its page is read.
func (s *Sitemap) employer() string {
	if s.employers {
		return ""
	}
	return s.company
}

// Name implements discovery.Source.
func (s *Sitemap) Name() string { return "sitemap:" + s.name }

// Fetch implements discovery.Source.
func (s *Sitemap) Fetch(ctx context.Context) (discovery.Batch, error) {
	base, err := url.Parse(s.rawURL)
	if err != nil {
		return discovery.Batch{}, &discovery.SourceError{Source: s.Name(), Code: "config"}
	}
	locs, err := s.locs(ctx, s.rawURL, 0)
	if err != nil {
		return discovery.Batch{}, err
	}
	seen := map[string]bool{}
	var out []discovery.Posting
	for _, loc := range locs {
		u, err := url.Parse(loc)
		if err != nil || u.Scheme != "https" || u.Host != base.Host || !netguard.PublicURL(loc) {
			continue // job pages stay on the site of the sitemap
		}
		m := s.pattern.FindStringSubmatch(loc)
		if m == nil {
			continue
		}
		id := loc
		if len(m) > 1 && m[1] != "" {
			id = m[1]
		}
		if seen[id] {
			continue
		}
		seen[id] = true
		out = append(out, discovery.Posting{Source: s.Name(), ExternalID: id, Company: s.employer(), URL: loc, Stub: true})
		if len(out) >= maxSitemapURLs {
			return discovery.Batch{Postings: out}, nil
		}
	}
	return discovery.Batch{Postings: out, Complete: s.complete}, nil
}

// locs reads a sitemap or a sitemap index (one level deep, children on the same host).
func (s *Sitemap) locs(ctx context.Context, raw string, depth int) ([]string, error) {
	b, err := s.c.GetBytes(ctx, s.Name(), raw, nil, "application/xml")
	if err != nil {
		return nil, err
	}
	var doc struct {
		XMLName  xml.Name
		URLs     []string `xml:"url>loc"`
		Sitemaps []string `xml:"sitemap>loc"`
	}
	if err := xml.Unmarshal(b, &doc); err != nil {
		return nil, &discovery.SourceError{Source: s.Name(), Code: "decode"}
	}
	out := doc.URLs
	if depth > 0 {
		return out, nil
	}
	parent, _ := url.Parse(raw)
	for i, child := range doc.Sitemaps {
		cu, err := url.Parse(strings.TrimSpace(child))
		if i >= 50 || err != nil || cu.Host != parent.Host {
			continue
		}
		more, err := s.locs(ctx, cu.String(), depth+1)
		if err != nil {
			return nil, err
		}
		out = append(out, more...)
		if len(out) >= maxSitemapURLs {
			break
		}
	}
	return out, nil
}

// Details implements discovery.Detailer: the job page's JobPosting fills the stub.
func (s *Sitemap) Details(ctx context.Context, p *discovery.Posting) error {
	b, err := s.c.GetBytes(ctx, s.Name(), p.URL, nil, "text/html")
	if err != nil {
		return err
	}
	return pageDetails(b, s.Name(), s.employers, s.employer(), p)
}

// pageDetails fills a stub from the first JobPosting of its page; the stub's title stays when the page has none.
// With employers, a job must name its employer.
func pageDetails(page []byte, source string, employers bool, company string, p *discovery.Posting) error {
	jobs := JobPostings(page)
	if len(jobs) == 0 || (employers && jobs[0].Company == "") {
		return &discovery.SourceError{Source: source, Code: "no_jobposting"}
	}
	title := p.Title
	jobs[0].fill(p, company)
	p.Title = or(p.Title, title)
	return nil
}

// CareersPage reads the JobPostings embedded in one careers page and, with a pattern, the links to job pages that
// carry their own JobPosting (#680).
type CareersPage struct {
	c                     *Client
	name, company, rawURL string
	pattern               *regexp.Regexp // job page links; nil: only the page's own JobPostings
	// employers: a job's own employer comes first (pages found on websites may belong to a job board or an
	// agency); company stands in for jobs that name none.
	employers bool
}

// employer is the company a job of the page is filed under.
func (s *CareersPage) employer() string {
	if s.employers {
		return ""
	}
	return s.company
}

// Name implements discovery.Source.
func (s *CareersPage) Name() string { return "careers:" + s.name }

// Fetch implements discovery.Source.
func (s *CareersPage) Fetch(ctx context.Context) (discovery.Batch, error) {
	b, err := s.c.GetBytes(ctx, s.Name(), s.rawURL, nil, "text/html")
	if err != nil {
		return discovery.Batch{}, err
	}
	var out []discovery.Posting
	seen := map[string]bool{}
	for _, j := range JobPostings(b) {
		if !strings.HasPrefix(j.URL, "https://") || !netguard.PublicURL(j.URL) {
			continue
		}
		p := discovery.Posting{Source: s.Name(), ExternalID: or(j.ID, j.URL), URL: j.URL}
		j.fill(&p, s.employer())
		p.Company = or(p.Company, s.company)
		seen[j.URL] = true
		out = append(out, p)
	}
	if s.pattern != nil {
		base, err := url.Parse(s.rawURL)
		if err != nil {
			return discovery.Batch{}, &discovery.SourceError{Source: s.Name(), Code: "config"}
		}
		for _, l := range pageLinks(b) {
			u := sameSiteLink(base, l.href)
			if u == "" || seen[u] || !s.pattern.MatchString(u) || fileExt.MatchString(u) || len(out) >= maxSitemapURLs {
				continue
			}
			seen[u] = true
			out = append(out, discovery.Posting{Source: s.Name(), ExternalID: u, URL: u, Title: l.text,
				Company: s.employer(), Stub: true})
		}
	}
	// A page may show only some jobs (paging, filters), so missing ones are not closed at once.
	return discovery.Batch{Postings: out}, nil
}

// careersLinks is a CareersPage with a pattern: the stubs of its job links get their details from their pages.
type careersLinks struct{ *CareersPage }

// Details implements discovery.Detailer: a linked job page's JobPosting fills the stub.
func (s careersLinks) Details(ctx context.Context, p *discovery.Posting) error {
	b, err := s.c.GetBytes(ctx, s.Name(), p.URL, nil, "text/html")
	if err != nil {
		return err
	}
	if err := pageDetails(b, s.Name(), false, s.employer(), p); err != nil {
		return err
	}
	p.Company = or(p.Company, s.company)
	return nil
}

// sameSiteLink resolves href against base and returns it if it is an https address on the host of base, without
// its fragment; otherwise "".
func sameSiteLink(base *url.URL, href string) string {
	href = strings.TrimSpace(href)
	if href == "" || strings.HasPrefix(href, "#") || len(href) > 2048 {
		return ""
	}
	u, err := base.Parse(href)
	if err != nil || u.Scheme != "https" || !strings.EqualFold(u.Host, base.Host) || u.User != nil {
		return ""
	}
	u.Fragment, u.RawFragment = "", ""
	s := u.String()
	if !netguard.PublicURL(s) {
		return ""
	}
	return s
}

// ATS detection: links and scripts on careers pages and the apply links of job boards name the system and the
// board of a company.

var (
	slugPath = func(host string) *regexp.Regexp {
		return regexp.MustCompile(`^https?://` + regexp.QuoteMeta(host) + `/([A-Za-z0-9][A-Za-z0-9._-]*)`)
	}
	atsByPath = []struct {
		ats string
		rx  *regexp.Regexp
	}{
		{"greenhouse", slugPath("boards.greenhouse.io")},
		{"greenhouse", slugPath("job-boards.greenhouse.io")},
		{"greenhouse", slugPath("job-boards.eu.greenhouse.io")},
		{"greenhouse", slugPath("boards.eu.greenhouse.io")},
		{"greenhouse", regexp.MustCompile(`^https?://boards-api\.greenhouse\.io/v1/boards/([A-Za-z0-9._-]+)`)},
		{"ashby", slugPath("jobs.ashbyhq.com")},
		{"ashby", regexp.MustCompile(`^https?://api\.ashbyhq\.com/posting-api/job-board/([A-Za-z0-9._-]+)`)},
		{"lever", slugPath("jobs.lever.co")},
		{"lever", slugPath("jobs.eu.lever.co")},
		{"smartrecruiters", slugPath("jobs.smartrecruiters.com")},
		{"smartrecruiters", slugPath("careers.smartrecruiters.com")},
		{"workable", slugPath("apply.workable.com")},
		{"join", regexp.MustCompile(`^https?://join\.com/companies/([a-z0-9](?:[a-z0-9-]*[a-z0-9])?)(?:[/?#]|$)`)},
	}
	atsByHost = []struct {
		ats string
		rx  *regexp.Regexp
	}{
		{"personio", regexp.MustCompile(`^https?://([a-z0-9-]+)\.jobs\.personio\.(?:de|com)(?:[/?#]|$)`)},
		{"recruitee", regexp.MustCompile(`^https?://([a-z0-9-]+)\.recruitee\.com(?:[/?#]|$)`)},
		{"softgarden", regexp.MustCompile(`^https?://([a-z0-9-]+)\.softgarden\.io(?:[/?#]|$)`)},
		{"teamtailor", regexp.MustCompile(`^https?://([a-z0-9-]+)\.teamtailor\.com(?:[/?#]|$)`)},
		{"rexx", regexp.MustCompile(`^https?://([a-z0-9-]+-portal)\.rexx-systems\.com(?:[/?#]|$)`)},
		{"umantis", regexp.MustCompile(`^https?://(recruitingapp-[0-9]{1,6})\.de\.umantis\.com(?:[/?#]|$)`)},
		{"dvinci", regexp.MustCompile(`^https?://([a-z0-9-]+)\.dvinci-hr\.com(?:[/?#]|$)`)},
		{"concludis", regexp.MustCompile(`^https?://([a-z0-9-]+)\.concludis\.de(?:[/?#]|$)`)},
		{"coveto", regexp.MustCompile(`^https?://([a-z0-9-]+)\.coveto\.de(?:[/?#]|$)`)},
		{"heyrecruit", regexp.MustCompile(`^https?://([a-z0-9-]+)\.heyrecruit\.de(?:[/?#]|$)`)},
		{"onlyfy", regexp.MustCompile(`^https?://([a-z0-9-]+)\.onlyfy\.jobs(?:[/?#]|$)`)},
	}
	workdayURL  = regexp.MustCompile(`^https?://([a-z0-9-]+)\.(wd[0-9]{1,3}\.myworkday(?:jobs|site)\.com)/(?:[a-z]{2}-[A-Z]{2}/)?([A-Za-z0-9_-]+)`)
	greenhouseQ = regexp.MustCompile(`^https?://(?:job-)?boards(?:\.eu)?\.greenhouse\.io/embed/job_board(?:/js)?\?(?:.*&)?for=([A-Za-z0-9._-]+)`)
	urlInText   = regexp.MustCompile(`https?://(?:[A-Za-z0-9.-]+\.(?:greenhouse\.io|ashbyhq\.com|lever\.co|smartrecruiters\.com|workable\.com|personio\.(?:de|com)|recruitee\.com|softgarden\.io|teamtailor\.com|rexx-systems\.com|de\.umantis\.com|dvinci-hr\.com|concludis\.de|coveto\.de|heyrecruit\.de|onlyfy\.jobs|myworkdayjobs\.com|myworkdaysite\.com)|join\.com/companies/)[^\s"'<>\\)]*`)
	// notTenants are host labels of the systems themselves, not of a company.
	notTenants = map[string]bool{"www": true, "api": true, "app": true, "support": true, "status": true, "docs": true,
		"help": true, "developer": true, "partner": true, "partners": true, "assets": true, "cdn": true, "tt": true,
		"integrations": true, "certificate": true}
	notSlugs = map[string]bool{"embed": true, "api": true, "j": true, "jobs": true, "v1": true, "static": true, "assets": true}
)

// BoardFromURL names the board a link belongs to, if it points into a supported system.
func BoardFromURL(raw string) (Board, bool) {
	raw = strings.TrimSpace(raw)
	if m := greenhouseQ.FindStringSubmatch(raw); m != nil {
		return checked(Board{ATS: "greenhouse", Slug: m[1]})
	}
	if m := workdayURL.FindStringSubmatch(raw); m != nil && m[3] != "wday" {
		return checked(Board{ATS: "workday", Slug: m[1],
			Config: []byte(`{"host":"` + m[1] + "." + m[2] + `","site":"` + m[3] + `"}`)})
	}
	for _, a := range atsByHost {
		if m := a.rx.FindStringSubmatch(raw); m != nil && !notTenants[m[1]] {
			return checked(Board{ATS: a.ats, Slug: m[1]})
		}
	}
	for _, a := range atsByPath {
		if m := a.rx.FindStringSubmatch(raw); m != nil && !notSlugs[strings.ToLower(m[1])] {
			return checked(Board{ATS: a.ats, Slug: m[1]})
		}
	}
	return Board{}, false
}

// checked keeps only boards FromBoard would accept.
func checked(b Board) (Board, bool) {
	if _, err := FromBoard(nil, b); err != nil {
		return Board{}, false
	}
	return b, true
}

// DetectBoards finds the boards a careers page links to or embeds (links, scripts, iframes, inline URLs).
func DetectBoards(page []byte) []Board {
	if len(page) > MaxBody {
		page = page[:MaxBody]
	}
	var cands []string
	z := xhtml.NewTokenizer(bytes.NewReader(page))
	for done := false; !done; {
		switch z.Next() {
		case xhtml.ErrorToken:
			done = true
		case xhtml.StartTagToken, xhtml.SelfClosingTagToken:
			_, hasAttr := z.TagName()
			for hasAttr {
				var k, v []byte
				k, v, hasAttr = z.TagAttr()
				switch string(k) {
				case "href", "src", "action", "data-url", "data-src":
					cands = append(cands, string(v))
				}
			}
		case xhtml.TextToken:
			cands = append(cands, urlInText.FindAllString(string(z.Text()), 50)...)
		case xhtml.EndTagToken, xhtml.CommentToken, xhtml.DoctypeToken:
		}
	}
	seen := map[string]bool{}
	var out []Board
	for _, c := range cands {
		b, ok := BoardFromURL(c)
		key := b.ATS + ":" + strings.ToLower(b.Slug)
		if !ok || seen[key] {
			continue
		}
		seen[key] = true
		out = append(out, b)
	}
	return out
}
