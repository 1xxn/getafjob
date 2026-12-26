package device

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/http/cookiejar"
	"net/http/httptest"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"testing"
	"time"

	"connectrpc.com/connect/v2"
	"connectrpc.com/connect/v2/connecthttp"
	"google.golang.org/protobuf/types/known/durationpb"
	"google.golang.org/protobuf/types/known/timestamppb"

	"github.com/1xxn/getafjob/internal/device/minisign"
	runnerv1 "github.com/1xxn/getafjob/internal/gen/proto/runner/v1"
	"github.com/1xxn/getafjob/internal/gen/proto/runner/v1/runnerv1connect"
)

// site is the server as the program sees it.
type site struct {
	runnerv1connect.UnimplementedRunnerServiceHandler
	mu      sync.Mutex
	token   string
	paused  bool
	left    bool
	leases  int
	company string
}

func (s *site) allowed(ctx context.Context) error {
	info, _ := connect.CallInfoForServerContext(ctx)
	if s.token == "" || info.RequestHeader().Get("Authorization") != "Bearer "+s.token {
		return connect.NewError(connect.CodeUnauthenticated, "unknown")
	}
	return nil
}

func (s *site) Pair(_ context.Context, r *runnerv1.PairRequest) (*runnerv1.PairResponse, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if r.GetCode() != "ABCD-EFGH" || r.GetName() == "" || r.GetSystem() == "" {
		return nil, connect.NewError(connect.CodeNotFound, "code")
	}
	s.token = "gaj_dev_1"
	return &runnerv1.PairResponse{Token: s.token}, nil
}

func (s *site) Report(ctx context.Context, r *runnerv1.ReportRequest) (*runnerv1.ReportResponse, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := s.allowed(ctx); err != nil {
		return nil, err
	}
	s.paused = r.GetPaused()
	return &runnerv1.ReportResponse{AgainIn: durationpb.New(5 * time.Second), Last: &runnerv1.DeviceWork{Title: "Go Developer",
		Company: s.company, State: "submitted", At: timestamppb.Now()}}, nil
}

func (s *site) Leave(ctx context.Context, _ *runnerv1.LeaveRequest) (*runnerv1.LeaveResponse, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := s.allowed(ctx); err != nil {
		return nil, err
	}
	s.token, s.left = "", true
	return &runnerv1.LeaveResponse{}, nil
}

func (s *site) Register(ctx context.Context, _ *runnerv1.RegisterRequest) (*runnerv1.RegisterResponse, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return &runnerv1.RegisterResponse{RunnerId: "r"}, s.allowed(ctx)
}

func (s *site) Lease(ctx context.Context, _ *runnerv1.LeaseRequest) (*runnerv1.LeaseResponse, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.leases++
	return &runnerv1.LeaseResponse{}, s.allowed(ctx)
}

func (s *site) get(f func() bool) bool { s.mu.Lock(); defer s.mu.Unlock(); return f() }

type fakeAuto struct{ on bool }

func (a *fakeAuto) On() (bool, error) { return a.on, nil }
func (a *fakeAuto) Set(on bool) error { a.on = on; return nil }

type rig struct {
	t    *testing.T
	site *site
	url  string // of the server
	dir  string
	page *Page
	auto *fakeAuto
	user *http.Client // the browser of the user
	end  func()
}

func start(t *testing.T, dir string, s *site) *rig {
	t.Helper()
	mux := http.NewServeMux()
	srv := connect.NewServer()
	runnerv1connect.RegisterRunnerServiceHandler(srv, s)
	runnerv1connect.RegisterDeviceServiceHandler(srv, s)
	connecthttp.Mount(mux, srv)
	hs := httptest.NewServer(mux)
	t.Cleanup(hs.Close)
	r := &rig{t: t, site: s, url: hs.URL, dir: dir, auto: &fakeAuto{}}
	p, err := New(Options{Dir: dir, Vault: NewVault(dir), Auto: r.auto, Browser: "browser", Poll: 20 * time.Millisecond, Logger: slog.New(slog.NewTextHandler(io.Discard, nil))})
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(t.Context())
	if r.page, err = OpenPage(ctx, p); err != nil {
		t.Fatal(err)
	}
	jar, _ := cookiejar.New(nil)
	r.user = &http.Client{Jar: jar}
	var wg sync.WaitGroup
	wg.Go(func() { _ = r.page.Serve(ctx) })
	wg.Go(func() { _, _ = p.Run(ctx) })
	r.end = func() { cancel(); wg.Wait() }
	t.Cleanup(r.end)
	return r
}

func (r *rig) ask(req *http.Request, c *http.Client) (int, string) {
	r.t.Helper()
	res, err := c.Do(req)
	if err != nil {
		r.t.Fatal(err)
	}
	defer func() { _ = res.Body.Close() }()
	b, _ := io.ReadAll(res.Body)
	return res.StatusCode, string(b)
}

func (r *rig) get(link string) (int, string) {
	r.t.Helper()
	req, _ := http.NewRequestWithContext(r.t.Context(), http.MethodGet, link, nil)
	return r.ask(req, r.user)
}

func (r *rig) post(path string, v url.Values) (int, string) {
	r.t.Helper()
	req, _ := http.NewRequestWithContext(r.t.Context(), http.MethodPost, "http://"+r.page.host+path, strings.NewReader(v.Encode()))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.Header.Set("Origin", "http://"+r.page.host)
	return r.ask(req, r.user)
}

func (r *rig) wait(what string, ok func() bool) {
	r.t.Helper()
	for end := time.Now().Add(10 * time.Second); !ok(); time.Sleep(10 * time.Millisecond) {
		if time.Now().After(end) {
			r.t.Fatal("not in time: " + what)
		}
	}
}

func TestPairPauseAndRevoke(t *testing.T) {
	r := start(t, t.TempDir(), &site{company: "Acme"})
	if code, body := r.get(r.page.Link()); code != http.StatusOK || !strings.Contains(body, "Connect this computer") {
		t.Fatalf("first page: %d %s", code, body)
	}
	for what, c := range map[string]struct {
		address, code, want string
	}{
		"plain http":     {"http://example.org", "ABCD-EFGH", "not the address of a site"},
		"wrong code":     {r.url, "AAAA-AAAA", "The code is wrong"},
		"no server":      {"http://127.0.0.1:1", "ABCD-EFGH", "does not answer"},
		"not an address": {"my agent", "ABCD-EFGH", "not the address of a site"},
	} {
		if code, body := r.post("/connect", url.Values{"address": {c.address}, "code": {c.code}}); code != http.StatusUnprocessableEntity || !strings.Contains(body, c.want) {
			t.Errorf("%s: %d %s", what, code, body)
		}
	}
	if code, body := r.post("/connect", url.Values{"address": {r.url}, "code": {"ABCD-EFGH"}}); code != http.StatusOK || !strings.Contains(body, "Ready") {
		t.Fatalf("connected: %d %s", code, body)
	}
	if b, err := os.ReadFile(filepath.Join(r.dir, "token")); err == nil && runtime.GOOS == "windows" && strings.Contains(string(b), "gaj_dev") {
		t.Fatal("the token lies in the clear")
	}
	r.wait("asks for work", func() bool { return r.site.get(func() bool { return r.site.leases > 0 }) })
	r.wait("shows the last one", func() bool {
		_, b := r.get("http://" + r.page.host)
		return strings.Contains(b, "Last: Acme, Go Developer. Sent,")
	})

	r.post("/pause", nil)
	r.wait("the server hears of the pause", func() bool { return r.site.get(func() bool { return r.site.paused }) })
	time.Sleep(50 * time.Millisecond)
	before := 0
	r.site.get(func() bool { before = r.site.leases; return true })
	time.Sleep(200 * time.Millisecond)
	if !r.site.get(func() bool { return r.site.leases == before }) {
		t.Fatal("a paused program asks for work")
	}
	r.end()

	again := start(t, r.dir, r.site) // after a restart it is still connected and paused, but knows the old address
	if _, body := again.get(again.page.Link()); !strings.Contains(body, "Paused") && !strings.Contains(body, "does not answer") {
		t.Fatalf("after a restart: %s", body)
	}
	again.end()

	r = start(t, t.TempDir(), &site{company: "Acme"})
	r.get(r.page.Link())
	r.post("/connect", url.Values{"address": {r.url}, "code": {"ABCD-EFGH"}})
	r.site.get(func() bool { r.site.token = "another"; return true }) // the user disconnects it in the app
	r.post("/pause", nil)                                             // it reports at once
	r.wait("notices", func() bool {
		_, b := r.get("http://" + r.page.host)
		return strings.Contains(b, "was disconnected on the site")
	})
	if tok, err := NewVault(r.dir).Load(); err != nil || tok != "" {
		t.Fatalf("the token stays: %q, %v", tok, err)
	}
}

func TestLeave(t *testing.T) {
	r := start(t, t.TempDir(), &site{})
	r.get(r.page.Link())
	r.post("/connect", url.Values{"address": {r.url}, "code": {"ABCD-EFGH"}})
	if _, body := r.post("/disconnect", nil); !strings.Contains(body, "Connect this computer") || !r.site.left {
		t.Fatalf("left: %v, %s", r.site.left, body)
	}
}

// Who has not come from the program sees nothing and changes nothing.
func TestPageIsOnlyForItsUser(t *testing.T) {
	r := start(t, t.TempDir(), &site{})
	link := r.page.Link()
	stranger := &http.Client{}
	try := func(method, path, host, origin string, c *http.Client) int {
		t.Helper()
		req, _ := http.NewRequestWithContext(t.Context(), method, "http://"+r.page.host+path, nil)
		if host != "" {
			req.Host = host
		}
		if origin != "" {
			req.Header.Set("Origin", origin)
		}
		code, _ := r.ask(req, c)
		return code
	}
	for what, got := range map[string]int{
		"without a cookie":           try(http.MethodGet, "/", "", "", stranger),
		"a post without a cookie":    try(http.MethodPost, "/pause", "", "", stranger),
		"a wrong key":                try(http.MethodGet, "/open?key=x", "", "", stranger),
		"a name that points here":    try(http.MethodGet, "/", "evil.example.org", "", stranger),
		"a name with the right port": try(http.MethodGet, strings.TrimPrefix(link, "http://"+r.page.host), "localhost:"+strings.Split(r.page.host, ":")[1], "", stranger),
	} {
		if got != http.StatusForbidden {
			t.Errorf("%s: %d", what, got)
		}
	}
	if code, _ := r.get(link); code != http.StatusOK {
		t.Fatalf("the link of the program: %d", code)
	}
	if code := try(http.MethodPost, "/pause", "", "https://evil.example.org", r.user); code != http.StatusForbidden {
		t.Errorf("a page of the internet with the cookie: %d", code)
	}
	if code, _ := r.ask(func() *http.Request {
		q, _ := http.NewRequestWithContext(t.Context(), http.MethodGet, link, nil)
		return q
	}(), stranger); code != http.StatusForbidden {
		t.Errorf("a used link opens again: %d", code)
	}
	if b, err := RunningPage(r.dir); err != nil || b != r.page.Link() || b == link {
		t.Errorf("link for the next start %q, %v", b, err)
	}
	if !strings.HasPrefix(r.page.host, "127.0.0.1:") {
		t.Errorf("listens on %s", r.page.host)
	}
}

func TestStartWithTheComputer(t *testing.T) {
	r := start(t, t.TempDir(), &site{})
	r.get(r.page.Link())
	if _, body := r.post("/start", url.Values{"on": {"true"}}); !r.auto.on || !strings.Contains(body, "Starts with this computer.") {
		t.Fatalf("%v %s", r.auto.on, body)
	}
	if r.post("/start", url.Values{"on": {"false"}}); r.auto.on {
		t.Fatal("still on")
	}
}

func TestOneInstance(t *testing.T) {
	dir := t.TempDir()
	release, err := Lock(dir)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := Lock(dir); !errors.Is(err, ErrRunning) {
		t.Fatalf("a second one: %v", err)
	}
	go func() { time.Sleep(300 * time.Millisecond); release() }()
	next, err := LockSoon(dir, 5*time.Second)
	if err != nil {
		t.Fatal(err)
	}
	next()
}

func TestVault(t *testing.T) {
	if runtime.GOOS == "darwin" {
		t.Skip("writes into the keychain of whoever runs the test")
	}
	v := NewVault(t.TempDir())
	if got, err := v.Load(); got != "" || err != nil {
		t.Fatalf("empty: %q, %v", got, err)
	}
	for _, tok := range []string{"gaj_dev_1", "gaj_dev_2"} {
		if err := v.Save(tok); err != nil {
			t.Fatal(err)
		}
		if got, err := v.Load(); got != tok || err != nil {
			t.Fatalf("%q, %v", got, err)
		}
	}
	if err := errors.Join(v.Clear(), v.Clear()); err != nil {
		t.Fatal(err)
	}
	if got, _ := v.Load(); got != "" {
		t.Fatalf("after clearing: %q", got)
	}
}

func TestServerURL(t *testing.T) {
	for in, want := range map[string]string{"example.org": "https://example.org", "https://example.org/settings?x=1": "https://example.org",
		"http://localhost:8080": "http://localhost:8080", "http://127.0.0.1:1": "http://127.0.0.1:1", "http://example.org": "", "": "",
		"ftp://example.org": "", "https://user:pw@example.org": "", "http://127.0.0.1.example.org": ""} {
		u, err := serverURL(in)
		if got := fmt.Sprint(u); (err != nil) != (want == "") || err == nil && got != want {
			t.Errorf("%q = %v, %v", in, u, err)
		}
	}
}

func TestVersions(t *testing.T) {
	for _, c := range []struct {
		a, b string
		want bool
	}{{"1.2.4", "1.2.3", true}, {"v1.10.0", "1.9.9", true}, {"1.2.3", "1.2.3", false}, {"1.2.2", "1.2.3", false}, {"2.0.0-rc1", "1.0.0", false}, {"2.0.0", "dev", false}} {
		if got := newer(c.a, c.b); got != c.want {
			t.Errorf("newer(%s, %s) = %v", c.a, c.b, got)
		}
	}
}

// A program built from this package's command takes the place of another when the release is signed, and only then.
func TestUpdate(t *testing.T) {
	name, ext := "getafjob-device_"+system()+"_"+runtime.GOARCH, ""
	if runtime.GOOS == "windows" {
		ext = ".exe"
	}
	dir := t.TempDir()
	build := func(file, version string) {
		t.Helper()
		out, err := exec.CommandContext(t.Context(), "go", "build", "-ldflags", "-X github.com/1xxn/getafjob/internal/platform/buildinfo.Version="+version, "-o", file, "github.com/1xxn/getafjob/cmd/getafjob-device").CombinedOutput()
		if err != nil {
			t.Fatalf("%v\n%s", err, out)
		}
	}
	files := map[string][]byte{}
	build(filepath.Join(dir, "next"+ext), "1.1.0")
	next, err := os.ReadFile(filepath.Join(dir, "next"+ext))
	if err != nil {
		t.Fatal(err)
	}
	pub, sec, _ := minisign.NewKey()
	_, stranger, _ := minisign.NewKey()
	release := func(version string, key minisign.SecretKey, program []byte, signed []byte) {
		t.Helper()
		sum := sha256.Sum256(signed)
		files[sumsFile] = []byte("0000  other.zip\n" + hex.EncodeToString(sum[:]) + "  " + name + ext + "\n")
		sig, err := key.Sign(files[sumsFile], VersionComment+version)
		if err != nil {
			t.Fatal(err)
		}
		files[sumsFile+".minisig"], files[name+ext] = sig, program
	}
	hs := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, ok := files[strings.TrimPrefix(r.URL.Path, "/")]
		if !ok {
			http.NotFound(w, r)
			return
		}
		_, _ = w.Write(b)
	}))
	defer hs.Close()
	exe := filepath.Join(dir, "device"+ext)
	if err := os.WriteFile(exe, []byte("the old one"), 0o700); err != nil {
		t.Fatal(err)
	}
	u := &Updater{URL: hs.URL + "/", Key: pub, Version: "1.0.0", Exe: exe, Client: hs.Client()}
	for what, c := range map[string]func(){
		"signed by somebody else": func() { release("1.1.0", stranger, next, next) },
		"another file":            func() { release("1.1.0", sec, append([]byte("x"), next...), next) },
		"wrong version inside":    func() { release("1.2.0", sec, next, next) },
	} {
		c()
		if _, file, err := u.fetch(t.Context()); err == nil || file != "" {
			t.Errorf("%s: %q, %v", what, file, err)
		}
	}
	release("0.9.0", sec, next, next)
	if _, file, err := u.fetch(t.Context()); err != nil || file != "" {
		t.Errorf("an old release: %q, %v", file, err)
	}
	release("1.1.0", sec, next, next)
	version, file, err := u.fetch(t.Context())
	if err != nil || version != "1.1.0" {
		t.Fatalf("%q, %q, %v", version, file, err)
	}
	if err := u.replace(file); err != nil {
		t.Fatal(err)
	}
	out, err := exec.CommandContext(t.Context(), exe, "version").Output()
	if err != nil || strings.TrimSpace(string(out)) != "1.1.0" {
		t.Fatalf("after the update: %q, %v", out, err)
	}
}
