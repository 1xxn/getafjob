package gateway

import (
	"context"
	"errors"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/google/uuid"

	"github.com/1xxn/getafjob/internal/application"
	runnerv1 "github.com/1xxn/getafjob/internal/gen/proto/runner/v1"
	"github.com/1xxn/getafjob/internal/runner/ats"
	"github.com/1xxn/getafjob/internal/runner/engine"
)

// ErrNotWaiting reports that no run waits for what was delivered: it ended, or asks for something else.
var ErrNotWaiting = errors.New("no run waits for this")

// Presence knows whether a user is in front of the app.
type Presence interface {
	Here(userID uuid.UUID) bool
}

// Turn is a run that waits for something right now, with its browser open.
type Turn struct {
	App   uuid.UUID
	Kind  string // captcha, security_code, confirm_link, session_expired or field
	Page  string // the page it waits on
	Since time.Time
}

// Turns lists the user's runs that wait right now, the longest first: the order in which a round shows its checks, and
// the runs a mailed code or link can belong to.
func (s *Server) Turns(userID uuid.UUID) []Turn {
	var out []Turn
	s.handoffs.Range(func(key, value any) bool {
		h := value.(*HandoffSession)
		if t := h.turn(); h.UserID == userID && t.Kind != "" {
			t.App = key.(uuid.UUID)
			out = append(out, t)
		}
		return true
	})
	slices.SortFunc(out, func(a, b Turn) int {
		if c := a.Since.Compare(b.Since); c != 0 {
			return c
		}
		return strings.Compare(a.App.String(), b.App.String())
	})
	return out
}

// DeliverCode gives the run of an application the one-time code it waits for. The code is used once and never stored.
func (s *Server) DeliverCode(ctx context.Context, userID, appID uuid.UUID, code string) error {
	code = strings.TrimSpace(code)
	if code == "" || len(code) > 100 || !utf8.ValidString(code) {
		return ErrNotWaiting
	}
	sess, _, err := s.waitingFor(userID, appID, "security_code")
	if err != nil {
		return err
	}
	qs, err := s.Apps.Questions(ctx, userID, appID)
	if err != nil {
		return err
	}
	i := slices.IndexFunc(qs, func(q application.Question) bool { return q.Kind == "security_code" })
	if i < 0 {
		return ErrNotWaiting
	}
	return s.resume(ctx, userID, appID, sess, "mail", &runnerv1.HandoffEvent{Msg: &runnerv1.HandoffEvent_Resume{Resume: true},
		Answers: []*runnerv1.Answer{{Question: qs[i].Label, Answer: code}}})
}

// DeliverLink gives the run of an application the link the site mailed to prove the address. Only a link to the site of
// the page the run waits on is taken; the runner checks that again before it opens it.
func (s *Server) DeliverLink(ctx context.Context, userID, appID uuid.UUID, link string) error {
	sess, turn, err := s.waitingFor(userID, appID, engine.QuestionLink)
	if err != nil {
		return err
	}
	link = strings.TrimSpace(link)
	if len(link) > 4000 || !ats.SameSite(link, turn.Page) {
		return ErrNotWaiting
	}
	return s.resume(ctx, userID, appID, sess, "mail", &runnerv1.HandoffEvent{Msg: &runnerv1.HandoffEvent_OpenLink{OpenLink: link}})
}

func (s *Server) waitingFor(userID, appID uuid.UUID, kind string) (*HandoffSession, Turn, error) {
	sess, ok := s.SessionFor(appID)
	if !ok || sess.UserID != userID {
		return nil, Turn{}, ErrNotWaiting
	}
	if t := sess.turn(); t.Kind == kind && sess.Interactive() {
		return sess, t, nil
	}
	return nil, Turn{}, ErrNotWaiting
}

// resume moves the application on and hands the event to its runner.
func (s *Server) resume(ctx context.Context, userID, appID uuid.UUID, sess *HandoffSession, via string, ev *runnerv1.HandoffEvent) error {
	if _, err := s.Apps.Fire(ctx, userID, appID, application.EvAnswer, application.ActorSystem, map[string]any{"via": via}); err != nil {
		if errors.Is(err, application.ErrTransition) || errors.Is(err, application.ErrConflict) {
			return ErrNotWaiting
		}
		return err
	}
	select {
	case sess.Input <- ev:
	default:
	}
	return nil
}

// away reports whether nobody will take what a run asks: the user is not there, and no mail answers it either.
func (s *Server) away(ctx context.Context, userID uuid.UUID, kind string, viewers int) bool {
	if s.Presence == nil || viewers > 0 || s.Presence.Here(userID) {
		return false
	}
	if kind == "security_code" || kind == engine.QuestionLink {
		return s.ReadsMail == nil || !s.ReadsMail(ctx, userID)
	}
	return true
}
