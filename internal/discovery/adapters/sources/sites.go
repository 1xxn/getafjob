package sources

import (
	"context"
	"encoding/json"
	"errors"
	"net/url"
	"path"
	"regexp"
	"slices"
	"strings"

	"golang.org/x/net/publicsuffix"

	"github.com/1xxn/getafjob/internal/discovery"
	"github.com/1xxn/getafjob/internal/platform/netguard"
)

// Company websites (ADR 0038, #680): the start page links to the careers page; the careers page embeds a known
// system (a board), carries JobPosting markup, or links to job pages that carry it (a careers board that follows
// those links). Pages are read only where robots.txt allows it.

const (
	siteSource   = "sites"
	maxSitePages = 4 // careers pages read per site
	maxJobProbes = 3 // job pages read to learn the form of a site's job links
	maxPattern   = 200
)

// SiteFinder implements discovery.SiteFinder.
type SiteFinder struct{ c *Client }

// NewSiteFinder returns a finder on c; pages are fetched without retries.
func NewSiteFinder(c *Client) *SiteFinder { return &SiteFinder{c: c.Once()} }

var _ discovery.SiteFinder = (*SiteFinder)(nil)

// siteVisit is the state of one check: the robots.txt rules per host and the pages read.
type siteVisit struct {
	f      *SiteFinder
	site   string // registrable domain of the start page
	robots map[string]robotsRules
	seen   map[string]bool
	probes int // job pages read
}

// FindJobs implements discovery.SiteFinder.
func (f *SiteFinder) FindJobs(ctx context.Context, s discovery.Site) ([]discovery.Board, error) {
	domain := strings.ToLower(strings.TrimSpace(s.Domain))
	if !hostName.MatchString(domain) {
		return nil, &discovery.SourceError{Source: siteSource, Code: "config"}
	}
	v := &siteVisit{f: f, robots: map[string]robotsRules{}, seen: map[string]bool{}}
	var home []byte
	var base *url.URL
	var err error
	for _, start := range []string{"https://" + domain + "/", "https://www." + domain + "/"} {
		if home, base, err = v.page(ctx, start); err == nil || errors.Is(err, errDisallowed) {
			break
		}
	}
	if err != nil {
		if errors.Is(err, errDisallowed) {
			return nil, nil // the site does not want to be read: nothing found
		}
		return nil, err
	}
	site, perr := publicsuffix.EffectiveTLDPlusOne(base.Hostname())
	if perr != nil {
		return nil, &discovery.SourceError{Source: siteSource, Code: "host"}
	}
	v.site = site
	if boards := DetectBoards(home); len(boards) > 0 {
		return named(boards, s.Company), nil
	}
	queue := v.careerLinks(base, home, 1)
	for pages := 0; len(queue) > 0 && pages < maxSitePages; {
		next := queue[0]
		queue = queue[1:]
		if v.seen[next] {
			continue
		}
		pages++
		page, at, err := v.page(ctx, next)
		if err != nil {
			continue
		}
		if boards := DetectBoards(page); len(boards) > 0 {
			return named(boards, s.Company), nil
		}
		if b, ok := v.careersBoard(ctx, domain, s.Company, at, page); ok {
			return []discovery.Board{b}, nil
		}
		queue = append(queue, v.careerLinks(at, page, 2)...)
	}
	return nil, nil
}

// named gives the boards the company name of the list, if any.
func named(boards []Board, company string) []discovery.Board {
	out := make([]discovery.Board, 0, len(boards))
	for _, b := range boards {
		out = append(out, discovery.Board{ATS: b.ATS, Slug: b.Slug, Company: company, Config: b.Config})
	}
	return out
}

var errDisallowed = errors.New("disallowed by robots.txt")

// page reads u where robots.txt allows it and returns the page and the address it came from.
func (v *siteVisit) page(ctx context.Context, u string) ([]byte, *url.URL, error) {
	p, err := url.Parse(u)
	if err != nil {
		return nil, nil, err
	}
	if !v.allowed(ctx, p) {
		return nil, nil, errDisallowed
	}
	v.seen[u] = true
	b, final, err := v.f.c.GetPage(ctx, siteSource, u)
	if err != nil {
		return nil, nil, err
	}
	at, err := url.Parse(final)
	if err != nil || at.Scheme != "https" {
		return nil, nil, &discovery.SourceError{Source: siteSource, Code: "redirect"}
	}
	if final != u && !v.allowed(ctx, at) {
		return nil, nil, errDisallowed
	}
	v.seen[final] = true
	return b, at, nil
}

// allowed reports whether robots.txt of u's host allows reading u. A robots.txt that is missing allows everything;
// one that cannot be read allows nothing.
func (v *siteVisit) allowed(ctx context.Context, u *url.URL) bool {
	host := strings.ToLower(u.Host)
	rules, ok := v.robots[host]
	if !ok {
		b, err := v.f.c.GetBytes(ctx, siteSource, "https://"+host+"/robots.txt", nil, "text/plain")
		var se *discovery.SourceError
		switch {
		case err == nil:
			rules = parseRobots(b)
		case errors.As(err, &se) && strings.HasPrefix(se.Code, "http_4"):
			rules = nil
		default:
			rules = robotsRules{{path: "/"}}
		}
		v.robots[host] = rules
	}
	return rules.allowed(u.RequestURI())
}

// careerWords name careers pages in host labels and path segments (a segment may go on after a hyphen).
var careerWords = []string{"karriere", "career", "careers", "jobs", "job", "stellenangebote", "stellen",
	"offene-stellen", "stellenmarkt", "jobboerse", "jobportal", "vacancies", "join-us", "arbeiten-bei",
	"work-with-us", "arbeitgeber"}

// careerText marks link texts of careers pages.
var careerText = []string{"karriere", "career", "jobs", "stellenangebot", "offene stellen", "stellenmarkt"}

// fileExt marks links to files, not pages.
var fileExt = regexp.MustCompile(`(?i)\.(pdf|jpe?g|png|gif|svg|webp|docx?|xlsx?|zip|mp4|css|js|xml|txt)$`)

// careerLinks returns the links of page on the same site that look like careers pages, best first: a careers host
// ("karriere.muster.de") or path segment counts more than the link text. Links scoring below minScore are left out.
func (v *siteVisit) careerLinks(base *url.URL, page []byte, minScore int) []string {
	type cand struct {
		u     string
		score int
	}
	var out []cand
	seen := map[string]bool{}
	for _, l := range pageLinks(page) {
		u, err := base.Parse(strings.TrimSpace(l.href))
		if err != nil || u.Scheme != "https" || u.User != nil || fileExt.MatchString(u.Path) {
			continue
		}
		u.Fragment, u.RawFragment = "", ""
		s := u.String()
		host := strings.ToLower(u.Hostname())
		if seen[s] || v.seen[s] || len(s) > 2048 || (host != v.site && !strings.HasSuffix(host, "."+v.site)) ||
			!netguard.PublicURL(s) {
			continue
		}
		score := 0
		if label, _, _ := strings.Cut(host, "."); host != v.site && careerWord(label) {
			score += 3
		}
		for seg := range strings.SplitSeq(strings.ToLower(u.Path), "/") {
			if careerWord(strings.TrimSuffix(seg, path.Ext(seg))) {
				score += 2
				break
			}
		}
		text := strings.ToLower(l.text)
		if slices.ContainsFunc(careerText, func(w string) bool { return strings.Contains(text, w) }) {
			score++
		}
		if score >= minScore {
			seen[s] = true
			out = append(out, cand{s, score})
		}
	}
	slices.SortStableFunc(out, func(a, b cand) int { return b.score - a.score })
	urls := make([]string, 0, len(out))
	for _, c := range out {
		urls = append(urls, c.u)
	}
	return urls
}

// careerWord reports whether s is a careers word or starts with one followed by a hyphen.
func careerWord(s string) bool {
	for _, w := range careerWords {
		if s == w || strings.HasPrefix(s, w+"-") {
			return true
		}
	}
	return false
}

// careersBoard makes a careers board of page if it carries JobPostings or links to job pages that do. Every job
// names its own employer: a site from the list may be a job board or an agency.
func (v *siteVisit) careersBoard(ctx context.Context, domain, company string, at *url.URL, page []byte) (discovery.Board, bool) {
	cfg := map[string]any{"url": at.String(), "employers": true}
	// Only postings with their own address count, as CareersPage reads them.
	jobs := slices.DeleteFunc(JobPostings(page), func(j JobPosting) bool {
		return !strings.HasPrefix(j.URL, "https://") || !netguard.PublicURL(j.URL)
	})
	employer := ""
	if len(jobs) > 0 {
		employer = jobs[0].Company
	} else {
		pattern, name, ok := v.jobPattern(ctx, at, page)
		if !ok {
			return discovery.Board{}, false
		}
		cfg["pattern"], employer = pattern, name
	}
	raw, err := json.Marshal(cfg)
	if err != nil {
		return discovery.Board{}, false
	}
	b, ok := checked(Board{ATS: "careers", Slug: domain, Company: or(company, or(employer, pretty(strings.Split(domain, ".")[0]))),
		Config: raw})
	if !ok {
		return discovery.Board{}, false
	}
	return discovery.Board{ATS: b.ATS, Slug: b.Slug, Company: b.Company, Config: b.Config}, true
}

// jobPattern finds the job pages page links to: links on the same host are grouped by their folder, folders with
// careers words and many links first, and the first link of a folder is read. The first folder whose page carries
// a JobPosting gives the pattern of the job links; employer is that job's employer.
func (v *siteVisit) jobPattern(ctx context.Context, at *url.URL, page []byte) (pattern, employer string, ok bool) {
	type folder struct {
		dir   string
		first string
		n     int
		words bool
	}
	var folders []*folder
	byDir := map[string]*folder{}
	for _, l := range pageLinks(page) {
		u := sameSiteLink(at, l.href)
		if u == "" || v.seen[u] {
			continue
		}
		p, err := url.Parse(u)
		if err != nil || p.RawQuery != "" || fileExt.MatchString(p.Path) {
			continue
		}
		// The escaped path, as the links are matched later.
		dir := path.Dir(strings.TrimSuffix(p.EscapedPath(), "/"))
		if dir == "/" || dir == "." || strings.TrimSuffix(p.EscapedPath(), "/") == strings.TrimSuffix(at.EscapedPath(), "/") {
			continue // top-level pages are the site's menu, not its jobs
		}
		f := byDir[dir]
		if f == nil {
			f = &folder{dir: dir, first: u}
			for seg := range strings.SplitSeq(strings.ToLower(dir), "/") {
				f.words = f.words || careerWord(seg)
			}
			byDir[dir] = f
			folders = append(folders, f)
		}
		f.n++
	}
	slices.SortStableFunc(folders, func(a, b *folder) int {
		if a.words != b.words {
			if a.words {
				return -1
			}
			return 1
		}
		return b.n - a.n
	})
	for _, f := range folders {
		if v.probes >= maxJobProbes {
			break
		}
		v.probes++
		job, _, err := v.page(ctx, f.first)
		if err != nil {
			continue
		}
		jobs := JobPostings(job)
		if len(jobs) == 0 {
			continue
		}
		pattern = "^" + regexp.QuoteMeta("https://"+at.Host+f.dir+"/") + `[^/?#]+/?$`
		if len(pattern) > maxPattern {
			return "", "", false
		}
		return pattern, jobs[0].Company, true
	}
	return "", "", false
}
