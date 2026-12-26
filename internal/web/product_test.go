package web

import (
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"testing"
	"time"

	"github.com/go-rod/rod"
	"github.com/go-rod/rod/lib/launcher"
	"github.com/go-rod/rod/lib/proto"

	"github.com/1xxn/getafjob/internal/platform/httpx"
)

// TestProductPictures takes the pictures of the start page and the one for shared links from the pages themselves, with
// invented data. Run it when these pages change:
//
//	GETAFJOB_PICTURES=1 go test ./internal/web -run TestProductPictures
func TestProductPictures(t *testing.T) {
	if os.Getenv("GETAFJOB_PICTURES") == "" {
		t.Skip("set GETAFJOB_PICTURES")
	}
	ln, err := net.Listen("tcp", "localhost:0")
	if err != nil {
		t.Fatal(err)
	}
	srv := &http.Server{Handler: httpx.SecurityHeaders(sceneServer(), false), ReadHeaderTimeout: 5 * time.Second}
	go func() { _ = srv.Serve(ln) }()
	defer func() { _ = srv.Close() }()
	base := "http://localhost:" + strconv.Itoa(ln.Addr().(*net.TCPAddr).Port)
	u, err := launcher.New().Bin(os.Getenv("GETAFJOB_BROWSER_BIN")).Headless(true).Launch()
	if err != nil {
		t.Fatal(err)
	}
	b := rod.New().ControlURL(u)
	if err := b.Connect(); err != nil {
		t.Fatal(err)
	}
	defer func() { _ = b.Close() }()

	shot := func(file, path, scene, lang, scheme string, width, height int, scale float64, prepare string, format proto.PageCaptureScreenshotFormat) {
		t.Helper()
		p, err := b.Page(proto.TargetCreateTarget{})
		if err != nil {
			t.Fatal(err)
		}
		defer func() { _ = p.Close() }()
		_ = p.SetViewport(&proto.EmulationSetDeviceMetricsOverride{Width: width, Height: height, DeviceScaleFactor: scale, Mobile: width < 768})
		_ = proto.EmulationSetEmulatedMedia{Features: []*proto.EmulationMediaFeature{{Name: "prefers-color-scheme", Value: scheme}, {Name: "prefers-reduced-motion", Value: "reduce"}}}.Call(p)
		wait := p.WaitNavigation(proto.PageLifecycleEventNameNetworkAlmostIdle)
		if err := p.Navigate(base + path + "?scene=" + scene + "&lang=" + lang); err != nil {
			t.Fatal(err)
		}
		wait()
		if _, err := p.Eval("async () => {" + prepare + "; await new Promise(r => setTimeout(r, 500)) }"); err != nil {
			t.Fatal(err)
		}
		quality := 84
		img, err := p.Screenshot(false, &proto.PageCaptureScreenshot{Format: format, Quality: &quality})
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join("static", file), img, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	const bare = `for (const el of document.querySelectorAll('.nav, .tell')) el.style.display = 'none'`
	for _, l := range []string{"en", "de"} {
		for _, scheme := range []string{"light", "dark"} {
			for name, x := range map[string]struct{ path, scene, prepare string }{
				"jobs":     {"/jobs", "week", bare},
				"question": {"/", "ask", bare + `; document.querySelector('.say').style.display = 'none'`},
				"work":     {"/", "week", bare + `; for (const el of document.querySelectorAll('.say, [data-card]')) el.style.display = 'none'`},
			} {
				shot("product/"+name+"-"+l+"-"+scheme+".webp", x.path, x.scene, l, scheme, 390, 560, 2, x.prepare, proto.PageCaptureScreenshotFormatWebp)
			}
			shot("product/agent-"+l+"-"+scheme+".webp", "/", "week", l, scheme, 1180, 740, 1.5, `document.querySelector('.tell').style.display = 'none'; document.documentElement.style.overflow = 'hidden'`, proto.PageCaptureScreenshotFormatWebp)
		}
		// The picture for shared links: what the start page says and a picture of the app, 1200 x 630.
		shot("social-"+l+".png", "/", "none", l, "light", 1200, 630, 1, socialPicture, proto.PageCaptureScreenshotFormatPng)
	}
}

const socialPicture = `
	const style = (el, s) => { Object.assign(el.style, s); return el; };
	const h1 = document.querySelector('.hero h1'), text = document.querySelector('.hero .soft'), shot = document.querySelector('.steps li:nth-child(3) img'), brand = document.querySelector('.brand'), note = document.querySelector('.product + .small');
	const left = style(document.createElement('div'), {position: 'absolute', left: '64px', top: '56px', width: '600px'});
	style(brand, {display: 'flex', alignItems: 'center', gap: '14px', color: 'var(--text)', fontSize: '32px', fontWeight: '700', letterSpacing: '-0.02em', textDecoration: 'none'});
	style(brand.querySelector('img'), {width: '44px', height: '44px'});
	style(h1, {fontSize: '52px', lineHeight: '1.1', marginTop: '56px', letterSpacing: '-0.03em'});
	style(text, {fontSize: '23px', lineHeight: '1.45', marginTop: '24px'});
	style(note, {fontSize: '17px', marginTop: '28px'});
	left.append(brand, h1, text, note);
	shot.loading = 'eager';
	style(shot, {position: 'absolute', left: '744px', top: '64px', width: '392px', height: 'auto', borderRadius: '20px'});
	document.body.replaceChildren(left, shot);
	style(document.body, {width: '1200px', height: '630px', overflow: 'hidden', position: 'relative'});
	document.documentElement.style.overflow = 'hidden';
	scrollTo(0, 0);
	await shot.decode()`
