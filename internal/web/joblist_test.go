package web_test

import (
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"testing"

	"github.com/1xxn/getafjob/internal/discovery"
	"github.com/1xxn/getafjob/internal/matching"
	"github.com/1xxn/getafjob/internal/web"
)

// The list says how many jobs there are, shows the ones that do not fit with the reason, filters, sorts and pages.
func TestJobListOverview(t *testing.T) {
	a := newApp(t)
	session := signedIn(t, a)
	postings := []discovery.Posting{
		{ExternalID: "sales", Company: "Muster AG", Title: "Sales Manager", Location: "Berlin", Description: "Sales."},
		{ExternalID: "remote", Company: "Zebra GmbH", Title: "Go Developer Remote", Location: "Berlin", Workplace: "remote", Description: "We use Go and PostgreSQL with our team.", SalaryMin: 70000, SalaryMax: 90000, SalaryCurrency: "EUR"}}
	for i := range 34 {
		n := strconv.Itoa(i + 10)
		postings = append(postings, discovery.Posting{ExternalID: n, Company: "Firma " + n, Title: "Go Developer " + n, Location: "Berlin", Workplace: "onsite", Description: "We use Go with our team, number " + n + "."})
	}
	_, ids := addJobs(t, a, goCriteria, postings...)
	get := func(path string) string {
		t.Helper()
		rec := a.do(http.MethodGet, path, nil, session, nil)
		if rec.Code != http.StatusOK {
			t.Fatalf("%s: %d", path, rec.Code)
		}
		return rec.Body.String()
	}
	has := func(name, body string, want ...string) {
		t.Helper()
		for _, w := range want {
			if !strings.Contains(body, w) {
				t.Errorf("%s lacks %q", name, w)
			}
		}
	}
	rows := func(body string) int { return strings.Count(body, "data-job=") }

	first := get("/jobs")
	has("the list", first, "35 open jobs fit you.", "Chosen from 36 open IT jobs at 36 companies", "1 to 30 of 35", `aria-label="Page 2 of 2"`, `command="show-modal"`)
	if rows(first) != 30 || strings.Contains(first, ">Sales Manager</a>") || strings.Contains(first, "Left out") {
		t.Errorf("first page: %d rows", rows(first))
	}
	if second := get("/jobs?page=2"); rows(second) != 5 || !strings.Contains(second, "31 to 35 of 35") {
		t.Errorf("second page: %d rows", rows(second))
	}
	has("a page past the end", get("/jobs?page=99"), "31 to 35 of 35")
	if big := get("/jobs?n=60"); rows(big) != 35 {
		t.Errorf("60 a page: %d rows", rows(big))
	}
	all := get("/jobs?show=all&sort=company")
	has("all jobs", all, "36 open jobs in all.")
	if last := get("/jobs?show=all&page=2"); !strings.Contains(last, ">Sales Manager</a>") || !strings.Contains(last, "job-why") {
		t.Error("the job that does not fit is not in the list of all, with a reason")
	}
	has("old address of all jobs", get("/jobs?decision=all"), "36 open jobs in all.")

	one := get("/jobs?min_salary=80000&company=zebra&workplace=remote&location=Berlin&km=25&freshness=7d")
	if rows(one) != 1 {
		t.Errorf("many filters: %d rows", rows(one))
	}
	has("many filters", one, "1 job found.", "At least 80,000 €", "Berlin, 25 km around", "Last 7 days", ">Filter", `aria-label="Without &#34;zebra&#34;"`, "Clear all")
	has("salary first", get("/jobs?sort=salary"), "Jobs without a salary come last.")
	has("the count of the panel", get("/jobs/count?workplace=remote&company=&min_salary="), "Show 1 job")
	has("the panel", get("/jobs/filters?company=zebra"), "Goes out by itself", `value="Go"`, `<option value="Zebra GmbH"`)
	none := get("/jobs?company=zebra&min_salary=95000")
	has("nothing found", none, "No job passes all of these filters.", "Without &#34;At least 95,000 €&#34; there is 1.", `href="/jobs?company=zebra"`)

	// The address of a filter is short, whatever the panel sends.
	rec := a.do(http.MethodGet, "/jobs?workplace=remote&company=&min_salary=&freshness=&location=&km=25", nil, session, map[string]string{"HX-Request": "true", "HX-Request-Type": "partial"})
	if got := rec.Header().Get("HX-Push-Url"); got != "/jobs?workplace=remote" {
		t.Errorf("address = %q", got)
	}

	// A job that does not fit can be picked all the same; one that was left out is found again and taken back.
	many := func(do, back, title string) string {
		return a.do(http.MethodPost, "/jobs/many", url.Values{"do": {do}, "back": {back}, "job": {strconv.FormatInt(ids[title], 10)}}, session, nil).Body.String()
	}
	has("picking a job that does not fit", many("apply", "/jobs?show=all", "Sales Manager"), "I start right away.", "in all.")
	many("leave", "/jobs", "Go Developer Remote")
	left := get("/jobs?show=left")
	has("left out", left, "1 job left out.", ">Go Developer Remote</a>", "You left it out.", `value="undo"`)
	if back := many("undo", "/jobs?show=left", "Go Developer Remote"); strings.Contains(back, ">Go Developer Remote</a>") {
		t.Error("a job that was taken back is still among the ones left out")
	}
}

// Addresses of saved searches from earlier versions keep their meaning.
func TestSearchFilter(t *testing.T) {
	f := web.SearchFilter("q=go&workplace=remote&freshness=7d&mode=form&min_salary=70000")
	if len(f.Decisions) != 2 || len(f.Workplaces) != 1 || f.FreshnessDays != 7 || len(f.How) != 2 || f.MinSalary != 70000 || f.Query != "go" {
		t.Errorf("an old search = %+v", f)
	}
	if f := web.SearchFilter("decision=blocked"); !f.LeftOut {
		t.Errorf("blocked = %+v", f)
	}
	if f := web.SearchFilter("show=fits&tech=Go&tech=Java&page=7"); len(f.Decisions) != 1 || f.Decisions[0] != matching.Match || len(f.Techs) != 2 || f.Page != 1 {
		t.Errorf("a new search = %+v", f)
	}
}
