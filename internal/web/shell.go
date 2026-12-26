package web

import (
	"net/http"
	"net/url"
	"strings"
	"sync"

	"github.com/1xxn/getafjob/internal/application"
	"github.com/1xxn/getafjob/internal/identity"
	"github.com/1xxn/getafjob/internal/platform/i18n"
	"github.com/1xxn/getafjob/internal/web/views"
)

const (
	themeCookie   = "theme"
	flashCookie   = "flash"
	oneYearSecond = 365 * 24 * 3600
)

// flash leaves a one-time message (a catalog key "flash.") for the page the redirect leads to.
func (s *Server) flash(w http.ResponseWriter, key string) {
	http.SetCookie(w, &http.Cookie{Name: flashCookie, Value: key, Path: "/", MaxAge: 60, HttpOnly: true, Secure: true,
		SameSite: http.SameSiteLaxMode})
}

// shell returns the app frame data of the request: the theme from its cookie for everyone, for
// signed-in users also the counters (computed once, when the frame renders) and a one-time message.
func (s *Server) shell(w http.ResponseWriter, r *http.Request, u *identity.User) views.Shell {
	sh := views.Shell{Theme: cookieTheme(r), Path: r.URL.Path, Back: r.URL.RequestURI()}
	if u == nil {
		return sh
	}
	sh.UserName, sh.Admin, sh.Operator = u.DisplayName, u.Role.Operator(), s.legal(r.Context()).Operator.Known()
	if r.Method == http.MethodGet && !partial(r) && strings.Contains(r.Header.Get("Accept"), "text/html") {
		if c, err := r.Cookie(flashCookie); err == nil {
			// Only a text of the catalog's one-time messages is shown, whatever the cookie says.
			if strings.HasPrefix(c.Value, "flash.") && views.T(r.Context(), c.Value) != c.Value {
				sh.Flash = c.Value
			}
			http.SetCookie(w, &http.Cookie{Name: flashCookie, Path: "/", MaxAge: -1, HttpOnly: true, Secure: true,
				SameSite: http.SameSiteLaxMode})
		}
	}
	ctx, id := r.Context(), u.ID
	sh.Announcements = func() []views.Announcement { return s.announcements(ctx, u) }
	sh.Plan = sync.OnceValue(func() *views.PlanBar { return s.planBar(ctx, u) })
	sh.NewTerms = func() bool { return s.asksForTerms(r, u) }
	sh.Nav = sync.OnceValue(func() *views.NavState {
		if s.Apps == nil {
			return nil
		}
		c, err := s.Apps.NavCounts(ctx, id)
		var n views.NavState
		if err == nil {
			n.NeedsYou = c.NeedsYou()
			if s.Mail != nil {
				var mails int
				mails, err = s.Mail.CountOpen(ctx, id)
				n.NeedsYou += mails
			}
		}
		if err == nil && s.Support.On() {
			n.Answers, err = s.Support.Unread(ctx, id)
		}
		if err == nil {
			var st application.Settings
			if st, err = s.settings(ctx, u); err == nil {
				n.Run, err = s.runState(ctx, u, st)
			}
		}
		if err != nil {
			s.Logger.WarnContext(ctx, "state of the agent", "err", err)
			return nil
		}
		return &n
	})
	return sh
}

func cookieTheme(r *http.Request) string {
	if c, err := r.Cookie(themeCookie); err == nil {
		return views.ParseTheme(c.Value)
	}
	return ""
}

// localBack accepts only a path on this site as the return target of a settings form.
func localBack(s string) string {
	if !strings.HasPrefix(s, "/") || strings.HasPrefix(s, "//") || strings.HasPrefix(s, "/\\") || strings.ContainsAny(s, "\r\n") {
		return "/"
	}
	return s
}

// setTheme stores the reader's theme choice in a cookie (light, dark, or empty for the system setting).
func (s *Server) setTheme(w http.ResponseWriter, r *http.Request, u *identity.User) {
	if u == nil {
		http.Redirect(w, r, "/login", http.StatusSeeOther)
		return
	}
	c := &http.Cookie{Name: themeCookie, Path: "/", HttpOnly: true, Secure: true, SameSite: http.SameSiteLaxMode}
	if t := views.ParseTheme(r.PostFormValue("theme")); t != "" {
		c.Value, c.MaxAge = t, oneYearSecond
	} else {
		c.MaxAge = -1
	}
	http.SetCookie(w, c)
	http.Redirect(w, r, localBack(r.PostFormValue("back")), http.StatusSeeOther) //nolint:gosec // localBack keeps only paths on this site
}

// setLanguage changes the user's UI language.
func (s *Server) setLanguage(w http.ResponseWriter, r *http.Request, u *identity.User) {
	if u == nil {
		http.Redirect(w, r, "/login", http.StatusSeeOther)
		return
	}
	if err := s.Identity.SetLocale(r.Context(), u.ID, i18n.Parse(r.PostFormValue("locale"))); err != nil {
		s.failed(w, r, u, err)
		return
	}
	s.flash(w, "flash.language")
	http.Redirect(w, r, localBack(r.PostFormValue("back")), http.StatusSeeOther) //nolint:gosec // localBack keeps only paths on this site
}

// shellState refreshes the numbers of the frame: what waits for the user and what the agent does.
func (s *Server) shellState(w http.ResponseWriter, r *http.Request, u *identity.User) {
	if u == nil {
		w.WriteHeader(http.StatusUnauthorized)
		return
	}
	var n *views.NavState
	if nav := views.ShellFrom(r.Context()).Nav; nav != nil {
		n = nav()
	}
	back := "/"
	if cur, err := url.Parse(r.Header.Get("HX-Current-URL")); err == nil {
		back = localBack(cur.RequestURI())
	}
	s.render(w, r, http.StatusOK, views.ShellState(n, back))
}
