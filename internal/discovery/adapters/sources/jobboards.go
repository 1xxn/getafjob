package sources

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"encoding/xml"
	"html"
	"io"
	"net/http"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/1xxn/getafjob/internal/discovery"
	"github.com/1xxn/getafjob/internal/platform/htmltext"
)

// Job boards list jobs of many companies. Their searches are capped, so a missing job is not a closed one: they
// report Complete only when every page was read.

// Arbeitnow reads the free arbeitnow.com job board API (Germany and neighboring countries).
type Arbeitnow struct {
	c        *Client
	MaxPages int
	Pause    time.Duration // the API throttles fast page sequences
}

// NewArbeitnow returns the Arbeitnow source.
func NewArbeitnow(c *Client, maxPages int) *Arbeitnow {
	return &Arbeitnow{c: c, MaxPages: maxPages, Pause: 2 * time.Second}
}

// Name implements discovery.Source.
func (s *Arbeitnow) Name() string { return "arbeitnow" }

// arbeitnowCountries maps the country site in a job URL to the country, which locations often leave out.
var arbeitnowCountries = map[string]struct {
	name  string
	known *regexp.Regexp
}{
	"arbeitnow.com":   {"Germany", regexp.MustCompile(`(?i)germany|deutschland`)},
	"arbeitnow.de":    {"Germany", regexp.MustCompile(`(?i)germany|deutschland`)},
	"arbeitnow.at":    {"Austria", regexp.MustCompile(`(?i)austria|österreich`)},
	"arbeitnow.ch":    {"Switzerland", regexp.MustCompile(`(?i)switzerland|schweiz|suisse`)},
	"arbeitnow.nl":    {"Netherlands", regexp.MustCompile(`(?i)netherlands|nederland`)},
	"arbeitnow.fr":    {"France", regexp.MustCompile(`(?i)france|frankreich`)},
	"arbeitnow.co.uk": {"United Kingdom", regexp.MustCompile(`(?i)united kingdom|\buk\b|england|scotland|wales`)},
}

func arbeitnowLocation(location, raw string) string {
	u, err := url.Parse(raw)
	if err != nil {
		return location
	}
	c, ok := arbeitnowCountries[strings.TrimPrefix(u.Hostname(), "www.")]
	if !ok || c.known.MatchString(location) {
		return location
	}
	return join(", ", location, c.name)
}

// Fetch implements discovery.Source.
func (s *Arbeitnow) Fetch(ctx context.Context) (discovery.Batch, error) {
	seen := map[string]int{}
	var out []discovery.Posting
	for page := 1; page <= s.MaxPages; page++ {
		if page > 1 {
			if err := s.c.sleep(ctx, s.Pause); err != nil {
				return discovery.Batch{}, err
			}
		}
		var data struct {
			Data []struct {
				Slug        string      `json:"slug"`
				Company     string      `json:"company_name"`
				Title       string      `json:"title"`
				Description string      `json:"description"`
				Remote      bool        `json:"remote"`
				URL         string      `json:"url"`
				Types       []string    `json:"job_types"`
				Location    string      `json:"location"`
				Created     json.Number `json:"created_at"`
			} `json:"data"`
			Links struct {
				Next string `json:"next"`
			} `json:"links"`
		}
		err := s.c.GetJSON(ctx, s.Name(), "https://www.arbeitnow.com/api/job-board-api",
			url.Values{"page": {strconv.Itoa(page)}}, nil, &data)
		if Status(err) == http.StatusTooManyRequests && len(out) > 0 {
			return discovery.Batch{Postings: out}, nil // throttled: keep what we have
		}
		if err != nil {
			return discovery.Batch{}, err
		}
		for _, j := range data.Data {
			wp := discovery.WorkplaceUnknown
			switch {
			case j.Remote:
				wp = discovery.WorkplaceRemote
			case strings.Contains(strings.ToLower(strings.Join(j.Types, " ")), "hybrid"):
				wp = discovery.WorkplaceHybrid
			}
			p := discovery.Posting{
				Source: s.Name(), ExternalID: or(j.Slug, j.URL), Company: strings.TrimSpace(j.Company),
				Title: strings.TrimSpace(j.Title), Location: arbeitnowLocation(strings.TrimSpace(j.Location), j.URL),
				URL: j.URL, Description: htmltext.Text(j.Description), Posted: epochDay(j.Created), PostedAt: epochStamp(j.Created), Workplace: wp,
			}
			if i, dup := seen[p.ExternalID]; dup {
				out[i] = p
				continue
			}
			seen[p.ExternalID] = len(out)
			out = append(out, p)
		}
		if data.Links.Next == "" {
			return discovery.Batch{Postings: out, Complete: true}, nil
		}
	}
	return discovery.Batch{Postings: out}, nil // page limit reached
}

// Himalayas searches remote jobs on himalayas.app that are open to a country.
type Himalayas struct {
	c        *Client
	Queries  []string
	Country  string
	MaxPages int
}

// NewHimalayas returns the Himalayas source.
func NewHimalayas(c *Client, queries []string, country string) *Himalayas {
	return &Himalayas{c: c, Queries: queries, Country: country, MaxPages: 5}
}

// Name implements discovery.Source.
func (s *Himalayas) Name() string { return "himalayas" }

// Fetch implements discovery.Source.
func (s *Himalayas) Fetch(ctx context.Context) (discovery.Batch, error) {
	seen := map[string]bool{}
	var out []discovery.Posting
	for _, q := range s.Queries {
		for page := 1; page <= s.MaxPages; page++ {
			var data struct {
				Jobs []struct {
					GUID         string      `json:"guid"`
					Title        string      `json:"title"`
					Company      string      `json:"companyName"`
					Link         string      `json:"applicationLink"`
					Description  string      `json:"description"`
					PubDate      json.Number `json:"pubDate"`
					Restrictions []string    `json:"locationRestrictions"`
					MinSalary    json.Number `json:"minSalary"`
					MaxSalary    json.Number `json:"maxSalary"`
					Currency     string      `json:"currency"`
					Period       string      `json:"salaryPeriod"` // annual, monthly, hourly
				} `json:"jobs"`
			}
			err := s.c.GetJSON(ctx, s.Name(), "https://himalayas.app/jobs/api/search",
				url.Values{"q": {q}, "country": {s.Country}, "page": {strconv.Itoa(page)}}, nil, &data)
			if err != nil {
				return discovery.Batch{}, err
			}
			for _, j := range data.Jobs {
				ext := or(j.GUID, j.Link)
				if seen[ext] {
					continue
				}
				seen[ext] = true
				region := join(", ", s.Country, "Worldwide")
				if len(j.Restrictions) > 0 {
					region = join(", ", j.Restrictions[:min(6, len(j.Restrictions))]...)
				}
				p := discovery.Posting{
					Source: s.Name(), ExternalID: ext, Company: strings.TrimSpace(j.Company),
					Title: strings.TrimSpace(j.Title), Location: "Remote (" + region + ")", URL: or(j.Link, j.GUID),
					Description: htmltext.Text(j.Description), Posted: epochDay(j.PubDate), PostedAt: epochStamp(j.PubDate), Workplace: discovery.WorkplaceRemote,
				}
				if sal, ok := yearly(amount(j.MinSalary), amount(j.MaxSalary), j.Period, j.Currency); ok {
					sal.apply(&p)
				}
				out = append(out, p)
			}
			if len(data.Jobs) < 20 {
				break
			}
		}
	}
	return discovery.Batch{Postings: out}, nil // search results are capped
}

// Arbeitsagentur searches the job board of the German Federal Employment Agency; descriptions come per job
// (Details).
type Arbeitsagentur struct {
	c            *Client
	Queries      []string
	Cities       []string
	Remote       bool // also search jobs with home office
	RadiusKm     int
	SkipAgencies bool // leave out temporary work and placement agencies
	MaxPages     int
	Days         int
	// Fields are occupational fields (Berufsfelder) searched across Germany, each to FieldPages pages (ADR 0038).
	Fields     []string
	FieldPages int
}

// ITFields are the occupational fields of the IT occupations (KldB 43). Together they list about 14,000 jobs of the
// last 28 days; the API serves at most 10,000 results per search.
var ITFields = []string{"Informatik", "IT-Netzwerktechnik, -Administration, -Organisation", //nolint:misspell // the agency's German names
	"IT-Systemanalyse, -Anwendungsberatung und -Vertrieb", "Softwareentwicklung und Programmierung"}

// NewArbeitsagentur returns the Arbeitsagentur source.
func NewArbeitsagentur(c *Client, queries, cities []string) *Arbeitsagentur {
	return &Arbeitsagentur{c: c, Queries: queries, Cities: cities, RadiusKm: 30, MaxPages: 2, Days: 28, FieldPages: 100}
}

const arbeitsagenturAPI = "https://rest.arbeitsagentur.de/jobboerse/jobsuche-service"

// arbeitsagenturKey is the public client id of the job search API, documented at jobsuche.api.bund.dev.
var arbeitsagenturKey = http.Header{"X-Api-Key": {"jobboerse-jobsuche"}}

// Name implements discovery.Source.
func (s *Arbeitsagentur) Name() string { return "arbeitsagentur" }

// Fetch implements discovery.Source.
func (s *Arbeitsagentur) Fetch(ctx context.Context) (discovery.Batch, error) {
	type search struct {
		where  url.Values
		remote bool
		pages  int
	}
	var searches []search
	for _, f := range s.Fields {
		searches = append(searches, search{url.Values{"berufsfeld": {f}}, false, s.FieldPages})
	}
	for _, q := range s.Queries {
		for _, city := range s.Cities {
			searches = append(searches, search{url.Values{"was": {q}, "wo": {city}, "umkreis": {strconv.Itoa(s.RadiusKm)}}, false, s.MaxPages})
		}
		if s.Remote {
			searches = append(searches, search{url.Values{"was": {q}, "arbeitszeit": {"ho"}}, true, s.MaxPages})
		}
	}
	seen := map[string]bool{}
	var out []discovery.Posting
	for _, se := range searches {
		for page := 1; page <= se.pages; page++ {
			q := url.Values{"angebotsart": {"1"}, "veroeffentlichtseit": {strconv.Itoa(s.Days)},
				"size": {"100"}, "page": {strconv.Itoa(page)}}
			for k, v := range se.where {
				q[k] = v
			}
			if s.SkipAgencies {
				q.Set("zeitarbeit", "false")
				q.Set("pav", "false")
			}
			var data struct {
				List   []arbeitsagenturJob `json:"ergebnisliste"`
				Offers []arbeitsagenturJob `json:"stellenangebote"`
			}
			if err := s.c.GetJSON(ctx, s.Name(), arbeitsagenturAPI+"/pc/v6/jobs", q, arbeitsagenturKey, &data); err != nil {
				return discovery.Batch{}, err
			}
			results := data.List
			if len(results) == 0 {
				results = data.Offers
			}
			for _, j := range results {
				p := j.posting(s.Name(), se.remote)
				if p.ExternalID == "" || seen[p.ExternalID] {
					continue
				}
				seen[p.ExternalID] = true
				out = append(out, p)
			}
			if len(results) < 100 {
				break
			}
		}
	}
	return discovery.Batch{Postings: out}, nil // search results are capped
}

// arbeitsagenturJob accepts both field sets the API has used (v6 names first).
type arbeitsagenturJob struct {
	Reference string `json:"referenznummer"`
	Ref       string `json:"refnr"`
	Company   string `json:"firma"`
	Employer  string `json:"arbeitgeber"`
	FullTitle string `json:"stellenangebotsTitel"`
	Title     string `json:"titel"`
	First     string `json:"datumErsteVeroeffentlichung"`
	Published string `json:"aktuelleVeroeffentlichungsdatum"`
	Places    []struct {
		Address struct {
			City string `json:"ort"`
		} `json:"adresse"`
	} `json:"stellenlokationen"`
	Place struct {
		City string `json:"ort"`
	} `json:"arbeitsort"`
}

func (j arbeitsagenturJob) posting(source string, remote bool) discovery.Posting {
	ref := or(j.Reference, j.Ref)
	cities := []string{j.Place.City}
	if len(j.Places) > 0 {
		cities = cities[:0]
		for _, pl := range j.Places {
			cities = append(cities, pl.Address.City)
		}
	}
	location := "Deutschland"
	if c := join("; ", cities...); c != "" {
		location = c + ", Deutschland"
	}
	p := discovery.Posting{
		Source: source, ExternalID: ref, Company: or(j.Company, j.Employer), Title: or(j.FullTitle, j.Title),
		Location: location, URL: "https://www.arbeitsagentur.de/jobsuche/jobdetail/" + url.PathEscape(ref),
		Posted: day(or(j.First, j.Published)),
	}
	if remote {
		p.Workplace = discovery.WorkplaceRemote
	}
	return p
}

// Details implements discovery.Detailer.
func (s *Arbeitsagentur) Details(ctx context.Context, p *discovery.Posting) error {
	ref := base64.StdEncoding.EncodeToString([]byte(p.ExternalID))
	var data struct {
		Description string `json:"stellenangebotsBeschreibung"`
		Text        string `json:"stellenbeschreibung"`
		External    string `json:"externeUrl"`
		HomeOffice  bool   `json:"homeofficemoeglich"`
	}
	if err := s.c.GetJSON(ctx, s.Name(), arbeitsagenturAPI+"/pc/v4/jobdetails/"+url.PathEscape(ref), nil, arbeitsagenturKey, &data); err != nil {
		return err
	}
	p.Description = htmltext.Text(or(data.Description, data.Text))
	p.ApplyURL = or(data.External, p.ApplyURL)
	if data.HomeOffice && p.Workplace == discovery.WorkplaceUnknown {
		p.Workplace = discovery.WorkplaceHybrid
	}
	return nil
}

// ServiceBund reads the newest jobs of public employers (federal, state and local government) from the RSS feed of
// service.bund.de and keeps the IT jobs. The feed lists the 500 newest; robots.txt asks for 30 seconds between
// requests, so job pages are not loaded.
type ServiceBund struct {
	c *Client
	conditional
}

var _ discovery.Conditional = (*ServiceBund)(nil)

// NewServiceBund returns the service.bund.de source.
func NewServiceBund(c *Client) *ServiceBund { return &ServiceBund{c: c} }

// Name implements discovery.Source.
func (s *ServiceBund) Name() string { return "servicebund" }

const serviceBundFeed = "https://www.service.bund.de/Content/Globals/Functions/RSSFeed/RSSGenerator_Stellen.xml"

// serviceBundItems bounds the items read: the export lists every federal job (7,762 in December 2026), the IT
// titles among them are kept.
const serviceBundItems = 20000

var (
	serviceBundEmployer = regexp.MustCompile(`Arbeitgeber:\s*<strong>([^<]{1,300})</strong>`)
	serviceBundPlace    = regexp.MustCompile(`Ort:\s*<strong>([^<]{1,300})</strong>`)
	serviceBundID       = regexp.MustCompile(`^https?://www\.service\.bund\.de/IMPORTE/Stellenangebote/([A-Za-z0-9._/-]{1,300})\.html$`)
	// serviceBundSlug is the job link of the export since December 2026; its items name no employer (#768).
	serviceBundSlug = regexp.MustCompile(`^https://service\.bund\.de/stellenangebote/stellenangebote-detail/([a-z0-9-]{1,300})$`)
	postalCode      = regexp.MustCompile(`^\d{5}\s+`)
)

// Fetch implements discovery.Source.
func (s *ServiceBund) Fetch(ctx context.Context) (discovery.Batch, error) {
	type item struct {
		Title       string `xml:"title"`
		GUID        string `xml:"guid"`
		PubDate     string `xml:"pubDate"`
		Description string `xml:"description"`
	}
	var out []discovery.Posting
	seen := map[string]bool{}
	// The export lists every federal job (56 MB in December 2026): read as it comes, keep the IT titles. The server
	// builds it on request and starts answering after about a minute.
	v, unchanged, err := s.c.Patient().StreamConditional(ctx, s.Name(), serviceBundFeed,
		"application/rss+xml, application/xml, text/xml", s.since, func(r io.Reader) error {
			out, seen = out[:0], map[string]bool{} // a retry reads the feed again
			return eachXML(r, "item", serviceBundItems, func(it item) bool {
				if p, ok := s.posting(it.Title, it.GUID, it.PubDate, it.Description, seen); ok {
					out = append(out, p)
				}
				return false
			})
		})
	if err != nil || unchanged {
		return discovery.Batch{NotModified: unchanged, Validators: v}, err
	}
	return discovery.Batch{Postings: out, Validators: v}, nil // a feed, not a full listing: closes nothing
}

// posting reads one feed item: an IT job, as a stub when the item names no employer.
func (s *ServiceBund) posting(title, guid, pubDate, desc string, seen map[string]bool) (discovery.Posting, bool) {
	link := strings.TrimSpace(guid)
	m := serviceBundID.FindStringSubmatch(link)
	if m == nil {
		m = serviceBundSlug.FindStringSubmatch(link)
	}
	if m == nil || seen[m[1]] {
		return discovery.Posting{}, false
	}
	seen[m[1]] = true
	p := discovery.Posting{Source: s.Name(), ExternalID: m[1], Title: strings.TrimSpace(html.UnescapeString(title)),
		URL: link, Posted: rfcDay(pubDate), PostedAt: stamp(pubDate), Location: "Deutschland"}
	if e := serviceBundEmployer.FindStringSubmatch(desc); e != nil {
		p.Company = strings.TrimSpace(html.UnescapeString(e[1]))
	}
	if o := serviceBundPlace.FindStringSubmatch(desc); o != nil {
		if city := postalCode.ReplaceAllString(strings.TrimSpace(html.UnescapeString(o[1])), ""); city != "" {
			p.Location = city + ", Deutschland"
		}
	}
	if !discovery.IsITJob(p) {
		return discovery.Posting{}, false
	}
	if p.Company == "" { // the export names no employer: the job page's JobPosting does
		p.Stub = true
	}
	return p, true
}

// Details implements discovery.Detailer: the job page's JobPosting names the employer and the place.
func (s *ServiceBund) Details(ctx context.Context, p *discovery.Posting) error {
	if !p.Stub {
		return nil // the old feed's items carry employer and place
	}
	if !serviceBundSlug.MatchString(p.URL) && !serviceBundID.MatchString(p.URL) {
		return &discovery.SourceError{Source: s.Name(), Code: "path"}
	}
	b, err := s.c.GetBytes(ctx, s.Name(), p.URL, nil, "text/html")
	if err != nil {
		return err
	}
	return pageDetails(b, s.Name(), false, "", p)
}

// BerlinStartupJobs reads the official engineering RSS feed of berlinstartupjobs.com.
type BerlinStartupJobs struct {
	c *Client
	conditional
}

var _ discovery.Conditional = (*BerlinStartupJobs)(nil)

// NewBerlinStartupJobs returns the BerlinStartupJobs RSS source.
func NewBerlinStartupJobs(c *Client) *BerlinStartupJobs { return &BerlinStartupJobs{c: c} }

// Name implements discovery.Source.
func (s *BerlinStartupJobs) Name() string { return "berlinstartupjobs" }

func rfcDay(s string) string {
	s = strings.TrimSpace(s)
	for _, layout := range []string{time.RFC1123Z, time.RFC1123, "Mon, 2 Jan 2006 15:04:05 -0700", time.RFC822Z, time.RFC822} {
		if t, err := time.Parse(layout, s); err == nil {
			return t.UTC().Format(time.DateOnly)
		}
	}
	return ""
}

func queryParam(rawURL, key string) string {
	u, err := url.Parse(strings.TrimSpace(rawURL))
	if err != nil {
		return ""
	}
	return strings.TrimSpace(u.Query().Get(key))
}

// Fetch implements discovery.Source.
func (s *BerlinStartupJobs) Fetch(ctx context.Context) (discovery.Batch, error) {
	b, v, unchanged, err := s.c.GetConditional(ctx, s.Name(), "https://berlinstartupjobs.com/engineering/feed/",
		nil, "application/rss+xml, application/xml, text/xml", s.since)
	if err != nil || unchanged {
		return discovery.Batch{NotModified: unchanged, Validators: v}, err
	}
	var rss struct {
		Channel struct {
			Items []struct {
				Title       string `xml:"title"`
				Link        string `xml:"link"`
				GUID        string `xml:"guid"`
				PubDate     string `xml:"pubDate"`
				Description string `xml:"description"`
				Encoded     string `xml:"http://purl.org/rss/1.0/modules/content/ encoded"`
				PostID      string `xml:"post-id"`
			} `xml:"item"`
		} `xml:"channel"`
	}
	if err := xml.Unmarshal(b, &rss); err != nil {
		return discovery.Batch{}, &discovery.SourceError{Source: s.Name(), Code: "decode"}
	}
	const maxItems = 1000
	items := rss.Channel.Items
	if len(items) > maxItems {
		items = items[:maxItems]
	}
	out := make([]discovery.Posting, 0, len(items))
	seen := map[string]bool{}
	for _, it := range items {
		ext := or(strings.TrimSpace(it.PostID), or(queryParam(it.GUID, "p"), or(strings.TrimSpace(it.GUID), strings.TrimSpace(it.Link))))
		if ext == "" || seen[ext] {
			continue
		}
		seen[ext] = true
		title := strings.TrimSpace(it.Title)
		company := "Berlin Startup"
		if left, right, ok := strings.Cut(title, " // "); ok && strings.TrimSpace(left) != "" && strings.TrimSpace(right) != "" {
			title = strings.TrimSpace(left)
			company = strings.TrimSpace(right)
		}
		out = append(out, discovery.Posting{
			Source: s.Name(), ExternalID: ext, Company: company, Title: title,
			Location: "Berlin, Germany", URL: strings.TrimSpace(it.Link),
			Description: htmltext.Text(or(it.Encoded, it.Description)), Posted: rfcDay(it.PubDate), PostedAt: stamp(it.PubDate),
		})
	}
	return discovery.Batch{Postings: out, Validators: v}, nil
}
