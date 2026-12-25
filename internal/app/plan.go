package app

import (
	"context"
	"flag"
	"fmt"
	"time"

	"github.com/1xxn/getafjob/internal/application"
	applicationstore "github.com/1xxn/getafjob/internal/application/adapters/pgstore"
	"github.com/1xxn/getafjob/internal/identity"
	"github.com/1xxn/getafjob/internal/identity/adapters/pgstore"
	"github.com/1xxn/getafjob/internal/platform/config"
	"github.com/1xxn/getafjob/internal/platform/db"
)

// adminUserPlan shows or sets how many applications a user may send in 30 days.
func adminUserPlan(ctx context.Context, args []string, env Env) int {
	fs := flag.NewFlagSet("admin user-plan", flag.ContinueOnError)
	fs.SetOutput(env.Stderr)
	email := fs.String("email", "", "e-mail address of the account (required)")
	perMonth := fs.Int("per-month", -1, "applications in 30 days; 0: no limit; left out: only show")
	until := fs.String("until", "", "last day of the plan (YYYY-MM-DD); left out: no end")
	if err := fs.Parse(args); err != nil || *email == "" || fs.NArg() != 0 {
		_, _ = fmt.Fprintln(env.Stderr, "usage: getafjob admin user-plan -email max.mustermann@example.com [-per-month 100 [-until 2027-01-31]]")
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
	apps := application.NewService(applicationstore.New(pool)).WithPlanLimit(planLimit(cfg))
	if *perMonth >= 0 {
		if err := apps.SetPlan(ctx, u.ID, application.Plan{PerMonth: *perMonth, Until: end}); err != nil {
			_, _ = fmt.Fprintln(env.Stderr, "plan not saved:", err)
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
	_, _ = fmt.Fprintf(env.Stdout, "sent in 30 days: %d (%s)\n", use.Month, limit)
	return ExitOK
}
