package billing

import (
	"context"
	"crypto/rand"
	"errors"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/google/uuid"
)

// Coupon is a code that makes a plan cheaper. With Percent it takes something off a new contract for Months (off a pass:
// once). Without it gives Months of Plan for nothing, with no contract behind it, so that nothing can start to cost money
// by itself.
type Coupon struct {
	Code      string
	Percent   int
	Months    int
	Plan      string // the only one it holds for; empty: every one
	MaxUses   int    // 0: no limit
	Used      int
	Note      string // of the operator
	Until     *time.Time
	CreatedAt time.Time
	By        *uuid.UUID
}

// Free reports whether it gives a plan for nothing.
func (c Coupon) Free() bool { return c.Percent == 0 }

// Holds reports whether it makes an offer cheaper.
func (c Coupon) Holds(o Offer) bool {
	return !c.Free() && o.PriceCents > 0 && (c.Plan == "" || c.Plan == o.Key)
}

// ends is when the free time a code gives is over.
func (c Coupon) ends(from time.Time) time.Time { return from.AddDate(0, c.Months, 0) }

var codeShape = regexp.MustCompile(`^[A-Z0-9-]{3,40}$`)

// normalCode makes one spelling of what people type.
func normalCode(s string) string { return strings.ToUpper(strings.Join(strings.Fields(s), "")) }

// Coupon returns a code that holds right now for a user (uuid.Nil: a visitor); ErrCoupon, ErrCouponUsed.
func (s *Service) Coupon(ctx context.Context, userID uuid.UUID, code string) (Coupon, error) {
	if !s.Enabled() {
		return Coupon{}, ErrOff
	}
	code = normalCode(code)
	if !codeShape.MatchString(code) {
		return Coupon{}, ErrCoupon
	}
	c, mine, err := s.Store.Coupon(ctx, code, userID)
	switch {
	case errors.Is(err, ErrNotFound):
		return c, ErrCoupon
	case err != nil:
		return c, err
	case mine:
		return c, ErrCouponUsed
	case !c.open(s.now()):
		return c, ErrCoupon
	}
	return c, nil
}

func (c Coupon) open(now time.Time) bool {
	return (c.Until == nil || now.Before(*c.Until)) && (c.MaxUses == 0 || c.Used < c.MaxUses)
}

// Redeem gives the user the free months of a code. Someone who pays or has a gift keeps that: ErrRunning.
func (s *Service) Redeem(ctx context.Context, userID uuid.UUID, code string) (until time.Time, err error) {
	c, err := s.Coupon(ctx, userID, code)
	if err != nil {
		return until, err
	}
	if !c.Free() {
		return until, ErrCoupon
	}
	if _, err := s.running(ctx, userID); err == nil {
		return until, ErrRunning
	} else if !errors.Is(err, ErrNoContract) {
		return until, err
	}
	o, err := s.Offer(ctx, c.Plan)
	if err != nil {
		return until, err
	}
	now := s.now()
	until = c.ends(now)
	if err := s.Store.Redeem(ctx, c.Code, userID, o.PerMonth, until, now); err != nil {
		return until, err
	}
	return until, s.Jobs.QueuePlan(ctx, userID)
}

// Coupons are all codes, newest first.
func (s *Service) Coupons(ctx context.Context) ([]Coupon, error) { return s.Store.Coupons(ctx) }

// AddCoupon makes a code; without one of its own it gets one nobody guesses. Once made it can only be ended, because it
// is a promise to whoever has it.
func (s *Service) AddCoupon(ctx context.Context, actor uuid.UUID, c Coupon) (Coupon, error) {
	now := s.now()
	c.Code, c.Note, c.CreatedAt, c.By, c.Used = normalCode(c.Code), strings.TrimSpace(c.Note), now, by(actor), 0
	if c.Code == "" {
		c.Code = randomCode()
	}
	switch {
	case !codeShape.MatchString(c.Code):
		return c, &InvalidError{"code", ReasonFormat}
	case c.Percent < 0 || c.Percent > 99:
		return c, &InvalidError{"percent", ReasonRange}
	case c.Months < 1 || c.Months > 24:
		return c, &InvalidError{"months", ReasonRange}
	case c.MaxUses < 0 || c.MaxUses > 1_000_000:
		return c, &InvalidError{"max_uses", ReasonRange}
	case len(c.Note) > maxNote:
		return c, &InvalidError{"note", ReasonRange}
	case c.Until != nil && !c.Until.After(now):
		return c, &InvalidError{"until", ReasonRange}
	}
	if c.Plan != "" || c.Free() {
		o, err := s.Offer(ctx, c.Plan)
		if errors.Is(err, ErrNoPlan) || err == nil && (o.PriceCents == 0 || c.Free() && o.Pass()) {
			return c, &InvalidError{"plan", ReasonUnknown}
		}
		if err != nil {
			return c, err
		}
	}
	added, err := s.Store.AddCoupon(ctx, c)
	if err == nil && !added {
		err = &InvalidError{"code", ReasonTaken}
	}
	return c, err
}

// EndCoupon stops a code from being used; who used it keeps what it gave. ErrNotFound: there is none, or it has ended.
func (s *Service) EndCoupon(ctx context.Context, code string) error {
	return s.Store.EndCoupon(ctx, normalCode(code), s.now())
}

// letters of a code, without those that look alike.
const letters = "ABCDEFGHJKMNPQRSTUVWXYZ23456789"

func randomCode() string {
	b := make([]byte, 10)
	_, _ = rand.Read(b) // never fails (crypto/rand)
	for i := range b {
		b[i] = letters[int(b[i])%len(letters)]
	}
	return string(slices.Insert(b, 5, '-'))
}

// by is who acted; the command line is nobody.
func by(actor uuid.UUID) *uuid.UUID {
	if actor == uuid.Nil {
		return nil
	}
	return &actor
}
