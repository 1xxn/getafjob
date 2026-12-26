package web

import (
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"

	"github.com/google/uuid"

	"github.com/1xxn/getafjob/internal/identity"
	"github.com/1xxn/getafjob/internal/operator"
	"github.com/1xxn/getafjob/internal/web/views"
)

// The console: what the people who run getafjob see and do. Each place has a file of its own, admin<place>.go.

// consoleRoutes are the addresses of the console. Places of parts that are switched off are not registered.
func (s *Server) consoleRoutes() []operatorRoute {
	return slices.Concat([]operatorRoute{
		{pattern: "GET /admin", role: identity.RoleSupport, handle: s.consoleOverview},
		{pattern: "GET /admin/search", role: identity.RoleSupport, handle: s.consoleSearch},
	}, s.customerRoutes(), s.messageRoutes(), s.jobRoutes(), s.applicationRoutes(), s.operationRoutes(), s.moneyRoutes(), s.settingRoutes(), s.logRoutes())
}

// consoleMoved are the addresses of the panel before the console, for bookmarks.
var consoleMoved = map[string]string{"/admin/users": "/admin/customers", "/admin/business": "/admin/money", "/admin/system": "/admin/operation",
	"/admin/runners": "/admin/operation", "/admin/queue": "/admin/operation", "/admin/sources": "/admin/jobs/sources"}

// consoleFrame is what the side bar shows.
func (s *Server) consoleFrame(r *http.Request, u *identity.User) *views.Console {
	c := &views.Console{Owner: u.Role == identity.RoleOwner, Query: r.URL.Query().Get("q")}
	if r.URL.Path != "/admin/search" {
		c.Query = ""
	}
	if s.Support.On() && !partial(r) {
		rep, err := s.Support.Report(r.Context())
		if err != nil {
			s.Logger.WarnContext(r.Context(), "messages not counted", "err", err)
		}
		c.Messages = rep.Open
	}
	return c
}

// flashed goes on to a page with a message about what was done.
func (s *Server) flashed(w http.ResponseWriter, r *http.Request, key, to string) {
	s.flash(w, key)
	http.Redirect(w, r, to, http.StatusSeeOther) //nolint:gosec // callers name a page of the console
}

func pathID(r *http.Request) (uuid.UUID, bool) {
	id, err := uuid.Parse(r.PathValue("id"))
	return id, err == nil
}

func pathNumber(r *http.Request) (int64, bool) {
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	return id, err == nil && id > 0
}

// list reads the filters of a list from the address: the names given, in this order.
func list(r *http.Request, names ...string) views.List {
	q := r.URL.Query()
	l := views.List{Path: r.URL.Path, Paged: q.Get("after") != ""}
	for _, n := range names {
		l.Params = append(l.Params, [2]string{n, strings.TrimSpace(views.Cut(q.Get(n), 200))})
	}
	return l
}

const searchHits = 8

// consoleSearch looks for a customer or a source; a single hit opens at once.
func (s *Server) consoleSearch(w http.ResponseWriter, r *http.Request, u *identity.User) {
	ctx := r.Context()
	d := views.SearchData{Name: u.DisplayName, Query: strings.TrimSpace(views.Cut(r.URL.Query().Get("q"), 200))}
	if d.Query != "" {
		p, err := s.Operator.Customers(ctx, operator.CustomerFilter{Query: d.Query, Limit: searchHits})
		if err != nil {
			s.failed(w, r, u, err)
			return
		}
		for _, x := range p.Rows {
			if x.ID != nil {
				d.Customers = append(d.Customers, views.CustomerHit{ID: x.ID.String(), Name: x.Name, Email: x.Email})
			}
		}
		if s.Ops != nil && u.Role == identity.RoleOwner {
			src, err := s.Ops.Sources(ctx, SourceFilter{Query: d.Query, Limit: searchHits})
			if err != nil {
				s.failed(w, r, u, err)
				return
			}
			for _, x := range src.Rows {
				d.Sources = append(d.Sources, views.SourceHit{ID: strconv.FormatInt(x.ID, 10), Name: x.Name(), System: views.SystemName(ctx, x.ATS)})
			}
		}
	}
	switch {
	case len(d.Customers) == 1 && len(d.Sources) == 0:
		http.Redirect(w, r, "/admin/customers/"+d.Customers[0].ID, http.StatusSeeOther)
	case len(d.Customers) == 0 && len(d.Sources) == 1:
		http.Redirect(w, r, "/admin/jobs/sources/"+d.Sources[0].ID, http.StatusSeeOther)
	default:
		s.render(w, r, http.StatusOK, views.ConsoleSearch(d))
	}
}

func escaped(s string) string { return url.QueryEscape(s) }
