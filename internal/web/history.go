package web

import (
	"net/http"
	"net/url"
	"time"

	"github.com/1xxn/getafjob/internal/identity"
	"github.com/1xxn/getafjob/internal/web/views"
)

// historyPage is everything the agent has told so far, day by day; ?before= leads to the earlier ones.
func (s *Server) historyPage(w http.ResponseWriter, r *http.Request, u *identity.User) {
	if u == nil {
		http.Redirect(w, r, "/login", http.StatusSeeOther)
		return
	}
	ctx := r.Context()
	before, _ := time.Parse(time.RFC3339Nano, r.URL.Query().Get("before")) // nonsense: from the newest on
	d := views.HistoryData{Name: u.DisplayName, Earlier: !before.IsZero()}
	if s.Notify != nil && s.Apps != nil {
		_, reasons, err := s.Apps.List(ctx, u.ID)
		if err != nil {
			s.failed(w, r, u, err)
			return
		}
		a, err := s.Notify.Activity(ctx, u.ID, before, 100)
		if err != nil {
			s.failed(w, r, u, err)
			return
		}
		for _, it := range a.Items {
			row, ok := logLine(ctx, it, reasons[it.ApplicationID])
			if !ok {
				continue
			}
			day := views.DayTitle(ctx, it.At)
			if n := len(d.Days); n == 0 || d.Days[n-1].Title != day {
				d.Days = append(d.Days, views.HistoryDay{Title: day})
			}
			last := &d.Days[len(d.Days)-1]
			last.Rows = append(last.Rows, row)
		}
		if a.More && len(a.Items) > 0 {
			d.Next = "/history?before=" + url.QueryEscape(a.Items[len(a.Items)-1].At.UTC().Format(time.RFC3339Nano))
		}
	}
	s.render(w, r, http.StatusOK, views.HistoryPage(d))
}
