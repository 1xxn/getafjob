package app

import (
	"cmp"
	"context"
	"fmt"
	"log/slog"
	"strings"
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
	"github.com/1xxn/getafjob/internal/operator"
	"github.com/1xxn/getafjob/internal/platform/config"
	"github.com/1xxn/getafjob/internal/platform/crypto"
	"github.com/1xxn/getafjob/internal/platform/db"
	"github.com/1xxn/getafjob/internal/platform/netguard"
	"github.com/1xxn/getafjob/internal/platform/queue"
	"github.com/1xxn/getafjob/internal/web"
)

func newNotifyService(ctx context.Context, pool *pgxpool.Pool, env *crypto.Envelope, cfg config.Config, ops *operator.Service, logger *slog.Logger) (*notify.Service, pushNotifier, string) {
	notifier, vapidPub := newPushNotifier(ctx, pool, env, cfg, logger)
	nstore := notifystore.New(pool)
	// The ntfy server is the user's choice: public targets only, through the egress proxy when there is one.
	ntfyClient := ntfySwitch{ntfy.NewClientWithHTTP(netguard.NewClient(netguard.ClientOptions{Proxy: cfg.EgressProxy, Timeout: 10 * time.Second})), ops.On(operator.FeatureNtfy)}

	var emailClient notify.EmailClient
	if cfg.SMTPURL != "" {
		if s, err := newSender(cfg, ops); err == nil {
			emailClient = notifymail.NewSender(s)
		} else {
			logger.Warn("invalid SMTP_URL", "err", err)
		}
	}

	webpushClient := notifywebpush.NewNotifier(notifier.push)
	baseURL := cfg.PublicURL.String()
	notifySvc := notify.NewService(nstore, ntfyClient, emailClient, webpushClient, baseURL, logger)
	notifySvc.SetLocation(cfg.TimeZone)
	// Without the secret mails go out without the link; the settings still switch them off.
	if secret, err := env.SystemSecret(ctx, "mail-links", randomKey); err != nil {
		logger.WarnContext(ctx, "mails without a link to switch them off", "err", err)
	} else if box, err := crypto.NewBox(secret, "mail-links"); err == nil {
		notifySvc.WithOffLinks(box)
	}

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
	if n, err = w.svc.SendWelcomes(ctx); err != nil {
		return err
	}
	if n > 0 {
		w.logger.InfoContext(ctx, "mails to new users sent", "count", n)
	}
	if n, err = w.svc.SendWeeklyReports(ctx); n > 0 {
		w.logger.InfoContext(ctx, "weekly reports sent", "count", n)
	}
	return err
}

// notifyAppNotifier adapts notify.Service to application.Notifier.
type notifyAppNotifier struct {
	svc  *notify.Service
	apps *application.Service
	loc  *time.Location // instance time zone for times in texts
	// mayAsk limits how often a question of an application the autopilot chose reaches the user; nil: always.
	mayAsk func(ctx context.Context, userID uuid.UUID) (bool, error)
}

func newNotifyAppNotifier(svc *notify.Service, apps *application.Service, loc *time.Location) *notifyAppNotifier {
	if loc == nil {
		loc = time.UTC
	}
	return &notifyAppNotifier{svc: svc, apps: apps, loc: loc}
}

// params names the application in a notice: company and job title.
func (n *notifyAppNotifier) params(ctx context.Context, userID, appID uuid.UUID) (map[string]any, application.State) {
	bs, err := n.apps.Briefs(ctx, userID, []uuid.UUID{appID})
	if err != nil || len(bs) != 1 {
		return map[string]any{}, ""
	}
	p := named(bs[0].Company, bs[0].Title)
	p["place"] = bs[0].Location
	return p, bs[0].State
}

// named are a company and a title for a sentence; some postings lack one of them.
func named(company, title string) map[string]any {
	company, title = strings.TrimSpace(company), strings.TrimSpace(title)
	return map[string]any{"company": cmp.Or(company, title), "title": cmp.Or(title, company)}
}

// about is the notice key, or the one without names when the application could not be read.
func about(key string, params map[string]any) string {
	if params["title"] == nil || params["title"] == "" {
		return "need.some"
	}
	return key
}

func (n *notifyAppNotifier) HandoffClosing(ctx context.Context, r application.Ref, until time.Time) error {
	params, _ := n.params(ctx, r.UserID, r.ID)
	params["time"] = clock(until, n.loc)
	return n.svc.Notify(ctx, notify.Notification{
		UserID:    r.UserID,
		Event:     notify.EventHandoffClosing,
		Key:       about("handoff_closing", params),
		Params:    params,
		URL:       "/applications/" + r.ID.String(),
		Priority:  notify.PriorityHigh,
		Tags:      []string{"warning", "hourglass"},
		CreatedAt: time.Now(),
	})
}

// clock formats t as a time of day in loc with the zone abbreviation, e.g. "14:30 CET".
func clock(t time.Time, loc *time.Location) string { return t.In(loc).Format("15:04 MST") }

// needKeys are the notices per kind of question; anything else needs a look at the page.
var needKeys = map[string]string{"captcha": "need.captcha", "security_code": "need.code", "session_expired": "need.signin",
	application.QuestionField: "need.answers"}

// mayPush reports whether a form question may reach the user now. Who chose the job themselves waits for it.
func (n *notifyAppNotifier) mayPush(ctx context.Context, userID, appID uuid.UUID) bool {
	if n.mayAsk == nil {
		return true
	}
	if app, err := n.apps.Get(ctx, userID, appID); err != nil || app.Wanted != nil {
		return true
	}
	ok, err := n.mayAsk(ctx, userID)
	return ok || err != nil
}

// YourTurn tells the user what an application needs from them and until when its browser waits.
func (n *notifyAppNotifier) YourTurn(ctx context.Context, userID, appID uuid.UUID) {
	params, state := n.params(ctx, userID, appID)
	key := "need.look"
	if state == application.SubmitUnknown {
		key = "need.unclear"
	} else if qs, err := n.apps.Questions(ctx, userID, appID); err == nil && len(qs) > 0 {
		if k, ok := needKeys[qs[0].Kind]; ok {
			key = k
		}
		if qs[0].Kind == application.QuestionField && !n.mayPush(ctx, userID, appID) {
			return // it waits quietly, another job is taken
		}
		params["n"], params["question"] = len(qs), short(qs[0].Label, 120)
		params["time"] = clock(time.Now().Add(application.HandoffWindow), n.loc)
	}
	_ = n.svc.Notify(ctx, notify.Notification{
		UserID:    userID,
		Event:     notify.EventNeedsInput,
		Key:       about(key, params),
		Params:    params,
		URL:       "/applications/" + appID.String(),
		Priority:  notify.PriorityUrgent,
		Tags:      []string{"question", "robot"},
		CreatedAt: time.Now(),
	})
}

// CheckWaits tells the user that an application stopped at a check for humans while they were away. Its browser is
// closed; all such checks wait for one round.
func (n *notifyAppNotifier) CheckWaits(ctx context.Context, userID, appID uuid.UUID) {
	params, _ := n.params(ctx, userID, appID)
	_ = n.svc.Notify(ctx, notify.Notification{
		UserID:    userID,
		Event:     notify.EventNeedsInput,
		Key:       about("need.check", params),
		Params:    params,
		URL:       "/applications",
		Priority:  notify.PriorityNormal,
		Tags:      []string{"robot"},
		CreatedAt: time.Now(),
	})
}

// ApprovalAsked tells the user that an application is filled out and waits for the approval before the submit.
func (n *notifyAppNotifier) ApprovalAsked(ctx context.Context, userID, appID uuid.UUID) {
	params, _ := n.params(ctx, userID, appID)
	_ = n.svc.Notify(ctx, notify.Notification{
		UserID:    userID,
		Event:     notify.EventApprovalQueued,
		Key:       about("approval", params),
		Params:    params,
		URL:       "/applications/" + appID.String(),
		Priority:  notify.PriorityHigh,
		Tags:      []string{"white_check_mark", "robot"},
		CreatedAt: time.Now(),
	})
}

// short cuts a text of a form page to at most n characters.
func short(s string, n int) string {
	r := []rune(strings.Join(strings.Fields(s), " "))
	if len(r) <= n {
		return string(r)
	}
	return strings.TrimSpace(string(r[:n-1])) + "…"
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
