package sources_test

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/1xxn/getafjob/internal/discovery"
	"github.com/1xxn/getafjob/internal/discovery/adapters/sources"
	"github.com/1xxn/getafjob/internal/platform/netguard"
)

// TestNetwork reads one public board per source from the real APIs: read-only, one source at a time, opt-in with
// GETAFJOB_NETWORK_TESTS=1 (nightly). It catches API changes the recorded responses cannot show.
func TestNetwork(t *testing.T) {
	if os.Getenv("GETAFJOB_NETWORK_TESTS") != "1" {
		t.Skip("set GETAFJOB_NETWORK_TESTS=1 to read the real APIs")
	}
	// The same patience as the worker: service.bund starts answering after about a minute.
	c := sources.NewClient(netguard.NewClient(netguard.ClientOptions{Timeout: 60 * time.Second})).
		WithSlowClient(netguard.NewClient(netguard.ClientOptions{Timeout: 4 * time.Minute, HeaderTimeout: 3 * time.Minute}))
	cases := map[string]func(*testing.T) discovery.Source{
		"greenhouse": func(t *testing.T) discovery.Source { return board(t, c, "greenhouse", "gitlab", "", "") },
		"ashby":      func(t *testing.T) discovery.Source { return board(t, c, "ashby", "linear", "", "") },
		"lever":      func(t *testing.T) discovery.Source { return board(t, c, "lever", "palantir", "", "") },
		"smartrecruiters": func(t *testing.T) discovery.Source {
			return board(t, c, "smartrecruiters", "BoschGroup", "", `{"max":100}`)
		},
		"workday": func(t *testing.T) discovery.Source {
			return board(t, c, "workday", "nvidia", "NVIDIA", `{"host":"nvidia.wd5.myworkdayjobs.com","site":"NVIDIAExternalCareerSite","max":40}`)
		},
		"arbeitnow":         func(*testing.T) discovery.Source { return sources.NewArbeitnow(c, 1) },
		"berlinstartupjobs": func(*testing.T) discovery.Source { return sources.NewBerlinStartupJobs(c) },
		"softgarden":        func(t *testing.T) discovery.Source { return board(t, c, "softgarden", "jambit", "", "") },
		"join":              func(t *testing.T) discovery.Source { return board(t, c, "join", "join", "", "") },
		"teamtailor":        func(t *testing.T) discovery.Source { return board(t, c, "teamtailor", "bunnynet", "", "") },
		"rexx":              func(t *testing.T) discovery.Source { return board(t, c, "rexx", "karriere-hse24-portal", "", "") },
		"umantis":           func(t *testing.T) discovery.Source { return board(t, c, "umantis", "recruitingapp-5181", "", "") },
		"dvinci":            func(t *testing.T) discovery.Source { return board(t, c, "dvinci", "realcore", "", "") },
		"concludis":         func(t *testing.T) discovery.Source { return board(t, c, "concludis", "hhla", "", "") },
		"coveto":            func(t *testing.T) discovery.Source { return board(t, c, "coveto", "k59791", "", "") },
		"heyrecruit":        func(t *testing.T) discovery.Source { return board(t, c, "heyrecruit", "wecon", "", "") },
		"onlyfy":            func(t *testing.T) discovery.Source { return board(t, c, "onlyfy", "vivawest", "", "") },
		"successfactors": func(t *testing.T) discovery.Source {
			return board(t, c, "successfactors", "rwe", "RWE", `{"host":"jobs.rwe.com","location":"Germany","max":25}`)
		},
		"himalayas": func(*testing.T) discovery.Source {
			s := sources.NewHimalayas(c, []string{"golang"}, "Germany")
			s.MaxPages = 1
			return s
		},
		"arbeitsagentur": func(*testing.T) discovery.Source {
			s := sources.NewArbeitsagentur(c, []string{"Softwareentwickler"}, []string{"Berlin"})
			s.MaxPages = 1
			s.Fields, s.FieldPages = sources.ITFields[:1], 1
			return s
		},
		"servicebund": func(*testing.T) discovery.Source { return sources.NewServiceBund(c) },
		"google":      func(*testing.T) discovery.Source { return sources.NewGoogle(c) },
		"atlassian":   func(*testing.T) discovery.Source { return sources.NewAtlassian(c) },
		"ibm":         func(*testing.T) discovery.Source { return sources.NewIBM(c, "Germany") },
		"apple": func(*testing.T) discovery.Source {
			s := sources.NewApple(c, "germany-DEU")
			s.MaxPages = 2
			return s
		},
		"netflix": func(t *testing.T) discovery.Source {
			return board(t, c, "eightfold", "netflix.com", "Netflix", `{"host":"explore.jobs.netflix.net","api":"v2","max":100}`)
		},
		"microsoft": func(t *testing.T) discovery.Source {
			return board(t, c, "eightfold", "microsoft.com", "Microsoft", `{"host":"apply.careers.microsoft.com","api":"pcsx","location":"Germany"}`)
		},
		"linkedin": func(*testing.T) discovery.Source {
			s := sources.NewLinkedIn(c, []string{"Platform Engineer"}, "Germany")
			s.MaxPages = 2
			return s
		},
		"xing": func(*testing.T) discovery.Source {
			s := sources.NewXING(c, []string{"Platform Engineer"}, []string{"Deutschland"})
			s.MaxPages = 2
			return s
		},
		"stepstone": func(*testing.T) discovery.Source {
			s := sources.NewStepStone(c, []string{"Platform Engineer"}, []string{"www.stepstone.de"})
			s.MaxPages = 2
			return s
		},
		"amazon": func(*testing.T) discovery.Source {
			s := sources.NewAmazon(c, []string{"software"}, "DEU")
			s.MaxPerQuery = 100
			return s
		},
	}
	if slug := os.Getenv("GETAFJOB_NETWORK_PERSONIO"); slug != "" {
		cases["personio"] = func(t *testing.T) discovery.Source { return board(t, c, "personio", slug, "", "") }
	}
	if slug := os.Getenv("GETAFJOB_NETWORK_RECRUITEE"); slug != "" {
		cases["recruitee"] = func(t *testing.T) discovery.Source { return board(t, c, "recruitee", slug, "", "") }
	}
	if slug := os.Getenv("GETAFJOB_NETWORK_WORKABLE"); slug != "" {
		cases["workable"] = func(t *testing.T) discovery.Source { return board(t, c, "workable", slug, "", "") }
	}
	for name, mk := range cases {
		t.Run(name, func(t *testing.T) {
			ctx, cancel := context.WithTimeout(context.Background(), 5*time.Minute)
			defer cancel()
			src := mk(t)
			b, err := src.Fetch(ctx)
			if limited(err) {
				// Some career APIs rate-limit CI addresses or answer them with a bot check; that says nothing about
				// the adapter.
				t.Skipf("rate limited upstream: %v", err)
			}
			if err != nil {
				t.Fatalf("fetch: %v", err)
			}
			valid := 0
			_, detailer := src.(discovery.Detailer)
			for _, p := range b.Postings {
				if discovery.ValidPosting(p) || (detailer && discovery.ValidStub(p)) {
					valid++
				}
			}
			if valid == 0 {
				t.Fatalf("no valid postings among %d", len(b.Postings))
			}
			t.Logf("%d postings (%d valid), complete %v", len(b.Postings), valid, b.Complete)
			if d, ok := src.(discovery.Detailer); ok {
				p := b.Postings[0]
				err := d.Details(ctx, &p)
				if limited(err) {
					t.Skipf("rate limited upstream: %v", err)
				}
				if err != nil || p.Description == "" || p.Title == "" {
					t.Fatalf("details: %v (title %q, description %d bytes)", err, p.Title, len(p.Description))
				}
				t.Logf("first: %s | %s | %s", p.Title, p.Company, p.Location)
			}
		})
	}
}

// TestNetworkCommonCrawl lists the Personio tenants of the newest Common Crawl index.
func TestNetworkCommonCrawl(t *testing.T) {
	if os.Getenv("GETAFJOB_NETWORK_TESTS") != "1" {
		t.Skip("set GETAFJOB_NETWORK_TESTS=1 to read the real APIs")
	}
	cc := sources.NewCommonCrawl(sources.NewClient(netguard.NewClient(netguard.ClientOptions{Timeout: 60 * time.Second})))
	ctx := context.Background()
	crawl, err := cc.Latest(ctx)
	if err != nil {
		t.Fatal(err)
	}
	got, err := cc.Tenants(ctx, crawl, []sources.TenantSystem{{Name: "personio", Prefix: "de,personio,jobs,", Supported: true}})
	if err != nil || len(got.Boards) < 100 {
		t.Fatalf("%s: %d boards, counts %v, %v", crawl, len(got.Boards), got.Counts, err)
	}
	t.Logf("%s: %d Personio boards", crawl, len(got.Boards))
}

// TestCatalog checks every catalog board against its live API: it must answer; boards without a job in Germany or
// remote for Germany today are logged. With GETAFJOB_CATALOG_FILE it reports on a candidate list (curation).
func TestCatalog(t *testing.T) {
	if os.Getenv("GETAFJOB_NETWORK_TESTS") != "1" {
		t.Skip("set GETAFJOB_NETWORK_TESTS=1 to read the real APIs")
	}
	boards, err := sources.Catalog()
	if err != nil {
		t.Fatal(err)
	}
	curate := os.Getenv("GETAFJOB_CATALOG_FILE")
	if curate != "" {
		b, err := os.ReadFile(curate)
		if err != nil {
			t.Fatal(err)
		}
		var c struct {
			Boards []sources.Board `json:"boards"`
		}
		if err := json.Unmarshal(b, &c); err != nil {
			t.Fatal(err)
		}
		boards = c.Boards
	}
	c := sources.NewClient(netguard.NewClient(netguard.ClientOptions{Timeout: 90 * time.Second}))
	seen := map[string]bool{}
	for _, b := range boards {
		key := b.ATS + ":" + strings.ToLower(b.Slug)
		if seen[key] {
			t.Errorf("duplicate board %s", key)
		}
		seen[key] = true
		src, err := sources.FromBoard(c, b)
		if err != nil {
			t.Errorf("%s: %v", key, err)
			continue
		}
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
		batch, err := src.Fetch(ctx)
		if d, ok := src.(discovery.Detailer); ok && err == nil && len(batch.Postings) > 0 && batch.Postings[0].Stub {
			// Stubs carry no location: one job page must read as a full posting, then the board counts as checked.
			p := batch.Postings[0]
			derr := d.Details(ctx, &p)
			cancel()
			switch {
			case curate != "":
				fmt.Printf("CANDIDATE %-16s %-28s %-24q stubs=%d details_err=%v title=%q location=%q\n",
					b.ATS, b.Slug, b.Company, len(batch.Postings), derr, p.Title, p.Location)
			case derr != nil || p.Title == "":
				t.Errorf("%s (%s): details of %s: %v", key, b.Company, p.URL, derr)
			}
			continue
		}
		relevant := 0
		for _, p := range batch.Postings {
			if discovery.ValidPosting(p) && discovery.InDACH(p) {
				relevant++
			}
		}
		switch {
		case curate != "":
			fmt.Printf("CANDIDATE %-16s %-28s %-24q err=%v total=%d relevant=%d\n", b.ATS, b.Slug, b.Company, err, len(batch.Postings), relevant)
		case limited(err):
			t.Logf("%s (%s): rate limited upstream: %v", key, b.Company, err)
		case err != nil:
			t.Errorf("%s (%s): %v", key, b.Company, err)
		case relevant == 0:
			// Openings change daily; a board without one today is reported, not failed.
			t.Logf("%s (%s): no job in Germany or remote among %d today", key, b.Company, len(batch.Postings))
		}
		cancel()
		time.Sleep(500 * time.Millisecond)
	}
}

// limited reports a rate limit, a bot check or a dropped connection upstream (StepStone resets CI addresses).
func limited(err error) bool {
	var se *discovery.SourceError
	return sources.Status(err) == http.StatusTooManyRequests ||
		(errors.As(err, &se) && (se.Code == sources.BotCheck || se.Code == "network_reset"))
}
