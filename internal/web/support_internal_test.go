package web

import (
	"bytes"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"

	"github.com/1xxn/getafjob/internal/platform/i18n"
)

// visit asks a scene for a page; panel asks as js/help.js does.
func visit(t *testing.T, h http.Handler, s scenery, method, path string, body *bytes.Buffer, kind string, panel bool) *httptest.ResponseRecorder {
	t.Helper()
	if body == nil {
		body = &bytes.Buffer{}
	}
	r := httptest.NewRequest(method, path, body)
	r.Header.Set("Accept", "text/html")
	if kind != "" {
		r.Header.Set("Content-Type", kind)
	}
	if panel {
		r.Header.Set("X-Help", "panel")
	}
	if s.token != "" {
		r.AddCookie(&http.Cookie{Name: SessionCookie, Value: s.token})
	}
	w := httptest.NewRecorder()
	h.ServeHTTP(w, r)
	return w
}

func form(kv ...string) (*bytes.Buffer, string) {
	v := url.Values{}
	for i := 0; i < len(kv); i += 2 {
		v.Set(kv[i], kv[i+1])
	}
	return bytes.NewBufferString(v.Encode()), "application/x-www-form-urlencoded"
}

func TestHelpInThePanelIsOnlyTheInnerPart(t *testing.T) {
	s := newScenery("chat", i18n.EN)
	h := s.handler()
	for path, want := range map[string]string{"/help": "Your messages", "/help?q=stopped": "help-list", "/help/all": "help-links", "/help/why-stopped": "Why did an application stop?",
		"/help/write": "help-form", "/help/messages": "help-mine", "/help/messages/" + labChat.String(): "data-chat"} {
		page, part := visit(t, h, s, "GET", path, nil, "", false), visit(t, h, s, "GET", path, nil, "", true)
		if page.Code != 200 || !strings.Contains(page.Body.String(), "<html") || !strings.Contains(page.Body.String(), want) {
			t.Errorf("%s as a page: %d", path, page.Code)
		}
		if part.Code != 200 || strings.Contains(part.Body.String(), "<html") || !strings.Contains(part.Body.String(), want) {
			t.Errorf("%s in the panel: %d", path, part.Code)
		}
	}
	if w := visit(t, h, s, "GET", "/help/nothing", nil, "", false); w.Code != 404 {
		t.Errorf("an unknown question: %d", w.Code)
	}
}

func TestWriteToSupport(t *testing.T) {
	s := newScenery("week", i18n.EN)
	h := s.handler()
	app := s.apps.byKey("stuck").String()
	if w := visit(t, h, s, "GET", "/applications/"+app, nil, "", false); !strings.Contains(w.Body.String(), "/help/write?app="+app) {
		t.Error("a stopped application does not offer to ask")
	}
	if w := visit(t, h, s, "GET", "/help/write?app="+app, nil, "", true); !strings.Contains(w.Body.String(), "Eichenhof Versicherung") || strings.Contains(w.Body.String(), "checked") {
		t.Error("the form names the application and asks before support looks")
	}
	b, kind := form("text", " ", "topic", "agent")
	if w := visit(t, h, s, "POST", "/help/messages", b, kind, true); w.Code != 422 || !strings.Contains(w.Body.String(), "Please write a message first.") {
		t.Errorf("an empty message: %d", w.Code)
	}

	send := func(name string, data []byte) *httptest.ResponseRecorder {
		var body bytes.Buffer
		m := multipart.NewWriter(&body)
		_ = m.WriteField("text", "It stopped <b>twice</b>")
		_ = m.WriteField("app", app)
		_ = m.WriteField("topic", "application")
		_ = m.WriteField("look", "on")
		f, _ := m.CreateFormFile("file", name)
		_, _ = f.Write(data)
		_ = m.Close()
		return visit(t, h, s, "POST", "/help/messages", &body, m.FormDataContentType(), true)
	}
	if w := send("run.exe", []byte("MZ and more")); w.Code != 422 || !strings.Contains(w.Body.String(), "Only pictures and PDFs") || !strings.Contains(w.Body.String(), "It stopped") {
		t.Errorf("a program as a file: %d", w.Code)
	}
	w := send("a.png", labPicture)
	at := w.Header().Get("Location")
	if w.Code != http.StatusSeeOther || !strings.HasPrefix(at, "/help/messages/") {
		t.Fatalf("sent: %d %q", w.Code, at)
	}
	body := visit(t, h, s, "GET", at, nil, "", true).Body.String()
	if !strings.Contains(body, "&lt;b&gt;twice&lt;/b&gt;") || !strings.Contains(body, "Support may look at this application until") {
		t.Error("the thread shows the message as text and the permission")
	}
	_, rest, _ := strings.Cut(body, `src="/help/files/`)
	id, _, _ := strings.Cut(rest, `"`)
	img := visit(t, h, s, "GET", "/help/files/"+id, nil, "", false)
	if img.Code != 200 || img.Header().Get("Content-Type") != "image/png" || !strings.Contains(img.Header().Get("Content-Security-Policy"), "sandbox") {
		t.Errorf("the picture: %d %v", img.Code, img.Header())
	}
	b, kind = form("on", "0")
	if w := visit(t, h, s, "POST", at+"/look", b, kind, true); w.Code != 204 {
		t.Errorf("taken back: %d", w.Code)
	}
	if body = visit(t, h, s, "GET", at, nil, "", true).Body.String(); strings.Contains(body, "may look at this application until") {
		t.Error("the permission is gone")
	}
	b, kind = form("helpful", "1")
	if w := visit(t, h, s, "POST", at+"/solve", b, kind, false); w.Header().Get("Location") != at {
		t.Errorf("solved without the script: %d %q", w.Code, w.Header().Get("Location"))
	}
	if body = visit(t, h, s, "GET", at, nil, "", true).Body.String(); !strings.Contains(body, "Good to hear") {
		t.Error("the thread thanks for the word at the end")
	}
}

func TestVisitorWritesToSupport(t *testing.T) {
	s := newScenery("none", i18n.EN)
	s.token = ""
	h := s.handler()
	start := visit(t, h, s, "GET", "/", nil, "", false).Body.String()
	if !strings.Contains(start, `action="/help/ask"`) {
		t.Error("the start page has no form to write")
	}
	b, kind := form("email", "nobody", "text", "Hello")
	if w := visit(t, h, s, "POST", "/help/ask", b, kind, false); w.Code != 422 || !strings.Contains(w.Body.String(), "Hello") {
		t.Errorf("a wrong address: %d", w.Code)
	}
	b, kind = form("email", "nina@example.org", "text", "Hello", "website", "spam")
	if w := visit(t, h, s, "POST", "/help/ask", b, kind, false); w.Code != 200 {
		t.Errorf("a robot is told the same: %d", w.Code)
	}
	b, kind = form("email", "nina@example.org", "text", "Hello")
	if w := visit(t, h, s, "POST", "/help/ask", b, kind, false); w.Code != 200 || !strings.Contains(w.Body.String(), "One click is missing") {
		t.Errorf("sent: %d", w.Code)
	}
	for _, path := range []string{"/help/m/" + strings.Repeat("a", 58), "/help/m/x", "/help/m/x/files/" + labID(790).String(), "/help/m/x/events"} {
		if w := visit(t, h, s, "GET", path, nil, "", false); w.Code != 404 {
			t.Errorf("%s: %d", path, w.Code)
		}
	}
	for _, path := range []string{"/help/messages", "/help/messages/" + labChat.String()} {
		if w := visit(t, h, s, "GET", path, nil, "", false); w.Header().Get("Location") != "/login" {
			t.Errorf("%s without an account: %d", path, w.Code)
		}
	}
	page := visit(t, h, s, "GET", "/help/"+"captcha", nil, "", false).Body.String()
	if !strings.Contains(page, `rel="canonical" href="https://jobs.example.org/help/captcha"`) {
		t.Error("a question has no address for search engines")
	}
	if m := visit(t, h, s, "GET", "/sitemap.xml", nil, "", false).Body.String(); !strings.Contains(m, "/help/captcha?lang=de") {
		t.Error("the questions are not in the sitemap")
	}
}

// Without an operator there is nobody to write to; the questions stay.
func TestNoSupportWithoutOperator(t *testing.T) {
	s := newScenery("week", i18n.EN)
	s.srv.Support = nil
	h := s.handler()
	if w := visit(t, h, s, "GET", "/help", nil, "", false); w.Code != 200 || strings.Contains(w.Body.String(), "/help/write") {
		t.Errorf("help: %d", w.Code)
	}
	if w := visit(t, h, s, "GET", "/applications/"+s.apps.byKey("stuck").String(), nil, "", false); w.Code != 200 || strings.Contains(w.Body.String(), "/help/write") {
		t.Errorf("application: %d", w.Code)
	}
}
