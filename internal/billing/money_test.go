package billing_test

import (
	"context"
	"errors"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/1xxn/getafjob/internal/billing"
	"github.com/1xxn/getafjob/internal/platform/db"
	"github.com/1xxn/getafjob/internal/platform/i18n"
)

func (s *shop) sweep() {
	s.t.Helper()
	if err := s.svc.Sweep(s.t.Context()); err != nil {
		s.t.Fatal(err)
	}
	s.run()
}

func (s *shop) sql(query string, args ...any) (n int) {
	s.t.Helper()
	if err := db.InSystemTx(s.t.Context(), s.pool, func(tx pgx.Tx) error { return tx.QueryRow(s.t.Context(), query, args...).Scan(&n) }); err != nil {
		s.t.Fatal(err)
	}
	return n
}

func invalid(t *testing.T, err error, field string) {
	t.Helper()
	var x *billing.InvalidError
	if !errors.As(err, &x) || x.Field != field {
		t.Fatalf("got %v, want a problem with %s", err, field)
	}
}

// A pass is paid once, tells before its end and ends by itself.
func TestPass(t *testing.T) {
	s := open(t)
	u := s.user("max", i18n.DE)
	s.order(u, billing.Pass)
	p := s.want(u, billing.Pass, billing.StatusPass, 60)
	if p.RenewsAt != nil || p.EndsAt == nil || !p.EndsAt.Equal(s.at.AddDate(0, 0, 90)) || p.PriceCents != 4500 || p.Title(i18n.DE) != "Plus für 90 Tage" {
		t.Fatalf("pass %+v", p)
	}
	s.last("max@example.org", "Plus für 90 Tage", "einmalig 45\u00a0€", "bis zum 1. März 2027", "Widerrufsbelehrung")
	if !slices.Contains(s.planned, u) {
		t.Error("what waits for room was not looked at again")
	}
	if n := s.sql("SELECT month_cents FROM billing_subscriptions WHERE user_id = $1", u); n != 1500 {
		t.Errorf("a month brings %d", n)
	}
	for _, k := range []string{billing.Plus, billing.Pass} { // the same or a smaller plan has to wait
		if _, err := s.svc.Checkout(t.Context(), u, billing.Request{Plan: k, Country: "DE"}); err == nil {
			t.Errorf("%s ordered beside a pass", k)
		}
	}
	s.later(82 * day)
	s.sweep()
	if len(s.mails) != 1 {
		t.Fatalf("%d mails after 82 days", len(s.mails))
	}
	s.later(2 * day)
	s.sweep()
	s.sweep()
	if s.last("max@example.org", "Dein Tarif endet am 1. März 2027", "5 Bewerbungen"); len(s.mails) != 2 {
		t.Fatalf("%d mails after 84 days", len(s.mails))
	}
	s.later(7 * day)
	s.sweep()
	s.want(u, billing.Free, billing.StatusFree, 5)
	if len(s.mails) != 2 || len(s.stripe.Refunds()) != 0 {
		t.Fatalf("%d mails, refunds %+v after the end", len(s.mails), s.stripe.Refunds())
	}
	if bills, err := s.svc.Invoices(t.Context(), u); err != nil || len(bills) != 1 || bills[0].Cents != 4500 {
		t.Fatalf("bills %+v, %v", bills, err)
	}
	s.order(u, billing.Plus) // and then anything again
}

func TestWithdrawFromPass(t *testing.T) {
	s := open(t)
	u := s.user("max", i18n.EN)
	s.order(u, billing.Pass)
	s.later(9*day + time.Hour)
	d, err := s.svc.Withdraw(t.Context(), u)
	if err != nil || d.Refund != 4500-4500*9/90 {
		t.Fatalf("withdrawn %+v, %v", d, err)
	}
	s.run()
	s.want(u, billing.Free, billing.StatusFree, 5)
	s.sweep()
	if r, err := s.svc.Refunds(t.Context(), u); err != nil || len(r) != 1 || r[0].Reason != billing.RefundWithdrawal || r[0].Cents != 4050 {
		t.Fatalf("refunds %+v, %v", r, err)
	}
}

// Who needs more than their pass gives orders the larger plan and gets the rest of the pass back.
func TestLargerPlanTakesThePlaceOfAPass(t *testing.T) {
	s := open(t)
	u := s.user("max", i18n.EN)
	s.order(u, billing.Pass)
	s.later(30*day + time.Hour)
	s.order(u, billing.Pro)
	s.want(u, billing.Pro, billing.StatusActive, 200)
	if r := s.stripe.Refunds(); len(r) != 1 || r[0].Cents != 3000 {
		t.Fatalf("refunds %+v", r)
	}
	for _, c := range s.calls { // calls come again
		s.stripe.Replay(c)
	}
	s.run()
	s.sweep()
	if len(s.stripe.Refunds()) != 1 {
		t.Fatal("paid back twice")
	}
	s.want(u, billing.Pro, billing.StatusActive, 200)
	if _, _, err := s.svc.Quote(t.Context(), u, billing.Pass); !errors.Is(err, billing.ErrRunning) {
		t.Fatalf("a pass beside a contract: %v", err)
	}
}

func TestPercentCode(t *testing.T) {
	s := open(t)
	actor := uuid.New()
	c, err := s.svc.AddCoupon(t.Context(), actor, billing.Coupon{Code: " winter 50", Percent: 50, Months: 2, MaxUses: 1})
	if err != nil || c.Code != "WINTER50" {
		t.Fatalf("code %+v, %v", c, err)
	}
	u, late := s.user("max", i18n.DE), s.user("erika", i18n.DE)
	s.order(u, billing.Plus, "winter50")
	s.last("max@example.org", "19\u00a0€ im Monat, Endpreis", "50 % weniger für 2 Monate, also 9,50\u00a0€ im Monat")
	if p := s.want(u, billing.Plus, billing.StatusActive, 60); p.PriceCents != 1900 || p.NextCents != 950 {
		t.Fatalf("plan %+v", p)
	}
	if n, err := s.svc.Numbers(t.Context()); err != nil || n.Cents != 950 {
		t.Fatalf("numbers %+v, %v", n, err)
	}
	for _, x := range []struct {
		who  uuid.UUID
		want error
	}{{u, billing.ErrCouponUsed}, {late, billing.ErrCoupon}, {uuid.Nil, billing.ErrCoupon}} {
		if _, err := s.svc.Coupon(t.Context(), x.who, "WINTER50"); !errors.Is(err, x.want) {
			t.Errorf("%v, want %v", err, x.want)
		}
	}
	s.later(32 * day)
	if p := s.plan(u); p.NextCents != 1900 {
		t.Fatalf("the third month costs %d", p.NextCents)
	}
	s.later(31 * day)
	bills, err := s.svc.Invoices(t.Context(), u)
	if err != nil || len(bills) != 3 || bills[0].Cents != 1900 || bills[1].Cents != 950 || bills[2].Cents != 950 {
		t.Fatalf("bills %+v, %v", bills, err)
	}
	// Off a pass it is taken once.
	if _, err := s.svc.AddCoupon(t.Context(), actor, billing.Coupon{Code: "PASS20", Percent: 20, Months: 1, Plan: billing.Pass}); err != nil {
		t.Fatal(err)
	}
	if _, err := s.svc.Checkout(t.Context(), late, billing.Request{Plan: billing.Plus, Country: "DE", Coupon: "PASS20"}); !errors.Is(err, billing.ErrCoupon) {
		t.Fatalf("a code for another plan: %v", err)
	}
	s.order(late, billing.Pass, "PASS20")
	if p := s.want(late, billing.Pass, billing.StatusPass, 60); p.PriceCents != 3600 {
		t.Fatalf("pass %+v", p)
	}
}

func TestFreeMonths(t *testing.T) {
	s := open(t)
	u := s.user("max", i18n.EN)
	if _, err := s.svc.AddCoupon(t.Context(), uuid.New(), billing.Coupon{Code: "FRIENDS", Months: 2, Plan: billing.Plus}); err != nil {
		t.Fatal(err)
	}
	if _, err := s.svc.Checkout(t.Context(), u, billing.Request{Plan: billing.Plus, Country: "DE", Coupon: "FRIENDS"}); !errors.Is(err, billing.ErrCoupon) {
		t.Fatalf("free months with a contract that costs: %v", err)
	}
	until, err := s.svc.Redeem(t.Context(), u, "friends")
	if err != nil || !until.Equal(s.at.AddDate(0, 2, 0)) {
		t.Fatalf("until %v, %v", until, err)
	}
	if p := s.want(u, billing.Free, billing.StatusGift, 60); p.EndsAt == nil || !p.EndsAt.Equal(until) || p.Paid() {
		t.Fatalf("plan %+v", p)
	}
	if _, err := s.svc.Redeem(t.Context(), u, "FRIENDS"); !errors.Is(err, billing.ErrCouponUsed) {
		t.Fatalf("twice: %v", err)
	}
	s.order(u, billing.Pro) // a contract takes its place
	s.want(u, billing.Pro, billing.StatusActive, 200)

	other := s.user("erika", i18n.EN)
	if err := s.svc.EndCoupon(t.Context(), "friends"); err != nil {
		t.Fatal(err)
	}
	if _, err := s.svc.Redeem(t.Context(), other, "FRIENDS"); !errors.Is(err, billing.ErrCoupon) {
		t.Fatalf("after its end: %v", err)
	}
	if err := s.svc.EndCoupon(t.Context(), "FRIENDS"); !errors.Is(err, billing.ErrNotFound) {
		t.Fatalf("ended twice: %v", err)
	}
	late := s.user("moritz", i18n.EN)
	if _, err := s.svc.AddCoupon(t.Context(), uuid.New(), billing.Coupon{Code: "AGAIN", Months: 1, Plan: billing.Plus}); err != nil {
		t.Fatal(err)
	}
	if _, err := s.svc.Redeem(t.Context(), late, "AGAIN"); err != nil {
		t.Fatal(err)
	}
	s.later(32 * day)
	s.want(late, billing.Free, billing.StatusFree, 5) // over by itself
}

func TestCodesThatMakeNoSense(t *testing.T) {
	s := open(t)
	for field, c := range map[string]billing.Coupon{"code": {Code: "a!", Percent: 5, Months: 1}, "percent": {Percent: 100, Months: 1}, "months": {Percent: 10},
		"plan": {Months: 2, Plan: billing.Pass}, "until": {Percent: 10, Months: 1, Until: &s.at}} {
		_, err := s.svc.AddCoupon(t.Context(), uuid.New(), c)
		invalid(t, err, field)
	}
	c, err := s.svc.AddCoupon(t.Context(), uuid.New(), billing.Coupon{Percent: 10, Months: 1})
	if err != nil || len(c.Code) != 11 {
		t.Fatalf("made up %+v, %v", c, err)
	}
	_, err = s.svc.AddCoupon(t.Context(), uuid.New(), c)
	invalid(t, err, "code")
	if list, err := s.svc.Coupons(t.Context()); err != nil || len(list) != 1 {
		t.Fatalf("codes %+v, %v", list, err)
	}
}

func TestOperatorRefund(t *testing.T) {
	s := open(t)
	u := s.user("max", i18n.DE)
	s.order(u, billing.Plus)
	bills, err := s.svc.Invoices(t.Context(), u)
	if err != nil {
		t.Fatal(err)
	}
	q := billing.RefundRequest{ID: uuid.New(), UserID: u, Invoice: bills[0].ID, Cents: 500, Note: "goodwill", By: uuid.New()}
	for range 2 { // the button twice
		if r, err := s.svc.Refund(t.Context(), q); err != nil || r.ProviderID == "" || r.Cents != 500 {
			t.Fatalf("refund %+v, %v", r, err)
		}
		s.run()
	}
	if s.last("max@example.org", "Du bekommst 5\u00a0€ zurück"); len(s.mails) != 2 || len(s.stripe.Refunds()) != 1 {
		t.Fatalf("%d mails, refunds %+v", len(s.mails), s.stripe.Refunds())
	}
	s.want(u, billing.Plus, billing.StatusActive, 60)
	if bills, err = s.svc.Invoices(t.Context(), u); err != nil || bills[0].Refunded != 500 {
		t.Fatalf("bills %+v, %v", bills, err)
	}
	q.ID, q.Cents = uuid.New(), 1401
	_, err = s.svc.Refund(t.Context(), q)
	invalid(t, err, "cents")
	q.Note, q.Cents = " ", 100
	_, err = s.svc.Refund(t.Context(), q)
	invalid(t, err, "note")

	// Made in the dashboard of the provider: the call brings it, and the customer hears of it.
	c, err := s.svc.Store.CustomerID(t.Context(), u)
	if err != nil {
		t.Fatal(err)
	}
	s.stripe.RefundByHand(c, 300)
	s.run()
	s.last("max@example.org", "3\u00a0€")
	// The call got lost: the sweep brings it.
	s.lost = true
	s.stripe.RefundByHand(c, 100)
	s.run()
	s.lost = false
	s.sweep()
	s.sweep()
	list, err := s.svc.Refunds(t.Context(), u)
	if err != nil || len(list) != 3 || len(s.mails) != 4 {
		t.Fatalf("refunds %+v, %d mails, %v", list, len(s.mails), err)
	}
	// What went back before does not go back again with the withdrawal.
	if d, err := s.svc.Withdraw(t.Context(), u); err != nil || d.Refund != 1000 {
		t.Fatalf("withdrawn %+v, %v", d, err)
	}
	s.sweep()
	if n := s.sql("SELECT sum(cents) FROM billing_refunds"); n != 1900 {
		t.Fatalf("%d cents went back", n)
	}
}

func TestRefundAndEnd(t *testing.T) {
	s := open(t)
	u := s.user("max", i18n.DE)
	s.order(u, billing.Pass)
	bills, err := s.svc.Invoices(t.Context(), u)
	if err != nil {
		t.Fatal(err)
	}
	q := billing.RefundRequest{ID: uuid.New(), UserID: u, Invoice: bills[0].ID, Cents: 4500, Note: "ordered by mistake", By: uuid.New(), End: true}
	for range 2 {
		if _, err := s.svc.Refund(t.Context(), q); err != nil {
			t.Fatal(err)
		}
		s.run()
	}
	s.want(u, billing.Free, billing.StatusFree, 5)
	if s.last("max@example.org", "45\u00a0€", "keinen bezahlten Tarif mehr"); len(s.stripe.Refunds()) != 1 {
		t.Fatalf("refunds %+v", s.stripe.Refunds())
	}
}

// Reminders come on days 3, 7 and 12, each once, and stop with the payment.
func TestReminders(t *testing.T) {
	s := open(t)
	u, paid := s.user("max", i18n.DE), s.user("erika", i18n.DE)
	s.order(u, billing.Plus)
	s.order(paid, billing.Plus)
	s.stripe.Decline(true)
	s.later(31*day + time.Hour)
	s.want(u, billing.Plus, billing.StatusPastDue, 60)
	var got []string
	for d := range 16 {
		if d == 5 { // one of them has a new card
			c, err := s.svc.Store.CustomerID(t.Context(), paid)
			if err != nil {
				t.Fatal(err)
			}
			s.stripe.Works(c)
			s.stripe.Retry()
			s.run()
		}
		before := len(s.mails)
		s.sweep()
		s.sweep()
		for _, m := range s.mails[before:] {
			got = append(got, strings.TrimSuffix(m.to, "@example.org")+" "+m.Subject)
		}
		s.later(day)
	}
	want := []string{"Deine Zahlung ist noch offen", "Deine Zahlung ist noch offen", "Dein Tarif endet am 15. Januar 2027", "Dein Tarif ist beendet"}
	of := func(name string) (out []string) {
		for _, x := range got {
			if n, subject, _ := strings.Cut(x, " "); n == name {
				out = append(out, subject)
			}
		}
		return out
	}
	if !slices.Equal(of("max"), want) || !slices.Equal(of("erika"), want[:1]) {
		t.Fatalf("mails %q", got)
	}
	s.want(u, billing.Free, billing.StatusFree, 5)
	s.want(paid, billing.Plus, billing.StatusActive, 60)
	if text := s.mails[slices.IndexFunc(s.mails, func(m sentMail) bool { return m.Subject == want[0] })].Text; !strings.Contains(text, "https://jobs.example.org/plan/payment") {
		t.Errorf("no way to the payment method:\n%s", text)
	}
}

func TestCountryIsKept(t *testing.T) {
	s := open(t)
	u := s.user("max", i18n.EN)
	if _, err := s.svc.Checkout(t.Context(), u, billing.Request{Plan: billing.Plus, Country: "US"}); !errors.Is(err, billing.ErrCountry) {
		t.Fatalf("an order from where nothing is sold: %v", err)
	}
	s.stripe.Country = "AT"
	s.order(u, billing.Plus)
	r, err := s.svc.Record(t.Context(), u)
	if err != nil || len(r.Orders) != 1 || r.Orders[0].Country != "DE" || r.Orders[0].PaidCountry != "AT" {
		t.Fatalf("record %+v, %v", r, err)
	}
	c, err := s.svc.Store.CustomerID(t.Context(), u)
	if err != nil || s.stripe.Customer(c).Get("address[country]") != "DE" {
		t.Fatalf("customer %v, %v", s.stripe.Customer(c), err)
	}
	s.users[u] = billing.Contact{UserID: u, Email: "neu@example.org", Name: "Max"}
	if err := s.svc.ContactChanged(t.Context(), u); err != nil || s.stripe.Customer(c).Get("email") != "neu@example.org" || s.stripe.Customer(c).Get("address[country]") != "DE" {
		t.Fatalf("customer %v, %v", s.stripe.Customer(c), err)
	}
}

// The record outlives the account, is found by the address only and goes at its end.
func TestArchive(t *testing.T) {
	s := open(t)
	u, none := s.user("max", i18n.DE), s.user("erika", i18n.DE)
	s.order(u, billing.Plus)
	open, err := s.svc.Checkout(t.Context(), none, billing.Request{Plan: billing.Plus, Country: "DE"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.svc.Cancel(t.Context(), u); err != nil {
		t.Fatal(err)
	}
	s.svc.Years = func(context.Context) (int, error) { return 6, nil }
	for _, id := range []uuid.UUID{u, u, none} { // the deletion was tried twice
		if kept, err := s.svc.Close(t.Context(), id); err != nil || kept != (id == u) {
			t.Fatal(kept, err)
		}
	}
	if _, ok := s.stripe.Pay(open[strings.LastIndex(open, "/")+1:]); ok {
		t.Error("a deleted account can still pay")
	}
	s.sql("WITH d AS (DELETE FROM users RETURNING 1) SELECT count(*) FROM d")
	clear(s.users)
	list, err := s.svc.Archived(t.Context(), " Max@Example.org")
	if err != nil || len(list) != 1 {
		t.Fatalf("records %+v, %v", list, err)
	}
	a := list[0]
	if a.Name != "max" || len(a.Orders) != 1 || a.Orders[0].PriceCents != 1900 || a.Orders[0].TermsVersion == "" || len(a.Declarations) != 1 || len(a.Bills) != 1 || len(a.Accepted) != 1 {
		t.Fatalf("record %+v", a)
	}
	if want := time.Date(2033, 1, 1, 0, 0, 0, 0, time.UTC); !a.EndsAt.Equal(want) {
		t.Fatalf("until %v", a.EndsAt)
	}
	if n := s.sql("SELECT count(*) FROM billing_archive WHERE position('example' IN encode(sealed, 'escape')) > 0"); n != 0 {
		t.Error("the record can be read")
	}
	if n := s.sql("SELECT count(*) FROM billing_archive"); n != 1 {
		t.Errorf("%d records", n)
	}
	s.at = time.Date(2033, 1, 2, 0, 0, 0, 0, time.UTC)
	s.sweep()
	if list, err := s.svc.Archived(t.Context(), "max@example.org"); err != nil || len(list) != 0 {
		t.Fatalf("after its end %+v, %v", list, err)
	}
}

func TestEditPlans(t *testing.T) {
	s := open(t)
	u := s.user("max", i18n.EN)
	s.order(u, billing.Plus)
	good := billing.Offer{Key: billing.Plus, Name: "Plus", PerMonth: 80, PriceCents: 2100, From: s.at.Add(day)}
	for field, change := range map[string]func(*billing.Offer){"key": func(o *billing.Offer) { o.Key = billing.Free }, "name": func(o *billing.Offer) { o.Name = " " },
		"per_month": func(o *billing.Offer) { o.PerMonth = 0 }, "price": func(o *billing.Offer) { o.PriceCents = 49 }, "days": func(o *billing.Offer) { o.Days = 30 },
		"from": func(o *billing.Offer) { o.From = s.at.Add(-day) }} {
		o := good
		change(&o)
		_, err := s.svc.SavePlan(t.Context(), uuid.New(), o)
		invalid(t, err, field)
	}
	if o, err := s.svc.SavePlan(t.Context(), uuid.New(), good); err != nil || o.Version != 2 {
		t.Fatalf("saved %+v, %v", o, err)
	}
	early := good
	early.From = time.Time{}
	_, err := s.svc.SavePlan(t.Context(), uuid.New(), early) // the later one would never come
	invalid(t, err, "from")
	if o, err := s.svc.Offer(t.Context(), billing.Plus); err != nil || o.PriceCents != 1900 {
		t.Fatalf("already for sale %+v, %v", o, err)
	}
	s.later(day + time.Minute)
	if o, err := s.svc.Offer(t.Context(), billing.Plus); err != nil || o.PriceCents != 2100 {
		t.Fatalf("not for sale %+v, %v", o, err)
	}
	if err := s.svc.EndPlan(t.Context(), billing.Plus); err != nil {
		t.Fatal(err)
	}
	if _, err := s.svc.Offer(t.Context(), billing.Plus); !errors.Is(err, billing.ErrNoPlan) {
		t.Fatalf("still for sale: %v", err)
	}
	s.want(u, billing.Plus, billing.StatusActive, 60)
	list, err := s.svc.Plans(t.Context())
	if err != nil || len(list) != 4 || list[0].Key != billing.Plus || list[0].Version != 2 || list[1].Contracts != 1 {
		t.Fatalf("versions %+v, %v", list, err)
	}
	if _, err := s.svc.SavePlan(t.Context(), uuid.New(), billing.Offer{Key: "week", Name: "Week", PerMonth: 20, PriceCents: 900, Days: 7}); err != nil {
		t.Fatal(err)
	}
	s.order(s.user("erika", i18n.EN), "week")
}
