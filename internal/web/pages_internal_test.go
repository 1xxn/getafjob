package web

import (
	"html"
	"net/http"
	"net/http/httptest"
	"net/url"
	"regexp"
	"slices"
	"strings"
	"testing"

	"github.com/1xxn/getafjob/internal/platform/i18n"
	"github.com/1xxn/getafjob/internal/web/views"
)

// get asks for a page of the scene like its user would.
func (s scenery) get(path string, part bool) *httptest.ResponseRecorder {
	r := httptest.NewRequest(http.MethodGet, path, nil)
	return s.do(r, part)
}

func (s scenery) post(path string, form url.Values, part bool) *httptest.ResponseRecorder {
	r := httptest.NewRequest(http.MethodPost, path, strings.NewReader(form.Encode()))
	r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	return s.do(r, part)
}

func (s scenery) do(r *http.Request, part bool) *httptest.ResponseRecorder {
	r.Header.Set("Accept", "text/html")
	r.AddCookie(&http.Cookie{Name: SessionCookie, Value: s.token})
	if part {
		r.Header.Set("HX-Request", "true")
		r.Header.Set("HX-Request-Type", "partial")
	}
	w := httptest.NewRecorder()
	s.handler().ServeHTTP(w, r)
	return w
}

// paths are all pages of a scene.
func (s scenery) paths() []string {
	out := []string{"/", "/applications", "/applications?group=waiting", "/applications?q=nord", "/jobs", "/jobs?q=nothing+like+this", "/jobs?fit=strong&new=1", "/jobs/3", "/me", "/me?q=visa",
		"/me?q=zzz", "/me?edit=place", "/me?edit=skills", "/report", "/round", "/settings",
		"/plan", "/plans?code=WINTER50", "/plans?code=FRIENDS", "/cancel", "/withdraw", "/account/address", "/account/delete", "/terms/new", "/terms/mine", "/results", "/history", "/settings/apply", "/settings/notify", "/settings/mail", "/settings/sign-in", "/settings/look", "/settings/data"}
	if s.srv.Devices != nil {
		out = append(out, "/settings/computer")
	}
	for _, step := range views.SetupSteps {
		out = append(out, "/setup/"+step)
	}
	for _, a := range s.apps.list[:min(len(s.apps.list), 24)] {
		out = append(out, "/applications/"+a.ID.String())
	}
	return out
}

var (
	missingKey = regexp.MustCompile(`>\s*[a-z]+(\.[a-z0-9_-]+)+\s*<|"[a-z]+(\.[a-z0-9_-]+){1,5}"`)
	leftOpen   = regexp.MustCompile(`\{[a-z_]+(\|[^}]*)?\}`)
	titleRx    = regexp.MustCompile(`<title>([^<]+)</title>`)
	h1Rx       = regexp.MustCompile(`<h1[ >]`)
	idRx       = regexp.MustCompile(` id="([^"]+)"`)
	labelRx    = regexp.MustCompile(`<label[^>]* for="([^"]+)"`)
)

// Every page renders in every situation and both languages: one heading, no text the catalog lacks, no parameter left
// open, no id twice, every label with its control.
func TestEveryPageInEveryScene(t *testing.T) {
	for _, l := range i18n.Locales {
		for _, name := range scenes {
			if slices.Contains(consoleScenes, name) {
				continue // their pages are those of the console: TestEveryConsolePage
			}
			s := newScenery(name, l)
			for _, p := range s.paths() {
				rec := s.get(p, false)
				if rec.Code == http.StatusSeeOther && (p == "/setup/stories" || p == "/setup/papers" && s.srv.Papers == nil) {
					continue // nothing to show
				}
				if rec.Code != http.StatusOK {
					t.Errorf("%s %s %s: %d", l, name, p, rec.Code)
					continue
				}
				at, body := string(l)+" "+name+" "+p, rec.Body.String()
				checkPage(t, at, body)
				checkCounts(t, at, body)
				checkOwnAddress(t, at, body)
			}
		}
	}
}

// The pages of the console on a calm day, a bad one, an empty instance and for support: they open, every text has its
// words and its numbers.
func TestEveryConsolePage(t *testing.T) {
	for _, l := range i18n.Locales {
		for _, pic := range consoleAlbum() {
			rec := newScenery(pic.scene, l).get(pic.path, false)
			if at := string(l) + " " + pic.scene + " " + pic.path; rec.Code != http.StatusOK {
				t.Errorf("%s: %d", at, rec.Code)
			} else {
				checkPage(t, at, notATextRx.ReplaceAllString(rec.Body.String(), ""))
			}
		}
	}
}

// notATextRx is what looks like the key of a missing text or an open parameter and is none: names of settings and form
// fields, a file, the route of an error.
var notATextRx = regexp.MustCompile(`( name| value)="[a-z_.]+"|form\.png|\{id\}`)

func checkPage(t *testing.T, where, body string) {
	t.Helper()
	if m := titleRx.FindStringSubmatch(body); m == nil || leftOpen.MatchString(html.UnescapeString(m[1])) {
		t.Errorf("%s: title %q", where, m)
	}
	i := strings.Index(body, "<body")
	if i < 0 {
		t.Errorf("%s: no body", where)
		return
	}
	body = sourceRx.ReplaceAllString(body[i:], "")
	if n := len(h1Rx.FindAllString(body, -1)); n != 1 {
		t.Errorf("%s: %d headings of the first level", where, n)
	}
	for _, m := range missingKey.FindAllString(body, -1) {
		key := strings.Trim(m, "<>\" \n\t")
		if !strings.Contains(key, "example") && !strings.Contains(key, "schema.org") && !strings.HasPrefix(key, "getafjob") {
			t.Errorf("%s: text %q is not in the catalog", where, key)
		}
	}
	if m := leftOpen.FindString(html.UnescapeString(tagRx.ReplaceAllString(body, " "))); m != "" {
		t.Errorf("%s: parameter %s has no value", where, m)
	}
	ids := map[string]bool{}
	for _, m := range idRx.FindAllStringSubmatch(body, -1) {
		if ids[m[1]] {
			t.Errorf("%s: id %q twice", where, m[1])
		}
		ids[m[1]] = true
	}
	for _, m := range labelRx.FindAllStringSubmatch(body, -1) {
		if !ids[m[1]] {
			t.Errorf("%s: label for %q has no control", where, m[1])
		}
	}
}

// sourceRx is the source of a value on the review form, a key only the server reads.
var sourceRx = regexp.MustCompile(`name="source" value="[^"]*"`)

var tagRx = regexp.MustCompile(`<[^>]*>`)
