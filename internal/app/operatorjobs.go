package app

import (
	"context"
	"errors"
	"log/slog"
	"net/url"
	"strings"
	"time"

	"github.com/riverqueue/river"

	"github.com/1xxn/getafjob/internal/notify"
	notifywebpush "github.com/1xxn/getafjob/internal/notify/adapters/webpush"
	"github.com/1xxn/getafjob/internal/operator"
	"github.com/1xxn/getafjob/internal/platform/config"
	"github.com/1xxn/getafjob/internal/platform/i18n"
	"github.com/1xxn/getafjob/internal/platform/mail"
	"github.com/1xxn/getafjob/internal/platform/queue"
)

// FiguresArgs counts the figures of the day and finds the customers who need help.
type FiguresArgs struct{}

// AlertArgs tells the owners what is urgent, once a day for each cause.
type AlertArgs struct{}

// AnnounceArgs sends the next mails of an announcement.
type AnnounceArgs struct{}

// Kind implements river.JobArgs.
func (FiguresArgs) Kind() string { return "figures" }

// Kind implements river.JobArgs.
func (AlertArgs) Kind() string { return "operator_alert" }

// Kind implements river.JobArgs.
func (AnnounceArgs) Kind() string { return "announce" }

// InsertOpts implements river.JobArgsWithInsertOpts.
func (FiguresArgs) InsertOpts() river.InsertOpts { return once(river.QueueDefault) }

// InsertOpts implements river.JobArgsWithInsertOpts.
func (AlertArgs) InsertOpts() river.InsertOpts { return once(river.QueueDefault) }

// InsertOpts implements river.JobArgsWithInsertOpts.
func (AnnounceArgs) InsertOpts() river.InsertOpts { return once(queue.Mail) }

// once is for work that comes again soon anyway: one waits or runs, and none is tried again.
func once(q string) river.InsertOpts {
	o := openOnce(q)
	o.MaxAttempts = 1
	return o
}

// operatorPeriodic is the regular work for the operator.
func operatorPeriodic(start *river.PeriodicJobOpts) []*river.PeriodicJob {
	return []*river.PeriodicJob{
		river.NewPeriodicJob(river.PeriodicInterval(5*time.Minute), func() (river.JobArgs, *river.InsertOpts) { return FiguresArgs{}, nil }, start),
		river.NewPeriodicJob(river.PeriodicInterval(5*time.Minute), func() (river.JobArgs, *river.InsertOpts) { return AlertArgs{}, nil }, nil),
		river.NewPeriodicJob(river.PeriodicInterval(time.Minute), func() (river.JobArgs, *river.InsertOpts) { return AnnounceArgs{}, nil }, nil),
	}
}

type figuresWorker struct {
	river.WorkerDefaults[FiguresArgs]
	ops *operator.Service
}

// Timeout leaves the first run time to count every day there was.
func (w *figuresWorker) Timeout(*river.Job[FiguresArgs]) time.Duration { return 30 * time.Minute }

func (w *figuresWorker) Work(ctx context.Context, _ *river.Job[FiguresArgs]) error {
	return w.ops.CountDays(ctx)
}

// personMailer sends mails to people; nil when no mail server is configured.
type personMailer interface {
	Notice(ctx context.Context, to string, n mail.Notice) error
}

type alertWorker struct {
	river.WorkerDefaults[AlertArgs]
	ops  *operator.Service
	mail personMailer
	push func(ctx context.Context, o operator.Owner, title, body, link string) error
	base *url.URL
}

func (w *alertWorker) Work(ctx context.Context, _ *river.Job[AlertArgs]) error {
	return w.ops.TellUrgent(ctx, w.tell)
}

// tell reaches every owner by mail and push. It worked when one of them got it: the others are not told again at the
// price of telling that one twice.
func (w *alertWorker) tell(ctx context.Context, list []operator.Alert) error {
	owners, err := w.ops.Owners(ctx)
	if err != nil {
		return err
	}
	var errs []error
	reached := false
	link := w.base.JoinPath("/admin").String()
	for _, o := range owners {
		l := i18n.Parse(o.Locale)
		var titles, texts []string
		for _, a := range list {
			p := map[string]any{"n": a.Count, "subject": a.Subject}
			title := i18n.T(l, "admin.alert."+a.Code+".title", p)
			titles, texts = append(titles, title), append(texts, title+"\n"+i18n.T(l, "admin.alert."+a.Code+".text", p))
		}
		if w.mail != nil {
			err := w.mail.Notice(ctx, o.Email, mail.Notice{Kind: "operator_alert", Locale: l, Subject: i18n.T(l, "mail.operator.subject", map[string]any{"what": titles[0]}),
				Text:   i18n.T(l, "mail.operator.body", map[string]any{"list": strings.Join(texts, "\n\n"), "link": link}),
				Button: i18n.T(l, "mail.operator.button", nil), Reason: i18n.T(l, "mail.operator.reason", nil)})
			errs, reached = append(errs, err), reached || err == nil
		}
		if err := w.push(ctx, o, titles[0], strings.Join(titles[1:], "\n"), link); err != nil {
			errs = append(errs, err)
		} else {
			reached = reached || w.mail == nil
		}
	}
	if reached || len(owners) == 0 {
		return nil
	}
	return errors.Join(errs...)
}

// announceBatch is how many mails of an announcement go out a minute: slow enough for a small mail server and for
// stopping one that turns out to be wrong.
const announceBatch = 30

type announceWorker struct {
	river.WorkerDefaults[AnnounceArgs]
	ops    *operator.Service
	mail   personMailer
	off    *notify.Service // links that switch news off
	base   *url.URL
	zone   *time.Location
	logger *slog.Logger
}

// Timeout is that of a slow mail server for a whole batch.
func (w *announceWorker) Timeout(*river.Job[AnnounceArgs]) time.Duration { return 20 * time.Minute }

func (w *announceWorker) Work(ctx context.Context, _ *river.Job[AnnounceArgs]) error {
	if w.mail == nil {
		return nil
	}
	_, err := w.ops.SendAnnouncements(ctx, announceBatch, func(ctx context.Context, m operator.AnnouncementMail) error {
		err := w.mail.Notice(ctx, m.Email, w.notice(m))
		if err != nil {
			w.logger.WarnContext(ctx, "announcement not sent", "announcement", m.ID, "err", err)
		}
		return err
	})
	return err
}

func (w *announceWorker) notice(m operator.AnnouncementMail) mail.Notice {
	l := i18n.Parse(m.Locale)
	n := mail.Notice{Kind: "announcement", Locale: l, Subject: m.Title, Text: m.Text, Reason: i18n.T(l, "mail.announcement.reason", nil)}
	if m.Kind != operator.KindTerms {
		n.Unsubscribe = w.off.OffURL(m.UserID, notify.EmailKindNews)
		return n
	}
	n.Kind, n.Button = "terms", i18n.T(l, "mail.terms.button", nil)
	n.Text += "\n\n" + i18n.T(l, "mail.terms.effective", map[string]any{"date": i18n.Date(l, m.Effective.In(w.zone))}) + "\n\n" + w.base.JoinPath("/terms").String()
	return n
}

// addOperatorWorkers wires the work for the operator.
func addOperatorWorkers(workers *river.Workers, cfg config.Config, ops *operator.Service, notifySvc *notify.Service, pusher pushNotifier, logger *slog.Logger) error {
	var people personMailer
	if cfg.SMTPURL != "" {
		s, err := newSender(cfg, ops)
		if err != nil {
			return err
		}
		people = s
	}
	push := notifywebpush.NewNotifier(pusher.push)
	river.AddWorker(workers, &figuresWorker{ops: ops})
	river.AddWorker(workers, &alertWorker{ops: ops, mail: people, base: cfg.PublicURL, push: func(ctx context.Context, o operator.Owner, title, body, link string) error {
		return push.SendWebPush(ctx, o.ID, title, body, link)
	}})
	river.AddWorker(workers, &announceWorker{ops: ops, mail: people, off: notifySvc, base: cfg.PublicURL, zone: cfg.TimeZone, logger: logger})
	return nil
}

// jobFailed stores errors of jobs for the console.
func jobFailed(ops *operator.Service, logger *slog.Logger) func(context.Context, string, error) {
	return func(ctx context.Context, kind string, err error) {
		if err := ops.Fail(context.WithoutCancel(ctx), operator.Failure{Kind: operator.FaultJob, Place: kind, Err: err}); err != nil {
			logger.WarnContext(ctx, "error not stored", "err", err)
		}
	}
}
