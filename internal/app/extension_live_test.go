package app

import (
	"cmp"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/go-rod/rod"
	"github.com/go-rod/rod/lib/launcher"
	"github.com/go-rod/rod/lib/proto"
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

	// A copy that may read every page: a test cannot answer the browser's question for the permission.
	dir := filepath.Join(t.TempDir(), "extension")
	if err := os.CopyFS(dir, os.DirFS("../../extension")); err != nil {
		t.Fatal(err)
	}
	b, err := os.ReadFile(filepath.Join(dir, "manifest.json"))
	if err != nil {
		t.Fatal(err)
	}
	var manifest map[string]any
	if err := json.Unmarshal(b, &manifest); err != nil {
		t.Fatal(err)
	}
	manifest["host_permissions"] = []string{"http://*/*"}
	if b, err = json.Marshal(manifest); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "manifest.json"), b, 0o600); err != nil {
		t.Fatal(err)
	}
	// The menu of a page cannot be opened from here: a port does what a click in it does.
	worker, err := os.OpenFile(filepath.Join(dir, "background.js"), os.O_APPEND|os.O_WRONLY, 0o600)
	if err != nil {
		t.Fatal(err)
	}
	_, err = worker.WriteString(`
chrome.runtime.onConnect.addListener((p) => p.onMessage.addListener(async (id) => p.postMessage(await saveFromPage(await chrome.tabs.get(id)))));`)
	if err = errors.Join(err, worker.Close()); err != nil {
		t.Fatal(err)
	}
	profile, err := os.MkdirTemp("", "extension-live-*")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = os.RemoveAll(profile) }()
	l := launcher.New().Bin(bin).Leakless(false).UserDataDir(profile).Headless(false).Set("headless", "new").Delete("disable-extensions").
		Set("load-extension", dir).Set("disable-extensions-except", dir).Set("host-resolver-rules", "MAP jobs.example.org "+strings.TrimPrefix(site.URL, "http://")).Set("lang", cmp.Or(os.Getenv("GETAFJOB_PREVIEW_LANG"), "en")).Set("disable-features", "HttpsUpgrades,HttpsFirstBalancedModeAutoEnable,msAutomaticHttps")
	defer l.Kill()
	u, err := l.Launch()
	if err != nil {
		t.Fatal(err)
	}
	br := rod.New().ControlURL(u)
	if err := br.Connect(); err != nil {
		t.Fatal(err)
	}
	defer func() { _ = br.Close() }()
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
	code, err := newAssistService(srv.pool, nil, nil, nil, srv.apps, nil).GeneratePairingCode(ctx, srv.user)
	if err != nil {
		t.Fatal(err)
	}
	popup.MustElement("#server-url").MustInput(srv.base)
	popup.MustElement("#pair-code").MustInput(code)
	popup.MustElement("#pair-btn").MustClick()
	soon(t, "connected: "+srv.base, 10*time.Second, func() bool {
		if e := popup.MustElement("#pair-error"); e.MustVisible() {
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
			document.getElementById('add-job-result').textContent = t(key);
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
}
