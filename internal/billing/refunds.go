package billing

import (
	"context"
	"errors"
	"slices"
	"strings"
	"time"

	"github.com/google/uuid"
)

// Why money goes back. The first three happen once for a payment, by themselves.
const (
	RefundWithdrawal = "withdrawal" // the days not used
	RefundDouble     = "double"     // a second contract
	RefundChange     = "change"     // the rest of a pass, when a larger plan takes its place
	RefundGoodwill   = "goodwill"   // the operator decided
	RefundProvider   = "provider"   // made at the provider
)

// Refund is money paid back. It is written before the provider is asked, so that none gets lost and none goes twice.
type Refund struct {
	ID         uuid.UUID
	UserID     uuid.UUID
	ProviderID string // empty: the provider has not taken it yet
	Payment    string
	Cents      int
	Reason     string
	Note       string // of the operator, for the operator
	By         *uuid.UUID
	CreatedAt  time.Time
	FailedAt   *time.Time // the money did not arrive
	MailedAt   *time.Time
	CustomerID string // set by Gateway.Refunds only
}

// RefundRequest is a refund an operator makes. The caller checks the role and writes the operator's log.
type RefundRequest struct {
	ID      uuid.UUID // of the form: the same request again does nothing
	UserID  uuid.UUID
	Invoice string
	Cents   int
	Note    string // why; the customer does not see it
	By      uuid.UUID
	End     bool // the contract ends with it, at once
}

// maxNote bounds what an operator writes about a refund or a code.
const maxNote = 500

// Refund pays part of a bill, or all of it, back and tells the customer by mail. The contract goes on unless q.End. A
// refund without a ProviderID was written down while the provider did not answer; the sweep asks again.
func (s *Service) Refund(ctx context.Context, q RefundRequest) (Refund, error) {
	q.Note = strings.TrimSpace(q.Note)
	if q.ID == uuid.Nil {
		return Refund{}, &InvalidError{"id", ReasonUnknown}
	}
	if q.Note == "" || len(q.Note) > maxNote {
		return Refund{}, &InvalidError{"note", ReasonRange}
	}
	if have, err := s.Store.Refund(ctx, q.ID); err == nil {
		return have, s.endWith(ctx, q)
	} else if !errors.Is(err, ErrNotFound) {
		return Refund{}, err
	}
	bills, err := s.Invoices(ctx, q.UserID)
	if err != nil {
		return Refund{}, err
	}
	i := slices.IndexFunc(bills, func(b Invoice) bool { return b.ID == q.Invoice && b.Paid && b.PaymentIntent != "" })
	if i < 0 {
		return Refund{}, &InvalidError{"invoice", ReasonUnknown}
	}
	b := bills[i]
	// What was paid back at the provider a moment ago counts, too.
	list, err := s.refundsOf(ctx, q.UserID, b.PaymentIntent)
	if err != nil {
		return Refund{}, err
	}
	if q.Cents <= 0 || q.Cents > b.Cents-sum(list) {
		return Refund{}, &InvalidError{"cents", ReasonRange}
	}
	r, err := s.payBack(ctx, Refund{ID: q.ID, UserID: q.UserID, Payment: b.PaymentIntent, Cents: q.Cents, Reason: RefundGoodwill, Note: q.Note, By: &q.By})
	if err != nil {
		if r.ID == uuid.Nil || r.FailedAt != nil {
			return r, err
		}
		s.Logger.WarnContext(ctx, "refund not taken yet", "id", r.ID, "err", err)
		return r, s.endWith(ctx, q)
	}
	if err := s.endWith(ctx, q); err != nil {
		return r, err
	}
	return r, s.Jobs.QueueMail(ctx, MailJob{Kind: MailRefunded, UserID: q.UserID, Ref: r.ID.String()})
}

// endWith ends the contract of a refund that asks for it.
func (s *Service) endWith(ctx context.Context, q RefundRequest) error {
	if !q.End {
		return nil
	}
	sub, err := s.running(ctx, q.UserID)
	if errors.Is(err, ErrNoContract) {
		return nil
	}
	if err == nil {
		err = s.Gateway.End(ctx, sub.ID)
	}
	if err != nil {
		return err
	}
	return s.Sync(ctx, sub.ID)
}

// Refunds are all refunds of a user, newest first.
func (s *Service) Refunds(ctx context.Context, userID uuid.UUID) ([]Refund, error) {
	return s.Store.Refunds(ctx, userID)
}

// sum is what went back; what failed did not.
func sum(list []Refund) (cents int) {
	for _, r := range list {
		if r.FailedAt == nil {
			cents += r.Cents
		}
	}
	return cents
}

// refundsOf reads from the provider and returns what went back of one payment.
func (s *Service) refundsOf(ctx context.Context, userID uuid.UUID, payment string) ([]Refund, error) {
	if err := s.syncRefunds(ctx, payment, time.Time{}); err != nil {
		return nil, err
	}
	list, err := s.Store.Refunds(ctx, userID)
	return slices.DeleteFunc(list, func(r Refund) bool { return r.Payment != payment }), err
}

// back returns up to cents of a bill for a reason that happens once. What went back before for another one counts.
func (s *Service) back(ctx context.Context, userID uuid.UUID, b Invoice, cents int, reason string) (int, error) {
	if b.PaymentIntent == "" {
		return 0, nil // nothing was charged
	}
	list, err := s.refundsOf(ctx, userID, b.PaymentIntent)
	if err != nil {
		return 0, err
	}
	r := Refund{UserID: userID, Payment: b.PaymentIntent, Reason: reason}
	if i := slices.IndexFunc(list, func(r Refund) bool { return r.Reason == reason }); i >= 0 {
		r = list[i]
	} else if r.Cents = min(cents, b.Cents-sum(list)); r.Cents <= 0 {
		return 0, nil
	}
	r, err = s.payBack(ctx, r)
	return r.Cents, err
}

// payBack writes a refund and asks the provider for it, once.
func (s *Service) payBack(ctx context.Context, r Refund) (Refund, error) {
	if r.ID == uuid.Nil {
		id, err := uuid.NewV7()
		if err != nil {
			return r, err
		}
		r.ID = id
	}
	if r.CreatedAt.IsZero() {
		r.CreatedAt = s.now()
	}
	r, err := s.Store.AddRefund(ctx, r)
	if err != nil {
		return r, err
	}
	return s.takeRefund(ctx, r)
}

// takeRefund has the provider carry out a refund that is written down.
func (s *Service) takeRefund(ctx context.Context, r Refund) (Refund, error) {
	if r.ProviderID != "" || r.FailedAt != nil {
		return r, nil
	}
	id, err := s.Gateway.Refund(ctx, r)
	if errors.Is(err, ErrRefunded) { // it will not work later either
		now := s.now()
		r.FailedAt = &now
		return r, errors.Join(err, s.Store.RefundTaken(ctx, r.ID, "", &now))
	}
	if err != nil {
		return r, err
	}
	r.ProviderID = id
	return r, s.Store.RefundTaken(ctx, r.ID, id, nil)
}

// refundsSince is how far back a sweep looks for refunds made at the provider whose call got lost.
const refundsSince = 48 * time.Hour

// syncRefunds takes over what the provider knows: of one payment, or everything since a time.
func (s *Service) syncRefunds(ctx context.Context, payment string, since time.Time) error {
	list, err := s.Gateway.Refunds(ctx, payment, since)
	if err != nil {
		return err
	}
	for _, r := range list {
		have, err := s.Store.RefundByProvider(ctx, r.ProviderID)
		if errors.Is(err, ErrNotFound) && r.ID != uuid.Nil { // ours; its answer got lost
			have, err = s.Store.Refund(ctx, r.ID)
		}
		if err == nil {
			if have.ProviderID != r.ProviderID || (have.FailedAt == nil) != (r.FailedAt == nil) {
				err = s.Store.RefundTaken(ctx, have.ID, r.ProviderID, r.FailedAt)
			}
			if err != nil {
				return err
			}
			continue
		}
		if !errors.Is(err, ErrNotFound) {
			return err
		}
		userID, err := s.Store.UserByCustomer(ctx, r.CustomerID)
		if errors.Is(err, ErrNotFound) {
			continue // a deleted account, or another service on the same account of the provider
		}
		if err != nil {
			return err
		}
		if r.ID, err = uuid.NewV7(); err != nil {
			return err
		}
		r.UserID, r.Reason = userID, RefundProvider
		if r, err = s.Store.AddRefund(ctx, r); err != nil {
			return err
		}
		if err := s.Jobs.QueueMail(ctx, MailJob{Kind: MailRefunded, UserID: userID, Ref: r.ID.String()}); err != nil {
			return err
		}
	}
	return nil
}
