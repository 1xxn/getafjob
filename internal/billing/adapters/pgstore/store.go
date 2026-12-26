// Package pgstore implements billing.Store on PostgreSQL. Everything runs as the system role: contracts are written
// by what the payment provider says, never by a user's own transaction.
package pgstore

//go:generate go tool sqlc generate -f ../../../../sqlc.yaml

import (
	"context"
	"encoding/json"
	"errors"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/1xxn/getafjob/internal/billing"
	"github.com/1xxn/getafjob/internal/billing/adapters/pgstore/q"
	"github.com/1xxn/getafjob/internal/platform/crypto"
	"github.com/1xxn/getafjob/internal/platform/db"
)

// Store is the PostgreSQL billing store. box seals what people declared; they may have no account and so no key.
type Store struct {
	pool *pgxpool.Pool
	box  *crypto.Box
}

var _ billing.Store = (*Store)(nil)

// New returns a store.
func New(pool *pgxpool.Pool, box *crypto.Box) *Store { return &Store{pool: pool, box: box} }

func (s *Store) tx(ctx context.Context, fn func(*q.Queries) error) error {
	err := db.InSystemTx(ctx, s.pool, func(tx pgx.Tx) error { return fn(q.New(tx)) })
	if errors.Is(err, pgx.ErrNoRows) {
		return billing.ErrNotFound
	}
	return err
}

// CustomerID returns the user's account at the provider.
func (s *Store) CustomerID(ctx context.Context, userID uuid.UUID) (id string, err error) {
	err = s.tx(ctx, func(qs *q.Queries) error { id, err = qs.CustomerID(ctx, userID); return err })
	return id, err
}

// SaveCustomer stores the user's account at the provider.
func (s *Store) SaveCustomer(ctx context.Context, userID uuid.UUID, customerID string, at time.Time) error {
	return s.tx(ctx, func(qs *q.Queries) error {
		return qs.SaveCustomer(ctx, q.SaveCustomerParams{UserID: userID, CustomerID: customerID, CreatedAt: at})
	})
}

// UserByCustomer finds the user of an account at the provider.
func (s *Store) UserByCustomer(ctx context.Context, customerID string) (id uuid.UUID, err error) {
	err = s.tx(ctx, func(qs *q.Queries) error { id, err = qs.UserByCustomer(ctx, customerID); return err })
	return id, err
}

// Offers returns all versions of the plans.
func (s *Store) Offers(ctx context.Context) (out []billing.Offer, err error) {
	err = s.tx(ctx, func(qs *q.Queries) error {
		rows, err := qs.Offers(ctx)
		for _, r := range rows {
			out = append(out, offer(r))
		}
		return err
	})
	return out, err
}

func offer(r q.Plan) billing.Offer {
	return billing.Offer{Key: r.Key, Name: r.Name, Version: int(r.Version), PerMonth: int(r.PerMonth), PriceCents: int(r.PriceCents), Days: int(r.Days),
		From: r.ValidFrom, Until: r.ValidUntil}
}

// AddOrder stores an order.
func (s *Store) AddOrder(ctx context.Context, o billing.Order) error {
	return s.tx(ctx, func(qs *q.Queries) error {
		return qs.AddOrder(ctx, q.AddOrderParams{ID: o.ID, UserID: o.UserID, Plan: o.Plan, PriceCents: int32(o.PriceCents), //nolint:gosec // a price in the code
			TermsVersion: o.TermsVersion, StartNowAt: o.StartNow, CreatedAt: o.CreatedAt, PlanVersion: int32(o.Version), //nolint:gosec // small
			Country: filled(o.Country), Coupon: o.Coupon, Percent: int32(o.Percent), Months: int32(o.Months)}) //nolint:gosec // checked
	})
}

// SetSession stores the payment page of an order.
func (s *Store) SetSession(ctx context.Context, orderID uuid.UUID, sessionID string) error {
	return s.tx(ctx, func(qs *q.Queries) error {
		return qs.SetSession(ctx, q.SetSessionParams{ID: orderID, SessionID: &sessionID})
	})
}

// filled is nil for an empty text.
func filled(s string) *string {
	if s == "" {
		return nil
	}
	return &s
}

func text(s *string) string {
	if s == nil {
		return ""
	}
	return *s
}

func order(r q.BillingOrder) billing.Order {
	o := billing.Order{ID: r.ID, UserID: r.UserID, Plan: r.Plan, Version: int(r.PlanVersion), PriceCents: int(r.PriceCents), TermsVersion: r.TermsVersion,
		StartNow: r.StartNowAt, CreatedAt: r.CreatedAt, CompletedAt: r.CompletedAt, MailedAt: r.MailedAt, WithdrawnAt: r.WithdrawnAt,
		Country: text(r.Country), PaidCountry: text(r.PaidCountry), Coupon: r.Coupon, Percent: int(r.Percent), Months: int(r.Months)}
	o.SessionID, o.SubscriptionID = text(r.SessionID), text(r.SubscriptionID)
	return o
}

func (s *Store) orders(ctx context.Context, list func(*q.Queries) ([]q.BillingOrder, error)) (out []billing.Order, err error) {
	err = s.tx(ctx, func(qs *q.Queries) error {
		rows, err := list(qs)
		for _, r := range rows {
			out = append(out, order(r))
		}
		return err
	})
	return out, err
}

// OpenOrders are the unpaid orders with a payment page.
func (s *Store) OpenOrders(ctx context.Context, userID uuid.UUID, since time.Time) ([]billing.Order, error) {
	return s.orders(ctx, func(qs *q.Queries) ([]q.BillingOrder, error) {
		return qs.OpenOrders(ctx, q.OpenOrdersParams{UserID: userID, Since: since})
	})
}

// UnmailedOrders are contracts whose confirmation did not go out.
func (s *Store) UnmailedOrders(ctx context.Context, before time.Time) ([]billing.Order, error) {
	return s.orders(ctx, func(qs *q.Queries) ([]q.BillingOrder, error) { return qs.UnmailedOrders(ctx, &before) })
}

// Order returns an order.
func (s *Store) Order(ctx context.Context, id uuid.UUID) (o billing.Order, err error) {
	err = s.tx(ctx, func(qs *q.Queries) error {
		r, err := qs.GetOrder(ctx, id)
		o = order(r)
		return err
	})
	return o, err
}

// LastOrder returns the latest order that became a contract.
func (s *Store) LastOrder(ctx context.Context, userID uuid.UUID) (o billing.Order, err error) {
	err = s.tx(ctx, func(qs *q.Queries) error {
		r, err := qs.LastOrder(ctx, userID)
		o = order(r)
		return err
	})
	return o, err
}

// Contracts are the user's orders that became contracts.
func (s *Store) Contracts(ctx context.Context, userID uuid.UUID) ([]billing.Order, error) {
	return s.orders(ctx, func(qs *q.Queries) ([]q.BillingOrder, error) { return qs.UserOrders(ctx, userID) })
}

// Declarations are the user's cancellations and withdrawals.
func (s *Store) Declarations(ctx context.Context, userID uuid.UUID) ([]billing.Declaration, error) {
	return s.declarations(ctx, func(qs *q.Queries) ([]q.BillingDeclaration, error) { return qs.UserDeclarations(ctx, &userID) })
}

// CompleteOrder makes an order a contract; false when it was one already.
func (s *Store) CompleteOrder(ctx context.Context, o billing.Order, subscriptionID, paidCountry string, at time.Time) (fresh bool, err error) {
	err = s.tx(ctx, func(qs *q.Queries) error {
		n, err := qs.CompleteOrder(ctx, q.CompleteOrderParams{ID: o.ID, SubscriptionID: &subscriptionID, CompletedAt: &at, PaidCountry: filled(paidCountry)})
		if fresh = n == 1; !fresh || err != nil || o.Coupon == "" {
			return err
		}
		// The price was promised with the order, so it holds even when the code ran out in the meantime.
		if n, err = qs.UseCoupon(ctx, q.UseCouponParams{Code: o.Coupon, UserID: o.UserID, UsedAt: at}); err != nil || n == 0 {
			return err
		}
		return qs.CountCoupon(ctx, o.Coupon)
	})
	return fresh, err
}

// OrderMailed records that the confirmation went out.
func (s *Store) OrderMailed(ctx context.Context, id uuid.UUID, at time.Time) error {
	return s.tx(ctx, func(qs *q.Queries) error {
		return qs.OrderMailed(ctx, q.OrderMailedParams{ID: id, MailedAt: &at})
	})
}

// OrderWithdrawn records a withdrawal.
func (s *Store) OrderWithdrawn(ctx context.Context, id uuid.UUID, at time.Time) error {
	return s.tx(ctx, func(qs *q.Queries) error {
		return qs.OrderWithdrawn(ctx, q.OrderWithdrawnParams{ID: id, WithdrawnAt: &at})
	})
}

// Withdrawals counts the user's withdrawals since a time.
func (s *Store) Withdrawals(ctx context.Context, userID uuid.UUID, since time.Time) (n int, err error) {
	err = s.tx(ctx, func(qs *q.Queries) error {
		c, err := qs.CountWithdrawals(ctx, q.CountWithdrawalsParams{UserID: userID, WithdrawnAt: &since})
		n = int(c)
		return err
	})
	return n, err
}

// Subscription returns the user's latest contract.
func (s *Store) Subscription(ctx context.Context, userID uuid.UUID) (x billing.Subscription, err error) {
	err = s.tx(ctx, func(qs *q.Queries) error {
		r, err := qs.GetSubscription(ctx, userID)
		x = subscription(r)
		return err
	})
	return x, err
}

func subscription(r q.GetSubscriptionRow) billing.Subscription {
	return billing.Subscription{ID: r.SubscriptionID, CustomerID: r.CustomerID, Plan: r.Plan, Granted: r.Granted, GrantedVersion: int(r.GrantedVersion), PriceCents: int(r.PriceCents),
		Status: r.Status, StartedAt: r.StartedAt, PeriodStart: r.PeriodStart, PeriodEnd: r.PeriodEnd, EndsAt: r.EndsAt, GraceUntil: r.GraceUntil, SyncedAt: r.SyncedAt,
		Days: int(r.Days), Percent: int(r.Percent), DiscountUntil: r.DiscountUntil, Reminded: int(r.Reminded)}
}

// SaveSubscription stores a contract unless a newer answer of the provider is there.
func (s *Store) SaveSubscription(ctx context.Context, userID uuid.UUID, x billing.Subscription) error {
	return s.tx(ctx, func(qs *q.Queries) error {
		return qs.SaveSubscription(ctx, q.SaveSubscriptionParams{UserID: userID, SubscriptionID: x.ID, Plan: x.Plan, Granted: x.Granted,
			PriceCents: int32(x.PriceCents), Status: x.Status, StartedAt: x.StartedAt, PeriodStart: x.PeriodStart, PeriodEnd: x.PeriodEnd, //nolint:gosec // a price
			EndsAt: x.EndsAt, GraceUntil: x.GraceUntil, SyncedAt: x.SyncedAt, GrantedVersion: int32(x.GrantedVersion), //nolint:gosec // small
			Days: int32(x.Days), Percent: int32(x.Percent), DiscountUntil: x.DiscountUntil}) //nolint:gosec // small
	})
}

// DueSubscriptions are contracts whose period or grace is over.
func (s *Store) DueSubscriptions(ctx context.Context, at time.Time) (ids []string, err error) {
	err = s.tx(ctx, func(qs *q.Queries) error { ids, err = qs.DueSubscriptions(ctx, at); return err })
	return ids, err
}

// Grant sets the monthly limit of a contract.
func (s *Store) Grant(ctx context.Context, userID uuid.UUID, perMonth int, until, at time.Time) error {
	return s.tx(ctx, func(qs *q.Queries) error {
		return qs.Grant(ctx, q.GrantParams{UserID: userID, PerMonth: int32(perMonth), Until: &until, UpdatedAt: at}) //nolint:gosec // a plan in the code
	})
}

// Revoke takes back the limit of a contract.
func (s *Store) Revoke(ctx context.Context, userID uuid.UUID) error {
	return s.tx(ctx, func(qs *q.Queries) error { return qs.Revoke(ctx, userID) })
}

// AddEvent stores a webhook call once and says whether it is worked off.
func (s *Store) AddEvent(ctx context.Context, e billing.Event) (done bool, err error) {
	err = s.tx(ctx, func(qs *q.Queries) error {
		done, err = qs.AddEvent(ctx, q.AddEventParams{ID: e.ID, Type: e.Type, CustomerID: e.CustomerID, SubscriptionID: e.SubscriptionID, ReceivedAt: e.ReceivedAt,
			Payment: e.Payment})
		return err
	})
	return done, err
}

// Event returns a webhook call.
func (s *Store) Event(ctx context.Context, id string) (e billing.Event, err error) {
	err = s.tx(ctx, func(qs *q.Queries) error {
		r, err := qs.GetEvent(ctx, id)
		e = billing.Event(r)
		return err
	})
	return e, err
}

// EventDone records that a webhook call is worked off.
func (s *Store) EventDone(ctx context.Context, id string, at time.Time) error {
	return s.tx(ctx, func(qs *q.Queries) error {
		return qs.EventDone(ctx, q.EventDoneParams{ID: id, ProcessedAt: &at})
	})
}

// OpenEvents are webhook calls still to be worked off.
func (s *Store) OpenEvents(ctx context.Context, before time.Time) (ids []string, err error) {
	err = s.tx(ctx, func(qs *q.Queries) error { ids, err = qs.OpenEvents(ctx, before); return err })
	return ids, err
}

// AddDeclaration stores a declaration, its statement sealed.
func (s *Store) AddDeclaration(ctx context.Context, d billing.Declaration) error {
	raw, err := json.Marshal(d.Statement)
	if err != nil {
		return err
	}
	sealed, err := s.box.Seal(d.ID.String(), raw)
	if err != nil {
		return err
	}
	return s.tx(ctx, func(qs *q.Queries) error {
		return qs.AddDeclaration(ctx, q.AddDeclarationParams{ID: d.ID, UserID: d.UserID, Kind: d.Kind, Sealed: sealed, ReceivedAt: d.ReceivedAt})
	})
}

func (s *Store) declaration(r q.BillingDeclaration) (billing.Declaration, error) {
	d := billing.Declaration{ID: r.ID, Kind: r.Kind, UserID: r.UserID, ReceivedAt: r.ReceivedAt, EndsAt: r.EndsAt, Refund: int(r.RefundCents),
		MailedAt: r.MailedAt}
	raw, err := s.box.Open(r.ID.String(), r.Sealed)
	if err != nil {
		return d, err
	}
	return d, json.Unmarshal(raw, &d.Statement)
}

// Declaration returns a declaration.
func (s *Store) Declaration(ctx context.Context, id uuid.UUID) (d billing.Declaration, err error) {
	err = s.tx(ctx, func(qs *q.Queries) error {
		r, err := qs.GetDeclaration(ctx, id)
		if err != nil {
			return err
		}
		d, err = s.declaration(r)
		return err
	})
	return d, err
}

// DeclarationRun records what a declaration did.
func (s *Store) DeclarationRun(ctx context.Context, id, userID uuid.UUID, endsAt time.Time, refund int) error {
	return s.tx(ctx, func(qs *q.Queries) error {
		return qs.DeclarationRun(ctx, q.DeclarationRunParams{ID: id, UserID: &userID, EndsAt: &endsAt, RefundCents: int32(refund)}) //nolint:gosec // part of a price
	})
}

// DeclarationMailed records that the confirmation went out.
func (s *Store) DeclarationMailed(ctx context.Context, id uuid.UUID, at time.Time) error {
	return s.tx(ctx, func(qs *q.Queries) error {
		return qs.DeclarationMailed(ctx, q.DeclarationMailedParams{ID: id, MailedAt: &at})
	})
}

// CloseDeclaration records that the operator dealt with a declaration by hand.
func (s *Store) CloseDeclaration(ctx context.Context, id uuid.UUID, at time.Time) error {
	return s.tx(ctx, func(qs *q.Queries) error {
		return qs.CloseDeclaration(ctx, q.CloseDeclarationParams{ID: id, EndsAt: &at})
	})
}

// WaitingDeclarations are those that a failure kept from being carried out or confirmed.
func (s *Store) WaitingDeclarations(ctx context.Context, before time.Time) (ids []uuid.UUID, err error) {
	err = s.tx(ctx, func(qs *q.Queries) error { ids, err = qs.WaitingDeclarations(ctx, before); return err })
	return ids, err
}

// OpenDeclarations wait for the operator.
func (s *Store) OpenDeclarations(ctx context.Context) ([]billing.Declaration, error) {
	return s.declarations(ctx, func(qs *q.Queries) ([]q.BillingDeclaration, error) { return qs.OpenDeclarations(ctx) })
}

func (s *Store) declarations(ctx context.Context, list func(*q.Queries) ([]q.BillingDeclaration, error)) (out []billing.Declaration, err error) {
	err = s.tx(ctx, func(qs *q.Queries) error {
		rows, err := list(qs)
		for _, r := range rows {
			d, err := s.declaration(r)
			if err != nil {
				return err
			}
			out = append(out, d)
		}
		return err
	})
	return out, err
}

// Purge deletes what is no longer needed.
func (s *Store) Purge(ctx context.Context, events, declarations, now time.Time) error {
	return s.tx(ctx, func(qs *q.Queries) error {
		return errors.Join(qs.PurgeEvents(ctx, &events), qs.PurgeDeclarations(ctx, &declarations), qs.PurgeArchive(ctx, now))
	})
}

// Numbers sums up the running contracts.
func (s *Store) Numbers(ctx context.Context, stuckBefore time.Time) (billing.Numbers, error) {
	n := billing.Numbers{Paying: map[string]int{}}
	err := s.tx(ctx, func(qs *q.Queries) error {
		rows, err := qs.SubscriptionNumbers(ctx)
		if err != nil {
			return err
		}
		for _, r := range rows {
			n.Paying[r.Plan] = int(r.Contracts)
			n.PastDue, n.Ending, n.Cents = n.PastDue+int(r.PastDue), n.Ending+int(r.Ending), n.Cents+int(r.Cents)
		}
		stuck, err := qs.CountStuckEvents(ctx, stuckBefore)
		n.Stuck = int(stuck)
		return err
	})
	return n, err
}
