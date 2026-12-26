package web_test

import (
	"context"
	"net/http"
	"net/http/httptest"
	"net/url"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/1xxn/getafjob/internal/discovery"
	discoverystore "github.com/1xxn/getafjob/internal/discovery/adapters/pgstore"
	"github.com/1xxn/getafjob/internal/matching"
	matchingstore "github.com/1xxn/getafjob/internal/matching/adapters/pgstore"
	"github.com/1xxn/getafjob/internal/platform/db"
)

type criteria map[uuid.UUID]matching.Criteria

func (c criteria) Users(context.Context) ([]uuid.UUID, error) {
	var out []uuid.UUID
	for id := range c {
		out = append(out, id)
	}
	return out, nil
}

func (c criteria) Criteria(_ context.Context, id uuid.UUID) (matching.Criteria, error) {
	return c[id], nil
}

// addJobs stores postings and rates them for the signed-in user (max.mustermann@example.com); it returns their ids by title.
func addJobs(t *testing.T, a *app, c matching.Criteria, postings ...discovery.Posting) (uuid.UUID, map[string]int64) {
	t.Helper()
	ctx := t.Context()
	u, err := a.ids.UserByEmail(ctx, "max.mustermann@example.com")
	if err != nil {
		t.Fatal(err)
	}
	ds, ms := discoverystore.New(a.pool), matchingstore.New(a.pool)
	ids := map[string]int64{}
	for i, p := range postings {
		if p.Source == "" {
			p.Source, p.URL = "greenhouse:"+strings.ToLower(strings.Fields(p.Company)[0]), "https://boards.greenhouse.io/example/jobs/"+p.ExternalID
		}
		id, _, err := ds.UpsertPosting(ctx, p, time.Now().Add(time.Duration(i)*time.Second))
		if err != nil {
			t.Fatal(err)
		}
		ids[p.Title] = id
	}
	if _, err := matching.NewService(criteria{u.ID: c}, ms, ms).Run(ctx, nil); err != nil {
		t.Fatal(err)
	}
	return u.ID, ids
}

var goCriteria = matching.Criteria{Titles: []string{"Go Developer"}, Locations: []string{"Berlin"}, Remote: true, Skills: []string{"Go", "PostgreSQL"}, YearsTotal: "5+",
	Languages: []matching.Language{{Name: "English", Level: "C1"}}}

// startAgent takes the signed-in user through the setup; mode is alone or each.
func startAgent(t *testing.T, a *app, session, mode string) {
	t.Helper()
	for _, step := range []struct {
		path, next string
		form       url.Values
	}{
		{"/setup/found", "/setup/look", url.Values{"first_name": {"Max"}, "last_name": {"Mustermann"}, "city": {"Berlin"}}},
		{"/setup/look", "/setup/pay", url.Values{"titles": {"Go Developer"}, "locations": {"Berlin"}}},
		{"/setup/apply", "/", url.Values{"mode": {mode}, "daily_limit": {"5"}, "mandate": {"on"}}},
	} {
		if rec := a.do(http.MethodPost, step.path, step.form, session, nil); rec.Header().Get("Location") != step.next {
			t.Fatalf("%s: %d %s", step.path, rec.Code, rec.Body.String())
		}
	}
}

// saveFact stores one statement of the page about the user.
func saveFact(t *testing.T, a *app, session, key string, form url.Values) {
	t.Helper()
	if rec := a.do(http.MethodPost, "/me/fact/"+key, form, session, nil); rec.Code != http.StatusSeeOther || rec.Header().Get("Location") != "/me#fact-"+key {
		t.Fatalf("%s: %d %s", key, rec.Code, rec.Body.String())
	}
}

func jobPath(id int64) string { return "/jobs/" + strconv.FormatInt(id, 10) }

func TestJobPages(t *testing.T) {
	a := newApp(t)
	if rec := a.do(http.MethodGet, "/jobs", nil, "", nil); rec.Code != http.StatusSeeOther {
		t.Fatalf("jobs without session: %d", rec.Code)
	}
	session := signedIn(t, a)
	list := func(query string) string {
		return a.do(http.MethodGet, "/jobs"+query, nil, session, nil).Body.String()
	}
	if body := list(""); !strings.Contains(body, `href="/me"`) || strings.Contains(body, "data-job=") {
		t.Fatalf("empty list: %s", body)
	}
	_, ids := addJobs(t, a, goCriteria,
		discovery.Posting{Source: "arbeitnow", ExternalID: "2", Company: "Muster AG", Title: "Sales Manager", Location: "Berlin", URL: "javascript:alert(1)", Description: "Sales."},
		discovery.Posting{ExternalID: "1", Company: "Acme GmbH", Title: "Go Developer", Location: "Berlin", Workplace: "remote", Description: "We use Go and <b>PostgreSQL</b> with our team."},
		discovery.Posting{Source: "stepstone", ExternalID: "3", Company: "Beispiel AG", Title: "Senior Go Developer", Location: "Berlin", URL: "https://www.stepstone.de/stellenangebote--1",
			Description: "We build with Go and PostgreSQL."})
	goID := ids["Go Developer"]

	rec := a.do(http.MethodGet, "/jobs", nil, session, nil)
	checkNonces(t, rec)
	body := rec.Body.String()
	for _, want := range []string{`href="` + jobPath(goID) + `"`, "Senior Go Developer", "Only by hand", `<option value="match" selected`, `name="job" value="` + strconv.FormatInt(goID, 10) + `"`} {
		if !strings.Contains(body, want) {
			t.Errorf("list lacks %q", want)
		}
	}
	if strings.Contains(body, "Sales Manager") {
		t.Error("a job that does not fit is in the list")
	}
	if rec := a.do(http.MethodGet, "/jobs?q="+strings.Repeat("%22", 300)+"&page=-4&workplace=x", nil, session, nil); rec.Code != http.StatusOK {
		t.Fatalf("odd input: %d", rec.Code)
	}
	// The filters and the search.
	for query, want := range map[string]string{"?remote=1": "Go Developer", "?new=1": "Go Developer Senior Go Developer", "?q=beispiel": "Senior Go Developer", "?q=postgresql": "Go Developer Senior Go Developer",
		"?q=nothing": ""} {
		body := list(query)
		for _, title := range []string{"Go Developer", "Senior Go Developer"} {
			if has := strings.Contains(body, `>`+title+`</a>`); has != slices.Contains(titlesIn(want), title) {
				t.Errorf("%s: %s shown %v", query, title, has)
			}
		}
	}

	// htmx gets only the results; a history restore gets the whole page.
	part := a.do(http.MethodGet, "/jobs?remote=1", nil, session, map[string]string{"HX-Request": "true", "HX-Request-Type": "partial"})
	checkNonces(t, part)
	if body := part.Body.String(); strings.Contains(body, "<html") || !strings.Contains(body, "data-job=") || !strings.Contains(part.Header().Get("Vary"), "HX-Request") {
		t.Fatalf("partial: %s", body)
	}
	if body := a.do(http.MethodGet, "/jobs", nil, session, map[string]string{"HX-Request": "true", "HX-History-Restore-Request": "true"}).Body.String(); !strings.Contains(body, "<html") {
		t.Fatal("history restore got a fragment")
	}

	// One job in full.
	page := a.do(http.MethodGet, jobPath(goID), nil, session, nil)
	checkNonces(t, page)
	{
		body := page.Body.String()
		for _, want := range []string{`The title fits &#34;Go Developer&#34;.`, "&lt;b&gt;PostgreSQL", "The posting is in English, a language you work in.", `action="` + jobPath(goID) + `/apply"`, "Apply now"} {
			if !strings.Contains(body, want) {
				t.Errorf("the page lacks %q", want)
			}
		}
		if strings.Contains(body, "match.reason.") {
			t.Error("untranslated reason")
		}
	}
	sales := a.do(http.MethodGet, jobPath(ids["Sales Manager"]), nil, session, nil).Body.String()
	if strings.Contains(sales, "javascript:") || !strings.Contains(sales, "The title fits none of your wanted titles.") {
		t.Error("unsafe link rendered, or the reason that rules the job out is missing")
	}
	// A job on a portal is applied for by hand.
	portal := jobPath(ids["Senior Go Developer"])
	if body := a.do(http.MethodGet, portal, nil, session, nil).Body.String(); strings.Contains(body, "Apply now") || !strings.Contains(body, `action="`+portal+`/hand"`) {
		t.Error("a job on a portal does not offer the folder for doing it by hand")
	}
	kit := a.do(http.MethodPost, portal+"/hand", nil, session, nil).Header().Get("Location")
	if body := a.do(http.MethodGet, kit, nil, session, nil).Body.String(); !strings.Contains(body, `href="https://www.stepstone.de/stellenangebote--1"`) || !strings.Contains(body, `action="`+portal+`/applied"`) {
		t.Errorf("%s is no folder: %s", kit, body)
	}
	for _, path := range []string{"/jobs/0", "/jobs/abc", "/jobs/999999"} {
		if rec := a.do(http.MethodGet, path, nil, session, nil); rec.Code != http.StatusNotFound {
			t.Errorf("%s: %d", path, rec.Code)
		}
	}
}

func titlesIn(s string) (out []string) {
	if strings.HasPrefix(s, "Go Developer") {
		out = append(out, "Go Developer")
	}
	if strings.Contains(s, "Senior") {
		out = append(out, "Senior Go Developer")
	}
	return out
}

// Leaving out a job or a company, and taking it back; the way back stays on this site.
func TestJobSteps(t *testing.T) {
	a := newApp(t)
	session := signedIn(t, a)
	_, ids := addJobs(t, a, goCriteria,
		discovery.Posting{ExternalID: "1", Company: "Acme GmbH", Title: "Go Developer", Location: "Berlin", Description: "Go and PostgreSQL."},
		discovery.Posting{ExternalID: "2", Company: "Muster AG", Title: "Senior Go Developer", Location: "Berlin", Description: "Go and PostgreSQL."},
		discovery.Posting{ExternalID: "3", Company: "Beispiel AG", Title: "Go Developer Cloud", Location: "Berlin", Description: "Go and PostgreSQL."})
	do := func(title, step, back, flash string, more url.Values) {
		t.Helper()
		form := url.Values{"back": {back}}
		for k, v := range more {
			form[k] = v
		}
		rec := a.do(http.MethodPost, jobPath(ids[title])+"/"+step, form, session, nil)
		if rec.Code != http.StatusSeeOther || flashOf(rec) != flash {
			t.Fatalf("%s: %d %q", step, rec.Code, flashOf(rec))
		}
		if want := map[bool]string{true: back, false: "/"}[strings.HasPrefix(back, "/")]; rec.Header().Get("Location") != want {
			t.Errorf("%s leads to %q, want %q", step, rec.Header().Get("Location"), want)
		}
	}
	status := func(title string) string {
		return a.do(http.MethodGet, jobPath(ids[title]), nil, session, nil).Body.String()
	}
	do("Senior Go Developer", "leave", "https://evil.example/", "flash.jobs.left", nil)
	if body := status("Senior Go Developer"); !strings.Contains(body, "You did not want this job.") {
		t.Fatal("the job is not left out")
	}
	do("Senior Go Developer", "leave", "/jobs", "flash.jobs.back", url.Values{"undo": {"1"}})
	if body := status("Senior Go Developer"); !strings.Contains(body, "Planned") {
		t.Fatal("the job does not come back")
	}
	list := func() string { return a.do(http.MethodGet, "/jobs", nil, session, nil).Body.String() }
	many := func(do string, titles ...string) string {
		form := url.Values{"do": {do}, "back": {"/jobs?q=go"}, "job": {"0", "x"}}
		for _, title := range titles {
			form.Add("job", strconv.FormatInt(ids[title], 10))
		}
		return a.do(http.MethodPost, "/jobs/many", form, session, nil).Body.String()
	}
	if body := many("apply", "Go Developer"); !strings.Contains(body, "I start right away.") {
		t.Fatalf("a picked job does not start: %s", regexp.MustCompile(`(?s)<div class="ui-alert.*?</div>`).FindString(body))
	}
	if body := many("leave", "Senior Go Developer", "Go Developer Cloud"); !strings.Contains(body, "I leave out 2 jobs.") || strings.Contains(body, ">Go Developer Cloud</a>") || !strings.Contains(body, `value="go"`) {
		t.Fatal("two picked jobs are not left out, or the search is gone")
	}
	if body := many("undo", "Senior Go Developer", "Go Developer Cloud"); !strings.Contains(body, "2 jobs are back in the list.") || !strings.Contains(body, ">Go Developer Cloud</a>") {
		t.Fatal("they do not come back")
	}
	if !strings.Contains(list(), ">Go Developer Cloud</a>") {
		t.Fatal("the job is not in the list")
	}
	do("Go Developer Cloud", "hide-company", "/jobs", "flash.jobs.company_hidden", nil)
	if strings.Contains(list(), ">Go Developer Cloud</a>") {
		t.Fatal("a job of the company is still in the list")
	}
	// The company is among the statements and can be taken back there.
	if body := a.do(http.MethodGet, "/me", nil, session, nil).Body.String(); !strings.Contains(body, "Beispiel AG") {
		t.Fatal("the company is not on the page about the user")
	}
	saveFact(t, a, session, "out", url.Values{"exclude_companies": {""}})
	if !strings.Contains(list(), ">Go Developer Cloud</a>") {
		t.Fatal("the company does not come back")
	}
	if rec := a.do(http.MethodPost, "/jobs/0/leave", nil, session, nil); rec.Code != http.StatusNotFound {
		t.Errorf("unknown job: %d", rec.Code)
	}
}

func TestJobByLink(t *testing.T) {
	a := newApp(t)
	session := signedIn(t, a)

	// 1. Ingest job from HTTP URL
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "text/html")
		_, _ = w.Write([]byte(`<!DOCTYPE html>
<html>
<head>
  <title>Distributed Systems Engineer - Acme Cloud Corp</title>
  <script type="application/ld+json">
  {
    "@context": "https://schema.org/",
    "@type": "JobPosting",
    "title": "Distributed Systems Engineer",
    "description": "<p>Design distributed consensus algorithms in Go.</p>",
    "identifier": {
      "@type": "PropertyValue",
      "value": "acme-cloud-99"
    },
    "hiringOrganization": {
      "@type": "Organization",
      "name": "Acme Cloud Corp"
    },
    "jobLocation": {
      "@type": "Place",
      "address": {
        "@type": "PostalAddress",
        "addressLocality": "Berlin"
      }
    },
    "baseSalary": {
      "@type": "MonetaryAmount",
      "currency": "EUR",
      "value": {
        "@type": "QuantitativeValue",
        "minValue": 85000,
        "maxValue": 105000,
        "unitText": "YEAR"
      }
    }
  }
  </script>
</head>
<body>
  <h1>Distributed Systems Engineer</h1>
</body>
</html>`))
	}))
	defer ts.Close()

	// Import job via standard form POST
	importRec := a.do(http.MethodPost, "/jobs/import", url.Values{"url": {ts.URL + "/jobs/99"}}, session, nil)
	if importRec.Code != http.StatusSeeOther {
		t.Fatalf("job import redirect code: got %d, want %d", importRec.Code, http.StatusSeeOther)
	}
	loc := importRec.Header().Get("Location")
	if !strings.HasPrefix(loc, "/jobs/") {
		t.Fatalf("job import Location = %q, want /jobs/{id}", loc)
	}

	// Verify job detail page
	detailRec := a.do(http.MethodGet, loc, nil, session, nil)
	if detailRec.Code != http.StatusOK {
		t.Fatalf("job detail page: got %d, want 200", detailRec.Code)
	}
	detailBody := detailRec.Body.String()
	if !strings.Contains(detailBody, "Distributed Systems Engineer") {
		t.Errorf("detail body missing job title")
	}
	if !strings.Contains(detailBody, "Acme Cloud Corp") {
		t.Errorf("detail body missing company name")
	}
	// A job added by its link says whether it was known: the first time it was new (#674).
	if got := flashOf(importRec); got != "flash.import.new" {
		t.Errorf("first import flash = %q, want flash.import.new", got)
	}

	// The second time the job is known; a link nobody can read says so next to the field.
	again := a.do(http.MethodPost, "/jobs/import", url.Values{"url": {ts.URL + "/jobs/99"}}, session, nil)
	if again.Code != http.StatusSeeOther {
		t.Fatalf("second import: %d", again.Code)
	}
	if rec := a.do(http.MethodPost, "/jobs/import", url.Values{"url": {"no address"}}, session, nil); rec.Code != http.StatusUnprocessableEntity || !strings.Contains(rec.Body.String(), "This is not a web address.") {
		t.Errorf("a bad link: %d", rec.Code)
	}
	if got := flashOf(again); got != "flash.import.known" {
		t.Errorf("second import flash = %q, want flash.import.known", got)
	}
	if c, err := discoverystore.New(a.pool).Coverage(t.Context(), time.Now().AddDate(0, 0, -90), 5); err != nil || c.Reports != 2 || c.New != 1 || c.Known != 1 {
		t.Errorf("coverage after two imports = %+v, %v", c, err)
	}

	// Starting a full search and adding career pages belong to the admins.
	for _, path := range []string{"/admin/jobs/crawler/start", "/admin/jobs/sources"} {
		if rec := a.do(http.MethodPost, path, url.Values{"url": {"https://jobs.lever.co/syntheticcorp"}}, session, nil); rec.Code != http.StatusNotFound {
			t.Errorf("a user posts to %s: %d", path, rec.Code)
		}
	}
}

// A job's skills and the CV an application to it sends can be changed on the job.
func TestJobSkillsAndCV(t *testing.T) {
	a := newApp(t)
	ctx := t.Context()
	session := signedIn(t, a)
	var cvs []string
	for _, name := range []string{"backend", "frontend"} {
		if rec := a.upload("cv", "cv-"+name+".pdf", []byte("%PDF-1.7\nCV of Max Mustermann "+name), session); rec.Code != http.StatusSeeOther {
			t.Fatalf("upload %s: %d", name, rec.Code)
		}
		page := a.do(http.MethodGet, "/me", nil, session, nil).Body.String()
		for _, m := range regexp.MustCompile(`data-doc="([0-9a-f-]{36})"`).FindAllStringSubmatch(page, -1) {
			if !slices.Contains(cvs, m[1]) {
				cvs = append(cvs, m[1])
			}
		}
	}
	for i, focus := range []string{"golang, postgresql", "react, typescript"} {
		if rec := a.do(http.MethodPost, "/documents/"+cvs[i]+"/variant", url.Values{"label": {[]string{"Backend CV", "Frontend CV"}[i]}, "language": {"en"}, "focus": {focus}}, session, nil); rec.Code != http.StatusSeeOther {
			t.Fatalf("variant %d: %d", i, rec.Code)
		}
	}
	saveFact(t, a, session, "speak", url.Values{"language-0": {"English"}, "level-0": {"C1"}})
	if rec := a.do(http.MethodPost, "/me/skills", url.Values{"new_skills": {"Go"}}, session, nil); rec.Code != http.StatusSeeOther {
		t.Fatalf("skills: %d", rec.Code)
	}
	c := goCriteria
	c.Skills = []string{"Go"}
	maxID, ids := addJobs(t, a, c, discovery.Posting{ExternalID: "100", Company: "Acme Backend Tech", Title: "Senior Go Developer", Location: "Berlin", Workplace: "remote",
		Description: "We are seeking a Senior Go Developer. You will build distributed systems using Go, PostgreSQL, and Docker."})
	path := jobPath(ids["Senior Go Developer"])
	body := a.do(http.MethodGet, path, nil, session, nil).Body.String()
	for _, want := range []string{`name="skill" value="PostgreSQL"`, `name="skill" value="Docker"`, "Backend CV", "Frontend CV", "fits this job best"} {
		if !strings.Contains(body, want) {
			t.Errorf("page lacks %q", want)
		}
	}
	hx := map[string]string{"HX-Request": "true"}
	if rec := a.do(http.MethodPost, path+"/skills", url.Values{"skill": {"Docker"}}, session, hx); rec.Code != http.StatusOK || strings.Contains(rec.Body.String(), `name="skill" value="Docker"`) ||
		!strings.Contains(rec.Body.String(), `name="skill" value="PostgreSQL"`) {
		t.Fatalf("add skill %d: %s", rec.Code, rec.Body.String())
	}
	if body := a.do(http.MethodGet, "/me", nil, session, nil).Body.String(); !strings.Contains(body, "Docker") {
		t.Error("the skill is not in the profile")
	}
	if rec := a.do(http.MethodPost, path+"/cv", url.Values{"cv_id": {cvs[1]}}, session, hx); rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), "data-cv-pick") {
		t.Fatalf("set cv %d: %s", rec.Code, rec.Body.String())
	}
	var stored *uuid.UUID
	if err := db.InSystemTx(ctx, a.pool, func(tx pgx.Tx) error {
		return tx.QueryRow(ctx, "SELECT cv_document_id FROM applications WHERE user_id = $1", maxID).Scan(&stored)
	}); err != nil {
		t.Fatal(err)
	}
	if stored == nil || stored.String() != cvs[1] {
		t.Fatalf("stored cv = %v, want %s", stored, cvs[1])
	}
	for form, step := range map[string]string{"skill=Kubernetes": "/skills", "cv_id=" + cvs[0]: "/cv"} {
		v, _ := url.ParseQuery(form)
		if rec := a.do(http.MethodPost, path+step, v, session, nil); rec.Code != http.StatusSeeOther || rec.Header().Get("Location") != path {
			t.Errorf("%s without a script: %d %s", step, rec.Code, rec.Header().Get("Location"))
		}
	}
}

// Apply now is one click: the application starts at once, whatever the mode, and never twice.
func TestApplyNow(t *testing.T) {
	a := newApp(t)
	ctx := t.Context()
	if rec := a.do(http.MethodPost, "/jobs/1/apply", nil, "", nil); rec.Code != http.StatusSeeOther || rec.Header().Get("Location") != "/login" {
		t.Fatalf("without session: %d %s", rec.Code, rec.Header().Get("Location"))
	}
	session := signedIn(t, a)
	for _, path := range []string{"/jobs/0/apply", "/jobs/-1/apply", "/jobs/999999/apply"} {
		if rec := a.do(http.MethodPost, path, nil, session, nil); rec.Code != http.StatusNotFound {
			t.Errorf("post %s: %d, want 404", path, rec.Code)
		}
	}
	maxID, ids := addJobs(t, a, goCriteria,
		discovery.Posting{ExternalID: "1", Company: "Cloud Systems AG", Title: "Go Developer", Location: "Berlin", Description: "Go and PostgreSQL."},
		discovery.Posting{Source: "arbeitnow", ExternalID: "2", Company: "Muster AG", Title: "Senior Go Developer", Location: "Berlin", URL: "https://example.org/2",
			ApplyURL: "mailto:jobs@example.org", Description: "Go and PostgreSQL."})
	path := jobPath(ids["Go Developer"])
	rec := a.do(http.MethodPost, path+"/apply", nil, session, nil)
	if rec.Code != http.StatusSeeOther || rec.Header().Get("Location") != path || flashOf(rec) != "flash.jobs.started" {
		t.Fatalf("apply: %d %s %q", rec.Code, rec.Header().Get("Location"), flashOf(rec))
	}
	var id uuid.UUID
	var state string
	if err := db.InSystemTx(ctx, a.pool, func(tx pgx.Tx) error {
		return tx.QueryRow(ctx, "SELECT id, state FROM applications WHERE user_id = $1", maxID).Scan(&id, &state)
	}); err != nil || state != "queued" {
		t.Fatalf("application %q %v", state, err)
	}
	if body := a.do(http.MethodGet, path, nil, session, nil).Body.String(); !strings.Contains(body, `href="/applications/`+id.String()+`"`) || strings.Contains(body, "Apply now") {
		t.Error("the job does not lead to its application")
	}
	if rec := a.do(http.MethodPost, path+"/apply", nil, session, nil); flashOf(rec) == "flash.jobs.started" {
		t.Error("a second application was started")
	}
	// An address only takes mail: the user writes it.
	if rec := a.do(http.MethodPost, jobPath(ids["Senior Go Developer"])+"/apply", nil, session, nil); flashOf(rec) != "flash.jobs.not_started.mail" {
		t.Errorf("mail job: %q", flashOf(rec))
	}
	var n int
	if err := db.InSystemTx(ctx, a.pool, func(tx pgx.Tx) error {
		return tx.QueryRow(ctx, "SELECT count(*) FROM applications WHERE user_id = $1", maxID).Scan(&n)
	}); err != nil || n != 1 {
		t.Fatalf("%d applications, want 1 (%v)", n, err)
	}
}

var (
	cspNonce = regexp.MustCompile(`script-src 'nonce-([A-Za-z0-9_-]+)'`)
	tagRx    = regexp.MustCompile(`<[a-z]+\s[^>]*>`)
	hxAttr   = regexp.MustCompile(`\shx-[a-z-]+=`)
	nonceRx  = regexp.MustCompile(`nonce="[^"]*"`)
)

// checkNonces: every script and every element with htmx attributes carries the response's CSP nonce.
func checkNonces(t *testing.T, rec *httptest.ResponseRecorder) {
	t.Helper()
	m := cspNonce.FindStringSubmatch(rec.Header().Get("Content-Security-Policy"))
	if m == nil {
		t.Fatalf("no nonce in CSP %q", rec.Header().Get("Content-Security-Policy"))
	}
	for _, tag := range tagRx.FindAllString(rec.Body.String(), -1) {
		if strings.HasPrefix(tag, "<script") && !strings.Contains(tag, `nonce="`+m[1]+`"`) {
			t.Errorf("script without nonce: %s", tag)
		}
		if hxAttr.MatchString(strings.ReplaceAll(tag, " hx-nonce=", " x=")) && !strings.Contains(tag, `hx-nonce="`+m[1]+`"`) {
			t.Errorf("htmx element without nonce: %s", tag)
		}
	}
}

func withoutNonces(s string) string { return nonceRx.ReplaceAllString(s, `nonce=""`) }

// flashOf returns the one-time message a response leaves for the next page.
func flashOf(rec *httptest.ResponseRecorder) string {
	for _, c := range rec.Result().Cookies() {
		if c.Name == "flash" {
			return c.Value
		}
	}
	return ""
}
