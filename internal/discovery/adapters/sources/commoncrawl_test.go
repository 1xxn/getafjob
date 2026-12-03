package sources_test

import (
	"bytes"
	"compress/gzip"
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/1xxn/getafjob/internal/discovery/adapters/sources"
)

// ccIndex builds a URL index: cdx-00000.gz holds the given blocks as gzip members, cluster.idx names their first
// keys between many filler lines, so the binary search has work to do.
func ccIndex(t *testing.T, blocks [][]string) (cluster, cdx []byte) {
	t.Helper()
	var c, d bytes.Buffer
	for i := range 20000 {
		fmt.Fprintf(&c, "aa,filler,%06d)/ 20261101000000\tcdx-00000.gz\t0\t100\t%d\n", i, i)
	}
	for _, lines := range blocks {
		var z bytes.Buffer
		w := gzip.NewWriter(&z)
		for _, l := range lines {
			_, _ = w.Write([]byte(l + "\n"))
		}
		if err := w.Close(); err != nil {
			t.Fatal(err)
		}
		key, _, _ := strings.Cut(lines[0], " ")
		fmt.Fprintf(&c, "%s 20261101000000\tcdx-00000.gz\t%d\t%d\t1\n", key, d.Len(), z.Len())
		d.Write(z.Bytes())
	}
	for i := range 20000 {
		fmt.Fprintf(&c, "zz,filler,%06d)/ 20261101000000\tcdx-00000.gz\t0\t100\t%d\n", i, i)
	}
	return c.Bytes(), d.Bytes()
}

func ccLine(key, url, status string) string {
	return fmt.Sprintf(`%s 20261101000000 {"url": %q, "status": %q, "mime": "text/html"}`, key, url, status)
}

type ccServer struct {
	files map[string][]byte
	paths []string
}

func (s *ccServer) RoundTrip(r *http.Request) (*http.Response, error) {
	s.paths = append(s.paths, r.URL.Host+r.URL.Path)
	b, ok := s.files[r.URL.Host+r.URL.Path]
	if !ok {
		return &http.Response{StatusCode: http.StatusNotFound, Body: http.NoBody, Request: r}, nil
	}
	rec := httptest.NewRecorder()
	http.ServeContent(rec, r, "", time.Time{}, bytes.NewReader(b))
	return rec.Result(), nil
}

func TestCommonCrawlTenants(t *testing.T) {
	cluster, cdx := ccIndex(t, [][]string{
		{ccLine("com,example)/", "https://example.com/", "200"),
			ccLine("com,teamtailor,acme)/jobs", "https://acme.teamtailor.com/jobs", "200")},
		{ccLine("com,teamtailor,beta)/", "https://beta.teamtailor.com/", "200"),
			ccLine("com,teamtailor,beta)/jobs/1", "https://beta.teamtailor.com/jobs/1", "200"),
			ccLine("com,teamtailor,gone)/", "https://gone.teamtailor.com/", "404"),
			ccLine("de,personio,jobs,muster)/", "https://muster.jobs.personio.de/", "200")},
		{ccLine("de,personio,jobs,muster)/job/1", "https://muster.jobs.personio.de/job/1", "200"),
			ccLine("de,personio,jobs,www)/", "https://www.jobs.personio.de/", "200"),
			ccLine("io,greenhouse,job-boards)/acme", "https://job-boards.greenhouse.io/acme", "200")},
		{ccLine("io,greenhouse,job-boards)/acme/jobs/1", "https://job-boards.greenhouse.io/acme/jobs/1", "200"),
			ccLine("io,greenhouse,job-boards)/embed/job_board?for=Beta", "https://job-boards.greenhouse.io/embed/job_board?for=Beta", "301"),
			ccLine("io,other)/", "https://other.io/", "200")},
		{ccLine("io,other)/x", "https://other.io/x", "200")},
	})
	idx := "data.commoncrawl.org/cc-index/collections/CC-MAIN-2026-47/indexes/"
	srv := &ccServer{files: map[string][]byte{
		"index.commoncrawl.org/collinfo.json": []byte(`[{"id": "CC-MAIN-2026-47"}, {"id": "CC-MAIN-2026-43"}]`),
		idx + "cluster.idx":                   cluster,
		idx + "cdx-00000.gz":                  cdx,
	}}
	cc := sources.NewCommonCrawl(sources.NewClient(&http.Client{Transport: srv}).WithoutWaiting())
	ctx := context.Background()
	crawl, err := cc.Latest(ctx)
	if err != nil || crawl != "CC-MAIN-2026-47" {
		t.Fatalf("Latest = %q, %v", crawl, err)
	}
	systems := []sources.TenantSystem{{"teamtailor", "com,teamtailor,", false}, {"personio", "de,personio,jobs,", true},
		{"greenhouse", "io,greenhouse,job-boards)/", true}}
	got, err := cc.Tenants(ctx, crawl, systems)
	if err != nil {
		t.Fatal(err)
	}
	if want := map[string]int{"teamtailor": 2, "personio": 1, "greenhouse": 2}; fmt.Sprint(got.Counts) != fmt.Sprint(want) {
		t.Errorf("counts = %v, want %v", got.Counts, want)
	}
	var boards []string
	for _, b := range got.Boards {
		boards = append(boards, b.ATS+":"+b.Slug)
	}
	if want := []string{"personio:muster", "greenhouse:acme", "greenhouse:Beta"}; !slices.Equal(boards, want) {
		t.Errorf("boards = %v, want %v", boards, want)
	}
	reads := 0
	for _, p := range srv.paths {
		if strings.HasSuffix(p, "cdx-00000.gz") {
			reads++
		}
	}
	if reads != 6 { // two blocks per system: the one before the prefix and the one starting with it
		t.Errorf("%d block reads, want 6", reads)
	}
	if _, err := cc.Tenants(ctx, "../etc", systems); err == nil {
		t.Error("a bad crawl name was read")
	}
}

func TestCommonCrawlLatestRejectsBadIDs(t *testing.T) {
	srv := &ccServer{files: map[string][]byte{"index.commoncrawl.org/collinfo.json": []byte(`[{"id": "../x"}]`)}}
	cc := sources.NewCommonCrawl(sources.NewClient(&http.Client{Transport: srv}).WithoutWaiting())
	if _, err := cc.Latest(context.Background()); err == nil {
		t.Error("a bad crawl id was accepted")
	}
}
