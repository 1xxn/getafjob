package web

import (
	"errors"
	"math"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/google/uuid"

	"github.com/1xxn/getafjob/internal/billing"
	"github.com/1xxn/getafjob/internal/identity"
	"github.com/1xxn/getafjob/internal/web/views"
)

func (s *Server) moneyRoutes() []operatorRoute {
	list := []operatorRoute{{pattern: "GET /admin/money", handle: s.consoleMoney}}
	if !s.Billing.Enabled() {
		return list
	}
	return append(list, operatorRoute{pattern: "POST /admin/money/declarations/{id}", code: "admin.declaration_carried_out", fresh: true, handle: s.declarationFinish},
		operatorRoute{pattern: "GET /admin/money/plans", handle: s.consolePlans},
		operatorRoute{pattern: "POST /admin/money/plans", code: "admin.plan_saved", fresh: true, handle: s.planSave},
		operatorRoute{pattern: "POST /admin/money/plans/{key}/end", code: "admin.plan_ended", fresh: true, handle: s.planEnd},
		operatorRoute{pattern: "GET /admin/money/codes", handle: s.consoleCodes},
		operatorRoute{pattern: "POST /admin/money/codes", code: "admin.code_made", handle: s.codeAdd},
		operatorRoute{pattern: "POST /admin/money/codes/{code}/end", code: "admin.code_ended", handle: s.codeEnd},
		operatorRoute{pattern: "GET /admin/money/records", handle: s.consoleRecords},
		operatorRoute{pattern: "POST /admin/money/records", code: "admin.record_read", fresh: true, limited: true, handle: s.recordFind},
		operatorRoute{pattern: "GET /admin/customers/{id}/bills", handle: s.consoleBills},
		operatorRoute{pattern: "POST /admin/customers/{id}/refund", code: "admin.refunded", fresh: true, handle: s.refund})
}

// consoleMoney answers how the business does: revenue, customers per plan, and what waits for a person.
func (s *Server) consoleMoney(w http.ResponseWriter, r *http.Request, u *identity.User) {
	ctx, now := r.Context(), time.Now()
	d := views.MoneyData{Name: u.DisplayName, Off: !s.Billing.Enabled()}
	if d.Off {
		s.render(w, r, http.StatusOK, views.MoneyPage(d))
		return
	}
	var err error
	if d.Numbers, err = s.Billing.Numbers(ctx); err == nil {
		d.Offers, err = s.Billing.Offers(ctx)
	}
	if err == nil {
		d.Days, err = s.Operator.Days(ctx, now.AddDate(0, 0, 1-2*overviewDays), now)
	}
	if err != nil {
		s.failed(w, r, u, err)
		return
	}
	s.render(w, r, http.StatusOK, views.MoneyPage(d))
}

// declarationFinish carries out a declaration of a known contract, or closes one that was dealt with by hand.
func (s *Server) declarationFinish(w http.ResponseWriter, r *http.Request, u *identity.User) {
	id, ok := pathID(r)
	if !ok {
		s.notFound(w, r, u)
		return
	}
	err := s.Billing.Finish(r.Context(), id)
	if errors.Is(err, billing.ErrNotFound) {
		s.notFound(w, r, u)
		return
	}
	if err != nil {
		s.failed(w, r, u, err)
		return
	}
	logDetail(r, "declaration", id)
	s.flashed(w, r, "flash.console.declaration", "/admin/money")
}

// fields reads the fields of a form as they were typed.
func fields(r *http.Request, names ...string) views.Form {
	f := views.Form{Values: map[string]string{}, Checks: map[string]bool{}, Errors: map[string]string{}}
	for _, n := range names {
		f.Values[n] = strings.TrimSpace(r.PostFormValue(n))
	}
	return f
}

// refused puts what billing does not take into the form; false: another error.
func refused(r *http.Request, f views.Form, err error) bool {
	var bad *billing.InvalidError
	if !errors.As(err, &bad) {
		return false
	}
	f.Errors[bad.Field] = views.T(r.Context(), "admin.invalid."+bad.Reason)
	return true
}

// cents reads an amount as people write it: 12.99, 12,99 or 12. What is no amount is -1, which billing refuses.
func cents(t string) int {
	f, err := strconv.ParseFloat(strings.ReplaceAll(strings.Trim(t, " \u00a0€"), ",", "."), 64)
	if err != nil || f < 0 || f > 1e6 {
		return -1
	}
	return int(math.Round(f * 100))
}

// whole reads a number; empty is 0, what is none -1.
func whole(t string) int {
	if t == "" {
		return 0
	}
	n, err := strconv.ParseInt(t, 10, 32)
	if err != nil {
		return -1
	}
	return int(n)
}

// dayOf reads a day of a form in the zone of the page; zero when it is empty.
func dayOf(r *http.Request, t string) time.Time {
	d, _ := time.ParseInLocation(time.DateOnly, t, views.Zone(r.Context()))
	return d
}

func (s *Server) consolePlans(w http.ResponseWriter, r *http.Request, u *identity.User) {
	s.offersPage(w, r, u, http.StatusOK, views.Form{})
}

func (s *Server) offersPage(w http.ResponseWriter, r *http.Request, u *identity.User, status int, f views.Form) {
	list, err := s.Billing.Plans(r.Context())
	if err != nil {
		s.failed(w, r, u, err)
		return
	}
	s.render(w, r, status, views.PlansConsole(views.PlansConsoleData{Name: u.DisplayName, Versions: list, Form: f, Now: time.Now()}))
}

// planSave adds a version of a plan; running contracts keep what they have.
func (s *Server) planSave(w http.ResponseWriter, r *http.Request, u *identity.User) {
	f := fields(r, "key", "name", "per_month", "price", "days", "from")
	o := billing.Offer{Key: f.Values["key"], Name: f.Values["name"], PerMonth: whole(f.Values["per_month"]), PriceCents: cents(f.Values["price"]), Days: whole(f.Values["days"]), From: dayOf(r, f.Values["from"])}
	saved, err := s.Billing.SavePlan(r.Context(), u.ID, o)
	switch {
	case refused(r, f, err):
		s.offersPage(w, r, u, http.StatusUnprocessableEntity, f)
	case err != nil:
		s.failed(w, r, u, err)
	default:
		logDetail(r, "plan", saved.Key)
		logDetail(r, "version", saved.Version)
		logDetail(r, "cents", saved.PriceCents)
		logDetail(r, "per_month", saved.PerMonth)
		s.flashed(w, r, "flash.console.saved", "/admin/money/plans")
	}
}

func (s *Server) planEnd(w http.ResponseWriter, r *http.Request, u *identity.User) {
	key := r.PathValue("key")
	if err := s.Billing.EndPlan(r.Context(), key); errors.Is(err, billing.ErrNotFound) {
		s.notFound(w, r, u)
		return
	} else if err != nil {
		s.failed(w, r, u, err)
		return
	}
	logDetail(r, "plan", key)
	s.flashed(w, r, "flash.console.plan_ended", "/admin/money/plans")
}

func (s *Server) consoleCodes(w http.ResponseWriter, r *http.Request, u *identity.User) {
	s.codesPage(w, r, u, http.StatusOK, views.Form{Values: map[string]string{"percent": "20", "months": "3"}})
}

func (s *Server) codesPage(w http.ResponseWriter, r *http.Request, u *identity.User, status int, f views.Form) {
	d := views.CodesData{Name: u.DisplayName, Form: f, Now: time.Now()}
	if s.Public.Base != nil {
		d.Base = strings.TrimRight(s.Public.Base.String(), "/")
	}
	var err error
	if d.List, err = s.Billing.Coupons(r.Context()); err == nil {
		d.Offers, err = s.Billing.Offers(r.Context())
	}
	if err != nil {
		s.failed(w, r, u, err)
		return
	}
	s.render(w, r, status, views.CodesConsole(d))
}

// codeAdd makes a code: percent off for some months, or some months of a plan for nothing.
func (s *Server) codeAdd(w http.ResponseWriter, r *http.Request, u *identity.User) {
	f := fields(r, "kind", "code", "percent", "months", "plan", "max_uses", "until", "note")
	c := billing.Coupon{Code: f.Values["code"], Months: whole(f.Values["months"]), Plan: f.Values["plan"], MaxUses: whole(f.Values["max_uses"]), Note: f.Values["note"]}
	if f.Values["kind"] != "free" {
		if c.Percent = whole(f.Values["percent"]); c.Percent == 0 {
			c.Percent = -1 // nothing off is a mistake, not a gift
		}
	}
	if d := dayOf(r, f.Values["until"]); !d.IsZero() {
		d = d.AddDate(0, 0, 1) // the day counts
		c.Until = &d
	}
	made, err := s.Billing.AddCoupon(r.Context(), u.ID, c)
	switch {
	case refused(r, f, err):
		s.codesPage(w, r, u, http.StatusUnprocessableEntity, f)
	case err != nil:
		s.failed(w, r, u, err)
	default:
		logDetail(r, "code", made.Code)
		s.flashed(w, r, "flash.console.code_made", "/admin/money/codes")
	}
}

func (s *Server) codeEnd(w http.ResponseWriter, r *http.Request, u *identity.User) {
	code := r.PathValue("code")
	if err := s.Billing.EndCoupon(r.Context(), code); errors.Is(err, billing.ErrNotFound) {
		s.notFound(w, r, u)
		return
	} else if err != nil {
		s.failed(w, r, u, err)
		return
	}
	logDetail(r, "code", code)
	s.flashed(w, r, "flash.console.code_ended", "/admin/money/codes")
}

func (s *Server) consoleRecords(w http.ResponseWriter, r *http.Request, u *identity.User) {
	s.render(w, r, http.StatusOK, views.RecordsConsole(views.RecordsData{Name: u.DisplayName}))
}

// recordFind opens what is kept of the contracts of somebody whose account is gone. Every look is in the log, without
// the address.
func (s *Server) recordFind(w http.ResponseWriter, r *http.Request, u *identity.User) {
	d := views.RecordsData{Name: u.DisplayName, Address: strings.TrimSpace(r.PostFormValue("address")), Asked: true}
	var err error
	if d.List, err = s.Billing.Archived(r.Context(), d.Address); err != nil {
		s.failed(w, r, u, err)
		return
	}
	logDetail(r, "found", len(d.List))
	s.render(w, r, http.StatusOK, views.RecordsConsole(d))
}

func (s *Server) consoleBills(w http.ResponseWriter, r *http.Request, u *identity.User) {
	id, ok := pathID(r)
	if !ok {
		s.notFound(w, r, u)
		return
	}
	s.billsPage(w, r, u, id, http.StatusOK, views.Form{})
}

// billsPage asks the payment provider for the bills of a customer, so it is a page of its own.
func (s *Server) billsPage(w http.ResponseWriter, r *http.Request, u *identity.User, id uuid.UUID, status int, f views.Form) {
	ctx := r.Context()
	c, err := s.Identity.UserByID(ctx, id)
	if errors.Is(err, identity.ErrNotFound) {
		s.notFound(w, r, u)
		return
	}
	if err != nil {
		s.failed(w, r, u, err)
		return
	}
	d := views.BillsData{Name: u.DisplayName, ID: id.String(), Customer: c.DisplayName, Form: f, NewID: uuid.New}
	if d.Customer == "" {
		d.Customer = c.Email
	}
	if d.Bills, err = s.Billing.Invoices(ctx, id); err != nil { // the provider does not answer: the rest is still true
		s.Logger.WarnContext(ctx, "bills", "err", err)
		d.Bills, d.Silent = nil, true
	}
	if d.Refunds, err = s.Billing.Refunds(ctx, id); err != nil {
		s.failed(w, r, u, err)
		return
	}
	if r.Method != http.MethodGet {
		w.Header().Set("HX-Replace-Url", "/admin/customers/"+id.String()+"/bills")
	}
	s.render(w, r, status, views.BillsConsole(d))
}

// refund pays part of a bill, or all of it, back. The form carries an ID, so that sending it twice pays once.
func (s *Server) refund(w http.ResponseWriter, r *http.Request, u *identity.User) {
	id, ok := pathID(r)
	if !ok {
		s.notFound(w, r, u)
		return
	}
	logSubject(r, id)
	f := fields(r, "id", "invoice", "cents", "note")
	f.Checks["end"] = r.PostFormValue("end") == "on"
	q := billing.RefundRequest{UserID: id, Invoice: f.Values["invoice"], Cents: cents(f.Values["cents"]), Note: f.Values["note"], By: u.ID, End: f.Checks["end"]}
	q.ID, _ = uuid.Parse(f.Values["id"])
	_, err := s.Billing.Refund(r.Context(), q)
	switch {
	case refused(r, f, err):
		s.billsPage(w, r, u, id, http.StatusUnprocessableEntity, f)
	case err != nil:
		s.failed(w, r, u, err)
	default:
		logDetail(r, "cents", q.Cents)
		logDetail(r, "reason", q.Note)
		logDetail(r, "end", q.End)
		s.flashed(w, r, "flash.console.refunded", "/admin/customers/"+id.String()+"/bills")
	}
}
