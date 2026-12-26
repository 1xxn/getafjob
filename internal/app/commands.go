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
	"slices"
	"time"

	"github.com/1xxn/getafjob/internal/operator"
	"github.com/1xxn/getafjob/internal/platform/config"
	"github.com/1xxn/getafjob/internal/platform/webpush"
)

const adminUsage = `Usage:
  getafjob admin <command>

Commands:
  after-restore  hold sending and mark what may have gone out after the backup (deploy/restore.sh runs it)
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
  invite         create a one-time invitation link (admin invite -email … [-role owner] [-send])
  inbox          queue inbox check now (the worker runs it)
  maintenance    maintenance mode: only admins get in, background work stops (admin maintenance on [-message …] | off | status)
  load-test      run concurrent load test against a server (admin load-test [-url ...] [-users 5] [-duration 10s])
  notify         queue daily summary notification (admin notify summary)
  plan           queue planning now (the worker runs it)
  sending        hold all applications back while the site stays open (admin sending hold | release | status)
  status         how the instance does; ends with 1 when something needs you
  sign-out       end all sessions of one account (admin sign-out -email …)
  reset-passkeys  remove all passkeys of an operator who lost them (admin reset-passkeys -email …)
  disable        disable one account and end its sessions (admin disable -email …)
  enable         let a disabled account sign in again (admin enable -email …)
  user-plan      how many applications a user may send in 30 days (admin user-plan -email … [-per-month 100 -reason … [-until …]] [-sending on|off])
  waitlist       list the waitlist or invite the oldest (admin waitlist [invite <count>])
  rotate-master-key  re-wrap all data keys with GETAFJOB_MASTER_KEY (the previous key in GETAFJOB_MASTER_KEY_OLD)
`

// adminCommands are all commands by name.
func adminCommands() map[string]adminCommand {
	return map[string]adminCommand{
		"check-config":      {run: adminCheckConfig},
		"env":               {run: adminEnv},
		"gen-secret":        {run: adminGenSecret},
		"gen-vapid-key":     {run: adminGenVAPID},
		"load-test":         {run: adminLoadTest},
		"demo":              {run: adminDemo}, // only on a local instance
		"user-plan":         {run: adminUserPlan, code: operator.CodeGift, own: true},
		"waitlist":          {run: adminWaitlist, code: "admin.waitlist_invited", changes: first("invite")},
		"invite":            {run: adminInvite, code: "admin.invitation_created"},
		"boards":            {run: adminBoards, code: "admin.boards_imported", changes: first("import")},
		"sign-out":          {run: adminSignOut, code: "admin.signed_out"},
		"disable":           {run: adminDisable("disable"), code: "admin.user_disabled"},
		"enable":            {run: adminDisable("enable"), code: "admin.user_enabled"},
		"reset-passkeys":    {run: adminResetPasskeys, code: "admin.passkeys_reset"},
		"rotate-master-key": {run: adminRotate, code: "admin.key_rotated"},
		"crawl":             {run: adminCrawl, code: "admin.crawl_started"},
		"plan":              {run: adminPlan, code: "admin.job_started"},
		"inbox":             {run: adminInbox, code: "admin.job_started"},
		"notify":            {run: adminNotifySummary, code: "admin.job_started"},
		"cleanup":           {run: adminCleanup, code: "admin.job_started"},
		"after-restore":     {run: adminAfterRestore, code: "admin.restored"},
		"sending":           {run: adminSending, code: "admin.sending_changed", changes: first("hold", "release")},
		"status":            {run: adminStatus},
		"maintenance":       {run: adminMaintenance, code: "admin.maintenance_changed", changes: first("on", "off")},
		"delete-user":       {run: adminDeleteUser, code: "admin.user_deleted"},
		"export-user":       {run: adminExportUser, code: "admin.user_exported"},
	}
}

// admin bundles administrative commands.
func admin(ctx context.Context, args []string, env Env) int {
	cmd, rest, ok := subcommand(args)
	if !ok {
		_, _ = fmt.Fprint(env.Stderr, adminUsage)
		return ExitUsage
	}
	if slices.Contains([]string{"help", "-h", "--help"}, cmd) {
		_, _ = fmt.Fprint(env.Stdout, adminUsage)
		return ExitOK
	}
	c, ok := adminCommands()[cmd]
	if !ok {
		_, _ = fmt.Fprintf(env.Stderr, "unknown admin command %q\n\n%s", cmd, adminUsage)
		return ExitUsage
	}
	return c.logged(ctx, cmd, rest, env)
}

func adminCheckConfig(_ context.Context, _ []string, env Env) int {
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
}

func adminEnv(_ context.Context, _ []string, env Env) int {
	for _, n := range config.Names() {
		_, _ = fmt.Fprintln(env.Stdout, n)
	}
	return ExitOK
}

func adminGenSecret(_ context.Context, _ []string, env Env) int {
	b := make([]byte, 32)
	_, _ = rand.Read(b) // crypto/rand.Read never returns an error (it crashes instead)
	_, _ = fmt.Fprintln(env.Stdout, base64.RawURLEncoding.EncodeToString(b))
	return ExitOK
}

func adminGenVAPID(_ context.Context, _ []string, env Env) int {
	keys, err := webpush.GenerateKeys()
	if err != nil {
		_, _ = fmt.Fprintf(env.Stderr, "generate vapid key: %v\n", err)
		return ExitError
	}
	_, _ = fmt.Fprintf(env.Stdout, "GETAFJOB_VAPID_KEY=%s\n# Public key (for browsers):\n# %s\n", keys.Private, keys.Public)
	return ExitOK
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
