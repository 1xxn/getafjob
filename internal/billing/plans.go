// Package billing sells plans: what they cost and allow, ordering, changing, canceling and withdrawing, and the
// monthly limit that follows from it. Without a payment provider there are no plans and no limits.
package billing

import (
	"slices"
	"time"
)

// Offer is a plan people can have.
type Offer struct {
	Key, Name  string
	PerMonth   int // applications in 30 days
	PriceCents int // a month, everything included; 0: free
}

// Keys of the plans.
const (
	Free = "free"
	Plus = "plus"
	Pro  = "pro"
)

// Offers are the plans, smallest first. This is the one place for numbers and prices: a new price applies to new
// orders, people who ordered before keep theirs.
var Offers = []Offer{
	{Key: Free, Name: "Free", PerMonth: 5},
	{Key: Plus, Name: "Plus", PerMonth: 60, PriceCents: 1900},
	{Key: Pro, Name: "Pro", PerMonth: 200, PriceCents: 3900},
}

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

// OfferByKey returns a plan.
func OfferByKey(key string) (Offer, bool) {
	i := slices.IndexFunc(Offers, func(o Offer) bool { return o.Key == key })
	if i < 0 {
		return Offer{}, false
	}
	return Offers[i], true
}

// perMonth is the limit of a plan; an unknown one (renamed since) counts as the free one.
func perMonth(key string) int {
	if o, ok := OfferByKey(key); ok {
		return o.PerMonth
	}
	return Offers[0].PerMonth
}
