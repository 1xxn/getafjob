package sources_test

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/1xxn/getafjob/internal/discovery"
	"github.com/1xxn/getafjob/internal/discovery/adapters/sources"
)

// recorder answers every request with page(r) and keeps the requested URLs.
type recorder struct {
	mu   sync.Mutex
	urls []*url.URL
	page func(*http.Request) (int, string)
}

func (rc *recorder) client() *sources.Client {
	rt := portalRoundTripper(func(r *http.Request) (*http.Response, error) {
		rc.mu.Lock()
		rc.urls = append(rc.urls, r.URL)
		rc.mu.Unlock()
		code, body := rc.page(r)
		return &http.Response{StatusCode: code, Header: http.Header{"Content-Type": {"text/html"}},
			Body: io.NopCloser(strings.NewReader(body)), Request: r}, nil
	})
	return sources.NewClient(&http.Client{Transport: rt}).WithoutWaiting()
}

// xingPage builds a XING result page with n jobs starting at id first: window.crate is a JavaScript object, so it
// carries an undefined value like the real page.
func xingPage(first, n int) string {
	var jobs []string
	for i := range n {
		id := first + i
		apply := `{"__typename":"JobXingCustomApplication"}`
		salary := "null"
		if i == 0 {
			apply = fmt.Sprintf(`{"__typename":"UrlApplication","applyUrl":"https://muster-%d.jobs.personio.de/job/%d"}`, id, id)
			salary = `{"__typename":"SalaryRange","currency":"EUR","minimum":60000,"maximum":75000}`
		}
		jobs = append(jobs, fmt.Sprintf(`"VisibleJob:%d.abc":{"__typename":"VisibleJob","id":"%d.abc","title":"Platform Engineer %d (m/w/d)",`+
			`"url":"https://www.xing.com/jobs/berlin-platform-engineer-%d","refreshedAt":"2026-11-27T16:29:41Z",`+
			`"locations":[{"__typename":"JobLocation","city":"Berlin"},{"__typename":"JobLocation","city":"Hamburg"},{"__typename":"JobLocation","city":"Berlin"}],`+
			`"companyInfo":{"__typename":"JobCompanyInfo","companyNameOverride":"Muster GmbH %d","company":{"__ref":"Company:1"}},`+
			`"salary":%s,"application":%s,"summaryV2":{"content":{"keyResponsibilities":["Plattform betreiben","Deployments automatisieren"]}}}`,
			id, id, id, id, id, salary, apply))
	}
	crate := `{"assetsBaseUrl":"https://static.example.org","activeThemeCookie":undefined,"serverData":{"APOLLO_STATE":{` +
		`"Company:1":{"__typename":"Company","id":"1"},` + strings.Join(jobs, ",") + `}}}`
	return `<html><head><script id="runtime-config">window.crate=` + crate + `;</script></head><body></body></html>`
}

// XING reads every result page until one comes up short, with the employer's link, the salary and the country
// of the search; each location is its own search (#675).
func TestXING(t *testing.T) {
	rc := &recorder{page: func(r *http.Request) (int, string) {
		if r.URL.Query().Get("page") == "2" {
			return http.StatusOK, xingPage(2000, 3)
		}
		return http.StatusOK, xingPage(1000, 20)
	}}
	s := sources.NewXING(rc.client(), []string{"Platform Engineer"}, []string{"Deutschland"})
	s.Pause = 0
	b, err := s.Fetch(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if len(b.Postings) != 23 || len(rc.urls) != 2 || b.Complete {
		t.Fatalf("%d postings from %d pages, complete %v", len(b.Postings), len(rc.urls), b.Complete)
	}
	q := rc.urls[0].Query()
	if rc.urls[0].Host != "www.xing.com" || rc.urls[0].Path != "/jobs/search/ki" || q.Get("keywords") != "Platform Engineer" ||
		q.Get("location") != "Deutschland" || q.Has("page") || rc.urls[1].Query().Get("page") != "2" {
		t.Errorf("requests %v", rc.urls)
	}
	var p discovery.Posting
	for _, x := range b.Postings {
		if x.ExternalID == "1000" {
			p = x
		}
	}
	if p.Company != "Muster GmbH 1000" || p.Title != "Platform Engineer 1000 (m/w/d)" || p.Location != "Berlin; Hamburg, Germany" ||
		p.ApplyURL != "https://muster-1000.jobs.personio.de/job/1000" || p.SalaryMin != 60000 || p.SalaryMax != 75000 ||
		p.SalaryCurrency != "EUR" || p.Posted != "2026-11-27" || p.URL != "https://www.xing.com/jobs/berlin-platform-engineer-1000" ||
		!strings.Contains(p.Description, "Plattform betreiben") || !discovery.ValidPosting(p) {
		t.Errorf("posting = %+v", p)
	}
	for _, x := range b.Postings {
		if x.ExternalID == "1001" && x.ApplyURL != "" {
			t.Errorf("an application on XING itself has no employer link: %+v", x)
		}
	}
}

// stepStonePage builds a StepStone result page: one main result and one related job StepStone appends.
func stepStonePage(id, pages int) string {
	state := fmt.Sprintf(`{"searchResults":{"items":[`+
		`{"id":%d,"title":"Platform Engineer (m/w/d)","url":"https://www.stepstone.de/stellenangebote--Platform-Engineer-Muster-GmbH--%d-inline.html?rltr=1_1_25","companyName":"Muster GmbH","location":"Leipzig","datePosted":"2026-12-01T20:48:15.57Z","textSnippet":"Kubernetes betreiben.","workFromHome":"partial","section":"main"},`+
		`{"id":%d,"title":"Cloud Engineer","url":"https://www.stepstone.de/stellenangebote--x--1.html","companyName":"Beispiel AG","location":"Köln","section":"semantic"}],`+
		`"unifiedPagination":{"page":1,"pageCount":%d}}}`, id, id, id+1, pages)
	return `<html><script>window.__PRELOADED_STATE__ = window.__PRELOADED_STATE__ || {};` +
		`window.__PRELOADED_STATE__["app-unifiedResultlist"] = ` + state + `;</script></html>`
}

// StepStone reads every page StepStone counts, keeps only its main results and drops the tracking of the links.
func TestStepStone(t *testing.T) {
	rc := &recorder{page: func(r *http.Request) (int, string) {
		if r.URL.Query().Get("page") == "2" {
			return http.StatusOK, stepStonePage(200, 2)
		}
		return http.StatusOK, stepStonePage(100, 2)
	}}
	s := sources.NewStepStone(rc.client(), []string{"Platform Engineer", "Entwickler für Go"}, []string{"www.stepstone.de"})
	s.Pause = 0
	b, err := s.Fetch(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if len(rc.urls) != 4 || rc.urls[0].Path != "/jobs/platform-engineer" || rc.urls[1].Query().Get("page") != "2" ||
		rc.urls[2].Path != "/jobs/entwickler-fuer-go" {
		t.Errorf("requests %v", rc.urls)
	}
	if len(b.Postings) != 2 {
		t.Fatalf("postings = %+v", b.Postings)
	}
	p := b.Postings[0]
	if p.ExternalID != "100" || p.Company != "Muster GmbH" || p.Location != "Leipzig, Germany" || p.Posted != "2026-12-01" ||
		!p.PostedAt.Equal(time.Date(2026, 12, 1, 20, 48, 15, 570_000_000, time.UTC)) ||
		p.URL != "https://www.stepstone.de/stellenangebote--Platform-Engineer-Muster-GmbH--100-inline.html" ||
		p.Workplace != discovery.WorkplaceHybrid || p.Description != "Kubernetes betreiben." || !discovery.ValidPosting(p) {
		t.Errorf("posting = %+v", p)
	}
}

// A page without the result state is a check page, not an empty result: the source is down and says so. A result page
// without jobs is no error.
func TestStepStoneCheckPage(t *testing.T) {
	for page, want := range map[string]string{
		"<html><body>One moment, please</body></html>": sources.BotCheck,
		`<html><script>window.__PRELOADED_STATE__["app-unifiedResultlist"] = {"searchResults":{"items":[]}};</script></html>`: "",
	} {
		rc := &recorder{page: func(*http.Request) (int, string) { return http.StatusOK, page }}
		s := sources.NewStepStone(rc.client(), []string{"Platform Engineer"}, []string{"www.stepstone.de"})
		s.Pause = 0
		_, err := s.Fetch(context.Background())
		var se *discovery.SourceError
		if got := ""; errors.As(err, &se) {
			got = se.Code
			if got != want {
				t.Errorf("code %q, want %q", got, want)
			}
		} else if err != nil || want != "" {
			t.Errorf("err = %v, want code %q", err, want)
		}
	}
}

// The job page's JobPosting gives XING and StepStone postings their full description.
func TestPortalDetails(t *testing.T) {
	page := `<html><script type="application/ld+json">{"@context":"https://schema.org","@type":"JobPosting",` +
		`"title":"Platform Engineer","description":"<p>Du betreibst unsere Plattform mit Kubernetes und Go.</p>",` +
		`"datePosted":"2026-11-20","hiringOrganization":{"@type":"Organization","name":"Muster GmbH"}}</script></html>`
	rc := &recorder{page: func(*http.Request) (int, string) { return http.StatusOK, page }}
	for _, d := range []discovery.Detailer{sources.NewXING(rc.client(), nil, nil), sources.NewStepStone(rc.client(), nil, nil)} {
		p := discovery.Posting{URL: "https://www.xing.com/jobs/1", Description: "kurz"}
		if err := d.Details(context.Background(), &p); err != nil || !strings.Contains(p.Description, "Kubernetes und Go") ||
			p.Posted != "2026-11-20" {
			t.Errorf("%T: %+v, %v", d, p, err)
		}
	}
}

// LinkedIn reads the jobs of the last 30 days, newest first, and searches the remote locations with the workplace
// filter.
func TestLinkedInDeep(t *testing.T) {
	rc := &recorder{page: func(*http.Request) (int, string) { return http.StatusOK, "<ul></ul>" }}
	s := sources.NewLinkedIn(rc.client(), []string{"Platform Engineer"}, "Germany")
	s.Locations = []string{"Germany", "Austria"}
	s.Remote = []string{"European Union"}
	s.Pause = 0
	if _, err := s.Fetch(context.Background()); err != nil {
		t.Fatal(err)
	}
	if s.MaxPages != 100 || len(rc.urls) != 3 {
		t.Fatalf("max pages %d, requests %v", s.MaxPages, rc.urls)
	}
	for i, u := range rc.urls {
		q := u.Query()
		remote := q.Get("f_WT") == "2"
		if q.Get("sortBy") != "DD" || q.Get("f_TPR") != "r2592000" || remote != (i == 2) ||
			(remote && q.Get("location") != "European Union") {
			t.Errorf("request %d: %v", i, q)
		}
	}
}

// The watch pass asks for the postings of the last day only (ADR 0039).
func TestLinkedInDays(t *testing.T) {
	rc := &recorder{page: func(*http.Request) (int, string) { return http.StatusOK, "<ul></ul>" }}
	s := sources.NewLinkedIn(rc.client(), []string{"Platform Engineer"}, "Germany")
	s.Days, s.Pause = 1, 0
	if _, err := s.Fetch(context.Background()); err != nil {
		t.Fatal(err)
	}
	if len(rc.urls) != 1 || rc.urls[0].Query().Get("f_TPR") != "r86400" {
		t.Fatalf("requests %v", rc.urls)
	}
}

// LinkedIn serves 10 jobs a page: the next page starts after them, and the searches advance in turns until each
// comes back empty.
func TestLinkedInPagesInTurns(t *testing.T) {
	rc := &recorder{page: func(r *http.Request) (int, string) {
		q := r.URL.Query()
		start, _ := strconv.Atoi(q.Get("start"))
		if start >= 20 {
			return http.StatusOK, "<ul></ul>"
		}
		var b strings.Builder
		for i := range 10 {
			id := map[string]int{"Germany": 1, "Austria": 2}[q.Get("location")]*1000 + start + i
			fmt.Fprintf(&b, `<li><div data-entity-urn="urn:li:jobPosting:%d"><h3 class="base-search-card__title">Platform Engineer</h3>`+
				`<h4 class="base-search-card__subtitle">Muster GmbH</h4></div></li>`, id)
		}
		return http.StatusOK, "<ul>" + b.String() + "</ul>"
	}}
	s := sources.NewLinkedIn(rc.client(), []string{"Platform Engineer"}, "Germany")
	s.Locations = []string{"Germany", "Austria"}
	s.Pause = 0
	b, err := s.Fetch(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	var got []string
	for _, u := range rc.urls {
		got = append(got, u.Query().Get("location")+"@"+u.Query().Get("start"))
	}
	want := "Germany@0 Austria@0 Germany@10 Austria@10 Germany@20 Austria@20"
	if strings.Join(got, " ") != want || len(b.Postings) != 40 {
		t.Errorf("requests %v, %d postings; want %s and 40", got, len(b.Postings), want)
	}
}

// A portal stops reading when its time is up and keeps what it has.
func TestPortalBudget(t *testing.T) {
	rc := &recorder{page: func(*http.Request) (int, string) {
		time.Sleep(30 * time.Millisecond) // more than the coarsest clock (Windows)
		return http.StatusOK, xingPage(1000, 20)
	}}
	s := sources.NewXING(rc.client(), []string{"Platform Engineer"}, []string{"Deutschland"})
	s.Pause, s.Budget = 0, time.Millisecond
	b, err := s.Fetch(context.Background())
	if err != nil || len(rc.urls) > 1 || b.Complete {
		t.Errorf("%d requests, %v", len(rc.urls), err)
	}
}
