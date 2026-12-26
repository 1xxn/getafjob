package web

import (
	"net"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/go-rod/rod"
	"github.com/go-rod/rod/lib/launcher"
	"github.com/go-rod/rod/lib/proto"

	"github.com/1xxn/getafjob/internal/platform/httpx"
	"github.com/1xxn/getafjob/internal/platform/i18n"
	"github.com/1xxn/getafjob/internal/web/views"
)

// TestPreview shows the pages with invented data, without a database:
//
//	GETAFJOB_PREVIEW=serve go test ./internal/web -run TestPreview -timeout 0   (http://localhost:8099/?scene=week&lang=de)
//	GETAFJOB_PREVIEW=C:/out go test ./internal/web -run TestPreview -timeout 0  (pictures of every page)
//
// GETAFJOB_PREVIEW_ONLY limits the pictures to names that match it, GETAFJOB_BROWSER_BIN names the browser.
func TestPreview(t *testing.T) {
	out := os.Getenv("GETAFJOB_PREVIEW")
	if out == "" {
		t.Skip("set GETAFJOB_PREVIEW")
	}
	addr := "localhost:0"
	if out == "serve" {
		addr = "localhost:8099"
	}
	ln, err := net.Listen("tcp", addr)
	if err != nil {
		t.Fatal(err)
	}
	srv := &http.Server{Handler: httpx.SecurityHeaders(sceneServer(), false), ReadHeaderTimeout: 5 * time.Second}
	if out == "serve" {
		t.Log("http://" + addr)
		_ = srv.Serve(ln)
		return
	}
	go func() { _ = srv.Serve(ln) }()
	defer func() { _ = srv.Close() }()
	pictures(t, "http://localhost:"+strconv.Itoa(ln.Addr().(*net.TCPAddr).Port), out)
}

// sceneServer serves the scene named by ?scene= and ?lang=, and remembers both.
func sceneServer() http.Handler {
	type key struct {
		scene string
		l     i18n.Locale
	}
	served := map[key]http.Handler{}
	tokens := map[key]string{}
	for _, l := range i18n.Locales {
		for _, name := range scenes {
			s := newScenery(name, l)
			served[key{name, l}], tokens[key{name, l}] = s.handler(), s.token
		}
	}
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		k := key{"week", i18n.EN}
		if c, err := r.Cookie("scene"); err == nil {
			name, l, _ := strings.Cut(c.Value, ".")
			k = key{name, i18n.Locale(l)}
		}
		if v := r.URL.Query().Get("scene"); v != "" {
			k = key{v, i18n.Parse(r.URL.Query().Get("lang"))}
			http.SetCookie(w, &http.Cookie{Name: "scene", Value: k.scene + "." + string(k.l), Path: "/"})
		}
		h := served[k]
		if h == nil {
			http.NotFound(w, r)
			return
		}
		if k.scene != "none" { // the pages for visitors
			r.AddCookie(&http.Cookie{Name: SessionCookie, Value: tokens[k]})
		}
		r.Header.Set("Accept-Language", string(k.l))
		if k.scene == "ask" { // the reader of the CV was not sure of these
			r.AddCookie(&http.Cookie{Name: unsureCookie, Value: "phone|years_total|experience.1"})
		}
		h.ServeHTTP(w, r)
	})
}

// picture is a page of a scene; act is JavaScript that does something there first.
type picture struct{ name, scene, path, act string }

// said types a sentence into the wish field and sends it.
func said(en, de string) string {
	return `document.querySelector('#tell-text').value = document.documentElement.lang === 'de' ? '` + de + `' : '` + en + `'; document.querySelector('.tell-form').requestSubmit()`
}

func album() []picture {
	s := newScenery("many", i18n.EN)
	app := func(k string) string { return "/applications/" + s.apps.byKey(k).String() }
	w := newScenery("week", i18n.EN)
	week := func(k string) string { return "/applications/" + w.apps.byKey(k).String() }
	planned := "/applications/" + w.apps.queue[1].ID.String()
	silent := newScenery("silent", i18n.EN)
	out := []picture{{"setup-skills-all", "ask", "/setup/skills", ""}, {"agent-account", "account", "/", ""}, {"application-account", "account", "/applications/" + newScenery("account", i18n.EN).apps.byKey("account").String(), ""}, {"agent-mail", "mails", "/", ""}, {"applications-mails", "mails", "/applications", ""}, {"agent-silent", "silent", "/", ""},
		{"application-silent", "silent", "/applications/" + silent.apps.byKey("sent").String(), ""}, {"application-declined", "week", week("no"), ""}, {"setup-apply-new", "new", "/setup/apply", ""}, {"application-planned", "week", planned, ""}, {"agent", "week", "/", ""}, {"agent-first", "first", "/", ""}, {"agent-nothing", "nothing", "/", ""}, {"agent-paused", "paused", "/", ""}, {"agent-limit", "limit", "/", ""}, {"agent-used", "used", "/", ""},
		{"agent-waits", "waits", "/", ""}, {"agent-off", "off", "/", ""}, {"agent-new", "new", "/", ""}, {"agent-bare", "bare", "/", ""}, {"applications", "week", "/applications", ""}, {"applications-many", "many", "/applications", ""},
		{"applications-none", "first", "/applications", ""}, {"application-invite", "week", week("invite"), ""}, {"application-talk", "week", week("talk"), ""}, {"application-sent", "week", week("sent"), ""},
		{"application-running", "week", week("run"), ""}, {"application-answers", "week", week("answers"), ""}, {"application-hand", "week", week("hand"), ""}, {"application-review", "many", app("review"), ""},
		{"application-check", "many", app("captcha"), ""}, {"round", "waits", "/round", ""}, {"round-over", "week", "/round", ""}, {"me", "week", "/me", ""}, {"me-edit", "week", "/me?edit=place", ""}, {"me-skills", "week", "/me?edit=skills", ""},
		{"me-search", "week", "/me?q=visa", ""}, {"me-new", "new", "/me", ""}, {"jobs", "week", "/jobs", ""}, {"jobs-none", "nothing", "/jobs", ""}, {"jobs-found", "week", "/jobs?q=go&sort=newest", ""}, {"jobs-many", "week", "/jobs?show=maybe&workplace=remote&workplace=hybrid&min_salary=70000&location=Berlin&tech=Go&freshness=7d", ""},
		{"jobs-panel", "week", "/jobs?workplace=remote&min_salary=70000", `document.querySelector('#jobs-filter-open').click(); await new Promise(r => setTimeout(r, 900))`}, {"jobs-page", "week", "/jobs?page=3", ""}, {"jobs-all", "week", "/jobs?show=all&sort=salary&page=300", ""},
		{"jobs-left-out", "week", "/jobs?show=left", ""}, {"jobs-nothing", "week", "/jobs?company=nobody&fit=strong", ""}, {"jobs-picked", "week", "/jobs", `for (const i of [1, 2, 4]) document.querySelectorAll('.job-pick input')[i].click()`},
		{"jobs-left", "week", "/jobs", `for (const i of [1, 2]) document.querySelectorAll('.job-pick input')[i].click(); document.querySelector('.job-bar [value=leave]').click(); await new Promise(r => setTimeout(r, 900))`}, {"job", "week", "/jobs/3", ""}, {"job-doubt", "week", "/jobs/14", ""}, {"settings", "week", "/settings", ""}, {"settings-apply", "week", "/settings/apply", ""}, {"settings-notify", "week", "/settings/notify", ""}, {"settings-mail", "week", "/settings/mail", ""}, {"settings-sign-in", "week", "/settings/sign-in", ""}, {"settings-look", "week", "/settings/look", ""}, {"settings-data", "week", "/settings/data", ""}, {"settings-advanced", "week", "/settings/advanced", ""},
		{"computer-offer", "offer", "/", ""}, {"computer", "offer", "/settings/computer", ""}, {"computer-code", "offer", "/settings/computer", `document.querySelector('[action="/settings/computer/code"] button').click()`}, {"computer-there", "away", "/settings/computer", ""},
		{"computer-waits", "away", "/applications/" + newScenery("away", "en").apps.byKey("next").String(), ""},
		{"report", "week", "/report", ""}, {"report-none", "off", "/report", ""}, {"results", "week", "/results", ""}, {"history", "week", "/history", ""}, {"results-none", "off", "/results", ""},
		{"not-found", "week", "/nothing", ""}, {"agent-question", "ask", "/", ""}, {"agent-round", "round", "/", ""}, {"round-start", "round", "/round", ""},
		{"setup-found-check", "ask", "/setup/found", ""}, {"start", "none", "/", `for (const i of document.images) { i.loading = 'eager'; await i.decode().catch(() => 0) }`}, {"signup", "none", "/signup", ""}, {"login", "none", "/login", ""}, {"login-again", "none", "/login?expired=1", ""},
		{"link", "none", "/login/link/" + strings.Repeat("A", 43), ""}, {"link-old", "none", "/login/link/x", ""}, {"invite-old", "none", "/invite/x", ""}, {"public-not-found", "none", "/nothing", ""}, {"offline", "none", "/offline", ""}, {"accessibility", "none", "/accessibility", ""}, {"imprint", "none", "/imprint", ""}, {"privacy", "none", "/privacy", ""}, {"admin-gate", "gate", "/admin", ""}, {"agent-banner", "banner", "/", ""}}
	chat, link := "/help/messages/"+labChat.String(), labLink()
	openHelp := `document.querySelector('[data-help]').click(); await new Promise(r => setTimeout(r, 900))`
	out = append(out, picture{"help-panel", "week", "/", openHelp}, picture{"help-panel-chat", "chat", "/applications", openHelp + `; document.querySelector('.help-mine a, .chat')?.click?.(); await new Promise(r => setTimeout(r, 900))`},
		picture{"help-search", "week", "/me", openHelp + `; const f = document.querySelector('[data-help-search]'); f.value = document.documentElement.lang === 'de' ? 'kündigen' : 'cancel'; f.dispatchEvent(new Event('input', {bubbles: true})); await new Promise(r => setTimeout(r, 900)); document.querySelector('.help-list summary').click()`},
		picture{"help", "chat", "/help", ""}, picture{"help-all", "week", "/help/all", ""}, picture{"help-answer", "week", "/help/why-stopped", ""}, picture{"help-write", "week", "/help/write?app=" + w.apps.byKey("stuck").String(), ""},
		picture{"help-write-panel", "week", week("hand"), `document.querySelector('.card-foot [data-help]').click(); await new Promise(r => setTimeout(r, 900))`},
		picture{"help-chat", "chat", chat, ""}, picture{"help-solved", "solved", chat, ""}, picture{"help-error", "chat", chat, `document.querySelector('.chat-form textarea').value = 'x'.repeat(20); document.querySelector('.chat-typing').hidden = false`},
		picture{"public-help", "none", "/help", ""}, picture{"public-help-none", "none", "/help?q=giraffe", ""}, picture{"public-answer", "none", "/help/where-answers-come-from", `document.querySelector('.ask-card summary').click()`},
		picture{"public-chat", "none", "/help/m/" + link, ""}, picture{"public-confirm", "solved", "/help/m/" + link, ""})
	for _, step := range views.SetupSteps {
		out = append(out, picture{"setup-" + step, "week", "/setup/" + step, ""})
	}
	out = append(out, consoleAlbum()...)
	yes := "/applications/" + newScenery("sending", i18n.EN).apps.byKey("yes").String()
	return append(out, picture{"setup-look-bare", "bare", "/setup/look", ""}, picture{"agent-sending", "sending", "/", ""}, picture{"application-sending", "sending", yes, ""},
		picture{"agent-told", "week", "/", said("no consultancies, and only remote", "keine Beratungen, und nur remote")},
		picture{"agent-unclear", "week", "/", said("make it better", "mach es besser")},
		picture{"agent-out", "week", "/", `document.querySelector('[data-left-out] summary').click()`},
		picture{"application-letter", "week", planned, `document.querySelector('#letter-form').closest('details').open = true`},
		picture{"agent-offline", "week", "/", `dispatchEvent(new Event('offline'))`},
		picture{"menu", "week", "/", `document.querySelector('[popovertarget], .ui-menu summary').click()`},
		picture{"me-station", "week", "/me", `document.querySelector('.stations a').click(); await new Promise(r => setTimeout(r, 600)); const f = document.querySelector('[data-points]'); f.focus(); f.setSelectionRange(f.value.length, f.value.length); f.dispatchEvent(new KeyboardEvent('keydown', {key: 'Enter', bubbles: true, cancelable: true})); f.setRangeText('Go', f.selectionStart, f.selectionEnd, 'end')`},
		picture{"application-doc", "week", week("sent"), `document.querySelector('#sent summary').click()`},
		picture{"plans", "bare", "/plans", ""}, picture{"plans-code", "bare", "/plans?code=WINTER50", ""}, picture{"plans-free-code", "bare", "/plans?code=FRIENDS", ""}, picture{"plans-bad-code", "bare", "/plans?code=nonsense", ""},
		picture{"plans-paid", "week", "/plans", ""}, picture{"plans-pass", "pass", "/plans", ""}, picture{"plan", "week", "/plan", ""}, picture{"plan-free", "bare", "/plan", ""}, picture{"plan-pass", "pass", "/plan", ""}, picture{"plan-due", "due", "/plan", ""}, picture{"plan-gift", "limit", "/plan", ""},
		picture{"plans-order", "bare", "/plans/plus?code=WINTER50", ""}, picture{"plans-order-pass", "bare", "/plans/plus90", ""}, picture{"plans-order-change", "week", "/plans/pro", ""}, picture{"plans-order-switch", "pass", "/plans/pro", ""},
		picture{"plans-cancel", "week", "/cancel", ""}, picture{"plans-cancel-pass", "pass", "/cancel", ""}, picture{"plans-withdraw", "week", "/withdraw", ""}, picture{"plans-agent-due", "due", "/", ""}, picture{"plans-visitor", "none", "/plans", ""}, picture{"plans-visitor-cancel", "none", "/cancel", ""},
		picture{"account-address", "week", "/account/address", ""}, picture{"account-address-waiting", "due", "/account/address", ""}, picture{"account-delete", "week", "/account/delete", ""}, picture{"account-delete-free", "bare", "/account/delete", ""},
		picture{"account-link", "due", "/address/" + strings.Repeat("A", 43), ""}, picture{"account-undo", "none", "/address/undo/" + strings.Repeat("A", 43), ""}, picture{"terms-new", "due", "/terms/new", ""}, picture{"terms-mine", "week", "/terms/mine", `document.querySelector('.terms-text summary').click()`})
}

// consoleAlbum are the pages of the console, on a good day and where a bad one or an empty instance looks different.
func consoleAlbum() []picture {
	return []picture{{"admin-overview", "still", "/admin", ""}, {"admin-overview-bad", "bad", "/admin", ""}, {"admin-overview-empty", "empty", "/admin", ""}, {"admin-overview-desk", "desk", "/admin", ""},
		{"admin-search", "calm", "/admin/search?q=beispiel", ""}, {"admin-menu", "calm", "/admin", `const b = document.querySelector('.con-menu'); if (b.checkVisibility()) b.click()`},
		{"admin-customers", "calm", "/admin/customers", ""}, {"admin-customers-help", "bad", "/admin/customers?state=help", ""}, {"admin-customers-none", "empty", "/admin/customers", ""}, {"admin-waitlist", "calm", "/admin/customers?state=waitlist", ""},
		{"admin-customer", "calm", "/admin/customers/" + labID(900).String(), ""}, {"admin-customer-payment", "bad", "/admin/customers/" + labID(903).String(), ""}, {"admin-customer-gift", "calm", "/admin/customers/" + labID(907).String(), `document.querySelectorAll('.con-acts summary')[1].click()`},
		{"admin-customer-desk", "desk", "/admin/customers/" + labID(910).String(), ""}, {"admin-invite", "calm", "/admin/customers/invite", ""},
		{"admin-inbox", "calm", "/admin/messages", ""}, {"admin-inbox-late", "bad", "/admin/messages", ""}, {"admin-inbox-none", "still", "/admin/messages", ""}, {"admin-thread", "calm", "/admin/messages/" + labChat.String(), `document.querySelector('[data-insert]').click()`},
		{"admin-thread-visitor", "calm", "/admin/messages/" + labID(4002).String(), ""}, {"admin-snippets", "calm", "/admin/messages/answers", `document.querySelector('.con-stack summary').click()`},
		{"admin-announcements", "calm", "/admin/messages/announcements", ""}, {"admin-announce", "empty", "/admin/messages/announcements", `document.querySelector('input[value="terms"]').click()`},
		{"admin-jobs", "calm", "/admin/jobs", ""}, {"admin-jobs-bad", "bad", "/admin/jobs", ""}, {"admin-jobs-empty", "empty", "/admin/jobs", ""}, {"admin-sources", "calm", "/admin/jobs/sources", ""}, {"admin-source", "calm", "/admin/jobs/sources/7", ""},
		{"admin-source-bad", "bad", "/admin/jobs/sources/10", ""}, {"admin-crawler", "calm", "/admin/jobs/crawler", ""},
		{"admin-apps", "calm", "/admin/applications", ""}, {"admin-apps-bad", "bad", "/admin/applications?days=1", ""}, {"admin-apps-system", "bad", "/admin/applications?system=workday&days=30", ""}, {"admin-apps-empty", "empty", "/admin/applications", ""},
		{"admin-app", "calm", "/admin/applications/" + labID(3000).String(), ""}, {"admin-look", "bad", "/admin/applications/" + labID(3000).String() + "/look", ""},
		{"admin-operation", "calm", "/admin/operation", ""}, {"admin-operation-bad", "bad", "/admin/operation", ""}, {"admin-operation-held", "held", "/admin/operation", ""}, {"admin-operation-empty", "empty", "/admin/operation", ""},
		{"admin-errors", "bad", "/admin/operation/errors", ""}, {"admin-errors-none", "calm", "/admin/operation/errors", ""}, {"admin-mails", "calm", "/admin/operation/mails", ""},
		{"admin-money", "calm", "/admin/money", ""}, {"admin-money-bad", "bad", "/admin/money", ""}, {"admin-money-off", "empty", "/admin/money", ""}, {"admin-plans", "calm", "/admin/money/plans", ""}, {"admin-codes", "calm", "/admin/money/codes", ""}, {"admin-codes-new", "calm", "/admin/money/codes", `document.querySelector('.con-unfold summary').click()`}, {"admin-records", "calm", "/admin/money/records", ""},
		{"admin-bills", "calm", "/admin/customers/" + labID(900).String() + "/bills", `document.querySelector('.con-unfold summary').click()`}, {"admin-settings", "calm", "/admin/settings", ""}, {"admin-log", "calm", "/admin/log", ""}, {"admin-log-none", "empty", "/admin/log", ""}}
}

func pictures(t *testing.T, base, out string) {
	bin := os.Getenv("GETAFJOB_BROWSER_BIN")
	u, err := launcher.New().Bin(bin).Headless(true).Launch()
	if err != nil {
		t.Fatal(err)
	}
	b := rod.New().ControlURL(u)
	if err := b.Connect(); err != nil {
		t.Fatal(err)
	}
	defer func() { _ = b.Close() }()
	only := regexp.MustCompile(os.Getenv("GETAFJOB_PREVIEW_ONLY"))
	for _, v := range []struct {
		name          string
		width, height int
		scheme, lang  string
	}{{"desktop-light-en", 1280, 860, "light", "en"}, {"phone-light-de", 375, 780, "light", "de"}, {"desktop-dark-de", 1280, 860, "dark", "de"}, {"phone-dark-en", 375, 780, "dark", "en"}} {
		dir := filepath.Join(out, v.name)
		if err := os.MkdirAll(dir, 0o750); err != nil {
			t.Fatal(err)
		}
		for _, pic := range album() {
			if !only.MatchString(v.name + "/" + pic.name) {
				continue
			}
			p, err := b.Page(proto.TargetCreateTarget{})
			if err != nil {
				t.Fatal(err)
			}
			problems := watch(p)
			_ = p.SetViewport(&proto.EmulationSetDeviceMetricsOverride{Width: v.width, Height: v.height, DeviceScaleFactor: 1, Mobile: v.width < 768})
			_ = proto.EmulationSetEmulatedMedia{Features: []*proto.EmulationMediaFeature{{Name: "prefers-color-scheme", Value: v.scheme}, {Name: "prefers-reduced-motion", Value: "reduce"}}}.Call(p)
			sep := "?"
			if strings.Contains(pic.path, "?") {
				sep = "&"
			}
			wait := p.WaitNavigation(proto.PageLifecycleEventNameNetworkAlmostIdle)
			if err := p.Timeout(20 * time.Second).Navigate(base + pic.path + sep + "scene=" + pic.scene + "&lang=" + v.lang); err != nil {
				t.Fatal(err)
			}
			wait()
			if pic.act != "" {
				if _, err := p.Eval("async () => {" + pic.act + "; await new Promise(r => setTimeout(r, 700)) }"); err != nil {
					t.Errorf("%s/%s: %v", v.name, pic.name, err)
				}
			}
			if res, err := p.Eval(overflow); err == nil && res.Value.Str() != "" {
				t.Errorf("%s/%s is wider than the screen: %s", v.name, pic.name, res.Value.Str())
			}
			if found := axe(t, p); found != "" {
				t.Errorf("%s/%s: %s", v.name, pic.name, found)
			}
			if os.Getenv("GETAFJOB_PREVIEW_FOLD") == "none" {
				_ = p.Close()
				continue
			}
			img, err := p.Screenshot(os.Getenv("GETAFJOB_PREVIEW_FOLD") == "", &proto.PageCaptureScreenshot{Format: proto.PageCaptureScreenshotFormatPng})
			if err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(filepath.Join(dir, pic.name+".png"), img, 0o600); err != nil {
				t.Fatal(err)
			}
			for _, x := range problems() {
				t.Errorf("%s/%s: %s", v.name, pic.name, x)
			}
			_ = p.Close()
		}
	}
}

// axe names what WCAG 2 A and AA rules find on the page (the copy the browser tests use).
func axe(t *testing.T, p *rod.Page) string {
	src, err := os.ReadFile("../e2e/testdata/axe/axe.min.js")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := (proto.RuntimeEvaluate{Expression: string(src)}).Call(p); err != nil {
		t.Fatal(err)
	}
	res, err := p.Eval(`async () => {
		const r = await axe.run(document, {runOnly: {type: 'tag', values: ['wcag2a', 'wcag2aa', 'wcag21a', 'wcag21aa', 'wcag22aa']}, resultTypes: ['violations']});
		return r.violations.map(v => v.id + ' at ' + v.nodes.slice(0, 3).map(n => n.target.join(' ')).join(', ')).join('; ');
	}`)
	if err != nil {
		t.Fatal(err)
	}
	return res.Value.Str()
}

// watch collects the errors of a page: exceptions, console errors, refused by the content security policy.
func watch(p *rod.Page) func() []string {
	var out []string
	_ = proto.RuntimeEnable{}.Call(p)
	_ = proto.LogEnable{}.Call(p)
	go p.EachEvent(func(e *proto.RuntimeExceptionThrown) { out = append(out, "exception: "+e.ExceptionDetails.Text) },
		func(e *proto.LogEntryAdded) {
			if e.Entry.Level == proto.LogLogEntryLevelError && !strings.Contains(e.Entry.Text, "503") && !strings.Contains(e.Entry.Text, "404") && !strings.Contains(e.Entry.Text, "422") && !strings.Contains(e.Entry.Text, "400") {
				out = append(out, e.Entry.Text+" "+e.Entry.URL)
			}
		})()
	return func() []string { return out }
}

// overflow names the elements that stick out of the screen.
const overflow = `() => {
	const w = document.documentElement.clientWidth;
	if (document.documentElement.scrollWidth <= w) return '';
	return [...document.querySelectorAll('body *')].filter(el => {
		const r = el.getBoundingClientRect();
		if (r.width === 0 || r.right <= w + 1) return false;
		for (let a = el; a; a = a.parentElement) {
			const cs = getComputedStyle(a);
			if (cs.position === 'fixed' || a !== el && a !== document.body && a !== document.documentElement && cs.overflowX !== 'visible') return false;
		}
		return true;
	}).slice(0, 4).map(el => el.tagName.toLowerCase() + '.' + [...el.classList].join('.')).join(', ') || 'unknown';
}`
