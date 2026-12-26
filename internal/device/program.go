// Package device is the program on a user's own computer: it takes the applications meant for it from the server, fills
// them in with the installed browser and sends them from the user's connection. It has a page of its own on this computer
// (page.go), opens no port to the network and talks only to the server it was connected with, over HTTPS.
package device

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"log/slog"
	"net"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"time"

	"connectrpc.com/connect/v2"
	"connectrpc.com/connect/v2/connecthttp"
	"github.com/go-rod/rod/lib/launcher"

	runnerv1 "github.com/1xxn/getafjob/internal/gen/proto/runner/v1"
	"github.com/1xxn/getafjob/internal/gen/proto/runner/v1/runnerv1connect"
	"github.com/1xxn/getafjob/internal/platform/buildinfo"
	"github.com/1xxn/getafjob/internal/runner/agent"
	"github.com/1xxn/getafjob/internal/runner/browser"
)

// Vault keeps the token with the means of the system.
type Vault interface {
	Load() (string, error) // "" when there is none
	Save(token string) error
	Clear() error
}

// Autostart starts the program with the computer.
type Autostart interface {
	On() (bool, error)
	Set(on bool) error
}

// Options are what the program stands on.
type Options struct {
	Dir     string // for its files
	Address string // of the server, as long as the user has not typed another
	Vault   Vault
	Auto    Autostart // nil: not offered
	Update  *Updater  // nil: this build does not update itself
	Browser string    // path of the browser; empty: the installed Chrome, Edge or Chromium
	Logger  *slog.Logger
	Poll    time.Duration // between two questions for work; 0: 15 s
}

// Program is the running program.
type Program struct {
	o      Options
	quit   chan struct{}
	once   sync.Once
	change chan struct{} // connected or disconnected
	tell   chan struct{} // the server should hear at once

	mu     sync.Mutex
	saved  saved
	token  string
	online bool // the last report reached the server
	last   *runnerv1.DeviceWork
	note   string // key of what the page has to say, e.g. that the server disconnected this computer
	agent  *agent.Agent
}

// saved is what the program remembers beside the token.
type saved struct {
	Address string `json:"address"`
	Paused  bool   `json:"paused"`
}

const (
	settingsFile = "settings.json"
	retryReport  = 30 * time.Second
	stopWithin   = 20 * time.Second
)

// New reads what the program remembers.
func New(o Options) (*Program, error) {
	if o.Logger == nil {
		o.Logger = slog.New(slog.DiscardHandler)
	}
	if o.Poll == 0 {
		o.Poll = 15 * time.Second
	}
	p := &Program{o: o, quit: make(chan struct{}), change: make(chan struct{}, 1), tell: make(chan struct{}, 1), online: true, saved: saved{Address: o.Address}}
	b, err := os.ReadFile(filepath.Join(o.Dir, settingsFile))
	if err == nil {
		err = json.Unmarshal(b, &p.saved)
	}
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		o.Logger.Warn("settings not read", "err", err) // it starts as a new one
	}
	if p.token, err = o.Vault.Load(); err != nil {
		o.Logger.Warn("token not read", "err", err)
		p.token = ""
	}
	return p, nil
}

func (p *Program) save() error {
	b, err := json.Marshal(p.saved)
	if err != nil {
		return err
	}
	return os.WriteFile(filepath.Join(p.o.Dir, settingsFile), b, 0o600)
}

// ErrAddress reports an address the program does not send a token to.
var ErrAddress = errors.New("not the address of a server")

// serverURL reads the address as people type it. Only a server on this very computer may do without encryption.
func serverURL(address string) (*url.URL, error) {
	address = strings.TrimSpace(address)
	if !strings.Contains(address, "://") {
		address = "https://" + address
	}
	u, err := url.Parse(address)
	if err != nil || u.Host == "" || u.User != nil || strings.ContainsAny(u.Host, " ,") {
		return nil, ErrAddress
	}
	if ip := net.ParseIP(u.Hostname()); u.Scheme != "https" && (u.Scheme != "http" || u.Hostname() != "localhost" && !ip.IsLoopback()) {
		return nil, fmt.Errorf("%w: it needs https", ErrAddress)
	}
	return &url.URL{Scheme: u.Scheme, Host: u.Host}, nil
}

type clients struct {
	runs    runnerv1connect.RunnerServiceClient
	devices runnerv1connect.DeviceServiceClient
}

func dial(server *url.URL) clients {
	c := connect.NewClient(connecthttp.NewTransport(&http.Client{Timeout: 2 * time.Minute, CheckRedirect: func(*http.Request, []*http.Request) error {
		return http.ErrUseLastResponse // the token goes to the server the user typed and to no other
	}}, server.String()))
	return clients{runs: runnerv1connect.NewRunnerServiceClient(c), devices: runnerv1connect.NewDeviceServiceClient(c)}
}

func withToken(ctx context.Context, token string) context.Context {
	ctx, info := connect.NewClientContext(ctx)
	info.RequestHeader().Set("Authorization", "Bearer "+token)
	return ctx
}

// system is the name the server knows this system by.
func system() string {
	if runtime.GOOS == "darwin" {
		return "macos"
	}
	return runtime.GOOS
}

// Pair connects this computer with a code from the app.
func (p *Program) Pair(ctx context.Context, address, code string) error {
	server, err := serverURL(address)
	if err != nil {
		return err
	}
	name, _ := os.Hostname()
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	x, err := dial(server).devices.Pair(ctx, &runnerv1.PairRequest{Code: code, Name: name, System: system(), Version: buildinfo.Version})
	if err != nil {
		return err
	}
	if err := p.o.Vault.Save(x.GetToken()); err != nil {
		_, _ = dial(server).devices.Leave(withToken(ctx, x.GetToken()), &runnerv1.LeaveRequest{})
		return fmt.Errorf("keep the token: %w", err)
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	p.saved.Address, p.saved.Paused = server.String(), false
	p.token, p.note, p.last, p.online = x.GetToken(), "", nil, true
	signal(p.change)
	return p.save()
}

// Leave disconnects this computer, here even when the server cannot be told.
func (p *Program) Leave(ctx context.Context) error {
	p.mu.Lock()
	token, address := p.token, p.saved.Address
	p.mu.Unlock()
	if token == "" {
		return nil
	}
	server, err := serverURL(address)
	if err == nil {
		ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
		defer cancel()
		_, err = dial(server).devices.Leave(withToken(ctx, token), &runnerv1.LeaveRequest{})
	}
	if connect.CodeOf(err) == connect.CodeUnauthenticated { // it was disconnected in the app
		err = nil
	}
	note := ""
	if err != nil {
		p.o.Logger.Warn("the server does not know that this computer left", "err", err)
		note = "device.note.left_here"
	}
	return p.forget(token, note)
}

// forget drops a token the server does not take any more, unless there is a new one already.
func (p *Program) forget(token, note string) error {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.token != token {
		return nil
	}
	p.token, p.note, p.last, p.online = "", note, nil, false
	signal(p.change)
	return p.o.Vault.Clear()
}

func signal(c chan struct{}) {
	select {
	case c <- struct{}{}:
	default:
	}
}

// Pause keeps the program from taking new applications; the one being filled in is finished.
func (p *Program) Pause(on bool) error {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.saved.Paused = on
	signal(p.tell)
	return p.save()
}

func (p *Program) paused() bool { p.mu.Lock(); defer p.mu.Unlock(); return p.saved.Paused }

// Quit ends the program.
func (p *Program) Quit() { p.once.Do(func() { close(p.quit) }) }

// Run works until ctx ends, the user quits, or a new version takes over (its restart is returned).
func (p *Program) Run(ctx context.Context) (restart func() error, err error) {
	ctx, stop := context.WithCancel(ctx)
	defer stop()
	updated := make(chan func() error, 1)
	if p.o.Update != nil {
		go p.o.Update.loop(ctx, p.idle, updated, p.o.Logger)
	}
	for {
		p.mu.Lock()
		token, address := p.token, p.saved.Address
		p.mu.Unlock()
		wctx, end := context.WithCancel(ctx)
		done := make(chan struct{})
		go func() {
			defer close(done)
			if token != "" {
				p.work(wctx, token, address)
			}
		}()
		select {
		case <-p.change:
		case <-ctx.Done():
			err = ctx.Err()
		case <-p.quit:
			err = context.Canceled
		case restart = <-updated:
		}
		p.stopAgent(ctx)
		end()
		<-done
		if err != nil || restart != nil {
			return restart, nil
		}
	}
}

// stopAgent lets a submit that is on its way finish.
func (p *Program) stopAgent(ctx context.Context) {
	p.mu.Lock()
	a := p.agent
	p.agent = nil
	p.mu.Unlock()
	if a == nil {
		return
	}
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), stopWithin)
	defer cancel()
	if err := a.Drain(ctx); err != nil {
		p.o.Logger.Warn("stopped while an application was being sent", "err", err)
	}
}

func (p *Program) idle() bool {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.agent == nil || p.agent.Working() == 0
}

// work reports and runs applications with a token until ctx ends or the server does not take the token any more.
func (p *Program) work(ctx context.Context, token, address string) {
	server, err := serverURL(address)
	if err != nil {
		p.o.Logger.Error("address of the server", "err", err)
		return
	}
	c := dial(server)
	a := &agent.Agent{Client: c.runs, Secret: token, Logger: p.o.Logger, Parallel: 1, Poll: p.o.Poll, Hold: p.paused,
		Browser: browser.Options{Bin: p.browser()}}
	p.mu.Lock()
	p.agent = a
	p.mu.Unlock()
	go func() {
		for ctx.Err() == nil {
			if err := a.Run(ctx); err == nil {
				return
			}
			select { // the report below finds out whether the token still holds
			case <-ctx.Done():
			case <-time.After(p.o.Poll):
			}
		}
	}()
	var next time.Time
	for busy := 0; ; {
		// The server hears at once when an application begins or ends, so that the page tells of it.
		for now := a.Working(); now == busy && time.Now().Before(next); now = a.Working() {
			select {
			case <-ctx.Done():
				return
			case <-time.After(time.Second):
				continue
			case <-p.tell:
			}
			break
		}
		busy = a.Working()
		rctx, cancel := context.WithTimeout(ctx, 20*time.Second)
		r, err := c.devices.Report(withToken(rctx, token), &runnerv1.ReportRequest{Version: buildinfo.Version, Paused: p.paused()})
		cancel()
		if connect.CodeOf(err) == connect.CodeUnauthenticated && err != nil {
			if err := p.forget(token, "device.note.removed"); err != nil {
				p.o.Logger.Warn("token not deleted", "err", err)
			}
			return
		}
		p.mu.Lock()
		p.online = err == nil
		if err == nil {
			p.last = r.GetLast()
		}
		p.mu.Unlock()
		if err != nil && ctx.Err() == nil {
			p.o.Logger.Warn("report", "err", err)
		}
		wait := min(max(r.GetAgainIn().AsDuration(), 5*time.Second), 5*time.Minute)
		if err != nil {
			wait = retryReport
		}
		next = time.Now().Add(wait)
	}
}

// browser is the path of the browser that is used, "" when there is none.
func (p *Program) browser() string {
	if p.o.Browser != "" {
		return p.o.Browser
	}
	path, _ := launcher.LookPath()
	return path
}
