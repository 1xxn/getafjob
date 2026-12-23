package web

import (
	"errors"
	"net/http"
	"strings"

	"github.com/1xxn/getafjob/internal/identity"
	"github.com/1xxn/getafjob/internal/platform/i18n"
	"github.com/1xxn/getafjob/internal/web/views"
)

// TermsVersion names the terms and the privacy policy a new user accepts; change it with their texts.
const TermsVersion = "2026-12-24"

// Public is what visitors without an account see.
type Public struct {
	SignUp   string // closed, waitlist or open
	Operator views.Operator
	Model    bool // a language model helps with form questions; the privacy policy says so
}

func (p Public) open() bool { return p.SignUp == "open" || p.SignUp == "waitlist" }

// publicRoutes adds the pages for visitors.
func (s *Server) publicRoutes(mux *http.ServeMux) {
	mux.Handle("GET /{$}", s.page(s.front))
	mux.Handle("GET /signup", s.page(s.signUpForm))
	mux.Handle("POST /signup", s.limited(s.page(s.signUpSubmit)))
	mux.Handle("GET /imprint", s.page(s.imprintPage))
	mux.Handle("GET /terms", s.page(s.termsPage))
	mux.Handle("GET /privacy", s.page(s.privacyPage))
}

// inLanguage lets a visitor pick the language of a public page with ?lang=, whatever their browser asks for.
func inLanguage(r *http.Request) *http.Request {
	if l := r.URL.Query().Get("lang"); l == string(i18n.EN) || l == string(i18n.DE) {
		return r.WithContext(views.WithLocale(r.Context(), i18n.Locale(l)))
	}
	return r
}

func (s *Server) publicData() views.PublicData {
	return views.PublicData{SignUp: s.Public.SignUp, Operator: s.Public.Operator, Model: s.Public.Model}
}

// front is the start page: Today for users, the product page for visitors where they can get an account, else the
// sign-in.
func (s *Server) front(w http.ResponseWriter, r *http.Request, u *identity.User) {
	if u != nil || !s.Public.open() {
		s.home(w, r, u)
		return
	}
	s.render(w, inLanguage(r), http.StatusOK, views.Landing(s.publicData(), "", ""))
}

func (s *Server) signUpForm(w http.ResponseWriter, r *http.Request, u *identity.User) {
	switch {
	case u != nil:
		http.Redirect(w, r, "/", http.StatusSeeOther)
	case !s.Public.open():
		http.Redirect(w, r, "/login", http.StatusSeeOther)
	default:
		s.render(w, inLanguage(r), http.StatusOK, views.SignUpPage(s.publicData(), "", ""))
	}
}

// signUpSubmit answers the same for every usable address, so nobody learns who has an account.
func (s *Server) signUpSubmit(w http.ResponseWriter, r *http.Request, u *identity.User) {
	if u != nil || !s.Public.open() {
		http.Redirect(w, r, "/", http.StatusSeeOther)
		return
	}
	r = inLanguage(r)
	ctx, email := r.Context(), strings.TrimSpace(r.PostFormValue("email"))
	req := identity.SignUpRequest{Email: email, Locale: views.Locale(ctx), Client: clientIP(r)}
	var err error
	if s.Public.SignUp == "open" {
		err = s.Identity.SignUp(ctx, req)
	} else {
		err = s.Identity.JoinWaitlist(ctx, req)
	}
	switch {
	case errors.Is(err, identity.ErrInvalidEmail):
		s.render(w, r, http.StatusUnprocessableEntity, views.SignUpPage(s.publicData(), email, views.T(ctx, "signup.error.email")))
	case errors.Is(err, identity.ErrThrowaway):
		s.render(w, r, http.StatusUnprocessableEntity, views.SignUpPage(s.publicData(), email, views.T(ctx, "signup.error.throwaway")))
	case err != nil:
		s.failed(w, r, nil, err)
	default:
		s.render(w, r, http.StatusOK, views.SignUpSent(s.publicData()))
	}
}

// imprintPage names the operator; an instance without one has no imprint and no terms.
func (s *Server) imprintPage(w http.ResponseWriter, r *http.Request, u *identity.User) {
	if !s.Public.Operator.Known() {
		s.notFound(w, r, u)
		return
	}
	s.render(w, inLanguage(r), http.StatusOK, views.Imprint(s.publicData()))
}

func (s *Server) termsPage(w http.ResponseWriter, r *http.Request, u *identity.User) {
	if !s.Public.Operator.Known() {
		s.notFound(w, r, u)
		return
	}
	s.render(w, inLanguage(r), http.StatusOK, views.Terms(s.publicData()))
}

func (s *Server) privacyPage(w http.ResponseWriter, r *http.Request, u *identity.User) {
	if s.Public.Operator.Known() {
		s.render(w, inLanguage(r), http.StatusOK, views.PrivacyPolicy(s.publicData()))
		return
	}
	d := views.PrivacyData{}
	if u != nil {
		d.UserName, d.Passkeys = u.DisplayName, s.Identity.PasskeysEnabled()
	}
	s.render(w, r, http.StatusOK, views.Privacy(d))
}
