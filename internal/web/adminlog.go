package web

import (
	"net/http"
	"slices"
	"time"

	"github.com/1xxn/getafjob/internal/identity"
	"github.com/1xxn/getafjob/internal/operator"
	"github.com/1xxn/getafjob/internal/web/views"
)

func (s *Server) logRoutes() []operatorRoute {
	return []operatorRoute{
		{pattern: "GET /admin/log", handle: s.consoleLog},
		{pattern: "GET /admin/log/export", handle: s.logExport},
	}
}

// commandCodes are written by the command line only; the others come with their routes.
var commandCodes = []string{"admin.boards_imported", "admin.key_rotated", "admin.passkeys_reset", "admin.user_exported", "admin.restored", "support.look"}

// logFilter reads the filter of the log from the address.
func logFilter(r *http.Request, l views.List) operator.EntryFilter {
	f := operator.EntryFilter{Query: l.Get("q"), Code: l.Get("code"), Cursor: r.URL.Query().Get("after"), Limit: 40}
	zone := views.Zone(r.Context())
	if t, err := time.ParseInLocation(time.DateOnly, l.Get("from"), zone); err == nil {
		f.From = t
	}
	if t, err := time.ParseInLocation(time.DateOnly, l.Get("to"), zone); err == nil {
		f.To = t.AddDate(0, 0, 1) // the day counts
	}
	return f
}

// consoleLog is every action of an operator: who, what, whom and when.
func (s *Server) consoleLog(w http.ResponseWriter, r *http.Request, u *identity.User) {
	ctx := r.Context()
	d := views.LogData{Name: u.DisplayName, List: list(r, "q", "code", "from", "to")}
	var err error
	if d.Entries, d.List.Next, err = s.Operator.Entries(ctx, logFilter(r, d.List)); err != nil {
		s.failed(w, r, u, err)
		return
	}
	codes := slices.Clone(commandCodes)
	for _, o := range s.consoleRoutes() {
		if o.code != "" && !slices.Contains(codes, o.code) {
			codes = append(codes, o.code)
		}
	}
	d.Codes = views.LogCodes(ctx, codes, d.List.Get("code"))
	s.render(w, r, http.StatusOK, views.Log(d))
}

// logExport writes the log as it is filtered into a table.
func (s *Server) logExport(w http.ResponseWriter, r *http.Request, _ *identity.User) {
	h := w.Header()
	h.Set("Content-Type", "text/csv; charset=utf-8")
	h.Set("Content-Disposition", `attachment; filename="getafjob-log-`+time.Now().Format(time.DateOnly)+`.csv"`)
	f := logFilter(r, list(r, "q", "code", "from", "to"))
	if err := s.Operator.ExportEntries(r.Context(), f, w); err != nil {
		s.Logger.WarnContext(r.Context(), "log not exported", "err", err)
	}
}
