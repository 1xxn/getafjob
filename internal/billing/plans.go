// Package billing sells plans: what they cost and allow, ordering, changing, canceling and withdrawing, and the
// monthly limit that follows from it. Without a payment provider there are no plans and no limits.
package billing

import (
	"cmp"
	"context"
	"errors"
	"slices"
	"time"
)

// Offer is a version of a plan people can have. A new price or allowance is a new version and holds for new orders; who
// ordered before keeps theirs.
type Offer struct {
	Key, Name  string
	Version    int
	PerMonth   int // applications in 30 days; the free plan: 0 is no limit
	PriceCents int // a month, everything included; 0: free
	From       time.Time
	Until      *time.Time // no longer for sale from then on
}

// Keys of the plans there are from the start. Free is always there, the others are rows of the table plans.
const (
	Free = "free"
	Plus = "plus"
	Pro  = "pro"
)

// Rules around a contract.
const (
	// Grace is how long a plan goes on after a payment failed.
	Grace = 14 * 24 * time.Hour
	// WithdrawalDays is the statutory period of consumers. The function stays open withdrawalSlack longer, because a
	// period that ends on a weekend or holiday lasts until the next working day.
	WithdrawalDays  = 14
	withdrawalSlack = 4
	// maxWithdrawals within a year; after that a new order needs the operator. A withdrawal costs only the days used,
	// so ordering and withdrawing again and again would be a plan for almost nothing.
	maxWithdrawals = 2
	// renewalMargin is how long the limit outlives the paid period, so that a late webhook takes nothing away.
	renewalMargin = 3 * 24 * time.Hour
	// orderTTL is how long an order waits for its payment.
	orderTTL = time.Hour
)

// catalogFor is how long a read of the plans holds.
const catalogFor = 10 * time.Second

// catalog are all versions of the plans for money.
func (s *Service) catalog(ctx context.Context) ([]Offer, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if !s.read.IsZero() && s.now().Sub(s.read) < catalogFor {
		return s.offers, nil
	}
	list, err := s.Store.Offers(ctx)
	if err != nil {
		if len(s.offers) > 0 { // better a price of a minute ago than no page; the order checks it again
			return s.offers, nil
		}
		return nil, err
	}
	s.offers, s.read = list, s.now()
	return list, nil
}

// Offers are the plans for sale right now, the free one first, then by price.
func (s *Service) Offers(ctx context.Context) ([]Offer, error) {
	list, err := s.catalog(ctx)
	if err != nil {
		return nil, err
	}
	free, err := s.free(ctx)
	if err != nil {
		return nil, err
	}
	now, latest := s.now(), map[string]Offer{}
	for _, o := range list {
		if !o.From.After(now) && o.Version > latest[o.Key].Version {
			latest[o.Key] = o
		}
	}
	out := []Offer{free}
	for _, o := range latest {
		if o.Until == nil || now.Before(*o.Until) {
			out = append(out, o)
		}
	}
	slices.SortFunc(out, func(a, b Offer) int { return cmp.Or(a.PriceCents-b.PriceCents, cmp.Compare(a.Key, b.Key)) })
	return out, nil
}

// free is the plan of everybody without a contract.
func (s *Service) free(ctx context.Context) (Offer, error) {
	o := Offer{Key: Free, Name: "Free"}
	if s.Allowance == nil {
		return o, nil
	}
	var err error
	o.PerMonth, err = s.Allowance(ctx)
	return o, err
}

// Offer returns the plan for sale under a key; ErrNoPlan.
func (s *Service) Offer(ctx context.Context, key string) (Offer, error) {
	list, err := s.Offers(ctx)
	if err != nil {
		return Offer{}, err
	}
	i := slices.IndexFunc(list, func(o Offer) bool { return o.Key == key })
	if i < 0 {
		return Offer{}, ErrNoPlan
	}
	return list[i], nil
}

// version returns a plan as it was ordered. One that is not known (made by hand at the provider) gives what the free
// plan gives.
func (s *Service) version(ctx context.Context, key string, version int) (Offer, error) {
	list, err := s.catalog(ctx)
	if err != nil {
		return Offer{}, err
	}
	i := slices.IndexFunc(list, func(o Offer) bool { return o.Key == key && o.Version == version })
	if i >= 0 {
		return list[i], nil
	}
	o, err := s.free(ctx)
	o.Key, o.Name = key, key
	return o, err
}

// ordered finds the version behind what the provider says: the one of the order, else the latest at that price.
func (s *Service) ordered(ctx context.Context, sub Subscription) (Offer, error) {
	if o, err := s.Store.Order(ctx, sub.OrderID); err == nil && o.Plan == sub.Plan {
		return s.version(ctx, o.Plan, o.Version)
	} else if err != nil && !errors.Is(err, ErrNotFound) {
		return Offer{}, err
	}
	list, err := s.catalog(ctx)
	if err != nil {
		return Offer{}, err
	}
	best := 0
	for _, o := range list {
		if o.Key == sub.Plan && (o.PriceCents == sub.PriceCents || best == 0) && o.Version > best {
			best = o.Version
		}
	}
	return s.version(ctx, sub.Plan, best)
}
