package sources

import (
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/1xxn/getafjob/internal/discovery"
	"github.com/1xxn/getafjob/internal/platform/netguard"
)

// Board is a company board of an applicant tracking system, as stored in the boards table.
type Board struct {
	ATS     string          `json:"ats"`
	Slug    string          `json:"slug"`
	Company string          `json:"company,omitempty"` // display name; empty: from the API or the slug
	Config  json.RawMessage `json:"config,omitempty"`
}

// ErrBadBoard reports a board that cannot be crawled (unknown system, unsafe slug, missing config).
var ErrBadBoard = errors.New("invalid board")

var (
	// hostLabel is a slug that becomes part of a host name (acme.jobs.personio.de): one DNS label.
	hostLabel = regexp.MustCompile(`^[a-z0-9]([a-z0-9-]{0,61}[a-z0-9])?$`)
	// pathSlug is a slug that becomes one path segment.
	pathSlug = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._-]{0,99}$`)
	// hostName is a public DNS name (Eightfold sites run on company domains).
	hostName = regexp.MustCompile(`^([a-z0-9]([a-z0-9-]{0,61}[a-z0-9])?\.)+[a-z]{2,63}$`)
	// oracleHost limits Oracle Recruiting Cloud sites to Oracle's own cloud domain.
	oracleHost = regexp.MustCompile(`^[a-z0-9-]{1,63}(\.[a-z0-9-]{1,63}){1,4}\.oraclecloud\.com$`)
	// oracleLocation is a country or place name as the candidate API filters by it.
	oracleLocation = regexp.MustCompile(`^[\p{L} .'-]{2,60}$`)
	// sfLocale is a SuccessFactors locale such as de_DE.
	sfLocale = regexp.MustCompile(`^[a-z]{2}_[A-Z]{2}$`)
	// workdayHost limits Workday sites to Workday's own domains.
	// The shared host wdN.myworkdaysite.com serves several tenants under /recruiting/<tenant>/<site> (Snap, #768).
	workdayHost = regexp.MustCompile(`^([a-z0-9-]{1,63}\.)?wd[0-9]{1,3}\.(myworkdayjobs|myworkdaysite)\.com$`)
)

// FromBoard returns the source for a board.
func FromBoard(c *Client, b Board) (discovery.Source, error) {
	slug := strings.TrimSpace(b.Slug)
	bad := func(why string) error { return fmt.Errorf("%w: %s %q: %s", ErrBadBoard, b.ATS, slug, why) }
	switch b.ATS {
	case "personio", "recruitee", "softgarden", "join", "teamtailor", "rexx", "umantis", "dvinci", "concludis", "coveto",
		"heyrecruit", "onlyfy":
		slug = strings.ToLower(slug)
		if !hostLabel.MatchString(slug) {
			return nil, bad("slug")
		}
	case "eightfold":
		slug = strings.ToLower(slug)
		if !hostName.MatchString(slug) {
			return nil, bad("slug")
		}
	default:
		if !pathSlug.MatchString(slug) {
			return nil, bad("slug")
		}
	}
	company := strings.TrimSpace(b.Company)
	switch b.ATS {
	case "sitemap", "careers":
		var cfg struct {
			URL string `json:"url"`
			// Pattern matches the job pages of a sitemap or the job links of a careers page (optional there).
			Pattern  string `json:"pattern"`
			Complete bool   `json:"complete"`
			// Employers: each job names its employer, company names the platform or site.
			Employers bool `json:"employers"`
		}
		if err := config(b.Config, &cfg); err != nil || company == "" || !strings.HasPrefix(cfg.URL, "https://") ||
			!netguard.PublicURL(cfg.URL) || len(cfg.URL) > 2048 {
			return nil, bad("config")
		}
		var rx *regexp.Regexp
		if cfg.Pattern != "" || b.ATS == "sitemap" {
			var err error
			if rx, err = regexp.Compile(cfg.Pattern); err != nil || cfg.Pattern == "" || len(cfg.Pattern) > 200 {
				return nil, bad("config")
			}
		}
		if b.ATS == "careers" {
			page := &CareersPage{c: c, name: slug, company: company, rawURL: cfg.URL, pattern: rx, employers: cfg.Employers}
			if rx != nil {
				return careersLinks{page}, nil
			}
			return page, nil
		}
		return &Sitemap{c: c, name: slug, company: company, rawURL: cfg.URL, pattern: rx, complete: cfg.Complete,
			employers: cfg.Employers}, nil
	case "rippling":
		return &Rippling{c: c, slug: slug, company: or(company, pretty(slug))}, nil
	case "greenhouse":
		return &Greenhouse{c: c, board: slug, company: company}, nil
	case "ashby":
		return &Ashby{c: c, board: slug, company: or(company, pretty(slug))}, nil
	case "lever":
		return &Lever{c: c, slug: slug, company: or(company, pretty(slug))}, nil
	case "smartrecruiters":
		var cfg struct {
			Country string `json:"country"`
			Max     int    `json:"max"`
		}
		if err := config(b.Config, &cfg); err != nil {
			return nil, bad("config")
		}
		return &SmartRecruiters{c: c, id: slug, company: company, country: cfg.Country, max: cfg.Max}, nil
	case "personio":
		return &Personio{c: c, slug: slug, company: company}, nil
	case "recruitee":
		return &Recruitee{c: c, slug: slug, company: company}, nil
	case "softgarden":
		return &Softgarden{c: c, slug: slug, company: company}, nil
	case "join":
		return &Join{c: c, slug: slug, company: company}, nil
	case "teamtailor":
		return &Teamtailor{c: c, slug: slug, company: company}, nil
	case "rexx":
		if !strings.HasSuffix(slug, "-portal") {
			return nil, bad("slug")
		}
		return &Rexx{c: c, slug: slug, company: company}, nil
	case "umantis":
		if !umantisTenant.MatchString(slug) {
			return nil, bad("slug")
		}
		return &Umantis{c: c, slug: slug, company: company}, nil
	case "dvinci":
		return &DVinci{c: c, slug: slug, company: company}, nil
	case "concludis":
		return &Concludis{c: c, slug: slug, company: company}, nil
	case "coveto":
		return &Coveto{c: c, slug: slug, company: company}, nil
	case "heyrecruit":
		return &Heyrecruit{c: c, slug: slug, company: company}, nil
	case "onlyfy":
		return &Onlyfy{c: c, slug: slug, company: company}, nil
	case "successfactors":
		var cfg struct {
			Host     string `json:"host"`
			Location string `json:"location"`
			Search   string `json:"search"`
			Locale   string `json:"locale"`
			Max      int    `json:"max"`
		}
		if err := config(b.Config, &cfg); err != nil || !hostName.MatchString(cfg.Host) || !netguard.PublicURL("https://"+cfg.Host) ||
			(cfg.Locale != "" && !sfLocale.MatchString(cfg.Locale)) {
			return nil, bad("config")
		}
		return &SuccessFactors{c: c, host: cfg.Host, slug: slug, company: or(company, pretty(slug)),
			location: cfg.Location, search: cfg.Search, locale: cfg.Locale, max: cfg.Max}, nil
	case "workable":
		return &Workable{c: c, slug: slug, company: company}, nil
	case "workday":
		var cfg struct {
			Host   string `json:"host"`
			Site   string `json:"site"`
			Search string `json:"search"`
			Max    int    `json:"max"`
		}
		if err := config(b.Config, &cfg); err != nil || !workdayHost.MatchString(cfg.Host) || !pathSlug.MatchString(cfg.Site) {
			return nil, bad("config")
		}
		return &Workday{c: c, host: cfg.Host, tenant: slug, site: cfg.Site, search: cfg.Search,
			company: or(company, pretty(slug)), max: cfg.Max}, nil
	case "oracle":
		var cfg struct {
			Host      string   `json:"host"`
			Site      string   `json:"site"`
			Locations []string `json:"locations"`
			Max       int      `json:"max"`
		}
		if err := config(b.Config, &cfg); err != nil || !oracleHost.MatchString(cfg.Host) || !pathSlug.MatchString(cfg.Site) {
			return nil, bad("config")
		}
		if len(cfg.Locations) == 0 {
			cfg.Locations = []string{"Germany", "Austria", "Switzerland"}
		}
		for _, l := range cfg.Locations {
			if !oracleLocation.MatchString(l) {
				return nil, bad("config")
			}
		}
		return &Oracle{c: c, slug: slug, host: cfg.Host, site: cfg.Site, company: or(company, pretty(slug)),
			locations: cfg.Locations, max: cfg.Max}, nil
	case "eightfold":
		var cfg struct {
			Host     string `json:"host"`
			API      string `json:"api"`
			Location string `json:"location"`
			Query    string `json:"query"`
			Max      int    `json:"max"`
		}
		if err := config(b.Config, &cfg); err != nil || !hostName.MatchString(cfg.Host) || (cfg.API != "v2" && cfg.API != "pcsx") {
			return nil, bad("config")
		}
		return &Eightfold{c: c, host: cfg.Host, domain: slug, company: or(company, pretty(strings.Split(slug, ".")[0])),
			api: cfg.API, location: cfg.Location, query: cfg.Query, max: cfg.Max}, nil
	}
	return nil, bad("unknown system")
}

func config(raw json.RawMessage, out any) error {
	if len(raw) == 0 {
		return nil
	}
	return json.Unmarshal(raw, out)
}

func or(s, fallback string) string {
	if s = strings.TrimSpace(s); s != "" {
		return s
	}
	return fallback
}

// pretty turns a slug into a company name ("acme-labs" → "Acme Labs").
func pretty(slug string) string {
	words := strings.Fields(strings.NewReplacer("-", " ", "_", " ").Replace(slug))
	for i, w := range words {
		words[i] = strings.ToUpper(w[:1]) + w[1:]
	}
	return strings.Join(words, " ")
}

// slugName reports whether company is empty or derived purely from slug.
func slugName(company, slug string) bool {
	c := strings.TrimSpace(company)
	return c == "" || strings.EqualFold(c, slug) || strings.EqualFold(c, pretty(slug))
}

// boardCompany chooses between a configured board company name and one discovered from the ATS payload.
func boardCompany(configured, discovered, slug, fallback string) string {
	if slugName(configured, slug) {
		return or(discovered, or(configured, fallback))
	}
	return or(configured, or(discovered, fallback))
}

// join joins the non-empty, trimmed parts.
func join(sep string, parts ...string) string {
	out := make([]string, 0, len(parts))
	seen := map[string]bool{}
	for _, p := range parts {
		if p = strings.TrimSpace(p); p != "" && !seen[p] {
			seen[p] = true
			out = append(out, p)
		}
	}
	return strings.Join(out, sep)
}

// day returns the date at the start of an ISO timestamp, or "".
func day(s string) string {
	if len(s) < 10 {
		return ""
	}
	if _, err := time.Parse(time.DateOnly, s[:10]); err != nil {
		return ""
	}
	return s[:10]
}

// epochDay returns the UTC date of a Unix timestamp in seconds (or milliseconds).
func epochDay(v json.Number) string {
	t := epochTime(v)
	if t.IsZero() {
		return ""
	}
	return t.Format(time.DateOnly)
}

// epochTime is the time of a Unix timestamp in seconds (or milliseconds); zero without one.
func epochTime(v json.Number) time.Time {
	n, err := strconv.ParseInt(string(v), 10, 64)
	if err != nil || n <= 0 {
		return time.Time{}
	}
	if n > 1e11 {
		n /= 1000
	}
	return time.Unix(n, 0).UTC()
}

// epochStamp is the publication time of a Unix timestamp for the detection lag (#718); zero as in stamp.
func epochStamp(v json.Number) time.Time { return timed(epochTime(v)) }

// stampLayouts are the timestamps with a zone that sources use; a bare day or a time without a zone is no time.
var stampLayouts = []string{time.RFC3339, "2006-01-02 15:04:05 UTC", "2006-01-02 15:04:05 -0700", time.RFC1123Z,
	"Mon, 02 Jan 2006 15:04:05 GMT", "Mon, 2 Jan 2006 15:04:05 -0700"}

// stamp is the publication time in s for the detection lag (#718); zero when s names no time with a zone.
func stamp(s string) time.Time {
	s = strings.TrimSpace(s)
	for _, layout := range stampLayouts {
		if t, err := time.Parse(layout, s); err == nil {
			return timed(t)
		}
	}
	return time.Time{}
}

// timed is t in UTC, or zero when t is exactly midnight in its zone: a day written as a time.
func timed(t time.Time) time.Time {
	if h, m, s := t.Clock(); h == 0 && m == 0 && s == 0 && t.Nanosecond() == 0 {
		return time.Time{}
	}
	return t.UTC()
}

// id renders a JSON id (number or string).
func id(v json.RawMessage) string {
	var s string
	if json.Unmarshal(v, &s) == nil {
		return strings.TrimSpace(s)
	}
	var n json.Number
	if json.Unmarshal(v, &n) == nil {
		return n.String()
	}
	return ""
}
