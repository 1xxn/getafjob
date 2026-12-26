package web

import (
	"context"
	"errors"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"time"

	"github.com/1xxn/getafjob/internal/identity"
	"github.com/1xxn/getafjob/internal/legal"
	"github.com/1xxn/getafjob/internal/operator"
	"github.com/1xxn/getafjob/internal/platform/httpx"
	"github.com/1xxn/getafjob/internal/platform/i18n"
	"github.com/1xxn/getafjob/internal/preview"
	"github.com/1xxn/getafjob/internal/support/articles"
	"github.com/1xxn/getafjob/internal/web/views"
)

// Public is what visitors without an account see.
type Public struct {
	SignUp string // closed, waitlist or open
	Legal  legal.Facts
	// Facts are the current ones, when the operator changes them while it runs; nil: Legal holds.
	Facts   func(context.Context) legal.Facts
	Base    *url.URL         // the public address, for links that leave the page
	Preview *preview.Service // jobs that fit a CV; nil: visitors only sign up
	Google  ExternalSignIn   // sign-in with Google; nil: off
}

// ExternalSignIn signs people in with an account elsewhere (oidc.Provider).
type ExternalSignIn interface {
	// Start returns where the browser goes and what it keeps until it is back.
	Start(ctx context.Context) (addr, keep string, err error)
	Finish(ctx context.Context, keep, state, code string) (identity.External, error)
}

// publicRoutes adds the pages for visitors.
func (s *Server) publicRoutes(mux *http.ServeMux) {
	s.uploads = httpx.NewLimiter(3*time.Minute, 6)
	s.declared = httpx.NewLimiter(10*time.Minute, 5)
	mux.Handle("GET /{$}", s.page(s.front))
	mux.Handle("GET /signup", s.page(s.signUpForm))
	mux.Handle("POST /signup", s.limited(s.page(s.signUpSubmit)))
	mux.Handle("GET /imprint", s.page(s.legalPage("imprint")))
	mux.Handle("GET /terms", s.page(s.legalPage("terms")))
	mux.Handle("GET /withdrawal", s.page(s.legalPage("withdrawal")))
	mux.Handle("GET /privacy", s.page(s.legalPage("privacy")))
	mux.Handle("GET /accessibility", s.page(s.legalPage("accessibility")))
	mux.Handle("GET /offline", s.page(func(w http.ResponseWriter, r *http.Request, u *identity.User) {
		s.render(w, r, http.StatusOK, views.Offline(s.publicData(r, u)))
	}))
	mux.Handle("GET /sitemap.xml", cacheFor(24*time.Hour, http.HandlerFunc(s.sitemap)))
	mux.Handle("GET /robots.txt", cacheFor(24*time.Hour, http.HandlerFunc(s.robots)))
	mux.Handle("GET /mail/off/{token}", s.page(s.mailOff))
	mux.Handle("POST /mail/off/{token}", s.limited(s.page(s.mailOffSubmit)))
	if s.Public.Preview != nil {
		mux.Handle("POST /preview", s.page(s.previewUpload))
		mux.Handle("GET /preview", s.page(s.previewPage))
		mux.Handle("POST /preview/search", s.limited(s.page(s.previewSearch)))
		mux.Handle("POST /preview/forget", s.page(s.previewForget))
	}
	if s.Public.Google != nil {
		mux.Handle("GET /login/google", s.limited(s.page(s.googleStart)))
		mux.Handle("GET /login/google/callback", s.limited(s.page(s.googleBack)))
	}
	if s.Billing.Enabled() {
		s.billingRoutes(mux)
	}
}

// languageCookie keeps the language a visitor picked; users have theirs in the account.
const languageCookie = "lang"

func languageOf(s string) (i18n.Locale, bool) {
	l := i18n.Locale(s)
	return l, slices.Contains(i18n.Locales, l)
}

// inLanguage lets a visitor pick the language of the public pages with ?lang=, whatever their browser asks for, and
// remembers it for the next page.
func inLanguage(w http.ResponseWriter, r *http.Request, u *identity.User) *http.Request {
	if l, ok := languageOf(r.URL.Query().Get("lang")); ok {
		if u == nil {
			http.SetCookie(w, &http.Cookie{Name: languageCookie, Value: string(l), Path: "/", MaxAge: 180 * 24 * 3600,
				Secure: true, HttpOnly: true, SameSite: http.SameSiteLaxMode})
		}
		return r.WithContext(views.WithLocale(r.Context(), l))
	}
	return r
}

// visitorLocale is the language of a page for someone without an account.
func visitorLocale(r *http.Request) i18n.Locale {
	if c, err := r.Cookie(languageCookie); err == nil {
		if l, ok := languageOf(c.Value); ok {
			return l
		}
	}
	return i18n.FromAcceptLanguage(r.Header.Get("Accept-Language"))
}

func (s *Server) publicData(r *http.Request, u *identity.User) views.PublicData {
	d := views.PublicData{SignUp: s.signUp(r.Context()), Legal: s.legal(r.Context()), Path: r.URL.Path, User: u != nil}
	if s.Public.Base != nil {
		d.Base = strings.TrimRight(s.Public.Base.String(), "/")
	}
	if l, ok := languageOf(r.URL.Query().Get("lang")); ok {
		d.Lang = string(l)
	}
	if s.Billing.Enabled() {
		var err error
		if d.Offers, err = s.Billing.Offers(r.Context()); err != nil {
			s.Logger.ErrorContext(r.Context(), "plans not read", "err", err)
		}
	}
	return d
}

// minJobs is how many open jobs the start page mentions at least; an instance that has just begun says nothing.
const minJobs = 500

// front is the start page: the app for users, the product page for visitors where they can get an account, else the
// sign-in.
func (s *Server) front(w http.ResponseWriter, r *http.Request, u *identity.User) {
	if u != nil || !s.takes(r.Context()) {
		s.home(w, r, u)
		return
	}
	if s.Operator != nil && !byRobot(r) {
		s.Operator.Count(operator.FigureVisits)
	}
	s.landing(w, inLanguage(w, r, u), http.StatusOK, "")
}

// byRobot reports calls no person made: search engines, monitors and what a browser loads ahead. Visits are only
// counted, nothing about the visitor is kept.
func byRobot(r *http.Request) bool {
	ua := strings.ToLower(r.UserAgent())
	return !strings.Contains(ua, "mozilla/") || r.Header.Get("Sec-Purpose") != "" ||
		slices.ContainsFunc([]string{"bot", "crawl", "spider", "preview", "monitor"}, func(s string) bool { return strings.Contains(ua, s) })
}

func (s *Server) landing(w http.ResponseWriter, r *http.Request, status int, problem string) {
	w.Header().Add("Vary", "Accept-Language, Cookie")
	d := s.publicData(r, nil)
	if s.Public.Preview != nil {
		if n := s.Public.Preview.OpenJobs(r.Context()); n >= minJobs {
			d.Jobs = n / 100 * 100
		}
	}
	d.Try = s.Public.Preview != nil
	d.Path = "/"
	if ask, ok := s.askData(r); ok {
		d.Ask = &ask
	}
	s.render(w, r, status, views.Landing(d, problem))
}

func (s *Server) signUpData(r *http.Request, email, problem string) views.SignUpData {
	_, err := r.Cookie(previewCookie)
	return views.SignUpData{PublicData: s.publicData(r, nil), Email: email, Problem: problem, Google: s.Public.Google != nil, CV: err == nil}
}

func (s *Server) signUpForm(w http.ResponseWriter, r *http.Request, u *identity.User) {
	switch {
	case u != nil:
		http.Redirect(w, r, "/", http.StatusSeeOther)
	case !s.takes(r.Context()):
		http.Redirect(w, r, "/login", http.StatusSeeOther)
	default:
		r = inLanguage(w, r, u)
		s.render(w, r, http.StatusOK, views.SignUpPage(s.signUpData(r, "", "")))
	}
}

// signUpSubmit answers the same for every usable address, so nobody learns who has an account.
func (s *Server) signUpSubmit(w http.ResponseWriter, r *http.Request, u *identity.User) {
	if u != nil || !s.takes(r.Context()) {
		http.Redirect(w, r, "/", http.StatusSeeOther)
		return
	}
	ctx, email := r.Context(), strings.TrimSpace(r.PostFormValue("email"))
	req := identity.SignUpRequest{Email: email, Locale: views.Locale(ctx), Client: httpx.ClientIP(r)}
	var err error
	if s.signUp(r.Context()) == "open" {
		// The link carries the key to the CV only to the address in that CV: a mistyped one must not get it.
		if t := previewToken(r); t != "" && s.Public.Preview != nil {
			if v, verr := s.Public.Preview.View(ctx, t); verr == nil && strings.EqualFold(v.Email, email) {
				req.CV = func(inv identity.Token) ([]byte, error) { return preview.Wrap(t, string(inv)) }
			}
		}
		err = s.Identity.SignUp(ctx, req)
	} else {
		err = s.Identity.JoinWaitlist(ctx, req)
	}
	problem := ""
	switch {
	case errors.Is(err, identity.ErrInvalidEmail):
		problem = "signup.error.email"
	case errors.Is(err, identity.ErrThrowaway):
		problem = "signup.error.throwaway"
	case err != nil:
		s.failed(w, r, nil, err)
		return
	}
	if problem != "" {
		s.render(w, r, http.StatusUnprocessableEntity, views.SignUpPage(s.signUpData(r, email, views.T(ctx, problem))))
		return
	}
	s.render(w, r, http.StatusOK, views.SignUpSent(s.signUpData(r, "", "")))
}

// legalPage shows a legal text; an instance that names no operator has none.
func (s *Server) legalPage(doc string) func(http.ResponseWriter, *http.Request, *identity.User) {
	return func(w http.ResponseWriter, r *http.Request, u *identity.User) {
		f := s.legal(r.Context())
		if !f.Operator.Known() && doc != "privacy" && doc != "accessibility" || doc == "withdrawal" && !f.Billing {
			s.notFound(w, r, u)
			return
		}
		r = inLanguage(w, r, u)
		l, d := views.Locale(r.Context()), s.publicData(r, u)
		switch doc {
		case "imprint":
			s.render(w, r, http.StatusOK, views.Imprint(d))
		case "terms":
			s.render(w, r, http.StatusOK, views.LegalText(d, doc, legal.Terms(l, f)))
		case "privacy":
			s.render(w, r, http.StatusOK, views.LegalText(d, doc, legal.Privacy(l, f)))
		case "accessibility":
			s.render(w, r, http.StatusOK, views.LegalText(d, doc, legal.Accessibility(l, f)))
		default:
			s.render(w, r, http.StatusOK, views.LegalText(d, doc, legal.Withdrawal(l, f)))
		}
	}
}

// indexed are the pages search engines may list.
func (s *Server) indexed(ctx context.Context) []string {
	if !s.takes(ctx) {
		return nil
	}
	list := []string{"/", "/signup", "/imprint", "/terms", "/privacy", "/accessibility", "/help"}
	for _, a := range articles.List(i18n.EN, s.helpHas()) {
		list = append(list, "/help/"+a.Slug)
	}
	if s.Billing.Enabled() {
		list = append(list, "/plans", "/withdrawal")
	}
	return list
}

func (s *Server) sitemap(w http.ResponseWriter, r *http.Request) {
	if len(s.indexed(r.Context())) == 0 || s.Public.Base == nil {
		http.NotFound(w, r)
		return
	}
	base := strings.TrimRight(s.Public.Base.String(), "/")
	var b strings.Builder
	b.WriteString(`<?xml version="1.0" encoding="UTF-8"?>` + "\n" +
		`<urlset xmlns="http://www.sitemaps.org/schemas/sitemap/0.9" xmlns:xhtml="http://www.w3.org/1999/xhtml">` + "\n")
	for _, p := range s.indexed(r.Context()) {
		var alt strings.Builder
		for _, l := range i18n.Locales {
			alt.WriteString(`<xhtml:link rel="alternate" hreflang="` + string(l) + `" href="` + base + p + `?lang=` + string(l) + `"/>`)
		}
		for _, q := range []string{"", "?lang=en", "?lang=de"} {
			b.WriteString("<url><loc>" + base + p + q + "</loc>" + alt.String() + "</url>\n")
		}
	}
	b.WriteString("</urlset>\n")
	w.Header().Set("Content-Type", "application/xml; charset=utf-8")
	_, _ = w.Write([]byte(b.String()))
}

// robots lets search engines read the pages for visitors, on a closed instance nothing.
func (s *Server) robots(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "text/plain; charset=utf-8")
	if len(s.indexed(r.Context())) == 0 || s.Public.Base == nil {
		_, _ = w.Write([]byte("User-agent: *\nDisallow: /\n"))
		return
	}
	var b strings.Builder
	b.WriteString("User-agent: *\n")
	for _, p := range s.indexed(r.Context()) {
		b.WriteString("Allow: " + p + "$\nAllow: " + p + "?lang=\n")
	}
	b.WriteString("Allow: /static/\nDisallow: /\n\nSitemap: " + strings.TrimRight(s.Public.Base.String(), "/") + "/sitemap.xml\n")
	_, _ = w.Write([]byte(b.String()))
}
