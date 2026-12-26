package billing

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/url"
	"strings"
	"sync"
	"time"

	"github.com/google/uuid"

	"github.com/1xxn/getafjob/internal/legal"
)

// Service sells the plans. A nil Gateway means that the instance sells none.
type Service struct {
	Store   Store
	Gateway Gateway
	Users   Users
	Usage   Usage
	// Allowance is that of the free plan; nil: no limit.
	Allowance Allowance
	Jobs      Jobs
	Mailer    Mailer
	Legal     func(context.Context) legal.Facts // texts in the confirmation of an order
	Base      *url.URL
	Zone      *time.Location
	Logger    *slog.Logger
	Now       func() time.Time

	mu     sync.Mutex // guards offers and read
	offers []Offer
	read   time.Time
}

// Enabled reports whether the instance sells plans.
func (s *Service) Enabled() bool { return s != nil && s.Gateway != nil }

func (s *Service) now() time.Time {
	if s.Now != nil {
		return s.Now()
	}
	return time.Now()
}

func (s *Service) link(path string) string { return s.Base.JoinPath(path).String() } //nolint:gosec // G125: paths in the code

// running returns the user's contract, or ErrNoContract.
func (s *Service) running(ctx context.Context, userID uuid.UUID) (Subscription, error) {
	if !s.Enabled() {
		return Subscription{}, ErrOff
	}
	sub, err := s.Store.Subscription(ctx, userID)
	if errors.Is(err, ErrNotFound) || (err == nil && !sub.Running()) {
		return Subscription{}, ErrNoContract
	}
	return sub, err
}

// Plan returns what the user has and has used.
func (s *Service) Plan(ctx context.Context, userID uuid.UUID) (Plan, error) {
	used, limit, err := s.Usage(ctx, userID)
	if err != nil {
		return Plan{}, err
	}
	if !s.Enabled() {
		return Plan{Used: used, PerMonth: limit}, nil
	}
	p := Plan{Key: Free, Name: "Free", PerMonth: limit, Used: used, Status: StatusFree}
	sub, err := s.running(ctx, userID)
	if errors.Is(err, ErrNoContract) {
		return p, nil
	}
	if err != nil {
		return Plan{}, err
	}
	o, err := s.version(ctx, sub.Granted, sub.GrantedVersion)
	if err != nil {
		return Plan{}, err
	}
	p.Key, p.Name, p.PriceCents, p.Status = o.Key, o.Name, sub.PriceCents, StatusActive
	if sub.Plan != sub.Granted {
		p.Next = sub.Plan
	}
	switch {
	case sub.EndsAt != nil:
		p.Status, p.EndsAt, p.Next = StatusEnding, sub.EndsAt, ""
	case sub.Status == SubPastDue:
		p.Status, p.GraceUntil = StatusPastDue, sub.GraceUntil
	default:
		p.RenewsAt = &sub.PeriodEnd
	}
	last, err := s.Store.LastOrder(ctx, userID)
	if errors.Is(err, ErrNotFound) {
		return p, nil
	}
	if err == nil && last.CompletedAt != nil && last.SubscriptionID == sub.ID {
		if until := withdrawUntil(*last.CompletedAt, s.Zone); s.now().Before(until) {
			p.WithdrawUntil = &until
		}
	}
	return p, err
}

// customer returns the user's account at the provider, making one on the first order.
func (s *Service) customer(ctx context.Context, c Contact) (string, error) {
	id, err := s.Store.CustomerID(ctx, c.UserID)
	if !errors.Is(err, ErrNotFound) {
		return id, err
	}
	if id, err = s.Gateway.Customer(ctx, c); err != nil {
		return "", err
	}
	return id, s.Store.SaveCustomer(ctx, c.UserID, id, s.now())
}

// Checkout stores an order of a user without a contract and returns the page to pay on. The order page has shown price
// and term, the user pressed "order and pay" and asked to start at once.
func (s *Service) Checkout(ctx context.Context, userID uuid.UUID, plan string) (string, error) {
	if !s.Enabled() {
		return "", ErrOff
	}
	o, err := s.Offer(ctx, plan)
	if err != nil {
		return "", err
	}
	if o.PriceCents == 0 {
		return "", ErrNoPlan
	}
	if _, err := s.running(ctx, userID); err == nil {
		return "", ErrSamePlan // a second contract would charge twice; Change is the way
	} else if !errors.Is(err, ErrNoContract) {
		return "", err
	}
	now := s.now()
	if n, err := s.Store.Withdrawals(ctx, userID, now.AddDate(-1, 0, 0)); err != nil {
		return "", err
	} else if n >= maxWithdrawals {
		return "", ErrWithdrawals
	}
	c, err := s.Users.Contact(ctx, userID)
	if err != nil {
		return "", err
	}
	customer, err := s.customer(ctx, c)
	if err != nil {
		return "", err
	}
	// A payment page left open in another tab must not lead to a second contract.
	open, err := s.Store.OpenOrders(ctx, userID, now.Add(-orderTTL))
	if err != nil {
		return "", err
	}
	for _, x := range open {
		if err := s.Gateway.Expire(ctx, x.SessionID); err != nil {
			s.Logger.WarnContext(ctx, "payment page not closed", "order", x.ID, "err", err)
		}
	}
	order, err := s.order(ctx, userID, o, now)
	if err != nil {
		return "", err
	}
	page, err := s.Gateway.Checkout(ctx, CheckoutRequest{CustomerID: customer, Order: order, Offer: o, Locale: c.Locale,
		SuccessURL: s.link("/plan") + "?ordered=1", BackURL: s.link("/plans/" + o.Key)})
	if err != nil {
		return "", err
	}
	return page.URL, s.Store.SetSession(ctx, order.ID, page.ID)
}

func (s *Service) order(ctx context.Context, userID uuid.UUID, o Offer, now time.Time) (Order, error) {
	id, err := uuid.NewV7()
	if err != nil {
		return Order{}, err
	}
	order := Order{ID: id, UserID: userID, Plan: o.Key, Version: o.Version, PriceCents: o.PriceCents, TermsVersion: legal.Version, StartNow: now, CreatedAt: now}
	return order, s.Store.AddOrder(ctx, order)
}

// Refresh asks the provider for the state of the user's open order and contract, so that someone who comes back from
// the payment page sees their plan before the webhook arrives.
func (s *Service) Refresh(ctx context.Context, userID uuid.UUID) error {
	if !s.Enabled() {
		return ErrOff
	}
	open, err := s.Store.OpenOrders(ctx, userID, s.now().Add(-orderTTL))
	if err != nil {
		return err
	}
	for _, o := range open {
		page, err := s.Gateway.Session(ctx, o.SessionID)
		if err != nil {
			return err
		}
		if page.Done && page.SubscriptionID != "" {
			if err := s.Sync(ctx, page.SubscriptionID); err != nil {
				return err
			}
		}
	}
	return nil
}

// Quote says what changing to plan costs right away; at has to come back with the order.
func (s *Service) Quote(ctx context.Context, userID uuid.UUID, plan string) (cents int, at time.Time, err error) {
	sub, o, err := s.change(ctx, userID, plan)
	if err != nil {
		return 0, time.Time{}, err
	}
	at = s.now().Truncate(time.Second)
	if free, err := s.paid(ctx, o, sub); err != nil || free {
		return 0, at, err
	}
	cents, err = s.Gateway.Quote(ctx, sub, o, at)
	return cents, at, err
}

// paid reports whether this period is paid for o already: a smaller plan, or the one the user is just leaving.
func (s *Service) paid(ctx context.Context, o Offer, sub Subscription) (bool, error) {
	have, err := s.version(ctx, sub.Granted, sub.GrantedVersion)
	return o.PerMonth <= have.PerMonth, err
}

func (s *Service) change(ctx context.Context, userID uuid.UUID, plan string) (Subscription, Offer, error) {
	sub, err := s.running(ctx, userID)
	if err != nil {
		return Subscription{}, Offer{}, err
	}
	o, err := s.Offer(ctx, plan)
	if err != nil {
		return Subscription{}, Offer{}, err
	}
	if o.PriceCents == 0 {
		return Subscription{}, Offer{}, ErrNoPlan
	}
	if o.Key == sub.Plan {
		return Subscription{}, Offer{}, ErrSamePlan
	}
	return sub, o, nil
}

// Change moves a running contract to another plan: a larger one at once for the difference shown (quoted at at), a
// smaller one from the next period.
func (s *Service) Change(ctx context.Context, userID uuid.UUID, plan string, at time.Time) error {
	sub, o, err := s.change(ctx, userID, plan)
	if err != nil {
		return err
	}
	now := s.now()
	if at.After(now.Add(time.Minute)) || now.Sub(at) > orderTTL {
		return ErrStale
	}
	order, err := s.order(ctx, userID, o, now)
	if err != nil {
		return err
	}
	if sub.EndsAt != nil { // who changes wants to go on
		if err := s.Gateway.SetEnding(ctx, sub.ID, false); err != nil {
			return err
		}
	}
	charge := &at
	if done, err := s.paid(ctx, o, sub); err != nil {
		return err
	} else if done {
		charge = nil
	}
	if err := s.Gateway.Change(ctx, sub, o, order.ID, charge); err != nil {
		return err
	}
	return s.Sync(ctx, sub.ID)
}

// Portal returns the provider's page for payment methods.
func (s *Service) Portal(ctx context.Context, userID uuid.UUID) (string, error) {
	if !s.Enabled() {
		return "", ErrOff
	}
	id, err := s.Store.CustomerID(ctx, userID)
	if errors.Is(err, ErrNotFound) {
		return "", ErrNoContract
	}
	if err != nil {
		return "", err
	}
	c, err := s.Users.Contact(ctx, userID)
	if err != nil {
		return "", err
	}
	return s.Gateway.Portal(ctx, id, s.link("/plan"), c.Locale)
}

// Invoices lists the user's bills, newest first.
func (s *Service) Invoices(ctx context.Context, userID uuid.UUID) ([]Invoice, error) {
	if !s.Enabled() {
		return nil, nil
	}
	id, err := s.Store.CustomerID(ctx, userID)
	if errors.Is(err, ErrNotFound) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return s.Gateway.Invoices(ctx, id, 24)
}

// Resume takes back a cancellation while the contract still runs.
func (s *Service) Resume(ctx context.Context, userID uuid.UUID) error {
	sub, err := s.running(ctx, userID)
	if err != nil {
		return err
	}
	if sub.EndsAt == nil {
		return nil
	}
	if err := s.Gateway.SetEnding(ctx, sub.ID, false); err != nil {
		return err
	}
	if err := s.Sync(ctx, sub.ID); err != nil {
		return err
	}
	return s.Jobs.QueueMail(ctx, MailJob{Kind: MailResumed, UserID: userID, Ref: sub.EndsAt.Format(time.RFC3339)})
}

// Cancel ends the user's contract with its paid period.
func (s *Service) Cancel(ctx context.Context, userID uuid.UUID) (Declaration, error) {
	return s.declare(ctx, userID, KindCancel)
}

// Withdraw takes the user out of the contract at once; they get back what they paid for the days not used.
func (s *Service) Withdraw(ctx context.Context, userID uuid.UUID) (Declaration, error) {
	return s.declare(ctx, userID, KindWithdraw)
}

func (s *Service) declare(ctx context.Context, userID uuid.UUID, kind string) (Declaration, error) {
	c, err := s.Users.Contact(ctx, userID)
	if err != nil {
		return Declaration{}, err
	}
	return s.Declare(ctx, &userID, kind, Statement{Name: c.Name, Email: c.Email})
}

// Declare takes a cancellation or withdrawal, from the user (userID) or from someone who is not signed in. It is
// stored first and holds from then on. A cancellation for a known contract is carried out at once, because it can be
// taken back. A withdrawal is only carried out at once for the signed-in user; the rest waits for the operator, who
// hears of it by mail. The caller cannot tell from the answer whether an address has a contract.
func (s *Service) Declare(ctx context.Context, userID *uuid.UUID, kind string, st Statement) (Declaration, error) {
	if !s.Enabled() {
		return Declaration{}, ErrOff
	}
	d := Declaration{Kind: kind, UserID: userID, Statement: st, ReceivedAt: s.now()}
	if userID == nil {
		id, ok, err := s.Users.ByEmail(ctx, strings.TrimSpace(st.Email))
		if err != nil {
			return d, err
		}
		if ok {
			if _, err := s.running(ctx, id); err == nil {
				d.UserID = &id
			} else if !errors.Is(err, ErrNoContract) {
				return d, err
			}
		}
	} else if err := s.allowed(ctx, *userID, kind); err != nil {
		return d, err
	}
	var err error
	if d.ID, err = uuid.NewV7(); err != nil {
		return d, err
	}
	if err := s.Store.AddDeclaration(ctx, d); err != nil {
		return d, err
	}
	byOperator := d.UserID == nil || (userID == nil && kind == KindWithdraw)
	if byOperator || st.Reason != "" {
		if err := s.Jobs.QueueMail(ctx, MailJob{Kind: MailOperator, Ref: d.ID.String()}); err != nil {
			return d, err
		}
	}
	switch {
	case byOperator && d.UserID != nil:
		return d, s.Jobs.QueueMail(ctx, MailJob{Kind: MailReceived, UserID: *d.UserID, Ref: d.ID.String()})
	case byOperator:
		return d, nil
	case userID == nil: // through the queue: the time an answer takes must not tell that there is a contract
		return d, s.Jobs.QueueDeclaration(ctx, d.ID)
	}
	done, err := s.CarryOut(ctx, d.ID)
	if err != nil {
		s.Logger.WarnContext(ctx, "declaration not carried out yet", "id", d.ID, "err", err)
		return d, s.Jobs.QueueDeclaration(ctx, d.ID)
	}
	return done, nil
}

// allowed checks a declaration of the signed-in user before it is stored.
func (s *Service) allowed(ctx context.Context, userID uuid.UUID, kind string) error {
	p, err := s.Plan(ctx, userID)
	switch {
	case err != nil:
		return err
	case !p.Paid():
		return ErrNoContract
	case kind == KindWithdraw && p.WithdrawUntil == nil:
		return ErrTooLate
	}
	return nil
}

// CarryOut does what a declaration says and queues its confirmation. It may run again after a failure: every step
// has its effect once.
func (s *Service) CarryOut(ctx context.Context, id uuid.UUID) (Declaration, error) {
	d, err := s.Store.Declaration(ctx, id)
	if err != nil {
		return d, err
	}
	if d.UserID == nil {
		return d, ErrNoContract
	}
	if d.EndsAt == nil {
		sub, err := s.Store.Subscription(ctx, *d.UserID)
		if errors.Is(err, ErrNotFound) {
			return d, ErrNoContract
		}
		if err != nil {
			return d, err
		}
		ends := d.ReceivedAt
		if d.Kind == KindWithdraw {
			d.Refund, err = s.withdraw(ctx, *d.UserID, sub, d.ReceivedAt)
		} else {
			ends, err = s.cancel(ctx, sub, d.ReceivedAt)
		}
		if err != nil {
			return d, err
		}
		if err := s.Store.DeclarationRun(ctx, d.ID, *d.UserID, ends, d.Refund); err != nil {
			return d, err
		}
		d.EndsAt = &ends
	}
	return d, s.Jobs.QueueMail(ctx, MailJob{Kind: d.Kind, UserID: *d.UserID, Ref: d.ID.String()})
}

// Finish is the operator's part of an open declaration: carried out when it belongs to an account, else only closed,
// because the operator dealt with it by hand.
func (s *Service) Finish(ctx context.Context, id uuid.UUID) error {
	d, err := s.Store.Declaration(ctx, id)
	if err != nil {
		return err
	}
	if d.UserID == nil {
		return s.Store.CloseDeclaration(ctx, id, s.now())
	}
	_, err = s.CarryOut(ctx, id)
	return err
}

// cancel ends a contract with its period. While a payment is open there is no paid period to wait for.
func (s *Service) cancel(ctx context.Context, sub Subscription, at time.Time) (time.Time, error) {
	if !sub.Running() {
		return sub.PeriodEnd, nil
	}
	ends := sub.PeriodEnd
	if sub.Status == SubPastDue {
		ends = at
		if err := s.Gateway.End(ctx, sub.ID); err != nil {
			return ends, err
		}
	} else if err := s.Gateway.SetEnding(ctx, sub.ID, true); err != nil {
		return ends, err
	}
	return ends, s.Sync(ctx, sub.ID)
}

// withdraw ends a contract at once and pays back the share of the days not used.
func (s *Service) withdraw(ctx context.Context, userID uuid.UUID, sub Subscription, at time.Time) (int, error) {
	last, err := s.Store.LastOrder(ctx, userID)
	if err != nil {
		return 0, err
	}
	if sub.Running() {
		if err := s.Gateway.End(ctx, sub.ID); err != nil {
			return 0, err
		}
	}
	bills, err := s.Gateway.Invoices(ctx, sub.CustomerID, 24)
	if err != nil {
		return 0, err
	}
	sum := 0
	for _, b := range bills {
		if !b.Paid || b.Cents <= 0 || b.CreatedAt.Before(sub.PeriodStart.Add(-time.Hour)) {
			continue
		}
		from := sub.PeriodStart // the bill of a change covers only the days after it
		if b.CreatedAt.After(from) {
			from = b.CreatedAt
		}
		back := refund(b.Cents, from, sub.PeriodEnd, at)
		if back == 0 {
			continue
		}
		if err := s.Gateway.Refund(ctx, b, back); err != nil {
			return 0, fmt.Errorf("refund: %w", err)
		}
		sum += back
	}
	if err := s.Store.OrderWithdrawn(ctx, last.ID, at); err != nil {
		return 0, err
	}
	return sum, s.Sync(ctx, sub.ID)
}

// Record is everything stored about a user's contracts, for the export of their data.
type Record struct {
	Orders       []RecordOrder       `json:"orders,omitempty"`
	Declarations []RecordDeclaration `json:"declarations,omitempty"`
}

// RecordOrder is an order that became a contract.
type RecordOrder struct {
	Plan         string    `json:"plan"`
	PriceCents   int       `json:"price_cents"`
	TermsVersion string    `json:"terms_version"`
	StartNow     time.Time `json:"asked_to_start_at"`
	Began        time.Time `json:"began_at"`
}

// RecordDeclaration is a cancellation or withdrawal.
type RecordDeclaration struct {
	Kind        string     `json:"kind"`
	Statement   Statement  `json:"statement"`
	ReceivedAt  time.Time  `json:"received_at"`
	EndsAt      *time.Time `json:"ends_at,omitempty"`
	RefundCents int        `json:"refund_cents,omitempty"`
}

// Record returns the user's orders and declarations.
func (s *Service) Record(ctx context.Context, userID uuid.UUID) (Record, error) {
	var r Record
	orders, err := s.Store.Contracts(ctx, userID)
	if err != nil {
		return r, err
	}
	for _, o := range orders {
		r.Orders = append(r.Orders, RecordOrder{Plan: o.Plan, PriceCents: o.PriceCents, TermsVersion: o.TermsVersion, StartNow: o.StartNow, Began: *o.CompletedAt})
	}
	said, err := s.Store.Declarations(ctx, userID)
	for _, d := range said {
		r.Declarations = append(r.Declarations, RecordDeclaration{Kind: d.Kind, Statement: d.Statement, ReceivedAt: d.ReceivedAt, EndsAt: d.EndsAt, RefundCents: d.Refund})
	}
	return r, err
}

// Close ends the contract of an account that is being deleted. Nothing is paid back: the page says so.
func (s *Service) Close(ctx context.Context, userID uuid.UUID) error {
	if !s.Enabled() {
		return nil
	}
	sub, err := s.running(ctx, userID)
	if errors.Is(err, ErrNoContract) {
		return nil
	}
	if err != nil {
		return err
	}
	return s.Gateway.End(ctx, sub.ID)
}

// Numbers are what the operator page and the metrics show.
func (s *Service) Numbers(ctx context.Context) (Numbers, error) {
	n, err := s.Store.Numbers(ctx, s.now().Add(-stuckAfter))
	if err != nil {
		return n, err
	}
	n.Declared, err = s.Store.OpenDeclarations(ctx)
	return n, err
}
