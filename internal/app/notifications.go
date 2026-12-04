package app

import (
	"context"
	"fmt"
	"log/slog"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/riverqueue/river"
	"github.com/riverqueue/river/rivertype"

	"github.com/1xxn/getafjob/internal/application"
	"github.com/1xxn/getafjob/internal/matching"
	"github.com/1xxn/getafjob/internal/notify"
	notifymail "github.com/1xxn/getafjob/internal/notify/adapters/mail"
	"github.com/1xxn/getafjob/internal/notify/adapters/ntfy"
	notifystore "github.com/1xxn/getafjob/internal/notify/adapters/pgstore"
	notifywebpush "github.com/1xxn/getafjob/internal/notify/adapters/webpush"
	"github.com/1xxn/getafjob/internal/platform/config"
	"github.com/1xxn/getafjob/internal/platform/db"
	"github.com/1xxn/getafjob/internal/platform/mail"
	"github.com/1xxn/getafjob/internal/platform/netguard"
	"github.com/1xxn/getafjob/internal/platform/queue"
	"github.com/1xxn/getafjob/internal/web"
)

func newNotifyService(pool *pgxpool.Pool, cfg config.Config, logger *slog.Logger) (*notify.Service, pushNotifier, string) {
	notifier, vapidPub := newPushNotifier(pool, cfg, logger)
	nstore := notifystore.New(pool)
	// The ntfy server is the user's choice: public targets only, through the egress proxy when there is one. ntfy is
	// off unless the operator switches it on (ADR 0034).
	var ntfyClient notify.NtfyClient
	if cfg.NtfyEnabled {
		ntfyClient = ntfy.NewClientWithHTTP(netguard.NewClient(netguard.ClientOptions{Proxy: cfg.EgressProxy, Timeout: 10 * time.Second}))
	}

	var emailClient notify.EmailClient
	if cfg.SMTPURL != "" {
		if s, err := mail.New(cfg.SMTPURL.Reveal(), cfg.MailFrom, cfg.EgressProxy); err == nil {
			emailClient = notifymail.NewSender(s)
		} else {
			logger.Warn("invalid SMTP_URL", "err", err)
		}
	}

	webpushClient := notifywebpush.NewNotifier(notifier.push)
	baseURL := cfg.PublicURL.String()
	notifySvc := notify.NewService(nstore, ntfyClient, emailClient, webpushClient, baseURL, logger)
	notifySvc.SetLocation(cfg.TimeZone)

	return notifySvc, notifier, vapidPub
}

// DailySummaryArgs triggers scheduled delivery of daily application summaries.
type DailySummaryArgs struct{}

// Kind implements river.JobArgs.
func (DailySummaryArgs) Kind() string { return "daily_summary" }

// InsertOpts ensures at most one daily summary check waits or runs.
func (DailySummaryArgs) InsertOpts() river.InsertOpts {
	return river.InsertOpts{
		Queue:       queue.Mail,
		MaxAttempts: 3,
		UniqueOpts: river.UniqueOpts{
			ByArgs: true,
			ByState: []rivertype.JobState{
				rivertype.JobStateAvailable,
				rivertype.JobStatePending,
				rivertype.JobStateRunning,
				rivertype.JobStateRetryable,
				rivertype.JobStateScheduled,
			},
		},
	}
}

type dailySummaryWorker struct {
	river.WorkerDefaults[DailySummaryArgs]
	svc    *notify.Service
	logger *slog.Logger
}

func (w *dailySummaryWorker) Timeout(*river.Job[DailySummaryArgs]) time.Duration {
	return 15 * time.Minute
}

func (w *dailySummaryWorker) Work(ctx context.Context, _ *river.Job[DailySummaryArgs]) error {
	n, err := w.svc.CheckAndSendDailySummaries(ctx)
	if err != nil {
		return err
	}
	if n > 0 {
		w.logger.InfoContext(ctx, "daily summaries delivered", "count", n)
	}
	return nil
}

// notifyAppNotifier adapts notify.Service to application.Notifier.
type notifyAppNotifier struct {
	svc *notify.Service
	loc *time.Location // instance time zone for times in texts
}

func newNotifyAppNotifier(svc *notify.Service, loc *time.Location) *notifyAppNotifier {
	if loc == nil {
		loc = time.UTC
	}
	return &notifyAppNotifier{svc: svc, loc: loc}
}

func (n *notifyAppNotifier) HandoffClosing(ctx context.Context, r application.Ref, until time.Time) error {
	return n.svc.Notify(ctx, notify.Notification{
		UserID:    r.UserID,
		Event:     notify.EventHandoffClosing,
		Key:       "handoff_closing",
		Params:    map[string]any{"time": clock(until, n.loc)},
		URL:       "/?app=" + r.ID.String(),
		Priority:  notify.PriorityHigh,
		Tags:      []string{"warning", "hourglass"},
		CreatedAt: time.Now(),
	})
}

// clock formats t as a time of day in loc with the zone abbreviation, e.g. "14:30 CET".
func clock(t time.Time, loc *time.Location) string { return t.In(loc).Format("15:04 MST") }

func (n *notifyAppNotifier) YourTurn(ctx context.Context, userID, appID uuid.UUID) {
	_ = n.svc.Notify(ctx, notify.Notification{
		UserID:    userID,
		Event:     notify.EventNeedsInput,
		Key:       "your_turn",
		URL:       "/?app=" + appID.String(),
		Priority:  notify.PriorityUrgent,
		Tags:      []string{"question", "robot"},
		CreatedAt: time.Now(),
	})
}

// ApprovalAsked tells the user that an application is filled out and waits for the approval before the submit.
func (n *notifyAppNotifier) ApprovalAsked(ctx context.Context, userID, _ uuid.UUID) {
	_ = n.svc.Notify(ctx, notify.Notification{
		UserID:    userID,
		Event:     notify.EventApprovalQueued,
		Key:       "approval",
		URL:       "/",
		Priority:  notify.PriorityHigh,
		Tags:      []string{"white_check_mark", "robot"},
		CreatedAt: time.Now(),
	})
}

// adminNotifySummary queues a daily summary run now.
func adminNotifySummary(ctx context.Context, args []string, env Env) int {
	if len(args) != 0 {
		_, _ = fmt.Fprintln(env.Stderr, "usage: getafjob admin notify summary")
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
	if _, err := ins.Insert(ctx, DailySummaryArgs{}, nil); err != nil {
		_, _ = fmt.Fprintln(env.Stderr, err)
		return ExitError
	}
	_, _ = fmt.Fprintln(env.Stdout, "daily summary check queued")
	return ExitOK
}

// SearchAlertArgs checks the saved searches with an alert for new jobs (each at most once a day).
type SearchAlertArgs struct{}

// Kind implements river.JobArgs.
func (SearchAlertArgs) Kind() string { return "search_alerts" }

// InsertOpts ensures at most one check waits or runs.
func (SearchAlertArgs) InsertOpts() river.InsertOpts {
	return DailySummaryArgs{}.InsertOpts()
}

type searchAlertWorker struct {
	river.WorkerDefaults[SearchAlertArgs]
	searches *matching.SavedSearchService
	notify   *notify.Service
	logger   *slog.Logger
}

func (w *searchAlertWorker) Timeout(*river.Job[SearchAlertArgs]) time.Duration {
	return 15 * time.Minute
}

func (w *searchAlertWorker) Work(ctx context.Context, _ *river.Job[SearchAlertArgs]) error {
	n, err := w.searches.CheckAlerts(ctx, web.SearchFilter, func(ctx context.Context, a matching.Alert) error {
		return w.notify.Notify(ctx, notify.Notification{UserID: a.Search.UserID, Event: notify.EventSearchAlert,
			Key: "search_alert", Params: map[string]any{"name": a.Search.Name, "count": a.New},
			URL: "/jobs?" + a.Search.Query, Priority: notify.PriorityNormal})
	})
	if n > 0 {
		w.logger.InfoContext(ctx, "search alerts sent", "count", n)
	}
	return err
}

// EmailBundleArgs flushes bundled non-urgent notification emails whose 15-minute window is due (#515).
type EmailBundleArgs struct{}

// Kind implements river.JobArgs.
func (EmailBundleArgs) Kind() string { return "email_bundles" }

// InsertOpts ensures at most one email bundle flush waits or runs.
func (EmailBundleArgs) InsertOpts() river.InsertOpts {
	return DailySummaryArgs{}.InsertOpts()
}

type emailBundleWorker struct {
	river.WorkerDefaults[EmailBundleArgs]
	svc    *notify.Service
	logger *slog.Logger
}

func (w *emailBundleWorker) Timeout(*river.Job[EmailBundleArgs]) time.Duration {
	return 15 * time.Minute
}

func (w *emailBundleWorker) Work(ctx context.Context, _ *river.Job[EmailBundleArgs]) error {
	n, err := w.svc.FlushEmailBundles(ctx)
	if err != nil {
		return err
	}
	if n > 0 {
		w.logger.InfoContext(ctx, "bundled notification emails sent", "count", n)
	}
	return nil
}
