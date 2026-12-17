package app

import (
	"context"
	"io"
	"log/slog"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/1xxn/getafjob/internal/discovery"
	"github.com/1xxn/getafjob/internal/discovery/adapters/sources"
	"github.com/1xxn/getafjob/internal/platform/db/dbtest"
)

type fakeBoards []discovery.Board

func (f fakeBoards) CrawlBoards(context.Context, time.Time) ([]discovery.Board, error) { return f, nil }

func names(srcs []discovery.Source) string {
	out := make([]string, len(srcs))
	for i, s := range srcs {
		out[i] = s.Name()
	}
	return strings.Join(out, " ")
}

func TestCrawlSources(t *testing.T) {
	c := sources.NewClient(http.DefaultClient)
	logger := slog.New(slog.NewTextHandler(io.Discard, nil))
	boards := fakeBoards{
		{ID: 1, ATS: "greenhouse", Slug: "acme", Company: "ACME"},
		{ID: 2, ATS: "personio", Slug: "evil.example.org/x", Company: "Bad"}, // skipped
		{ID: 3, ATS: "workday", Slug: "muster", Company: "Muster", Config: []byte(`{"host":"muster.wd3.myworkdayjobs.com","site":"External"}`)},
	}
	cases := []struct {
		terms   searchTerms
		portals []string
		want    string
	}{
		{searchTerms{}, []string{"linkedin"}, "google apple:germany-DEU apple:switzerland-CHE apple:austria-AUT arbeitnow amazon atlassian ibm berlinstartupjobs arbeitsagentur servicebund greenhouse:acme workday:muster/External"},
		{searchTerms{Queries: []string{"Go"}}, []string{"linkedin"}, "google apple:germany-DEU apple:switzerland-CHE apple:austria-AUT arbeitnow amazon atlassian ibm berlinstartupjobs arbeitsagentur servicebund himalayas linkedin greenhouse:acme workday:muster/External"},
		{searchTerms{Queries: []string{"Go"}}, nil, "google apple:germany-DEU apple:switzerland-CHE apple:austria-AUT arbeitnow amazon atlassian ibm berlinstartupjobs arbeitsagentur servicebund himalayas greenhouse:acme workday:muster/External"},
		{searchTerms{Queries: []string{"Go"}, Cities: []string{"Berlin"}}, []string{"linkedin", "indeed", "glassdoor"},
			"google apple:germany-DEU apple:switzerland-CHE apple:austria-AUT arbeitnow amazon atlassian ibm berlinstartupjobs arbeitsagentur servicebund himalayas linkedin indeed glassdoor greenhouse:acme workday:muster/External"},
		{searchTerms{Queries: []string{"Go"}}, []string{"linkedin", "xing", "stepstone"},
			"google apple:germany-DEU apple:switzerland-CHE apple:austria-AUT arbeitnow amazon atlassian ibm berlinstartupjobs arbeitsagentur servicebund himalayas linkedin xing stepstone greenhouse:acme workday:muster/External"},
	}
	for _, tc := range cases {
		got, _, err := crawlSources(context.Background(), c, boards, tc.terms, tc.portals, logger)
		if err != nil || names(got) != tc.want {
			t.Errorf("sources = %q, %v; want %q", names(got), err, tc.want)
		}
	}
}

func TestAdminCrawl(t *testing.T) {
	url, pw := dbtest.AppURL(t)
	vars := map[string]string{
		"GETAFJOB_DATABASE_URL":      url.Reveal(),
		"GETAFJOB_DATABASE_PASSWORD": pw.Reveal(),
	}
	for i, want := range []string{"crawl queued (job ", "a manual crawl is already queued or running"} {
		env, out, errb := testEnv(vars)
		if code := Main(t.Context(), []string{"admin", "crawl"}, env); code != ExitOK || !strings.HasPrefix(out.String(), want) {
			t.Fatalf("run %d: code %d, out %q, err %q", i+1, code, out.String(), errb.String())
		}
	}
}

func TestBoardStates(t *testing.T) {
	at := time.Date(2026, 12, 3, 12, 0, 0, 0, time.UTC)
	boards := map[string]discovery.Board{
		"greenhouse:acme": {ID: 1}, "lever:umbrella": {ID: 2, Registry: discovery.RegistryEntry{State: discovery.ITListed}},
		"ashby:globex": {ID: 3, Registry: discovery.RegistryEntry{State: discovery.ITListed}},
	}
	rep := discovery.Report{
		Errors:     map[string]string{"lever:umbrella": "http_503"},
		Validators: map[string]discovery.Validators{"greenhouse:acme": {ETag: `"a"`}},
		Outcomes: map[string]discovery.SourceOutcome{"greenhouse:acme": {ITJobs: 2}, "lever:umbrella": {Error: "http_503"},
			"ashby:globex": {}},
	}
	got := boardStates(boards, rep, at)
	type row struct {
		id       int64
		err      string
		etag     string
		state    discovery.ITState
		failures int
		next     bool
	}
	want := []row{{1, "", `"a"`, discovery.ITListed, 0, false}, {2, "http_503", "", discovery.ITListed, 1, false},
		{3, "", "", discovery.ITNone, 0, true}}
	if len(got) != len(want) {
		t.Fatalf("states = %+v", got)
	}
	for i, g := range got {
		r := row{g.ID, g.Error, g.Validators.ETag, g.Registry.State, g.Registry.Failures, g.Registry.NextCheck != nil}
		if r != want[i] {
			t.Errorf("state %d = %+v, want %+v", i, r, want[i])
		}
	}
}
