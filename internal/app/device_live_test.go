package app

import (
	"bytes"
	"context"
	"encoding/base64"
	"io"
	"net"
	"net/http"
	"net/http/cookiejar"
	"net/http/httptest"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/1xxn/getafjob/internal/application"
	applicationstore "github.com/1xxn/getafjob/internal/application/adapters/pgstore"
	"github.com/1xxn/getafjob/internal/device"
	"github.com/1xxn/getafjob/internal/platform/db"
	"github.com/1xxn/getafjob/internal/platform/db/dbtest"
)

// The whole way of the program for the own computer: the built program, its page, the server with a database, a form on a
// fixture site and the installed browser. No runner of the server is there, so what is sent went out from the program.
//
//	GETAFJOB_BROWSER_BIN=... go test ./internal/app -run TestDeviceLive -v
func TestDeviceLive(t *testing.T) {
	bin := os.Getenv("GETAFJOB_BROWSER_BIN")
	if bin == "" {
		t.Skip("set GETAFJOB_BROWSER_BIN")
	}
	ctx := t.Context()
	var sent atomic.Int32
	files := http.FileServer(http.Dir("../../testdata/fixtures/site"))
	site := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodPost {
			sent.Add(1)
			w.WriteHeader(http.StatusNoContent)
			return
		}
		files.ServeHTTP(w, r)
	}))
	defer site.Close()

	srv := startLive(t, site.URL, 5)
	pool, base, user, apps := srv.pool, srv.base, srv.user, srv.apps
	var job int64
	if err := db.InSystemTx(ctx, pool, func(tx pgx.Tx) error {
		return tx.QueryRow(ctx, "UPDATE jobs SET source = 'greenhouse:fixture' WHERE url LIKE '%greenhouse_header_submit%' RETURNING id").Scan(&job)
	}); err != nil {
		t.Fatal(err)
	}

	// The program, as a double click starts it but without opening a window.
	dir := t.TempDir()
	exe := filepath.Join(dir, "getafjob-device")
	if runtime.GOOS == "windows" {
		exe += ".exe"
	}
	if b, err := exec.CommandContext(ctx, "go", "build", "-o", exe, "../../cmd/getafjob-device").CombinedOutput(); err != nil {
		t.Fatalf("%v\n%s", err, b)
	}
	home := filepath.Join(dir, "home")
	program := exec.CommandContext(ctx, exe, "-background", "-dir", home, "-browser", bin)
	if err := program.Start(); err != nil {
		t.Fatal(err)
	}
	gone := make(chan error, 1)
	go func() { gone <- program.Wait() }()
	defer func() { _ = program.Process.Kill() }()
	var link string
	var err error
	soon(t, "the page of the program", 20*time.Second, func() bool { link, err = device.RunningPage(home); return err == nil && link != "" })
	jar, _ := cookiejar.New(nil)
	before, _, _ := strings.Cut(link, "/open")
	page := &programPage{t: t, client: &http.Client{Jar: jar}, base: before}
	if body := page.get(link); !strings.Contains(body, "Connect this computer") {
		t.Fatalf("page: %s", body)
	}

	devices := application.NewDevices(apps, applicationstore.New(pool))
	code, _, err := devices.Code(ctx, user)
	if err != nil {
		t.Fatal(err)
	}
	if body := page.post("/connect", url.Values{"address": {base}, "code": {code}}); !strings.Contains(body, "Ready") && !strings.Contains(body, "browser") {
		t.Fatalf("connect: %s", body)
	}
	id, _, err := apps.Choose(ctx, user, job)
	if err != nil {
		t.Fatal(err)
	}
	last := application.State("")
	soon(t, "the application is sent", time.Minute, func() bool {
		app, err := apps.Get(ctx, user, id)
		if err != nil {
			t.Fatal(err)
		}
		if app.State != last {
			_, reasons, _ := apps.List(ctx, user)
			t.Logf("%s: %s %s", time.Now().Format("15:04:05"), app.State, reasons[id])
			last = app.State
		}
		if app.State == application.Parked || app.State == application.Failed || app.State == application.NeedsInput {
			log, _ := os.ReadFile(filepath.Join(home, "device.log"))
			t.Fatalf("stopped\n%s", log)
		}
		return app.State == application.Submitted || app.State == application.Confirmed
	})
	var home1 bool
	var by *uuid.UUID
	if err := db.InSystemTx(ctx, pool, func(tx pgx.Tx) error {
		return tx.QueryRow(ctx, "SELECT home, device_id FROM runs WHERE application_id = $1", id).Scan(&home1, &by)
	}); err != nil || !home1 || by == nil {
		t.Fatalf("not from the program: %v %v %v", home1, by, err)
	}
	soon(t, "the page shows it", time.Minute, func() bool {
		return regexp.MustCompile(`Last: .*Go Developer\. Sent,`).MatchString(page.get(page.base + "/"))
	})

	list, err := devices.List(ctx, user)
	if err != nil || len(list) != 1 {
		t.Fatalf("computers: %+v, %v", list, err)
	}
	if err := devices.Remove(ctx, user, list[0].ID); err != nil {
		t.Fatal(err)
	}
	soon(t, "the program notices that it was disconnected", time.Minute, func() bool { return strings.Contains(page.get(page.base+"/"), "was disconnected on the site") })
	page.post("/quit", nil)
	select {
	case err := <-gone:
		if err != nil {
			t.Fatalf("the program ended with %v", err)
		}
	case <-time.After(30 * time.Second):
		t.Fatal("the program does not end")
	}
	t.Logf("forms posted to the fixture site: %d", sent.Load())
}

// liveServer is the whole server with a database of its own and the invented people of the demo.
type liveServer struct {
	pool *pgxpool.Pool
	base string
	user uuid.UUID // Max Mustermann
	apps *application.Service
}

// startLive starts it for the time of a test; site is where the invented jobs have their forms.
func startLive(t *testing.T, site string, fresh int, more ...string) liveServer {
	t.Helper()
	ctx, stop := context.WithCancel(context.WithoutCancel(t.Context()))
	t.Cleanup(stop)
	dbURL, pw := dbtest.AppURL(t)
	addr := freeAddr(t)
	srv := liveServer{base: "http://localhost" + addr[strings.LastIndex(addr, ":"):]} // passkeys want a name
	blobs, err := os.MkdirTemp("", "live-*")                                          // the server keeps it open until the process ends
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(blobs) })
	values := map[string]string{"GETAFJOB_DATABASE_URL": dbURL.Reveal(), "GETAFJOB_DATABASE_PASSWORD": pw.Reveal(),
		"GETAFJOB_MASTER_KEY": "AwMDAwMDAwMDAwMDAwMDAwMDAwMDAwMDAwMDAwMDAwM", "GETAFJOB_PUBLIC_URL": srv.base, "GETAFJOB_HTTP_ADDR": addr,
		"GETAFJOB_GATEWAY_ADDR": freeAddr(t), "GETAFJOB_HEALTH_ADDR": freeAddr(t), "GETAFJOB_HOME_RUNNER_ENABLED": "true", "GETAFJOB_EXTENSION_ENABLED": "true",
		"GETAFJOB_RUNNER_SECRET": base64.StdEncoding.EncodeToString(bytes.Repeat([]byte{7}, 32)), "GETAFJOB_BLOB_URL": "file:///" + strings.TrimPrefix(filepath.ToSlash(blobs), "/"),
		"GETAFJOB_DEV_FIXTURE_HOST": strings.TrimPrefix(site, "http://")}
	for _, kv := range more {
		k, v, _ := strings.Cut(kv, "=")
		values[k] = v
	}
	env, out, errb := testEnv(values)
	if code := Main(ctx, []string{"admin", "demo", "-jobs", "5", "-fixtures", site, "-fresh", strconv.Itoa(fresh), "-autonomy", "suggest"}, env); code != ExitOK {
		t.Fatalf("demo: %d\n%s%s", code, out, errb)
	}
	if srv.pool, err = db.Open(ctx, dbURL, pw, "test"); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(srv.pool.Close)
	if err := db.InSystemTx(ctx, srv.pool, func(tx pgx.Tx) error {
		return tx.QueryRow(ctx, "SELECT id FROM users WHERE email = 'max.mustermann@example.org'").Scan(&srv.user)
	}); err != nil {
		t.Fatal(err)
	}
	srv.apps = application.NewService(applicationstore.New(srv.pool))
	served := make(chan int, 1)
	go func() { served <- Main(ctx, []string{"serve"}, env) }()
	t.Cleanup(func() {
		stop()
		<-served
		if t.Failed() {
			t.Logf("server:\n%s", errb)
		}
	})
	soon(t, "the server answers", 30*time.Second, func() bool {
		res, err := http.Get(srv.base + "/healthz")
		if err == nil {
			_ = res.Body.Close()
		}
		return err == nil && res.StatusCode == http.StatusOK
	})
	return srv
}

type programPage struct {
	t      *testing.T
	client *http.Client
	base   string
}

func (p *programPage) do(method, link string, v url.Values) string {
	p.t.Helper()
	req, err := http.NewRequestWithContext(p.t.Context(), method, link, strings.NewReader(v.Encode()))
	if err != nil {
		p.t.Fatal(err)
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	res, err := p.client.Do(req)
	if err != nil {
		p.t.Fatal(err)
	}
	defer func() { _ = res.Body.Close() }()
	b, _ := io.ReadAll(res.Body)
	return string(b)
}

func (p *programPage) get(link string) string { p.t.Helper(); return p.do(http.MethodGet, link, nil) }

func (p *programPage) post(path string, v url.Values) string {
	p.t.Helper()
	return p.do(http.MethodPost, p.base+path, v)
}

func freeAddr(t *testing.T) string {
	t.Helper()
	ln, err := new(net.ListenConfig).Listen(t.Context(), "tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = ln.Close() }()
	return ln.Addr().String()
}

func soon(t *testing.T, what string, within time.Duration, ok func() bool) {
	t.Helper()
	for end := time.Now().Add(within); !ok(); time.Sleep(300 * time.Millisecond) {
		if time.Now().After(end) {
			t.Fatal("not in time: " + what)
		}
	}
}
