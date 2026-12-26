package web_test

import (
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"testing"
)

// withCV signs somebody in and reads the CV of the audit: an address without a country, and a student job.
func withCV(t *testing.T) (a *app, session string, get func(string) string) {
	t.Helper()
	a = newApp(t)
	session = signedIn(t, a)
	get = func(path string) string { return a.do(http.MethodGet, path, nil, session, nil).Body.String() }
	cv := cvDocx(t, "Max Mustermann", "Musterweg 1, 20095 Hamburg", "max.mustermann@example.org",
		"Experience", "Backend Engineer at Muster GmbH 01/2020 - present", "Took part in the on-call rotation, wrote unit tests in Go",
		"Working Student Backend at Beispiel Labor GmbH 04/2017 - 12/2019", "Skills", "Go, Kubernetes, GitHub Copilot")
	if rec := a.uploadTo("/setup/cv", "cv.docx", cv, session); rec.Header().Get("Location") != "/setup/found" {
		t.Fatalf("upload %d %s", rec.Code, rec.Body.String())
	}
	return a, session, get
}

// The setup shows the years letters and forms name, without the student job, and takes no text for them.
func TestSetupShowsTheYears(t *testing.T) {
	a, session, get := withCV(t)
	years := func() string {
		m := regexp.MustCompile(`name="years_total"[^>]*value="(\d*)"|value="(\d*)"[^>]*name="years_total"`).FindStringSubmatch(get("/setup/found"))
		if m == nil {
			t.Fatal("the years are not shown")
		}
		return m[1] + m[2]
	}
	if got := years(); got != "6" && got != "7" { // since 01/2020
		t.Errorf("%s years", got)
	}
	if rec := a.do(http.MethodPost, "/setup/found", url.Values{"years_total": {"viele"}}, session, nil); rec.Code != http.StatusUnprocessableEntity {
		t.Errorf("text as years: %d", rec.Code)
	}
	a.do(http.MethodPost, "/setup/found", url.Values{"years_total": {"5"}}, session, nil)
	if got := years(); got != "5" {
		t.Errorf("%s years after the correction", got)
	}
}

// "Go on" says nothing about what somebody has not done; only the yes to that question does. What the CV shows is marked.
func TestSettledIsItsOwnQuestion(t *testing.T) {
	a, session, get := withCV(t)
	page := get("/setup/skills")
	marked := func(name string) bool {
		return regexp.MustCompile(`<input[^>]*value="` + name + `"[^>]*checked`).MatchString(page)
	}
	if !marked("On-call") || !marked("Automated tests") || marked("Scrum") || marked("Cursor") {
		t.Errorf("marked: on-call %v, tests %v, Scrum %v, Cursor %v", marked("On-call"), marked("Automated tests"), marked("Scrum"), marked("Cursor"))
	}
	if regexp.MustCompile(`name="settled"[^>]*checked`).MatchString(page) || !strings.Contains(page, `name="settled"`) {
		t.Error("the question for the rest is missing or answered already")
	}
	const settled = "With technologies that are not named here or in your CV"
	for _, c := range []struct {
		form url.Values
		want bool
	}{{url.Values{}, false}, {url.Values{"settled": {"1"}}, true}, {url.Values{"asked": {"Scrum"}, "know": {"Scrum"}}, true}, {url.Values{"settled": {"0"}}, false}} {
		if rec := a.do(http.MethodPost, "/setup/skills", c.form, session, nil); rec.Code != http.StatusSeeOther {
			t.Fatalf("%v: %d", c.form, rec.Code)
		}
		if got := strings.Contains(get("/me"), settled); got != c.want {
			t.Errorf("after %v the profile says no to the rest: %v", c.form, got)
		}
	}
}

// Fields with a meaning take no other text, and say so where it was typed.
func TestFieldsTakeWhatTheyMean(t *testing.T) {
	a, session, get := withCV(t)
	hx := map[string]string{"HX-Request": "true"}
	for _, c := range []struct{ path, field, value, says string }{
		{"/setup/pay", "salary_expectation", "verhandelbar abc", "Please enter a yearly salary"},
		{"/setup/pay", "amount", "abc", "Please enter a yearly salary"},
		{"/me/fact/pay", "salary_expectation", "a lot", "Please enter a yearly salary"},
		{"/me/fact/years", "years_total", "many", "Please enter full years"},
		{"/me/fact/years", "years_relevant", "some", "Please enter full years"},
		{"/me/fact/start", "notice_period", "abc", "Please enter a period"},
		{"/me/fact/start", "earliest_start", "soon", "Please enter a date"},
		{"/me/fact/permit", "work_countries", "Atlantis", "I do not know this country"},
		{"/me/fact/place", "remote_regions", "Atlantis", "I do not know this country"},
		{"/me/fact/contact", "country", "Atlantis", "I do not know this country"},
		{"/setup/permit", "work_countries", "Atlantis", "I do not know this country"},
		{"/setup/start", "notice_period", "abc", "Please enter a period"},
	} {
		rec := a.do(http.MethodPost, c.path, url.Values{c.field: {c.value}, "start": {"other"}}, session, hx)
		if body := rec.Body.String(); rec.Code != http.StatusUnprocessableEntity || !strings.Contains(body, c.says) || !strings.Contains(body, `aria-invalid="true"`) {
			t.Errorf("%s %s=%q: %d, says so: %v", c.path, c.field, c.value, rec.Code, strings.Contains(body, c.says))
		}
	}
	if body := get("/me"); strings.Contains(body, "abc") || strings.Contains(body, "Atlantis") {
		t.Error("a refused value was stored")
	}
	for in, want := range map[string]string{"verhandelbar": "you say it is <", "82k": "82,000 €", "70.000 - 80.000": "70,000 to 80,000 €"} {
		if rec := a.do(http.MethodPost, "/setup/pay", url.Values{"salary_expectation": {in}}, session, nil); rec.Code != http.StatusSeeOther {
			t.Errorf("%q refused", in)
		}
		if !strings.Contains(get("/me"), want) {
			t.Errorf("%q does not say %q", in, want)
		}
	}
}
