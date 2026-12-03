package sources_test

import (
	"context"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/1xxn/getafjob/internal/discovery"
	"github.com/1xxn/getafjob/internal/discovery/adapters/sources"
)

// musterBauCareers is the careers board the finder makes of the fixture site.
const musterBauCareers = `{"employers":true,"pattern":"^https://muster-bau\\.example/karriere/stellen/[^/?#]+/?$",` +
	`"url":"https://muster-bau.example/karriere/"}`

func TestSiteFinder(t *testing.T) {
	ctx := context.Background()
	t.Run("careers page with job links", func(t *testing.T) {
		cl, r := client(t, "careers-links", map[string][]string{
			"GET https://muster-bau.example/robots.txt":                                  {"robots.txt"},
			"GET https://muster-bau.example/":                                            {"home.html"},
			"GET https://muster-bau.example/karriere/":                                   {"karriere.html"},
			"GET https://muster-bau.example/karriere/stellen/systemadministrator-linux/": {"job-admin.html"},
		})
		boards, err := sources.NewSiteFinder(cl).FindJobs(ctx, discovery.Site{Domain: "muster-bau.example"})
		if err != nil {
			t.Fatal(err)
		}
		want := discovery.Board{ATS: "careers", Slug: "muster-bau.example", Company: "Muster Bau GmbH", Config: []byte(musterBauCareers)}
		if len(boards) != 1 || boards[0].ATS != want.ATS || boards[0].Slug != want.Slug || boards[0].Company != want.Company ||
			string(boards[0].Config) != string(want.Config) {
			t.Fatalf("boards = %+v\nwant %+v (config %s)", boards, want, want.Config)
		}
		if slices.Contains(r.seen, "GET https://muster-bau.example/intern/karriere/") {
			t.Errorf("read a page robots.txt forbids: %v", r.seen)
		}
		if slices.Contains(r.seen, "GET https://muster-bau.example/wasserstellen") {
			t.Errorf("read a page that is no careers page: %v", r.seen)
		}
	})
	t.Run("embedded system", func(t *testing.T) {
		cl, _ := client(t, "careers-links", map[string][]string{
			"GET https://beispiel-handel.example/": {"handel-home.html"},
		})
		boards, err := sources.NewSiteFinder(cl).FindJobs(ctx, discovery.Site{Domain: "beispiel-handel.example", Company: "Beispiel Handel KG"})
		if err != nil || len(boards) != 1 || boards[0].ATS != "personio" || boards[0].Slug != "beispiel-handel" ||
			boards[0].Company != "Beispiel Handel KG" {
			t.Fatalf("boards = %+v, %v", boards, err)
		}
	})
	t.Run("robots.txt forbids us", func(t *testing.T) {
		cl, r := client(t, "careers-links", map[string][]string{
			"GET https://verboten.example/robots.txt": {"verboten-robots.txt"},
		})
		boards, err := sources.NewSiteFinder(cl).FindJobs(ctx, discovery.Site{Domain: "verboten.example"})
		if err != nil || len(boards) != 0 || len(r.seen) != 1 {
			t.Fatalf("boards = %+v, %v; requests %v", boards, err, r.seen)
		}
	})
	t.Run("site down", func(t *testing.T) {
		cl, _ := client(t, "careers-links", nil)
		if _, err := sources.NewSiteFinder(cl).FindJobs(ctx, discovery.Site{Domain: "down.example"}); err == nil {
			t.Fatal("no error for a site that does not answer")
		}
	})
	t.Run("bad domain", func(t *testing.T) {
		cl, r := client(t, "careers-links", nil)
		if _, err := sources.NewSiteFinder(cl).FindJobs(ctx, discovery.Site{Domain: "evil.example/x"}); err == nil || len(r.seen) > 0 {
			t.Fatalf("err %v, requests %v", err, r.seen)
		}
	})
}

func TestWebDataCommons(t *testing.T) {
	ctx := context.Background()
	const lookup = "/quads/classspecific/JobPosting/JobPosting_lookup.csv"
	cl, _ := client(t, "wdc", map[string][]string{
		"GET https://wdc.example/2026-12" + lookup: {"status:403"},
		"GET https://wdc.example/2025-12" + lookup: {"status:404"},
		"GET https://wdc.example/2024-12" + lookup: {"range:180", "lookup.csv"},
	})
	w := sources.NewWebDataCommons(cl).WithBase("https://wdc.example/", func() time.Time {
		return time.Date(2026, 12, 3, 0, 0, 0, 0, time.UTC)
	})
	release, err := w.Release(ctx)
	if err != nil || release != "2024-12" {
		t.Fatalf("release %q, %v", release, err)
	}
	sites, err := w.Sites(ctx, release)
	if err != nil {
		t.Fatal(err)
	}
	want := []discovery.Site{{Domain: "muster.de"}, {Domain: "beispiel.at"}, {Domain: "schweiz.ch"}}
	if !slices.Equal(sites, want) {
		t.Errorf("sites = %v, want %v", sites, want)
	}
	if _, err := w.Sites(ctx, "../x"); err == nil {
		t.Error("bad release accepted")
	}
}

func TestWikidata(t *testing.T) {
	ctx := context.Background()
	answers := []string{"companies.json"}
	for range 11 { // three countries, four kinds of company
		answers = append(answers, "empty.json")
	}
	cl, r := client(t, "wikidata", map[string][]string{"GET https://wdqs.example/sparql?*": answers})
	w := sources.NewWikidata(cl).WithBase("https://wdqs.example/sparql", func() time.Time {
		return time.Date(2026, 12, 3, 0, 0, 0, 0, time.UTC)
	})
	release, err := w.Release(ctx)
	if err != nil || release != "2026-12" {
		t.Fatalf("release %q, %v", release, err)
	}
	sites, err := w.Sites(ctx, release)
	if err != nil {
		t.Fatal(err)
	}
	want := []discovery.Site{{Domain: "muster.de", Company: "Muster AG"}, {Domain: "beispiel-labs.de", Company: "Beispiel Labs"},
		{Domain: "ohne-name.at"}}
	if !slices.Equal(sites, want) {
		t.Errorf("sites = %v, want %v", sites, want)
	}
	if len(r.seen) != 12 || !strings.Contains(r.seen[0], "format=json") || !strings.Contains(r.seen[0], "Q183") {
		t.Errorf("requests %v", r.seen)
	}
}
