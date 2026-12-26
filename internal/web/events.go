package web

import (
	"cmp"
	"encoding/json"
	"fmt"
	"net/http"
	"slices"
	"strconv"
	"time"

	"github.com/google/uuid"

	"github.com/1xxn/getafjob/internal/identity"
	"github.com/1xxn/getafjob/internal/platform/events"
	"github.com/1xxn/getafjob/internal/platform/httpx"
)

// eventHeartbeat keeps proxies from closing an idle stream.
const eventHeartbeat = 20 * time.Second

// eventStream sends the user's application changes as server-sent events (#166). A reconnecting page passes
// Last-Event-ID and gets what it missed from the hub's short replay.
func (s *Server) eventStream(w http.ResponseWriter, r *http.Request, u *identity.User) {
	if u == nil {
		http.Error(w, "unauthorized", http.StatusUnauthorized)
		return
	}
	s.stream(w, r, u.ID, u)
}

// stream follows the events for one listener: a user or, without one, a visitor's conversation with support.
func (s *Server) stream(w http.ResponseWriter, r *http.Request, listener uuid.UUID, u *identity.User) {
	if s.Events == nil {
		http.Error(w, "events unavailable", http.StatusServiceUnavailable)
		return
	}
	rc := http.NewResponseController(w)
	_ = rc.SetWriteDeadline(time.Time{}) // a stream outlives the server's write timeout
	h := w.Header()
	h.Set("Content-Type", "text/event-stream")
	h.Set("Cache-Control", "no-store")
	h.Set("X-Accel-Buffering", "no")
	w.WriteHeader(http.StatusOK)

	last, _ := strconv.ParseUint(r.Header.Get("Last-Event-ID"), 10, 64)
	past, ch, cancel := s.Events.Subscribe(listener, last)
	defer cancel()
	var desk <-chan events.Event
	beat := func() {}
	if s.Support.On() && u != nil && u.Role != identity.RoleUser { // operators hear what customers write
		more, dch, stop := s.Events.Subscribe(events.Desk, last)
		defer stop()
		desk, past = dch, append(past, more...)
		slices.SortFunc(past, func(a, b events.Event) int { return cmp.Compare(a.ID, b.ID) })
		beat = func() {
			if err := s.Support.Beat(r.Context(), u.ID); err != nil && !isCanceled(err) {
				s.Logger.WarnContext(r.Context(), "operator's page not counted", "err", err)
			}
		}
		beat()
	}
	if s.Presence != nil && u != nil {
		defer s.Presence.Open(u.ID)()
	}
	send := func(id uint64, data events.Event) bool {
		b, err := json.Marshal(data)
		if err != nil {
			return true
		}
		if _, err := fmt.Fprintf(w, "id: %d\nevent: %s\ndata: %s\n\n", id, eventName(data), b); err != nil {
			return false
		}
		return rc.Flush() == nil
	}
	_, _ = fmt.Fprint(w, "retry: 3000\n\n")
	if rc.Flush() != nil {
		return
	}
	for _, e := range past {
		if !send(e.ID, e) {
			return
		}
	}
	ping := time.NewTicker(eventHeartbeat)
	defer ping.Stop()
	for {
		select {
		case <-r.Context().Done():
			return
		case <-httpx.Closing(r.Context()): // the page connects again on its own
			return
		case e := <-ch:
			if !send(e.ID, e) {
				return
			}
		case e := <-desk:
			if !send(e.ID, e) {
				return
			}
		case <-ping.C:
			beat()
			if _, err := fmt.Fprint(w, ": ping\n\n"); err != nil || rc.Flush() != nil {
				return
			}
		}
	}
}

// eventName is the SSE event type: "support" for conversations with support, "jobs" for the crawl and new ratings (job lists, the dashboard), "app" for
// application changes and mails.
func eventName(e events.Event) string {
	if e.Topic == events.TopicSupport {
		return "support"
	}
	if e.Topic == events.TopicCrawl || e.Topic == events.TopicMatches {
		return "jobs"
	}
	return "app"
}
