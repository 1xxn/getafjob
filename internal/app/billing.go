package app

import (
	"context"
	"crypto/rand"
	"errors"
	"log/slog"
	"net/http"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/riverqueue/river"
	"github.com/riverqueue/river/rivertype"

	"github.com/1xxn/getafjob/internal/application"
	"github.com/1xxn/getafjob/internal/billing"
	billingstore "github.com/1xxn/getafjob/internal/billing/adapters/pgstore"
	"github.com/1xxn/getafjob/internal/billing/adapters/stripe"
	"github.com/1xxn/getafjob/internal/identity"
	"github.com/1xxn/getafjob/internal/legal"
	"github.com/1xxn/getafjob/internal/operator"
	"github.com/1xxn/getafjob/internal/platform/config"
	"github.com/1xxn/getafjob/internal/platform/crypto"
	"github.com/1xxn/getafjob/internal/platform/mail"
	"github.com/1xxn/getafjob/internal/platform/netguard"
	"github.com/1xxn/getafjob/internal/platform/queue"
)

// billingOn reports whether the instance sells plans.
func billingOn(cfg config.Config) bool { return cfg.StripeKey != "" }

// freePerMonth is the allowance of the free plan until the operator sets another one.
const freePerMonth = 5

// planLimit is how many applications users without a plan of their own may send in 30 days until the operator changes
// it: the free plan where plans are sold, else what the environment says.
func planLimit(cfg config.Config) int {
	if billingOn(cfg) && cfg.PerMonth == 0 {
		return freePerMonth
	}
	return cfg.PerMonth
}

// allowance is that number as the operator set it, asked every time.
func allowance(ops *operator.Service) func(context.Context) (application.Limits, error) {
	return func(ctx context.Context) (application.Limits, error) {
		x, err := ops.Settings(ctx)
		return application.Limits{PerMonth: x.FreePerMonth, FirstMonth: x.FirstMonth}, err
	}
}

// legalFacts are what the legal texts depend on.
func legalFacts(cfg config.Config) legal.Facts {
	o := cfg.Operator
	return legal.Facts{Billing: billingOn(cfg), Model: cfg.AnthropicKey != "", Google: cfg.GoogleClientID != "", Tax: cfg.StripeTaxRate != "" || cfg.StripeAutoTax,
		Inbox: cfg.MailDomain != "", Mailbox: cfg.MailboxEnabled, Computer: cfg.HomeRunnerEnabled,
		Operator: legal.Operator{Name: o.Name, Email: o.Email, Phone: o.Phone, Address: lines(o.Address), Details: lines(o.Details),
			Processors: lines(o.Processors)}}
}

// lines splits a setting at its semicolons.
func lines(s string) []string {
	var out []string
	for l := range strings.SplitSeq(s, ";") {
		if l = strings.TrimSpace(l); l != "" {
			out = append(out, l)
		}
	}
	return out
}

// serviceClient calls a service the operator configured, through the egress proxy. A stand-in in development sits on
// the internal network, which the proxy refuses by design.
func serviceClient(cfg config.Config, scheme string) *http.Client {
	o := netguard.ClientOptions{Proxy: cfg.EgressProxy, Timeout: 20 * time.Second}
	if scheme == "http" { // config allows it on a local instance only
		o.Proxy, o.AllowPrivate = nil, true
	}
	return netguard.NewClient(o)
}

// randomKey makes a secret of the instance.
func randomKey() ([]byte, error) {
	b := make([]byte, crypto.KeySize)
	_, err := rand.Read(b)
	return b, err
}

// noticeMailer sends notices.
type noticeMailer struct{ s *mail.Sender }

func (m noticeMailer) Send(ctx context.Context, to string, l mail.Notice) error {
	return m.s.Notice(ctx, to, l)
}

// newBilling wires the plans. Without a key of the payment provider the service exists, but sells nothing.
func newBilling(ctx context.Context, cfg config.Config, pool *pgxpool.Pool, env *crypto.Envelope, ins *queue.Client,
	ids *identity.Service, apps *application.Service, ops *operator.Service, logger *slog.Logger,
) (*billing.Service, error) {
	secret, err := env.SystemSecret(ctx, "declarations", randomKey)
	if err != nil {
		return nil, err
	}
	box, err := crypto.NewBox(secret, "billing-declaration")
	if err != nil {
		return nil, err
	}
	s := &billing.Service{Allowance: freeNow(ops), Store: billingstore.New(pool, box), Users: billingUsers{ids}, Jobs: billingJobs{ins}, Legal: currentFacts(cfg, ops),
		Base: cfg.PublicURL, Zone: cfg.TimeZone, Logger: logger,
		Years: func(ctx context.Context) (int, error) {
			x, err := ops.Settings(ctx)
			return x.ContractYears, err
		},
		Usage: func(ctx context.Context, userID uuid.UUID) (int, int, error) {
			u, err := apps.Usage(ctx, userID)
			return u.Sent, u.PerMonth, err
		}}
	if !billingOn(cfg) {
		return s, nil
	}
	sender, err := newSender(cfg, ops)
	if err != nil {
		return nil, err
	}
	s.Mailer = noticeMailer{sender}
	s.Gateway = &stripe.Client{HTTP: serviceClient(cfg, cfg.StripeURL.Scheme), Base: cfg.StripeURL.String(), Key: cfg.StripeKey.Reveal(),
		Webhook: cfg.StripeWebhookSecret.Reveal(), TaxRate: cfg.StripeTaxRate, AutoTax: cfg.StripeAutoTax}
	return s, nil
}

// billingUsers finds the accounts contracts belong to.
type billingUsers struct{ ids *identity.Service }

func (u billingUsers) Contact(ctx context.Context, userID uuid.UUID) (billing.Contact, error) {
	x, err := u.ids.UserByID(ctx, userID)
	if errors.Is(err, identity.ErrNotFound) {
		return billing.Contact{}, billing.ErrNotFound
	}
	return billing.Contact{UserID: x.ID, Email: x.Email, Name: x.DisplayName, Locale: x.Locale}, err
}

func (u billingUsers) ByEmail(ctx context.Context, email string) (uuid.UUID, bool, error) {
	x, err := u.ids.UserByEmail(ctx, email)
	if errors.Is(err, identity.ErrNotFound) || errors.Is(err, identity.ErrInvalidEmail) {
		return uuid.Nil, false, nil
	}
	return x.ID, err == nil, err
}

func (u billingUsers) Accepted(ctx context.Context, userID uuid.UUID) ([]billing.Acceptance, error) {
	list, err := u.ids.AcceptedTerms(ctx, userID)
	out := make([]billing.Acceptance, len(list))
	for i, x := range list {
		out[i] = billing.Acceptance{Version: x.Version, At: x.At}
	}
	return out, err
}

// contractKeeper lets the export and the deletion of an account reach its contracts.
type contractKeeper struct{ svc *billing.Service }

func (c contractKeeper) Contracts(ctx context.Context, userID uuid.UUID) (any, error) {
	r, err := c.svc.Record(ctx, userID)
	if err != nil || len(r.Orders)+len(r.Declarations) == 0 {
		return nil, err
	}
	return r, nil
}

func (c contractKeeper) Close(ctx context.Context, userID uuid.UUID) (bool, error) {
	return c.svc.Close(ctx, userID)
}

// BillingEventArgs works off a webhook call of the payment provider.
type BillingEventArgs struct {
	ID string `json:"id"`
}

// BillingMailArgs sends a mail about a contract.
type BillingMailArgs struct {
	Mail billing.MailJob `json:"mail"`
}

// BillingDeclarationArgs carries out a cancellation or withdrawal.
type BillingDeclarationArgs struct {
	ID uuid.UUID `json:"id"`
}

// BillingContactArgs tells the payment provider the new address of a customer.
type BillingContactArgs struct {
	UserID uuid.UUID `json:"user_id"`
}

// BillingSweepArgs catches up on what got lost.
type BillingSweepArgs struct{}

// Kind implements river.JobArgs.
func (BillingEventArgs) Kind() string { return "billing_event" }

// Kind implements river.JobArgs.
func (BillingMailArgs) Kind() string { return "billing_mail" }

// Kind implements river.JobArgs.
func (BillingDeclarationArgs) Kind() string { return "billing_declaration" }

// Kind implements river.JobArgs.
func (BillingContactArgs) Kind() string { return "billing_contact" }

// Kind implements river.JobArgs.
func (BillingSweepArgs) Kind() string { return "billing_sweep" }

// openOnce lets the same job wait or run once.
func openOnce(queueName string) river.InsertOpts {
	return river.InsertOpts{Queue: queueName, MaxAttempts: 12, UniqueOpts: river.UniqueOpts{ByArgs: true, ByState: []rivertype.JobState{
		rivertype.JobStateAvailable, rivertype.JobStatePending, rivertype.JobStateRunning, rivertype.JobStateRetryable, rivertype.JobStateScheduled}}}
}

// InsertOpts implements river.JobArgsWithInsertOpts.
func (BillingEventArgs) InsertOpts() river.InsertOpts { return openOnce(queue.Mail) }

// InsertOpts implements river.JobArgsWithInsertOpts.
func (BillingMailArgs) InsertOpts() river.InsertOpts { return openOnce(queue.Mail) }

// InsertOpts implements river.JobArgsWithInsertOpts.
func (BillingDeclarationArgs) InsertOpts() river.InsertOpts { return openOnce(queue.Mail) }

// InsertOpts implements river.JobArgsWithInsertOpts.
func (BillingContactArgs) InsertOpts() river.InsertOpts { return openOnce(queue.Mail) }

// InsertOpts implements river.JobArgsWithInsertOpts.
func (BillingSweepArgs) InsertOpts() river.InsertOpts { return openOnce(queue.Mail) }

// billingJobs puts work into the queue; inside a worker its own client does the same.
type billingJobs struct{ ins *queue.Client }

func (j billingJobs) add(ctx context.Context, a river.JobArgs) error {
	_, err := j.ins.Insert(context.WithoutCancel(ctx), a, nil)
	return err
}

func (j billingJobs) QueueEvent(ctx context.Context, id string) error {
	return j.add(ctx, BillingEventArgs{ID: id})
}

func (j billingJobs) QueueMail(ctx context.Context, m billing.MailJob) error {
	return j.add(ctx, BillingMailArgs{Mail: m})
}

func (j billingJobs) QueueDeclaration(ctx context.Context, id uuid.UUID) error {
	return j.add(ctx, BillingDeclarationArgs{ID: id})
}

func (j billingJobs) QueuePlan(ctx context.Context, userID uuid.UUID) error {
	return j.add(ctx, PlanArgs{UserID: userID})
}

func (j billingJobs) QueueContact(ctx context.Context, userID uuid.UUID) error {
	return j.add(ctx, BillingContactArgs{UserID: userID})
}

type billingEventWorker struct {
	river.WorkerDefaults[BillingEventArgs]
	svc *billing.Service
}

func (w *billingEventWorker) Work(ctx context.Context, j *river.Job[BillingEventArgs]) error {
	return w.svc.Process(ctx, j.Args.ID)
}

type billingMailWorker struct {
	river.WorkerDefaults[BillingMailArgs]
	svc *billing.Service
}

func (w *billingMailWorker) Work(ctx context.Context, j *river.Job[BillingMailArgs]) error {
	return w.svc.SendMail(ctx, j.Args.Mail)
}

type billingDeclarationWorker struct {
	river.WorkerDefaults[BillingDeclarationArgs]
	svc *billing.Service
}

func (w *billingDeclarationWorker) Work(ctx context.Context, j *river.Job[BillingDeclarationArgs]) error {
	_, err := w.svc.CarryOut(ctx, j.Args.ID)
	return err
}

type billingContactWorker struct {
	river.WorkerDefaults[BillingContactArgs]
	svc *billing.Service
}

func (w *billingContactWorker) Work(ctx context.Context, j *river.Job[BillingContactArgs]) error {
	return w.svc.UpdateContact(ctx, j.Args.UserID)
}

type billingSweepWorker struct {
	river.WorkerDefaults[BillingSweepArgs]
	svc *billing.Service
}

func (w *billingSweepWorker) Timeout(*river.Job[BillingSweepArgs]) time.Duration {
	return 10 * time.Minute
}

func (w *billingSweepWorker) Work(ctx context.Context, _ *river.Job[BillingSweepArgs]) error {
	return w.svc.Sweep(ctx)
}

func addBillingWorkers(workers *river.Workers, svc *billing.Service) {
	river.AddWorker(workers, &billingEventWorker{svc: svc})
	river.AddWorker(workers, &billingMailWorker{svc: svc})
	river.AddWorker(workers, &billingDeclarationWorker{svc: svc})
	river.AddWorker(workers, &billingContactWorker{svc: svc})
	river.AddWorker(workers, &billingSweepWorker{svc: svc})
}
