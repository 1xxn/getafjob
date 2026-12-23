package web

import (
	"net/http"
	"time"

	"github.com/1xxn/getafjob/internal/identity"
	"github.com/1xxn/getafjob/internal/notify"
	"github.com/1xxn/getafjob/internal/web/views"
)

const bellItems = 8 // entries in the bell menu

func activityRows(items []notify.ActivityItem) []views.ActivityRow {
	rows := make([]views.ActivityRow, 0, len(items))
	for _, a := range items {
		rows = append(rows, views.ActivityRow{Kind: string(a.Kind), State: a.State, Link: a.Link(), Title: a.Title,
			Company: a.Company, At: a.At, Unread: a.Unread})
	}
	return rows
}

// bell renders the notification menu.
func (s *Server) bell(w http.ResponseWriter, r *http.Request, u *identity.User) {
	if u == nil {
		http.Error(w, "unauthorized", http.StatusUnauthorized)
		return
	}
	var d views.BellData
	if s.Notify != nil {
		a, err := s.Notify.Activity(r.Context(), u.ID, time.Time{}, bellItems)
		if err != nil {
			s.failed(w, r, u, err)
			return
		}
		d = views.BellData{Unread: a.Unread, Items: activityRows(a.Items)}
	}
	w.Header().Set("Cache-Control", "no-store")
	s.render(w, r, http.StatusOK, views.Bell(d))
}

// markRead marks everything read; the bell posts with htmx and gets itself back.
func (s *Server) markRead(w http.ResponseWriter, r *http.Request, u *identity.User) {
	if u == nil {
		http.Redirect(w, r, "/login", http.StatusSeeOther)
		return
	}
	if s.Notify != nil {
		if err := s.Notify.MarkRead(r.Context(), u.ID); err != nil {
			s.failed(w, r, u, err)
			return
		}
	}
	if partial(r) {
		s.bell(w, r, u)
		return
	}
	http.Redirect(w, r, "/", http.StatusSeeOther)
}
