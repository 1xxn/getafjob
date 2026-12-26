package web

import (
	"context"
	"net/http"

	"github.com/1xxn/getafjob/internal/identity"
	"github.com/1xxn/getafjob/internal/web/views"
)

// announcements are what the operator tells this user right now.
func (s *Server) announcements(ctx context.Context, u *identity.User) (out []views.Announcement) {
	if s.Operator == nil {
		return nil
	}
	list, err := s.Operator.Banners(ctx, u.ID, string(views.Locale(ctx)))
	if err != nil {
		if !isCanceled(err) {
			s.Logger.WarnContext(ctx, "announcements not read", "err", err)
		}
		return nil
	}
	for _, b := range list {
		out = append(out, views.Announcement{ID: b.ID.String(), Title: b.Title, Text: b.Text})
	}
	return out
}

// announcementClose hides an announcement from the user for good.
func (s *Server) announcementClose(w http.ResponseWriter, r *http.Request, u *identity.User) {
	id, ok := pathID(r)
	if u == nil || !ok || s.Operator == nil {
		s.notFound(w, r, u)
		return
	}
	if err := s.Operator.CloseBanner(r.Context(), u.ID, id); err != nil {
		s.failed(w, r, u, err)
		return
	}
	http.Redirect(w, r, localBack(r.PostFormValue("back")), http.StatusSeeOther) //nolint:gosec // localBack keeps only paths on this site
}
