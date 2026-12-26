package web

import (
	"errors"
	"net/http"
	"slices"
	"strconv"
	"time"

	"github.com/1xxn/getafjob/internal/identity"
	"github.com/1xxn/getafjob/internal/operator"
	"github.com/1xxn/getafjob/internal/support"
	"github.com/1xxn/getafjob/internal/web/views"
)

func (s *Server) applicationRoutes() []operatorRoute {
	const role = identity.RoleSupport
	list := []operatorRoute{
		{pattern: "GET /admin/applications", role: role, handle: s.consoleApplications},
		{pattern: "GET /admin/applications/{id}", role: role, handle: s.consoleApplication},
	}
	if s.Support.On() {
		list = append(list, operatorRoute{pattern: "GET /admin/applications/{id}/look", role: role, handle: s.consoleLook})
	}
	return list
}

// spans are the days the page about applications can look back; the first one is the default.
var spans = []int{7, 1, 30}

// consoleApplications answers where applications fail: by application system, or for one of them its last failures.
func (s *Server) consoleApplications(w http.ResponseWriter, r *http.Request, u *identity.User) {
	ctx, now := r.Context(), time.Now()
	d := views.ApplicationsConsoleData{Name: u.DisplayName, List: list(r, "system", "days", "reason"), Spans: spans, Days: spans[0]}
	if n, err := strconv.Atoi(d.List.Get("days")); err == nil && slices.Contains(spans, n) {
		d.Days = n
	}
	systems, err := s.Operator.Systems(ctx, now.AddDate(0, 0, -d.Days), now)
	if err != nil {
		s.failed(w, r, u, err)
		return
	}
	d.Systems = systems
	name := d.List.Get("system")
	if name != "" {
		d.System = &operator.System{Name: name}
		if i := slices.IndexFunc(systems, func(x operator.System) bool { return x.Name == name }); i >= 0 {
			d.System = &systems[i]
		}
	}
	d.Failed, d.List.Next, err = s.Operator.Applications(ctx, operator.ApplicationFilter{System: name, Reason: d.List.Get("reason"), Failed: true, Cursor: r.URL.Query().Get("after"), Limit: 15})
	if err != nil {
		s.failed(w, r, u, err)
		return
	}
	s.render(w, r, http.StatusOK, views.ApplicationsConsole(d))
}

// consoleApplication is one application without its contents: states, times and codes.
func (s *Server) consoleApplication(w http.ResponseWriter, r *http.Request, u *identity.User) {
	ctx := r.Context()
	id, ok := pathID(r)
	if !ok {
		s.notFound(w, r, u)
		return
	}
	a, err := s.Operator.Application(ctx, id)
	if errors.Is(err, operator.ErrNotFound) {
		s.notFound(w, r, u)
		return
	}
	if err != nil {
		s.failed(w, r, u, err)
		return
	}
	d := views.ApplicationConsoleData{Name: u.DisplayName, A: a}
	c, err := s.Operator.Customer(ctx, a.UserID)
	if err != nil {
		s.failed(w, r, u, err)
		return
	}
	if d.Customer = c.Name; d.Customer == "" {
		d.Customer = c.Email
	}
	if s.Support.On() {
		in, err := s.Support.Conversations(ctx, support.Filter{User: a.UserID, PerPage: 100})
		if err != nil {
			s.failed(w, r, u, err)
			return
		}
		for _, x := range in.List {
			if x.Application != id {
				continue
			}
			t, err := s.Support.Thread(ctx, x.ID)
			if err != nil {
				s.failed(w, r, u, err)
				return
			}
			d.Conversation, d.LookUntil = &x, t.LookUntil
			break
		}
	}
	s.render(w, r, http.StatusOK, views.ApplicationConsole(d))
}

// consoleLook shows an application the customer released, with what was filled in. Every look is in the log and in the
// conversation.
func (s *Server) consoleLook(w http.ResponseWriter, r *http.Request, u *identity.User) {
	id, ok := pathID(r)
	if !ok {
		s.notFound(w, r, u)
		return
	}
	a, err := s.Support.Look(r.Context(), u.ID, id)
	if errors.Is(err, support.ErrNotFound) {
		s.flashed(w, r, "flash.console.no_look_failed", "/admin/applications/"+id.String())
		return
	}
	if err != nil {
		s.failed(w, r, u, err)
		return
	}
	s.render(w, r, http.StatusOK, views.LookPage(u.DisplayName, a))
}
