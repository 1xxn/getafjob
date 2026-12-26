package app

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"log/slog"
	"slices"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/1xxn/getafjob/internal/application"
	"github.com/1xxn/getafjob/internal/billing"
	"github.com/1xxn/getafjob/internal/identity"
	"github.com/1xxn/getafjob/internal/identity/adapters/pgstore"
	"github.com/1xxn/getafjob/internal/legal"
	"github.com/1xxn/getafjob/internal/notify"
	"github.com/1xxn/getafjob/internal/operator"
	operatorstore "github.com/1xxn/getafjob/internal/operator/adapters/pgstore"
	"github.com/1xxn/getafjob/internal/platform/buildinfo"
	"github.com/1xxn/getafjob/internal/platform/config"
	"github.com/1xxn/getafjob/internal/platform/crypto"
	"github.com/1xxn/getafjob/internal/platform/db"
)

// firstMonth is the allowance of the first 30 days where the free plan has its usual number.
const firstMonth = 10

// newOperator wires what the console stands on. apps says what is used; nil on the command line.
func newOperator(cfg config.Config, pool *pgxpool.Pool, apps func() *application.Service) *operator.Service {
	d := operator.Settings{SignUp: cfg.SignUp, FreePerMonth: planLimit(cfg), FirstMonth: cfg.FirstMonth, ContractYears: cfg.ContractYears,
		Features: map[string]bool{operator.FeatureExtension: cfg.ExtensionEnabled, operator.FeatureHomeRunner: cfg.HomeRunnerEnabled,
			operator.FeatureNtfy: cfg.NtfyEnabled, operator.FeatureMailbox: cfg.MailboxEnabled, operator.FeatureEasyApply: cfg.EasyApplyEnabled},
		Sources: map[string]bool{},
		// They take applications of several people from one address for fraud (docs/deployment.md).
		Devices: map[string]string{"greenhouse": operator.DevicePreferred, "ashby": operator.DevicePreferred},
		Operator: operator.Texts{Name: cfg.Operator.Name, Address: cfg.Operator.Address, Email: cfg.Operator.Email, Phone: cfg.Operator.Phone,
			Details: cfg.Operator.Details, Processors: cfg.Operator.Processors}}
	if billingOn(cfg) && cfg.PerMonth == 0 && cfg.FirstMonth == 0 {
		d.FirstMonth = firstMonth
	}
	for _, s := range operator.Sources {
		d.Sources[s] = slices.Contains(cfg.PortalSearches, s)
	}
	o := operator.Options{Defaults: d, Stop: func(reason string) string { return string(application.StopOf(reason)) },
		Mail: cfg.SMTPURL != "", Billing: billingOn(cfg), Version: buildinfo.Get().Version, Zone: cfg.TimeZone, Names: settingNames,
		Server: []operator.ServerSetting{
			{Name: config.Prefix + "PUBLIC_URL", Set: cfg.PublicURL != nil}, {Name: config.Prefix + "SMTP_URL", Set: cfg.SMTPURL != ""},
			{Name: config.Prefix + "MAIL_DOMAIN", Set: cfg.MailDomain != ""}, {Name: config.Prefix + "STRIPE_KEY", Set: cfg.StripeKey != ""},
			{Name: config.Prefix + "GOOGLE_CLIENT_ID", Set: cfg.GoogleClientID != ""}, {Name: config.Prefix + "ANTHROPIC_API_KEY", Set: cfg.AnthropicKey != ""},
			{Name: config.Prefix + "RUNNER_SECRET", Set: cfg.RunnerSecret != ""}, {Name: config.Prefix + "EGRESS_PROXY", Set: cfg.EgressProxy != nil},
			{Name: config.Prefix + "CRAWL_INTERVAL", Set: cfg.CrawlInterval > 0}, {Name: config.Prefix + "VAPID_KEY", Set: cfg.VAPIDKey != ""}}}
	if apps != nil {
		o.Use = func(ctx context.Context, userID uuid.UUID) (int, int, error) {
			u, err := apps().Usage(ctx, userID)
			return u.Sent, u.PerMonth, err
		}
	}
	return operator.New(operatorstore.New(pool), o)
}

// currentFacts are what the legal texts depend on, with what the operator changed.
func currentFacts(cfg config.Config, ops *operator.Service) func(context.Context) legal.Facts {
	return func(ctx context.Context) legal.Facts {
		f := legalFacts(cfg)
		x, _ := ops.Settings(ctx) // the last known ones when the database does not answer
		o := x.Operator
		f.Mailbox, f.Computer, f.Years = x.Features[operator.FeatureMailbox], x.Features[operator.FeatureHomeRunner], x.ContractYears
		f.Operator = legal.Operator{Name: o.Name, Email: o.Email, Phone: o.Phone, Address: lines(o.Address), Details: lines(o.Details), Processors: lines(o.Processors)}
		return f
	}
}

// freeNow is the current allowance of the free plan.
func freeNow(ops *operator.Service) billing.Allowance {
	return func(ctx context.Context) (perMonth, first int, err error) {
		x, err := ops.Settings(ctx)
		return x.FreePerMonth, x.FirstMonth, err
	}
}

// ntfySwitch sends to the users' ntfy servers only while the operator allows it.
type ntfySwitch struct {
	notify.NtfyClient
	on func(context.Context) bool
}

func (n ntfySwitch) SendNtfy(ctx context.Context, server, topic, token string, x notify.Notification) error {
	if !n.on(ctx) {
		return nil
	}
	return n.NtfyClient.SendNtfy(ctx, server, topic, token, x)
}

// newIdentityStore keeps accounts and remembers deleted addresses for 30 days under the instance's own secret.
func newIdentityStore(ctx context.Context, pool *pgxpool.Pool, env *crypto.Envelope) (*pgstore.Store, error) {
	key, err := env.SystemSecret(ctx, "deleted-addresses", randomKey)
	if err != nil {
		return nil, err
	}
	return pgstore.New(pool).WithAddressKey(key), nil
}

// deviceRules are the operator's rules which systems get applications from the user's own computer; none while the
// program is switched off.
func deviceRules(ops *operator.Service) func(context.Context) map[string]application.DeviceRule {
	return func(ctx context.Context) map[string]application.DeviceRule {
		c, _ := ops.Settings(ctx) // the last known ones when they cannot be read
		if !c.Features[operator.FeatureHomeRunner] {
			return nil
		}
		out := make(map[string]application.DeviceRule, len(c.Devices))
		for k, v := range c.Devices {
			out[k] = application.DeviceRule(v)
		}
		return out
	}
}

// settingNames are the environment variables behind the settings.
var settingNames = map[string]string{"sign_up": config.Prefix + "SIGNUP", "free_per_month": config.Prefix + "APPLICATIONS_PER_MONTH",
	"first_month": config.Prefix + "APPLICATIONS_FIRST_MONTH", "contract_years": config.Prefix + "CONTRACT_YEARS",
	"feature.extension": config.Prefix + "EXTENSION_ENABLED", "feature.home_runner": config.Prefix + "HOME_RUNNER_ENABLED",
	"feature.ntfy": config.Prefix + "NTFY_ENABLED", "feature.mailbox": config.Prefix + "MAILBOX_ENABLED", "feature.easy_apply": config.Prefix + "EASY_APPLY_ENABLED",
	"source.linkedin": config.Prefix + "PORTAL_SEARCHES", "source.xing": config.Prefix + "PORTAL_SEARCHES", "source.stepstone": config.Prefix + "PORTAL_SEARCHES",
	"operator.name": config.Prefix + "OPERATOR_NAME", "operator.address": config.Prefix + "OPERATOR_ADDRESS", "operator.email": config.Prefix + "OPERATOR_EMAIL",
	"operator.phone": config.Prefix + "OPERATOR_PHONE", "operator.details": config.Prefix + "OPERATOR_DETAILS", "operator.processors": config.Prefix + "OPERATOR_PROCESSORS"}

// adminCommand is a command and what the operator log says about it. Empty: it only reads or prepares something.
type adminCommand struct {
	run     func(ctx context.Context, args []string, env Env) int
	code    string
	changes func(args []string) bool // nil: always
	own     bool                     // writes its entry itself
}

// first reports commands that change something only with one of the words in front.
func first(words ...string) func([]string) bool {
	return func(args []string) bool { return len(args) > 0 && slices.Contains(words, args[0]) }
}

// logged runs a command and writes it to the log when it worked. Whom it was about is looked up before, because the
// account may be gone afterwards.
func (c adminCommand) logged(ctx context.Context, cmd string, args []string, env Env) int {
	if c.code == "" || c.own || c.changes != nil && !c.changes(args) {
		return c.run(ctx, args, env)
	}
	cfg, err := config.Load(env.Config)
	if err != nil || cfg.DatabaseURL == "" {
		return c.run(ctx, args, env) // it says itself what is wrong
	}
	pool, err := db.Open(ctx, cfg.DatabaseURL, cfg.DatabasePassword, "getafjob-admin")
	if err != nil {
		return c.run(ctx, args, env)
	}
	defer pool.Close()
	details := map[string]any{"command": cmd}
	var subject *uuid.UUID
	for i, a := range args {
		name, value, ok := strings.Cut(strings.TrimLeft(a, "-"), "=")
		if !strings.HasPrefix(a, "-") {
			if i == 0 {
				details["do"] = a
			}
			continue
		}
		if !ok && i+1 < len(args) && !strings.HasPrefix(args[i+1], "-") {
			value = args[i+1]
		}
		switch name {
		case "email":
			if u, err := identity.NewService(pgstore.New(pool), nil, cfg.PublicURL).UserByEmail(ctx, value); err == nil {
				subject = &u.ID
			}
		case "out", "message": // a path on the server and a text for visitors
		default:
			details[name] = value
		}
	}
	if code := c.run(ctx, args, env); code != ExitOK {
		return code
	}
	if err := newOperator(cfg, pool, nil).Record(ctx, operator.Entry{Source: operator.FromCommand, Code: c.code,
		Subject: subject, Details: details}); err != nil {
		_, _ = fmt.Fprintln(env.Stderr, "done, but not written to the operator log:", err)
		return ExitError
	}
	return ExitOK
}

// adminResetPasskeys lets an operator who lost their passkeys set up a new one.
func adminResetPasskeys(ctx context.Context, args []string, env Env) int {
	fs := flag.NewFlagSet("admin reset-passkeys", flag.ContinueOnError)
	fs.SetOutput(env.Stderr)
	email := fs.String("email", "", "e-mail address of the account (required)")
	if err := fs.Parse(args); err != nil || *email == "" || fs.NArg() != 0 {
		_, _ = fmt.Fprintln(env.Stderr, "usage: getafjob admin reset-passkeys -email max.mustermann@example.com")
		return ExitUsage
	}
	cfg, err := config.Load(env.Config)
	if err != nil {
		_, _ = fmt.Fprintf(env.Stderr, "configuration error:\n%v\n", err)
		return ExitUsage
	}
	pool, err := db.Open(ctx, cfg.DatabaseURL, cfg.DatabasePassword, "getafjob-admin")
	if err != nil {
		_, _ = fmt.Fprintln(env.Stderr, err)
		return ExitError
	}
	defer pool.Close()
	_, n, err := identity.NewService(pgstore.New(pool), nil, cfg.PublicURL).ResetPasskeys(ctx, *email)
	switch {
	case errors.Is(err, identity.ErrNotFound):
		_, _ = fmt.Fprintln(env.Stderr, "no account with this address")
		return ExitError
	case err != nil:
		_, _ = fmt.Fprintln(env.Stderr, "reset failed:", err)
		return ExitError
	}
	_, _ = fmt.Fprintf(env.Stdout, "%d passkeys removed, all sessions ended; the next sign-in goes by mail\n", n)
	return ExitOK
}

// flushCounts writes what serve counts once a minute, and what is left when it stops.
func flushCounts(ctx context.Context, ops *operator.Service, logger *slog.Logger) {
	t := time.NewTicker(time.Minute)
	defer t.Stop()
	for last := false; !last; {
		select {
		case <-ctx.Done():
			last = true
		case <-t.C:
		}
		if err := ops.FlushCounts(context.WithoutCancel(ctx)); err != nil {
			logger.WarnContext(ctx, "visits not written", "err", err)
		}
	}
}
