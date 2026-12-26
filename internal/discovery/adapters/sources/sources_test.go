package sources_test

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"flag"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"testing"

	"github.com/1xxn/getafjob/internal/discovery"
	"github.com/1xxn/getafjob/internal/discovery/adapters/sources"
)

var update = flag.Bool("update", false, "rewrite golden files")

// replay answers requests from recorded (fictional) responses: "METHOD URL" → files served in order. Unknown
// requests get 404.
type replay struct {
	t      *testing.T
	dir    string
	mu     sync.Mutex
	routes map[string][]string
	seen   []string
}

func (r *replay) RoundTrip(req *http.Request) (*http.Response, error) {
	if ua := req.Header.Get("User-Agent"); !strings.HasPrefix(ua, "getafjob/") {
		r.t.Errorf("User-Agent = %q", ua)
	}
	for _, api := range []string{"/wday/cxs/", "/api/pcsx/", "/api/apply/v2/"} { // Workday and Eightfold
		if l := req.Header.Get("Accept-Language"); strings.Contains(req.URL.Path, api) && l != "en" {
			r.t.Errorf("%s: Accept-Language = %q, want en", req.URL, l)
		}
	}
	key := req.Method + " " + req.URL.String()
	r.mu.Lock()
	r.seen = append(r.seen, key)
	files := r.routes[key]
	if len(files) == 0 { // a route ending in "*" answers every address it starts
		for k, f := range r.routes {
			if p, ok := strings.CutSuffix(k, "*"); ok && len(f) > 0 && strings.HasPrefix(key, p) {
				key, files = k, f
				break
			}
		}
	}
	var file string
	if len(files) > 0 {
		file, r.routes[key] = files[0], files[1:]
	}
	r.mu.Unlock()
	if file == "" {
		return &http.Response{StatusCode: http.StatusNotFound, Body: io.NopCloser(strings.NewReader("")), Request: req}, nil
	}
	if strings.HasPrefix(file, "status:") {
		code := map[string]int{"status:403": 403, "status:404": 404, "status:429": 429, "status:500": 500}[file]
		return &http.Response{StatusCode: code, Header: http.Header{}, Body: io.NopCloser(strings.NewReader("")), Request: req}, nil
	}
	if size, ok := strings.CutPrefix(file, "range:"); ok { // a range answer: the first byte of a file of size
		return &http.Response{StatusCode: http.StatusPartialContent, Header: http.Header{"Content-Range": {"bytes 0-0/" + size}},
			Body: io.NopCloser(strings.NewReader("x")), Request: req}, nil
	}
	b, err := os.ReadFile(filepath.Join(r.dir, file))
	if err != nil {
		r.t.Fatal(err)
	}
	return &http.Response{StatusCode: http.StatusOK, Header: http.Header{}, Body: io.NopCloser(bytes.NewReader(b)), Request: req}, nil
}

func client(t *testing.T, dir string, routes map[string][]string) (*sources.Client, *replay) {
	t.Helper()
	r := &replay{t: t, dir: filepath.Join("testdata", dir), routes: routes}
	return sources.NewClient(&http.Client{Transport: r}).WithoutWaiting(), r
}

// result is what a golden file holds: the batch and, for sources with details, the postings after Details.
type result struct {
	Complete bool                `json:"complete"`
	Postings []discovery.Posting `json:"postings"`
}

func golden(t *testing.T, dir string, got result) {
	t.Helper()
	b, err := json.MarshalIndent(got, "", "  ")
	if err != nil {
		t.Fatal(err)
	}
	b = append(b, '\n')
	path := filepath.Join("testdata", dir, "golden.json")
	if *update {
		if err := os.WriteFile(path, b, 0o644); err != nil {
			t.Fatal(err)
		}
		return
	}
	want, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("%v (run with -update)", err)
	}
	if !bytes.Equal(bytes.ReplaceAll(want, []byte("\r\n"), []byte("\n")), b) {
		t.Errorf("%s differs from the golden file (run with -update and review the diff):\n%s", dir, b)
	}
}

func run(t *testing.T, src discovery.Source) result {
	t.Helper()
	ctx := context.Background()
	batch, err := src.Fetch(ctx)
	if err != nil {
		t.Fatalf("fetch: %v", err)
	}
	if d, ok := src.(discovery.Detailer); ok {
		for i := range batch.Postings {
			if !discovery.ValidStub(batch.Postings[i]) && batch.Postings[i].Stub {
				t.Errorf("invalid stub %+v", batch.Postings[i])
			}
			if err := d.Details(ctx, &batch.Postings[i]); err != nil {
				t.Fatalf("details %s: %v", batch.Postings[i].ExternalID, err)
			}
			batch.Postings[i].Stub = false // as the crawl does after details
		}
	}
	for _, p := range batch.Postings {
		if !discovery.ValidPosting(p) || p.Source != src.Name() {
			t.Errorf("invalid posting %+v", p)
		}
	}
	return result{Complete: batch.Complete, Postings: batch.Postings}
}

func board(t *testing.T, c *sources.Client, ats, slug, company, cfg string) discovery.Source {
	t.Helper()
	b := sources.Board{ATS: ats, Slug: slug, Company: company}
	if cfg != "" {
		b.Config = json.RawMessage(cfg)
	}
	src, err := sources.FromBoard(c, b)
	if err != nil {
		t.Fatal(err)
	}
	return src
}

func TestSources(t *testing.T) {
	type tc struct {
		dir    string
		routes map[string][]string
		source func(*testing.T, *sources.Client) discovery.Source
	}
	cases := []tc{
		{"greenhouse", map[string][]string{
			"GET https://boards-api.greenhouse.io/v1/boards/acme":                                         {"board.json"},
			"GET https://boards-api.greenhouse.io/v1/boards/acme/jobs?content=true&pay_transparency=true": {"jobs.json"},
		}, func(t *testing.T, c *sources.Client) discovery.Source {
			return board(t, c, "greenhouse", "acme", "", "")
		}},
		{"ashby", map[string][]string{
			"GET https://api.ashbyhq.com/posting-api/job-board/beispiel?includeCompensation=true": {"board.json"},
		}, func(t *testing.T, c *sources.Client) discovery.Source {
			return board(t, c, "ashby", "beispiel", "Beispiel Labs", "")
		}},
		{"lever", map[string][]string{
			// the global host does not know the board (404), the EU host does
			"GET https://api.eu.lever.co/v0/postings/musterfirma?mode=json": {"postings.json"},
		}, func(t *testing.T, c *sources.Client) discovery.Source {
			return board(t, c, "lever", "musterfirma", "", "")
		}},
		{"smartrecruiters", map[string][]string{
			"GET https://api.smartrecruiters.com/v1/companies/Musterwerk/postings?limit=100&offset=0": {"page1.json"},
			"GET https://api.smartrecruiters.com/v1/companies/Musterwerk/postings?limit=100&offset=2": {"page2.json"},
			"GET https://api.smartrecruiters.com/v1/companies/Musterwerk/postings/744000000000001":    {"detail1.json"},
			"GET https://api.smartrecruiters.com/v1/companies/Musterwerk/postings/744000000000002":    {"detail2.json"},
			"GET https://api.smartrecruiters.com/v1/companies/Musterwerk/postings/744000000000003":    {"detail1.json"},
		}, func(t *testing.T, c *sources.Client) discovery.Source {
			return board(t, c, "smartrecruiters", "Musterwerk", "", "")
		}},
		{"personio", map[string][]string{
			"GET https://musterhaus.jobs.personio.de/xml?language=de": {"feed.xml"},
		}, func(t *testing.T, c *sources.Client) discovery.Source {
			return board(t, c, "personio", "musterhaus", "", "")
		}},
		{"recruitee", map[string][]string{
			"GET https://beispielbau.recruitee.com/api/offers/": {"offers.json"},
		}, func(t *testing.T, c *sources.Client) discovery.Source {
			return board(t, c, "recruitee", "beispielbau", "", "")
		}},
		{"teamtailor", map[string][]string{
			"GET https://musterwolke.teamtailor.com/jobs.json":        {"feed.json"},
			"GET https://musterwolke.teamtailor.com/jobs.json?page=2": {"feed2.json"},
		}, func(t *testing.T, c *sources.Client) discovery.Source {
			return board(t, c, "teamtailor", "musterwolke", "", "")
		}},
		{"workable", map[string][]string{
			"GET https://apply.workable.com/api/v1/widget/accounts/musterlabs?details=true": {"account.json"},
		}, func(t *testing.T, c *sources.Client) discovery.Source {
			return board(t, c, "workable", "musterlabs", "", "")
		}},
		{"workday", map[string][]string{
			"POST https://muster.wd3.myworkdayjobs.com/wday/cxs/muster/External/jobs":                                {"page1.json", "page2.json"},
			"GET https://muster.wd3.myworkdayjobs.com/wday/cxs/muster/External/job/Berlin/Backend-Engineer_R-1001":   {"detail1.json"},
			"GET https://muster.wd3.myworkdayjobs.com/wday/cxs/muster/External/job/Remote/Data-Engineer_R-1002":      {"detail2.json"},
			"GET https://muster.wd3.myworkdayjobs.com/wday/cxs/muster/External/job/Hamburg/Platform-Engineer_R-1003": {"detail2.json"},
		}, func(t *testing.T, c *sources.Client) discovery.Source {
			return board(t, c, "workday", "muster", "Muster AG", `{"host":"muster.wd3.myworkdayjobs.com","site":"External"}`)
		}},
		{"arbeitnow", map[string][]string{
			"GET https://www.arbeitnow.com/api/job-board-api?page=1": {"page1.json"},
			"GET https://www.arbeitnow.com/api/job-board-api?page=2": {"page2.json"},
		}, func(_ *testing.T, c *sources.Client) discovery.Source { return sources.NewArbeitnow(c, 5) }},
		{"himalayas", map[string][]string{
			"GET https://himalayas.app/jobs/api/search?country=Germany&page=1&q=golang": {"search.json"},
		}, func(_ *testing.T, c *sources.Client) discovery.Source {
			return sources.NewHimalayas(c, []string{"golang"}, "Germany")
		}},
		{"arbeitsagentur", map[string][]string{
			"GET https://rest.arbeitsagentur.de/jobboerse/jobsuche-service/pc/v6/jobs?angebotsart=1&berufsfeld=Informatik&page=1&size=100&veroeffentlichtseit=28":                       {"search.json"},
			"GET https://rest.arbeitsagentur.de/jobboerse/jobsuche-service/pc/v6/jobs?angebotsart=1&page=1&size=100&umkreis=30&veroeffentlichtseit=28&was=Softwareentwickler&wo=Berlin": {"search.json"},
			"GET https://rest.arbeitsagentur.de/jobboerse/jobsuche-service/pc/v4/jobdetails/MTIzNDUtMTAwMDAwMDAwMS1T":                                                                   {"detail.json"},
			"GET https://rest.arbeitsagentur.de/jobboerse/jobsuche-service/pc/v4/jobdetails/MTIzNDUtMTAwMDAwMDAwMi1T":                                                                   {"detail.json"},
		}, func(_ *testing.T, c *sources.Client) discovery.Source {
			s := sources.NewArbeitsagentur(c, []string{"Softwareentwickler"}, []string{"Berlin"})
			s.Fields = []string{"Informatik"} // the same jobs again: each is listed once
			return s
		}},
		{"servicebund", map[string][]string{
			"GET https://www.service.bund.de/Content/Globals/Functions/RSSFeed/RSSGenerator_Stellen.xml": {"feed.xml"},
		}, func(_ *testing.T, c *sources.Client) discovery.Source { return sources.NewServiceBund(c) }},
		{"amazon", map[string][]string{
			// a category and a query in a country; the same jobs again are listed once (#768)
			"GET https://www.amazon.jobs/en/search.json?category%5B%5D=software-development&normalized_country_code%5B%5D=DEU&offset=0&result_limit=100&sort=recent": {"search.json"},
			"GET https://www.amazon.jobs/en/search.json?base_query=software&normalized_country_code%5B%5D=DEU&offset=0&result_limit=100&sort=recent":                 {"search.json"},
		}, func(_ *testing.T, c *sources.Client) discovery.Source {
			s := sources.NewAmazon(c, []string{"software"}, "DEU")
			s.Categories = []string{"software-development"}
			return s
		}},
		{"atlassian", map[string][]string{
			// the job list embedded in the page; a job without an id is left out, a non-https link dropped (#768)
			"GET https://www.atlassian.com/company/careers/all-jobs": {"all-jobs.html"},
		}, func(_ *testing.T, c *sources.Client) discovery.Source { return sources.NewAtlassian(c) }},
		{"rippling", map[string][]string{
			// one entry per work location; a job is listed once with every place (#768)
			"GET https://api.rippling.com/platform/api/ats/v1/board/example/jobs":                                      {"jobs.json"},
			"GET https://api.rippling.com/platform/api/ats/v1/board/example/jobs/11111111-1111-4111-8111-111111111111": {"detail1.json"},
			"GET https://api.rippling.com/platform/api/ats/v1/board/example/jobs/22222222-2222-4222-8222-222222222222": {"detail2.json"},
		}, func(t *testing.T, c *sources.Client) discovery.Source {
			return board(t, c, "rippling", "example", "Example", "")
		}},
		{"ibm", map[string][]string{
			// a country a page; an IBM company's prefix names the employer, a link off careers.ibm.com is dropped (#768)
			"POST https://www-api.ibm.com/search/api/v2": {"germany.json", "switzerland.json"},
		}, func(_ *testing.T, c *sources.Client) discovery.Source {
			return sources.NewIBM(c, "Germany", "Switzerland")
		}},
		{"google", map[string][]string{
			"GET https://www.google.com/about/careers/applications/jobs/feed.xml": {"feed.xml"},
		}, func(_ *testing.T, c *sources.Client) discovery.Source { return sources.NewGoogle(c) }},
		{"apple", map[string][]string{
			"GET https://jobs.apple.com/en-us/search?location=germany-DEU&page=1": {"page1.html"},
			"GET https://jobs.apple.com/en-us/search?location=germany-DEU&page=2": {"page2.html"},
		}, func(_ *testing.T, c *sources.Client) discovery.Source { return sources.NewApple(c, "germany-DEU") }},
		{"sitemap", map[string][]string{
			"GET https://careers.example.com/sitemap.xml":      {"index.xml"},
			"GET https://careers.example.com/sitemap-jobs.xml": {"jobs.xml"},
			"GET https://careers.example.com/jobs/1001/":       {"job1001.html"},
			"GET https://careers.example.com/jobs/1002/":       {"job1002.html"},
		}, func(t *testing.T, c *sources.Client) discovery.Source {
			return board(t, c, "sitemap", "example", "Example Social", `{"url":"https://careers.example.com/sitemap.xml","pattern":"/jobs/(\\d+)/$"}`)
		}},
		{"sitemap-employers", map[string][]string{
			"GET https://jobs.example.com/sitemap.xml.gz":                                      {"sitemap.xml"},
			"GET https://jobs.example.com/jobposting/013a4943abd47fd20b4c87391ebd0b287ab7568f": {"job1.html"},
			"GET https://jobs.example.com/jobposting/56c15866f9122a9b6893349b8f8c6ef016aab8b7": {"job2.html"},
		}, func(t *testing.T, c *sources.Client) discovery.Source {
			return board(t, c, "sitemap", "example-jobs", "Example Jobs", employersSitemap)
		}},
		{"careers", map[string][]string{
			"GET https://www.beispielwerk.example/karriere": {"page.html"},
		}, func(t *testing.T, c *sources.Client) discovery.Source {
			return board(t, c, "careers", "beispielwerk", "Beispielwerk", `{"url":"https://www.beispielwerk.example/karriere"}`)
		}},
		{"careers-links", map[string][]string{
			"GET https://muster-bau.example/karriere/":                                   {"karriere.html"},
			"GET https://muster-bau.example/karriere/stellen/systemadministrator-linux/": {"job-admin.html"},
			"GET https://muster-bau.example/karriere/stellen/anwendungsentwickler-java/": {"job-java.html"},
		}, func(t *testing.T, c *sources.Client) discovery.Source {
			return board(t, c, "careers", "muster-bau.example", "Muster Bau", musterBauCareers)
		}},
		{"oracle", map[string][]string{
			// a job in two countries is listed once (#768)
			"GET https://careers.example.oraclecloud.com/hcmRestApi/resources/latest/recruitingCEJobRequisitions?expand=requisitionList.secondaryLocations&finder=findReqs%3BsiteNumber%3DCX_1%2Climit%3D25%2Coffset%3D0%2Clocation%3DGermany&onlyData=true":     {"germany.json"},
			"GET https://careers.example.oraclecloud.com/hcmRestApi/resources/latest/recruitingCEJobRequisitions?expand=requisitionList.secondaryLocations&finder=findReqs%3BsiteNumber%3DCX_1%2Climit%3D25%2Coffset%3D0%2Clocation%3DSwitzerland&onlyData=true": {"switzerland.json"},
			"GET https://careers.example.oraclecloud.com/hcmRestApi/resources/latest/recruitingCEJobRequisitionDetails?expand=all&finder=ById%3BId%3D%22100001%22%2CsiteNumber%3DCX_1&onlyData=true":                                                             {"detail1.json"},
			"GET https://careers.example.oraclecloud.com/hcmRestApi/resources/latest/recruitingCEJobRequisitionDetails?expand=all&finder=ById%3BId%3D%22100002%22%2CsiteNumber%3DCX_1&onlyData=true":                                                             {"detail2.json"},
		}, func(t *testing.T, c *sources.Client) discovery.Source {
			return board(t, c, "oracle", "example", "Example Cloud", `{"host":"careers.example.oraclecloud.com","site":"CX_1","locations":["Germany","Switzerland"]}`)
		}},
		{"eightfold-v2", map[string][]string{
			"GET https://careers.example.org/api/apply/v2/jobs?domain=example.org&location=Germany&num=100&start=0": {"jobs.json"},
			"GET https://careers.example.org/api/apply/v2/jobs/800000000001?domain=example.org":                     {"detail1.json"},
			"GET https://careers.example.org/api/apply/v2/jobs/800000000002?domain=example.org":                     {"detail2.json"},
		}, func(t *testing.T, c *sources.Client) discovery.Source {
			return board(t, c, "eightfold", "example.org", "Example Streaming", `{"host":"careers.example.org","api":"v2","location":"Germany"}`)
		}},
		{"eightfold-pcsx", map[string][]string{
			"GET https://apply.careers.example.com/api/pcsx/search?domain=example.com&location=Germany&start=0":                     {"page1.json"},
			"GET https://apply.careers.example.com/api/pcsx/search?domain=example.com&location=Germany&start=2":                     {"page2.json"},
			"GET https://apply.careers.example.com/api/pcsx/position_details?domain=example.com&hl=en&position_id=1970000000000001": {"detail.json"},
			"GET https://apply.careers.example.com/api/pcsx/position_details?domain=example.com&hl=en&position_id=1970000000000002": {"detail.json"},
			"GET https://apply.careers.example.com/api/pcsx/position_details?domain=example.com&hl=en&position_id=1970000000000003": {"detail.json"},
		}, func(t *testing.T, c *sources.Client) discovery.Source {
			return board(t, c, "eightfold", "example.com", "Example Software", `{"host":"apply.careers.example.com","api":"pcsx","location":"Germany"}`)
		}},
		{"linkedin", map[string][]string{
			"GET https://www.linkedin.com/jobs-guest/jobs/api/seeMoreJobPostings/search?f_TPR=r2592000&keywords=golang&location=Germany&sortBy=DD&start=0": {"search.html"},
			"GET https://www.linkedin.com/jobs-guest/jobs/api/jobPosting/4000000001":                                                                       {"detail1.html"},
			"GET https://www.linkedin.com/jobs-guest/jobs/api/jobPosting/4000000002":                                                                       {"detail2.html"},
		}, func(_ *testing.T, c *sources.Client) discovery.Source {
			s := sources.NewLinkedIn(c, []string{"golang"}, "Germany")
			s.MaxPages = 1
			return s
		}},
		{"indeed", map[string][]string{
			"GET https://www.indeed.com/jobs?fromage=14&l=Germany&q=golang&start=0": {"search.html"},
			"GET https://www.indeed.com/viewjob?jk=ind1002":                         {"detail.html"},
		}, func(_ *testing.T, c *sources.Client) discovery.Source {
			s := sources.NewIndeed(c, []string{"golang"}, "Germany")
			s.MaxPages = 1
			return s
		}},
		{"glassdoor", map[string][]string{
			"GET https://www.glassdoor.com/Job/jobs.htm?locKeyword=Germany&page=1&sc.keyword=golang": {"search.html"},
			"GET https://www.glassdoor.com/job-listing/jl.htm?jl=1009000000002":                      {"detail2.html"},
		}, func(_ *testing.T, c *sources.Client) discovery.Source {
			s := sources.NewGlassdoor(c, []string{"golang"}, "Germany")
			s.MaxPages = 1
			return s
		}},
		{"softgarden", map[string][]string{
			"GET https://beispielwerk.softgarden.io/de/vacancies":                        {"vacancies.html"},
			"GET https://beispielwerk.softgarden.io/job/6300001/Backend-Developer-m-w-d": {"job1.html"},
			"GET https://beispielwerk.softgarden.io/job/6300002/QA-Engineer-m-w-d":       {"job2.html"},
		}, func(t *testing.T, c *sources.Client) discovery.Source {
			return board(t, c, "softgarden", "beispielwerk", "Beispielwerk", "")
		}},
		{"join", map[string][]string{
			"GET https://join.com/companies/beispielwerk":                             {"company.html"},
			"GET https://join.com/companies/beispielwerk/1690001-senior-go-developer": {"job1.html"},
			"GET https://join.com/companies/beispielwerk/1690002-platform-engineer":   {"job2.html"},
		}, func(t *testing.T, c *sources.Client) discovery.Source {
			return board(t, c, "join", "beispielwerk", "", "")
		}},
		{"rexx", map[string][]string{
			"GET https://musterwerk-portal.rexx-systems.com/stellenangebote.html":                    {"list.html"},
			"GET https://musterwerk-portal.rexx-systems.com/Backend-Entwickler-Go-mwd-de-j101.html":  {"job101.html"},
			"GET https://musterwerk-portal.rexx-systems.com/Werkstudent-IT-Support-mwd-de-j102.html": {"job102.html"},
		}, func(t *testing.T, c *sources.Client) discovery.Source {
			return board(t, c, "rexx", "musterwerk-portal", "", "")
		}},
		{"umantis", map[string][]string{
			"GET https://recruitingapp-1234.de.umantis.com/Jobs/1?lang=ger":             {"list.html"},
			"GET https://recruitingapp-1234.de.umantis.com/Jobs/1?lang=ger&tc66856=p2":  {"list2.html"},
			"GET https://recruitingapp-1234.de.umantis.com/Jobs/1?lang=ger&tc66856=p3":  {"list3.html"},
			"GET https://recruitingapp-1234.de.umantis.com/Vacancies/101/Description/1": {"job101.html"},
			"GET https://recruitingapp-1234.de.umantis.com/Vacancies/102/Description/1": {"job102.html"},
			"GET https://recruitingapp-1234.de.umantis.com/Vacancies/103/Description/1": {"job103.html"},
		}, func(t *testing.T, c *sources.Client) discovery.Source {
			return board(t, c, "umantis", "recruitingapp-1234", "", "")
		}},
		{"dvinci", map[string][]string{
			"GET https://musterwerk.dvinci-hr.com/jobPublication/list.json": {"list.json"},
		}, func(t *testing.T, c *sources.Client) discovery.Source {
			return board(t, c, "dvinci", "musterwerk", "", "")
		}},
		{"concludis", map[string][]string{
			"GET https://musterwerk.concludis.de/prj/lst/a181a603769c1f98ad927e7367c7aa51/GesamtlisteOffenePositionen.htm":         {"list.html"},
			"GET https://musterwerk.concludis.de/prj/shw/15756c350dae3457b2718a29dc0018cb_0/6912/Backend-Entwickler_Go_m_w_d.htm":  {"job6912.html"},
			"GET https://musterwerk.concludis.de/prj/shw/2b763288faedb7707c0748abe015ab6c_0/7347/Werkstudent_IT-Support_m_w_d.htm": {"job7347.html"},
		}, func(t *testing.T, c *sources.Client) discovery.Source {
			return board(t, c, "concludis", "musterwerk", "", "")
		}},
		{"coveto", map[string][]string{
			"GET https://k12345.coveto.de/public/jobs/":                                        {"page1.html"},
			"GET https://k12345.coveto.de/public/jobs/?page=2":                                 {"page2.html"},
			"GET https://k12345.coveto.de/public/jobs/?page=3":                                 {"page3.html"},
			"GET https://k12345.coveto.de/job-backend-entwickler-go-w-m-d-muenchen-1268.html":  {"job1268.html"},
			"GET https://k12345.coveto.de/job-werkstudent-it-support-w-m-d-augsburg-1295.html": {"job1295.html"},
		}, func(t *testing.T, c *sources.Client) discovery.Source {
			return board(t, c, "coveto", "k12345", "", "")
		}},
		{"heyrecruit", map[string][]string{
			"GET https://musterwerk.heyrecruit.de/":                                   {"page.html"},
			"GET https://musterwerk.heyrecruit.de/?page=job&id=137062&location=16530": {"job137062.html"},
			"GET https://musterwerk.heyrecruit.de/?page=job&id=146786&location=21348": {"job146786.html"},
		}, func(t *testing.T, c *sources.Client) discovery.Source {
			return board(t, c, "heyrecruit", "musterwerk", "", "")
		}},
		{"onlyfy", map[string][]string{
			"GET https://musterwerk.onlyfy.jobs/candidate/job/ajax_list?display_length=100&page=1&sort=date&sort_dir=DESC": {"page1.html"},
			"GET https://musterwerk.onlyfy.jobs/candidate/job/ajax_list?display_length=100&page=2&sort=date&sort_dir=DESC": {"page2.html"},
			"GET https://musterwerk.onlyfy.jobs/job/show/wp2c4pyxo01wqxtv2y3acnnuuvj9iuk/full?lang=de&mode=candidate":      {"ad1.html"},
			"GET https://musterwerk.onlyfy.jobs/job/show/01qsnjmgxmv41a5c95awupdnoiguwuk/full?lang=de&mode=candidate":      {"ad2.html"},
		}, func(t *testing.T, c *sources.Client) discovery.Source {
			return board(t, c, "onlyfy", "musterwerk", "Musterwerk GmbH", "")
		}},
		{"successfactors", map[string][]string{
			"GET https://jobs.beispielwerk.example/search/?locationsearch=Germany&q=&startrow=0":  {"search.html"},
			"GET https://jobs.beispielwerk.example/search/?locationsearch=Germany&q=&startrow=25": {"empty.html"},
			"GET https://jobs.beispielwerk.example/job/Essen-Backend-Developer/1450001/":          {"job1.html"},
			"GET https://jobs.beispielwerk.example/job/Munich-Cloud-Architect/1450002/":           {"job2.html"},
		}, func(t *testing.T, c *sources.Client) discovery.Source {
			return board(t, c, "successfactors", "beispielwerk", "Beispielwerk", `{"host":"jobs.beispielwerk.example","location":"Germany"}`)
		}},
		{"berlinstartupjobs", map[string][]string{
			"GET https://berlinstartupjobs.com/engineering/feed/": {"feed.xml"},
		}, func(_ *testing.T, c *sources.Client) discovery.Source {
			return sources.NewBerlinStartupJobs(c)
		}},
	}
	for _, c := range cases {
		t.Run(c.dir, func(t *testing.T) {
			cl, r := client(t, c.dir, c.routes)
			got := run(t, c.source(t, cl))
			golden(t, c.dir, got)
			for key, left := range r.routes {
				if len(left) > 0 {
					t.Errorf("route not requested: %s %v (requests: %v)", key, left, r.seen)
				}
			}
		})
	}
}

func TestFromBoardRejectsUnsafeSlugs(t *testing.T) {
	c := sources.NewClient(http.DefaultClient)
	for _, b := range []sources.Board{
		{ATS: "personio", Slug: "evil.example.org/x"},
		{ATS: "personio", Slug: "a.b"},
		{ATS: "recruitee", Slug: "-x"},
		{ATS: "greenhouse", Slug: "../admin"},
		{ATS: "greenhouse", Slug: "a/b"},
		{ATS: "lever", Slug: ""},
		{ATS: "workday", Slug: "muster", Config: json.RawMessage(`{"host":"evil.example.org","site":"External"}`)},
		{ATS: "workday", Slug: "muster", Config: json.RawMessage(`{"host":"muster.wd3.myworkdayjobs.com.evil.org","site":"x"}`)},
		{ATS: "workday", Slug: "muster", Config: json.RawMessage(`{"host":"muster.wd3.myworkdayjobs.com","site":"../x"}`)},
		{ATS: "softgarden", Slug: "a/b"},
		{ATS: "join", Slug: "-x"},
		{ATS: "successfactors", Slug: "muster", Config: json.RawMessage(`{"host":"127.0.0.1"}`)},
		{ATS: "taleo", Slug: "muster"},
	} {
		if _, err := sources.FromBoard(c, b); !errors.Is(err, sources.ErrBadBoard) {
			t.Errorf("FromBoard(%+v) = %v, want ErrBadBoard", b, err)
		}
	}
}

func TestClientErrors(t *testing.T) {
	ctx := context.Background()
	cl, r := client(t, "client", map[string][]string{
		"GET https://boards-api.greenhouse.io/v1/boards/flaky/jobs?content=true&pay_transparency=true": {"status:500", "status:429", "../greenhouse/jobs.json"},
		"GET https://boards-api.greenhouse.io/v1/boards/down/jobs?content=true&pay_transparency=true":  {"status:500", "status:500", "status:500"},
		"GET https://boards-api.greenhouse.io/v1/boards/junk/jobs?content=true&pay_transparency=true":  {"junk.txt"},
	})
	if _, err := board(t, cl, "greenhouse", "flaky", "Flaky", "").Fetch(ctx); err != nil {
		t.Fatalf("retries did not recover: %v", err)
	}
	for slug, want := range map[string]string{"down": "http_500", "junk": "bot_check", "gone": "http_404"} {
		_, err := board(t, cl, "greenhouse", slug, "X", "").Fetch(ctx)
		var se *discovery.SourceError
		if !errors.As(err, &se) || se.Code != want || se.Source != "greenhouse:"+slug {
			t.Errorf("%s: err = %v, want code %s", slug, err, want)
		}
	}
	// 404 is final: no retries.
	n := 0
	for _, k := range r.seen {
		if strings.Contains(k, "/gone/") {
			n++
		}
	}
	if n != 1 {
		t.Errorf("404 requested %d times", n)
	}
}

func TestArbeitnowKeepsPagesWhenThrottled(t *testing.T) {
	cl, _ := client(t, "arbeitnow", map[string][]string{
		"GET https://www.arbeitnow.com/api/job-board-api?page=1": {"page1.json"},
		"GET https://www.arbeitnow.com/api/job-board-api?page=2": {"status:429", "status:429", "status:429"},
	})
	b, err := sources.NewArbeitnow(cl, 5).Fetch(context.Background())
	if err != nil || b.Complete || len(b.Postings) == 0 {
		t.Fatalf("batch = %d postings, complete %v, err %v", len(b.Postings), b.Complete, err)
	}
}

// employersSitemap is the config of a job platform's sitemap (BITE).
const employersSitemap = `{"url":"https://jobs.example.com/sitemap.xml.gz","pattern":"^https://jobs\\.example\\.com/jobposting/([0-9a-f]{40})$","employers":true}`

// A job of a platform's sitemap without an employer is not filed under the platform.
func TestSitemapEmployersNeedEmployer(t *testing.T) {
	const u = "https://jobs.example.com/jobposting/8f41c6225787caa4109e54506be44f0aaf9d2ff1"
	cl, _ := client(t, "sitemap-employers", map[string][]string{"GET " + u: {"job3.html"}})
	src := board(t, cl, "sitemap", "example-jobs", "Example Jobs", employersSitemap)
	p := discovery.Posting{Source: src.Name(), ExternalID: "8f41c6225787caa4109e54506be44f0aaf9d2ff1", URL: u, Stub: true}
	if err := src.(discovery.Detailer).Details(context.Background(), &p); err == nil {
		t.Fatalf("details = %+v, want an error", p)
	}
}

func TestSourceNames(t *testing.T) {
	cl := sources.NewClient(http.DefaultClient)
	var names []string
	for _, ats := range []string{"greenhouse", "ashby", "lever", "smartrecruiters", "personio", "recruitee", "workable", "softgarden", "join", "teamtailor", "dvinci", "concludis", "coveto", "heyrecruit", "onlyfy"} {
		names = append(names, board(t, cl, ats, "acme", "", "").Name())
	}
	names = append(names, board(t, cl, "rexx", "acme-portal", "", "").Name())
	names = append(names, board(t, cl, "umantis", "recruitingapp-1", "", "").Name())
	names = append(names, board(t, cl, "successfactors", "acme", "ACME", `{"host":"jobs.acme.example"}`).Name())
	sort.Strings(names)
	want := "ashby:acme concludis:acme coveto:acme dvinci:acme greenhouse:acme heyrecruit:acme join:acme lever:acme onlyfy:acme personio:acme recruitee:acme rexx:acme-portal smartrecruiters:acme softgarden:acme successfactors:acme teamtailor:acme umantis:recruitingapp-1 workable:acme"
	if got := strings.Join(names, " "); got != want {
		t.Fatalf("names = %s", got)
	}
}

// TestPagingIsBounded serves a page that never ends: every source stops at its cap.
func TestPagingIsBounded(t *testing.T) {
	body := anyBody(`{"total": 1000000, "totalFound": 1000000, "hits": "1000000",
		"jobPostings": [{"externalPath": "/job/x_1", "title": "t"}], "content": [{"id": "1", "name": "t"}],
		"jobs": [{"id_icims": "1", "title": "t"}], "data": [{"slug": "a", "title": "t", "url": "https://example.org/a"}],
		"links": {"next": "more"}, "ergebnisliste": [{"referenznummer": "1", "stellenangebotsTitel": "t"}]}`)
	c := sources.NewClient(&http.Client{Transport: body}).WithoutWaiting()
	for _, s := range []discovery.Source{
		board(t, c, "smartrecruiters", "x", "", ""),
		board(t, c, "workday", "x", "", `{"host":"x.wd1.myworkdayjobs.com","site":"x"}`),
		sources.NewAmazon(c, []string{"go"}, ""), sources.NewArbeitnow(c, 3),
		sources.NewArbeitsagentur(c, []string{"go"}, []string{"Berlin"}),
	} {
		b, err := s.Fetch(context.Background())
		if err != nil || b.Complete {
			t.Errorf("%s: complete %v, err %v", s.Name(), b.Complete, err)
		}
	}
}

// anyBody answers every request with the same body.
type anyBody []byte

func (b anyBody) RoundTrip(req *http.Request) (*http.Response, error) {
	return &http.Response{StatusCode: http.StatusOK, Header: http.Header{}, Body: io.NopCloser(bytes.NewReader(b)), Request: req}, nil
}

// FuzzSources feeds arbitrary responses to every parser: no panics, no endless paging, only valid postings.
func FuzzSources(f *testing.F) {
	for _, seed := range []string{"testdata/greenhouse/jobs.json", "testdata/workday/page1.json", "testdata/personio/feed.xml",
		"testdata/arbeitsagentur/search.json", "testdata/amazon/search.json", "testdata/smartrecruiters/page1.json",
		"testdata/google/feed.xml", "testdata/apple/page1.html", "testdata/eightfold-pcsx/page1.json",
		"testdata/softgarden/vacancies.html", "testdata/join/company.html", "testdata/successfactors/search.html",
		"testdata/berlinstartupjobs/feed.xml", "testdata/servicebund/feed.xml"} {
		b, err := os.ReadFile(seed)
		if err != nil {
			f.Fatal(err)
		}
		f.Add(b)
	}
	f.Fuzz(func(t *testing.T, body []byte) {
		c := sources.NewClient(&http.Client{Transport: anyBody(body)}).WithoutWaiting()
		apple := sources.NewApple(c, "germany-DEU")
		apple.MaxPages = 3
		srcs := []discovery.Source{
			sources.NewArbeitnow(c, 3), sources.NewHimalayas(c, []string{"go"}, "Germany"),
			sources.NewArbeitsagentur(c, []string{"go"}, []string{"Berlin"}), sources.NewAmazon(c, []string{"go"}, "DEU"),
			sources.NewGoogle(c), sources.NewBerlinStartupJobs(c), sources.NewServiceBund(c), apple,
		}
		for _, b := range []sources.Board{
			{ATS: "greenhouse", Slug: "x"}, {ATS: "ashby", Slug: "x"}, {ATS: "lever", Slug: "x"},
			{ATS: "smartrecruiters", Slug: "x"}, {ATS: "personio", Slug: "x"}, {ATS: "recruitee", Slug: "x"},
			{ATS: "workable", Slug: "x"}, {ATS: "softgarden", Slug: "x"}, {ATS: "join", Slug: "x"},
			{ATS: "successfactors", Slug: "x", Config: json.RawMessage(`{"host":"jobs.x.example"}`)},
			{ATS: "workday", Slug: "x", Config: json.RawMessage(`{"host":"x.wd1.myworkdayjobs.com","site":"x"}`)},
			{ATS: "eightfold", Slug: "x.com", Config: json.RawMessage(`{"host":"jobs.x.com","api":"v2"}`)},
			{ATS: "eightfold", Slug: "x.com", Config: json.RawMessage(`{"host":"jobs.x.com","api":"pcsx"}`)},
		} {
			s, err := sources.FromBoard(c, b)
			if err != nil {
				t.Fatal(err)
			}
			srcs = append(srcs, s)
		}
		for _, s := range srcs {
			batch, err := s.Fetch(context.Background())
			if err != nil {
				continue
			}
			if len(batch.Postings) > 5000 {
				t.Fatalf("%s: %d postings", s.Name(), len(batch.Postings))
			}
			if d, ok := s.(discovery.Detailer); ok {
				for i := range batch.Postings[:min(3, len(batch.Postings))] {
					_ = d.Details(context.Background(), &batch.Postings[i])
				}
			}
			for _, p := range batch.Postings {
				if p.Source != s.Name() {
					t.Fatalf("%s: posting from %q", s.Name(), p.Source)
				}
			}
		}
	})
}

// A page that fails after others were read keeps the jobs read so far, as an incomplete list that closes nothing;
// a failed first page stays an error (#768).
func TestEightfoldKeepsReadPages(t *testing.T) {
	const cfg = `{"host":"apply.careers.example.com","api":"pcsx","location":"Germany"}`
	first := "GET https://apply.careers.example.com/api/pcsx/search?domain=example.com&location=Germany&start=0"
	second := "GET https://apply.careers.example.com/api/pcsx/search?domain=example.com&location=Germany&start=2"
	c, _ := client(t, "eightfold-pcsx", map[string][]string{first: {"page1.json"}, second: {"status:404"}})
	b, err := board(t, c, "eightfold", "example.com", "Example Software", cfg).Fetch(context.Background())
	if err != nil || len(b.Postings) != 2 || b.Complete {
		t.Fatalf("second page failed: %d postings, complete %v, %v", len(b.Postings), b.Complete, err)
	}
	c, _ = client(t, "eightfold-pcsx", map[string][]string{first: {"status:404"}})
	if _, err := board(t, c, "eightfold", "example.com", "Example Software", cfg).Fetch(context.Background()); err == nil {
		t.Fatal("first page failed without an error")
	}
}

// A search by employer name keeps only that employer's jobs, a page or a few per location (#768).
func TestLinkedInEmployers(t *testing.T) {
	c, _ := client(t, "linkedin", map[string][]string{
		"GET https://www.linkedin.com/jobs-guest/jobs/api/seeMoreJobPostings/search?f_TPR=r2592000&keywords=Musterwerke&location=Germany&sortBy=DD&start=0": {"search.html"},
	})
	s := sources.NewLinkedIn(c, nil, "Germany")
	s.Employers, s.EmployerPages = []string{"Musterwerke"}, 1
	b, err := s.Fetch(context.Background())
	if err != nil || len(b.Postings) == 0 {
		t.Fatalf("%d postings, %v", len(b.Postings), err)
	}
	for _, p := range b.Postings {
		if p.Company != "Musterwerke GmbH" {
			t.Errorf("kept %q of %q", p.Title, p.Company)
		}
	}
}

// A tenant on the shared host wdN.myworkdaysite.com is read under /wday/cxs/<tenant>/<site>, and its jobs link to
// /recruiting/<tenant>/<site> (#768).
func TestWorkdaySharedHost(t *testing.T) {
	c, _ := client(t, "workday", map[string][]string{
		"POST https://wd1.myworkdaysite.com/wday/cxs/muster/External/jobs": {"page1.json", "page2.json"},
	})
	b, err := board(t, c, "workday", "muster", "Muster AG", `{"host":"wd1.myworkdaysite.com","site":"External"}`).Fetch(context.Background())
	if err != nil || len(b.Postings) == 0 {
		t.Fatalf("%d postings, %v", len(b.Postings), err)
	}
	if u := b.Postings[0].URL; !strings.HasPrefix(u, "https://wd1.myworkdaysite.com/recruiting/muster/External/job/") {
		t.Errorf("job URL %s", u)
	}
	for _, host := range []string{"wd1.myworkdaysite.evil.com", "myworkdaysite.com", "x.wd1.example.com"} {
		if _, err := sources.FromBoard(c, sources.Board{ATS: "workday", Slug: "muster", Company: "M",
			Config: json.RawMessage(`{"host":"` + host + `","site":"External"}`)}); err == nil {
			t.Errorf("host %s accepted", host)
		}
	}
}

// A Workday site with more jobs than one page is searched for its countries in the region and, apart, its remote
// locations in the region, each job once; a site whose facets name nothing in the region costs one request.
func TestWorkdayRegionFacets(t *testing.T) {
	const api = "POST https://muster.wd3.myworkdayjobs.com/wday/cxs/muster/External/jobs"
	cfg := `{"host":"muster.wd3.myworkdayjobs.com","site":"External"}`
	c, _ := client(t, "workday-facets", map[string][]string{api: {"first.json", "region.json", "remote.json"}})
	b, err := board(t, c, "workday", "muster", "Muster AG", cfg).Fetch(context.Background())
	if err != nil || !b.Complete {
		t.Fatalf("complete %v, %v", b.Complete, err)
	}
	var ids []string
	for _, p := range b.Postings {
		ids = append(ids, p.ExternalID)
	}
	if got := strings.Join(ids, " "); got != "R-1 R-2 R-3 R-4 R-5 R-6" {
		t.Errorf("jobs %s", got)
	}
	c, _ = client(t, "workday-facets", map[string][]string{api: {"elsewhere.json"}})
	b, err = board(t, c, "workday", "muster", "Muster AG", cfg).Fetch(context.Background())
	if err != nil || !b.Complete || len(b.Postings) != 0 {
		t.Errorf("elsewhere: %d jobs, complete %v, %v", len(b.Postings), b.Complete, err)
	}
}

// A Workday board keeps the searches its facets gave: the next read runs them at once and skips the unfiltered first
// page; a search that comes back empty sends the read back to the facets, and an old memo is not used (#802).
func TestWorkdayMemo(t *testing.T) {
	const api = "POST https://muster.wd3.myworkdayjobs.com/wday/cxs/muster/External/jobs"
	cfg := `{"host":"muster.wd3.myworkdayjobs.com","site":"External"}`
	ids := func(b discovery.Batch) string {
		var out []string
		for _, p := range b.Postings {
			out = append(out, p.ExternalID)
		}
		return strings.Join(out, " ")
	}
	c, r := client(t, "workday-facets", map[string][]string{api: {"first.json", "region.json", "remote.json"}})
	b, err := board(t, c, "workday", "muster", "Muster AG", cfg).Fetch(context.Background())
	if err != nil || b.Memo == nil || len(r.seen) != 3 {
		t.Fatalf("first read: memo %s after %d requests, %v", b.Memo, len(r.seen), err)
	}
	memo := b.Memo
	var m map[string]any
	if err := json.Unmarshal(memo, &m); err != nil || m["queries"] == nil {
		t.Fatalf("memo %s: %v", memo, err)
	}
	m["at"] = "2001-01-01T00:00:00Z"
	old, _ := json.Marshal(m)
	for _, tc := range []struct {
		name     string
		memo     []byte
		files    []string
		requests int
		newMemo  bool
	}{
		{"memo", memo, []string{"region.json", "remote.json"}, 2, false},
		{"empty search", memo, []string{"none.json", "first.json", "region.json", "remote.json"}, 4, true},
		{"old memo", old, []string{"first.json", "region.json", "remote.json"}, 3, true},
		{"broken memo", []byte("{"), []string{"first.json", "region.json", "remote.json"}, 3, true},
	} {
		c, r := client(t, "workday-facets", map[string][]string{api: tc.files})
		src := board(t, c, "workday", "muster", "Muster AG", cfg)
		src.(discovery.Memoizer).SetMemo(tc.memo)
		b, err := src.Fetch(context.Background())
		if err != nil || !b.Complete || ids(b) != "R-1 R-2 R-3 R-4 R-5 R-6" {
			t.Errorf("%s: jobs %s, complete %v, %v", tc.name, ids(b), b.Complete, err)
		}
		if len(r.seen) != tc.requests || (b.Memo != nil) != tc.newMemo {
			t.Errorf("%s: %d requests (want %d), new memo %s", tc.name, len(r.seen), tc.requests, b.Memo)
		}
	}
}

// A search that listed more than a page of jobs newest first stops after its first page while that page is unchanged:
// no new job, nothing closes. A new job on top reads it whole again and keeps the new head (#802).
func TestWorkdayHead(t *testing.T) {
	const api = "POST https://muster.wd3.myworkdayjobs.com/wday/cxs/muster/External/jobs"
	cfg := `{"host":"muster.wd3.myworkdayjobs.com","site":"External"}`
	read := func(memo []byte, files ...string) (discovery.Batch, int) {
		t.Helper()
		c, r := client(t, "workday-head", map[string][]string{api: files})
		src := board(t, c, "workday", "muster", "Muster AG", cfg)
		src.(discovery.Memoizer).SetMemo(memo)
		b, err := src.Fetch(context.Background())
		if err != nil {
			t.Fatal(err)
		}
		return b, len(r.seen)
	}
	b, n := read(nil, "first.json", "region1.json", "region2.json", "remote.json")
	if n != 4 || len(b.Postings) != 27 || !b.Complete {
		t.Fatalf("fresh read: %d requests, %d jobs, complete %v", n, len(b.Postings), b.Complete)
	}
	var m struct {
		Heads []struct {
			Paths  []string `json:"paths"`
			Newest bool     `json:"newest"`
		} `json:"heads"`
	}
	if err := json.Unmarshal(b.Memo, &m); err != nil || len(m.Heads) != 2 || !m.Heads[0].Newest || m.Heads[1].Newest ||
		len(m.Heads[0].Paths) != 20 {
		t.Fatalf("memo %s: %v", b.Memo, err)
	}
	memo := b.Memo
	b, n = read(memo, "region1.json", "remote.json")
	if n != 2 || len(b.Postings) != 22 || b.Complete || b.Memo != nil {
		t.Errorf("unchanged: %d requests, %d jobs, complete %v, memo %s", n, len(b.Postings), b.Complete, b.Memo)
	}
	b, n = read(memo, "region1new.json", "region2new.json", "remote.json")
	if n != 3 || len(b.Postings) != 28 || !b.Complete || b.Postings[0].ExternalID != "R-101" || b.Memo == nil {
		t.Errorf("new job: %d requests, %d jobs, complete %v, memo %s", n, len(b.Postings), b.Complete, b.Memo)
	}
}

// A Career Site Builder site that renders its results in the browser is read through its JSON job search; URL titles
// come percent-encoded and with entities and are escaped again (#768).
func TestSuccessFactorsJSONSearch(t *testing.T) {
	c, _ := client(t, "successfactors-json", map[string][]string{
		"GET https://jobs.example.com/search/?locationsearch=&q=&startrow=0": {"empty.html"},
		"POST https://jobs.example.com/services/recruiting/v1/jobs":          {"page0.json", "page1.json"},
	})
	b, err := board(t, c, "successfactors", "example", "Example Bank", `{"host":"jobs.example.com"}`).Fetch(context.Background())
	if err != nil || len(b.Postings) != 3 || !b.Complete {
		t.Fatalf("%d postings, complete %v, %v", len(b.Postings), b.Complete, err)
	}
	p := b.Postings[0]
	if p.URL != "https://jobs.example.com/job/Platform-Engineer-F%C3%B6rderbank/501-de_DE" || p.Location != "Berlin" ||
		p.Posted != "2026-11-23" || p.Extra["path"] != "/job/Platform-Engineer-F%C3%B6rderbank/501-de_DE" {
		t.Errorf("first %+v", p)
	}
	if u := b.Postings[1].URL; u != "https://jobs.example.com/job/Data-&-Cloud-Engineer/502-de_DE" {
		t.Errorf("second URL %s", u)
	}
}

// The federal job export since December 2026 names no employer: IT titles become stubs that the job page's
// JobPosting fills; other jobs are left out (#768).
func TestServiceBundExport(t *testing.T) {
	c, _ := client(t, "servicebund-export", map[string][]string{
		"GET https://www.service.bund.de/Content/Globals/Functions/RSSFeed/RSSGenerator_Stellen.xml":            {"feed.xml"},
		"GET https://service.bund.de/stellenangebote/stellenangebote-detail/it-systemadministratorin-musteramt": {"job.html"},
	})
	s := sources.NewServiceBund(c)
	b, err := s.Fetch(context.Background())
	if err != nil || len(b.Postings) != 1 || !b.Postings[0].Stub {
		t.Fatalf("postings %+v, %v", b.Postings, err)
	}
	p := b.Postings[0]
	if err := s.Details(context.Background(), &p); err != nil {
		t.Fatal(err)
	}
	if p.Company != "Musteramt des Bundes" || p.Location != "Musterstadt, Brandenburg" || p.ExternalID != "it-systemadministratorin-musteramt" {
		t.Errorf("details %+v", p)
	}
}
