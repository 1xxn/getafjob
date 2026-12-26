package device

import (
	"context"
	"crypto/rand"
	"crypto/subtle"
	_ "embed"
	"encoding/base64"
	"errors"
	"html/template"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"time"

	"connectrpc.com/connect/v2"

	"github.com/1xxn/getafjob/internal/platform/buildinfo"
	"github.com/1xxn/getafjob/internal/platform/i18n"
)

// Page is the page of the program on this computer. It listens on the loopback address only. A link with a key that works
// once opens it, afterwards a cookie does; a page of the internet that sends requests here has neither, and a name that
// was made to point here is refused by the Host header.
type Page struct {
	p      *Program
	dir    string
	ln     net.Listener
	host   string
	cookie string

	mu  sync.Mutex
	key string // of the next link
}

//go:embed page.html
var pageText string

//go:embed page.css
var pageStyle string

//go:embed page.js
var pageScript string

var pageTemplate = template.Must(template.New("page").Parse(pageText))

const cookieName = "getafjob-device"

func random() string {
	b := make([]byte, 32)
	_, _ = rand.Read(b)
	return base64.RawURLEncoding.EncodeToString(b)
}

// OpenPage starts to listen and leaves the link for a second start in the directory.
func OpenPage(ctx context.Context, p *Program) (*Page, error) {
	ln, err := new(net.ListenConfig).Listen(ctx, "tcp4", "127.0.0.1:0")
	if err != nil {
		return nil, err
	}
	g := &Page{p: p, dir: p.o.Dir, ln: ln, host: ln.Addr().String(), cookie: random()}
	if err := g.renew(); err != nil {
		_ = ln.Close()
		return nil, err
	}
	return g, nil
}

// Link opens the page once.
func (g *Page) Link() string {
	g.mu.Lock()
	defer g.mu.Unlock()
	return "http://" + g.host + "/open?key=" + g.key
}

func (g *Page) renew() error {
	g.mu.Lock()
	g.key = random()
	g.mu.Unlock()
	return os.WriteFile(filepath.Join(g.dir, pageFile), []byte(g.Link()), 0o600)
}

// Serve answers until ctx ends.
func (g *Page) Serve(ctx context.Context) error {
	srv := &http.Server{Handler: g.handler(), ReadHeaderTimeout: 5 * time.Second, ReadTimeout: 10 * time.Second, WriteTimeout: time.Minute, MaxHeaderBytes: 16 << 10}
	defer context.AfterFunc(ctx, func() {
		sctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 2*time.Second)
		defer cancel()
		_ = srv.Shutdown(sctx)
	})()
	defer func() { _ = os.Remove(filepath.Join(g.dir, pageFile)) }()
	if err := srv.Serve(g.ln); !errors.Is(err, http.ErrServerClosed) {
		return err
	}
	return nil
}

func same(a, b string) bool { return subtle.ConstantTimeCompare([]byte(a), []byte(b)) == 1 }

func (g *Page) handler() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /open", g.open)
	mux.HandleFunc("GET /{$}", g.known(g.show))
	mux.HandleFunc("GET /page.css", file("text/css; charset=utf-8", pageStyle))
	mux.HandleFunc("GET /page.js", file("text/javascript; charset=utf-8", pageScript))
	for path, do := range map[string]func(*http.Request) error{
		"pause":      func(*http.Request) error { return g.p.Pause(true) },
		"continue":   func(*http.Request) error { return g.p.Pause(false) },
		"disconnect": func(r *http.Request) error { return g.p.Leave(r.Context()) },
		"start":      func(r *http.Request) error { return g.p.o.Auto.Set(r.PostFormValue("on") == "true") },
	} {
		mux.HandleFunc("POST /"+path, g.known(func(w http.ResponseWriter, r *http.Request) {
			if path == "start" && g.p.o.Auto == nil {
				http.NotFound(w, r)
				return
			}
			if err := do(r); err != nil {
				g.p.o.Logger.Error(path, "err", err)
				g.render(w, r, http.StatusInternalServerError, form{Error: "device.error.failed"})
				return
			}
			http.Redirect(w, r, "/", http.StatusSeeOther)
		}))
	}
	mux.HandleFunc("POST /connect", g.known(g.connect))
	mux.HandleFunc("POST /quit", g.known(func(w http.ResponseWriter, r *http.Request) {
		g.render(w, r, http.StatusOK, form{Gone: true})
		g.p.Quit()
	}))
	cop := http.NewCrossOriginProtection()
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		h := w.Header()
		h.Set("Content-Security-Policy", "default-src 'none'; style-src 'self'; script-src 'self'; connect-src 'self'; form-action 'self'; base-uri 'none'; frame-ancestors 'none'")
		h.Set("X-Content-Type-Options", "nosniff")
		h.Set("Referrer-Policy", "no-referrer")
		h.Set("Cache-Control", "no-store")
		h.Set("Cross-Origin-Resource-Policy", "same-origin")
		if r.Host != g.host {
			http.Error(w, "forbidden", http.StatusForbidden)
			return
		}
		r.Body = http.MaxBytesReader(w, r.Body, 8<<10)
		cop.Handler(mux).ServeHTTP(w, r)
	})
}

func file(kind, text string) http.HandlerFunc {
	return func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", kind)
		_, _ = w.Write([]byte(text))
	}
}

// keepsSecure: browsers take the loopback address for a safe one and keep such a cookie there, all but Safari.
const keepsSecure = runtime.GOOS != "darwin"

// open trades the key of a link for the cookie. The key is used up then, so the link in the history opens nothing.
func (g *Page) open(w http.ResponseWriter, r *http.Request) {
	g.mu.Lock()
	ok := same(r.URL.Query().Get("key"), g.key)
	g.mu.Unlock()
	if ok {
		if err := g.renew(); err != nil {
			g.p.o.Logger.Error("link of the page", "err", err)
		}
		http.SetCookie(w, &http.Cookie{Name: g.cookieName(), Value: g.cookie, Path: "/", HttpOnly: true, SameSite: http.SameSiteStrictMode, Secure: keepsSecure})
	}
	http.Redirect(w, r, "/", http.StatusSeeOther)
}

// cookieName has the port in it: cookies of one address are shared by all its ports.
func (g *Page) cookieName() string {
	_, port, _ := net.SplitHostPort(g.host)
	return cookieName + "-" + port
}

func (g *Page) known(h http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		c, err := r.Cookie(g.cookieName())
		if err != nil || !same(c.Value, g.cookie) {
			g.render(w, r, http.StatusForbidden, form{Locked: true})
			return
		}
		h(w, r)
	}
}

func (g *Page) show(w http.ResponseWriter, r *http.Request) { g.render(w, r, http.StatusOK, form{}) }

func (g *Page) connect(w http.ResponseWriter, r *http.Request) {
	f := form{Address: strings.TrimSpace(r.PostFormValue("address")), Code: strings.TrimSpace(r.PostFormValue("code"))}
	err := g.p.Pair(r.Context(), f.Address, f.Code)
	switch code := connect.CodeOf(err); {
	case err == nil:
		http.Redirect(w, r, "/", http.StatusSeeOther)
		return
	case errors.Is(err, ErrAddress):
		f.Error, f.AtAddress = "device.error.address", true
	case code == connect.CodeNotFound:
		f.Error = "device.error.code"
	case code == connect.CodeResourceExhausted, code == connect.CodeUnavailable && strings.Contains(err.Error(), "429"):
		f.Error = "device.error.many"
	case code == connect.CodeUnimplemented:
		f.Error, f.AtAddress = "device.error.off", true
	case code == connect.CodeUnavailable, code == connect.CodeDeadlineExceeded:
		f.Error, f.AtAddress = "device.error.unreachable", true
	default:
		f.Error = "device.error.failed"
	}
	g.p.o.Logger.Warn("not connected", "err", err)
	g.render(w, r, http.StatusUnprocessableEntity, f)
}

// form is what one answer shows beside the state of the program.
type form struct {
	Address, Code string
	Error         string // key of the text
	AtAddress     bool   // the error is about the address
	Locked, Gone  bool
}

// view is what the template shows; all texts are ready.
type view struct {
	form
	Lang, Title, Lead, Note, Help, Last, Version string
	Connected, Paused, Working, Trouble          bool
	Auto, AutoOn, Refresh                        bool
	t                                            func(string, ...any) string
}

// T is a text of the catalog.
func (v view) T(key string, args ...any) string { return v.t(key, args...) }

func (g *Page) render(w http.ResponseWriter, r *http.Request, status int, f form) {
	l := i18n.FromAcceptLanguage(r.Header.Get("Accept-Language"))
	t := func(key string, args ...any) string {
		m := map[string]any{}
		for i := 0; i+1 < len(args); i += 2 {
			m[args[i].(string)] = args[i+1]
		}
		return i18n.T(l, key, m)
	}
	v := g.p.view(f, t)
	v.Lang = string(l)
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.WriteHeader(status)
	if err := pageTemplate.Execute(w, v); err != nil {
		g.p.o.Logger.Error("page", "err", err)
	}
}

// view puts the state of the program into words.
func (p *Program) view(f form, t func(string, ...any) string) view {
	p.mu.Lock()
	defer p.mu.Unlock()
	v := view{form: f, t: t, Version: buildinfo.Version, Paused: p.saved.Paused}
	switch {
	case f.Gone:
		v.Title, v.Lead = t("device.gone"), t("device.gone_text")
		return v
	case f.Locked:
		v.Title, v.Lead = t("device.locked"), t("device.locked_text")
		return v
	}
	if p.o.Auto != nil {
		v.Auto = true
		v.AutoOn, _ = p.o.Auto.On()
	}
	if next := p.o.Update.Next(); next != "" {
		v.Version = t("device.version_next", "version", v.Version, "next", next)
	} else {
		v.Version = t("device.version", "version", v.Version)
	}
	if p.note != "" {
		v.Note = t(p.note)
	}
	if v.Connected = p.token != ""; !v.Connected {
		v.Title, v.Lead = t("device.connect"), t("device.connect_text")
		if v.Address == "" {
			v.Address = strings.TrimPrefix(p.saved.Address, "https://")
		}
		if u, err := serverURL(v.Address); err == nil && v.Address != "" {
			v.Help = u.String() + "/settings/computer"
		}
		return v
	}
	v.Refresh = f.Error == ""
	server := strings.TrimPrefix(p.saved.Address, "https://")
	work := p.last
	switch v.Working = work.GetRunning() && p.agent != nil && p.agent.Working() > 0; {
	case p.browser() == "":
		v.Title, v.Lead, v.Trouble = t("device.no_browser"), t("device.no_browser_text"), true
	case !p.online:
		v.Title, v.Lead, v.Trouble = t("device.offline", "server", server), t("device.offline_text"), true
	case v.Working:
		v.Title, v.Lead = t("device.working", "company", work.GetCompany()), work.GetTitle()
	case v.Paused:
		v.Title, v.Lead = t("device.paused"), t("device.paused_text")
	default:
		v.Title, v.Lead = t("device.ready"), t("device.ready_text", "server", server)
	}
	if work != nil && !v.Working {
		v.Last = t("device.last", "company", work.GetCompany(), "title", work.GetTitle(), "how", t("device.how."+how(work.GetState())), "when", work.GetAt().AsTime().Local().Format("2006-01-02 15:04"))
	}
	return v
}

// how says in one word what became of an application.
func how(state string) string {
	switch state {
	case "submitted", "confirmed", "interview", "offer", "rejected", "withdrawn":
		return "sent"
	case "submit_unknown", "needs_input":
		return "you"
	default:
		return "not"
	}
}
