package app

import (
	"context"
	"crypto/rand"
	"errors"
	"fmt"
	"log/slog"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/riverqueue/river"
	"github.com/riverqueue/river/rivertype"

	"github.com/1xxn/getafjob/internal/application"
	"github.com/1xxn/getafjob/internal/identity"
	"github.com/1xxn/getafjob/internal/notify"
	"github.com/1xxn/getafjob/internal/platform/blob"
	"github.com/1xxn/getafjob/internal/platform/config"
	"github.com/1xxn/getafjob/internal/platform/crypto"
	"github.com/1xxn/getafjob/internal/platform/db"
	"github.com/1xxn/getafjob/internal/platform/httpx"
	"github.com/1xxn/getafjob/internal/platform/mail"
	"github.com/1xxn/getafjob/internal/platform/queue"
	"github.com/1xxn/getafjob/internal/profile"
	"github.com/1xxn/getafjob/internal/support"
	"github.com/1xxn/getafjob/internal/tracking"
	trackingcrypto "github.com/1xxn/getafjob/internal/tracking/adapters/crypto"
	trackingstore "github.com/1xxn/getafjob/internal/tracking/adapters/pgstore"
	"github.com/1xxn/getafjob/internal/tracking/adapters/smtp"
)

// newTracking builds the mail service of a role; o holds the parts only this role has.
func newTracking(pool *pgxpool.Pool, env *crypto.Envelope, cfg config.Config, o tracking.Options, logger *slog.Logger) *tracking.Service {
	o.Domain, o.Zone, o.Logger = cfg.MailDomain, cfg.TimeZone, logger
	o.Key = func(ctx context.Context) ([]byte, error) {
		return env.SystemSecret(ctx, "mail_reply", func() ([]byte, error) {
			b := make([]byte, 32)
			_, err := rand.Read(b)
			return b, err
		})
	}
	if cfg.MailDomain != "" && cfg.SMTPURL != "" {
		if t, err := mail.New(cfg.SMTPURL.Reveal(), cfg.MailFrom, cfg.EgressProxy); err == nil {
			o.Transport = t
		} else {
			logger.Warn("application addresses are off", "err", err)
		}
	}
	return tracking.NewService(trackingstore.New(pool), trackingcrypto.NewCipher(env), o)
}

// mailMoves lets mails move applications.
type mailMoves struct{ apps *application.Service }

var mailEvents = map[string]application.Event{tracking.StateConfirmed: application.EvConfirm,
	tracking.StateRejected: application.EvReject, tracking.StateInterview: application.EvInterview}

// Move implements tracking.ApplicationUpdater.
func (m mailMoves) Move(ctx context.Context, userID, appID uuid.UUID, to string, byUser bool, mailID uuid.UUID) (string, bool, error) {
	app, err := m.apps.Get(ctx, userID, appID)
	if err != nil {
		return "", false, err
	}
	ev, ok := mailEvents[to]
	if !ok {
		return "", false, fmt.Errorf("no mail leads to %q", to)
	}
	if app.State == application.State(to) {
		return "", false, nil
	}
	actor := application.ActorSystem
	if byUser {
		actor = application.ActorUser
	}
	detail := map[string]any{"via": "mail", "mail": mailID.String()}
	if app.State == application.SubmitUnknown && ev != application.EvConfirm {
		// An answer proves that the application arrived.
		if _, err := m.apps.Fire(ctx, userID, appID, application.EvReconciled, actor, detail); err != nil {
			return "", false, err
		}
	}
	_, err = m.apps.Fire(ctx, userID, appID, ev, actor, detail)
	if errors.Is(err, application.ErrTransition) {
		return "", false, nil // a late confirmation after an interview, say
	}
	return string(app.State), err == nil, err
}

// Restore implements tracking.ApplicationUpdater.
func (m mailMoves) Restore(ctx context.Context, userID, appID uuid.UUID, from, to string) error {
	app, err := m.apps.Get(ctx, userID, appID)
	if err != nil {
		return err
	}
	if string(app.State) != from {
		return tracking.ErrUndone
	}
	// Every state a mail leads to goes back to submitted, and from there on to where it was.
	events := []application.Event{application.EvSubmitted}
	switch application.State(to) {
	case application.Confirmed:
		events = append(events, application.EvConfirm)
	case application.Interview:
		events = append(events, application.EvInterview)
	case application.Offer:
		events = append(events, application.EvOffer)
	case application.Withdrawn:
		events = append(events, application.EvWithdraw)
	case application.Rejected:
		events = append(events, application.EvReject)
	default: // submitted, or not known whether it was: a mail came, so it was
	}
	for _, ev := range events {
		if _, err := m.apps.Fire(ctx, userID, appID, ev, application.ActorUser, map[string]any{"via": "mail", "undo": true}); err != nil {
			return err
		}
	}
	return nil
}

// Withdraw implements tracking.ApplicationUpdater.
func (m mailMoves) Withdraw(ctx context.Context, userID, appID uuid.UUID) error {
	_, err := m.apps.Fire(ctx, userID, appID, application.EvWithdraw, application.ActorUser, map[string]any{"via": "mail"})
	return err
}

// SetInterview implements tracking.ApplicationUpdater.
func (m mailMoves) SetInterview(ctx context.Context, userID, appID uuid.UUID, at time.Time) error {
	n, err := m.apps.GetNotes(ctx, userID, appID)
	if err != nil && !errors.Is(err, application.ErrNotFound) {
		return err
	}
	return m.apps.SaveNotes(ctx, userID, appID, n.Notes, n.SalaryDiscussed, &at, n.FollowUpAt)
}

// mailPeople reads name and address of a user for the mails.
type mailPeople struct {
	ids      *identity.Service
	profiles *profile.Service
}

// Person implements tracking.People.
func (p mailPeople) Person(ctx context.Context, userID uuid.UUID) (tracking.Person, error) {
	u, err := p.ids.UserByID(ctx, userID)
	if err != nil {
		return tracking.Person{}, err
	}
	out := tracking.Person{Name: u.DisplayName, Email: u.Email}
	pr, err := p.profiles.Get(ctx, userID)
	if err != nil && !errors.Is(err, profile.ErrNotFound) {
		return out, err
	}
	if n := strings.TrimSpace(pr.Profile.Personal.FirstName + " " + pr.Profile.Personal.LastName); n != "" {
		out.Name = n
	}
	return out, nil
}

// mailNews tells the user about an invitation or an offer.
type mailNews struct{ n *notifyAppNotifier }

// MailCame implements tracking.Notifier.
func (m mailNews) MailCame(ctx context.Context, userID uuid.UUID, msg tracking.Message) error {
	out := notify.Notification{UserID: userID, Event: notify.EventMail, Key: "mail.open", Params: map[string]any{"subject": msg.Subject},
		URL: "/applications", Priority: notify.PriorityHigh, Tags: []string{"envelope"}, CreatedAt: time.Now()}
	if msg.Application != nil {
		out.Key, out.URL = "mail."+string(msg.Kind), "/applications/"+msg.Application.String()
		out.Params, _ = m.n.params(ctx, userID, *msg.Application)
		out.Key = about(out.Key, out.Params)
	}
	return m.n.svc.Notify(ctx, out)
}

// mailJobs queues the work with mails.
type mailJobs struct{ ins *queue.Client }

// Read implements tracking.Jobs.
func (j mailJobs) Read(ctx context.Context, userID, id uuid.UUID) error {
	_, err := j.ins.Insert(ctx, MailReadArgs{UserID: userID, ID: id}, nil)
	return err
}

// Send implements tracking.Jobs.
func (j mailJobs) Send(ctx context.Context, userID, id uuid.UUID) error {
	_, err := j.ins.Insert(ctx, MailSendArgs{UserID: userID, ID: id}, nil)
	return err
}

// mailTries is how often a mail is tried, over about two days; then the admin page lists it.
const mailTries = 16

func mailOpts(tries int) river.InsertOpts {
	return river.InsertOpts{Queue: queue.Post, MaxAttempts: tries, UniqueOpts: river.UniqueOpts{ByArgs: true,
		ByState: []rivertype.JobState{rivertype.JobStateAvailable, rivertype.JobStatePending, rivertype.JobStateRunning,
			rivertype.JobStateRetryable, rivertype.JobStateScheduled}}}
}

// MailReadArgs reads a mail that came in.
type MailReadArgs struct {
	UserID uuid.UUID `json:"user_id"`
	ID     uuid.UUID `json:"id"`
}

// Kind implements river.JobArgs.
func (MailReadArgs) Kind() string { return "mail_read" }

// InsertOpts implements river.JobArgsWithInsertOpts.
func (MailReadArgs) InsertOpts() river.InsertOpts { return mailOpts(mailTries) }

// MailSendArgs sends a mail on to the user or to a company.
type MailSendArgs struct {
	UserID uuid.UUID `json:"user_id"`
	ID     uuid.UUID `json:"id"`
}

// Kind implements river.JobArgs.
func (MailSendArgs) Kind() string { return "mail_send" }

// InsertOpts implements river.JobArgsWithInsertOpts.
func (MailSendArgs) InsertOpts() river.InsertOpts { return mailOpts(mailTries) }

// MailSweepArgs queues stuck mails again, deletes old originals and sends the follow-ups users let go out by themselves.
type MailSweepArgs struct{}

// Kind implements river.JobArgs.
func (MailSweepArgs) Kind() string { return "mail_sweep" }

// InsertOpts implements river.JobArgsWithInsertOpts.
func (MailSweepArgs) InsertOpts() river.InsertOpts { return mailOpts(1) }

type mailReadWorker struct {
	river.WorkerDefaults[MailReadArgs]
	svc *tracking.Service
}

func (w *mailReadWorker) Timeout(*river.Job[MailReadArgs]) time.Duration { return 2 * time.Minute }

func (w *mailReadWorker) Work(ctx context.Context, job *river.Job[MailReadArgs]) error {
	return w.svc.Read(ctx, job.Args.UserID, job.Args.ID)
}

type mailSendWorker struct {
	river.WorkerDefaults[MailSendArgs]
	svc *tracking.Service
}

func (w *mailSendWorker) Timeout(*river.Job[MailSendArgs]) time.Duration { return 6 * time.Minute }

func (w *mailSendWorker) Work(ctx context.Context, job *river.Job[MailSendArgs]) error {
	err := w.svc.Send(ctx, job.Args.UserID, job.Args.ID)
	if err != nil && job.Attempt >= job.MaxAttempts {
		return errors.Join(err, w.svc.GiveUp(context.WithoutCancel(ctx), job.Args.UserID, job.Args.ID))
	}
	return err
}

type mailSweepWorker struct {
	river.WorkerDefaults[MailSweepArgs]
	svc    *tracking.Service
	logger *slog.Logger
}

func (w *mailSweepWorker) Timeout(*river.Job[MailSweepArgs]) time.Duration { return 10 * time.Minute }

func (w *mailSweepWorker) Work(ctx context.Context, _ *river.Job[MailSweepArgs]) error {
	n, err := w.svc.AutoFollowUps(ctx)
	if n > 0 {
		w.logger.InfoContext(ctx, "follow-ups queued", "count", n)
	}
	return errors.Join(err, w.svc.Sweep(ctx))
}

// codesEvery is how often serve looks for codes that forms wait for.
const codesEvery = 2 * time.Second

// deliverCodes hands codes and links from mails to the waiting runs of this server until ctx ends.
func deliverCodes(ctx context.Context, svc *tracking.Service, runs tracking.Runs, logger *slog.Logger) {
	t := time.NewTicker(codesEvery)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		}
		if n, err := svc.DeliverCodes(ctx, runs); err != nil && ctx.Err() == nil {
			logger.WarnContext(ctx, "codes from mails not delivered", "err", err)
		} else if n > 0 {
			logger.InfoContext(ctx, "codes from mails delivered", "count", n)
		}
	}
}

// mailRole receives the mails for the application addresses. It only checks and stores them; the worker reads them.
func mailRole(ctx context.Context, cfg config.Config, logger *slog.Logger) error {
	if cfg.MailDomain == "" || cfg.BlobURL == "" {
		return errors.New("GETAFJOB_MAIL_DOMAIN and GETAFJOB_BLOB_URL are needed to receive mail")
	}
	pool, err := db.Open(ctx, cfg.DatabaseURL, cfg.DatabasePassword, "getafjob-mail")
	if err != nil {
		return err
	}
	defer pool.Close()
	ring, err := crypto.NewKeyring(cfg.MasterKey, cfg.MasterKeyOld)
	if err != nil {
		return fmt.Errorf("GETAFJOB_MASTER_KEY: %w", err)
	}
	env := crypto.NewEnvelope(ring, pool)
	files, err := blob.Open(cfg.BlobURL, blob.S3Credentials{AccessKey: cfg.BlobAccessKey, SecretKey: cfg.BlobSecretKey})
	if err != nil {
		return err
	}
	inserter, err := queue.NewInserter(pool, logger)
	if err != nil {
		return err
	}
	svc := newTracking(pool, env, cfg, tracking.Options{Files: blob.NewSealed(files, env), Jobs: mailJobs{inserter}}, logger)
	ops := newOperator(cfg, pool, nil)
	inbox := returned{Inbox: post{svc, newSupport(pool, env, cfg, ops, files, support.Options{Jobs: supportJobs{inserter}}, logger)}, from: cfg.MailFrom, ops: ops, logger: logger}
	if cfg.SMTPURL != "" {
		if inbox.sender, err = newSender(cfg, ops); err != nil {
			return err
		}
	}
	srv, err := smtp.New(inbox, smtp.Options{Addr: cfg.MailAddr, Host: cfg.MailHost, Certificate: cfg.MailCertFile, Key: cfg.MailCertPrivate, Logger: logger})
	if err != nil {
		return err
	}
	if cfg.MailCertFile == "" {
		logger.Warn("mails come in without encryption: GETAFJOB_MAIL_TLS_CERT is not set")
	}
	health := httpx.NewHealth(logger)
	health.Add("database", db.Ping(pool))
	health.Add("schema", db.SchemaCurrent(pool))
	ctx, stop := context.WithCancel(ctx)
	defer stop()
	done := make(chan error, 1)
	go func() { done <- srv.Run(ctx); stop() }()
	logger.Info("receiving mail", "addr", cfg.MailAddr, "domain", cfg.MailDomain, "host", cfg.MailHost)
	err = serveHealth(ctx, cfg, health, logger)
	stop()
	return errors.Join(err, <-done)
}

// InboxArgs checks the users' own mailboxes: all of them, or those with a form that waits for a code.
type InboxArgs struct {
	Waiting bool `json:"waiting,omitempty"`
}

// Kind implements river.JobArgs.
func (InboxArgs) Kind() string { return "inbox" }

// InsertOpts: at most one check of each sort runs or waits.
func (InboxArgs) InsertOpts() river.InsertOpts {
	o := mailOpts(1)
	o.Queue = queue.Mail
	return o
}

type inboxWorker struct {
	river.WorkerDefaults[InboxArgs]
	on     func(context.Context) bool // users may connect a mailbox of their own
	svc    *tracking.Service
	logger *slog.Logger
}

// Timeout bounds an inbox checking run.
func (w *inboxWorker) Timeout(*river.Job[InboxArgs]) time.Duration { return 15 * time.Minute }

func (w *inboxWorker) Work(ctx context.Context, job *river.Job[InboxArgs]) error {
	if !w.on(ctx) {
		return nil
	}
	n, err := w.svc.CheckMailboxes(ctx, job.Args.Waiting)
	if n > 0 {
		w.logger.InfoContext(ctx, "mailboxes checked", "count", n)
	}
	return err
}

// adminInbox queues an inbox check run now; the worker runs it.
func adminInbox(ctx context.Context, args []string, env Env) int {
	if len(args) != 0 {
		_, _ = fmt.Fprintln(env.Stderr, "usage: getafjob admin inbox")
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
	ins, err := queue.NewInserter(pool, nil)
	if err != nil {
		_, _ = fmt.Fprintln(env.Stderr, err)
		return ExitError
	}
	if _, err := ins.Insert(ctx, InboxArgs{}, nil); err != nil {
		_, _ = fmt.Fprintln(env.Stderr, err)
		return ExitError
	}
	_, _ = fmt.Fprintln(env.Stdout, "inbox check queued")
	return ExitOK
}
