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
	s.svc = &billing.Service{Allowance: func(context.Context) (int, error) { return 5, nil }, Store: billingstore.New(pool, box), Users: s, Jobs: s, Mailer: s, Base: srv.Public.Base, Zone: time.UTC, Legal: func(context.Context) legal.Facts { return srv.Public.Legal },
		Gateway: &stripe.Client{HTTP: http.DefaultClient, Base: ts.URL, Key: "sk_test", Webhook: "whsec"}, Logger: slog.New(slog.NewTextHandler(io.Discard, nil)),
		Usage: func(ctx context.Context, id uuid.UUID) (int, int, error) {
			u, err := apps.Usage(ctx, id)
			return u.Sent, u.PerMonth, err
		}}
	srv.Billing = s.svc
	return s
}

func plans(s *web.Server) { s.Public.Legal.Billing, s.Ops = true, &fakeOps{} }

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
	f := url.Values{"start": {"now"}}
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
	form.Set("price", "900") // the page is from before a new price
	want(t, v.post("/plans/plus", form), http.StatusConflict, "amount has changed")
	back := a.pay(v.post("/plans/plus", order(page)))
	want(t, v.get(back), http.StatusOK, "You have Plus.", "your plan is active", "0 of 60", "PDF of TEST-")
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
	id := regexp.MustCompile(`/admin/business/declarations/[0-9a-f-]+`)
	page := want(t, admin.get("/admin/business"), http.StatusOK, "nobody@example.org", "Carry out", "Close, dealt with")
	if len(id.FindAllString(page, -1)) != 2 {
		t.Fatalf("open declarations: %s", page)
	}
	for _, p := range id.FindAllString(page, -1) {
		goes(t, admin.post(p, nil), "/admin/business?done=declaration")
	}
	want(t, v.get("/plan"), http.StatusOK, "You have Free.")
	want(t, v.get("/admin/business"), http.StatusNotFound)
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
