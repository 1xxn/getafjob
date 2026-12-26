package web_test

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"net/url"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/1xxn/getafjob/internal/application"
	"github.com/1xxn/getafjob/internal/billing"
	billingstore "github.com/1xxn/getafjob/internal/billing/adapters/pgstore"
	"github.com/1xxn/getafjob/internal/billing/adapters/stripe"
	"github.com/1xxn/getafjob/internal/billing/adapters/stripe/fakestripe"
	"github.com/1xxn/getafjob/internal/identity"
	"github.com/1xxn/getafjob/internal/legal"
	"github.com/1xxn/getafjob/internal/platform/crypto"
	"github.com/1xxn/getafjob/internal/platform/i18n"
	"github.com/1xxn/getafjob/internal/platform/mail"
	"github.com/1xxn/getafjob/internal/web"
)

// shop sells plans through the stand-in for Stripe; jobs run at once.
type shop struct {
	svc    *billing.Service
	stripe *fakestripe.Server
	ids    *identity.Service
	mails  []string // subjects with their address
}

func (s *shop) Contact(ctx context.Context, id uuid.UUID) (billing.Contact, error) {
	u, err := s.ids.UserByID(ctx, id)
	return billing.Contact{UserID: u.ID, Email: u.Email, Name: u.DisplayName, Locale: u.Locale}, err
}

func (s *shop) ByEmail(ctx context.Context, email string) (uuid.UUID, bool, error) {
	u, err := s.ids.UserByEmail(ctx, email)
	if errors.Is(err, identity.ErrNotFound) {
		return uuid.Nil, false, nil
	}
	return u.ID, err == nil, err
}

func (s *shop) QueueEvent(ctx context.Context, id string) error { return s.svc.Process(ctx, id) }

func (s *shop) QueueMail(ctx context.Context, j billing.MailJob) error { return s.svc.SendMail(ctx, j) }

func (s *shop) QueueDeclaration(ctx context.Context, id uuid.UUID) error {
	_, err := s.svc.CarryOut(ctx, id)
	return err
}

func (s *shop) QueuePlan(context.Context, uuid.UUID) error { return nil }

func (s *shop) QueueContact(ctx context.Context, id uuid.UUID) error {
	return s.svc.UpdateContact(ctx, id)
}

func (s *shop) Accepted(ctx context.Context, id uuid.UUID) ([]billing.Acceptance, error) {
	list, err := s.ids.AcceptedTerms(ctx, id)
	out := make([]billing.Acceptance, len(list))
	for i, x := range list {
		out[i] = billing.Acceptance{Version: x.Version, At: x.At}
	}
	return out, err
}

func (s *shop) Send(_ context.Context, to string, n mail.Notice) error {
	s.mails = append(s.mails, to+": "+n.Subject)
	return nil
}

func openShop(t *testing.T, pool *pgxpool.Pool, srv *web.Server) *shop {
	t.Helper()
	s := &shop{ids: srv.Identity, stripe: fakestripe.New("sk_test", "whsec", "")}
	ts := httptest.NewServer(s.stripe)
	t.Cleanup(ts.Close)
	s.stripe.Public = ts.URL
	box, err := crypto.NewBox(make([]byte, 32), "test")
	if err != nil {
		t.Fatal(err)
	}
	apps := srv.Apps.WithPlanLimit(application.Limits{PerMonth: 5}.Fixed)
	s.svc = &billing.Service{Allowance: func(context.Context) (int, int, error) { return 5, 10, nil }, Store: billingstore.New(pool, box), Users: s, Jobs: s, Mailer: s, Base: srv.Public.Base, Zone: time.UTC, Legal: func(context.Context) legal.Facts { return srv.Public.Legal },
		Gateway: &stripe.Client{HTTP: http.DefaultClient, Base: ts.URL, Key: "sk_test", Webhook: "whsec"}, Logger: slog.New(slog.NewTextHandler(io.Discard, nil)),
		Usage: func(ctx context.Context, id uuid.UUID) (int, int, error) {
			u, err := apps.Usage(ctx, id)
			return u.Sent, u.PerMonth, err
		}}
	srv.Billing = s.svc
	return s
}

func plans(s *web.Server) { s.Public.Legal.Billing = true }

func (a *app) account(email string) *visitor {
	a.t.Helper()
	v := a.visitor()
	v.cookies[web.SessionCookie] = signedInAs(a.t, a, email, identity.RoleUser)
	return v
}

// pay goes through the page the shop sent the browser to.
func (a *app) pay(rec *httptest.ResponseRecorder) string {
	a.t.Helper()
	page := regexp.MustCompile(`href="[^"]*/pay/([^"]+)"`).FindStringSubmatch(want(a.t, rec, http.StatusOK, `http-equiv="refresh"`))
	if page == nil {
		a.t.Fatal("no payment page")
	}
	next, ok := a.shop.stripe.Pay(page[1])
	if !ok {
		a.t.Fatal("not paid")
	}
	return strings.TrimPrefix(next, "https://jobs.example.org")
}

func order(page string) url.Values {
	f := url.Values{"start": {"now"}, "country": {"DE"}}
	for _, m := range regexp.MustCompile(`type="hidden" name="([^"]+)" value="([^"]*)"`).FindAllStringSubmatch(page, -1) {
		f.Set(m[1], m[2])
	}
	return f
}

// From the price list to a paid plan, a larger one, canceling, taking it back and withdrawing.
func TestPlans(t *testing.T) {
	a := newApp(t, public("open"), plans)
	want(t, a.visitor().get("/"), http.StatusOK, "€19 a month", `href="/plans/plus"`, `href="/cancel"`, `href="/withdraw"`)
	goes(t, a.visitor().get("/plans/plus"), "/signup")
	v := a.account("max@example.org")
	want(t, v.get("/plans"), http.StatusOK, "€39 a month", "200 applications in 30 days", "Your plan")
	want(t, v.get("/plans/free"), http.StatusNotFound)
	page := want(t, v.get("/plans/plus"), http.StatusOK, "Order with obligation to pay", "€19", "One month, then month by month", "Within 14 days")
	form := order(page)
	form.Del("start")
	want(t, v.post("/plans/plus", form), http.StatusUnprocessableEntity, "Please tick this box")
	form.Set("start", "now")
	form.Set("country", "US") // nothing is sold there
	want(t, v.post("/plans/plus", form), http.StatusUnprocessableEntity, "Please choose your country")
	form.Set("country", "DE")
	form.Set("price", "900") // the page is from before a new price
	want(t, v.post("/plans/plus", form), http.StatusConflict, "amount has changed")
	back := a.pay(v.post("/plans/plus", order(page)))
	want(t, v.get(back), http.StatusOK, "You have Plus.", "your plan is active", "0 of 60", "PDF of TEST-", "Your plan: Plus", "0 of 60 applications")
	goes(t, v.post("/plans/plus", order(page)), "/plan") // the old page again: no second contract

	page = want(t, v.get("/plans/pro"), http.StatusOK, "Change to Pro", "for the rest of this month")
	goes(t, v.post("/plans/pro", order(page)), "/plan?done=changed")
	want(t, v.get("/plan?done=changed"), http.StatusOK, "You have Pro.", "0 of 200")

	want(t, v.post("/plan/payment", nil), http.StatusOK, "/portal?customer=")
	want(t, v.get("/cancel"), http.StatusOK, "Cancel now", "Your plan stays until")
	want(t, v.post("/cancel", nil), http.StatusOK, "Your cancellation has arrived.", "The contract ends on")
	want(t, v.get("/plan"), http.StatusOK, "It ends on", "Keep my plan")
	goes(t, v.post("/plan/resume", nil), "/plan?done=resumed")
	want(t, v.get("/withdraw"), http.StatusOK, "Confirm withdrawal")
	want(t, v.post("/withdraw", nil), http.StatusOK, "Your withdrawal has arrived.", "You get €")
	want(t, v.get("/plan"), http.StatusOK, "You have Free.")
	if n := len(a.shop.mails); n != 5 { // ordered, changed, canceled, resumed, withdrawn
		t.Errorf("%d mails: %v", n, a.shop.mails)
	}
}

// A code, free months, a pass and the larger plan that takes its place.
func TestCodesAndPasses(t *testing.T) {
	a := newApp(t, public("open"), plans)
	for _, c := range []billing.Coupon{{Code: "WINTER50", Percent: 50, Months: 2}, {Code: "FRIENDS", Months: 1, Plan: billing.Plus}} {
		if _, err := a.shop.svc.AddCoupon(t.Context(), uuid.New(), c); err != nil {
			t.Fatal(err)
		}
	}
	visitor := a.visitor()
	want(t, visitor.get("/plans?code=friends"), http.StatusOK, "FRIENDS gives you Plus for 1 month", "Create an account")
	want(t, visitor.get("/plans?code=NONSENSE"), http.StatusOK, "This code does not hold")
	v := a.account("max@example.org")
	want(t, v.get("/plans?code=friends"), http.StatusOK, "Take it")
	goes(t, v.post("/plans/code", url.Values{"code": {"FRIENDS"}}), "/plan?done=code")
	want(t, v.get("/plan?done=code"), http.StatusOK, "You have 60 applications for nothing.", "It ends by itself")
	want(t, v.post("/plans/code", url.Values{"code": {"FRIENDS"}}), http.StatusConflict, "You have used this code already")

	want(t, v.get("/plans?code=WINTER50"), http.StatusOK, "€9.50 a month", `/plans/plus?code=WINTER50`)
	page := want(t, v.get("/plans/plus90?code=WINTER50"), http.StatusOK, "€22.50 instead of €45", "ends by itself", "What you have for nothing right now ends")
	back := a.pay(v.post("/plans/plus90", order(page)))
	want(t, v.get(back), http.StatusOK, "You have Plus for 90 days.", "Nothing renews")
	want(t, v.get("/plans"), http.StatusOK, "Possible from", "Choose Pro")
	goes(t, v.get("/plans/plus"), "/plans")
	want(t, v.get("/cancel"), http.StatusOK, "you need not cancel it")
	page = want(t, v.get("/plans/pro"), http.StatusOK, "You get about €22.50 back", "€39 a month")
	want(t, v.get(a.pay(v.post("/plans/pro", order(page)))), http.StatusOK, "You have Pro.", "€22.50 paid back")
}

// The account page names what is lost, the mail confirms it, and the address can be changed and taken back.
func TestAccountPages(t *testing.T) {
	a := newApp(t, public("open"), plans)
	v := a.account("max@example.org")
	v.get(a.pay(v.post("/plans/plus", order(v.get("/plans/plus").Body.String()))))
	want(t, v.get("/account/delete"), http.StatusOK, "Your plan Plus is paid until", "still withdraw", "record of your contracts")
	want(t, v.get("/terms/mine"), http.StatusOK, "agreed on", "1. The service") // agreed to with the order
	want(t, v.post("/account/address", url.Values{"email": {"nonsense"}}), http.StatusUnprocessableEntity, "another valid e-mail address")
	want(t, a.visitor().get("/address/undo/"+strings.Repeat("A", 43)), http.StatusOK, "Take it back")
	want(t, a.visitor().post("/address/undo/"+strings.Repeat("A", 43), nil), http.StatusBadRequest, "expired or was used")
	goes(t, a.visitor().get("/account/address"), "/login")
}

// Who agreed to earlier terms is asked once, and may put it off.
func TestNewTerms(t *testing.T) {
	a := newApp(t, public("open"), plans)
	link, _, err := a.ids.Invite(t.Context(), identity.InviteRequest{Email: "max@example.org", Role: identity.RoleUser})
	if err != nil {
		t.Fatal(err)
	}
	u, session, err := a.ids.AcceptInvitation(t.Context(), link[strings.LastIndex(link, "/")+1:], "Max", i18n.EN)
	if err != nil {
		t.Fatal(err)
	}
	if err := a.ids.AcceptTerms(t.Context(), u.ID, identity.Terms{Version: "2026-01-01", Locale: i18n.EN, Text: "# 1. Earlier\n\nThe text of then."}); err != nil {
		t.Fatal(err)
	}
	v := a.visitor()
	v.cookies[web.SessionCookie] = string(session)
	want(t, v.get("/report"), http.StatusOK, "Our terms have changed")
	want(t, v.get("/terms/mine"), http.StatusOK, "January 1, 2026", "The text of then.")
	goes(t, v.post("/terms/later", url.Values{"back": {"/report"}}), "/report")
	if strings.Contains(want(t, v.get("/report"), http.StatusOK), "Our terms have changed") {
		t.Error("asked again at once")
	}
	delete(v.cookies, "terms_later")
	want(t, v.get("/terms/new"), http.StatusOK, "I agree")
	goes(t, v.post("/terms/new", nil), "/")
	if strings.Contains(want(t, v.get("/report"), http.StatusOK), "Our terms have changed") {
		t.Error("asked after the yes")
	}
}

// Nobody has to sign in to cancel or withdraw, and the answer is the same whether there is a contract.
func TestDeclareWithoutSignIn(t *testing.T) {
	a := newApp(t, public("open"), plans)
	v := a.account("max@example.org")
	v.get(a.pay(v.post("/plans/plus", order(v.get("/plans/plus").Body.String()))))
	stranger := a.visitor()
	want(t, stranger.get("/cancel"), http.StatusOK, `name="name"`, `name="email"`, "Cancel now")
	want(t, stranger.post("/cancel", url.Values{"name": {"Max"}}), http.StatusUnprocessableEntity, "Please enter your name")
	date := regexp.MustCompile(`Received on [^<]+`)
	say := func(kind, email string) string {
		return date.ReplaceAllString(strings.ReplaceAll(want(t, stranger.post("/"+kind, url.Values{"name": {"Max"}, "email": {email}}), http.StatusOK, "has arrived"), email, "x"), "")
	}
	if say("cancel", "max@example.org") != say("cancel", "nobody@example.org") {
		t.Error("the answer tells who has a contract")
	}
	want(t, v.get("/plan"), http.StatusOK, "It ends on")
	say("withdraw", "max@example.org")

	admin := a.visitor()
	admin.cookies[web.SessionCookie] = signedInAs(t, a, "ops@example.org", identity.RoleOwner)
	id := regexp.MustCompile(`/admin/money/declarations/[0-9a-f-]+`)
	page := want(t, admin.get("/admin/money"), http.StatusOK, "nobody@example.org", "Carry out", "Dealt with")
	if len(id.FindAllString(page, -1)) != 2 {
		t.Fatalf("open declarations: %s", page)
	}
	for _, p := range id.FindAllString(page, -1) {
		goes(t, admin.post(p, nil), "/admin/money")
	}
	want(t, v.get("/plan"), http.StatusOK, "You have Free.")
	want(t, v.get("/admin/money"), http.StatusNotFound)
}

func TestWebhookNeedsASignature(t *testing.T) {
	a := newApp(t, public("open"), plans)
	for _, sig := range []string{"", "t=1,v1=00", "garbage"} {
		req := httptest.NewRequest(http.MethodPost, "https://jobs.example.org/billing/webhook", strings.NewReader(`{"id":"evt_1"}`))
		req.Header.Set("Stripe-Signature", sig)
		rec := httptest.NewRecorder()
		a.h.ServeHTTP(rec, req)
		if rec.Code != http.StatusBadRequest {
			t.Errorf("signature %q: %d", sig, rec.Code)
		}
	}
}

// The operator changes a price, makes a code and pays part of a bill back; sent twice it is paid once.
func TestConsoleMoney(t *testing.T) {
	a := newApp(t, public("open"), plans)
	v := a.account("max@example.org")
	v.get(a.pay(v.post("/plans/plus", order(v.get("/plans/plus").Body.String()))))
	c := console{a, signedInAs(t, a, "ops@example.org", identity.RoleOwner)}

	has(t, "money", c.page("/admin/money"), "a month from 1 paying customer.", "Plus")
	c.post("/admin/money/plans", url.Values{"key": {"plus"}, "name": {"Plus"}, "price": {"14,99"}, "per_month": {"60"}, "days": {"0"}}, "/admin/money/plans", "flash.console.saved")
	has(t, "plans", c.page("/admin/money/plans"), "€14.99 a month", "1 running contract", "no longer sold")
	has(t, "a price that is none", c.post("/admin/money/plans", url.Values{"key": {"plus"}, "name": {"Plus"}, "price": {"cheap"}, "per_month": {"60"}}, "", ""), "too large or too small", `value="cheap"`)

	c.post("/admin/money/codes", url.Values{"kind": {"percent"}, "percent": {"20"}, "months": {"3"}, "code": {"MESSE-2027"}}, "/admin/money/codes", "flash.console.code_made")
	has(t, "a code that is there", c.post("/admin/money/codes", url.Values{"kind": {"percent"}, "percent": {"20"}, "months": {"3"}, "code": {"MESSE-2027"}}, "", ""), "This exists already.")
	has(t, "nothing off", c.post("/admin/money/codes", url.Values{"kind": {"percent"}, "months": {"3"}}, "", ""), "too large or too small")
	has(t, "codes", c.page("/admin/money/codes"), "20 % off for 3 months", "/plans?code=MESSE-2027")
	c.post("/admin/money/codes/MESSE-2027/end", nil, "/admin/money/codes", "flash.console.code_ended")

	bills := "/admin/customers/" + a.userID("max@example.org").String() + "/bills"
	page := c.page(bills)
	field := func(name string) string {
		m := regexp.MustCompile(`name="` + name + `" value="([^"]+)"`).FindStringSubmatch(page)
		if m == nil {
			t.Fatalf("no %s: %s", name, page)
		}
		return m[1]
	}
	refund := url.Values{"id": {field("id")}, "invoice": {field("invoice")}, "cents": {"5"}, "note": {"Two applications went out twice"}}
	to := strings.TrimSuffix(bills, "/bills") + "/refund"
	c.post(to, refund, bills, "flash.console.refunded")
	c.post(to, refund, bills, "flash.console.refunded")
	page = c.page(bills)
	has(t, "bills", page, "€5 paid back", "Two applications went out twice")
	if n := strings.Count(page, "Two applications went out twice"); n != 1 {
		t.Errorf("paid back %d times", n)
	}
	refund.Set("id", uuid.NewString())
	refund.Set("cents", "500")
	has(t, "more than was paid", c.post(to, refund, "", ""), "too large or too small")
	has(t, "log", c.page("/admin/log"), "Paid back: €5", "Plan plus changed", "Code MESSE-2027 made")

	has(t, "old contracts", c.post("/admin/money/records", url.Values{"address": {"max@example.org"}}, "", ""), "Nothing is kept for this address.")
	c.post("/admin/money/plans/plus/end", nil, "/admin/money/plans", "flash.console.plan_ended")
}
