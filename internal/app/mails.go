package app

import (
	"context"
	"log/slog"
	"strings"

	"github.com/google/uuid"

	"github.com/1xxn/getafjob/internal/gateway"
	"github.com/1xxn/getafjob/internal/operator"
	"github.com/1xxn/getafjob/internal/platform/config"
	"github.com/1xxn/getafjob/internal/platform/mail"
	"github.com/1xxn/getafjob/internal/privacy"
	"github.com/1xxn/getafjob/internal/tracking"
	"github.com/1xxn/getafjob/internal/tracking/adapters/smtp"
)

// newSender delivers mails to people and tells the operator's mail log how each went. The log never holds up a mail.
func newSender(cfg config.Config, ops *operator.Service) (*mail.Sender, error) {
	s, err := mail.New(cfg.SMTPURL.Reveal(), cfg.MailFrom, cfg.EgressProxy)
	if err != nil {
		return nil, err
	}
	s.Frame = mailFrame(cfg, ops)
	s.Sent = func(ctx context.Context, m mail.Message, err error) {
		if lerr := ops.MailDone(context.WithoutCancel(ctx), m.Kind, m.To, m.ID, err); lerr != nil {
			slog.WarnContext(ctx, "mail not logged", "kind", m.Kind, "err", lerr)
		}
	}
	return s, nil
}

// mailFrame names the service and its operator in every mail to a person.
func mailFrame(cfg config.Config, ops *operator.Service) func(context.Context) mail.Frame {
	facts := currentFacts(cfg, ops)
	return func(ctx context.Context) mail.Frame {
		f := mail.Frame{}
		if cfg.PublicURL != nil {
			f.Base = strings.TrimRight(cfg.PublicURL.String(), "/")
		}
		if o := facts(ctx).Operator; o.Known() {
			f.Operator = append([]string{o.Name}, o.Address...)
		}
		return f
	}
}

// runnerSeen writes down that a runner is there.
func runnerSeen(ops *operator.Service, logger *slog.Logger) func(context.Context, gateway.RunnerSeen) {
	return func(ctx context.Context, r gateway.RunnerSeen) {
		kind := "server"
		if r.Home {
			kind = "home"
		}
		if err := ops.Sign(ctx, operator.RunnerSign{ID: r.ID, Kind: kind, Version: r.Version, Places: r.Places}); err != nil {
			logger.WarnContext(ctx, "runner not written down", "err", err)
		}
	}
}

// returned takes what comes back to the sender address of the service: a bounce marks its mail in the log, a person
// who answered is passed on to the operator.
type returned struct {
	smtp.Inbox
	from   string
	ops    *operator.Service
	sender *mail.Sender // nil: cannot pass anything on
	logger *slog.Logger
}

func (r returned) Recipient(ctx context.Context, addr string) (tracking.Target, error) {
	if strings.EqualFold(strings.Trim(addr, "<>"), r.from) {
		return tracking.Target{Returned: true}, nil
	}
	return r.Inbox.Recipient(ctx, addr)
}

func (r returned) Receive(ctx context.Context, t tracking.Target, sender string, auth mail.Auth, raw []byte) error {
	if !t.Returned {
		return r.Inbox.Receive(ctx, t, sender, auth, raw)
	}
	if id, status, ok := mail.Bounce(raw); ok {
		ours, err := r.ops.Bounced(ctx, id, status)
		r.logger.InfoContext(ctx, "mail came back", "status", status, "known", ours)
		return err
	}
	x, err := r.ops.Settings(ctx)
	if err != nil || sender == "" || r.sender == nil || x.Operator.Email == "" || strings.EqualFold(x.Operator.Email, r.from) || auth.Spam() {
		return nil //nolint:nilerr // an automatic answer or spam, or nobody to pass it on to
	}
	out, err := mail.Forward(raw, r.from, "via getafjob")
	if err != nil {
		return nil //nolint:nilerr // not a mail that can be passed on, or one that was already
	}
	return r.sender.Deliver(ctx, r.from, x.Operator.Email, out)
}

// mailLog hands the mails that went to a user to the data export.
func mailLog(ops *operator.Service) func(context.Context, uuid.UUID) ([]privacy.MailLogSummary, error) {
	return func(ctx context.Context, userID uuid.UUID) (out []privacy.MailLogSummary, err error) {
		for f := (operator.MailFilter{UserID: &userID, Limit: 100}); ; {
			list, next, err := ops.Mails(ctx, f)
			if err != nil {
				return nil, err
			}
			for _, m := range list {
				out = append(out, privacy.MailLogSummary{Kind: m.Kind, At: m.At, Result: m.Result})
			}
			if f.Cursor = next; next == "" {
				return out, nil
			}
		}
	}
}
