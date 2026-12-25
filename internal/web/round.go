package web

import (
	"net/http"
	"slices"
	"strings"

	"github.com/google/uuid"

	"github.com/1xxn/getafjob/internal/application"
	"github.com/1xxn/getafjob/internal/identity"
	"github.com/1xxn/getafjob/internal/web/views"
)

// The round shows the pages only a person can pass, one after the other: a window opens, the user solves it, and the
// next one follows by itself. The one after it is opened ahead, so nobody waits for a browser to start.

// What the window of a round does.
const (
	shownLive    = "live"    // the browser waits for the user
	shownOpening = "opening" // the browser starts
	shownClosed  = "closed"  // nobody opened it yet
)

// roundCookie keeps the applications of the round that runs: while its browser starts, an application waits for nobody
// and would look finished.
const (
	roundCookie = "round"
	roundMax    = 40
	roundAge    = 3600
)

func roundIDs(r *http.Request) []string {
	c, err := r.Cookie(roundCookie)
	if err != nil {
		return nil
	}
	return slices.DeleteFunc(strings.Split(c.Value, "."), func(id string) bool { return uuid.Validate(id) != nil })
}

func keepRound(w http.ResponseWriter, ids []string) {
	c := &http.Cookie{Name: roundCookie, Value: strings.Join(ids[:min(len(ids), roundMax)], "."), Path: "/round", MaxAge: roundAge, HttpOnly: true, Secure: true, SameSite: http.SameSiteLaxMode}
	if len(ids) == 0 {
		c.MaxAge = -1
	}
	http.SetCookie(w, c)
}

// roundPage is one page of the round and what its window does.
type roundPageOf struct {
	views.Check
	shown string
}

// roundLeft are the pages of the round: those that wait for the user now, the longest first, then the ones whose browser
// starts, then the ones nobody opened. What the user put off is left out. started are the applications of the round so
// far, done the one the user has just passed.
func (s *Server) roundLeft(r *http.Request, u *identity.User, started []string, done string) ([]roundPageOf, error) {
	n, err := s.needs(r.Context(), u)
	if err != nil {
		return nil, err
	}
	off := putOff(r)
	wanted := func(id string) bool { return id != done && !slices.Contains(off, "app-"+id) }
	var live, opening, closed []roundPageOf
	for _, c := range n.Checks {
		switch {
		case !wanted(c.ID):
		case c.Live:
			live = append(live, roundPageOf{c, shownLive})
		default:
			closed = append(closed, roundPageOf{c, shownClosed})
		}
	}
	slices.SortStableFunc(live, func(a, b roundPageOf) int { return a.Since.Compare(b.Since) })
	if len(started) > 0 {
		apps, _, err := s.Apps.List(r.Context(), u.ID)
		if err != nil {
			return nil, err
		}
		for _, a := range apps {
			if id := a.ID.String(); slices.Contains(started, id) && wanted(id) && (a.State == application.Queued || a.State == application.Running) {
				opening = append(opening, roundPageOf{views.Check{AppRef: views.AppRef{ID: id, Title: a.Title, Company: a.Company, LeftMin: -1}, Kind: "captcha"}, shownOpening})
			}
		}
	}
	return slices.Concat(live, opening, closed), nil
}

func roundData(u *identity.User, left []roundPageOf) views.RoundData {
	d := views.RoundData{Name: u.DisplayName}
	if len(left) > 0 {
		d.Check, d.Left, d.Shown = &left[0].Check, len(left)-1, left[0].shown
	}
	return d
}

func (s *Server) roundPage(w http.ResponseWriter, r *http.Request, u *identity.User) {
	if u == nil {
		http.Redirect(w, r, "/login", http.StatusSeeOther)
		return
	}
	var left []roundPageOf
	if s.Apps != nil {
		var err error
		if left, err = s.roundLeft(r, u, roundIDs(r), ""); err != nil {
			s.failed(w, r, u, err)
			return
		}
	}
	s.render(w, r, http.StatusOK, views.RoundPage(roundData(u, left)))
}

// roundStep starts the round or answers its window: nothing while the page still waits for the user, else the next one.
func (s *Server) roundStep(w http.ResponseWriter, r *http.Request, u *identity.User) {
	if u == nil {
		http.Redirect(w, r, "/login", http.StatusSeeOther)
		return
	}
	id, err := uuid.Parse(r.PostFormValue("at"))
	if err != nil || s.Apps == nil {
		s.notFound(w, r, u)
		return
	}
	at, shown, started, done := id.String(), r.PostFormValue("shown"), roundIDs(r), ""
	left, err := s.roundLeft(r, u, started, "")
	if err != nil {
		s.failed(w, r, u, err)
		return
	}
	here := slices.IndexFunc(left, func(p roundPageOf) bool { return p.ID == at })
	switch {
	case r.PostFormValue("skip") != "":
		putAside(w, r, "app-"+at)
		done = at
	case r.PostFormValue("open") != "":
		if _, err := s.Apps.StartRound(r.Context(), u.ID); err != nil {
			s.failed(w, r, u, err)
			return
		}
		for _, p := range left {
			if !slices.Contains(started, p.ID) {
				started = append(started, p.ID)
			}
		}
	case shown == shownLive && (here < 0 || left[here].shown != shownLive):
		done = at // passed: it goes on by itself
	case here >= 0 && left[here].shown == shown && (shown == shownLive || here == 0):
		w.WriteHeader(http.StatusNoContent) // nothing moves under the user's hands
		return
	}
	started = slices.DeleteFunc(started, func(x string) bool { return x == done })
	keepRound(w, started)
	if !partial(r) {
		http.Redirect(w, r, "/round", http.StatusSeeOther)
		return
	}
	if left, err = s.roundLeft(r, u, started, done); err != nil {
		s.failed(w, r, u, err)
		return
	}
	s.render(w, r, http.StatusOK, views.RoundBody(roundData(u, left)))
}
