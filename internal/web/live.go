package web

import (
	"context"
	"errors"
	"net/http"

	"github.com/google/uuid"

	"github.com/1xxn/getafjob/internal/application"
	"github.com/1xxn/getafjob/internal/identity"
	"github.com/1xxn/getafjob/internal/web/views"
)

// queueRows lists the user's queued runs for the queue panel.
func (s *Server) queueRows(ctx context.Context, userID uuid.UUID) []views.QueueRow {
	if s.Apps == nil {
		return nil
	}
	items, err := s.Apps.QueueItems(ctx, userID)
	if err != nil {
		s.Logger.WarnContext(ctx, "queue", "err", err)
		return nil
	}
	out := make([]views.QueueRow, 0, len(items))
	for _, it := range items {
		out = append(out, views.QueueRow{AppID: it.ID.String(), JobID: it.JobID, Title: it.Title, Company: it.Company,
			Paused: it.Paused})
	}
	return out
}

// planAction reorders, pauses or resumes a planned application, or takes it out of the plan: not applying is a
// skip (ADR 0036). It answers with the board.
func (s *Server) planAction(w http.ResponseWriter, r *http.Request, u *identity.User) {
	if u == nil {
		http.Redirect(w, r, "/login", http.StatusSeeOther)
		return
	}
	id, err := uuid.Parse(r.PathValue("id"))
	if err != nil || s.Apps == nil {
		s.notFound(w, r, u)
		return
	}
	ctx := r.Context()
	switch r.PathValue("action") {
	case "up", "down":
		_, err = s.Apps.MoveQueued(ctx, u.ID, id, r.PathValue("action") == "up")
	case "pause", "resume":
		_, err = s.Apps.PauseQueued(ctx, u.ID, id, r.PathValue("action") == "pause")
	case "skip":
		_, err = s.Apps.Fire(ctx, u.ID, id, application.EvSkip, application.ActorUser, map[string]any{"reason": "not applying"})
		if errors.Is(err, application.ErrNotFound) || errors.Is(err, application.ErrTransition) {
			err = nil // started or gone meanwhile: the board shows where it is
		}
	default:
		s.notFound(w, r, u)
		return
	}
	if err != nil {
		s.failed(w, r, u, err)
		return
	}
	if partial(r) {
		s.applicationsBoard(w, r, u)
		return
	}
	http.Redirect(w, r, "/applications", http.StatusSeeOther)
}
