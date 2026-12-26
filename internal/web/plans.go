package web

import (
	"cmp"
	"context"
	"errors"
	"io"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/a-h/templ"
	"github.com/google/uuid"

	"github.com/1xxn/getafjob/internal/billing"
	"github.com/1xxn/getafjob/internal/identity"
	"github.com/1xxn/getafjob/internal/matching"
	"github.com/1xxn/getafjob/internal/platform/httpx"
	"github.com/1xxn/getafjob/internal/platform/i18n"
	"github.com/1xxn/getafjob/internal/web/views"
)

// billingRoutes adds the plans; without a payment provider none of these pages exist.
func (s *Server) billingRoutes(mux *http.ServeMux) {
	mux.Handle("GET /plans", s.page(s.plansPage))
	s.codes = httpx.NewLimiter(20*time.Second, 10)
	mux.Handle("POST /plans/code", s.limited(s.page(s.codeRedeem)))
	mux.Handle("GET /plans/{plan}", s.page(s.orderPage))
	mux.Handle("POST /plans/{plan}", s.limited(s.page(s.orderSubmit)))
	mux.Handle("GET /plan", s.page(s.planPage))
	mux.Handle("GET /plan/payment", s.limited(s.page(s.planPayment))) // the link in a reminder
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

// codeCookie keeps the code a visitor came with until they have an account.
const codeCookie = "plan_code"

func setCode(w http.ResponseWriter, code string) {
	c := &http.Cookie{Name: codeCookie, Value: code, Path: "/plans", MaxAge: 30 * 24 * 3600, Secure: true, HttpOnly: true, SameSite: http.SameSiteLaxMode}
	if code == "" {
		c.MaxAge = -1
	}
	http.SetCookie(w, c)
}

// coupon looks a code up, slowly enough that nobody tries them out. problem says why it does not count.
func (s *Server) coupon(r *http.Request, u *identity.User, code string) (c billing.Coupon, problem string) {
	ctx := r.Context()
	if !s.codes.Allow(httpx.ClientIP(r), time.Now()) {
		return c, views.T(ctx, "error.rate_limited")
	}
	id := uuid.Nil
	if u != nil {
		id = u.ID
	}
	c, err := s.Billing.Coupon(ctx, id, code)
	return c, s.billingProblem(r, err)
}

func (s *Server) plansPage(w http.ResponseWriter, r *http.Request, u *identity.User) {
	r = inLanguage(w, r, u)
	s.showPlans(w, r, u, http.StatusOK, "")
}

// showPlans lists the plans: for a visitor as they are, for a user with what they can do and what fits them.
func (s *Server) showPlans(w http.ResponseWriter, r *http.Request, u *identity.User, status int, problem string) {
	ctx := r.Context()
	d := views.PlansData{PublicData: s.publicData(r, u), Problem: problem, Code: strings.TrimSpace(r.URL.Query().Get("code"))}
	p, err := s.plan(r, u)
	if err != nil {
		s.failed(w, r, u, err)
		return
	}
	d.Running = p.Paid()
	if c, err := r.Cookie(codeCookie); err == nil && d.Code == "" && u != nil && !d.Running {
		d.Code = c.Value
	}
	var off billing.Coupon
	if d.Code != "" {
		c, bad := s.coupon(r, u, d.Code)
		if bad != "" {
			setCode(w, "")
			d.Problem = cmp.Or(d.Problem, bad)
		} else {
			d.Code, d.Free, off = c.Code, c.Free(), c
			if d.CodeText = s.codeText(ctx, u, c, d.Offers); u == nil {
				setCode(w, c.Code)
			}
		}
	}
	if u == nil {
		for _, o := range d.Offers {
			d.Cards = append(d.Cards, views.PlanCard{Offer: o, Way: billing.WayOrder})
		}
		s.render(w, r, status, views.PlansPage(d))
		return
	}
	d.Name = u.DisplayName
	for _, o := range d.Offers {
		c := views.PlanCard{Offer: o, Yours: o.Key == p.Key}
		if !c.Yours && o.PriceCents > 0 {
			switch c.Way, err = s.Billing.Way(ctx, u.ID, o); {
			case errors.Is(err, billing.ErrRunning) || errors.Is(err, billing.ErrSamePlan):
				if p.EndsAt != nil {
					c.Later = views.Day(ctx, *p.EndsAt)
				}
			case err != nil:
				s.failed(w, r, u, err)
				return
			}
		}
		if off.Holds(o) && c.Way != billing.WayChange && c.Way != "" {
			c.Off = billing.Off(o.PriceCents, off.Percent)
		}
		d.Cards = append(d.Cards, c)
	}
	s.advise(ctx, u, &d)
	s.render(w, r, status, views.PlansInApp(d))
}

// codeText says what a code is good for.
func (s *Server) codeText(ctx context.Context, u *identity.User, c billing.Coupon, offers []billing.Offer) string {
	params := []any{"code", c.Code, "percent", c.Percent, "n", c.Months}
	key := "billing.code.off"
	if c.Free() {
		key = "billing.code.free"
		for _, o := range offers {
			if o.Key == c.Plan {
				params = append(params, "plan", o.Name)
			}
		}
	}
	if u == nil {
		key += "_visitor"
	}
	return views.T(ctx, key, params...)
}

// adviceDays is the time the advice looks back over: as long as a plan counts.
const adviceDays = 30

// advise marks the plan that fits: the smallest one that holds as many applications as jobs appeared that fit the user
// well. Without such jobs, or while something runs that cannot be changed, it says nothing.
func (s *Server) advise(ctx context.Context, u *identity.User, d *views.PlansData) {
	if s.Jobs == nil {
		return
	}
	l, err := s.Jobs.List(ctx, u.ID, matching.Filter{Decisions: []matching.Decision{matching.Match}, FreshnessDays: adviceDays, Page: 1, ItemsOnly: true})
	if err != nil {
		s.Logger.WarnContext(ctx, "jobs for the advice not counted", "err", err)
		return
	}
	if l.Total == 0 {
		return
	}
	best := -1
	for i, c := range d.Cards {
		if c.Pass() || c.PerMonth == 0 {
			continue
		}
		if best < 0 || d.Cards[best].PerMonth < l.Total && c.PerMonth > d.Cards[best].PerMonth ||
			c.PerMonth >= l.Total && c.PerMonth < d.Cards[best].PerMonth {
			best = i
		}
	}
	if best < 0 {
		return
	}
	c := &d.Cards[best]
	c.Best, d.Jobs, d.Best = true, l.Total, c.Name
	switch {
	case c.PriceCents == 0:
		d.Advice = "billing.advice.free"
	case c.PerMonth < l.Total:
		d.Advice = "billing.advice.most"
	default:
		d.Advice = "billing.advice.plan"
	}
}

// codeRedeem takes the free months of a code.
func (s *Server) codeRedeem(w http.ResponseWriter, r *http.Request, u *identity.User) {
	if u == nil {
		http.Redirect(w, r, "/login", http.StatusSeeOther)
		return
	}
	if _, err := s.Billing.Redeem(r.Context(), u.ID, r.PostFormValue("code")); err != nil {
		key := s.billingProblem(r, err)
		if errors.Is(err, billing.ErrRunning) {
			key = views.T(r.Context(), "billing.code.running")
		}
		s.showPlans(w, r, u, http.StatusConflict, key)
		return
	}
	setCode(w, "")
	http.Redirect(w, r, "/plan?done=code", http.StatusSeeOther)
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
	case errors.Is(err, billing.ErrCoupon):
		key = "billing.code.bad"
	case errors.Is(err, billing.ErrCouponUsed):
		key = "billing.code.used"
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
	ctx := r.Context()
	o, err := s.Billing.Offer(ctx, r.PathValue("plan"))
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
		if s.takes(ctx) {
			to = "/signup"
		}
		http.Redirect(w, r, to, http.StatusSeeOther)
		return views.OrderData{}, false
	}
	d := views.OrderData{PublicData: s.publicData(r, u), Name: u.DisplayName, Offer: o, Countries: billing.Countries}
	way, err := s.Billing.Way(ctx, u.ID, o)
	switch {
	case errors.Is(err, billing.ErrSamePlan):
		http.Redirect(w, r, "/plan", http.StatusSeeOther)
		return d, false
	case errors.Is(err, billing.ErrRunning): // the list says from when on it can be ordered
		http.Redirect(w, r, "/plans", http.StatusSeeOther)
		return d, false
	case err != nil:
		s.failed(w, r, u, err)
		return d, false
	}
	p, err := s.plan(r, u)
	if err != nil {
		s.failed(w, r, u, err)
		return d, false
	}
	if d.Country, err = s.country(ctx, u, r.PostFormValue("country")); err != nil {
		s.failed(w, r, u, err)
		return d, false
	}
	d.Gift = p.Status == billing.StatusGift && p.EndsAt != nil
	if way != billing.WayChange {
		if code := r.FormValue("code"); code != "" {
			c, bad := s.coupon(r, u, code)
			switch {
			case bad != "":
				d.Problem = bad
			case !c.Holds(o):
				d.Problem = views.T(ctx, "billing.code.other")
			default:
				d.Coupon = c
			}
		}
	}
	if way == billing.WayOrder {
		return d, true
	}
	d.Have = p.Title(views.Locale(ctx))
	if way == billing.WaySwitch {
		d.Switch, d.Days = true, p.Days
		if d.Back, err = s.Billing.PassLeft(ctx, u.ID); err != nil {
			s.failed(w, r, u, err)
			return d, false
		}
		return d, true
	}
	cents, at, err := s.Billing.Quote(ctx, u.ID, o.Key)
	if err != nil {
		s.showPlan(w, r, u, http.StatusBadGateway, s.billingProblem(r, err), true)
		return d, false
	}
	d.Today, d.At = cents, strconv.FormatInt(at.Unix(), 10)
	if o.PerMonth < p.PerMonth && p.RenewsAt != nil {
		d.From = views.Day(ctx, *p.RenewsAt)
	}
	return d, true
}

// country is what the order page has chosen: what was sent, the last order, or the address in the profile.
func (s *Server) country(ctx context.Context, u *identity.User, sent string) (string, error) {
	if sent != "" {
		return sent, nil
	}
	if last, err := s.Billing.Country(ctx, u.ID); err != nil || last != "" {
		return last, err
	}
	if s.Profile == nil {
		return "", nil
	}
	snap, err := s.Profile.Get(ctx, u.ID)
	if err != nil {
		return "", err
	}
	name := strings.TrimSpace(snap.Profile.Personal.Country)
	for _, c := range billing.Countries {
		if strings.EqualFold(name, c) {
			return c, nil
		}
		for _, l := range i18n.Locales {
			if strings.EqualFold(name, i18n.T(l, "country."+c, nil)) {
				return c, nil
			}
		}
	}
	return "", nil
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
	q := billing.Request{Plan: o.Key, Country: r.PostFormValue("country"), Coupon: r.PostFormValue("code")}
	noCountry, noCheck := !slices.Contains(billing.Countries, q.Country), r.PostFormValue("start") != "now"
	if noCountry || noCheck {
		again(http.StatusUnprocessableEntity, func(d *views.OrderData) { d.NeedsCheck, d.NeedsCountry = noCheck, noCountry })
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
		if err := s.Billing.Change(ctx, u.ID, q, time.Unix(sec, 0)); err != nil && !errors.Is(err, billing.ErrSamePlan) {
			again(http.StatusConflict, func(d *views.OrderData) { d.Problem = s.billingProblem(r, err) })
			return
		}
		s.agreed(ctx, u.ID)
		http.Redirect(w, r, "/plan?done=changed", http.StatusSeeOther)
		return
	}
	to, err := s.Billing.Checkout(ctx, u.ID, q)
	switch {
	case errors.Is(err, billing.ErrSamePlan) || errors.Is(err, billing.ErrRunning): // a contract runs, made in another tab
		http.Redirect(w, r, "/plan", http.StatusSeeOther)
		return
	case errors.Is(err, billing.ErrCoupon) || errors.Is(err, billing.ErrCouponUsed): // the price would not be the one shown
		again(http.StatusConflict, func(d *views.OrderData) { d.Problem = s.billingProblem(r, err) })
		return
	case err != nil:
		again(http.StatusBadGateway, func(d *views.OrderData) { d.Problem = s.billingProblem(r, err) })
		return
	}
	s.agreed(ctx, u.ID)
	setCode(w, "")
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
	case "code":
		notice = "billing.mine.code"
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
	offers, err := s.Billing.Offers(ctx)
	if err != nil {
		s.failed(w, r, u, err)
		return
	}
	d := views.PlanData{Name: u.DisplayName, Plan: p, Notice: notice, Bad: bad}
	for _, o := range offers {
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
			x := views.InvoiceRow{Number: b.Number, Date: views.Day(ctx, b.CreatedAt), Amount: i18n.Euro(views.Locale(ctx), b.Cents), URL: b.URL, Paid: b.Paid}
			if b.Refunded > 0 {
				x.Back = i18n.Euro(views.Locale(ctx), b.Refunded)
			}
			d.Invoices = append(d.Invoices, x)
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
	d.User, d.Name, d.Email = u.DisplayName, u.DisplayName, u.Email
	p, err := s.plan(r, u)
	if err != nil {
		return d, err
	}
	switch {
	case kind == billing.KindWithdraw && p.WithdrawUntil != nil:
		// The page names the statutory last day; the function works a little longer.
		d.Until = views.Day(r.Context(), billing.LastWithdrawalDay(*p.WithdrawUntil))
	case kind == billing.KindCancel && p.Status == billing.StatusPass:
		d.Until, d.Pass = views.Day(r.Context(), *p.EndsAt), true
	case kind == billing.KindCancel && p.RenewsAt != nil:
		d.Until = views.Day(r.Context(), *p.RenewsAt)
	case kind == billing.KindCancel && p.GraceUntil != nil: // nothing is paid ahead, so it ends today
		d.Until, d.Due = views.Day(r.Context(), time.Now()), true
	}
	return d, nil
}

// declarePage and declaredPage pick the frame: the app for users, the visitors' pages for everybody else.
func declarePage(d views.DeclareData) templ.Component {
	if d.User != "" {
		return views.DeclareInApp(d)
	}
	return views.DeclarePage(d)
}

func declaredPage(d views.DeclaredData) templ.Component {
	if d.User != "" {
		return views.DeclaredInApp(d)
	}
	return views.DeclaredPage(d)
}

func (s *Server) declareForm(kind string) func(http.ResponseWriter, *http.Request, *identity.User) {
	return func(w http.ResponseWriter, r *http.Request, u *identity.User) {
		r = inLanguage(w, r, u)
		d, err := s.declareData(r, u, kind)
		if err != nil {
			s.failed(w, r, u, err)
			return
		}
		s.render(w, r, http.StatusOK, declarePage(d))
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
				s.render(w, r, http.StatusUnprocessableEntity, declarePage(d))
				return
			}
			if !s.declared.Allow(httpx.ClientIP(r), time.Now()) {
				d.Problem = views.T(ctx, "error.rate_limited")
				s.render(w, r, http.StatusTooManyRequests, declarePage(d))
				return
			}
		}
		done, err := s.Billing.Declare(ctx, by, kind, billing.Statement{Name: d.Name, Email: d.Email, Contract: d.Contract, Reason: d.Cause})
		if err != nil {
			if d.Problem = s.billingProblem(r, err); d.Problem == "" {
				s.failed(w, r, u, err)
				return
			}
			s.render(w, r, http.StatusConflict, declarePage(d))
			return
		}
		out := views.DeclaredData{PublicData: d.PublicData, User: d.User, Kind: kind, Received: i18n.Stamp(views.Locale(ctx), done.ReceivedAt.In(views.Zone(ctx))),
			Name: d.Name, Email: d.Email, Contract: d.Contract, Cause: d.Cause}
		if by != nil && done.EndsAt != nil {
			out.Ends = views.Day(ctx, *done.EndsAt)
			if kind == billing.KindWithdraw {
				out.Refund = i18n.Euro(views.Locale(ctx), done.Refund)
			}
		}
		s.render(w, r, http.StatusOK, declaredPage(out))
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
