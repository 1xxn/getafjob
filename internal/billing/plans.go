// Package billing sells plans: what they cost and allow, ordering, changing, canceling and withdrawing, and the
// monthly limit that follows from it. Without a payment provider there are no plans and no limits.
package billing

import (
	"cmp"
	"context"
	"errors"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/google/uuid"

	"github.com/1xxn/getafjob/internal/platform/i18n"
)

// Offer is a version of a plan people can have. A new price or allowance is a new version and holds for new orders; who
// ordered before keeps theirs.
type Offer struct {
	Key, Name  string
	Version    int
	PerMonth   int // applications in 30 days; the free plan: 0 is no limit
	First      int // the free plan: instead of PerMonth in the first 30 days of an account; 0: the same
	PriceCents int // a month or for the whole pass, everything included; 0: free
	Days       int // a pass: paid once, ends after so many days; 0: goes on month by month
	From       time.Time
	Until      *time.Time // no longer for sale from then on
}

// Pass reports whether it is paid once and ends by itself.
func (o Offer) Pass() bool { return o.Days > 0 }

// Title is the name people read: "Plus", or "Plus for 90 days".
func (o Offer) Title(l i18n.Locale) string {
	if !o.Pass() {
		return o.Name
	}
	return i18n.T(l, "billing.pass", map[string]any{"plan": o.Name, "days": o.Days})
}

// Off is an amount with percent taken off, rounded to the next cent as the provider does.
func Off(cents, percent int) int { return cents - (cents*percent+50)/100 }

// Keys of the plans there are from the start. Free is always there, the others are rows of the table plans.
const (
	Free = "free"
	Plus = "plus"
	Pro  = "pro"
	Pass = "plus90"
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
	o.PerMonth, o.First, err = s.Allowance(ctx)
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

// PlanVersion is a version of a plan as the operator sees it.
type PlanVersion struct {
	Offer
	Contracts int // that run with it
	By        *uuid.UUID
}

// Plans are all versions of all plans for money, by key, the newest first.
func (s *Service) Plans(ctx context.Context) ([]PlanVersion, error) { return s.Store.PlanVersions(ctx) }

// Bounds of a plan. Below 50 cents Stripe takes no payment.
const (
	minCents, maxCents = 50, 1_000_000
	maxPerMonth        = 100_000
	minDays, maxDays   = 7, 366
	maxPlanName        = 40
)

var keyShape = regexp.MustCompile(`^[a-z][a-z0-9_]{1,29}$`)

// SavePlan adds a version of a plan: a new price, allowance or name, or a plan that did not exist. It holds for orders
// from o.From on (zero: now), running contracts keep what they have. Version and Until are worked out here.
func (s *Service) SavePlan(ctx context.Context, actor uuid.UUID, o Offer) (Offer, error) {
	now := s.now()
	if o.From.Before(now) {
		if !o.From.IsZero() {
			return o, &InvalidError{"from", ReasonRange}
		}
		o.From = now
	}
	o.Key, o.Name, o.Until = strings.TrimSpace(o.Key), strings.TrimSpace(o.Name), nil
	switch {
	case !keyShape.MatchString(o.Key) || o.Key == Free: // the free plan is a setting of the operator
		return o, &InvalidError{"key", ReasonFormat}
	case o.Name == "" || len(o.Name) > maxPlanName:
		return o, &InvalidError{"name", ReasonRange}
	case o.PerMonth < 1 || o.PerMonth > maxPerMonth:
		return o, &InvalidError{"per_month", ReasonRange}
	case o.PriceCents < minCents || o.PriceCents > maxCents:
		return o, &InvalidError{"price", ReasonRange}
	case o.Days != 0 && (o.Days < minDays || o.Days > maxDays):
		return o, &InvalidError{"days", ReasonRange}
	}
	err := s.Store.AddOffer(ctx, by(actor), func(list []Offer) (Offer, error) {
		o.Version = 1
		for _, x := range list {
			if x.Key != o.Key {
				continue
			}
			if x.Pass() != o.Pass() { // a contract that goes on cannot become one that ends
				return o, &InvalidError{"days", ReasonUnknown}
			}
			if !x.From.Before(o.From) && (x.Until == nil || x.From.Before(*x.Until)) { // the later version would win at once
				return o, &InvalidError{"from", ReasonRange}
			}
			o.Version = max(o.Version, x.Version+1)
		}
		return o, nil
	})
	s.forget()
	return o, err
}

// EndPlan takes a plan out of sale, with versions still to come; contracts go on. SavePlan brings it back.
func (s *Service) EndPlan(ctx context.Context, key string) error {
	err := s.Store.EndOffer(ctx, key, s.now())
	s.forget()
	return err
}

// forget has the next page read the plans again.
func (s *Service) forget() {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.read = time.Time{}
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
