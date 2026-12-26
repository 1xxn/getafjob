package web

import (
	"bytes"
	"context"
	"net/http"
	"strings"
	"time"

	"github.com/google/uuid"

	"github.com/1xxn/getafjob/internal/identity"
	"github.com/1xxn/getafjob/internal/operator"
	"github.com/1xxn/getafjob/internal/web/views"
)

// operatorRoute is one address of the console. There is no other way to register one: operate checks who comes, how
// they signed in, and writes the log.
type operatorRoute struct {
	pattern string        // such as "POST /admin/users/{id}/disable"
	role    identity.Role // the least role: RoleSupport, or RoleOwner when empty
	code    string        // of the log; required for everything but reading
	fresh   bool          // cannot be undone: needs a sign-in with a passkey within the last minutes
	own     bool          // what it calls writes the log itself, together with the change
	limited bool          // slows down repeated calls
	handle  func(http.ResponseWriter, *http.Request, *identity.User)
}

func (o operatorRoute) reads() bool { return strings.HasPrefix(o.pattern, "GET ") }

func (o operatorRoute) opens(r identity.Role) bool {
	return r == identity.RoleOwner || r == identity.RoleSupport && o.role == identity.RoleSupport
}

// operate registers routes of the console. An action without a code of the log is a mistake in the program: it does not
// start.
func (s *Server) operate(mux *http.ServeMux, routes ...operatorRoute) {
	for _, o := range routes {
		if !o.reads() && o.code == "" {
			panic("web: " + o.pattern + " has no code for the operator log")
		}
		h := s.page(func(w http.ResponseWriter, r *http.Request, u *identity.User) { s.operated(o, w, r, u) })
		if o.limited {
			h = s.limited(h)
		}
		mux.Handle(o.pattern, h)
	}
}

func (s *Server) operated(o operatorRoute, w http.ResponseWriter, r *http.Request, u *identity.User) {
	switch {
	case u == nil:
		http.Redirect(w, r, "/login", http.StatusSeeOther)
		return
	case !o.opens(u.Role): // the console stays hidden
		s.notFound(w, r, u)
		return
	case !u.ByPasskey():
		s.gate(w, r, u, false)
		return
	case o.fresh && !u.JustSignedIn(time.Now()):
		s.gate(w, r, u, true)
		return
	}
	r = r.WithContext(views.WithConsole(r.Context(), s.consoleFrame(r, u)))
	if o.code == "" {
		o.handle(w, r, u)
		return
	}
	// The answer waits until the log has the action, so that nobody sees "done" for something nobody can look up.
	a := &operated{}
	held := &heldResponse{header: w.Header(), status: http.StatusOK}
	o.handle(held, r.WithContext(context.WithValue(r.Context(), operatedKey{}, a)), u)
	if held.status < http.StatusBadRequest && !a.nothing && !o.own {
		if err := s.Operator.Record(r.Context(), operator.Entry{Actor: &u.ID, Code: o.code, Subject: a.subject, Details: a.details}); err != nil {
			s.failed(w, r, u, err)
			return
		}
	}
	held.send(w)
}

// operated is what an action tells the log about itself.
type operated struct {
	subject *uuid.UUID
	details map[string]any
	nothing bool
}

type operatedKey struct{}

func operatedBy(r *http.Request) *operated {
	if a, ok := r.Context().Value(operatedKey{}).(*operated); ok {
		return a
	}
	return &operated{}
}

// logSubject says whom an action is about.
func logSubject(r *http.Request, id uuid.UUID) { operatedBy(r).subject = &id }

// logDetail adds something that is not personal data.
func logDetail(r *http.Request, key string, value any) {
	a := operatedBy(r)
	if a.details == nil {
		a.details = map[string]any{}
	}
	a.details[key] = value
}

// logNothing says that nothing was done although the answer is no error.
func logNothing(r *http.Request) { operatedBy(r).nothing = true }

// heldResponse keeps an answer until it may go out.
type heldResponse struct {
	header http.Header
	status int
	sent   bool
	body   bytes.Buffer
}

func (h *heldResponse) Header() http.Header { return h.header }

func (h *heldResponse) WriteHeader(status int) {
	if !h.sent {
		h.status, h.sent = status, true
	}
}

func (h *heldResponse) Write(b []byte) (int, error) { h.sent = true; return h.body.Write(b) }

func (h *heldResponse) send(w http.ResponseWriter) {
	w.WriteHeader(h.status)
	_, _ = w.Write(h.body.Bytes())
}

// gate asks for the passkey in front of the console: to set one up on the first visit, to sign in with it, or to
// confirm (again) that it is really them.
func (s *Server) gate(w http.ResponseWriter, r *http.Request, u *identity.User, again bool) {
	keys, err := s.Identity.Passkeys(r.Context(), u.ID)
	if err != nil {
		s.failed(w, r, u, err)
		return
	}
	d := views.GateData{Name: u.DisplayName, Setup: len(keys) == 0, Again: again, Next: r.URL.RequestURI()}
	status := http.StatusOK
	if r.Method != http.MethodGet { // nothing was done: the form has to be sent once more
		d.Next, status = referer(r), http.StatusForbidden
	}
	d.Fresh = u.JustSignedIn(time.Now())
	s.render(w, r, status, views.Gate(d))
}

// referer is the page of this site a form was on.
func referer(r *http.Request) string {
	ref := r.Referer()
	if _, path, ok := strings.Cut(ref, "://"+r.Host); ok {
		return localBack(path)
	}
	return "/admin"
}
