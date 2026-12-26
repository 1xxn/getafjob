package web

import (
	"context"
	"errors"
	"net/http"
	"slices"
	"time"

	"github.com/google/uuid"

	"github.com/1xxn/getafjob/internal/application"
	"github.com/1xxn/getafjob/internal/billing"
	"github.com/1xxn/getafjob/internal/identity"
	"github.com/1xxn/getafjob/internal/legal"
	"github.com/1xxn/getafjob/internal/platform/i18n"
	"github.com/1xxn/getafjob/internal/web/views"
)

// accountRoutes are the pages about the account itself: its address, its end and the terms it goes by.
func (s *Server) accountRoutes(mux *http.ServeMux) {
	mux.Handle("GET /account/address", s.page(s.addressPage))
	mux.Handle("POST /account/address", s.limited(s.page(s.addressChange)))
	mux.Handle("GET /address/{token}", s.page(s.addressConfirm))
	mux.Handle("POST /address/{token}", s.limited(s.page(s.addressConfirmed)))
	mux.Handle("GET /address/undo/{token}", s.page(s.addressUndo))
	mux.Handle("POST /address/undo/{token}", s.limited(s.page(s.addressUndone)))
	mux.Handle("GET /account/delete", s.page(s.deletePage))
	mux.Handle("GET /terms/new", s.page(s.newTerms))
	mux.Handle("POST /terms/new", s.page(s.acceptTerms))
	mux.Handle("POST /terms/later", s.page(s.laterTerms))
	mux.Handle("GET /terms/mine", s.page(s.acceptedTerms))
}

func (s *Server) addressPage(w http.ResponseWriter, r *http.Request, u *identity.User) {
	s.showAddress(w, r, u, http.StatusOK, views.AddressData{})
}

func (s *Server) showAddress(w http.ResponseWriter, r *http.Request, u *identity.User, status int, d views.AddressData) {
	if u == nil {
		http.Redirect(w, r, "/login", http.StatusSeeOther)
		return
	}
	d.Name, d.Email = u.DisplayName, u.Email
	c, err := s.Identity.WaitingAddress(r.Context(), u.ID)
	if err != nil {
		s.failed(w, r, u, err)
		return
	}
	if c != nil {
		d.Waiting, d.Until = c.NewEmail, i18n.Stamp(views.Locale(r.Context()), c.ExpiresAt.In(views.Zone(r.Context())))
	}
	s.render(w, r, status, views.AddressPage(d))
}

func (s *Server) addressChange(w http.ResponseWriter, r *http.Request, u *identity.User) {
	if u == nil {
		http.Redirect(w, r, "/login", http.StatusSeeOther)
		return
	}
	email := r.PostFormValue("email")
	key := ""
	switch err := s.Identity.RequestAddress(r.Context(), u.ID, sessionToken(r), email); {
	case err == nil:
		s.showAddress(w, r, u, http.StatusOK, views.AddressData{Sent: true})
		return
	case errors.Is(err, identity.ErrReauthRequired):
		http.Redirect(w, r, "/login?reauth=1", http.StatusSeeOther)
		return
	case errors.Is(err, identity.ErrInvalidEmail):
		key = "address.invalid"
	case errors.Is(err, identity.ErrThrowaway):
		key = "address.throwaway"
	case errors.Is(err, identity.ErrTooMany):
		key = "address.too_many"
	default:
		s.failed(w, r, u, err)
		return
	}
	s.showAddress(w, r, u, http.StatusUnprocessableEntity, views.AddressData{New: email, Error: views.T(r.Context(), key)})
}

// addressConfirm is the page behind the link in the new mailbox. It counts only for whoever asked, signed in.
func (s *Server) addressConfirm(w http.ResponseWriter, r *http.Request, u *identity.User) {
	ctx, token := r.Context(), r.PathValue("token")
	title := views.T(ctx, "address.confirm.title")
	if u == nil {
		s.render(w, r, http.StatusOK, views.AddressLink(s.publicData(r, nil), title, views.T(ctx, "address.confirm.login"), "", ""))
		return
	}
	c, err := s.Identity.WaitingAddress(ctx, u.ID)
	if err != nil {
		s.failed(w, r, u, err)
		return
	}
	if _, ok := identity.ParseToken(token); !ok || c == nil {
		s.problem(w, r, u, http.StatusBadRequest, "address.title", views.T(ctx, "address.confirm.gone"))
		return
	}
	s.render(w, r, http.StatusOK, views.AddressLink(s.publicData(r, nil), title, views.T(ctx, "address.confirm.text", "email", c.NewEmail, "old", u.Email), "/address/"+token, views.T(ctx, "address.submit")))
}

func (s *Server) addressConfirmed(w http.ResponseWriter, r *http.Request, u *identity.User) {
	if u == nil {
		http.Redirect(w, r, "/login", http.StatusSeeOther)
		return
	}
	ctx := r.Context()
	err := s.Identity.ConfirmAddress(ctx, u.ID, sessionToken(r), r.PathValue("token"))
	switch {
	case errors.Is(err, identity.ErrInvalidToken):
		s.problem(w, r, u, http.StatusBadRequest, "address.title", views.T(ctx, "address.confirm.gone"))
		return
	case errors.Is(err, identity.ErrEmailTaken):
		s.problem(w, r, u, http.StatusConflict, "address.title", views.T(ctx, "address.taken"))
		return
	case err != nil:
		s.failed(w, r, u, err)
		return
	}
	s.contactChanged(ctx, u.ID)
	s.flash(w, "flash.address")
	http.Redirect(w, r, "/account/address", http.StatusSeeOther)
}

// contactChanged has the bills go to the new address. The change stands also when that fails.
func (s *Server) contactChanged(ctx context.Context, id uuid.UUID) {
	if !s.Billing.Enabled() {
		return
	}
	if err := s.Billing.ContactChanged(ctx, id); err != nil {
		s.Logger.ErrorContext(ctx, "new address not told to the payment provider", "err", err, "user", id)
	}
}

func (s *Server) addressUndo(w http.ResponseWriter, r *http.Request, u *identity.User) {
	ctx, token := r.Context(), r.PathValue("token")
	if _, ok := identity.ParseToken(token); !ok {
		s.problem(w, r, nil, http.StatusBadRequest, "address.undo.title", views.T(ctx, "address.undo.gone"))
		return
	}
	s.render(w, r, http.StatusOK, views.AddressLink(s.publicData(r, nil), views.T(ctx, "address.undo.title"), views.T(ctx, "address.undo.text"), "/address/undo/"+token, views.T(ctx, "address.undo.submit")))
}

func (s *Server) addressUndone(w http.ResponseWriter, r *http.Request, _ *identity.User) {
	ctx := r.Context()
	u, err := s.Identity.UndoAddress(ctx, r.PathValue("token"))
	switch {
	case errors.Is(err, identity.ErrInvalidToken):
		s.problem(w, r, nil, http.StatusBadRequest, "address.undo.title", views.T(ctx, "address.undo.gone"))
		return
	case errors.Is(err, identity.ErrEmailTaken):
		s.problem(w, r, nil, http.StatusConflict, "address.undo.title", views.T(ctx, "address.undo.taken", "email", s.legal(ctx).Operator.Email))
		return
	case err != nil:
		s.failed(w, r, nil, err)
		return
	}
	s.contactChanged(ctx, u.ID)
	clearSession(w)
	s.render(w, r, http.StatusOK, views.AddressLink(s.publicData(r, nil), views.T(ctx, "address.title"), views.T(ctx, "address.undo.done"), "", ""))
}

// waiting are the states in which an employer has the application and has not decided.
var waiting = []application.State{application.Submitted, application.Confirmed, application.Interview}

// deletePage names what goes with the account.
func (s *Server) deletePage(w http.ResponseWriter, r *http.Request, u *identity.User) {
	if u == nil {
		http.Redirect(w, r, "/login", http.StatusSeeOther)
		return
	}
	ctx := r.Context()
	d := views.DeleteData{Name: u.DisplayName}
	if s.Apps != nil {
		list, err := s.Apps.UserApplications(ctx, u.ID)
		if err != nil {
			s.failed(w, r, u, err)
			return
		}
		d.Apps = len(list)
		for _, a := range list {
			if a.State.Open() || slices.Contains(waiting, a.State) {
				d.Open++
			}
		}
	}
	if s.Mail != nil {
		addr, _, err := s.Mail.Address(ctx, u.ID)
		if err != nil {
			s.failed(w, r, u, err)
			return
		}
		d.Address = addr
	}
	if s.Billing.Enabled() {
		p, err := s.Billing.Plan(ctx, u.ID)
		if err != nil {
			s.failed(w, r, u, err)
			return
		}
		record, err := s.Billing.Record(ctx, u.ID)
		if err != nil {
			s.failed(w, r, u, err)
			return
		}
		d.Paid = len(record.Orders)+len(record.Declarations) > 0
		until := p.EndsAt
		if until == nil {
			until = p.RenewsAt
		}
		if p.Paid() && until != nil {
			d.Plan, d.Until, d.Withdraw = p.Title(views.Locale(ctx)), views.Day(ctx, *until), p.WithdrawUntil != nil
		}
	}
	s.render(w, r, http.StatusOK, views.DeletePage(d))
}

// termsNow are the terms as they are shown right now, in the language of the page.
func (s *Server) termsNow(ctx context.Context) identity.Terms {
	l := views.Locale(ctx)
	return identity.Terms{Version: legal.Version, Locale: l, Text: legal.Text(i18n.T(l, "legal.terms.title", nil), legal.Terms(l, s.legal(ctx)))}
}

// agreed records that the user agreed to the terms. Nothing here keeps anybody from what they were doing.
func (s *Server) agreed(ctx context.Context, id uuid.UUID) {
	if !s.legal(ctx).Operator.Known() {
		return
	}
	if err := s.Identity.AcceptTerms(ctx, id, s.termsNow(ctx)); err != nil {
		s.Logger.WarnContext(ctx, "terms not recorded", "err", err)
		return
	}
	s.terms.Store(id, legal.Version)
}

// termsCookie hides the question about new terms for a while.
const termsCookie = "terms_later"

// asksForTerms reports whether the user has yet to agree to the terms as they are now. Who has agreed is remembered, so
// that a page costs a look at the database only until then.
func (s *Server) asksForTerms(r *http.Request, u *identity.User) bool {
	ctx := r.Context()
	if v, ok := s.terms.Load(u.ID); ok && v == legal.Version || !s.legal(ctx).Operator.Known() {
		return false
	}
	if c, err := r.Cookie(termsCookie); err == nil && c.Value == legal.Version {
		return false
	}
	list, err := s.Identity.AcceptedTerms(ctx, u.ID)
	if err != nil {
		if !isCanceled(err) {
			s.Logger.WarnContext(ctx, "accepted terms not read", "err", err)
		}
		return false
	}
	for _, t := range list {
		if t.Version == legal.Version {
			s.terms.Store(u.ID, legal.Version)
			return false
		}
	}
	return true
}

func (s *Server) newTerms(w http.ResponseWriter, r *http.Request, u *identity.User) {
	if u == nil {
		http.Redirect(w, r, "/terms", http.StatusSeeOther)
		return
	}
	s.render(w, r, http.StatusOK, views.NewTerms(u.DisplayName, legal.Terms(views.Locale(r.Context()), s.legal(r.Context()))))
}

func (s *Server) acceptTerms(w http.ResponseWriter, r *http.Request, u *identity.User) {
	if u == nil {
		http.Redirect(w, r, "/login", http.StatusSeeOther)
		return
	}
	if err := s.Identity.AcceptTerms(r.Context(), u.ID, s.termsNow(r.Context())); err != nil {
		s.failed(w, r, u, err)
		return
	}
	s.terms.Store(u.ID, legal.Version)
	s.flash(w, "flash.terms")
	http.Redirect(w, r, "/", http.StatusSeeOther)
}

func (s *Server) laterTerms(w http.ResponseWriter, r *http.Request, _ *identity.User) {
	http.SetCookie(w, &http.Cookie{Name: termsCookie, Value: legal.Version, Path: "/", MaxAge: int((7 * 24 * time.Hour).Seconds()), HttpOnly: true, Secure: true, SameSite: http.SameSiteLaxMode})
	http.Redirect(w, r, localBack(r.PostFormValue("back")), http.StatusSeeOther) //nolint:gosec // localBack keeps only paths on this site
}

func (s *Server) acceptedTerms(w http.ResponseWriter, r *http.Request, u *identity.User) {
	if u == nil {
		http.Redirect(w, r, "/login", http.StatusSeeOther)
		return
	}
	ctx := r.Context()
	list, err := s.Identity.AcceptedTerms(ctx, u.ID)
	if err != nil {
		s.failed(w, r, u, err)
		return
	}
	rows := make([]views.AcceptedRow, len(list))
	for i, t := range list {
		rows[i] = views.AcceptedRow{Version: t.Version, At: i18n.Stamp(views.Locale(ctx), t.At.In(views.Zone(ctx))), Text: t.Text}
	}
	s.render(w, r, http.StatusOK, views.AcceptedTerms(u.DisplayName, s.legal(ctx).Operator.Email, rows))
}

// planBar is what the frame shows of the plan.
func (s *Server) planBar(ctx context.Context, u *identity.User) *views.PlanBar {
	if !s.Billing.Enabled() {
		return nil
	}
	g, err := s.Billing.Glance(ctx, u.ID)
	if err != nil {
		if !isCanceled(err) {
			s.Logger.WarnContext(ctx, "plan not read", "err", err)
		}
		return nil
	}
	b := &views.PlanBar{Title: g.Title(views.Locale(ctx)), Used: g.Used, Limit: g.PerMonth}
	if g.Status == billing.StatusPastDue && g.Until != nil {
		b.Due = views.Day(ctx, *g.Until)
	}
	return b
}
