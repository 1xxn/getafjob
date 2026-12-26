package web

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"slices"
	"time"

	"github.com/coder/websocket"
	"github.com/google/uuid"

	"github.com/1xxn/getafjob/internal/application"
	"github.com/1xxn/getafjob/internal/gateway"
	runnerv1 "github.com/1xxn/getafjob/internal/gen/proto/runner/v1"
	"github.com/1xxn/getafjob/internal/identity"
)

// HandoffHub accesses active runner handoff sessions.
type HandoffHub interface {
	SessionFor(appID uuid.UUID) (*gateway.HandoffSession, bool)
}

// session returns the open browser of an application, if a runner holds one.
func (s *Server) session(appID uuid.UUID) (*gateway.HandoffSession, bool) {
	if s.Handoffs == nil {
		return nil, false
	}
	return s.Handoffs.SessionFor(appID)
}

// atHome reports whether the page of an application is open in the user's own browser.
func (s *Server) atHome(appID uuid.UUID) bool {
	sess, ok := s.session(appID)
	return ok && sess.AtHome
}

type screenInputMsg struct {
	Type                  string  `json:"type"`
	Action                string  `json:"action"`
	X                     float64 `json:"x"`
	Y                     float64 `json:"y"`
	Button                string  `json:"button"`
	ClickCount            int32   `json:"clickCount"`
	Text                  string  `json:"text"`
	Key                   string  `json:"key"`
	Code                  string  `json:"code"`
	WindowsVirtualKeyCode int32   `json:"windowsVirtualKeyCode"`
}

// Close codes of the live view socket; the client stops reconnecting on screenNotLive.
const (
	screenNotLive = websocket.StatusCode(4000) // the run is over or never started: show evidence instead
	screenWaiting = websocket.StatusCode(4001) // the run is queued but no browser streams yet: try again
)

// liveStates are the application states in which a runner may stream a live view.
var liveStates = map[application.State]bool{application.Queued: true, application.Running: true,
	application.NeedsInput: true, application.Submitting: true}

// screenStatus tells the client whether its input reaches the page, and whether the run waits for answers to
// questions: those are given on the answer form, the page itself cannot carry their provenance.
type screenStatus struct {
	Type        string `json:"type"`
	Interactive bool   `json:"interactive"`
	Answers     bool   `json:"answers,omitempty"`
}

// openFieldQuestions reports whether the waiting run asks the user for field answers.
func (s *Server) openFieldQuestions(ctx context.Context, userID, appID uuid.UUID) bool {
	if s.Apps == nil {
		return false
	}
	qs, err := s.Apps.Questions(ctx, userID, appID)
	if err != nil {
		return false
	}
	return slices.ContainsFunc(qs, func(q application.Question) bool { return q.Kind == application.QuestionField })
}

// screenWebSocket streams the run's live view to the user and, while the runner waits for the user, passes mouse
// and keyboard input back. Any number of viewers can watch the same run. Input is never logged or stored.
func (s *Server) screenWebSocket(w http.ResponseWriter, r *http.Request, u *identity.User) {
	if u == nil {
		http.Error(w, "unauthorized", http.StatusUnauthorized)
		return
	}
	appID, err := uuid.Parse(r.PathValue("id"))
	if err != nil {
		http.Error(w, "invalid application id", http.StatusBadRequest)
		return
	}
	if s.Apps == nil || s.Handoffs == nil {
		http.Error(w, "live view unavailable", http.StatusServiceUnavailable)
		return
	}
	app, err := s.Apps.Get(r.Context(), u.ID, appID)
	if errors.Is(err, application.ErrNotFound) {
		http.NotFound(w, r)
		return
	}
	if err != nil {
		http.Error(w, "internal error", http.StatusInternalServerError)
		return
	}

	ws, err := websocket.Accept(w, r, &websocket.AcceptOptions{Subprotocols: []string{"getafjob-screencast"}})
	if err != nil {
		return
	}
	defer func() { _ = ws.CloseNow() }()
	ctx, cancel := context.WithCancel(r.Context())
	defer cancel()

	sess, ok := s.Handoffs.SessionFor(appID)
	if !ok {
		if !liveStates[app.State] {
			_ = ws.Close(screenNotLive, "not live")
			return
		}
		// A queued or starting run gets its browser within seconds; wait a little before the client retries.
		tick := time.NewTicker(250 * time.Millisecond)
		defer tick.Stop()
		timeout := time.After(20 * time.Second)
		for !ok {
			select {
			case <-ctx.Done():
				return
			case <-timeout:
				_ = ws.Close(screenWaiting, "waiting for the browser")
				return
			case <-tick.C:
				sess, ok = s.Handoffs.SessionFor(appID)
			}
		}
	}

	frames, unsubscribe := sess.Subscribe()
	defer unsubscribe()
	go func() {
		defer cancel()
		if last := sess.LastFrame(); len(last) > 0 {
			if ws.Write(ctx, websocket.MessageBinary, last) != nil {
				return
			}
		}
		status := func(interactive bool) screenStatus {
			return screenStatus{Type: "status", Interactive: interactive,
				Answers: interactive && s.openFieldQuestions(ctx, u.ID, appID)}
		}
		interactive := sess.Interactive()
		sent := status(interactive)
		if wsJSON(ctx, ws, sent) != nil {
			return
		}
		statusTick := time.NewTicker(time.Second)
		defer statusTick.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-sess.Done:
				_ = ws.Close(websocket.StatusNormalClosure, "session ended")
				return
			case <-statusTick.C:
				next := sent
				if now := sess.Interactive(); now != interactive {
					interactive, next = now, status(now)
				} else if sent.Answers && !s.openFieldQuestions(ctx, u.ID, appID) {
					next = screenStatus{Type: sent.Type} // answered; the runner takes over within seconds
				}
				if next != sent {
					if sent = next; wsJSON(ctx, ws, sent) != nil {
						return
					}
				}
			case f := <-frames:
				if ws.Write(ctx, websocket.MessageBinary, f) != nil {
					return
				}
			}
		}
	}()

	for {
		typ, data, err := ws.Read(ctx)
		if err != nil {
			return
		}
		if typ != websocket.MessageText {
			continue
		}
		var in screenInputMsg
		if json.Unmarshal(data, &in) != nil {
			continue
		}
		if s.Presence != nil {
			s.Presence.Seen(u.ID) // whoever works in one live view is there for the next one too
		}
		ev := s.screenEvent(ctx, u, appID, in)
		// Input only counts while the runner waits for the user; queued clicks must never replay into the page later.
		if ev == nil || !sess.Interactive() {
			continue
		}
		select {
		case sess.Input <- ev:
		default:
		}
	}
}

// screenEvent turns a client message into a runner event; resume and park also move the application.
func (s *Server) screenEvent(ctx context.Context, u *identity.User, appID uuid.UUID, in screenInputMsg) *runnerv1.HandoffEvent {
	switch in.Type {
	case "resume":
		if s.openFieldQuestions(ctx, u.ID, appID) {
			return nil
		}
		if s.Apps != nil {
			_, _ = s.Apps.Fire(ctx, u.ID, appID, application.EvAnswer, application.ActorUser, nil)
		}
		return &runnerv1.HandoffEvent{Msg: &runnerv1.HandoffEvent_Resume{Resume: true}}
	case "park":
		_, _ = s.Apps.Fire(ctx, u.ID, appID, application.EvPark, application.ActorUser, map[string]any{"reason": "parked by user"})
		return &runnerv1.HandoffEvent{Msg: &runnerv1.HandoffEvent_Park{Park: true}}
	case "mouse":
		return &runnerv1.HandoffEvent{Msg: &runnerv1.HandoffEvent_Mouse{Mouse: &runnerv1.InputMouseEvent{
			Type: in.Action, X: in.X, Y: in.Y, Button: in.Button, ClickCount: in.ClickCount}}}
	case "key":
		return &runnerv1.HandoffEvent{Msg: &runnerv1.HandoffEvent_Key{Key: &runnerv1.InputKeyEvent{
			Type: in.Action, Text: in.Text, Key: in.Key, Code: in.Code, WindowsVirtualKeyCode: in.WindowsVirtualKeyCode}}}
	}
	return nil
}

func wsJSON(ctx context.Context, ws *websocket.Conn, v any) error {
	b, err := json.Marshal(v)
	if err != nil {
		return err
	}
	return ws.Write(ctx, websocket.MessageText, b)
}
