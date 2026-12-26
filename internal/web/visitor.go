package web

import (
	"cmp"
	"context"
	"errors"
	"net/http"
	"strings"
	"time"

	"github.com/1xxn/getafjob/internal/identity"
	"github.com/1xxn/getafjob/internal/legal"
	"github.com/1xxn/getafjob/internal/operator"
	"github.com/1xxn/getafjob/internal/platform/i18n"
	"github.com/1xxn/getafjob/internal/preview"
	"github.com/1xxn/getafjob/internal/profile"
	"github.com/1xxn/getafjob/internal/profile/cvimport"
	"github.com/1xxn/getafjob/internal/web/views"
)

// previewCookie holds the key to a visitor's CV. It is the only copy: without it nobody can read what is stored.
const previewCookie = "__Host-gaj_cv"

func setPreview(w http.ResponseWriter, token string) {
	c := &http.Cookie{Name: previewCookie, Value: token, Path: "/", MaxAge: int(preview.TTL / time.Second), Secure: true, HttpOnly: true,
		SameSite: http.SameSiteLaxMode}
	if token == "" {
		c.MaxAge = -1
	}
	http.SetCookie(w, c)
}

func previewToken(r *http.Request) string {
	if c, err := r.Cookie(previewCookie); err == nil {
		return c.Value
	}
	return ""
}

// previewProblem is what a visitor is told; empty: an error of ours.
func previewProblem(ctx context.Context, err error) (status int, text string) {
	key, params := "", []any{}
	status = http.StatusUnprocessableEntity
	switch {
	case errors.Is(err, cvimport.ErrNoText):
		key = "preview.error.text"
	case errors.Is(err, cvimport.ErrLocked):
		key = "preview.error.locked"
	case errors.Is(err, profile.ErrFileTooLarge):
		key, params = "preview.error.size", []any{"mb", preview.MaxFile >> 20}
	case errors.Is(err, profile.ErrFileType):
		key = "preview.error.type"
	case errors.Is(err, preview.ErrBusy):
		status, key = http.StatusServiceUnavailable, "preview.error.busy"
	case errors.Is(err, preview.ErrGone):
		status, key = http.StatusGone, "preview.error.gone"
	default:
		return http.StatusInternalServerError, ""
	}
	return status, views.T(ctx, key, params...)
}

// previewUpload reads a visitor's CV and shows which jobs fit.
func (s *Server) previewUpload(w http.ResponseWriter, r *http.Request, u *identity.User) {
	if u != nil || !s.takes(r.Context()) {
		http.Redirect(w, r, "/", http.StatusSeeOther)
		return
	}
	ctx := r.Context()
	if !s.uploads.allow(clientIP(r), time.Now()) {
		s.landing(w, r, http.StatusTooManyRequests, views.T(ctx, "preview.error.often"))
		return
	}
	_, name, data, err := readUpload(r)
	if err == nil && len(data) == 0 {
		s.landing(w, r, http.StatusUnprocessableEntity, views.T(ctx, "preview.error.missing"))
		return
	}
	token := ""
	if err == nil {
		token, err = s.Public.Preview.Create(ctx, name, data)
	}
	if err != nil {
		status, text := previewProblem(ctx, err)
		if text == "" {
			s.failed(w, r, nil, err)
			return
		}
		s.landing(w, r, status, text)
		return
	}
	if old := previewToken(r); old != "" { // another file: the first one goes at once
		if err := s.Public.Preview.Forget(ctx, old); err != nil {
			s.Logger.WarnContext(ctx, "earlier preview not deleted", "err", err)
		}
	}
	setPreview(w, token)
	if s.Operator != nil {
		s.Operator.Count(operator.FigureTried)
	}
	http.Redirect(w, r, "/preview", http.StatusSeeOther)
}

func (s *Server) previewGone(w http.ResponseWriter, r *http.Request, err error) {
	status, text := previewProblem(r.Context(), err)
	if text == "" {
		s.failed(w, r, nil, err)
		return
	}
	if errors.Is(err, preview.ErrGone) {
		setPreview(w, "")
	}
	s.landing(w, r, status, text)
}

func (s *Server) previewPage(w http.ResponseWriter, r *http.Request, u *identity.User) {
	token := previewToken(r)
	if u != nil || token == "" {
		http.Redirect(w, r, "/", http.StatusSeeOther)
		return
	}
	r = inLanguage(w, r, u)
	v, err := s.Public.Preview.View(r.Context(), token)
	if err != nil {
		s.previewGone(w, r, err)
		return
	}
	d := views.PreviewData{PublicData: s.publicData(r, nil), Name: v.Name, Titles: strings.Join(v.Wish.Titles, ", "), Place: v.Wish.Place, Years: v.Years,
		Fits: v.Fits, Skills: v.Skills, Remote: v.Wish.Remote, Email: v.Email, Google: s.Public.Google != nil,
		Until: v.Expires.In(views.Zone(r.Context())).Format("15:04")}
	for _, x := range v.Examples {
		where := x.Location
		if x.Remote && !strings.Contains(strings.ToLower(where), "remote") {
			where = strings.TrimPrefix(where+", "+views.T(r.Context(), "preview.remote"), ", ")
		}
		d.Examples = append(d.Examples, views.PreviewJob{Title: x.Title, Company: x.Company, Where: where, Skills: x.Skills})
	}
	s.render(w, r, http.StatusOK, views.PreviewPage(d))
}

func (s *Server) previewSearch(w http.ResponseWriter, r *http.Request, u *identity.User) {
	token := previewToken(r)
	if u != nil || token == "" {
		http.Redirect(w, r, "/", http.StatusSeeOther)
		return
	}
	err := s.Public.Preview.Search(r.Context(), token, preview.Wish{Titles: strings.FieldsFunc(r.PostFormValue("titles"), func(c rune) bool { return c == ',' || c == ';' || c == '\n' }),
		Place: r.PostFormValue("place"), Remote: r.PostFormValue("remote") == "on"})
	if err != nil {
		s.previewGone(w, r, err)
		return
	}
	http.Redirect(w, r, "/preview", http.StatusSeeOther)
}

func (s *Server) previewForget(w http.ResponseWriter, r *http.Request, u *identity.User) {
	if err := s.Public.Preview.Forget(r.Context(), previewToken(r)); err != nil {
		s.failed(w, r, u, err)
		return
	}
	setPreview(w, "")
	s.render(w, r, http.StatusOK, views.PublicNote(s.publicData(r, u), views.T(r.Context(), "preview.forgotten"), ""))
}

// welcome finishes a new account: which texts it accepted, and the CV its owner showed before. Nothing here keeps
// anybody out of the account; what fails is logged, and the setup asks for the CV then. It returns where to go on.
func (s *Server) welcome(w http.ResponseWriter, r *http.Request, u identity.User) string {
	ctx := r.Context()
	if s.legal(r.Context()).Operator.Known() {
		if err := s.Identity.Record(ctx, u.ID, "identity.terms_accepted", map[string]any{"version": legal.Version}); err != nil {
			s.Logger.WarnContext(ctx, "terms not recorded", "err", err)
		}
	}
	token := previewToken(r)
	if token == "" || s.Public.Preview == nil {
		return "/setup"
	}
	setPreview(w, "")
	if err := s.takeCV(w, r, &u, token); err != nil {
		if !errors.Is(err, preview.ErrGone) {
			s.Logger.WarnContext(ctx, "CV of the preview not taken over", "err", err)
		}
		return "/setup"
	}
	return "/setup/found" // the CV is read: the first screen shows what was found
}

// takeCV moves the CV of a preview into the account, with what the visitor was looking for.
func (s *Server) takeCV(w http.ResponseWriter, r *http.Request, u *identity.User, token string) error {
	ctx := r.Context()
	f, err := s.Public.Preview.Take(ctx, token)
	if err != nil {
		return err
	}
	doc, err := s.Documents.Upload(ctx, u.ID, profile.KindCV, f.Name, f.Data)
	if err != nil {
		return err
	}
	cv, _, err := s.Importer.Import(ctx, u.ID, doc.ID)
	if err != nil {
		return err
	}
	keepUnsure(w, cv)
	snap, err := s.Profile.Get(ctx, u.ID)
	if err != nil {
		return err
	}
	now := snap
	now.Profile.Personal.Email = cmp.Or(snap.Profile.Personal.Email, u.Email)
	p := &now.Preferences
	if p.Titles, p.Remote = f.Wish.Titles, f.Wish.Remote; len(p.Titles) == 0 {
		p.Titles = cvimport.ProposeTitles(cv)
	}
	if f.Wish.Place != "" {
		p.Locations = []string{f.Wish.Place}
	}
	if err := s.saveProfile(ctx, u, snap, now); err != nil {
		return err
	}
	return s.Public.Preview.Forget(ctx, token)
}

// externalCookie keeps what belongs to a sign-in elsewhere until the browser is back.
const externalCookie = "__Host-gaj_ext"

func setExternal(w http.ResponseWriter, keep string, age int) {
	http.SetCookie(w, &http.Cookie{Name: externalCookie, Value: keep, Path: "/", MaxAge: age, Secure: true, HttpOnly: true, SameSite: http.SameSiteLaxMode})
}

func (s *Server) googleStart(w http.ResponseWriter, r *http.Request, u *identity.User) {
	if u != nil {
		http.Redirect(w, r, "/", http.StatusSeeOther)
		return
	}
	addr, keep, err := s.Public.Google.Start(r.Context())
	if err != nil {
		s.googleFailed(w, r, err)
		return
	}
	setExternal(w, keep, 600)
	http.Redirect(w, r, addr, http.StatusSeeOther)
}

func (s *Server) googleFailed(w http.ResponseWriter, r *http.Request, err error) {
	key, status := "login.google.failed", http.StatusBadGateway
	switch {
	case errors.Is(err, identity.ErrNoAccount):
		key, status = "login.google.closed", http.StatusForbidden
	case errors.Is(err, identity.ErrPasskeyRequired):
		key, status = "login.google.passkey", http.StatusForbidden
	case errors.Is(err, identity.ErrUserDisabled):
		key, status = "msg.identity.user_disabled", http.StatusForbidden
	case errors.Is(err, identity.ErrThrowaway):
		key, status = "signup.error.throwaway", http.StatusForbidden
	default:
		s.Logger.WarnContext(r.Context(), "sign-in with Google failed", "err", err)
	}
	s.render(w, r, status, views.Login("", views.T(r.Context(), key), s.Identity.PasskeysEnabled(), s.loginWays(r.Context())))
}

// googleBack ends the sign-in at Google. An address Google does not run gets a link by mail instead, exactly as if it
// had been typed.
func (s *Server) googleBack(w http.ResponseWriter, r *http.Request, _ *identity.User) {
	ctx, q := r.Context(), r.URL.Query()
	keep := ""
	if c, err := r.Cookie(externalCookie); err == nil {
		keep = c.Value
	}
	setExternal(w, "", -1)
	if q.Get("error") == "access_denied" { // they changed their mind
		http.Redirect(w, r, "/login", http.StatusSeeOther)
		return
	}
	x, err := s.Public.Google.Finish(ctx, keep, q.Get("state"), q.Get("code"))
	if err != nil {
		s.googleFailed(w, r, err)
		return
	}
	if x.Locale == "" || x.Locale == i18n.Default {
		x.Locale = views.Locale(ctx)
	}
	u, session, created, err := s.Identity.SignInExternal(ctx, x, s.signUp(r.Context()) == "open")
	if errors.Is(err, identity.ErrProveAddress) {
		if s.signUp(r.Context()) == "open" {
			err = s.Identity.SignUp(ctx, identity.SignUpRequest{Email: x.Email, Locale: x.Locale, Client: clientIP(r)})
		} else {
			err = s.Identity.RequestMagicLink(ctx, x.Email)
		}
		if err == nil {
			s.render(w, r, http.StatusOK, views.LoginSent())
			return
		}
	}
	if err != nil {
		s.googleFailed(w, r, err)
		return
	}
	setSession(w, session)
	next := "/"
	if created {
		next = s.welcome(w, r, u)
	}
	http.Redirect(w, r, next, http.StatusSeeOther)
}

// loginWays says what the sign-in page offers besides the link by mail.
func (s *Server) loginWays(ctx context.Context) views.LoginWays {
	return views.LoginWays{Google: s.Public.Google != nil, SignUp: s.takes(ctx)}
}

// mailOff asks before the mails of a kind are switched off.
func (s *Server) mailOff(w http.ResponseWriter, r *http.Request, u *identity.User) {
	r = inLanguage(w, r, u)
	kind, ok := s.Notify.OffKind(r.PathValue("token"))
	if !ok {
		s.render(w, r, http.StatusNotFound, views.PublicNote(s.publicData(r, u), views.T(r.Context(), "mailoff.title"), views.T(r.Context(), "mailoff.invalid")))
		return
	}
	s.render(w, r, http.StatusOK, views.MailOff(s.publicData(r, u), "/mail/off/"+r.PathValue("token"), kind))
}

// mailOffSubmit switches them off; mail programs send it themselves when the reader unsubscribes there (RFC 8058).
func (s *Server) mailOffSubmit(w http.ResponseWriter, r *http.Request, u *identity.User) {
	ok, err := s.Notify.SwitchOff(r.Context(), r.PathValue("token"))
	if err != nil {
		s.failed(w, r, u, err)
		return
	}
	title, text, status := "mailoff.done", "", http.StatusOK
	if !ok {
		title, text, status = "mailoff.title", views.T(r.Context(), "mailoff.invalid"), http.StatusNotFound
	}
	s.render(w, r, status, views.PublicNote(s.publicData(r, u), views.T(r.Context(), title), text))
}
