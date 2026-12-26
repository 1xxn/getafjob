package app

import (
	"context"
	"fmt"
	"strconv"
	"time"

	"github.com/1xxn/getafjob/internal/identity"
	"github.com/1xxn/getafjob/internal/identity/adapters/pgstore"
	"github.com/1xxn/getafjob/internal/platform/config"
	"github.com/1xxn/getafjob/internal/platform/db"
)

// adminWaitlist lists the waiting addresses or invites the oldest: getafjob admin waitlist [invite <n>].
func adminWaitlist(ctx context.Context, args []string, env Env) int {
	n := 0
	switch {
	case len(args) == 0:
	case len(args) == 2 && args[0] == "invite":
		if v, err := strconv.Atoi(args[1]); err == nil {
			n = v
		}
		if n >= 1 {
			break
		}
		fallthrough
	default:
		_, _ = fmt.Fprintln(env.Stderr, "usage: getafjob admin waitlist [invite <count>]")
		return ExitUsage
	}
	cfg, err := config.Load(env.Config)
	if err != nil {
		_, _ = fmt.Fprintf(env.Stderr, "configuration error:\n%v\n", err)
		return ExitUsage
	}
	if n > 0 && cfg.SMTPURL == "" {
		_, _ = fmt.Fprintln(env.Stderr, "invitations from the waitlist go by mail: set GETAFJOB_SMTP_URL")
		return ExitUsage
	}
	pool, err := db.Open(ctx, cfg.DatabaseURL, cfg.DatabasePassword, "getafjob-admin")
	if err != nil {
		_, _ = fmt.Fprintln(env.Stderr, err)
		return ExitError
	}
	defer pool.Close()
	mailer, err := newMailer(cfg, newOperator(cfg, pool, nil))
	if err != nil {
		_, _ = fmt.Fprintln(env.Stderr, err)
		return ExitUsage
	}
	svc := identity.NewService(pgstore.New(pool), mailer, cfg.PublicURL).WithZone(cfg.TimeZone)
	if n > 0 {
		sent, err := svc.InviteWaiting(ctx, n)
		_, _ = fmt.Fprintf(env.Stdout, "%d invited\n", sent)
		if err != nil {
			_, _ = fmt.Fprintln(env.Stderr, err)
			return ExitError
		}
		return ExitOK
	}
	list, err := svc.Waitlist(ctx)
	if err != nil {
		_, _ = fmt.Fprintln(env.Stderr, err)
		return ExitError
	}
	for _, w := range list {
		state := "waiting"
		if w.Invited != nil {
			state = "invited " + w.Invited.In(cfg.TimeZone).Format(time.DateOnly)
		}
		_, _ = fmt.Fprintf(env.Stdout, "%s\t%s\t%s\t%s\n", w.Since.In(cfg.TimeZone).Format(time.DateOnly), w.Locale, state, w.Email)
	}
	return ExitOK
}
