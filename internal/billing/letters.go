package billing

import (
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/google/uuid"

	"github.com/1xxn/getafjob/internal/legal"
	"github.com/1xxn/getafjob/internal/platform/i18n"
	"github.com/1xxn/getafjob/internal/platform/mail"
)

// Mails about a contract. The kinds of declarations are mails too: their confirmation.
const (
	MailOrdered       = "ordered"
	MailPaymentFailed = "payment_failed"
	MailEnded         = "ended"
	MailResumed       = "resumed"
	MailReceived      = "received" // a withdrawal of someone who was not signed in
	MailOperator      = "operator" // a declaration the operator has to look at
)

// MailJob names a mail; Ref is the order or declaration it is about, or the date in it.
type MailJob struct {
	Kind   string    `json:"kind"`
	UserID uuid.UUID `json:"user_id,omitzero"`
	Ref    string    `json:"ref"`
}

// SendMail writes and sends the mail of a job.
func (s *Service) SendMail(ctx context.Context, j MailJob) error {
	if j.Kind == MailOperator {
		return s.mailOperator(ctx, j)
	}
	c, err := s.Users.Contact(ctx, j.UserID)
	if err != nil {
		return err
	}
	var id uuid.UUID
	params := map[string]any{"name": c.Name}
	path, appendix, key := "/plan", "", "mail.billing."+j.Kind
	switch j.Kind {
	case MailOrdered:
		if id, err = uuid.Parse(j.Ref); err != nil {
			return err
		}
		o, err := s.Store.Order(ctx, id)
		if err != nil || o.MailedAt != nil || o.CompletedAt == nil {
			return err
		}
		offer, err := s.version(ctx, o.Plan, o.Version)
		if err != nil {
			return err
		}
		params["plan"], params["limit"], params["price"] = offer.Name, offer.PerMonth, i18n.Euro(c.Locale, o.PriceCents)
		params["ordered"], params["started"] = s.stamp(c.Locale, o.StartNow), s.stamp(c.Locale, *o.CompletedAt)
		params["until"] = i18n.Date(c.Locale, LastWithdrawalDay(withdrawUntil(*o.CompletedAt, s.Zone)))
		params["withdraw"], params["cancel"] = s.link("/withdraw"), s.link("/cancel")
		if sub, err := s.Store.Subscription(ctx, j.UserID); err == nil && sub.Plan == o.Plan && sub.Granted != o.Plan {
			key = "mail.billing.ordered_later" // a smaller plan, from the next period
			params["from"] = i18n.Date(c.Locale, sub.PeriodEnd.In(s.Zone))
		}
		appendix = legal.Text(i18n.T(c.Locale, "legal.terms.title", nil), legal.Terms(c.Locale, s.Legal(ctx))) + "\n\n" +
			legal.Text(i18n.T(c.Locale, "legal.withdrawal.title", nil), legal.Withdrawal(c.Locale, s.Legal(ctx)))
	case KindCancel, KindWithdraw, MailReceived:
		if id, err = uuid.Parse(j.Ref); err != nil {
			return err
		}
		d, err := s.Store.Declaration(ctx, id)
		if err != nil || d.MailedAt != nil || (d.EndsAt == nil && j.Kind != MailReceived) {
			return err
		}
		params["received"], params["who"] = s.stamp(c.Locale, d.ReceivedAt), d.Statement.Name
		if d.EndsAt != nil {
			params["ends"] = i18n.Date(c.Locale, d.EndsAt.In(s.Zone))
			params["refund"] = i18n.Euro(c.Locale, d.Refund)
		}
		if j.Kind == MailReceived {
			path = "/withdraw"
		}
	case MailPaymentFailed, MailResumed:
		t, err := time.Parse(time.RFC3339, j.Ref)
		if err != nil {
			return err
		}
		params["until"] = i18n.Date(c.Locale, t.In(s.Zone))
	case MailEnded:
		free, err := s.free(ctx)
		if err != nil {
			return err
		}
		params["limit"], path = free.PerMonth, "/plans"
	default:
		return fmt.Errorf("billing: unknown mail %q", j.Kind)
	}
	params["link"] = s.link(path)
	if err := s.Mailer.Send(ctx, c.Email, mail.Notice{Kind: "billing_" + j.Kind, Locale: c.Locale, ReplyTo: s.Legal(ctx).Operator.Email, Subject: i18n.T(c.Locale, key+".subject", params),
		Text: i18n.T(c.Locale, key+".body", params), Button: i18n.T(c.Locale, "mail.billing.button", nil),
		Reason: i18n.T(c.Locale, "mail.billing.reason", nil), Appendix: appendix}); err != nil {
		return err
	}
	switch j.Kind {
	case MailOrdered:
		return s.Store.OrderMailed(ctx, id, s.now())
	case KindCancel, KindWithdraw:
		return s.Store.DeclarationMailed(ctx, id, s.now())
	}
	return nil
}

func (s *Service) stamp(l i18n.Locale, t time.Time) string { return i18n.Stamp(l, t.In(s.Zone)) }

// mailOperator tells the operator about a declaration that needs a person.
func (s *Service) mailOperator(ctx context.Context, j MailJob) error {
	id, err := uuid.Parse(j.Ref)
	if err != nil || s.Legal(ctx).Operator.Email == "" {
		return err
	}
	d, err := s.Store.Declaration(ctx, id)
	if err != nil {
		return err
	}
	l := i18n.Default
	st := d.Statement
	return s.Mailer.Send(ctx, s.Legal(ctx).Operator.Email, mail.Notice{Kind: "billing_operator", Locale: l, ReplyTo: st.Email, Subject: i18n.T(l, "mail.billing.operator.subject", map[string]any{"kind": d.Kind}),
		Text: i18n.T(l, "mail.billing.operator.body", map[string]any{"kind": d.Kind, "received": s.stamp(l, d.ReceivedAt), "name": st.Name,
			"email": st.Email, "contract": dash(st.Contract), "reason": dash(st.Reason), "link": s.link("/admin/business")})})
}

func dash(s string) string {
	if s = strings.TrimSpace(s); s == "" {
		return "-"
	}
	return s
}
