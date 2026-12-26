package app

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/riverqueue/river"

	"github.com/1xxn/getafjob/internal/application"
	"github.com/1xxn/getafjob/internal/notify"
	"github.com/1xxn/getafjob/internal/operator"
	"github.com/1xxn/getafjob/internal/platform/blob"
	"github.com/1xxn/getafjob/internal/platform/config"
	"github.com/1xxn/getafjob/internal/platform/crypto"
	"github.com/1xxn/getafjob/internal/platform/mail"
	"github.com/1xxn/getafjob/internal/platform/queue"
	"github.com/1xxn/getafjob/internal/privacy"
	"github.com/1xxn/getafjob/internal/support"
	supportstore "github.com/1xxn/getafjob/internal/support/adapters/pgstore"
	supportseal "github.com/1xxn/getafjob/internal/support/adapters/seal"
	"github.com/1xxn/getafjob/internal/tracking"
)

// newSupport builds the support of a role; o holds the parts only this role has. files may be nil: then nothing is
// attached and no mail comes in.
func newSupport(pool *pgxpool.Pool, env *crypto.Envelope, cfg config.Config, ops *operator.Service, files blob.Store, o support.Options, logger *slog.Logger) *support.Service {
	o.Email, o.From, o.BaseURL, o.Zone, o.Logger = cfg.Operator.Email, cfg.MailFrom, cfg.PublicURL.String(), cfg.TimeZone, logger
	o.Domain, o.Frame = cfg.MailDomain, mailFrame(cfg, ops)
	o.Key = func(ctx context.Context) ([]byte, error) { return env.SystemSecret(ctx, "support", randomKey) }
	c := supportseal.New(env, o.Key)
	if files != nil {
		o.Files = supportseal.NewFiles(blob.NewSealed(files, env), files, c)
	}
	if cfg.SMTPURL != "" {
		if t, err := newSender(cfg, ops); err == nil {
			o.Transport = t
		} else {
			logger.Warn("support sends no mail", "err", err)
		}
	}
	return support.NewService(supportstore.New(pool), c, o)
}

// supportLog writes what operators do into the admin log.
type supportLog struct{ ops *operator.Service }

// Record implements support.Log.
func (l supportLog) Record(ctx context.Context, actor uuid.UUID, code string, subject *uuid.UUID, details map[string]any) error {
	return l.ops.Record(ctx, operator.Entry{Actor: &actor, Code: code, Subject: subject, Details: details})
}

// supportFigures shows the operator what waits for an answer and how long the first one takes.
func supportFigures(ops *operator.Service, help *support.Service) {
	ops.AddAlerts(func(ctx context.Context) ([]operator.Alert, error) {
		r, err := help.Report(ctx)
		if err != nil || r.Open == 0 {
			return nil, err
		}
		a := operator.Alert{Code: "messages_waiting", Severity: operator.Note, Count: r.Open, Since: r.WaitingSince, Href: "/admin/messages"}
		if r.Late > 0 { // longer than a working day
			a.Code, a.Severity, a.Count = "messages_late", operator.Soon, r.Late
		}
		return []operator.Alert{a}, nil
	})
	ops.AddFigures(func(ctx context.Context, from, to time.Time) (map[string]int, error) {
		days, err := help.Days(ctx, from, to)
		if err != nil {
			return nil, err
		}
		for _, d := range days {
			if d.Answered > 0 {
				return map[string]int{operator.FigureFirstAnswer: int(d.Half.Minutes())}, nil
			}
		}
		return nil, nil
	})
}

// supportApps shows support an application the customer released.
type supportApps struct{ apps *application.Service }

// Look implements support.Applications.
func (a supportApps) Look(ctx context.Context, userID, appID uuid.UUID) (support.Application, error) {
	bs, err := a.apps.Briefs(ctx, userID, []uuid.UUID{appID})
	if err != nil {
		return support.Application{}, err
	}
	if len(bs) != 1 {
		return support.Application{}, support.ErrNotFound
	}
	out := support.Application{ID: appID, Company: bs[0].Company, Title: bs[0].Title, State: string(bs[0].State)}
	if out.Reason, err = a.apps.ParkReason(ctx, userID, appID); err != nil {
		return out, err
	}
	ev, err := a.apps.Evidence(ctx, userID, appID)
	if err != nil {
		return out, err
	}
	for _, f := range ev.Fields {
		out.Fields = append(out.Fields, support.Field{Label: f.Label, Value: f.Value, Source: f.Source})
	}
	for _, t := range ev.Timeline {
		step := t.Step
		if t.Kind == "event" {
			step = string(t.ToState)
		}
		out.Steps = append(out.Steps, support.Step{At: t.At, Text: step})
	}
	return out, nil
}

// supportNews reaches people on their devices.
type supportNews struct{ svc *notify.Service }

// Answered implements support.Notifier; the mail with the answer is sent by support itself.
func (n supportNews) Answered(ctx context.Context, userID uuid.UUID, c support.Conversation) error {
	return n.svc.Notify(ctx, notify.Notification{UserID: userID, Event: notify.EventSupport, Key: "support_answered", Params: map[string]any{"number": c.Number},
		URL: "/help/messages/" + c.ID.String(), Priority: notify.PriorityHigh, Tags: []string{"speech_balloon"}, CreatedAt: time.Now()})
}

// Wrote implements support.Notifier.
func (n supportNews) Wrote(ctx context.Context, operator uuid.UUID, c support.Conversation) error {
	return n.svc.Notify(ctx, notify.Notification{UserID: operator, Event: notify.EventNeedsInput, Key: "support_wrote", Params: map[string]any{"number": c.Number},
		URL: "/admin/messages/" + c.ID.String(), Priority: notify.PriorityHigh, Tags: []string{"speech_balloon"}, CreatedAt: time.Now()})
}

// SupportSweepArgs sends answers nobody read, tells operators of new messages and deletes old conversations.
type SupportSweepArgs struct{}

// Kind implements river.JobArgs.
func (SupportSweepArgs) Kind() string { return "support_sweep" }

// InsertOpts implements river.JobArgsWithInsertOpts.
func (SupportSweepArgs) InsertOpts() river.InsertOpts { return mailOpts(1) }

// SupportMailArgs puts a mail to support into its thread.
type SupportMailArgs struct {
	ID uuid.UUID `json:"id"`
}

// Kind implements river.JobArgs.
func (SupportMailArgs) Kind() string { return "support_mail" }

// InsertOpts implements river.JobArgsWithInsertOpts.
func (SupportMailArgs) InsertOpts() river.InsertOpts { return mailOpts(mailTries) }

type supportSweepWorker struct {
	river.WorkerDefaults[SupportSweepArgs]
	svc *support.Service
}

func (w *supportSweepWorker) Timeout(*river.Job[SupportSweepArgs]) time.Duration {
	return 10 * time.Minute
}

func (w *supportSweepWorker) Work(ctx context.Context, _ *river.Job[SupportSweepArgs]) error {
	return w.svc.Sweep(ctx)
}

type supportMailWorker struct {
	river.WorkerDefaults[SupportMailArgs]
	svc *support.Service
}

func (w *supportMailWorker) Timeout(*river.Job[SupportMailArgs]) time.Duration {
	return 2 * time.Minute
}

func (w *supportMailWorker) Work(ctx context.Context, job *river.Job[SupportMailArgs]) error {
	return w.svc.ReadMail(ctx, job.Args.ID)
}

// supportJobs wakes the worker.
type supportJobs struct{ ins *queue.Client }

// Sweep implements support.Jobs.
func (j supportJobs) Sweep(ctx context.Context) error {
	_, err := j.ins.Insert(ctx, SupportSweepArgs{}, nil)
	return err
}

// Read implements support.Jobs.
func (j supportJobs) Read(ctx context.Context, id uuid.UUID) error {
	_, err := j.ins.Insert(ctx, SupportMailArgs{ID: id}, nil)
	return err
}

// post is the receiving end of the mail server: mails to support go there, all others to the applications.
type post struct {
	*tracking.Service
	support *support.Service
}

// Recipient implements smtp.Inbox.
func (p post) Recipient(ctx context.Context, addr string) (tracking.Target, error) {
	switch err := p.support.Owns(ctx, addr); {
	case err == nil:
		return tracking.Target{Support: addr}, nil
	case !errors.Is(err, support.ErrNotFound):
		return tracking.Target{}, err
	}
	return p.Service.Recipient(ctx, addr)
}

// Receive implements smtp.Inbox.
func (p post) Receive(ctx context.Context, t tracking.Target, sender string, auth mail.Auth, raw []byte) error {
	if t.Support != "" {
		return p.support.Receive(ctx, t.Support, sender, auth, raw)
	}
	return p.Service.Receive(ctx, t, sender, auth, raw)
}

// supportExport hands the conversations of a user to the export of their data.
type supportExport struct{ *support.Service }

// Conversations implements privacy.SupportReader.
func (x supportExport) Conversations(ctx context.Context, userID uuid.UUID) ([]privacy.ConversationSummary, map[string][]byte, error) {
	list, err := x.Export(ctx, userID)
	if err != nil {
		return nil, nil, err
	}
	files := map[string][]byte{}
	out := make([]privacy.ConversationSummary, 0, len(list))
	for _, t := range list {
		c := privacy.ConversationSummary{Number: t.Number, Topic: string(t.Topic), OpenedAt: t.OpenedAt}
		for _, m := range t.Messages {
			row := privacy.SupportMessageSummary{From: string(m.Kind), Text: m.Text, Event: m.Code, At: m.At}
			for _, f := range m.Files {
				name := fmt.Sprintf("support_%d_%s_%s", t.Number, f.ID.String()[:8], f.Name)
				files[name] = f.Data
				row.Files = append(row.Files, name)
			}
			c.Messages = append(c.Messages, row)
		}
		out = append(out, c)
	}
	return out, files, nil
}
