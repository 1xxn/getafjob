package urlimport

import (
	"bytes"
	"net/url"
	"regexp"
	"strings"
	"unicode"

	xhtml "golang.org/x/net/html"

	"github.com/1xxn/getafjob/internal/discovery"
	"github.com/1xxn/getafjob/internal/discovery/adapters/sources"
	"github.com/1xxn/getafjob/internal/platform/htmltext"
)

// ExtractedJob holds normalized metadata extracted from a job posting web page.
type ExtractedJob struct {
	Source         string
	ExternalID     string
	Company        string
	Title          string
	Location       string
	Workplace      discovery.Workplace
	URL            string
	ApplyURL       string
	Description    string
	Posted         string
	SalaryMin      int
	SalaryMax      int
	SalaryCurrency string
	ATS            string
}

// ToPosting converts ExtractedJob to a discovery.Posting for indexing.
func (e ExtractedJob) ToPosting() discovery.Posting {
	return discovery.Posting{
		Source:         e.Source,
		ExternalID:     e.ExternalID,
		Company:        e.Company,
		Title:          e.Title,
		Location:       e.Location,
		Workplace:      e.Workplace,
		URL:            e.URL,
		ApplyURL:       e.ApplyURL,
		Description:    e.Description,
		Posted:         e.Posted,
		SalaryMin:      e.SalaryMin,
		SalaryMax:      e.SalaryMax,
		SalaryCurrency: e.SalaryCurrency,
	}
}

var (
	titleSeparators = []string{" | ", " - ", " — ", " – ", " · ", " : "}
	jobIDPattern    = regexp.MustCompile(`/(?:jobs?|positions?|opening|postings?|detail)/([A-Za-z0-9_-]+)`)
	idValue         = regexp.MustCompile(`^[A-Za-z0-9_.:-]{1,128}$`)
)

// idParams are query parameters that carry the job's ID on boards whose paths do not (Indeed, Glassdoor, LinkedIn
// searches, Greenhouse embeds).
var idParams = []string{"jk", "jl", "gh_jid", "currentJobId", "jobId", "job_id"}

// viewWords are path segments after "/jobs/" that name a page, not a job.
var viewWords = map[string]bool{"view": true, "details": true, "show": true, "apply": true, "search": true}

// externalID identifies the job of u within its source: a known ID parameter, the segment after a jobs folder,
// the last path segment or the whole URL.
func externalID(u *url.URL, source, rawURL string) string {
	q := u.Query()
	for _, k := range idParams {
		if v := q.Get(k); idValue.MatchString(v) {
			return v
		}
	}
	if m := jobIDPattern.FindStringSubmatch(u.Path); len(m) > 1 && !viewWords[strings.ToLower(m[1])] {
		return m[1]
	}
	if parts := strings.FieldsFunc(u.Path, func(r rune) bool { return r == '/' }); len(parts) > 0 {
		return parts[len(parts)-1]
	}
	return discovery.Fingerprint(source, rawURL)
}

type metaTags struct {
	title       string
	siteName    string
	description string
	url         string
	location    string
	pageTitle   string
	h1          string
}

// Extract parses metadata from HTML and the source URL using Schema.org JSON-LD, OpenGraph, and HTML tags.
func Extract(rawURL string, page []byte) (ExtractedJob, error) {
	parsedURL, err := url.Parse(rawURL)
	if err != nil {
		return ExtractedJob{}, err
	}

	out := ExtractedJob{
		URL:            rawURL,
		ApplyURL:       rawURL,
		SalaryCurrency: "EUR",
	}

	// 1. Detect ATS and slug from URL
	var boardSlug string
	if b, ok := sources.BoardFromURL(rawURL); ok {
		out.ATS = b.ATS
		boardSlug = b.Slug
		out.Source = b.ATS + ":" + b.Slug
	} else {
		host := parsedURL.Hostname()
		out.Source = "import:" + strings.TrimPrefix(host, "www.")
	}

	// 2. Extract External ID
	out.ExternalID = externalID(parsedURL, out.Source, rawURL)

	// 3. Schema.org JobPosting JSON-LD
	postings := sources.JobPostings(page)
	if len(postings) > 0 {
		jp := postings[0]
		if jp.Title != "" {
			out.Title = jp.Title
		}
		if jp.Company != "" {
			out.Company = jp.Company
		}
		if len(jp.Locations) > 0 {
			out.Location = strings.Join(jp.Locations, "; ")
		}
		if jp.Description != "" {
			out.Description = jp.Description
		}
		if jp.Posted != "" {
			out.Posted = jp.Posted
		}
		if jp.Remote {
			out.Workplace = discovery.WorkplaceRemote
		}
		if jp.URL != "" && strings.HasPrefix(jp.URL, "http") {
			out.ApplyURL = jp.URL
		}
		if jp.ID != "" {
			out.ExternalID = jp.ID
		}
		if jp.Salary.Max > 0 {
			out.SalaryMin, out.SalaryMax, out.SalaryCurrency = jp.Salary.Min, jp.Salary.Max, jp.Salary.Currency
		}
	}

	// 4. HTML OpenGraph and Meta fallback
	meta := extractMeta(page)
	if out.Title == "" {
		out.Title = or(meta.title, meta.h1)
		if out.Title == "" && meta.pageTitle != "" {
			out.Title, _ = splitTitleCompany(meta.pageTitle)
		}
	}
	if out.Company == "" {
		out.Company = meta.siteName
		if out.Company == "" && meta.pageTitle != "" {
			_, out.Company = splitTitleCompany(meta.pageTitle)
		}
		if out.Company == "" && boardSlug != "" {
			out.Company = formatSlug(boardSlug)
		}
		if out.Company == "" {
			out.Company = cleanHost(parsedURL.Hostname())
		}
	}
	if out.Description == "" {
		out.Description = meta.description
		if out.Description == "" {
			out.Description = htmltext.Text(string(page))
			if len(out.Description) > 10000 {
				out.Description = out.Description[:10000]
			}
		}
	}
	if out.Location == "" && meta.location != "" {
		out.Location = meta.location
	}

	// 5. Workplace detection
	if out.Workplace == "" {
		fullText := strings.ToLower(out.Title + " " + out.Location + " " + out.Description)
		switch {
		case containsWord(fullText, "remote") || containsWord(fullText, "telecommute") || containsWord(fullText, "homeoffice"):
			out.Workplace = discovery.WorkplaceRemote
		case containsWord(fullText, "hybrid"):
			out.Workplace = discovery.WorkplaceHybrid
		case out.Location != "":
			out.Workplace = discovery.WorkplaceOnsite
		}
	}

	// 6. The text, if no structured data names the pay
	if out.SalaryMin == 0 && out.SalaryMax == 0 {
		out.SalaryMin, out.SalaryMax, out.SalaryCurrency = discovery.PayInText(out.Description)
	}

	// Normalize spaces
	out.Title = strings.TrimSpace(out.Title)
	out.Company = strings.TrimSpace(out.Company)
	out.Location = strings.TrimSpace(out.Location)
	out.Description = strings.TrimSpace(out.Description)

	return out, nil
}

func extractMeta(page []byte) metaTags {
	var m metaTags
	z := xhtml.NewTokenizer(bytes.NewReader(page))
	inTitle := false
	inH1 := false

	for {
		tt := z.Next()
		if tt == xhtml.ErrorToken {
			break
		}
		switch tt {
		case xhtml.StartTagToken, xhtml.SelfClosingTagToken:
			name, hasAttr := z.TagName()
			switch string(name) {
			case "title":
				inTitle = true
			case "h1":
				if m.h1 == "" {
					inH1 = true
				}
			case "meta":
				var prop, content, metaName string
				for hasAttr {
					var k, v []byte
					k, v, hasAttr = z.TagAttr()
					switch string(k) {
					case "property":
						prop = strings.ToLower(string(v))
					case "name":
						metaName = strings.ToLower(string(v))
					case "content":
						content = strings.TrimSpace(string(v))
					}
				}
				key := prop
				if key == "" {
					key = metaName
				}
				switch key {
				case "og:title", "twitter:title":
					if m.title == "" {
						m.title = content
					}
				case "og:site_name", "og:publisher", "publisher":
					if m.siteName == "" {
						m.siteName = content
					}
				case "og:description", "description", "twitter:description":
					if m.description == "" {
						m.description = content
					}
				case "og:url":
					if m.url == "" {
						m.url = content
					}
				case "job:location", "location":
					if m.location == "" {
						m.location = content
					}
				}
			}
		case xhtml.TextToken:
			if inTitle && m.pageTitle == "" {
				m.pageTitle = strings.TrimSpace(string(z.Text()))
			}
			if inH1 && m.h1 == "" {
				m.h1 = strings.TrimSpace(string(z.Text()))
			}
		case xhtml.EndTagToken:
			name, _ := z.TagName()
			if string(name) == "title" {
				inTitle = false
			} else if string(name) == "h1" {
				inH1 = false
			}
		case xhtml.ErrorToken, xhtml.CommentToken, xhtml.DoctypeToken:
		}
	}
	return m
}

func splitTitleCompany(pageTitle string) (title, company string) {
	for _, sep := range titleSeparators {
		if parts := strings.Split(pageTitle, sep); len(parts) >= 2 {
			p0 := strings.TrimSpace(parts[0])
			p1 := strings.TrimSpace(parts[1])
			if len(parts) > 2 {
				p1 = strings.TrimSpace(parts[len(parts)-1])
			}
			return p0, p1
		}
	}
	return pageTitle, ""
}

func formatSlug(slug string) string {
	parts := strings.FieldsFunc(slug, func(r rune) bool { return r == '-' || r == '_' })
	for i, p := range parts {
		if len(p) > 0 {
			parts[i] = strings.ToUpper(p[:1]) + p[1:]
		}
	}
	return strings.Join(parts, " ")
}

func cleanHost(host string) string {
	host = strings.TrimPrefix(host, "www.")
	if idx := strings.IndexByte(host, '.'); idx > 0 {
		name := host[:idx]
		if len(name) > 0 {
			return strings.ToUpper(name[:1]) + name[1:]
		}
	}
	return host
}

func containsWord(s, word string) bool {
	idx := strings.Index(s, word)
	for idx >= 0 {
		before := idx == 0 || !unicode.IsLetter(rune(s[idx-1]))
		end := idx + len(word)
		after := end >= len(s) || !unicode.IsLetter(rune(s[end]))
		if before && after {
			return true
		}
		next := strings.Index(s[end:], word)
		if next < 0 {
			break
		}
		idx = end + next
	}
	return false
}

func or(a, b string) string {
	if a != "" {
		return a
	}
	return b
}
