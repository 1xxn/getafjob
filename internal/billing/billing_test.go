package billing_test

import (
	"bytes"
	"context"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/1xxn/getafjob/internal/application"
	applicationstore "github.com/1xxn/getafjob/internal/application/adapters/pgstore"
	"github.com/1xxn/getafjob/internal/billing"
	"github.com/1xxn/getafjob/internal/billing/adapters/pgstore"
	"github.com/1xxn/getafjob/internal/billing/adapters/stripe"
	"github.com/1xxn/getafjob/internal/billing/adapters/stripe/fakestripe"
	"github.com/1xxn/getafjob/internal/legal"
	"github.com/1xxn/getafjob/internal/platform/crypto"
	"github.com/1xxn/getafjob/internal/platform/db"
	"github.com/1xxn/getafjob/internal/platform/db/dbtest"
	"github.com/1xxn/getafjob/internal/platform/i18n"
	"github.com/1xxn/getafjob/internal/platform/mail"
)

const secret = "whsec_test"

// shop is the whole module against a database and the stand-in for Stripe. Jobs run when run is called.
type shop struct {
	t       *testing.T
	svc     *billing.Service
	stripe  *fakestripe.Server
	pool    *pgxpool.Pool
	at      time.Time
	calls   [][]byte // webhook calls, as they came
	lost    bool     // webhook calls get lost
	events  []string
	jobs    []billing.MailJob
	todo    []uuid.UUID
	planned []uuid.UUID
	mails   []sentMail
	users   map[uuid.UUID]billing.Contact
}

type sentMail struct {
	to string
	mail.Notice
}

func (s *shop) Send(_ context.Context, to string, l mail.Notice) error {
	s.mails = append(s.mails, sentMail{to, l})
	return nil
}

func (s *shop) QueueEvent(_ context.Context, id string) error {
	s.events = append(s.events, id)
	return nil
}

func (s *shop) QueueMail(_ context.Context, j billing.MailJob) error {
	for _, x := range s.jobs {
		if x == j {
			return nil
		}
	}
	s.jobs = append(s.jobs, j)
	return nil
}

func (s *shop) QueueDeclaration(_ context.Context, id uuid.UUID) error {
	s.todo = append(s.todo, id)
	return nil
}

func (s *shop) QueuePlan(_ context.Context, id uuid.UUID) error {
	s.planned = append(s.planned, id)
	return nil
}

func (s *shop) QueueContact(ctx context.Context, id uuid.UUID) error {
	return s.svc.UpdateContact(ctx, id)
}

func (s *shop) Accepted(context.Context, uuid.UUID) ([]billing.Acceptance, error) {
	return []billing.Acceptance{{Version: "2026-12-24", At: s.at}}, nil
}

func (s *shop) Contact(_ context.Context, id uuid.UUID) (billing.Contact, error) {
	c, ok := s.users[id]
	if !ok {
		return c, billing.ErrNotFound
	}
	return c, nil
}

func (s *shop) ByEmail(_ context.Context, email string) (uuid.UUID, bool, error) {
	for id, c := range s.users {
		if c.Email == email {
			return id, true, nil
		}
	}
	return uuid.Nil, false, nil
}

func open(t *testing.T) *shop {
	t.Helper()
	pool := dbtest.AppPool(t)
	s := &shop{t: t, pool: pool, at: time.Date(2026, 12, 1, 9, 0, 0, 0, time.UTC), users: map[uuid.UUID]billing.Contact{}}
	s.stripe = fakestripe.New("sk_test", secret, "")
	s.stripe.Now = func() time.Time { return s.at }
	srv := httptest.NewServer(s.stripe)
	t.Cleanup(srv.Close)
	s.stripe.Public = srv.URL
	box, err := crypto.NewBox(bytes.Repeat([]byte{3}, 32), "declarations")
	if err != nil {
		t.Fatal(err)
	}
	apps := application.NewService(applicationstore.New(pool)).WithPlanLimit(application.Limits{PerMonth: 5}.Fixed).WithClock(func() time.Time { return s.at })
	base, _ := url.Parse("https://jobs.example.org")
	s.svc = &billing.Service{Store: pgstore.New(pool, box), Users: s, Jobs: s, Mailer: s, Base: base, Zone: time.UTC,
		Gateway: &stripe.Client{HTTP: http.DefaultClient, Base: srv.URL, Key: "sk_test", Webhook: secret, Now: func() time.Time { return s.at }},
		Legal: func(context.Context) legal.Facts {
			return legal.Facts{Billing: true, Operator: legal.Operator{Name: "Muster GmbH", Email: "kontakt@example.org", Address: []string{"Musterweg 1"}}}
		},
		Allowance: func(context.Context) (int, int, error) { return 5, 10, nil },
		Usage: func(ctx context.Context, id uuid.UUID) (int, int, error) {
			u, err := apps.Usage(ctx, id)
			return u.Sent, u.PerMonth, err
		},
		Logger: slog.New(slog.NewTextHandler(io.Discard, nil)), Now: func() time.Time { return s.at }}
	s.stripe.Deliver = func(payload []byte, signature string) {
		s.calls = append(s.calls, payload)
		if s.lost {
			return
		}
		if err := s.svc.Receive(context.Background(), payload, signature); err != nil {
			t.Errorf("webhook: %v", err)
		}
	}
	return s
}

func (s *shop) user(name string, l i18n.Locale) uuid.UUID {
	s.t.Helper()
	var id uuid.UUID
	err := db.InSystemTx(s.t.Context(), s.pool, func(tx pgx.Tx) error {
		return tx.QueryRow(s.t.Context(), "INSERT INTO users (email) VALUES ($1) RETURNING id", name+"@example.org").Scan(&id)
	})
	if err != nil {
		s.t.Fatal(err)
	}
	s.users[id] = billing.Contact{UserID: id, Email: name + "@example.org", Name: name, Locale: l}
	return id
}

// run works off the queue.
func (s *shop) run() {
	s.t.Helper()
	for len(s.events)+len(s.todo)+len(s.jobs) > 0 {
		events, todo, jobs := s.events, s.todo, s.jobs
		s.events, s.todo, s.jobs = nil, nil, nil
		for _, id := range events {
			if err := s.svc.Process(s.t.Context(), id); err != nil {
				s.t.Fatal(err)
			}
		}
		for _, id := range todo {
			if _, err := s.svc.CarryOut(s.t.Context(), id); err != nil {
				s.t.Fatal(err)
			}
		}
		for _, j := range jobs {
			if err := s.svc.SendMail(s.t.Context(), j); err != nil {
				s.t.Fatal(err)
			}
		}
	}
}

func (s *shop) later(d time.Duration) {
	s.at = s.at.Add(d)
	s.stripe.Advance(0)
	s.run()
}

func (s *shop) order(u uuid.UUID, plan string, code ...string) {
	s.t.Helper()
	page, err := s.svc.Checkout(s.t.Context(), u, billing.Request{Plan: plan, Country: "DE", Coupon: strings.Join(code, "")})
	if err != nil {
		s.t.Fatal(err)
	}
	if next, ok := s.stripe.Pay(page[strings.LastIndex(page, "/")+1:]); !ok || next != "https://jobs.example.org/plan?ordered=1" {
		s.t.Fatalf("paid %t, back to %s", ok, next)
	}
	s.run()
}

func (s *shop) plan(u uuid.UUID) billing.Plan {
	s.t.Helper()
	p, err := s.svc.Plan(s.t.Context(), u)
	if err != nil {
		s.t.Fatal(err)
	}
	return p
}

func (s *shop) want(u uuid.UUID, key, status string, perMonth int) billing.Plan {
	s.t.Helper()
	p := s.plan(u)
	if p.Key != key || p.Status != status || p.PerMonth != perMonth {
		s.t.Fatalf("plan %+v, want %s %s %d", p, key, status, perMonth)
	}
	return p
}

// last returns the newest mail, which must be to that address and hold the words.
func (s *shop) last(to string, words ...string) {
	s.t.Helper()
	if len(s.mails) == 0 {
		s.t.Fatal("no mail")
	}
	m := s.mails[len(s.mails)-1]
	text := m.Message(to).Text
	for _, w := range words {
		if !strings.Contains(m.Subject+"\n"+text, w) {
			s.t.Errorf("mail to %s misses %q:\n%s\n%s", m.to, w, m.Subject, text)
		}
	}
	if m.to != to {
		s.t.Errorf("mail to %s, want %s", m.to, to)
	}
}

const day = 24 * time.Hour

func TestOrderAndRenewal(t *testing.T) {
	s := open(t)
	u := s.user("max", i18n.DE)
	s.want(u, billing.Free, billing.StatusFree, 5)
	if _, err := s.svc.Checkout(t.Context(), u, billing.Request{Plan: billing.Free, Country: "DE"}); !errors.Is(err, billing.ErrNoPlan) {
		t.Fatalf("ordering the free plan: %v", err)
	}
	// A page left open is closed by the next order.
	first, err := s.svc.Checkout(t.Context(), u, billing.Request{Plan: billing.Pro, Country: "DE"})
	if err != nil {
		t.Fatal(err)
	}
	s.order(u, billing.Plus)
	if _, ok := s.stripe.Pay(first[strings.LastIndex(first, "/")+1:]); ok {
		t.Fatal("the first payment page still takes money")
	}
	p := s.want(u, billing.Plus, billing.StatusActive, 60)
	if p.RenewsAt == nil || !p.RenewsAt.Equal(s.at.AddDate(0, 1, 0)) || p.PriceCents != 1900 || p.WithdrawUntil == nil {
		t.Fatalf("plan %+v", p)
	}
	s.last("max@example.org", "Deine Bestellung: Plus", "60 Bewerbungen", "19\u00a0€ im Monat", "Bis zum 15. Dezember 2026", "Widerrufsbelehrung", "Muster GmbH")
	if len(s.mails) != 1 {
		t.Fatalf("%d mails", len(s.mails))
	}
	for _, c := range s.calls { // the same calls again change nothing
		s.stripe.Replay(c)
	}
	s.run()
	if len(s.mails) != 1 {
		t.Fatal("a repeated call sent another mail")
	}
	if err := s.svc.Receive(t.Context(), s.calls[0], "t=1,v1=00"); !errors.Is(err, billing.ErrSignature) {
		t.Fatalf("forged call: %v", err)
	}
	if _, err := s.svc.Checkout(t.Context(), u, billing.Request{Plan: billing.Pro, Country: "DE"}); !errors.Is(err, billing.ErrSamePlan) {
		t.Fatalf("a second contract: %v", err)
	}
	s.later(32 * day)
	if p = s.want(u, billing.Plus, billing.StatusActive, 60); !p.RenewsAt.After(s.at) || p.WithdrawUntil != nil {
		t.Fatalf("after the renewal %+v", p)
	}
	if list, err := s.svc.Invoices(t.Context(), u); err != nil || len(list) != 2 || !list[0].Paid || list[0].URL == "" {
		t.Fatalf("invoices %+v, %v", list, err)
	}
	if page, err := s.svc.Portal(t.Context(), u); err != nil || !strings.Contains(page, "/portal") {
		t.Fatalf("portal %s, %v", page, err)
	}
}

// A new price or allowance holds for new orders only.
func TestContractKeepsItsVersionOfThePlan(t *testing.T) {
	s := open(t)
	early, late := s.user("max", i18n.EN), s.user("erika", i18n.EN)
	s.order(early, billing.Plus)
	if err := db.InSystemTx(t.Context(), s.pool, func(tx pgx.Tx) error {
		_, err := tx.Exec(t.Context(), `INSERT INTO plans (key, version, name, per_month, price_cents, valid_from) VALUES ('plus', 2, 'Plus', 40, 2100, $1), ('plus', 3, 'Plus', 10, 900, $2)`,
			s.at.Add(time.Hour), s.at.AddDate(1, 0, 0))
		return err
	}); err != nil {
		t.Fatal(err)
	}
	s.later(2 * time.Hour)
	if o, err := s.svc.Offer(t.Context(), billing.Plus); err != nil || o.Version != 2 || o.PriceCents != 2100 {
		t.Fatalf("for sale %+v, %v", o, err)
	}
	s.order(late, billing.Plus)
	s.later(32 * day)
	if p := s.want(early, billing.Plus, billing.StatusActive, 60); p.PriceCents != 1900 {
		t.Errorf("the early contract %+v", p)
	}
	if p := s.want(late, billing.Plus, billing.StatusActive, 40); p.PriceCents != 2100 {
		t.Errorf("the late contract %+v", p)
	}
}

func TestChange(t *testing.T) {
	s := open(t)
	u := s.user("max", i18n.EN)
	s.order(u, billing.Plus)
	s.later(10 * day)
	cents, at, err := s.svc.Quote(t.Context(), u, billing.Pro)
	if err != nil || cents <= 0 || cents >= 2000 {
		t.Fatalf("quote %d, %v", cents, err)
	}
	if err := s.svc.Change(t.Context(), u, billing.Request{Plan: billing.Pro, Country: "DE"}, at.Add(-2*time.Hour)); !errors.Is(err, billing.ErrStale) {
		t.Fatalf("an old price: %v", err)
	}
	s.stripe.Decline(true)
	if err := s.svc.Change(t.Context(), u, billing.Request{Plan: billing.Pro, Country: "DE"}, at); !errors.Is(err, billing.ErrDeclined) {
		t.Fatalf("declined: %v", err)
	}
	s.run()
	s.want(u, billing.Plus, billing.StatusActive, 60)
	s.stripe.Decline(false)
	if err := s.svc.Change(t.Context(), u, billing.Request{Plan: billing.Pro, Country: "DE"}, at); err != nil {
		t.Fatal(err)
	}
	s.run()
	s.want(u, billing.Pro, billing.StatusActive, 200)
	s.last("max@example.org", "Your order: Pro", "€39 a month")
	if list, _ := s.svc.Invoices(t.Context(), u); list[0].Cents != cents {
		t.Fatalf("charged %d, shown %d", list[0].Cents, cents)
	}
	// Smaller: nothing to pay, and the larger plan stays until the month is over.
	cents, at, err = s.svc.Quote(t.Context(), u, billing.Plus)
	if err != nil || cents != 0 {
		t.Fatalf("quote %d, %v", cents, err)
	}
	if err := s.svc.Change(t.Context(), u, billing.Request{Plan: billing.Plus, Country: "DE"}, at); err != nil {
		t.Fatal(err)
	}
	s.run()
	if p := s.want(u, billing.Pro, billing.StatusActive, 200); p.Next != billing.Plus {
		t.Fatalf("plan %+v", p)
	}
	s.last("max@example.org", "Your change to Plus", "January 1, 2027")
	// Back to the plan that is paid costs nothing either.
	if cents, _, err = s.svc.Quote(t.Context(), u, billing.Pro); err != nil || cents != 0 {
		t.Fatalf("quote %d, %v", cents, err)
	}
	s.later(23 * day)
	s.want(u, billing.Plus, billing.StatusActive, 60)
}

func TestCancel(t *testing.T) {
	s := open(t)
	u := s.user("max", i18n.EN)
	if _, err := s.svc.Cancel(t.Context(), u); !errors.Is(err, billing.ErrNoContract) {
		t.Fatalf("nothing to cancel: %v", err)
	}
	s.order(u, billing.Plus)
	s.later(3 * day)
	d, err := s.svc.Cancel(t.Context(), u)
	if err != nil || d.EndsAt == nil || !d.EndsAt.Equal(time.Date(2027, 1, 1, 9, 0, 0, 0, time.UTC)) {
		t.Fatalf("canceled %+v, %v", d, err)
	}
	s.run()
	s.want(u, billing.Plus, billing.StatusEnding, 60)
	s.last("max@example.org", "Your cancellation", "January 1, 2027")
	if err := s.svc.Resume(t.Context(), u); err != nil {
		t.Fatal(err)
	}
	s.run()
	s.want(u, billing.Plus, billing.StatusActive, 60)
	s.last("max@example.org", "Your plan goes on")
	if _, err := s.svc.Cancel(t.Context(), u); err != nil {
		t.Fatal(err)
	}
	s.later(29 * day)
	s.want(u, billing.Free, billing.StatusFree, 5)
	n := len(s.mails)
	s.order(u, billing.Pro) // and again, later
	s.want(u, billing.Pro, billing.StatusActive, 200)
	if len(s.mails) != n+1 {
		t.Fatalf("%d mails about the new order", len(s.mails)-n)
	}
}

func TestFailedPayment(t *testing.T) {
	s := open(t)
	u := s.user("max", i18n.EN)
	s.order(u, billing.Plus)
	s.stripe.Decline(true)
	s.later(32 * day)
	p := s.want(u, billing.Plus, billing.StatusPastDue, 60)
	if p.GraceUntil == nil || !p.GraceUntil.Equal(s.at.Add(billing.Grace)) {
		t.Fatalf("grace %v", p.GraceUntil)
	}
	s.last("max@example.org", "Your payment did not work", "January 16, 2027")
	s.stripe.Decline(false)
	s.stripe.Retry()
	s.run()
	s.want(u, billing.Plus, billing.StatusActive, 60)

	s.stripe.Decline(true)
	s.later(31 * day)
	s.want(u, billing.Plus, billing.StatusPastDue, 60)
	s.later(15 * day)
	if p := s.plan(u); p.PerMonth != 5 {
		t.Fatalf("the limit outlives the grace: %+v", p) // even before anything ends the contract
	}
	if err := s.svc.Sweep(t.Context()); err != nil {
		t.Fatal(err)
	}
	s.run()
	s.want(u, billing.Free, billing.StatusFree, 5)
	s.last("max@example.org", "Your plan has ended")
}

func TestWithdraw(t *testing.T) {
	s := open(t)
	u := s.user("max", i18n.EN)
	s.order(u, billing.Plus)
	s.later(10*day + time.Hour)
	d, err := s.svc.Withdraw(t.Context(), u)
	if err != nil || d.Refund != 1900-1900*10/31 {
		t.Fatalf("withdrawn %+v, %v", d, err)
	}
	s.run()
	if r := s.stripe.Refunds(); len(r) != 1 || r[0].Cents != d.Refund {
		t.Fatalf("refunds %+v", r)
	}
	s.want(u, billing.Free, billing.StatusFree, 5)
	s.last("max@example.org", "Your withdrawal", "€12.88 back")
	if _, err := s.svc.CarryOut(t.Context(), d.ID); err != nil { // the job again
		t.Fatal(err)
	}
	s.run()
	if len(s.stripe.Refunds()) != 1 || len(s.mails) != 2 {
		t.Fatalf("%d refunds, %d mails after a repeated job", len(s.stripe.Refunds()), len(s.mails))
	}

	s.order(u, billing.Pro)
	if d, err = s.svc.Withdraw(t.Context(), u); err != nil || d.Refund != 3900 { // on the day of the order
		t.Fatalf("withdrawn %+v, %v", d, err)
	}
	if _, err := s.svc.Checkout(t.Context(), u, billing.Request{Plan: billing.Plus, Country: "DE"}); !errors.Is(err, billing.ErrWithdrawals) {
		t.Fatalf("a third order: %v", err)
	}
	late := s.user("erika", i18n.EN)
	s.order(late, billing.Plus)
	s.later(20 * day)
	if _, err := s.svc.Withdraw(t.Context(), late); !errors.Is(err, billing.ErrTooLate) {
		t.Fatalf("after the period: %v", err)
	}
}

// The bill of a change covers only the days after it: withdrawn on the day of the change, all of it comes back.
func TestWithdrawAfterChange(t *testing.T) {
	s := open(t)
	u := s.user("max", i18n.EN)
	s.order(u, billing.Plus)
	s.later(10 * day)
	cents, at, err := s.svc.Quote(t.Context(), u, billing.Pro)
	if err != nil {
		t.Fatal(err)
	}
	if err := s.svc.Change(t.Context(), u, billing.Request{Plan: billing.Pro, Country: "DE"}, at); err != nil {
		t.Fatal(err)
	}
	s.run()
	s.at = s.at.Add(time.Hour)
	d, err := s.svc.Withdraw(t.Context(), u)
	if want := cents + 1900 - 1900*10/31; err != nil || d.Refund != want {
		t.Fatalf("refund %d, want %d (%v)", d.Refund, want, err)
	}
}

// Someone who is not signed in declares: a cancellation is carried out, a withdrawal waits for the operator, and the
// answer never tells whether there is a contract.
func TestDeclaredWithoutAccount(t *testing.T) {
	s := open(t)
	u := s.user("max", i18n.EN)
	s.order(u, billing.Plus)
	s.mails = nil
	say := func(kind, email string) {
		t.Helper()
		d, err := s.svc.Declare(t.Context(), nil, kind, billing.Statement{Name: "Max Mustermann", Email: email})
		if err != nil || d.EndsAt != nil || d.Refund != 0 {
			t.Fatalf("%s %s: %+v, %v", kind, email, d, err)
		}
		s.run()
	}
	say(billing.KindCancel, "nobody@example.org")
	if len(s.mails) != 1 {
		t.Fatalf("%d mails", len(s.mails))
	}
	s.last("kontakt@example.org", "nobody@example.org", "Max Mustermann")
	say(billing.KindCancel, "max@example.org")
	s.want(u, billing.Plus, billing.StatusEnding, 60)
	s.last("max@example.org", "Your cancellation", "Declared by: Max Mustermann")
	say(billing.KindWithdraw, "max@example.org")
	s.want(u, billing.Plus, billing.StatusEnding, 60)
	s.last("max@example.org", "We received your withdrawal")
	n, err := s.svc.Numbers(t.Context())
	if err != nil || len(n.Declared) != 2 || n.Paying[billing.Plus] != 1 || n.Ending != 1 || n.Cents != 1900 {
		t.Fatalf("numbers %+v, %v", n, err)
	}
	for _, d := range n.Declared {
		if err := s.svc.Finish(t.Context(), d.ID); err != nil {
			t.Fatal(err)
		}
	}
	s.run()
	s.want(u, billing.Free, billing.StatusFree, 5)
	if n, _ = s.svc.Numbers(t.Context()); len(n.Declared) != 0 || len(s.stripe.Refunds()) != 1 {
		t.Fatalf("left %+v", n)
	}
}

func TestLostCallsAndAdminPlans(t *testing.T) {
	s := open(t)
	u := s.user("max", i18n.EN)
	s.lost = true
	page, err := s.svc.Checkout(t.Context(), u, billing.Request{Plan: billing.Plus, Country: "DE"})
	if err != nil {
		t.Fatal(err)
	}
	s.stripe.Pay(page[strings.LastIndex(page, "/")+1:])
	s.want(u, billing.Free, billing.StatusFree, 5)
	if err := s.svc.Refresh(t.Context(), u); err != nil { // back from the payment page
		t.Fatal(err)
	}
	s.want(u, billing.Plus, billing.StatusActive, 60)
	s.later(32 * day)
	if err := s.svc.Sweep(t.Context()); err != nil {
		t.Fatal(err)
	}
	if p := s.want(u, billing.Plus, billing.StatusActive, 60); !p.RenewsAt.After(s.at) {
		t.Fatalf("the sweep missed the renewal: %+v", p)
	}
	// What an admin gave is not taken away by the next renewal.
	apps := application.NewService(applicationstore.New(s.pool)).WithClock(func() time.Time { return s.at })
	if err := apps.SetPlan(t.Context(), u, application.Plan{PerMonth: 500}); err != nil {
		t.Fatal(err)
	}
	s.lost = false
	s.later(31 * day)
	if p := s.plan(u); p.PerMonth != 500 {
		t.Fatalf("the admin's limit is gone: %+v", p)
	}
	if _, err := s.svc.Close(t.Context(), u); err != nil { // the account is deleted
		t.Fatal(err)
	}
	s.run()
	s.want(u, billing.Free, billing.StatusGift, 500)
}

func TestWithoutProvider(t *testing.T) {
	svc := &billing.Service{Usage: func(context.Context, uuid.UUID) (int, int, error) { return 7, 0, nil }}
	if p, err := svc.Plan(t.Context(), uuid.New()); err != nil || p.Key != "" || p.Used != 7 || p.PerMonth != 0 {
		t.Fatalf("plan %+v, %v", p, err)
	}
	if _, err := svc.Checkout(t.Context(), uuid.New(), billing.Request{Plan: billing.Plus, Country: "DE"}); !errors.Is(err, billing.ErrOff) {
		t.Fatalf("order: %v", err)
	}
	s := open(t) // it sold plans once: what it kept still goes at its end, and an account can still be deleted
	u := s.user("max", i18n.EN)
	s.svc.Gateway = nil
	kept, err := s.svc.Close(t.Context(), u)
	if err = errors.Join(s.svc.Sweep(t.Context()), err); err != nil || kept {
		t.Fatal(kept, err)
	}
}
