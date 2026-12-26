package web

import (
	"errors"
	"fmt"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/google/uuid"

	"github.com/1xxn/getafjob/internal/identity"
	"github.com/1xxn/getafjob/internal/preview"
	"github.com/1xxn/getafjob/internal/web/views"
)

// SessionCookie is the session cookie; the __Host- prefix pins it to this origin, path / and HTTPS.
const SessionCookie = "__Host-gaj_session"

func itoa(n int) string { return strconv.Itoa(n) }

// currentUser resolves the session cookie and sets the new cookie when the session was rotated. It also returns
// the token in use, so handlers can tell the current session from the others.
func (s *Server) currentUser(w http.ResponseWriter, r *http.Request) (*identity.User, string) {
	c, err := r.Cookie(SessionCookie)
	if err != nil {
		return nil, ""
	}
	u, next, err := s.Identity.Authenticate(r.Context(), c.Value)
	if err != nil {
		if !errors.Is(err, identity.ErrSessionExpired) && !errors.Is(err, identity.ErrUserDisabled) && !isCanceled(err) {
			s.Logger.WarnContext(r.Context(), "session lookup failed", "err", err)
		}
		return nil, ""
	}
	if next != "" {
		setSession(w, next)
		return &u, string(next)
	}
	return &u, c.Value
}

func setSession(w http.ResponseWriter, t identity.Token) {
	http.SetCookie(w, &http.Cookie{
		Name: SessionCookie, Value: string(t), Path: "/", MaxAge: int(identity.SessionMaxAge / time.Second),
		Secure: true, HttpOnly: true, SameSite: http.SameSiteLaxMode,
	})
}

// signedIn hands out the session of a new sign-in and notes the device it is on.
func (s *Server) signedIn(w http.ResponseWriter, r *http.Request, t identity.Token) {
	if err := s.Identity.NameDevice(r.Context(), string(t), deviceName(r.UserAgent())); err != nil {
		s.Logger.WarnContext(r.Context(), "device of a session", "err", err)
	}
	setSession(w, t)
}

// deviceName is the browser and the system a user agent names ("Firefox, Windows"), "" for an unknown one. Nothing
// else of it is kept.
func deviceName(agent string) string {
	first := func(names [][2]string) string {
		for _, n := range names {
			if strings.Contains(agent, n[0]) {
				return n[1]
			}
		}
		return ""
	}
	// The order matters: Edge also says Chrome, Chrome also says Safari, Android also says Linux.
	browser := first([][2]string{{"Edg", "Edge"}, {"OPR/", "Opera"}, {"SamsungBrowser", "Samsung Internet"}, {"Firefox", "Firefox"}, {"FxiOS", "Firefox"}, {"CriOS", "Chrome"},
		{"Chrome", "Chrome"}, {"Safari", "Safari"}})
	system := first([][2]string{{"iPhone", "iPhone"}, {"iPad", "iPad"}, {"Android", "Android"}, {"Windows", "Windows"}, {"CrOS", "ChromeOS"}, {"Mac OS X", "Mac"}, {"Linux", "Linux"}})
	return strings.Join(nonEmpty(browser, system), ", ")
}

func clearSession(w http.ResponseWriter) {
	http.SetCookie(w, &http.Cookie{Name: SessionCookie, Value: "", Path: "/", MaxAge: -1, Secure: true, HttpOnly: true, SameSite: http.SameSiteLaxMode})
}

func (s *Server) loginForm(w http.ResponseWriter, r *http.Request, u *identity.User) {
	reauth := r.URL.Query().Get("reauth") == "1"
	if u != nil && !reauth {
		http.Redirect(w, r, "/", http.StatusSeeOther)
		return
	}
	notice := ""
	switch {
	case reauth:
		notice = views.T(r.Context(), "login.reauth")
	case r.URL.Query().Get("expired") == "1":
		notice = identity.Msg(identity.ErrSessionExpired).Render(views.Locale(r.Context()))
	case r.URL.Query().Get("deleted") == "1":
		notice = views.T(r.Context(), "account.deleted.notice")
	}
	s.render(w, r, http.StatusOK, s.login(r, notice))
}

func (s *Server) loginSubmit(w http.ResponseWriter, r *http.Request, _ *identity.User) {
	if err := s.Identity.RequestMagicLink(r.Context(), r.PostFormValue("email")); err != nil {
		s.failed(w, r, nil, err)
		return
	}
	// Same answer for every address (no account enumeration).
	s.render(w, r, http.StatusOK, views.LoginSent(s.publicData(r, nil)))
}

func (s *Server) invalidLink(w http.ResponseWriter, r *http.Request, err error) {
	ctx := r.Context()
	d := views.ProblemData{PublicData: s.publicData(r, nil), Title: T(ctx, "link.title"), Text: identity.Msg(err).Render(views.Locale(ctx)), Ways: s.waysOn(ctx, nil)}
	status := http.StatusBadRequest
	switch {
	case errors.Is(err, identity.ErrUserDisabled):
		status = http.StatusForbidden
	case errors.Is(err, identity.ErrInvalidToken):
		d.Title, d.Text = T(ctx, "link.old.title"), T(ctx, "link.old.text")
		d.New = &views.EmailForm{Action: "/login", Label: T(ctx, "link.old.new")}
	}
	s.render(w, r, status, views.Problem(d))
}

// invitationOld says that an invitation or a sign-up link is over and, where people can sign up, offers a new one.
func (s *Server) invitationOld(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	d := views.ProblemData{PublicData: s.publicData(r, nil), Title: T(ctx, "link.old.title"), Text: T(ctx, "invite.old.closed"),
		Ways: append([]views.Link{{Text: T(ctx, "login.title"), Href: "/login"}}, s.waysOn(ctx, nil)...)}
	if s.takes(ctx) {
		d.Text = T(ctx, "invite.old.text")
		d.New = &views.EmailForm{Action: "/signup", Label: T(ctx, "link.old.new")}
	}
	s.render(w, r, http.StatusBadRequest, views.Problem(d))
}

func (s *Server) linkConfirm(w http.ResponseWriter, r *http.Request, _ *identity.User) {
	token := r.PathValue("token")
	if _, ok := identity.ParseToken(token); !ok {
		s.invalidLink(w, r, identity.ErrInvalidToken)
		return
	}
	s.render(w, r, http.StatusOK, views.ConfirmLink(s.publicData(r, nil), "/login/link/"+token))
}

func (s *Server) linkSubmit(w http.ResponseWriter, r *http.Request, _ *identity.User) {
	_, session, err := s.Identity.SignInWithMagicLink(r.Context(), r.PathValue("token"))
	if errors.Is(err, identity.ErrInvalidToken) || errors.Is(err, identity.ErrUserDisabled) || errors.Is(err, identity.ErrRecoveryWait) {
		s.invalidLink(w, r, err)
		return
	}
	if err != nil {
		s.failed(w, r, nil, err)
		return
	}
	s.signedIn(w, r, session)
	http.Redirect(w, r, "/", http.StatusSeeOther)
}

func (s *Server) inviteForm(w http.ResponseWriter, r *http.Request, u *identity.User) {
	token := r.PathValue("token")
	inv, err := s.Identity.PendingInvitation(r.Context(), token)
	if err != nil {
		s.invitationOld(w, r)
		return
	}
	name := ""
	if s.Public.Preview != nil {
		cv := previewToken(r)
		if t := preview.Unwrap(inv.CV, token); t != "" { // the link was opened in another browser than the one with the CV
			setPreview(w, t)
			cv = t
		}
		if v, err := s.Public.Preview.View(r.Context(), cv); err == nil {
			name = v.FullName
		}
	}
	s.render(w, r, http.StatusOK, views.Invite(views.InviteData{PublicData: s.publicData(r, nil), Action: "/invite/" + token, Email: inv.Email, SignedIn: sessionEmail(u), Name: name}))
}

// sessionEmail is the address of the open session, if any.
func sessionEmail(u *identity.User) string {
	if u == nil {
		return ""
	}
	return u.Email
}

func (s *Server) inviteSubmit(w http.ResponseWriter, r *http.Request, _ *identity.User) {
	token := r.PathValue("token")
	name := identity.CleanDisplayName(r.PostFormValue("name"))
	locale := views.Locale(r.Context())
	if l, ok := languageOf(r.PostFormValue("locale")); ok {
		locale = l
	}
	ctx := views.WithLocale(r.Context(), locale)
	r = r.WithContext(ctx)
	if name == "" { // nobody is kept out for a name; the setup finds it in the CV
		if inv, err := s.Identity.PendingInvitation(ctx, token); err == nil {
			name, _, _ = strings.Cut(inv.Email, "@")
		}
	}
	created, session, err := s.Identity.AcceptInvitation(ctx, token, name, locale)
	if errors.Is(err, identity.ErrInvalidToken) {
		s.invitationOld(w, r)
		return
	}
	if err != nil {
		s.failed(w, r, nil, err)
		return
	}
	s.signedIn(w, r, session)
	// A new account has nothing to show yet: the setup is the only useful next step (#628).
	http.Redirect(w, r, s.welcome(w, r, created), http.StatusSeeOther)
}

func (s *Server) logout(w http.ResponseWriter, r *http.Request, u *identity.User) {
	if u != nil {
		if err := s.Identity.SignOut(r.Context(), sessionToken(r), u.ID); err != nil {
			s.Logger.WarnContext(r.Context(), "sign out failed", "err", err)
		}
	}
	clearSession(w)
	http.Redirect(w, r, "/login", http.StatusSeeOther)
}

type tokenKey struct{}

// sessionToken is the session token of the request (after a rotation the new one).
func sessionToken(r *http.Request) string {
	t, _ := r.Context().Value(tokenKey{}).(string)
	return t
}

func (s *Server) signOutOthers(w http.ResponseWriter, r *http.Request, u *identity.User) {
	if u == nil {
		http.Redirect(w, r, "/login", http.StatusSeeOther)
		return
	}
	n, err := s.Identity.SignOutOthers(r.Context(), u.ID, sessionToken(r))
	if errors.Is(err, identity.ErrReauthRequired) {
		http.Redirect(w, r, "/login?reauth=1", http.StatusSeeOther)
		return
	}
	if err != nil {
		s.failed(w, r, u, err)
		return
	}
	s.settingsNotice(w, r, u, "sign-in", views.T(r.Context(), "account.sessions.signed_out_others", "count", n))
}

// sessionEnd signs one other browser out.
func (s *Server) sessionEnd(w http.ResponseWriter, r *http.Request, u *identity.User) {
	if u == nil {
		http.Redirect(w, r, "/login", http.StatusSeeOther)
		return
	}
	id, err := uuid.Parse(r.PathValue("id"))
	if err != nil {
		s.notFound(w, r, u)
		return
	}
	err = s.Identity.EndSession(r.Context(), u.ID, id, sessionToken(r))
	if errors.Is(err, identity.ErrReauthRequired) {
		http.Redirect(w, r, "/login?reauth=1", http.StatusSeeOther)
		return
	}
	if err != nil && !errors.Is(err, identity.ErrNotFound) { // gone already is what the user wants
		s.failed(w, r, u, err)
		return
	}
	s.flash(w, "flash.session_ended")
	http.Redirect(w, r, "/settings/sign-in", http.StatusSeeOther)
}

// cancelRecovery stops a pending sign-in without passkey. Any signed-in session may do it: it only removes access.
func (s *Server) cancelRecovery(w http.ResponseWriter, r *http.Request, u *identity.User) {
	if u == nil {
		http.Redirect(w, r, "/login", http.StatusSeeOther)
		return
	}
	if _, err := s.Identity.CancelRecovery(r.Context(), u.ID); err != nil {
		s.failed(w, r, u, err)
		return
	}
	s.settingsNotice(w, r, u, "sign-in", views.T(r.Context(), "account.recovery.canceled"))
}

func (s *Server) accountExport(w http.ResponseWriter, r *http.Request, u *identity.User) {
	if u == nil {
		http.Redirect(w, r, "/login", http.StatusSeeOther)
		return
	}
	if s.Privacy == nil {
		http.Error(w, "export not configured", http.StatusInternalServerError)
		return
	}
	filename := fmt.Sprintf("getafjob-export-%s-%s.zip", u.ID.String()[:8], time.Now().UTC().Format("20060102150405"))
	zw := &exportWriter{w: w, filename: filename}
	if err := s.Privacy.Export(r.Context(), u.ID, zw); err != nil {
		s.Logger.ErrorContext(r.Context(), "data export failed", "err", err, "user", u.ID)
		if !zw.started { // nothing sent yet: an error page instead of a broken zip
			s.failed(w, r, u, err)
		}
	}
}

func (s *Server) accountDelete(w http.ResponseWriter, r *http.Request, u *identity.User) {
	if u == nil {
		http.Redirect(w, r, "/login", http.StatusSeeOther)
		return
	}
	if s.Privacy == nil {
		http.Error(w, "deletion not configured", http.StatusInternalServerError)
		return
	}
	switch err := s.Identity.CheckDeletion(r.Context(), u.ID, sessionToken(r)); {
	case errors.Is(err, identity.ErrReauthRequired):
		http.Redirect(w, r, "/login?reauth=1", http.StatusSeeOther)
		return
	case errors.Is(err, identity.ErrLastAdmin):
		s.settingsNotice(w, r, u, "data", views.T(r.Context(), "flash.console.last_owner_failed"))
		return
	case err != nil:
		s.failed(w, r, u, err)
		return
	}
	if err := s.Privacy.DeleteAccount(r.Context(), u.ID); err != nil {
		s.Logger.ErrorContext(r.Context(), "account deletion failed", "err", err, "user", u.ID)
		s.failed(w, r, u, err)
		return
	}
	clearSession(w)
	http.Redirect(w, r, "/login?deleted=1", http.StatusSeeOther)
}

// exportWriter sends the zip headers with the first byte of the archive, so a failed export can still answer with
// an error page.
type exportWriter struct {
	w        http.ResponseWriter
	filename string
	started  bool
}

func (e *exportWriter) Write(p []byte) (int, error) {
	if !e.started {
		e.started = true
		e.w.Header().Set("Content-Type", "application/zip")
		e.w.Header().Set("Content-Disposition", fmt.Sprintf("attachment; filename=%q", e.filename))
	}
	return e.w.Write(p)
}
