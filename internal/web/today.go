package web

import (
	"context"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/google/uuid"

	"github.com/1xxn/getafjob/internal/application"
	"github.com/1xxn/getafjob/internal/identity"
	"github.com/1xxn/getafjob/internal/matching"
	"github.com/1xxn/getafjob/internal/notify"
	"github.com/1xxn/getafjob/internal/web/views"
)

// Today answers three questions: what needs me, what is the autopilot doing, and what happened since I was here.

const (
	todayNext = 3 // planned applications shown
	todayJobs = 3 // new strong jobs shown

	visitCookie = "visit"
	// visitGap is the pause after which opening the page counts as a new visit.
	visitGap = 30 * time.Minute
	// firstVisit is how far back a first visit looks.
	firstVisit = 24 * time.Hour

	passkeyNudgeCookie = "getafjob_passkey_nudge"
)

// home is Today. ?app= comes from notifications and earlier pages: the application's own page asks the same.
func (s *Server) home(w http.ResponseWriter, r *http.Request, u *identity.User) {
	if u == nil {
		http.Redirect(w, r, "/login", http.StatusSeeOther)
		return
	}
	if id, err := uuid.Parse(r.URL.Query().Get("app")); err == nil {
		http.Redirect(w, r, "/applications/"+id.String(), http.StatusSeeOther) //nolint:gosec // G710: a parsed UUID
		return
	}
	d, err := s.today(w, r, u)
	if err != nil {
		s.failed(w, r, u, err)
		return
	}
	if partial(r) {
		s.render(w, r, http.StatusOK, views.TodayBody(d))
		return
	}
	s.render(w, r, http.StatusOK, views.TodayPage(d))
}

// oldInbox sends the earlier pages for questions, approvals and live runs to Today or the application they name.
func oldInbox(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	for _, name := range []string{"app", "run"} {
		if id, err := uuid.Parse(q.Get(name)); err == nil {
			http.Redirect(w, r, "/applications/"+id.String(), http.StatusMovedPermanently) //nolint:gosec // G710: a parsed UUID
			return
		}
	}
	http.Redirect(w, r, "/", http.StatusMovedPermanently)
}

func (s *Server) today(w http.ResponseWriter, r *http.Request, u *identity.User) (views.TodayData, error) {
	ctx := r.Context()
	d := views.TodayData{Name: u.DisplayName, Push: s.VAPIDPublicKey != ""}
	snap, err := s.Profile.Get(ctx, u.ID)
	if err != nil {
		return d, err
	}
	if d.Autopilot, err = s.autopilotState(ctx, u); err != nil {
		return d, err
	}
	if d.Needs, err = s.needs(ctx, u); err != nil {
		return d, err
	}
	total := 0
	if s.Apps != nil {
		apps, reasons, err := s.Apps.List(ctx, u.ID)
		if err != nil {
			return d, err
		}
		total = len(apps)
		s.work(ctx, u, &d, apps, reasons)
	}
	st, err := s.settings(ctx, u)
	if err != nil {
		return d, err
	}
	d.Setup = !setupDone(snap) || !st.Saved && total == 0
	since, known := s.lastVisit(w, r)
	d.Since.Known = known
	if d.Since.At = since; s.Notify != nil {
		if err := s.sinceThen(ctx, u, &d.Since); err != nil {
			return d, err
		}
	}
	if s.Jobs != nil {
		if err := s.newJobs(ctx, u, &d, total); err != nil {
			return d, err
		}
	}
	if s.Identity != nil && s.Identity.PasskeysEnabled() && !d.Setup && !nudgeDismissed(r) {
		keys, err := s.Identity.Passkeys(ctx, u.ID)
		if err != nil {
			return d, err
		}
		d.PasskeyNudge = len(keys) == 0
	}
	return d, nil
}

// work fills what is being worked on, what comes next and what could not be completed lately.
func (s *Server) work(ctx context.Context, u *identity.User, d *views.TodayData, apps []application.PipelineApplication, reasons map[uuid.UUID]string) {
	for _, a := range apps {
		st := stand{State: a.State, Reason: reasons[a.ID], RetryAt: a.RetryAt}
		phase, key, tone := st.status()
		row := views.AppRow{ID: a.ID.String(), Title: a.Title, Company: a.Company, Status: st.words(ctx), Tone: tone, Live: key == "running" || key == "submitting", Updated: a.UpdatedAt}
		if phase == phaseWorking && key != "planned" && key != "held" && a.State != application.Queued {
			d.Working = append(d.Working, row)
		}
	}
	slices.SortStableFunc(d.Working, func(a, b views.AppRow) int {
		if a.Live != b.Live {
			return map[bool]int{true: -1, false: 1}[a.Live]
		}
		return a.Updated.Compare(b.Updated)
	})
	queue, err := s.Apps.QueueItems(ctx, u.ID)
	if err != nil {
		s.Logger.WarnContext(ctx, "planned applications", "err", err)
		return
	}
	d.Planned = len(queue)
	for _, q := range queue[:min(len(queue), todayNext)] {
		d.Next = append(d.Next, views.AppRow{ID: q.ID.String(), Title: q.Title, Company: q.Company})
	}
}

// lastVisit returns when the user was here before this visit, and keeps the time of this one. Requests within
// visitGap belong to one visit, so a reload does not empty the digest.
func (s *Server) lastVisit(w http.ResponseWriter, r *http.Request) (at time.Time, known bool) {
	now := time.Now()
	var before, last int64
	if c, err := r.Cookie(visitCookie); err == nil {
		a, b, _ := strings.Cut(c.Value, "-")
		before, _ = strconv.ParseInt(a, 10, 64)
		last, _ = strconv.ParseInt(b, 10, 64)
	}
	if now.Sub(time.Unix(last, 0)) > visitGap {
		before = last
	}
	http.SetCookie(w, &http.Cookie{Name: visitCookie, Value: strconv.FormatInt(before, 10) + "-" + strconv.FormatInt(now.Unix(), 10), Path: "/",
		MaxAge: oneYearSecond, HttpOnly: true, Secure: true, SameSite: http.SameSiteLaxMode})
	at = time.Unix(before, 0)
	if before <= 0 || at.After(now) {
		return now.Add(-firstVisit), false
	}
	return at, true
}

// sinceThen counts what happened after the last visit.
func (s *Server) sinceThen(ctx context.Context, u *identity.User, d *views.Visit) error {
	a, err := s.Notify.Activity(ctx, u.ID, time.Time{}, 100)
	if err != nil {
		return err
	}
	for _, it := range a.Items {
		if it.Kind != notify.KindState || !it.At.After(d.At) {
			continue
		}
		switch application.State(it.State) {
		case application.Submitted:
			d.Sent++
		case application.Confirmed:
			d.Confirmed++
		case application.Interview:
			d.Interviews++
		case application.Offer:
			d.Offers++
		case application.Rejected:
			d.Rejected++
		default:
		}
	}
	return nil
}

// newJobs fills the jobs that came since the last visit, and the steps of the first search while it runs.
func (s *Server) newJobs(ctx context.Context, u *identity.User, d *views.TodayData, apps int) error {
	f := matching.Filter{Decisions: []matching.Decision{matching.Match}, Sort: "match", Page: 1, SeenAfter: d.Since.At}
	fresh, err := s.Jobs.List(ctx, u.ID, f)
	if err != nil {
		return err
	}
	d.Since.Jobs = fresh.Total
	if apps == 0 && !d.Setup {
		first, err := s.firstSearch(ctx, len(fresh.Counts) > 0 || fresh.BlockedCount > 0)
		if err != nil {
			return err
		}
		if d.First = first; first != nil {
			return nil
		}
	}
	ids := make([]int64, len(fresh.Items))
	for i, it := range fresh.Items {
		ids[i] = it.JobID
	}
	states := map[int64]application.State{}
	if s.Apps != nil {
		if states, err = s.Apps.StatesByJob(ctx, u.ID, ids); err != nil {
			return err
		}
	}
	now := time.Now()
	for _, it := range fresh.Items {
		if it.Score < strongFit || len(d.Jobs) == todayJobs {
			break // best first
		}
		if states[it.JobID] == "" {
			d.Jobs = append(d.Jobs, jobRow(ctx, it, now))
		}
	}
	return nil
}

// firstSearch says how far the first search is; nil once the user has ranked jobs.
func (s *Server) firstSearch(ctx context.Context, ranked bool) (*views.FirstSearch, error) {
	if s.Discovery == nil || ranked {
		return nil, nil
	}
	st, err := s.Discovery.CrawlStatus(ctx)
	if err != nil {
		return nil, err
	}
	f := &views.FirstSearch{Read: st.Read, Sources: st.Sources, Searching: st.LastRunAt == nil || st.LastRunAt.IsZero()}
	return f, nil
}

func nudgeDismissed(r *http.Request) bool {
	c, err := r.Cookie(passkeyNudgeCookie)
	return err == nil && c.Value == "1"
}

func (s *Server) dismissPasskeyNudge(w http.ResponseWriter, r *http.Request, u *identity.User) {
	if u == nil {
		http.Redirect(w, r, "/login", http.StatusSeeOther)
		return
	}
	http.SetCookie(w, &http.Cookie{Name: passkeyNudgeCookie, Value: "1", Path: "/", MaxAge: oneYearSecond, HttpOnly: true, Secure: true,
		SameSite: http.SameSiteLaxMode})
	http.Redirect(w, r, "/", http.StatusSeeOther)
}
