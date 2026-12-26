package app

import (
	"cmp"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/go-rod/rod"
	"github.com/go-rod/rod/lib/launcher"
	"github.com/go-rod/rod/lib/launcher/flags"
	"github.com/go-rod/rod/lib/proto"

	"github.com/1xxn/getafjob/internal/application"
	applicationstore "github.com/1xxn/getafjob/internal/application/adapters/pgstore"
)

const jobPage = `<!doctype html><html lang="en"><head><title>Senior Go Developer at Birkenweg Labs</title>
<style>body{font:17px/1.6 system-ui;max-width:44rem;margin:4rem auto;padding:0 2rem;color:#223}h1{line-height:1.2}b{background:#247;color:#fff;padding:.6rem 1.2rem;border-radius:6px}</style>
<script type="application/ld+json">{"@context":"https://schema.org","@type":"JobPosting","title":"Senior Go Developer","datePosted":"2026-12-20",
"hiringOrganization":{"@type":"Organization","name":"Birkenweg Labs"},"jobLocation":{"@type":"Place","address":{"@type":"PostalAddress","addressLocality":"Berlin","addressCountry":"DE"}},
"description":"You build services in Go and PostgreSQL for a platform with forty services, on Kubernetes, in a team of six. We work in Berlin or remote in Germany."}</script></head>
<body><p>Birkenweg Labs · Berlin</p><h1>Senior Go Developer</h1><p>You build services in Go and PostgreSQL for a platform with forty services, on Kubernetes, in a team of six.
We work in Berlin or remote in Germany.</p><h2>What you bring</h2><ul><li>Several years of Go</li><li>PostgreSQL, also when it is slow</li><li>An eye for what users need</li></ul><p><b>Apply</b></p></body></html>`

// The extension in a browser against a server with a database: it is connected with a code and saves the job of an open
// page. Chrome itself no longer loads unpacked extensions from the command line, Chromium and Edge do.
//
//	GETAFJOB_CHROMIUM_BIN=... [GETAFJOB_PREVIEW=C:/out GETAFJOB_PREVIEW_LANG=de] go test ./internal/app -run TestExtensionLive -v
func TestExtensionLive(t *testing.T) {
	bin := os.Getenv("GETAFJOB_CHROMIUM_BIN")
	if bin == "" {
		t.Skip("set GETAFJOB_CHROMIUM_BIN")
	}
	ctx := t.Context()
	site := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		_, _ = w.Write([]byte(jobPage))
	}))
	defer site.Close()
	srv := startLive(t, site.URL, 1)

	br, id := startExtension(t, bin, t.TempDir(), "--host-resolver-rules=MAP jobs.example.org "+strings.TrimPrefix(site.URL, "http://"))
	out := os.Getenv("GETAFJOB_PREVIEW")
	shot := func(p *rod.Page, name string, w, h int) {
		if out == "" {
			return
		}
		p.MustActivate() // a page in the background may never be painted
		p = p.Timeout(20 * time.Second)
		p.MustSetViewport(w, h, 2, false)
		_ = proto.EmulationSetEmulatedMedia{Features: []*proto.EmulationMediaFeature{{Name: "prefers-color-scheme", Value: "light"}}}.Call(p)
		p.MustScreenshot(filepath.Join(out, name+".png"))
	}
	popup := br.MustPage("chrome-extension://" + id + "/popup/popup.html")
	popup.MustElement("#unpaired-view").MustWaitVisible()
	shot(popup, "extension-connect", 320, 400)
	devices := application.NewDevices(srv.apps, applicationstore.New(srv.pool))
	code, _, err := devices.Code(ctx, srv.user)
	if err != nil {
		t.Fatal(err)
	}
	popup.MustElement("#with-code summary").MustClick()
	popup.MustElement("#server-url").MustInput(srv.base)
	popup.MustElement("#pair-code").MustInput(code)
	popup.MustElement("#pair-btn").MustClick()
	soon(t, "connected: "+srv.base, 10*time.Second, func() bool {
		if e := popup.MustElement("#connect-error"); e.MustVisible() {
			t.Fatalf("not connected: %s", e.MustText())
		}
		return popup.MustElement("#paired-view").MustVisible()
	})

	job := br.MustPage("http://jobs.example.org/senior-go-developer").MustWaitLoad()
	shot(job, "extension-page", 1280, 800)
	job.MustActivate()
	save := func() string {
		t.Helper()
		return popup.MustEval(`async () => {
			const [tab] = await chrome.tabs.query({ url: 'http://jobs.example.org/*' });
			const key = await new Promise((done) => { const p = chrome.runtime.connect(); p.onMessage.addListener(done); p.postMessage(tab.id); });
			document.getElementById('add-job-result').textContent = chrome.i18n.getMessage(key);
			document.getElementById('add-job-result').hidden = false;
			return key;
		}`).Str()
	}
	if res := save(); res != "jobNew" {
		t.Fatalf("saved: %s", res)
	}
	popup.MustEval(`(host) => { const e = document.getElementById('connected-as'); e.textContent = e.textContent.replace(host, 'jobs.example.org'); }`, strings.TrimPrefix(srv.base, "http://"))
	shot(popup, "extension-saved", 320, 330)
	var n int
	if err := srv.pool.QueryRow(ctx, "SELECT count(*) FROM jobs WHERE company = 'Birkenweg Labs' AND title = 'Senior Go Developer'").Scan(&n); err != nil || n != 1 {
		t.Fatalf("jobs: %d, %v", n, err)
	}
	if res := save(); res != "jobKnown" && res != "jobHidden" {
		t.Errorf("saved again: %s", res)
	}
	popup.MustElement("#unpair-btn").MustEval("() => this.click()")
	popup.Timeout(10 * time.Second).MustElement("#unpaired-view:not([hidden])")
	if list, err := devices.List(ctx, srv.user); err != nil || len(list) != 0 {
		t.Errorf("disconnected, still there: %v, %v", list, err)
	}
}

// startExtension starts a browser with the extension from the repository in a profile below dir, which a second start finds
// again. The copy may read every site: a test cannot answer the browser's question for the permission.
func startExtension(t *testing.T, bin, dir string, flagList ...string) (*rod.Browser, string) {
	t.Helper()
	ext, profile := filepath.Join(dir, "extension"), filepath.Join(dir, "profile")
	if _, err := os.Stat(ext); err != nil {
		if err := os.CopyFS(ext, os.DirFS("../../extension")); err != nil {
			t.Fatal(err)
		}
		change := func(name string, do func(string) string) {
			b, err := os.ReadFile(filepath.Join(ext, name))
			if err == nil {
				err = os.WriteFile(filepath.Join(ext, name), []byte(do(string(b))), 0o600)
			}
			if err != nil {
				t.Fatal(err)
			}
		}
		change("manifest.json", func(s string) string {
			return strings.Replace(s, `"permissions"`, `"host_permissions": ["http://*/*", "https://*/*"], "permissions"`, 1)
		})
		change("sites.js", func(s string) string {
			return strings.Replace(s, "export const FORMS = [", "export const FORMS = ['http://127.0.0.1/*', ", 1)
		})
		// The menu of a page cannot be opened from here: a port does what a click in it does.
		change("background.js", func(s string) string {
			s = strings.Replace(s, "if (sender.tab) { // the popup only", "if (false) { // the popup only", 1) // here it is a tab
			return s + `
chrome.runtime.onConnect.addListener((p) => p.onMessage.addListener(async (id) => p.postMessage(await saveFromPage(await chrome.tabs.get(id)))));`
		})
	}
	l := launcher.New().Bin(bin).Leakless(false).UserDataDir(profile).Headless(false).Set("headless", "new").Delete("disable-extensions").
		Set("load-extension", ext).Set("disable-extensions-except", ext).Set("lang", cmp.Or(os.Getenv("GETAFJOB_PREVIEW_LANG"), "en")).
		Set("disable-features", "HttpsUpgrades,HttpsFirstBalancedModeAutoEnable,msAutomaticHttps,DisableLoadExtensionCommandLineSwitch")
	for _, f := range flagList {
		k, v, _ := strings.Cut(strings.TrimPrefix(f, "--"), "=")
		l = l.Set(flags.Flag(k), v)
	}
	u, err := l.Launch()
	if err != nil {
		t.Fatal(err)
	}
	br := rod.New().ControlURL(u)
	if err := br.Connect(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = br.Close(); l.Kill(); time.Sleep(500 * time.Millisecond) }) // the profile is removed after it
	var id string
	soon(t, "the extension starts", 20*time.Second, func() bool {
		all, err := proto.TargetGetTargets{}.Call(br)
		if err != nil {
			t.Fatal(err)
		}
		for _, x := range all.TargetInfos {
			if rest, ok := strings.CutPrefix(x.URL, "chrome-extension://"); ok && strings.HasSuffix(rest, "/background.js") {
				id, _, _ = strings.Cut(rest, "/")
			}
		}
		return id != ""
	})
	return br, id
}
