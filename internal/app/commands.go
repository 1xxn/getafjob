package app

import (
	"context"
	"crypto/rand"
	"encoding/base64"
	"flag"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"time"

	"github.com/1xxn/getafjob/internal/platform/config"
	"github.com/1xxn/getafjob/internal/platform/webpush"
)

const adminUsage = `Usage:
  getafjob admin <command>

Commands:
  backup-done    record a finished backup for the system page (admin backup-done -bytes N)
  boards         company boards for the crawler (admin boards import | list)
  check-config   validate the configuration (prints variable names, never values)
  cleanup        run retention and token cleanup now
  crawl          queue a crawl now (the worker runs it)
  delete-user    permanently delete a user account and crypto-shred data key (admin delete-user -email …)
  demo           invented users, profiles and jobs for development (admin demo [-jobs 2000] [-seed 1])
  env            list all configuration variables
  export-user    export all personal data of a user to a ZIP file (admin export-user -email … -out …)
  gen-secret     print 32 random bytes (base64url) for passwords and keys
  gen-vapid-key  print a fresh VAPID P-256 key pair for web push notifications
  invite         create a one-time invitation link (admin invite -email … [-role admin] [-send])
  inbox          queue inbox check now (the worker runs it)
  maintenance    maintenance mode: only admins get in, background work stops (admin maintenance on [-message …] | off | status)
  load-test      run concurrent load test against a server (admin load-test [-url ...] [-users 5] [-duration 10s])
  notify         queue daily summary notification (admin notify summary)
  plan           queue planning now (the worker runs it)
  sign-out       end all sessions of one account (admin sign-out -email …)
  disable        disable one account and end its sessions (admin disable -email …)
  enable         let a disabled account sign in again (admin enable -email …)
  user-plan      how many applications a user may send in 30 days (admin user-plan -email … [-per-month 100 [-until …]])
  waitlist       list the waitlist or invite the oldest (admin waitlist [invite <count>])
  rotate-master-key  re-wrap all data keys with GETAFJOB_MASTER_KEY (the previous key in GETAFJOB_MASTER_KEY_OLD)
`

// admin bundles administrative commands.
func admin(ctx context.Context, args []string, env Env) int {
	cmd, rest, ok := subcommand(args)
	if !ok {
		_, _ = fmt.Fprint(env.Stderr, adminUsage)
		return ExitUsage
	}
	switch cmd {
	case "check-config":
		cfg, err := config.Load(env.Config)
		if err != nil {
			_, _ = fmt.Fprintf(env.Stderr, "configuration error:\n%v\n", err)
			return ExitError
		}
		for _, u := range cfg.Unknown {
			_, _ = fmt.Fprintf(env.Stdout, "warning: unknown variable %s\n", u)
		}
		_, _ = fmt.Fprintln(env.Stdout, "configuration ok")
		return ExitOK
	case "env":
		for _, n := range config.Names() {
			_, _ = fmt.Fprintln(env.Stdout, n)
		}
		return ExitOK
	case "user-plan":
		return adminUserPlan(ctx, rest, env)
	case "waitlist":
		return adminWaitlist(ctx, rest, env)
	case "invite":
		return adminInvite(ctx, rest, env)
	case "boards":
		return adminBoards(ctx, rest, env)
	case "sign-out":
		return adminSignOut(ctx, rest, env)
	case "disable", "enable":
		return adminDisable(ctx, cmd, rest, env)
	case "rotate-master-key":
		return adminRotate(ctx, rest, env)
	case "demo":
		return adminDemo(ctx, rest, env)
	case "crawl":
		return adminCrawl(ctx, rest, env)
	case "plan":
		return adminPlan(ctx, rest, env)
	case "inbox":
		return adminInbox(ctx, rest, env)
	case "maintenance":
		return adminMaintenance(ctx, rest, env)
	case "load-test":
		return adminLoadTest(ctx, rest, env)
	case "notify":
		return adminNotifySummary(ctx, rest, env)
	case "delete-user":
		return adminDeleteUser(ctx, rest, env)
	case "export-user":
		return adminExportUser(ctx, rest, env)
	case "backup-done":
		return adminBackupDone(ctx, rest, env)
	case "cleanup":
		return adminCleanup(ctx, rest, env)
	case "gen-secret":
		b := make([]byte, 32)
		_, _ = rand.Read(b) // crypto/rand.Read never returns an error (it crashes instead)
		_, _ = fmt.Fprintln(env.Stdout, base64.RawURLEncoding.EncodeToString(b))
		return ExitOK
	case "gen-vapid-key":
		keys, err := webpush.GenerateKeys()
		if err != nil {
			_, _ = fmt.Fprintf(env.Stderr, "generate vapid key: %v\n", err)
			return ExitError
		}
		_, _ = fmt.Fprintf(env.Stdout, "GETAFJOB_VAPID_KEY=%s\n# Public key (for browsers):\n# %s\n", keys.Private, keys.Public)
		return ExitOK
	case "help", "-h", "--help":
		_, _ = fmt.Fprint(env.Stdout, adminUsage)
		return ExitOK
	default:
		_, _ = fmt.Fprintf(env.Stderr, "unknown admin command %q\n\n%s", cmd, adminUsage)
		return ExitUsage
	}
}

// healthcheck probes an endpoint in its own container: http(s)://… must answer 2xx, tcp://host:port must
// accept connections. Replaces curl/wget in distroless images.
func healthcheck(ctx context.Context, args []string, env Env) int {
	fs := flag.NewFlagSet("healthcheck", flag.ContinueOnError)
	fs.SetOutput(env.Stderr)
	timeout := fs.Duration("timeout", 3*time.Second, "timeout")
	if err := fs.Parse(args); err != nil || fs.NArg() != 1 {
		_, _ = fmt.Fprintln(env.Stderr, "usage: getafjob healthcheck [-timeout 3s] <http://127.0.0.1:8080/readyz | tcp://127.0.0.1:4750>")
		return ExitUsage
	}
	u, err := url.Parse(fs.Arg(0))
	if err != nil || u.Host == "" {
		_, _ = fmt.Fprintln(env.Stderr, "healthcheck: invalid target")
		return ExitUsage
	}
	ctx, cancel := context.WithTimeout(ctx, *timeout)
	defer cancel()
	switch u.Scheme {
	case "tcp":
		conn, err := (&net.Dialer{}).DialContext(ctx, "tcp", u.Host)
		if err != nil {
			_, _ = fmt.Fprintln(env.Stderr, "healthcheck: unreachable")
			return ExitError
		}
		_ = conn.Close()
		return ExitOK
	case "http", "https":
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, u.String(), nil)
		if err != nil {
			return ExitUsage
		}
		client := &http.Client{CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
		resp, err := client.Do(req)
		if err != nil {
			_, _ = fmt.Fprintln(env.Stderr, "healthcheck: unreachable")
			return ExitError
		}
		defer func() { _ = resp.Body.Close() }()
		_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 64<<10))
		if resp.StatusCode < 200 || resp.StatusCode > 299 {
			_, _ = fmt.Fprintf(env.Stderr, "healthcheck: status %d\n", resp.StatusCode)
			return ExitError
		}
		return ExitOK
	default:
		_, _ = fmt.Fprintln(env.Stderr, "healthcheck: scheme must be http, https or tcp")
		return ExitUsage
	}
}

// subcommand splits args into a subcommand and its arguments; ok is false without one.
func subcommand(args []string) (cmd string, rest []string, ok bool) {
	for i, a := range args {
		return a, args[i+1:], true
	}
	return "", nil, false
}
