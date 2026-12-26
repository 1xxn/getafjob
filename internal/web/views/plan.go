package views

import (
	"cmp"
	"context"
	"slices"
	"strings"
	"time"

	"github.com/1xxn/getafjob/internal/billing"
	"github.com/1xxn/getafjob/internal/platform/i18n"
	"github.com/1xxn/getafjob/internal/web/views/ui"
)

// PlanCard is a plan and what the user can do with it.
type PlanCard struct {
	billing.Offer
	Way   string // see billing.Way; empty: it cannot be ordered now
	Yours bool
	Best  bool   // the one that fits the jobs the user could apply to
	Off   int    // the price with the user's code; 0: no code
	Later string // the day it can be ordered from; empty: unknown
}

// price is what it costs with the code.
func (c PlanCard) price() int {
	if c.Off > 0 {
		return c.Off
	}
	return c.PriceCents
}

// each is the price of one application when all are used.
func (c PlanCard) each() int {
	n := c.PerMonth
	if c.Pass() {
		n = n * c.Days / 30
	}
	return (c.price() + n/2) / max(n, 1)
}

// month is what a pass costs in a month.
func (c PlanCard) month() int { return c.price() * 30 / max(c.Days, 1) }

// PlansData lists the plans for a user or a visitor.
type PlansData struct {
	PublicData
	Name     string // of the user; empty: a visitor
	Cards    []PlanCard
	Jobs     int    // of the last 30 days that fit; 0: unknown
	Advice   string // key of the sentence about the plan that fits
	Best     string // its name
	Code     string // of a coupon that holds, or what was typed
	CodeText string
	Free     bool // the code gives a plan for nothing
	Problem  string
	Running  bool // a contract runs
}

func (d PlansData) monthly() []PlanCard {
	return slices.DeleteFunc(slices.Clone(d.Cards), func(c PlanCard) bool { return c.Pass() })
}

func (d PlansData) passes() []PlanCard {
	return slices.DeleteFunc(slices.Clone(d.Cards), func(c PlanCard) bool { return !c.Pass() })
}

// startCards are the plans of the start page, for everybody the same.
func (d PublicData) startCards() PlansData {
	out := PlansData{PublicData: d}
	for _, o := range d.offers() {
		out.Cards = append(out.Cards, PlanCard{Offer: o, Way: billing.WayOrder})
	}
	return out
}

// limit says how many applications a plan holds.
func limit(ctx context.Context, o billing.Offer) string {
	if o.First > o.PerMonth {
		return T(ctx, "billing.limit_first", "n", o.PerMonth, "first", o.First)
	}
	return T(ctx, "billing.limit", "n", o.PerMonth)
}

// orderHref leads to the order page with the code.
func orderHref(key, code string) string {
	if code == "" {
		return "/plans/" + key
	}
	return "/plans/" + key + "?code=" + code
}

// PlanData is the page of the user's own plan.
type PlanData struct {
	Name           string // of the user
	Plan           billing.Plan
	Free           int           // applications a month without a contract
	Next           billing.Offer // the smaller plan that follows; no key: none
	Notice         string
	Bad            bool
	Invoices       []InvoiceRow
	InvoicesFailed bool
}

// InvoiceRow is a bill.
type InvoiceRow struct {
	Number, Date, Amount, URL string
	Back                      string // what was paid back; empty: nothing
	Paid                      bool
}

// state says in words how the plan goes on.
func (d PlanData) state(ctx context.Context) string {
	p := d.Plan
	date := func(t *time.Time) string {
		if t == nil {
			return ""
		}
		return Day(ctx, *t)
	}
	switch p.Status {
	case billing.StatusPass:
		return T(ctx, "billing.mine.pass", "date", date(p.EndsAt), "n", d.Free)
	case billing.StatusGift:
		if p.EndsAt == nil {
			return T(ctx, "billing.mine.gift_open")
		}
		return T(ctx, "billing.mine.gift", "date", date(p.EndsAt), "n", d.Free)
	case billing.StatusEnding:
		return T(ctx, "billing.mine.ends", "date", date(p.EndsAt), "n", d.Free)
	case billing.StatusPastDue:
		return T(ctx, "billing.mine.past_due", "date", date(p.GraceUntil))
	case billing.StatusActive:
		if next := d.Next; next.Key != "" {
			return T(ctx, "billing.mine.next", "date", date(p.RenewsAt), "plan", next.Name, "price", price(ctx, next.PriceCents))
		}
		return T(ctx, "billing.mine.renews", "date", date(p.RenewsAt), "price", price(ctx, p.NextCents))
	}
	return ""
}

func (d PlanData) title(ctx context.Context) string {
	if d.Plan.Status == billing.StatusGift && d.Plan.PerMonth > 0 {
		return T(ctx, "billing.mine.have_gift", "n", d.Plan.PerMonth)
	}
	return T(ctx, "billing.mine.have", "plan", d.Plan.Title(Locale(ctx)))
}

// used says how much of the plan is gone.
func (d PlanData) used(ctx context.Context) string {
	return T(ctx, "billing.mine.of", "n", d.Plan.Used, "limit", d.Plan.PerMonth)
}

// OrderData is the page an order is placed on. Have is the running plan of someone who changes.
type OrderData struct {
	PublicData
	Name      string // of the user
	Offer     billing.Offer
	Have      string
	Switch    bool // Have is a pass this order ends; Back is what comes back of it
	Days      int  // of that pass
	Back      int
	Gift      bool   // what the user has for nothing ends with it
	Today     int    // to pay now, in cents
	From      string // when a smaller plan starts; empty: at once
	At        string // the moment Today was worked out for
	Coupon    billing.Coupon
	Country   string
	Countries []string
	Problem   string
	// What is missing in the form.
	NeedsCheck, NeedsCountry bool
}

func (d OrderData) title(ctx context.Context) string {
	key := "billing.order.title"
	if d.Have != "" && !d.Switch {
		key = "billing.order.change"
	}
	return T(ctx, key, "plan", d.Offer.Title(Locale(ctx)))
}

// first is what the first payment comes to with the code.
func (d OrderData) first() int { return billing.Off(d.Offer.PriceCents, d.Coupon.Percent) }

// row is one line of the summary.
type row struct{ key, text, note string }

// rows sum the order up.
func (d OrderData) rows(ctx context.Context) []row {
	o, l := d.Offer, Locale(ctx)
	out := []row{{"plan", T(ctx, "billing.order.what", "plan", o.Title(l), "n", o.PerMonth), ""}}
	cost := T(ctx, "billing.month", "price", price(ctx, o.PriceCents))
	if o.Pass() {
		cost = T(ctx, "billing.order.once", "price", price(ctx, o.PriceCents))
	}
	out = append(out, row{"price", cost, T(ctx, taxKey(d.PublicData))})
	if d.Coupon.Code != "" {
		out = append(out, row{"code", billing.OffText(l, o, d.Coupon.Percent, d.Coupon.Months), ""})
	}
	today := price(ctx, o.PriceCents)
	switch {
	case d.Have != "" && !d.Switch && d.Today == 0:
		today = T(ctx, "billing.order.nothing")
	case d.Have != "" && !d.Switch:
		today = T(ctx, "billing.order.rest", "price", price(ctx, d.Today))
	case d.Coupon.Code != "":
		today = T(ctx, "billing.order.today_off", "price", price(ctx, d.first()), "full", price(ctx, o.PriceCents))
	}
	start := T(ctx, "billing.order.now")
	if d.From != "" {
		start = T(ctx, "billing.order.later", "date", d.From, "plan", d.Have)
	}
	out = append(out, row{"today", today, ""}, row{"start", start, ""})
	if o.Pass() {
		out = append(out, row{"term", T(ctx, "billing.order.term_pass", "days", o.Days), ""}, row{"notice", T(ctx, "billing.order.notice_pass"), ""})
	} else {
		out = append(out, row{"term", T(ctx, "billing.order.term"), ""}, row{"notice", T(ctx, "billing.order.notice"), ""})
	}
	return append(out, row{"withdraw", T(ctx, "billing.order.withdraw"), ""})
}

// sum repeats right above the button what is ordered at which price for how long: nothing may stand between the two.
func (d OrderData) sum(ctx context.Context) string {
	key := "billing.order.sum"
	if d.Offer.Pass() {
		key = "billing.order.sum_pass"
	}
	return T(ctx, key, "plan", d.Offer.Title(Locale(ctx)), "n", d.Offer.PerMonth, "price", price(ctx, d.Offer.PriceCents))
}

func (d OrderData) countries(ctx context.Context) []ui.Option {
	out := make([]ui.Option, 0, len(d.Countries)+1)
	for _, c := range d.Countries {
		out = append(out, ui.Option{Value: c, Label: T(ctx, "country."+c), Selected: c == d.Country})
	}
	slices.SortFunc(out, func(a, b ui.Option) int { return cmp.Compare(umlauts.Replace(a.Label), umlauts.Replace(b.Label)) })
	if d.Country == "" {
		out = append([]ui.Option{{Label: "", Selected: true}}, out...)
	}
	return out
}

// umlauts puts Ö where people look for it.
var umlauts = strings.NewReplacer("Ä", "A", "Ö", "O", "Ü", "U")

// missing is the text at a field that needs an answer.
func missing(ctx context.Context, bad bool, key string) string {
	if !bad {
		return ""
	}
	return T(ctx, key)
}

// DeclareData is the page to cancel or to withdraw.
type DeclareData struct {
	PublicData
	User                         string // name of the signed-in user
	Kind                         string // billing.KindCancel or KindWithdraw
	Until                        string // of the signed-in user's contract; empty: a form for anybody
	Due                          bool   // a payment is open, so there is no paid time to wait for
	Pass                         bool   // it ends by itself
	Name, Email, Contract, Cause string
	Problem                      string
}

// lead says what the declaration does.
func (d DeclareData) lead(ctx context.Context) string {
	switch {
	case d.Due:
		return T(ctx, "billing.cancel.text_due")
	case d.Pass && d.Kind == billing.KindCancel:
		return T(ctx, "billing.cancel.text_pass", "date", d.Until)
	case d.Until != "":
		return T(ctx, "billing."+d.Kind+".text", "date", d.Until)
	}
	return T(ctx, "billing."+d.Kind+".text_open")
}

// DeclaredData confirms a declaration.
type DeclaredData struct {
	PublicData
	User                                         string
	Kind, Received, Name, Email, Contract, Cause string
	Ends, Refund                                 string // empty: not carried out yet
}

// said are the lines of a confirmation, to print or save.
func (d DeclaredData) said(ctx context.Context) []row {
	out := []row{{"", T(ctx, "billing.declare.name"), d.Name}, {"", T(ctx, "login.email_label"), d.Email}}
	if d.Contract != "" {
		out = append(out, row{"", T(ctx, "billing.declare.contract"), d.Contract})
	}
	if d.Cause != "" {
		out = append(out, row{"", T(ctx, "billing.declare.cause"), d.Cause})
	}
	return out
}

func (d DeclaredData) next(ctx context.Context) string {
	key := "billing.done.open"
	if d.Ends != "" {
		key = "billing.done.mail"
	}
	return T(ctx, key) + " " + T(ctx, "billing.done.save")
}

// PlanBar is what the frame of every page shows of the plan.
type PlanBar struct {
	Title       string
	Used, Limit int
	Due         string // the day a contract ends whose payment is open; empty: none is
}

func (b PlanBar) usage(ctx context.Context) string {
	if b.Limit == 0 {
		return ""
	}
	return T(ctx, "nav.plan_used", "n", b.Used, "limit", b.Limit)
}

// AddressData is the page to change the address of the account.
type AddressData struct {
	Name, Email    string
	New            string // what was typed
	Error          string
	Sent           bool
	Waiting, Until string // an address that waits for its link
	Mail           bool   // links can be sent
}

// DeleteData says what goes with an account.
type DeleteData struct {
	Name        string
	Apps, Open  int
	Address     string // where employers reply to
	Plan, Until string // a contract that runs; empty: none
	Withdraw    bool
	Paid        bool // there was a contract at some time
}

// AcceptedRow is a version of the terms someone agreed to.
type AcceptedRow struct{ Version, At, Text string }

// VersionDay is a version of the terms in words: the day it is from.
func VersionDay(ctx context.Context, version string) string {
	t, err := time.Parse(time.DateOnly, version)
	if err != nil {
		return version
	}
	return i18n.Date(Locale(ctx), t)
}
