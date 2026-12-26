package views

import (
	"context"
	"slices"
	"time"

	"github.com/google/uuid"

	"github.com/1xxn/getafjob/internal/billing"
	"github.com/1xxn/getafjob/internal/operator"
	"github.com/1xxn/getafjob/internal/platform/i18n"
	"github.com/1xxn/getafjob/internal/web/views/ui"
)

// MoneyData is how the business does.
type MoneyData struct {
	Name    string
	Off     bool // nothing is sold here
	Numbers billing.Numbers
	Offers  []billing.Offer
	Days    []operator.Day
}

func (d MoneyData) paying() (n int) {
	for _, x := range d.Numbers.Paying {
		n += x
	}
	return n
}

// waits is how many things need a person.
func (d MoneyData) waits() int {
	n := len(d.Numbers.Declared)
	if d.Numbers.PastDue > 0 {
		n++
	}
	if d.Numbers.Stuck > 0 {
		n++
	}
	return n
}

func (d MoneyData) headline(ctx context.Context) string {
	switch n := d.paying(); {
	case d.Off:
		return T(ctx, "admin.money.off")
	case n == 0:
		return T(ctx, "admin.money.nobody")
	default:
		return T(ctx, "admin.money.revenue", "money", Money(ctx, d.Numbers.Cents), "n", Number(ctx, n), "count", n)
	}
}

func (d MoneyData) lead(ctx context.Context) string {
	switch {
	case d.Off:
		return T(ctx, "admin.money.off_text")
	case d.Numbers.Ending > 0:
		return T(ctx, "admin.money.ending", "n", Number(ctx, d.Numbers.Ending), "count", d.Numbers.Ending)
	}
	return ""
}

func (d MoneyData) sold() (out []billing.Offer) {
	for _, o := range d.Offers {
		if o.PriceCents > 0 {
			out = append(out, o)
		}
	}
	return out
}

func perMonth(ctx context.Context, n int) string {
	if n == 0 {
		return T(ctx, "admin.money.no_limit")
	}
	return T(ctx, "admin.money.per_month", "n", Number(ctx, n))
}

func planOr(ctx context.Context, o billing.Offer) string {
	if o.PriceCents == 0 {
		return T(ctx, "admin.money.free_plan")
	}
	return o.Title(Locale(ctx))
}

// PlansConsoleData are the plans with all their versions.
type PlansConsoleData struct {
	Name     string
	Versions []billing.PlanVersion // by key, the newest first
	Form     Form
	Now      time.Time
}

// planGroup is a plan with its versions, the newest first.
type planGroup struct {
	Key      string
	Versions []billing.PlanVersion
}

func (d PlansConsoleData) groups() (out []planGroup) {
	for _, v := range d.Versions {
		if len(out) == 0 || out[len(out)-1].Key != v.Key {
			out = append(out, planGroup{Key: v.Key})
		}
		out[len(out)-1].Versions = append(out[len(out)-1].Versions, v)
	}
	return out
}

func (d PlansConsoleData) sold(g planGroup) bool {
	return g.Versions[0].Until == nil || g.Versions[0].Until.After(d.Now)
}

func (d PlansConsoleData) headline(ctx context.Context) string {
	n := 0
	for _, g := range d.groups() {
		if d.sold(g) {
			n++
		}
	}
	if n == 0 {
		return T(ctx, "admin.plans.none")
	}
	return T(ctx, "admin.plans.sold", "n", n)
}

// state is whether a version is sold: now, from a day on, or no longer.
func (d PlansConsoleData) state(ctx context.Context, g planGroup, i int) ui.StatusProps {
	v := g.Versions[i]
	switch {
	case v.From.After(d.Now):
		return ui.StatusProps{Label: T(ctx, "admin.plans.from", "date", Date(ctx, v.From)), Tone: ui.Info}
	case v.Until != nil && !v.Until.After(d.Now), i > 0 && !g.Versions[i-1].From.After(d.Now):
		return ui.StatusProps{Label: T(ctx, "admin.plans.old")}
	}
	return ui.StatusProps{Label: T(ctx, "admin.plans.now"), Tone: ui.Success}
}

// form is the form for a new version of a plan: what was typed for it, or what holds now.
func (d PlansConsoleData) form(g planGroup) Form {
	if g.Key == d.Form.Values["key"] && len(d.Form.Errors) > 0 {
		return d.Form
	}
	if len(g.Versions) == 0 {
		return Form{}
	}
	v := g.Versions[0]
	return Form{Values: map[string]string{"key": v.Key, "name": v.Name, "per_month": itoa(v.PerMonth), "price": i18n.Decimal(v.PriceCents), "days": itoa(v.Days)}}
}

// strange reports that what was typed belongs to no plan there is: it is of the form for a new one.
func (d PlansConsoleData) strange() bool {
	return len(d.Form.Errors) > 0 && !slices.ContainsFunc(d.Versions, func(v billing.PlanVersion) bool { return v.Key == d.Form.Values["key"] })
}

func offerPrice(ctx context.Context, o billing.Offer) string {
	if o.Pass() {
		return T(ctx, "admin.plans.once", "price", price(ctx, o.PriceCents), "days", o.Days)
	}
	return T(ctx, "admin.customer.price", "price", price(ctx, o.PriceCents))
}

// CodesData are the codes that make something cheaper.
type CodesData struct {
	Name   string
	Base   string
	List   []billing.Coupon
	Offers []billing.Offer
	Form   Form
	Now    time.Time
}

func (d CodesData) runs(c billing.Coupon) bool {
	return (c.Until == nil || c.Until.After(d.Now)) && (c.MaxUses == 0 || c.Used < c.MaxUses)
}

func (d CodesData) headline(ctx context.Context) string {
	n := 0
	for _, c := range d.List {
		if d.runs(c) {
			n++
		}
	}
	if n == 0 {
		return T(ctx, "admin.codes.none")
	}
	return T(ctx, "admin.codes.running", "n", n)
}

func (d CodesData) gives(ctx context.Context, c billing.Coupon) string {
	plan := T(ctx, "admin.codes.every_plan")
	for _, o := range d.Offers {
		if o.Key == c.Plan {
			plan = o.Title(Locale(ctx))
		}
	}
	if c.Free() {
		return T(ctx, "admin.codes.free", "n", c.Months, "plan", plan)
	}
	return T(ctx, "admin.codes.percent", "share", c.Percent, "n", c.Months, "plan", plan)
}

func (d CodesData) used(ctx context.Context, c billing.Coupon) string {
	t := T(ctx, "admin.codes.used", "n", Number(ctx, c.Used), "count", c.Used)
	if c.MaxUses > 0 {
		t = T(ctx, "admin.codes.used_of", "n", Number(ctx, c.Used), "of", Number(ctx, c.MaxUses))
	}
	if c.Until != nil {
		t += " · " + T(ctx, "admin.codes.until", "date", Date(ctx, c.Until.Add(-time.Second)))
	}
	if c.Note != "" {
		t += " · " + c.Note
	}
	return t
}

func (d CodesData) plans(ctx context.Context) []ui.Option {
	out := []ui.Option{{Label: UpperFirst(T(ctx, "admin.codes.every_plan"))}}
	for _, o := range d.Offers {
		if o.PriceCents > 0 {
			out = append(out, ui.Option{Value: o.Key, Label: o.Title(Locale(ctx)), Selected: d.Form.Values["plan"] == o.Key})
		}
	}
	return out
}

// RecordsData is what is kept of the contracts of accounts that are gone.
type RecordsData struct {
	Name, Address string
	Asked         bool
	List          []billing.Archived
}

// BillsData are the bills of a customer.
type BillsData struct {
	Name, ID, Customer string
	Bills              []billing.Invoice
	Refunds            []billing.Refund
	Silent             bool // the payment provider did not answer
	Form               Form
	NewID              func() uuid.UUID
}

func (d BillsData) headline(ctx context.Context) string {
	paid := 0
	for _, b := range d.Bills {
		if b.Paid {
			paid += b.Cents - b.Refunded
		}
	}
	if d.Silent {
		return T(ctx, "admin.bills.silent")
	}
	if len(d.Bills) == 0 {
		return T(ctx, "admin.bills.none", "name", d.Customer)
	}
	return T(ctx, "admin.bills.paid", "name", d.Customer, "money", price(ctx, paid))
}

func (d BillsData) form(b billing.Invoice) Form {
	if d.Form.Values["invoice"] == b.ID {
		return d.Form
	}
	return Form{Values: map[string]string{"cents": i18n.Decimal(b.Cents - b.Refunded)}}
}
