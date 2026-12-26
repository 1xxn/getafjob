package app

import (
	"context"
	"flag"
	"fmt"
	"time"

	"github.com/google/uuid"

	"github.com/1xxn/getafjob/internal/application"
	applicationstore "github.com/1xxn/getafjob/internal/application/adapters/pgstore"
	"github.com/1xxn/getafjob/internal/identity"
	"github.com/1xxn/getafjob/internal/identity/adapters/pgstore"
	"github.com/1xxn/getafjob/internal/operator"
	"github.com/1xxn/getafjob/internal/platform/config"
	"github.com/1xxn/getafjob/internal/platform/db"
)

// adminUserPlan shows or sets how many applications a user may send in 30 days, and whether anything goes out for them.
func adminUserPlan(ctx context.Context, args []string, env Env) int {
	fs := flag.NewFlagSet("admin user-plan", flag.ContinueOnError)
	fs.SetOutput(env.Stderr)
	email := fs.String("email", "", "e-mail address of the account (required)")
	perMonth := fs.Int("per-month", -1, "applications in 30 days; 0: no limit; left out: only show")
	reason := fs.String("reason", "", "why, for the operator log (required with -per-month)")
	sending := fs.String("sending", "", "off: nothing goes out for the account (its contract does not allow it), on: again; left out: as it is")
	until := fs.String("until", "", "last day of the plan (YYYY-MM-DD); left out: no end")
	if err := fs.Parse(args); err != nil || *email == "" || *perMonth >= 0 && *reason == "" || fs.NArg() != 0 || *sending != "" && *sending != "on" && *sending != "off" {
		_, _ = fmt.Fprintln(env.Stderr, "usage: getafjob admin user-plan -email max.mustermann@example.com [-per-month 100 -reason \"beta tester\" [-until 2027-01-31]] [-sending on|off]")
		return ExitUsage
	}
	cfg, err := config.Load(env.Config)
	if err != nil {
		_, _ = fmt.Fprintf(env.Stderr, "configuration error:\n%v\n", err)
		return ExitUsage
	}
	var end *time.Time
	if *until != "" {
		d, err := time.ParseInLocation(time.DateOnly, *until, cfg.TimeZone)
		if err != nil {
			_, _ = fmt.Fprintln(env.Stderr, "-until must be YYYY-MM-DD")
			return ExitUsage
		}
		d = d.AddDate(0, 0, 1)
		end = &d
	}
	pool, err := db.Open(ctx, cfg.DatabaseURL, cfg.DatabasePassword, "getafjob-admin")
	if err != nil {
		_, _ = fmt.Fprintln(env.Stderr, err)
		return ExitError
	}
	defer pool.Close()
	u, err := identity.NewService(pgstore.New(pool), nil, cfg.PublicURL).UserByEmail(ctx, *email)
	if err != nil {
		_, _ = fmt.Fprintln(env.Stderr, "no account with this address")
		return ExitError
	}
	ops := newOperator(cfg, pool, nil)
	apps := application.NewService(applicationstore.New(pool)).WithPlanLimit(allowance(ops))
	if *perMonth >= 0 {
		if err := ops.Give(ctx, uuid.Nil, u.ID, operator.Gift{PerMonth: *perMonth, Reason: *reason, Until: end}); err != nil {
			_, _ = fmt.Fprintln(env.Stderr, "plan not saved:", err)
			return ExitError
		}
	}
	if *sending != "" {
		if err := apps.StopSending(ctx, u.ID, *sending == "off"); err != nil {
			_, _ = fmt.Fprintln(env.Stderr, "not changed:", err)
			return ExitError
		}
	}
	use, err := apps.Usage(ctx, u.ID)
	if err != nil {
		_, _ = fmt.Fprintln(env.Stderr, err)
		return ExitError
	}
	limit := "no limit"
	if use.PerMonth > 0 {
		limit = fmt.Sprintf("of %d", use.PerMonth)
	}
	_, _ = fmt.Fprintf(env.Stdout, "sent in 30 days: %d (%s)\n", use.Sent, limit)
	return ExitOK
}
