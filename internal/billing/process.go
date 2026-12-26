package billing

import (
	"context"
	"errors"
	"time"

	"github.com/google/uuid"
)

// stuckAfter is how long a webhook call may wait before it counts as stuck and is tried again.
const stuckAfter = 5 * time.Minute

// How long webhook calls, and declarations of people without an account, are kept. The latter prove what was declared
// until claims from the contract are out of time.
const (
	eventDays        = 90
	declarationYears = 3
)

// Receive takes a webhook call: the signature is checked, the call stored once and handed to the queue. An error
// makes the provider send it again.
func (s *Service) Receive(ctx context.Context, payload []byte, signature string) error {
	if !s.Enabled() {
		return ErrOff
	}
	e, err := s.Gateway.Event(payload, signature, s.now())
	if err != nil {
		return err
	}
	if e.SubscriptionID == "" && e.Payment == "" {
		return nil // nothing that changes a contract
	}
	e.ReceivedAt = s.now()
	done, err := s.Store.AddEvent(ctx, e)
	if err != nil || done {
		return err
	}
	return s.Jobs.QueueEvent(ctx, e.ID)
}

// Process works off a stored webhook call. It only says that something changed: the state itself is read from the
// provider, so calls may come late, twice or in any order.
func (s *Service) Process(ctx context.Context, eventID string) error {
	e, err := s.Store.Event(ctx, eventID)
	if err != nil || e.ProcessedAt != nil {
		return err
	}
	if e.Payment != "" {
		if err := s.syncRefunds(ctx, e.Payment, time.Time{}); err != nil {
			return err
		}
	}
	if e.SubscriptionID != "" {
		if err := s.Sync(ctx, e.SubscriptionID); err != nil {
			return err
		}
	}
	return s.Store.EventDone(ctx, eventID, s.now())
}

// Sync brings a contract, its limit and its order in line with the provider.
func (s *Service) Sync(ctx context.Context, subscriptionID string) error {
	at := s.now()
	sub, err := s.Gateway.Subscription(ctx, subscriptionID)
	if err != nil || sub.Status == SubIncomplete {
		return err
	}
	userID, err := s.Store.UserByCustomer(ctx, sub.CustomerID)
	if errors.Is(err, ErrNotFound) {
		return nil // the account is deleted, which ended the contract
	}
	if err != nil {
		return err
	}
	old, err := s.Store.Subscription(ctx, userID)
	known := err == nil
	if err != nil && !errors.Is(err, ErrNotFound) {
		return err
	}
	if known && old.ID != sub.ID {
		if !sub.Running() {
			return nil // an earlier contract
		}
		if old.Running() {
			bigger := false
			if old.Pass() && !sub.Pass() {
				if bigger, err = s.bigger(ctx, sub, old); err != nil {
					return err
				}
			}
			if !bigger {
				return s.endDouble(ctx, userID, sub)
			}
			if err := s.endPass(ctx, userID, old, at); err != nil {
				return err
			}
		}
		known = false
	}
	o, err := s.ordered(ctx, sub)
	if err != nil {
		return err
	}
	sub.SyncedAt, sub.Granted, sub.GrantedVersion = at, sub.Plan, o.Version
	if known && old.PeriodStart.Equal(sub.PeriodStart) {
		have, err := s.version(ctx, old.Granted, old.GrantedVersion)
		if err != nil {
			return err
		}
		if have.PerMonth > o.PerMonth {
			sub.Granted, sub.GrantedVersion, o = old.Granted, old.GrantedVersion, have // paid until the period ends
		}
	}
	switch {
	case sub.Status != SubPastDue:
	case known && old.GraceUntil != nil:
		sub.GraceUntil = old.GraceUntil
	default:
		until := at.Add(Grace)
		sub.GraceUntil = &until
	}
	if err := s.Store.SaveSubscription(ctx, userID, sub); err != nil {
		return err
	}
	if err := s.grant(ctx, userID, sub, o.PerMonth, at); err != nil {
		return err
	}
	if sub.OrderID != uuid.Nil && sub.Status == SubActive {
		fresh, err := s.complete(ctx, sub, at)
		if err != nil {
			return err
		}
		if fresh {
			if err := s.Jobs.QueuePlan(ctx, userID); err != nil {
				return err
			}
			if err := s.Jobs.QueueMail(ctx, MailJob{Kind: MailOrdered, UserID: userID, Ref: sub.OrderID.String()}); err != nil {
				return err
			}
		}
	}
	switch {
	case sub.Status == SubPastDue && (!known || old.GraceUntil == nil):
		return s.Jobs.QueueMail(ctx, MailJob{Kind: MailPaymentFailed, UserID: userID, Ref: sub.GraceUntil.Format(time.RFC3339)})
	case sub.Status == SubEnded && known && old.Status == SubPastDue && old.EndsAt == nil:
		return s.Jobs.QueueMail(ctx, MailJob{Kind: MailEnded, UserID: userID, Ref: sub.ID})
	}
	return nil
}

// grant writes the limit the contract gives. It carries its own end, so a plan nobody pays any more ends even when
// nothing runs to end it.
func (s *Service) grant(ctx context.Context, userID uuid.UUID, sub Subscription, perMonth int, at time.Time) error {
	if !sub.Running() {
		return s.Store.Revoke(ctx, userID)
	}
	until := sub.PeriodEnd.Add(renewalMargin)
	switch {
	case sub.GraceUntil != nil:
		until = *sub.GraceUntil
	case sub.EndsAt != nil:
		until = *sub.EndsAt
	}
	return s.Store.Grant(ctx, userID, perMonth, until, at)
}

// complete makes the order behind a contract part of it, with the country of the payment as evidence for the tax.
func (s *Service) complete(ctx context.Context, sub Subscription, at time.Time) (bool, error) {
	o, err := s.Store.Order(ctx, sub.OrderID)
	if errors.Is(err, ErrNotFound) || err == nil && o.CompletedAt != nil {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	country := ""
	if o.SessionID != "" { // a change is paid with what is on file
		page, err := s.Gateway.Session(ctx, o.SessionID)
		if err != nil {
			return false, err
		}
		country = page.Country
	}
	return s.Store.CompleteOrder(ctx, o, sub.ID, country, at)
}

// bigger reports whether a contract gives more than another one.
func (s *Service) bigger(ctx context.Context, sub, than Subscription) (bool, error) {
	o, err := s.ordered(ctx, sub)
	if err != nil {
		return false, err
	}
	smaller, err := s.paid(ctx, o, than)
	return !smaller, err
}

// endPass ends a pass whose place a larger plan takes, and pays the days back that are left.
func (s *Service) endPass(ctx context.Context, userID uuid.UUID, pass Subscription, at time.Time) error {
	if err := s.Gateway.End(ctx, pass.ID); err != nil {
		return err
	}
	bills, err := s.Gateway.Invoices(ctx, pass.CustomerID, 100)
	if err != nil {
		return err
	}
	for _, b := range bills {
		if b.Paid && b.SubscriptionID == pass.ID {
			if _, err := s.back(ctx, userID, b, refund(b.Cents, pass.PeriodStart, pass.PeriodEnd, at), RefundChange); err != nil {
				return err
			}
		}
	}
	return nil
}

// endDouble undoes a second contract that was paid although one runs, and pays all of it back.
func (s *Service) endDouble(ctx context.Context, userID uuid.UUID, sub Subscription) error {
	s.Logger.WarnContext(ctx, "second contract of one user ended and paid back", "subscription", sub.ID)
	if err := s.Gateway.End(ctx, sub.ID); err != nil {
		return err
	}
	bills, err := s.Gateway.Invoices(ctx, sub.CustomerID, 24)
	if err != nil {
		return err
	}
	for _, b := range bills {
		if b.Paid && b.Cents > 0 && b.SubscriptionID == sub.ID {
			if _, err := s.back(ctx, userID, b, b.Cents, RefundDouble); err != nil {
				return err
			}
		}
	}
	return nil
}

// Sweep catches up on what got lost: webhook calls and mails whose job is gone, and contracts whose period or grace
// is over without news from the provider. After the grace the contract ends.
func (s *Service) Sweep(ctx context.Context) error {
	now := s.now()
	purge := func() error {
		return s.Store.Purge(ctx, now.AddDate(0, 0, -eventDays), now.AddDate(-declarationYears, 0, 0), now)
	}
	if !s.Enabled() {
		return purge()
	}
	before := now.Add(-stuckAfter)
	var errs []error
	events, err := s.Store.OpenEvents(ctx, before)
	errs = append(errs, err)
	for _, id := range events {
		errs = append(errs, s.Process(ctx, id))
	}
	due, err := s.Store.DueSubscriptions(ctx, now.Add(-time.Hour))
	errs = append(errs, err)
	for _, id := range due {
		errs = append(errs, s.settle(ctx, id, now))
	}
	orders, err := s.Store.UnmailedOrders(ctx, before)
	errs = append(errs, err)
	for _, o := range orders {
		errs = append(errs, s.Jobs.QueueMail(ctx, MailJob{Kind: MailOrdered, UserID: o.UserID, Ref: o.ID.String()}))
	}
	waiting, err := s.Store.WaitingDeclarations(ctx, before)
	errs = append(errs, err)
	for _, id := range waiting {
		_, err := s.CarryOut(ctx, id)
		errs = append(errs, err)
	}
	refunds, err := s.Store.OpenRefunds(ctx, before)
	errs = append(errs, err)
	for _, r := range refunds {
		r, err := s.takeRefund(ctx, r)
		if err == nil && r.Reason == RefundGoodwill {
			err = s.Jobs.QueueMail(ctx, MailJob{Kind: MailRefunded, UserID: r.UserID, Ref: r.ID.String()})
		}
		errs = append(errs, err)
	}
	errs = append(errs, s.syncRefunds(ctx, "", now.Add(-refundsSince)), s.remind(ctx, now), purge())
	return errors.Join(errs...)
}

// settle reads a contract that should have moved on and ends it when its grace is over.
func (s *Service) settle(ctx context.Context, id string, now time.Time) error {
	if err := s.Sync(ctx, id); err != nil {
		return err
	}
	sub, err := s.Gateway.Subscription(ctx, id)
	if err != nil || sub.Status != SubPastDue {
		return err
	}
	userID, err := s.Store.UserByCustomer(ctx, sub.CustomerID)
	if err != nil {
		return err
	}
	stored, err := s.Store.Subscription(ctx, userID)
	if err != nil || stored.GraceUntil == nil || now.Before(*stored.GraceUntil) {
		return err
	}
	if err := s.Gateway.End(ctx, id); err != nil {
		return err
	}
	return s.Sync(ctx, id)
}
