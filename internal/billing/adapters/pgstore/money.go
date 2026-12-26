package pgstore

import (
	"context"
	"encoding/json"
	"slices"
	"strings"
	"time"

	"github.com/google/uuid"

	"github.com/1xxn/getafjob/internal/billing"
	"github.com/1xxn/getafjob/internal/billing/adapters/pgstore/q"
)

// PlanVersions returns all versions with the contracts they have.
func (s *Store) PlanVersions(ctx context.Context) (out []billing.PlanVersion, err error) {
	err = s.tx(ctx, func(qs *q.Queries) error {
		rows, err := qs.PlanVersions(ctx)
		for _, r := range rows {
			out = append(out, billing.PlanVersion{Contracts: int(r.Contracts), By: r.CreatedBy, Offer: offer(q.Plan{Key: r.Key, Version: r.Version, Name: r.Name,
				PerMonth: r.PerMonth, PriceCents: r.PriceCents, ValidFrom: r.ValidFrom, ValidUntil: r.ValidUntil, Days: r.Days})})
		}
		return err
	})
	return out, err
}

// AddOffer adds a version of a plan.
func (s *Store) AddOffer(ctx context.Context, actor *uuid.UUID, check func([]billing.Offer) (billing.Offer, error)) error {
	return s.tx(ctx, func(qs *q.Queries) error {
		if err := qs.LockPlans(ctx); err != nil {
			return err
		}
		rows, err := qs.Offers(ctx)
		if err != nil {
			return err
		}
		list := make([]billing.Offer, len(rows))
		for i, r := range rows {
			list[i] = offer(r)
		}
		o, err := check(list)
		if err != nil {
			return err
		}
		return qs.AddPlan(ctx, q.AddPlanParams{Key: o.Key, Version: int32(o.Version), Name: o.Name, PerMonth: int32(o.PerMonth), PriceCents: int32(o.PriceCents), //nolint:gosec // checked
			Days: int32(o.Days), ValidFrom: o.From, CreatedBy: actor}) //nolint:gosec // checked
	})
}

// changed is ErrNotFound when nothing was.
func changed(n int64, err error) error {
	if err == nil && n == 0 {
		return billing.ErrNotFound
	}
	return err
}

// EndOffer takes a plan out of sale.
func (s *Store) EndOffer(ctx context.Context, key string, at time.Time) error {
	return s.tx(ctx, func(qs *q.Queries) error { return changed(qs.EndPlan(ctx, q.EndPlanParams{Key: key, At: at})) })
}

func coupon(r q.BillingCoupon) billing.Coupon {
	c := billing.Coupon{Code: r.Code, Months: int(r.Months), Plan: r.Plan, MaxUses: int(r.MaxUses), Used: int(r.Used), Note: r.Note, Until: r.ValidUntil,
		CreatedAt: r.CreatedAt, By: r.CreatedBy}
	if r.Percent != nil {
		c.Percent = int(*r.Percent)
	}
	return c
}

// Coupons returns all codes, newest first.
func (s *Store) Coupons(ctx context.Context) (out []billing.Coupon, err error) {
	err = s.tx(ctx, func(qs *q.Queries) error {
		rows, err := qs.Coupons(ctx)
		for _, r := range rows {
			out = append(out, coupon(r))
		}
		return err
	})
	return out, err
}

// Coupon returns a code and whether the user has used it.
func (s *Store) Coupon(ctx context.Context, code string, userID uuid.UUID) (c billing.Coupon, mine bool, err error) {
	err = s.tx(ctx, func(qs *q.Queries) error {
		r, err := qs.GetCoupon(ctx, q.GetCouponParams{Code: code, UserID: userID})
		mine = r.Mine
		c = coupon(q.BillingCoupon{Code: r.Code, Percent: r.Percent, Months: r.Months, Plan: r.Plan, MaxUses: r.MaxUses, Used: r.Used, Note: r.Note,
			ValidUntil: r.ValidUntil, CreatedAt: r.CreatedAt, CreatedBy: r.CreatedBy})
		return err
	})
	return c, mine, err
}

// AddCoupon stores a code; false when it exists.
func (s *Store) AddCoupon(ctx context.Context, c billing.Coupon) (added bool, err error) {
	p := q.AddCouponParams{Code: c.Code, Months: int32(c.Months), Plan: c.Plan, MaxUses: int32(c.MaxUses), Note: c.Note, ValidUntil: c.Until, //nolint:gosec // checked
		CreatedAt: c.CreatedAt, CreatedBy: c.By}
	if c.Percent > 0 {
		n := int32(c.Percent) //nolint:gosec // checked
		p.Percent = &n
	}
	err = s.tx(ctx, func(qs *q.Queries) error {
		n, err := qs.AddCoupon(ctx, p)
		added = n == 1
		return err
	})
	return added, err
}

// EndCoupon stops a code.
func (s *Store) EndCoupon(ctx context.Context, code string, at time.Time) error {
	return s.tx(ctx, func(qs *q.Queries) error {
		return changed(qs.EndCoupon(ctx, q.EndCouponParams{Code: code, At: at}))
	})
}

// Redeem counts a code and gives its allowance.
func (s *Store) Redeem(ctx context.Context, code string, userID uuid.UUID, perMonth int, until, at time.Time) error {
	return s.tx(ctx, func(qs *q.Queries) error {
		r, err := qs.LockCoupon(ctx, code)
		if err != nil {
			return err
		}
		if (r.MaxUses > 0 && r.Used >= r.MaxUses) || (r.ValidUntil != nil && !at.Before(*r.ValidUntil)) {
			return billing.ErrCoupon
		}
		if n, err := qs.UseCoupon(ctx, q.UseCouponParams{Code: code, UserID: userID, UsedAt: at}); err != nil {
			return err
		} else if n == 0 {
			return billing.ErrCouponUsed
		}
		if n, err := qs.GrantFree(ctx, q.GrantFreeParams{UserID: userID, PerMonth: int32(perMonth), Until: &until, UpdatedAt: at}); err != nil { //nolint:gosec // of a plan
			return err
		} else if n == 0 {
			return billing.ErrRunning
		}
		return qs.CountCoupon(ctx, code)
	})
}

// Allowed is what the user has without a contract.
func (s *Store) Allowed(ctx context.Context, userID uuid.UUID, at time.Time) (perMonth int, until *time.Time, err error) {
	err = s.tx(ctx, func(qs *q.Queries) error {
		r, err := qs.Allowed(ctx, q.AllowedParams{UserID: userID, Now: at})
		perMonth, until = int(r.PerMonth), r.Until
		return err
	})
	return perMonth, until, err
}

func refund(r q.BillingRefund) billing.Refund {
	return billing.Refund{ID: r.ID, UserID: r.UserID, ProviderID: text(r.ProviderID), Payment: r.Payment, Cents: int(r.Cents), Reason: r.Reason, Note: r.Note,
		By: r.ByID, CreatedAt: r.CreatedAt, FailedAt: r.FailedAt, MailedAt: r.MailedAt}
}

// AddRefund stores a refund, or returns the one that is there for something that happens once.
func (s *Store) AddRefund(ctx context.Context, r billing.Refund) (out billing.Refund, err error) {
	return s.refund(ctx, func(qs *q.Queries) (q.BillingRefund, error) {
		if err := qs.AddRefund(ctx, q.AddRefundParams{ID: r.ID, UserID: r.UserID, ProviderID: filled(r.ProviderID), Payment: r.Payment, Cents: int32(r.Cents), //nolint:gosec // a payment
			Reason: r.Reason, Note: r.Note, ByID: r.By, CreatedAt: r.CreatedAt, FailedAt: r.FailedAt}); err != nil {
			return q.BillingRefund{}, err
		}
		if slices.Contains([]string{billing.RefundWithdrawal, billing.RefundDouble, billing.RefundChange}, r.Reason) {
			return qs.RefundOnce(ctx, q.RefundOnceParams{Payment: r.Payment, Reason: r.Reason})
		}
		if r.ProviderID != "" { // another call may have stored it first
			return qs.RefundByProvider(ctx, &r.ProviderID)
		}
		return qs.GetRefund(ctx, r.ID)
	})
}

func (s *Store) refund(ctx context.Context, get func(*q.Queries) (q.BillingRefund, error)) (out billing.Refund, err error) {
	err = s.tx(ctx, func(qs *q.Queries) error {
		r, err := get(qs)
		out = refund(r)
		return err
	})
	return out, err
}

func (s *Store) refunds(ctx context.Context, list func(*q.Queries) ([]q.BillingRefund, error)) (out []billing.Refund, err error) {
	err = s.tx(ctx, func(qs *q.Queries) error {
		rows, err := list(qs)
		for _, r := range rows {
			out = append(out, refund(r))
		}
		return err
	})
	return out, err
}

// Refund returns a refund.
func (s *Store) Refund(ctx context.Context, id uuid.UUID) (billing.Refund, error) {
	return s.refund(ctx, func(qs *q.Queries) (q.BillingRefund, error) { return qs.GetRefund(ctx, id) })
}

// RefundByProvider finds a refund by what the provider calls it.
func (s *Store) RefundByProvider(ctx context.Context, id string) (billing.Refund, error) {
	return s.refund(ctx, func(qs *q.Queries) (q.BillingRefund, error) { return qs.RefundByProvider(ctx, &id) })
}

// Refunds are those of a user, newest first.
func (s *Store) Refunds(ctx context.Context, userID uuid.UUID) ([]billing.Refund, error) {
	return s.refunds(ctx, func(qs *q.Queries) ([]q.BillingRefund, error) { return qs.UserRefunds(ctx, userID) })
}

// OpenRefunds are written down, but the provider has not taken them.
func (s *Store) OpenRefunds(ctx context.Context, before time.Time) ([]billing.Refund, error) {
	return s.refunds(ctx, func(qs *q.Queries) ([]q.BillingRefund, error) { return qs.OpenRefunds(ctx, before) })
}

// RefundTaken records what the provider did with a refund.
func (s *Store) RefundTaken(ctx context.Context, id uuid.UUID, providerID string, failed *time.Time) error {
	return s.tx(ctx, func(qs *q.Queries) error {
		return qs.RefundTaken(ctx, q.RefundTakenParams{ID: id, ProviderID: filled(providerID), FailedAt: failed})
	})
}

// RefundMailed records that the customer heard of it.
func (s *Store) RefundMailed(ctx context.Context, id uuid.UUID, at time.Time) error {
	return s.tx(ctx, func(qs *q.Queries) error {
		return qs.RefundMailed(ctx, q.RefundMailedParams{ID: id, MailedAt: &at})
	})
}

// Reminders are contracts a reminder may be due for.
func (s *Store) Reminders(ctx context.Context, now, soon time.Time) (out []billing.Due, err error) {
	err = s.tx(ctx, func(qs *q.Queries) error {
		rows, err := qs.Reminders(ctx, q.RemindersParams{Now: now, Soon: soon})
		for _, r := range rows {
			out = append(out, billing.Due{UserID: r.UserID, Sub: subscription(q.GetSubscriptionRow(r))})
		}
		return err
	})
	return out, err
}

// Reminded records the last reminder of a contract.
func (s *Store) Reminded(ctx context.Context, userID uuid.UUID, subscriptionID string, day int) error {
	return s.tx(ctx, func(qs *q.Queries) error {
		return qs.Reminded(ctx, q.RemindedParams{UserID: userID, SubscriptionID: subscriptionID, Reminded: int16(day)}) //nolint:gosec // at most 12
	})
}

// finder is what a record is found by without its address being stored.
func (s *Store) finder(email string) []byte {
	return s.box.Mark("address", strings.ToLower(strings.TrimSpace(email)))
}

// AddArchive stores the record of an account that goes.
func (s *Store) AddArchive(ctx context.Context, userID uuid.UUID, a billing.Archived) error {
	raw, err := json.Marshal(a)
	if err != nil {
		return err
	}
	id, err := uuid.NewRandom() // not of a time or an account
	if err != nil {
		return err
	}
	sealed, err := s.box.Seal("archive/"+id.String(), raw)
	if err != nil {
		return err
	}
	return s.tx(ctx, func(qs *q.Queries) error {
		return qs.AddArchive(ctx, q.AddArchiveParams{ID: id, Mark: s.box.Mark("account", userID.String()), Finder: s.finder(a.Email), Sealed: sealed,
			CreatedAt: a.DeletedAt, EndsAt: a.EndsAt})
	})
}

// Archived returns the records of the accounts that had an address.
func (s *Store) Archived(ctx context.Context, email string) (out []billing.Archived, err error) {
	err = s.tx(ctx, func(qs *q.Queries) error {
		rows, err := qs.Archived(ctx, s.finder(email))
		if err != nil {
			return err
		}
		for _, r := range rows {
			raw, err := s.box.Open("archive/"+r.ID.String(), r.Sealed)
			if err != nil {
				return err
			}
			a := billing.Archived{EndsAt: r.EndsAt}
			if err := json.Unmarshal(raw, &a); err != nil {
				return err
			}
			out = append(out, a)
		}
		return nil
	})
	return out, err
}
