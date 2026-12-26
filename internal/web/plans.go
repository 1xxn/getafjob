package web

import (
	"errors"
	"io"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/google/uuid"

	"github.com/1xxn/getafjob/internal/billing"
	"github.com/1xxn/getafjob/internal/identity"
	"github.com/1xxn/getafjob/internal/platform/i18n"
	"github.com/1xxn/getafjob/internal/web/views"
)

// billingRoutes adds the plans; without a payment provider none of these pages exist.
func (s *Server) billingRoutes(mux *http.ServeMux) {
	mux.Handle("GET /plans", s.page(s.plansPage))
	mux.Handle("GET /plans/{plan}", s.page(s.orderPage))
	mux.Handle("POST /plans/{plan}", s.limited(s.page(s.orderSubmit)))
	mux.Handle("GET /plan", s.page(s.planPage))
	mux.Handle("POST /plan/payment", s.limited(s.page(s.planPayment)))
	mux.Handle("POST /plan/resume", s.page(s.planResume))
	for _, kind := range []string{billing.KindCancel, billing.KindWithdraw} {
		mux.Handle("GET /"+kind, s.page(s.declareForm(kind)))
		mux.Handle("POST /"+kind, s.page(s.declareSubmit(kind)))
	}
	mux.Handle("POST /billing/webhook", http.HandlerFunc(s.billingWebhook))
}

// plan is the plan of a signed-in user.
func (s *Server) plan(r *http.Request, u *identity.User) (billing.Plan, error) {
	if u == nil {
		return billing.Plan{}, nil
	}
	return s.Billing.Plan(r.Context(), u.ID)
}

func (s *Server) plansPage(w http.ResponseWriter, r *http.Request, u *identity.User) {
	r = inLanguage(w, r, u)
	p, err := s.plan(r, u)
	if err != nil {
		s.failed(w, r, u, err)
		return
	}
	s.render(w, r, http.StatusOK, views.PlansPage(s.publicData(r, u), p.Key))
}

// billingProblem is what the user is told; empty: an error of ours.
func (s *Server) billingProblem(r *http.Request, err error) string {
	key, params := "", []any{}
	switch {
	case errors.Is(err, billing.ErrDeclined):
		key = "billing.error.declined"
	case errors.Is(err, billing.ErrStale):
		key = "billing.error.stale"
	case errors.Is(err, billing.ErrWithdrawals):
		key, params = "billing.error.withdrawals", []any{"email", s.legal(r.Context()).Operator.Email}
	case errors.Is(err, billing.ErrNoContract):
		key = "billing.error.no_contract"
	case errors.Is(err, billing.ErrTooLate):
		key = "billing.error.too_late"
	case errors.Is(err, billing.ErrNotFound), err == nil:
		return ""
	default:
		s.Logger.ErrorContext(r.Context(), "payment provider", "route", r.Pattern, "err", err)
		key = "billing.error.provider"
	}
	return views.T(r.Context(), key, params...)
}

// order puts together what the order page shows; false when it answered already.
func (s *Server) order(w http.ResponseWriter, r *http.Request, u *identity.User) (views.OrderData, bool) {
	o, err := s.Billing.Offer(r.Context(), r.PathValue("plan"))
	if err != nil && !errors.Is(err, billing.ErrNoPlan) {
		s.failed(w, r, u, err)
		return views.OrderData{}, false
	}
	if err != nil || o.PriceCents == 0 {
		s.notFound(w, r, u)
		return views.OrderData{}, false
	}
	if u == nil { // an order needs an account; it takes a minute and the free plan
		to := "/login"
		if s.takes(r.Context()) {
			to = "/signup"
		}
		http.Redirect(w, r, to, http.StatusSeeOther)
		return views.OrderData{}, false
	}
	d := views.OrderData{PublicData: s.publicData(r, u), Offer: o}
	p, err := s.plan(r, u)
	if err != nil {
		s.failed(w, r, u, err)
		return d, false
	}
	if !p.Paid() {
		return d, true
	}
	d.Have = p.Name
	cents, at, err := s.Billing.Quote(r.Context(), u.ID, o.Key)
	if errors.Is(err, billing.ErrSamePlan) {
		http.Redirect(w, r, "/plan", http.StatusSeeOther)
		return d, false
	}
	if err != nil {
		s.showPlan(w, r, u, http.StatusBadGateway, s.billingProblem(r, err), true)
		return d, false
	}
	d.Today, d.At = cents, strconv.FormatInt(at.Unix(), 10)
	if o.PerMonth < p.PerMonth && p.RenewsAt != nil {
		d.From = views.Day(r.Context(), *p.RenewsAt)
	}
	return d, true
}

func (s *Server) orderPage(w http.ResponseWriter, r *http.Request, u *identity.User) {
	if d, ok := s.order(w, r, u); ok {
		s.render(w, r, http.StatusOK, views.OrderPage(d))
	}
}

// orderSubmit is the press of the order button.
func (s *Server) orderSubmit(w http.ResponseWriter, r *http.Request, u *identity.User) {
	ctx := r.Context()
	again := func(status int, change func(*views.OrderData)) {
		if d, ok := s.order(w, r, u); ok {
			change(&d)
			s.render(w, r, status, views.OrderPage(d))
		}
	}
	o, err := s.Billing.Offer(ctx, r.PathValue("plan"))
	if u == nil || err != nil || o.PriceCents == 0 {
		s.order(w, r, u)
		return
	}
	if r.PostFormValue("start") != "now" {
		again(http.StatusUnprocessableEntity, func(d *views.OrderData) { d.NeedsCheck = true })
		return
	}
	stale := func(d *views.OrderData) { d.Problem = views.T(ctx, "billing.error.stale") }
	if r.PostFormValue("price") != strconv.Itoa(o.PriceCents) { // the page is from before a new price
		again(http.StatusConflict, stale)
		return
	}
	if stamp := r.PostFormValue("at"); stamp != "" {
		sec, err := strconv.ParseInt(stamp, 10, 64)
		if err != nil {
			again(http.StatusConflict, stale)
			return
		}
		if err := s.Billing.Change(ctx, u.ID, o.Key, time.Unix(sec, 0)); err != nil && !errors.Is(err, billing.ErrSamePlan) {
			again(http.StatusConflict, func(d *views.OrderData) { d.Problem = s.billingProblem(r, err) })
			return
		}
		http.Redirect(w, r, "/plan?done=changed", http.StatusSeeOther)
		return
	}
	to, err := s.Billing.Checkout(ctx, u.ID, o.Key)
	if errors.Is(err, billing.ErrSamePlan) { // a contract runs, made in another tab
		http.Redirect(w, r, "/plan", http.StatusSeeOther)
		return
	}
	if err != nil {
		again(http.StatusBadGateway, func(d *views.OrderData) { d.Problem = s.billingProblem(r, err) })
		return
	}
	s.render(w, r, http.StatusOK, views.ForwardPage(s.publicData(r, u), to))
}

func (s *Server) planPage(w http.ResponseWriter, r *http.Request, u *identity.User) {
	if u == nil {
		http.Redirect(w, r, "/login", http.StatusSeeOther)
		return
	}
	notice := ""
	if r.URL.Query().Get("ordered") == "1" { // back from the payment page, maybe before the webhook
		if err := s.Billing.Refresh(r.Context(), u.ID); err != nil {
			s.Logger.WarnContext(r.Context(), "order not refreshed", "err", err)
		}
		p, err := s.plan(r, u)
		notice = "billing.mine.waiting"
		if err == nil && p.Paid() {
			notice = "billing.mine.ordered"
		}
	}
	switch r.URL.Query().Get("done") {
	case "changed":
		notice = "billing.mine.changed"
	case "resumed":
		notice = "billing.mine.resumed"
	}
	if notice != "" {
		notice = views.T(r.Context(), notice)
	}
	s.showPlan(w, r, u, http.StatusOK, notice, false)
}

func (s *Server) showPlan(w http.ResponseWriter, r *http.Request, u *identity.User, status int, notice string, bad bool) {
	ctx := r.Context()
	p, err := s.plan(r, u)
	if err != nil {
		s.failed(w, r, u, err)
		return
	}
	d := views.PlanData{PublicData: s.publicData(r, u), Plan: p, Notice: notice, Bad: bad}
	for _, o := range d.Offers {
		switch o.Key {
		case billing.Free:
			d.Free = o.PerMonth
		case p.Next:
			d.Next = o
		}
	}
	bills, err := s.Billing.Invoices(ctx, u.ID)
	if err != nil {
		s.Logger.WarnContext(ctx, "invoices not read", "err", err)
		d.InvoicesFailed = true
	}
	for _, b := range bills {
		if strings.HasPrefix(b.URL, "https://") || strings.HasPrefix(b.URL, "http://") {
			d.Invoices = append(d.Invoices, views.InvoiceRow{Number: b.Number, Date: views.Day(ctx, b.CreatedAt), Amount: i18n.Euro(views.Locale(ctx), b.Cents),
				URL: b.URL, Paid: b.Paid})
		}
	}
	s.render(w, r, status, views.PlanPage(d))
}

// planPayment leads to the provider's page for the payment method.
func (s *Server) planPayment(w http.ResponseWriter, r *http.Request, u *identity.User) {
	if u == nil {
		http.Redirect(w, r, "/login", http.StatusSeeOther)
		return
	}
	to, err := s.Billing.Portal(r.Context(), u.ID)
	if err != nil {
		s.showPlan(w, r, u, http.StatusBadGateway, s.billingProblem(r, err), true)
		return
	}
	s.render(w, r, http.StatusOK, views.ForwardPage(s.publicData(r, u), to))
}

func (s *Server) planResume(w http.ResponseWriter, r *http.Request, u *identity.User) {
	if u == nil {
		http.Redirect(w, r, "/login", http.StatusSeeOther)
		return
	}
	if err := s.Billing.Resume(r.Context(), u.ID); err != nil {
		s.showPlan(w, r, u, http.StatusBadGateway, s.billingProblem(r, err), true)
		return
	}
	http.Redirect(w, r, "/plan?done=resumed", http.StatusSeeOther)
}

// declareData is the form to cancel or withdraw. A user with a contract only confirms; everybody else, also a
// signed-in user without one, can name a contract.
func (s *Server) declareData(r *http.Request, u *identity.User, kind string) (views.DeclareData, error) {
	d := views.DeclareData{PublicData: s.publicData(r, u), Kind: kind}
	if u == nil {
		return d, nil
	}
	d.Name, d.Email = u.DisplayName, u.Email
	p, err := s.plan(r, u)
	if err != nil {
		return d, err
	}
	switch {
	case kind == billing.KindWithdraw && p.WithdrawUntil != nil:
		// The page names the statutory last day; the function works a little longer.
		d.Until = views.Day(r.Context(), billing.LastWithdrawalDay(*p.WithdrawUntil))
	case kind == billing.KindCancel && p.RenewsAt != nil:
		d.Until = views.Day(r.Context(), *p.RenewsAt)
	case kind == billing.KindCancel && p.GraceUntil != nil: // nothing is paid ahead, so it ends today
		d.Until, d.Due = views.Day(r.Context(), time.Now()), true
	}
	return d, nil
}

func (s *Server) declareForm(kind string) func(http.ResponseWriter, *http.Request, *identity.User) {
	return func(w http.ResponseWriter, r *http.Request, u *identity.User) {
		r = inLanguage(w, r, u)
		d, err := s.declareData(r, u, kind)
		if err != nil {
			s.failed(w, r, u, err)
			return
		}
		s.render(w, r, http.StatusOK, views.DeclarePage(d))
	}
}

func (s *Server) declareSubmit(kind string) func(http.ResponseWriter, *http.Request, *identity.User) {
	return func(w http.ResponseWriter, r *http.Request, u *identity.User) {
		ctx := r.Context()
		d, err := s.declareData(r, u, kind)
		if err != nil {
			s.failed(w, r, u, err)
			return
		}
		v := func(name string) string { return views.Cut(strings.TrimSpace(r.PostFormValue(name)), 300) }
		var by *uuid.UUID
		d.Cause = v("reason")
		if d.Until != "" {
			by = &u.ID
		} else {
			d.Name, d.Email, d.Contract = v("name"), v("email"), v("contract")
			if _, err := identity.NormalizeEmail(d.Email); err != nil || d.Name == "" {
				d.Problem = views.T(ctx, "billing.declare.missing")
				s.render(w, r, http.StatusUnprocessableEntity, views.DeclarePage(d))
				return
			}
			if !s.declared.allow(clientIP(r), time.Now()) {
				d.Problem = views.T(ctx, "error.rate_limited")
				s.render(w, r, http.StatusTooManyRequests, views.DeclarePage(d))
				return
			}
		}
		done, err := s.Billing.Declare(ctx, by, kind, billing.Statement{Name: d.Name, Email: d.Email, Contract: d.Contract, Reason: d.Cause})
		if err != nil {
			if d.Problem = s.billingProblem(r, err); d.Problem == "" {
				s.failed(w, r, u, err)
				return
			}
			s.render(w, r, http.StatusConflict, views.DeclarePage(d))
			return
		}
		out := views.DeclaredData{PublicData: d.PublicData, Kind: kind, Received: i18n.Stamp(views.Locale(ctx), done.ReceivedAt.In(views.Zone(ctx))),
			Name: d.Name, Email: d.Email, Contract: d.Contract, Cause: d.Cause}
		if by != nil && done.EndsAt != nil {
			out.Ends = views.Day(ctx, *done.EndsAt)
			if kind == billing.KindWithdraw {
				out.Refund = i18n.Euro(views.Locale(ctx), done.Refund)
			}
		}
		s.render(w, r, http.StatusOK, views.DeclaredPage(out))
	}
}

// maxWebhook bounds a call of the payment provider.
const maxWebhook = 256 << 10

// billingWebhook takes the calls of the payment provider. Only a signature counts, so it needs no session.
func (s *Server) billingWebhook(w http.ResponseWriter, r *http.Request) {
	body, err := io.ReadAll(http.MaxBytesReader(w, r.Body, maxWebhook))
	if err != nil {
		http.Error(w, "too large", http.StatusRequestEntityTooLarge)
		return
	}
	switch err := s.Billing.Receive(r.Context(), body, r.Header.Get("Stripe-Signature")); {
	case errors.Is(err, billing.ErrSignature):
		http.Error(w, "signature", http.StatusBadRequest)
	case err != nil:
		s.Logger.ErrorContext(r.Context(), "payment webhook", "err", err)
		http.Error(w, "try again", http.StatusInternalServerError)
	default:
		w.WriteHeader(http.StatusNoContent)
	}
}
