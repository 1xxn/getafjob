package web

import (
	"context"
	"errors"
	"net/http"
	"sort"

	"github.com/google/uuid"

	"github.com/1xxn/getafjob/internal/application"
	"github.com/1xxn/getafjob/internal/identity"
	"github.com/1xxn/getafjob/internal/web/views"
)

// liveRuns lists the user's active runs, the ones waiting for the user first.
func (s *Server) liveRuns(ctx context.Context, userID uuid.UUID) []views.ActiveRunItem {
	runs := s.activeRuns(ctx, userID, uuid.Nil)
	sort.SliceStable(runs, func(i, j int) bool { return runs[i].Waiting && !runs[j].Waiting })
	return runs
}

// liveDock renders the run list of the dock.
func (s *Server) liveDock(w http.ResponseWriter, r *http.Request, u *identity.User) {
	if u == nil {
		w.WriteHeader(http.StatusUnauthorized)
		return
	}
	s.render(w, r, http.StatusOK, views.LiveDockRuns(s.liveRuns(r.Context(), u.ID)))
}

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

// liveDockLayout saves where the user's dock sits and how large it is; the next page renders it there.
func (s *Server) liveDockLayout(w http.ResponseWriter, r *http.Request, u *identity.User) {
	if u == nil {
		w.WriteHeader(http.StatusUnauthorized)
		return
	}
	err := s.Identity.SetDockLayout(r.Context(), u.ID, r.PostFormValue("side")+":"+r.PostFormValue("size"))
	switch {
	case errors.Is(err, identity.ErrInvalidLayout):
		w.WriteHeader(http.StatusBadRequest)
	case err != nil:
		s.Logger.WarnContext(r.Context(), "dock layout", "err", err)
		w.WriteHeader(http.StatusInternalServerError)
	default:
		// 200, not 204: the proxy's compression turns an empty 204 into an HTTP/2 protocol error in Chrome.
		w.WriteHeader(http.StatusOK)
	}
}
