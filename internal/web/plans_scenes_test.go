package web

import (
	"context"
	"io"
	"log/slog"
	"net/url"
	"time"

	"github.com/google/uuid"

	"github.com/1xxn/getafjob/internal/billing"
	"github.com/1xxn/getafjob/internal/identity"
	"github.com/1xxn/getafjob/internal/legal"
	"github.com/1xxn/getafjob/internal/platform/i18n"
)

// labBilling sells plans to the user of a scene: what they have depends on its name.
type labBilling struct {
	billing.Store
	name string
	now  time.Time
}

func newLabBilling(name string, now time.Time) *billing.Service {
	b := labBilling{name: name, now: now}
	return &billing.Service{Store: b, Gateway: labStripe{lab: b}, Logger: slog.New(slog.NewTextHandler(io.Discard, nil)), Zone: time.Local, Now: func() time.Time { return now },
		Base:      &url.URL{Scheme: "https", Host: "jobs.example.org"},
		Allowance: func(context.Context) (int, int, error) { return 5, 10, nil },
		Usage: func(context.Context, uuid.UUID) (int, int, error) {
			switch name {
			case "week", "pass", "due", "limit":
				return 23, 60, nil
			case "used":
				return 5, 5, nil
			}
			return 2, 10, nil
		}}
}

func (b labBilling) Offers(context.Context) ([]billing.Offer, error) {
	from := b.now.AddDate(-1, 0, 0)
	return []billing.Offer{{Key: billing.Plus, Name: "Plus", Version: 1, PerMonth: 60, PriceCents: 1900, From: from}, {Key: billing.Pro, Name: "Pro", Version: 1, PerMonth: 200, PriceCents: 3900, From: from},
		{Key: billing.Pass, Name: "Plus", Version: 1, PerMonth: 60, PriceCents: 4500, Days: 90, From: from}}, nil
}

func (b labBilling) Subscription(context.Context, uuid.UUID) (billing.Subscription, error) {
	start := b.now.AddDate(0, 0, -9)
	s := billing.Subscription{ID: "sub_1", Plan: billing.Plus, Granted: billing.Plus, GrantedVersion: 1, PriceCents: 1900, Status: billing.SubActive, StartedAt: start, PeriodStart: start, PeriodEnd: start.AddDate(0, 1, 0)}
	switch b.name {
	case "week":
	case "pass":
		s.ID, s.Plan, s.Granted, s.Days, s.PriceCents, s.PeriodEnd = "pi_1", billing.Pass, billing.Pass, 90, 4500, start.AddDate(0, 0, 90)
		s.EndsAt = &s.PeriodEnd
	case "due":
		until := b.now.AddDate(0, 0, 6)
		s.Status, s.GraceUntil = billing.SubPastDue, &until
	default:
		return billing.Subscription{}, billing.ErrNotFound
	}
	return s, nil
}

func (b labBilling) LastOrder(context.Context, uuid.UUID) (billing.Order, error) {
	at := b.now.AddDate(0, 0, -9)
	return billing.Order{SubscriptionID: "sub_1", Country: "DE", CompletedAt: &at}, nil
}

func (b labBilling) Contracts(context.Context, uuid.UUID) ([]billing.Order, error) {
	if b.name != "week" && b.name != "pass" {
		return nil, nil
	}
	return []billing.Order{{Plan: billing.Plus, CompletedAt: &b.now}}, nil
}

func (labBilling) Declarations(context.Context, uuid.UUID) ([]billing.Declaration, error) {
	return nil, nil
}

func (b labBilling) Allowed(context.Context, uuid.UUID, time.Time) (int, *time.Time, error) {
	until := b.now.AddDate(0, 1, 20)
	if b.name == "limit" {
		return 60, &until, nil
	}
	return 0, nil, billing.ErrNotFound
}

func (b labBilling) Coupon(_ context.Context, code string, _ uuid.UUID) (billing.Coupon, bool, error) {
	switch code {
	case "WINTER50":
		return billing.Coupon{Code: code, Percent: 50, Months: 3}, false, nil
	case "FRIENDS":
		return billing.Coupon{Code: code, Months: 2, Plan: billing.Plus}, false, nil
	}
	return billing.Coupon{}, false, billing.ErrNotFound
}

func (b labBilling) CustomerID(context.Context, uuid.UUID) (string, error) {
	if b.name != "week" && b.name != "pass" && b.name != "due" {
		return "", billing.ErrNotFound
	}
	return "cus_1", nil
}

func (b labBilling) Refunds(context.Context, uuid.UUID) ([]billing.Refund, error) {
	return []billing.Refund{{Payment: "pi_old", Cents: 500}}, nil
}

// labStripe is the provider's side of it.
type labStripe struct {
	billing.Gateway
	lab labBilling
}

func (labStripe) Quote(context.Context, billing.Subscription, billing.Offer, time.Time) (int, error) {
	return 1342, nil
}

func (g labStripe) Invoices(context.Context, string, int) ([]billing.Invoice, error) {
	b := g.lab
	out := []billing.Invoice{{ID: "in_2", Number: "GAJ-0002", Cents: 1900, Paid: b.name != "due", CreatedAt: b.now.AddDate(0, 0, -9), URL: "https://example.org/2.pdf"}}
	return append(out, billing.Invoice{ID: "in_1", Number: "GAJ-0001", PaymentIntent: "pi_old", Cents: 1900, Paid: true, CreatedAt: b.now.AddDate(0, -1, -9), URL: "https://example.org/1.pdf"}), nil
}

func (s labIdentity) AcceptedTerms(context.Context, uuid.UUID) ([]identity.AcceptedTerms, error) {
	l := s.user.Locale
	old := identity.AcceptedTerms{At: s.sess.CreatedAt.AddDate(0, -8, 0), Terms: identity.Terms{Version: "2026-03-01", Locale: l, Text: "# 1. " + pick(l, "The service", "Der Dienst") + "\n\n" + pick(l, "An earlier text.", "Ein früherer Text.")}}
	if s.old {
		return []identity.AcceptedTerms{old}, nil
	}
	return []identity.AcceptedTerms{{At: s.sess.CreatedAt, Terms: identity.Terms{Version: legal.Version, Locale: l, Text: legal.Text(i18n.T(l, "legal.terms.title", nil), legal.Terms(l, legal.Facts{Billing: true}))}}, old}, nil
}

func (s labIdentity) WaitingAddress(context.Context, uuid.UUID, time.Time) (identity.AddressChange, error) {
	if !s.old {
		return identity.AddressChange{}, identity.ErrNotFound
	}
	return identity.AddressChange{NewEmail: "max@example.net", ExpiresAt: s.sess.CreatedAt.Add(time.Hour)}, nil
}
