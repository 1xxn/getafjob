package app

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/go-rod/rod"
	"github.com/go-rod/rod/lib/proto"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/1xxn/getafjob/internal/application"
	applicationstore "github.com/1xxn/getafjob/internal/application/adapters/pgstore"
	"github.com/1xxn/getafjob/internal/identity"
	"github.com/1xxn/getafjob/internal/platform/db"
)

// formSite is a site with application forms that counts what it gets.
type formSite struct {
	*httptest.Server
	mu   sync.Mutex
	sent []string
	slow time.Duration // before it answers a form
}

// swapLabels gives the fields each other's labels as soon as something is typed.
const swapLabels = `<script>document.addEventListener("input", () => {
  const all = [...document.querySelectorAll("label")];
  const texts = all.map((l) => l.textContent);
  all.forEach((l, i) => { l.textContent = texts[(i + 1) % all.length]; });
}, true);</script>`

func startForms(t *testing.T) *formSite {
	t.Helper()
	x := &formSite{}
	files := http.FileServer(http.Dir("../../testdata/fixtures/site"))
	x.Server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			if name, ok := strings.CutPrefix(r.URL.Path, "/swapped_"); ok { // the page changes under the hands of whoever fills it in
				b, _ := os.ReadFile("../../testdata/fixtures/site/" + filepath.Base(name))
				w.Header().Set("Content-Type", "text/html; charset=utf-8")
				_, _ = w.Write(b)
				_, _ = io.WriteString(w, swapLabels)
				return
			}
			files.ServeHTTP(w, r)
			return
		}
		b, _ := io.ReadAll(io.LimitReader(r.Body, 1<<20))
		x.mu.Lock()
		x.sent = append(x.sent, string(b))
		wait := x.slow
		x.mu.Unlock()
		time.Sleep(wait)
		w.WriteHeader(http.StatusNoContent)
	}))
	t.Cleanup(x.Close)
	return x
}

func (x *formSite) got(form string) (out []string) {
	x.mu.Lock()
	defer x.mu.Unlock()
	for _, b := range x.sent {
		if strings.Contains(b, `"`+form+`"`) {
			out = append(out, b)
		}
	}
	return out
}

// The extension in a real browser against the whole server: it is connected with a click on the settings page, takes one
// application after the other, fills each in in a tab in the background and sends it once.
//
//	GETAFJOB_CHROMIUM_BIN=... go test ./internal/app -run TestExtensionSends -v
func TestExtensionSends(t *testing.T) {
	bin := os.Getenv("GETAFJOB_CHROMIUM_BIN")
	if bin == "" {
		t.Skip("set GETAFJOB_CHROMIUM_BIN")
	}
	for i := range application.Systems { // the fixture site lies on 127.0.0.1
		if application.Systems[i].Extension {
			application.Systems[i].Hosts = append(application.Systems[i].Hosts, "0.1")
		}
	}
	ctx := t.Context()
	forms := startForms(t)
	srv := startLive(t, forms.URL, 12, "GETAFJOB_PACE=false")
	devices := application.NewDevices(srv.apps, applicationstore.New(srv.pool))
	home := t.TempDir()
	br, id := startExtension(t, bin, home)

	// Connected with a click: the page of the app is in front, the popup opens over it.
	page := signedIn(t, br, srv)
	page.MustNavigate(srv.base + "/settings/computer").MustWaitLoad()
	helper := br.MustPage("chrome-extension://" + id + "/popup/popup.html")
	// A popup closes when a test looks at it, so it is opened as a tab that takes the page for the one in front.
	tab := helper.MustEval(`async (site) => (await chrome.tabs.query({ url: 'http://localhost/*' }))[0].id`).Int()
	popup := br.MustPage("")
	popup.MustEvalOnNewDocument(fmt.Sprintf("chrome.tabs.query = async () => [{ id: %d }];", tab))
	popup.MustNavigate("chrome-extension://" + id + "/popup/popup.html")
	soon(t, "the popup knows the page", 10*time.Second, func() bool { return popup.MustElement("#connect-btn").MustVisible() })
	popup.MustActivate()
	popup.MustElement("#connect-btn").MustClick()
	var mine application.Device
	soon(t, "connected", 15*time.Second, func() bool {
		if e := popup.MustElement("#connect-error"); e.MustVisible() {
			t.Fatalf("not connected: %s", e.MustText())
		}
		list, err := devices.List(ctx, srv.user)
		if err != nil {
			t.Fatal(err)
		}
		if len(list) == 1 {
			mine = list[0]
		}
		return len(list) == 1
	})
	if mine.Kind != application.DeviceExtension || mine.Name == "" {
		t.Errorf("connected as %+v", mine)
	}
	helper.MustClose()
	page.MustActivate()

	jobs := fixtureJobs(t, srv)
	send := func(t *testing.T, source, file string) uuid.UUID {
		t.Helper()
		if len(jobs) == 0 {
			t.Fatal("no fixture job left")
		}
		job := jobs[0]
		jobs = jobs[1:]
		if err := db.InSystemTx(ctx, srv.pool, func(tx pgx.Tx) error {
			_, err := tx.Exec(ctx, "UPDATE jobs SET source = $2, url = $3, apply_url = $3 WHERE id = $1", job, source, forms.URL+"/"+file+"?job="+uuid.NewString()[:8])
			return err
		}); err != nil {
			t.Fatal(err)
		}
		app, _, err := srv.apps.Choose(ctx, srv.user, job)
		if err != nil {
			t.Fatal(err)
		}
		return app
	}
	wake := func() { // the alarm would come within a minute, with nothing queued within five
		popup.MustEval(`() => chrome.alarms.create('work', { when: Date.now() })`)
	}
	reach := func(t *testing.T, app uuid.UUID, within time.Duration, want ...application.State) application.State {
		t.Helper()
		var last application.State
		soon(t, "the application gets to "+string(want[0]), within, func() bool {
			a, err := srv.apps.Get(ctx, srv.user, app)
			if err != nil {
				t.Fatal(err)
			}
			if a.State != last {
				_, reasons, _ := srv.apps.List(ctx, srv.user)
				t.Logf("%s: %s %s", time.Now().Format("15:04:05"), a.State, reasons[app])
				last = a.State
			}
			if a.State == application.Queued {
				wake()
			}
			for _, w := range want {
				if a.State == w {
					return true
				}
			}
			if a.State == application.Parked || a.State == application.Failed || a.State == application.NeedsInput {
				t.Fatalf("stopped instead of %s", want[0])
			}
			return false
		})
		return last
	}
	front := func() bool { return page.MustEval(`() => document.visibilityState`).Str() == "visible" }

	t.Run("greenhouse", func(t *testing.T) {
		app := send(t, "greenhouse:fixture", "greenhouse_header_submit.html")
		reach(t, app, time.Minute, application.Submitted, application.Confirmed)
		got := forms.got("greenhouse_header_submit")
		var data map[string]string
		if len(got) != 1 || json.Unmarshal([]byte(got[0]), &data) != nil || data["first_name"] != "Max" || !strings.HasSuffix(data["resume"], ".pdf") {
			t.Fatalf("sent %q", got)
		}
		if !front() {
			t.Error("the user's page lost the front")
		}
		soon(t, "the tab is closed", 15*time.Second, func() bool { return tabsOf(t, br, forms.URL) == 0 })
	})
	t.Run("ashby", func(t *testing.T) {
		app := send(t, "ashby:fixture", "ashby_application.html")
		reach(t, app, time.Minute, application.Submitted, application.Confirmed)
		if n := len(forms.got("name")); n != 1 {
			t.Fatalf("sent %d times: %q", n, forms.sent)
		}
	})
	t.Run("lists of the page", func(t *testing.T) {
		app := send(t, "greenhouse:fixture", "greenhouse_select.html")
		reach(t, app, time.Minute, application.NeedsInput)
		qs, err := srv.apps.Questions(ctx, srv.user, app)
		if err != nil {
			t.Fatal(err)
		}
		for _, q := range qs {
			t.Logf("asked: %s %v", q.Label, q.Options)
			if strings.HasPrefix(q.Label, "Land") || strings.HasPrefix(q.Label, "Welche") {
				t.Errorf("a list the profile answers was not filled in: %s", q.Label)
			}
		}
	})
	held := func() string {
		return popup.MustEval(`async () => (await chrome.storage.session.get('hold')).hold || ''`).Str()
	}
	formTab := func() *rod.Page {
		all, _ := proto.TargetGetTargets{}.Call(br)
		for _, x := range all.TargetInfos {
			if strings.HasPrefix(x.URL, forms.URL) {
				p, err := br.PageFromTarget(x.TargetID)
				if err == nil {
					return p
				}
			}
		}
		t.Fatal("no tab with a form")
		return nil
	}
	t.Run("a page wants a person", func(t *testing.T) {
		before := len(forms.got("greenhouse_header_submit"))
		page.MustActivate()
		app := send(t, "greenhouse:fixture", "captcha_gate.html")
		reach(t, app, time.Minute, application.NeedsInput)
		soon(t, "the extension waits", 10*time.Second, func() bool { return held() == "captcha" })
		if !front() {
			t.Error("the user's page lost the front")
		}
		if n := popup.MustEval(`async () => Object.keys(await chrome.notifications.getAll()).length`).Int(); n != 1 {
			t.Errorf("%d notices", n)
		}
		time.Sleep(8 * time.Second)
		if held() != "captcha" || tabsOf(t, br, forms.URL) != 1 {
			t.Fatal("it did not wait for the user")
		}
		popup.MustEval(`() => chrome.runtime.sendMessage({ type: 'SHOW' })`)
		tab := formTab()
		soon(t, "the page comes to the front", 5*time.Second, func() bool { return tab.MustEval(`() => document.visibilityState`).Str() == "visible" })
		tab.MustElement(".cf-turnstile").MustClick()
		reach2 := func() application.State { a, _ := srv.apps.Get(ctx, srv.user, app); return a.State }
		soon(t, "it goes on by itself", 40*time.Second, func() bool { return reach2() == application.Confirmed || reach2() == application.Submitted })
		if n := len(forms.got("greenhouse_header_submit")) - before; n != 1 {
			t.Errorf("sent %d times", n)
		}
		page.MustActivate()
	})
	t.Run("a page that changes its labels", func(t *testing.T) {
		before := len(forms.got("greenhouse_header_submit"))
		app := send(t, "greenhouse:fixture", "swapped_greenhouse_header_submit.html")
		soon(t, "it stops", time.Minute, func() bool {
			a, _ := srv.apps.Get(ctx, srv.user, app)
			if a.State == application.Queued {
				wake()
			}
			return a.State != application.Queued && a.State != application.Running && a.State != application.Submitting
		})
		for _, b := range forms.got("greenhouse_header_submit")[before:] {
			t.Logf("sent: %s", b)
			var data map[string]string
			if json.Unmarshal([]byte(b), &data) == nil && (data["first_name"] != "Max" || !strings.Contains(data["email"], "@")) {
				t.Error("sent with values in the wrong fields")
			}
		}
		a, _ := srv.apps.Get(ctx, srv.user, app)
		t.Logf("ended as %s", a.State)
	})
	t.Run("two browsers", func(t *testing.T) {
		before := len(forms.got("greenhouse_header_submit"))
		br2, id2 := startExtension(t, bin, t.TempDir())
		p2 := br2.MustPage("chrome-extension://" + id2 + "/popup/popup.html")
		code, _, err := devices.Code(ctx, srv.user)
		if err != nil {
			t.Fatal(err)
		}
		if res := p2.MustEval(`(serverUrl, code) => chrome.runtime.sendMessage({ type: 'CONNECT', serverUrl, code }).then((r) => r.error)`, srv.base, code).Str(); res != "" {
			t.Fatalf("second browser: %s", res)
		}
		one, two := send(t, "greenhouse:fixture", "greenhouse_header_submit.html"), send(t, "greenhouse:fixture", "greenhouse_header_submit.html")
		p2.MustEval(`() => chrome.alarms.create('work', { when: Date.now() })`)
		reach(t, one, 2*time.Minute, application.Submitted, application.Confirmed)
		reach(t, two, 2*time.Minute, application.Submitted, application.Confirmed)
		if n := len(forms.got("greenhouse_header_submit")) - before; n != 2 {
			t.Errorf("sent %d times", n)
		}
		list, _ := devices.List(ctx, srv.user)
		if err := devices.Remove(ctx, srv.user, list[len(list)-1].ID); err != nil {
			t.Fatal(err)
		}
	})
	again := func() { // with the t of the whole test, which the browser outlives
		br, id = startExtension(t, bin, home)
		popup = br.MustPage("chrome-extension://" + id + "/popup/popup.html")
	}
	t.Run("closed while it sends", func(t *testing.T) {
		before := len(forms.got("greenhouse_header_submit"))
		forms.mu.Lock()
		forms.slow = 6 * time.Second
		forms.mu.Unlock()
		app := send(t, "greenhouse:fixture", "greenhouse_header_submit.html")
		soon(t, "it is being sent", time.Minute, func() bool {
			if a, _ := srv.apps.Get(ctx, srv.user, app); a.State == application.Queued {
				wake()
			}
			return len(forms.got("greenhouse_header_submit")) > before
		})
		_ = br.Close()
		time.Sleep(2 * time.Second)
		again() // the same profile: still connected
		soon(t, "the outcome is open", 4*time.Minute, func() bool {
			a, _ := srv.apps.Get(ctx, srv.user, app)
			return a.State == application.SubmitUnknown
		})
		popup.MustEval(`() => chrome.alarms.create('work', { when: Date.now() })`)
		time.Sleep(5 * time.Second)
		if n := len(forms.got("greenhouse_header_submit")) - before; n != 1 {
			t.Errorf("sent %d times", n)
		}
		forms.mu.Lock()
		forms.slow = 0
		forms.mu.Unlock()
	})
	t.Run("disconnected while it works", func(t *testing.T) {
		app := send(t, "greenhouse:fixture", "captcha_gate.html")
		reach(t, app, time.Minute, application.NeedsInput)
		soon(t, "the extension waits", 10*time.Second, func() bool { return held() == "captcha" })
		if err := devices.Remove(ctx, srv.user, mine.ID); err != nil {
			t.Fatal(err)
		}
		soon(t, "it forgets the connection and closes the page", time.Minute, func() bool {
			return popup.MustEval(`async () => !(await chrome.storage.local.get('token')).token`).Bool() && tabsOf(t, br, forms.URL) == 0
		})
	})
}

func tabsOf(t *testing.T, br *rod.Browser, site string) (n int) {
	t.Helper()
	all, err := proto.TargetGetTargets{}.Call(br)
	if err != nil {
		t.Fatal(err)
	}
	for _, x := range all.TargetInfos {
		if strings.HasPrefix(x.URL, site) {
			n++
		}
	}
	return n
}

// signedIn opens a page with a session of the demo's Max.
func signedIn(t *testing.T, br *rod.Browser, srv liveServer) *rod.Page {
	t.Helper()
	token, hash := identity.NewToken()
	if err := db.InSystemTx(t.Context(), srv.pool, func(tx pgx.Tx) error {
		_, err := tx.Exec(t.Context(), "INSERT INTO sessions (token_hash, user_id, method, created_at, last_seen_at, expires_at) VALUES ($1, $2, 'passkey', now(), now(), now() + interval '1 day')", hash[:], srv.user)
		return err
	}); err != nil {
		t.Fatal(err)
	}
	if err := br.SetCookies([]*proto.NetworkCookieParam{{Name: "__Host-gaj_session", Value: string(token), URL: strings.Replace(srv.base, "http:", "https:", 1), Path: "/", Secure: true, HTTPOnly: true}}); err != nil {
		t.Fatal(err)
	}
	return br.MustPage(srv.base + "/")
}

// fixtureJobs are the postings of the demo nobody has applied to.
func fixtureJobs(t *testing.T, srv liveServer) (out []int64) {
	t.Helper()
	if err := db.InSystemTx(t.Context(), srv.pool, func(tx pgx.Tx) error {
		rows, err := tx.Query(t.Context(), `SELECT j.id FROM jobs j WHERE j.title LIKE '%Go Developer%' AND j.url LIKE '%.html%' AND j.closed_at IS NULL
			AND NOT EXISTS (SELECT 1 FROM applications a WHERE a.job_id = j.id) ORDER BY j.id DESC LIMIT 12`)
		if err != nil {
			return err
		}
		out, err = pgx.CollectRows(rows, pgx.RowTo[int64])
		return err
	}); err != nil {
		t.Fatal(err)
	}
	return out
}
