package device

import (
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/go-rod/rod"
	"github.com/go-rod/rod/lib/launcher"
	"github.com/go-rod/rod/lib/proto"
	"google.golang.org/protobuf/types/known/timestamppb"

	runnerv1 "github.com/1xxn/getafjob/internal/gen/proto/runner/v1"
)

// TestPagePictures takes pictures of the page of the program and checks them with axe and for overflow:
//
//	GETAFJOB_PREVIEW=C:/out GETAFJOB_BROWSER_BIN=... go test ./internal/device -run TestPagePictures
func TestPagePictures(t *testing.T) {
	out, bin := os.Getenv("GETAFJOB_PREVIEW"), os.Getenv("GETAFJOB_BROWSER_BIN")
	if out == "" || bin == "" {
		t.Skip("set GETAFJOB_PREVIEW and GETAFJOB_BROWSER_BIN")
	}
	axe, err := os.ReadFile("../e2e/testdata/axe/axe.min.js")
	if err != nil {
		t.Fatal(err)
	}
	work := &runnerv1.DeviceWork{Title: "Senior Backend Engineer, Datenplattform", Company: "Fichtenhain Services GmbH", State: "submitted", At: timestamppb.New(time.Now().Add(-time.Hour))}
	scenes := map[string]struct {
		p *Program
		f form
	}{
		"connect": {&Program{}, form{}},
		"wrong":   {&Program{}, form{Address: "jobs.example.org", Code: "ABCD-EFGH", Error: "device.error.code"}},
		"ready":   {&Program{token: "x", online: true, last: work}, form{}},
		"paused":  {&Program{token: "x", online: true, last: work, saved: saved{Paused: true}}, form{}},
		"offline": {&Program{token: "x"}, form{}},
		"removed": {&Program{note: "device.note.removed"}, form{}},
		"gone":    {&Program{}, form{Gone: true}},
		"locked":  {&Program{}, form{Locked: true}},
	}
	mux := http.NewServeMux()
	mux.HandleFunc("GET /page.css", file("text/css", pageStyle))
	mux.HandleFunc("GET /page.js", file("text/javascript", pageScript))
	for name, s := range scenes {
		s.p.o = Options{Auto: &fakeAuto{on: name == "ready"}, Browser: "browser"}
		if s.p.saved.Address == "" {
			s.p.saved.Address = "https://jobs.example.org"
		}
		g := &Page{p: s.p}
		mux.HandleFunc("GET /"+name, func(w http.ResponseWriter, r *http.Request) {
			r.Header.Set("Accept-Language", r.URL.Query().Get("lang"))
			g.render(w, r, http.StatusOK, s.f)
		})
	}
	hs := httptest.NewServer(mux)
	defer hs.Close()
	profile, err := os.MkdirTemp("", "device-pictures-*") // Chrome holds it a moment longer than the test
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = os.RemoveAll(profile) }()
	l := launcher.New().Bin(bin).Leakless(false).UserDataDir(profile)
	defer l.Kill()
	b := rod.New().ControlURL(l.MustLaunch()).MustConnect()
	defer b.MustClose()
	for _, v := range []struct {
		name, scheme, lang string
		width              int
	}{{"phone-light-de", "light", "de", 375}, {"desktop-dark-en", "dark", "en", 1000}} {
		for name := range scenes {
			p := b.MustPage()
			_ = p.SetViewport(&proto.EmulationSetDeviceMetricsOverride{Width: v.width, Height: 760, DeviceScaleFactor: 1})
			_ = proto.EmulationSetEmulatedMedia{Features: []*proto.EmulationMediaFeature{{Name: "prefers-color-scheme", Value: v.scheme}}}.Call(p)
			p.MustNavigate(hs.URL + "/" + name + "?lang=" + v.lang).MustWaitLoad()
			if p.MustEval("() => document.documentElement.scrollWidth > innerWidth").Bool() {
				t.Errorf("%s/%s is wider than the screen", v.name, name)
			}
			p.MustEvaluate(rod.Eval("() => {" + string(axe) + "}"))
			if found := p.MustEval(`async () => (await axe.run()).violations.map(v => v.id + ': ' + v.nodes.map(n => n.target).join(' ')).join('\n')`).Str(); found != "" {
				t.Errorf("%s/%s: %s", v.name, name, found)
			}
			dir := filepath.Join(out, "program-"+v.name)
			if err := os.MkdirAll(dir, 0o750); err != nil {
				t.Fatal(err)
			}
			p.MustScreenshotFullPage(filepath.Join(dir, name+".png"))
			p.MustClose()
		}
	}
}
