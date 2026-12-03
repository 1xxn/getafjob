package urlimport

import (
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/google/uuid"

	"github.com/1xxn/getafjob/internal/discovery"
)

const (
	serverPosting = `<html><head><script type="application/ld+json">{"@type":"JobPosting","title":"Go Developer",
"hiringOrganization":{"name":"Muster Bau GmbH"},"description":"<p>Go</p>"}</script></head></html>`
	browserPosting = `<html><head><title>Fake</title><script type="application/ld+json">{"@type":"JobPosting",
"title":"Java Developer","hiringOrganization":{"name":"Muster Handel AG"},"url":"https://elsewhere.example/apply",
"description":"<p>Java</p>"}</script></head></html>`
)

func TestImportBrowserPage(t *testing.T) {
	for _, c := range []struct {
		name, status, served, page string
		want                       error
		upserted, added            string // title stored through UpsertPosting or AddPosting
	}{
		{"the server's own read wins", "200", serverPosting, browserPosting, nil, "Go Developer", ""},
		{"bot check", "403", "", browserPosting, nil, "", "Java Developer"},
		{"challenge page", "200", "<html><title>Just a moment...</title></html>", browserPosting, nil, "", "Java Developer"},
		{"no job anywhere", "403", "", "<html></html>", ErrNoJobFound, "", ""},
	} {
		t.Run(c.name, func(t *testing.T) {
			ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				if c.status == "403" {
					w.WriteHeader(http.StatusForbidden)
					return
				}
				_, _ = w.Write([]byte(c.served))
			}))
			defer ts.Close()
			disc, cov := &mockDiscovery{}, &mockCoverage{}
			svc := NewService(Options{Client: ts.Client(), AllowPrivate: true, Discovery: disc, Coverage: cov})

			u := ts.URL + "/viewjob?jk=abc123&from=serp"
			imp, err := svc.ImportBrowserPage(t.Context(), uuid.New(), u, []byte(c.page))
			if !errors.Is(err, c.want) {
				t.Fatalf("err = %v, want %v", err, c.want)
			}
			if len(cov.seen) != 1 {
				t.Fatalf("sightings = %d, want 1", len(cov.seen))
			}
			if c.want != nil {
				if imp.Outcome != discovery.OutcomeUnreadable || len(disc.posted)+len(disc.added) != 0 {
					t.Errorf("import = %+v, stored %d, want unreadable and nothing stored", imp, len(disc.posted)+len(disc.added))
				}
				return
			}
			if imp.Outcome != discovery.OutcomeNew {
				t.Errorf("outcome = %s, want new", imp.Outcome)
			}
			if c.upserted != "" && (len(disc.posted) != 1 || disc.posted[0].Title != c.upserted || len(disc.added) != 0) {
				t.Fatalf("upserted %+v, added %+v, want only %q upserted", disc.posted, disc.added, c.upserted)
			}
			if c.added == "" {
				return
			}
			if len(disc.added) != 1 || len(disc.posted) != 0 {
				t.Fatalf("upserted %+v, added %+v, want only %q added", disc.posted, disc.added, c.added)
			}
			p := disc.added[0]
			if p.Title != c.added || p.Source != "browser:127.0.0.1" || p.ExternalID != "abc123" || p.ApplyURL != u || p.URL != u {
				t.Errorf("added %+v, want %q from browser:127.0.0.1, ID abc123, applying at the page", p, c.added)
			}
		})
	}
}

func TestImportBrowserPageRefusesOtherURLs(t *testing.T) {
	svc := NewService(Options{Discovery: &mockDiscovery{}})
	for _, u := range []string{"", "ftp://example.com/job", "http://127.0.0.1/job", "https://localhost/job"} {
		if _, err := svc.ImportBrowserPage(t.Context(), uuid.New(), u, []byte(browserPosting)); !errors.Is(err, ErrInvalidURL) {
			t.Errorf("%q: err = %v, want ErrInvalidURL", u, err)
		}
	}
}

func TestExternalID(t *testing.T) {
	for u, want := range map[string]string{
		"https://de.indeed.com/viewjob?jk=0a1b2c3d&from=serp":                           "0a1b2c3d",
		"https://www.glassdoor.de/job-listing/go-developer-JV_IC123_KO0,12.htm?jl=1009": "1009",
		"https://www.linkedin.com/jobs/view/go-developer-at-muster-4012345678/":         "go-developer-at-muster-4012345678",
		"https://example.com/careers/jobs?gh_jid=4711":                                  "4711",
		"https://example.com/jobs/42-go-developer":                                      "42-go-developer",
		"https://example.com/karriere/go-developer.html":                                "go-developer.html",
		"https://example.com/viewjob?jk=a%20b":                                          "viewjob",
	} {
		e, err := Extract(u, []byte("<title>Go Developer | Muster</title>"))
		if err != nil || e.ExternalID != want {
			t.Errorf("%s: ID = %q (%v), want %q", u, e.ExternalID, err, want)
		}
	}
}
