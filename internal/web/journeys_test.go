package web

import (
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/go-rod/rod"
	"github.com/go-rod/rod/lib/input"
	"github.com/go-rod/rod/lib/launcher"
	"github.com/go-rod/rod/lib/proto"

	"github.com/1xxn/getafjob/internal/platform/httpx"
)

// TestJourneys clicks through the pages in a real browser with invented data and no database. It needs a browser:
//
//	GETAFJOB_BROWSER_BIN=chrome go test ./internal/web -run TestJourneys
func TestJourneys(t *testing.T) {
	bin := os.Getenv("GETAFJOB_BROWSER_BIN")
	if bin == "" {
		t.Skip("set GETAFJOB_BROWSER_BIN")
	}
	ln, err := net.Listen("tcp", "localhost:0")
	if err != nil {
		t.Fatal(err)
	}
	srv := &http.Server{Handler: httpx.SecurityHeaders(sceneServer(), false), ReadHeaderTimeout: 5 * time.Second}
	go func() { _ = srv.Serve(ln) }()
	defer func() { _ = srv.Close() }()
	u, err := launcher.New().Bin(bin).Headless(true).Launch()
	if err != nil {
		t.Fatal(err)
	}
	b := rod.New().ControlURL(u)
	if err := b.Connect(); err != nil {
		t.Fatal(err)
	}
	defer func() { _ = b.Close() }()
	base := "http://localhost:" + strconv.Itoa(ln.Addr().(*net.TCPAddr).Port)

	open := func(t *testing.T, path, scene string) *visitor {
		p, err := b.Page(proto.TargetCreateTarget{})
		if err != nil {
			t.Fatal(err)
		}
		v := &visitor{t: t, p: p.Timeout(20 * time.Second), problems: watch(p)}
		t.Cleanup(func() {
			for _, x := range v.problems() {
				t.Error(x)
			}
			_ = p.Close()
		})
		sep := "?"
		if strings.Contains(path, "?") {
			sep = "&"
		}
		wait := v.p.WaitNavigation(proto.PageLifecycleEventNameNetworkAlmostIdle)
		if err := v.p.Navigate(base + path + sep + "scene=" + scene + "&lang=en"); err != nil {
			t.Fatal(err)
		}
		wait()
		return v
	}

	t.Run("a statement opens, saves and closes with the keyboard", func(t *testing.T) {
		v := open(t, "/me", "week")
		v.eval(`document.querySelector('#fact-pay .value').focus()`)
		v.press(input.Enter)
		v.until(`document.activeElement?.id === 'f-min_salary'`)
		v.eval(`document.activeElement.value = '80,000'`)
		v.press(input.Enter)
		v.until(`document.querySelector('#fact-pay .fact-saved') && document.querySelector('#fact-pay').innerText.includes('80,000 €')`)
		v.until(`document.activeElement?.closest('#fact-pay')`)
		v.click(`#fact-look .value`)
		v.until(`document.activeElement?.dataset.tagsInput === 'titles'`)
		v.click(`#fact-look a.ui-btn-link`)
		v.until(`!document.querySelector('#fact-look form')`)
	})
	t.Run("a wrong value is named at its field", func(t *testing.T) {
		v := open(t, "/me", "week")
		v.click(`#fact-contact .value`)
		v.until(`document.querySelector('#f-email')`)
		v.eval(`document.querySelector('#f-email').value = 'max'; document.querySelector('#fact-contact form').noValidate = true`)
		v.click(`#fact-contact button[type="submit"]`)
		v.until(`document.querySelector('#f-email-error')`)
	})
	t.Run("a sentence changes the search and can be taken back", func(t *testing.T) {
		v := open(t, "/", "week")
		v.click(`#tell-text`)
		v.type_(`no consultancies`)
		v.press(input.Enter)
		v.until(`document.querySelector('.tell-out')?.innerText.includes('consultancies')`)
		v.click(`.tell-out button`)
		v.until(`document.querySelector('.tell-out')?.innerText.includes('Taken back')`)
		v.click(`#tell-text`)
		v.type_(`bananas`)
		v.press(input.Enter)
		v.until(`document.querySelectorAll('.tell-out li').length === 3 && document.querySelector('#tell-text').value === 'bananas'`)
	})
	t.Run("a planned job is left out and taken back in place", func(t *testing.T) {
		v := open(t, "/", "week")
		v.click(`.plan li:nth-child(2) button`)
		v.until(`document.querySelector('.plan li:nth-child(2)').classList.contains('plan-left')`)
		v.click(`.plan li:nth-child(2) button`)
		v.until(`!document.querySelector('.plan li:nth-child(2)').classList.contains('plan-left')`)
	})
	t.Run("the agent pauses and goes on with one tap", func(t *testing.T) {
		v := open(t, "/applications", "week")
		v.click(`.run-pill`)
		v.until(`document.querySelector('.run-pill')?.dataset.mode === 'paused' && location.pathname === '/applications'`)
		v.click(`.run-pill`)
		v.until(`document.querySelector('.run-pill')?.dataset.mode === 'on'`)
	})
	t.Run("a request without a connection says so, and the page for it is kept", func(t *testing.T) {
		v := open(t, "/", "week")
		v.eval(`(window.fetch = () => Promise.reject(new TypeError('Failed to fetch')))`)
		v.click(`#tell-text`)
		v.type_(`no consultancies`)
		v.press(input.Enter)
		v.until(`document.querySelector('#toasts')?.innerText.includes('No connection')`)
		v.until(`document.querySelector('#tell-text').value === 'no consultancies'`)
		v = open(t, "/me", "week")
		v.until(`navigator.serviceWorker.controller !== null`)
		v.eval(`caches.match('/offline').then(r => r.text()).then(t => { window.kept = t })`)
		v.until(`window.kept?.includes('No connection')`)
	})
	t.Run("the menu opens and leads to the settings", func(t *testing.T) {
		v := open(t, "/", "week")
		v.click(`[popovertarget="user-menu"]`)
		v.until(`document.querySelector('#user-menu').matches(':popover-open')`)
		v.click(`#user-menu a[href="/settings"]`)
		v.until(`location.pathname === '/settings' && document.querySelector('h1').innerText === 'Settings'`)
	})
	t.Run("the search of applications follows the typing", func(t *testing.T) {
		v := open(t, "/applications", "week")
		v.click(`#apps-q`)
		v.type_(`tannen`)
		v.until(`document.querySelectorAll('.app-row').length === 1 && location.search.includes('q=tannen')`)
	})
	t.Run("several jobs of the list are left out and taken back, one is started", func(t *testing.T) {
		v := open(t, "/jobs", "off")
		v.click(`.job-list li:nth-child(1) input`)
		v.click(`.job-list li:nth-child(2) input`)
		v.click(`.job-bar [value="leave"]`)
		v.until(`document.querySelector('#jobs .ui-alert')?.innerText.includes('I leave out 2 jobs.')`)
		v.click(`#jobs .ui-alert button`)
		v.until(`document.querySelector('#jobs .ui-alert')?.innerText.includes('2 jobs are back')`)
		v.click(`.job-list li:nth-child(3) input`)
		v.click(`.job-bar [value="apply"]`)
		v.until(`document.querySelector('.job-list li:nth-child(3) .job-status')?.innerText === 'Planned'`)
	})
	t.Run("the setup reads a CV and says when it cannot", func(t *testing.T) {
		v := open(t, "/setup/cv", "new")
		file := filepath.Join(t.TempDir(), "cv.txt")
		if err := os.WriteFile(file, []byte("Max Mustermann"), 0o600); err != nil {
			t.Fatal(err)
		}
		el, err := v.p.Element("#f-file")
		if err != nil {
			t.Fatal(err)
		}
		if err := el.SetFiles([]string{file}); err != nil {
			t.Fatal(err)
		}
		v.until(`!document.querySelector('[data-read-error]').hidden && document.querySelector('[data-read-error]').innerText.length > 10 && !document.querySelector('[data-cv-form]').hidden`)
	})
	t.Run("the sentence of the setup is understood while it is written", func(t *testing.T) {
		v := open(t, "/setup/look", "week")
		v.eval(`document.querySelector('#f-text').value = ''`)
		v.click(`#f-text`)
		v.type_(`Frontend developer, Hamburg or remote, at most one day in the office`)
		v.until(`[...document.querySelectorAll('#understood li')].map(x => x.innerText).join().includes('Hamburg')`)
		v.click(`[data-setup-next]`)
		v.until(`document.querySelector('.setup').dataset.setupStep === 'pay'`)
	})
	t.Run("answers are copied for a form by hand", func(t *testing.T) {
		v := open(t, "/applications/"+newScenery("week", "en").apps.byKey("hand").String(), "week")
		_ = proto.BrowserGrantPermissions{Permissions: []proto.BrowserPermissionType{proto.BrowserPermissionTypeClipboardReadWrite, proto.BrowserPermissionTypeClipboardSanitizedWrite}}.Call(b)
		v.click(`[data-copy="copy-email"]`)
		v.until(`document.querySelector('[data-copy="copy-email"] span').innerText === 'Copied' || document.activeElement?.id === 'copy-email'`)
	})
}

// visitor is a tab of a journey.
type visitor struct {
	t        *testing.T
	p        *rod.Page
	problems func() []string
}

func (v *visitor) eval(js string) {
	v.t.Helper()
	if _, err := v.p.Eval(`() => { ` + js + ` }`); err != nil {
		v.t.Fatalf("%s: %v", js, err)
	}
}

func (v *visitor) press(k input.Key) {
	v.t.Helper()
	if err := v.p.Keyboard.Type(k); err != nil {
		v.t.Fatal(err)
	}
}

func (v *visitor) type_(text string) {
	v.t.Helper()
	if err := v.p.InsertText(text); err != nil {
		v.t.Fatal(err)
	}
}

func (v *visitor) click(sel string) {
	v.t.Helper()
	el, err := v.p.Element(sel)
	if err == nil {
		err = el.Click(proto.InputMouseButtonLeft, 1)
	}
	if err != nil {
		v.t.Fatalf("%s: %v", sel, err)
	}
}

func (v *visitor) until(cond string) {
	v.t.Helper()
	for end := time.Now().Add(6 * time.Second); time.Now().Before(end); time.Sleep(60 * time.Millisecond) {
		if res, err := v.p.Eval(`() => Boolean(` + cond + `)`); err == nil && res.Value.Bool() {
			return
		}
	}
	res, _ := v.p.Eval(`() => location.href + ' | focus: ' + (document.activeElement?.outerHTML ?? '').slice(0, 160)`)
	v.t.Fatalf("never true: %s (%s)", cond, res.Value.Str())
}
