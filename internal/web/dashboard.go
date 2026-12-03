package web

import (
	"context"
	"net/http"
	"slices"
	"strings"
	"time"

	"github.com/google/uuid"

	"github.com/1xxn/getafjob/internal/application"
	"github.com/1xxn/getafjob/internal/identity"
	"github.com/1xxn/getafjob/internal/matching"
	"github.com/1xxn/getafjob/internal/web/views"
)

// The start page answers what needs the user (ADR 0036): what waits for them, most urgent first, with the open
// application beside the list; what is in progress and planned next; and new jobs that fit. It replaces the pages
// Questions, Approvals, Live and the inbox, which redirect here.

const startNext = 3 // planned applications shown under "Next"

const passkeyNudgeCookie = "getafjob_passkey_nudge"

func nudgeDismissed(r *http.Request) bool {
	c, err := r.Cookie(passkeyNudgeCookie)
	return err == nil && c.Value == "1"
}

func (s *Server) dismissPasskeyNudge(w http.ResponseWriter, r *http.Request, u *identity.User) {
	if u == nil {
		http.Redirect(w, r, "/login", http.StatusSeeOther)
		return
	}
	http.SetCookie(w, &http.Cookie{
		Name:     passkeyNudgeCookie,
		Value:    "1",
		Path:     "/",
		MaxAge:   oneYearSecond,
		HttpOnly: true,
		Secure:   true,
		SameSite: http.SameSiteLaxMode,
	})
	if partial(r) {
		w.WriteHeader(http.StatusOK)
		return
	}
	http.Redirect(w, r, "/", http.StatusSeeOther)
}

// home renders the start page of signed-in users.
func (s *Server) home(w http.ResponseWriter, r *http.Request, u *identity.User) {
	if u == nil {
		http.Redirect(w, r, "/login", http.StatusSeeOther)
		return
	}
	d, ok := s.start(w, r, u, true)
	if !ok {
		return
	}
	s.render(w, r, http.StatusOK, views.Dashboard(d))
}

// dashboardBody renders the list of the start page for its refresh on live events; the open item stays as it is.
func (s *Server) dashboardBody(w http.ResponseWriter, r *http.Request, u *identity.User) {
	if u == nil {
		w.WriteHeader(http.StatusUnauthorized)
		return
	}
	d, ok := s.start(w, r, u, false)
	if !ok {
		return
	}
	s.render(w, r, http.StatusOK, views.StartList(d))
}

// startRedirect sends the old pages to the start page and keeps the open application.
func startRedirect(w http.ResponseWriter, r *http.Request) {
	to := "/"
	q := r.URL.Query()
	raw := q.Get("app")
	if raw == "" {
		raw = q.Get("run") // the live center named it run
	}
	if id, err := uuid.Parse(raw); err == nil {
		to += "?app=" + id.String()
	}
	http.Redirect(w, r, to, http.StatusMovedPermanently) //nolint:gosec // G710: "/" plus a parsed UUID
}

// startBack reports whether a form came from the start page, so its action returns there.
func startBack(r *http.Request) bool {
	b := r.PostFormValue("back")
	return b == "/" || strings.HasPrefix(b, "/?app=")
}

func (s *Server) start(w http.ResponseWriter, r *http.Request, u *identity.User, withOpen bool) (views.StartData, bool) {
	ctx := r.Context()
	d := views.StartData{Name: u.DisplayName}
	if s.Identity != nil && s.Identity.PasskeysEnabled() && !nudgeDismissed(r) {
		keys, err := s.Identity.Passkeys(ctx, u.ID)
		if err != nil {
			s.failed(w, r, u, err)
			return d, false
		}
		d.PasskeyNudge = len(keys) == 0
	}
	if s.Profile != nil {
		snap, err := s.Profile.Get(ctx, u.ID)
		if err != nil {
			s.failed(w, r, u, err)
			return d, false
		}
		d.ProfileMissing = len(snap.Profile.Missing())
	}
	if s.Apps != nil {
		if !s.needsYou(w, r, u, &d, withOpen) {
			return d, false
		}
		queue := s.queueRows(ctx, u.ID)
		d.Planned = len(queue)
		d.Next = queue[:min(len(queue), startNext)]
	}
	if s.Jobs != nil {
		list, err := s.Jobs.List(ctx, u.ID, matching.Filter{Decisions: []matching.Decision{matching.Match},
			Sort: "match", Page: 1})
		if err != nil {
			s.failed(w, r, u, err)
			return d, false
		}
		d.NewJobs = list.Total
		for _, it := range list.Items[:min(len(list.Items), 5)] {
			d.TopJobs = append(d.TopJobs, views.DashJob{ID: it.JobID, Title: it.Title, Company: it.Company,
				Score: it.Score, Decision: string(it.Decision)})
		}
	}
	if s.Discovery != nil {
		if st, err := s.Discovery.CrawlStatus(ctx); err == nil {
			d.Crawl = toCrawlStatusData(ctx, st)
		}
	}
	d.Fresh = !d.HasApplications && d.NewJobs == 0
	return d, true
}

// needsKind sorts an application into the start page; ok is false for applications that do not belong there.
func needsKind(st application.State, reasonKey string) (views.NeedKind, bool) {
	switch st {
	case application.NeedsInput:
		return views.NeedQuestion, true // a take over when it has no open question
	case application.SubmitUnknown:
		return views.NeedUnclear, true
	case application.Failed:
		return views.NeedStopped, true
	case application.Running, application.Submitting:
		return views.NeedRunning, true
	case application.Parked:
		switch reasonKey {
		case "dash.park.answers":
			return views.NeedQuestion, true
		case "dash.park.approval":
			return views.NeedReview, true
		case "dash.park.user", "dash.park.excluded", "dash.park.duplicate", "dash.park.company", "dash.park.email",
			"dash.park.external":
			return "", false // paused by the user or not sent on purpose: nothing waits for them
		default:
			return views.NeedStopped, true
		}
	default:
		return "", false
	}
}

var needOrder = []views.NeedKind{views.NeedTakeOver, views.NeedQuestion, views.NeedReview, views.NeedUnclear,
	views.NeedStopped}

// needsYou fills what waits for the user and what is in progress, and the open application.
func (s *Server) needsYou(w http.ResponseWriter, r *http.Request, u *identity.User, d *views.StartData, withOpen bool) bool {
	ctx := r.Context()
	apps, reasons, err := s.Apps.List(ctx, u.ID)
	if err != nil {
		s.failed(w, r, u, err)
		return false
	}
	// Applications waiting for review come from their own list, not from the wording of the park reason.
	approvals, err := s.Apps.Approvals(ctx, u.ID)
	if err != nil {
		s.failed(w, r, u, err)
		return false
	}
	review := make(map[uuid.UUID]bool, len(approvals))
	for _, a := range approvals {
		review[a.ID] = true
	}
	d.HasApplications = len(apps) > 0 || len(approvals) > 0
	open, _ := uuid.Parse(r.URL.Query().Get("app"))
	now := time.Now()
	for _, a := range apps {
		reasonKey := ""
		if a.State == application.Parked {
			reasonKey = parkReasonKey(reasons[a.ID])
		}
		kind, ok := needsKind(a.State, reasonKey)
		switch {
		case review[a.ID]:
			kind, ok = views.NeedReview, true
			delete(review, a.ID)
		case kind == views.NeedReview:
			continue // reviewed meanwhile
		}
		if !ok {
			continue
		}
		it := views.NeedItem{ID: a.ID.String(), Kind: kind, Title: a.Title, Company: a.Company, Since: a.UpdatedAt,
			LeftMin: -1, Current: a.ID == open}
		switch kind {
		case views.NeedQuestion:
			if a.State == application.NeedsInput && a.HandoffUntil != nil {
				it.LeftMin = max(0, int(a.HandoffUntil.Sub(now).Minutes()))
			}
			it.Count = s.openQuestions(ctx, u.ID, a.ID)
			if it.Count == 0 && a.State == application.NeedsInput {
				it.Kind, it.Line = views.NeedTakeOver, views.T(ctx, "start.line.take_over")
			}
		case views.NeedReview:
			if a.ApprovalAskedAt != nil {
				it.Since = *a.ApprovalAskedAt
			}
			it.Line = views.T(ctx, "start.line.review")
		case views.NeedUnclear:
			it.Line = views.T(ctx, "start.line.unclear")
		case views.NeedStopped:
			if reasonKey != "" {
				it.Line = views.UpperFirst(views.T(ctx, reasonKey))
			}
		case views.NeedRunning:
			it.Line = views.T(ctx, "start.line."+string(a.State))
		case views.NeedTakeOver: // needsKind never returns it; set above for a question without open fields
		}
		if kind == views.NeedRunning {
			d.Running = append(d.Running, it)
		} else {
			d.Needs = append(d.Needs, it)
		}
	}
	for _, a := range approvals { // waiting for review but not in the application list
		if review[a.ID] {
			d.Needs = append(d.Needs, views.NeedItem{ID: a.ID.String(), Kind: views.NeedReview, Title: a.Title,
				Company: a.Company, Line: views.T(ctx, "start.line.review"), Since: a.Asked, LeftMin: -1, Current: a.ID == open})
		}
	}
	slices.SortStableFunc(d.Needs, func(a, b views.NeedItem) int {
		if c := slices.Index(needOrder, a.Kind) - slices.Index(needOrder, b.Kind); c != 0 {
			return c
		}
		if a.LeftMin >= 0 && b.LeftMin >= 0 && a.LeftMin != b.LeftMin {
			return a.LeftMin - b.LeftMin
		}
		return a.Since.Compare(b.Since)
	})
	slices.SortStableFunc(d.Running, func(a, b views.NeedItem) int { return a.Since.Compare(b.Since) })
	var opened *views.NeedItem
	for _, list := range [][]views.NeedItem{d.Needs, d.Running} {
		for i := range list {
			if list[i].Current {
				opened = &list[i]
			}
		}
	}
	if !withOpen || opened == nil {
		return true
	}
	det, ok := s.applicationDetail(w, r, u, open)
	if !ok {
		return false
	}
	o := &views.NeedOpen{Kind: opened.Kind, LeftMin: opened.LeftMin, Detail: det}
	switch opened.Kind {
	case views.NeedTakeOver, views.NeedQuestion:
		s.suggestAnswers(r, u, o.Detail.Questions)
	case views.NeedReview:
		s.reviewEdits(ctx, u, &o.Detail)
		if s.Jobs != nil {
			if j, err := s.Jobs.Detail(ctx, u.ID, det.JobID); err == nil {
				o.CV = s.buildCVVariantData(ctx, u.ID, j, "")
			}
		}
		o.CV.ActionURL = "/approvals/" + det.AppID + "/cv"
	case views.NeedUnclear, views.NeedStopped, views.NeedRunning: // the detail is enough
	}
	d.Open = o
	return true
}

// openQuestions counts the fields a run asks the user to fill.
func (s *Server) openQuestions(ctx context.Context, userID, appID uuid.UUID) int {
	qs, err := s.Apps.Questions(ctx, userID, appID)
	if err != nil {
		return 0
	}
	n := 0
	for _, q := range qs {
		if q.Kind == application.QuestionField && q.Label != "" {
			n++
		}
	}
	return n
}

// parkReasonKey turns the runner's park reason into a catalog key; raw reasons are internal and never shown.
func parkReasonKey(reason string) string {
	r := strings.ToLower(reason)
	switch {
	case strings.Contains(r, "parked by user"):
		return "dash.park.user"
	case strings.Contains(r, "waiting for your answers"):
		return "dash.park.answers"
	case strings.Contains(r, "waiting for your approval"): // engine.ParkApproval
		return "dash.park.approval"
	case strings.Contains(r, "handoff window closed"):
		return "dash.park.timeout"
	case strings.Contains(r, "captcha"), strings.Contains(r, "verification"), strings.Contains(r, "sign-in"):
		return "dash.park.check"
	case strings.Contains(r, "navigation failed"), strings.Contains(r, "open the posting"):
		return "dash.park.unreachable"
	case strings.Contains(r, "submit not registered"), strings.Contains(r, "no click"), strings.Contains(r, "no effect"):
		return "dash.park.no_confirm"
	case strings.HasPrefix(r, "maintenance"): // application.ParkedForMaintenance
		return "dash.park.maintenance"
	case strings.HasPrefix(r, "runner lost"):
		return "dash.park.runner_lost"
	case strings.Contains(r, "form rejected"):
		return "dash.park.form_rejected"
	case r == strings.ToLower(application.ErrExcluded.Error()):
		return "dash.park.excluded"
	case r == strings.ToLower(application.ErrDuplicate.Error()):
		return "dash.park.duplicate"
	case r == strings.ToLower(application.ErrCompanyWindow.Error()):
		return "dash.park.company"
	case strings.HasPrefix(r, "external: apply by email"):
		return "dash.park.email"
	case strings.HasPrefix(r, "external:"), strings.Contains(r, "no application form"):
		return "dash.park.external"
	default:
		return "dash.park.other"
	}
}
