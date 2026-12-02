package web

import (
	"cmp"
	"context"
	"errors"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"

	"github.com/google/uuid"

	"github.com/1xxn/getafjob/internal/application"
	"github.com/1xxn/getafjob/internal/identity"
	"github.com/1xxn/getafjob/internal/web/views"
	"github.com/1xxn/getafjob/internal/web/views/ui"
)

// appsPageSize bounds one page of the application list and one bulk action.
const appsPageSize = 50

// appBulkActions are the actions of the application list's bulk bar.
var appBulkActions = map[string]string{"retry": "retry", "park": "park"}

// appGroupOrder are the filters of the list: all, then the phases.
var appGroupOrder = append([]string{"all"}, appPhases...)

// appTone is the one color scale of an application's status (#639): orange when it waits for the user (the rule of
// "Needs you"), blue while in progress, green once sent, grey for the rest, paused or not sent on purpose included.
func appTone(st application.State, reasonKey string) ui.Tone {
	if kind, ok := needsKind(st, reasonKey); ok && kind != views.NeedRunning {
		return ui.Warning
	}
	switch st {
	case application.Queued, application.Running, application.Submitting:
		return ui.Info
	case application.Submitted, application.Confirmed, application.Interview, application.Offer:
		return ui.Success
	default:
		return ui.Neutral
	}
}

type appsQuery struct {
	Query, Group string
	Page         int
}

func parseAppsQuery(v url.Values) appsQuery {
	q := appsQuery{Query: strings.TrimSpace(v.Get("q")), Group: v.Get("phase")}
	if len(q.Query) > 200 {
		q.Query = q.Query[:200]
	}
	if !slices.Contains(appGroupOrder, q.Group) {
		q.Group = "all"
	}
	if n, err := strconv.Atoi(v.Get("page")); err == nil && n > 1 && n <= 1000 {
		q.Page = n
	}
	return q
}

func (q appsQuery) url() string {
	v := url.Values{"view": {"list"}}
	if q.Query != "" {
		v.Set("q", q.Query)
	}
	if q.Group != "all" {
		v.Set("phase", q.Group)
	}
	if q.Page > 1 {
		v.Set("page", strconv.Itoa(q.Page))
	}
	return "/applications?" + v.Encode()
}

func (s *Server) applicationsPage(w http.ResponseWriter, r *http.Request, u *identity.User) {
	if u == nil {
		http.Redirect(w, r, "/login", http.StatusSeeOther)
		return
	}
	if r.URL.Query().Get("view") != "list" {
		s.applicationsBoard(w, r, u)
		return
	}
	q := parseAppsQuery(r.URL.Query())
	d := views.AppsData{Name: u.DisplayName, Query: q.Query, Group: q.Group, Self: q.url()}
	if s.Apps != nil {
		apps, reasons, err := s.Apps.List(r.Context(), u.ID)
		if err != nil {
			s.failed(w, r, u, err)
			return
		}
		buildAppsData(r.Context(), &d, q, apps, reasons)
	}
	if partial(r) {
		s.render(w, r, http.StatusOK, views.AppsResults(d))
		return
	}
	s.render(w, r, http.StatusOK, views.ApplicationsPage(d))
}

// buildAppsData filters by search and group, counts the groups (after the search) and cuts one page.
func buildAppsData(ctx context.Context, d *views.AppsData, q appsQuery, apps []application.PipelineApplication, reasons map[uuid.UUID]string) {
	d.Any = len(apps) > 0
	needle := strings.ToLower(q.Query)
	counts := map[string]int{}
	var rows []views.AppRow
	for _, a := range apps {
		if needle != "" && !strings.Contains(strings.ToLower(a.Title+" "+a.Company), needle) {
			continue
		}
		reasonKey := ""
		if a.State == application.Parked {
			reasonKey = parkReasonKey(reasons[a.ID])
		}
		g := appPhase(a.State, reasonKey)
		if g == "" {
			continue // saved jobs belong to Jobs
		}
		counts["all"]++
		counts[g]++
		if q.Group != "all" && q.Group != g {
			continue
		}
		need, needHref, line := appLine(ctx, a.ID, a.State, reasonKey)
		rows = append(rows, views.AppRow{ID: a.ID.String(), JobID: a.JobID, Title: a.Title, Company: a.Company,
			State: string(a.State), Phase: g, Tone: appTone(a.State, reasonKey), Live: liveStates[a.State], Need: need,
			NeedHref: needHref, Line: line, Updated: a.UpdatedAt})
	}
	// Newest change first; what waits for the user comes before the rest in the "all" view.
	slices.SortStableFunc(rows, func(x, y views.AppRow) int {
		if q.Group == "all" {
			ax, ay := x.Tone == ui.Warning, y.Tone == ui.Warning
			if ax != ay {
				if ax {
					return -1
				}
				return 1
			}
		}
		return y.Updated.Compare(x.Updated)
	})
	for _, g := range appGroupOrder {
		gq := appsQuery{Query: q.Query, Group: g}
		d.Groups = append(d.Groups, views.AppGroup{Key: g, Href: gq.url(), Count: counts[g], Active: g == q.Group})
	}
	d.Total = len(rows)
	page := max(q.Page, 1)
	start := min((page-1)*appsPageSize, len(rows))
	end := min(start+appsPageSize, len(rows))
	d.Rows = rows[start:end]
	if page > 1 {
		pq := q
		pq.Page = page - 1
		d.PrevURL = pq.url()
	}
	if end < len(rows) {
		nq := q
		nq.Page = page + 1
		d.NextURL = nq.url()
	}
}

// applicationsBulk retries or parks the selected applications; the state machine refuses what does not fit.
func (s *Server) applicationsBulk(w http.ResponseWriter, r *http.Request, u *identity.User) {
	if u == nil {
		http.Redirect(w, r, "/login", http.StatusSeeOther)
		return
	}
	if err := r.ParseForm(); err != nil {
		http.Error(w, "bad request", http.StatusBadRequest)
		return
	}
	back := appsBack(r.PostFormValue("back"))
	action, known := appBulkActions[r.PostFormValue("action")] // the constant, never the request's text
	var ids []uuid.UUID
	for _, v := range r.PostForm["ids"] {
		if id, err := uuid.Parse(v); err == nil && !slices.Contains(ids, id) {
			ids = append(ids, id)
		}
	}
	if len(ids) == 0 || len(ids) > appsPageSize || !known || s.Apps == nil {
		http.Redirect(w, r, back, http.StatusSeeOther)
		return
	}
	done := 0
	for _, id := range ids {
		var err error
		if action == "retry" {
			_, err = s.Apps.Retry(r.Context(), u.ID, id)
		} else {
			err = s.parkApplication(r, u, id)
		}
		if err != nil {
			s.Logger.DebugContext(r.Context(), "bulk action refused", "action", action, "app", id, "err", err)
			continue
		}
		done++
	}
	key := "flash.apps." + action
	switch {
	case done == 0:
		key += "_none"
	case done < len(ids):
		key += "_partial"
	}
	s.flash(w, key)
	http.Redirect(w, r, back, http.StatusSeeOther)
}

// appsBack keeps a return target on the application pages.
func appsBack(back string) string {
	back = localBack(cmp.Or(back, "/applications"))
	if !strings.HasPrefix(back, "/applications") {
		return "/applications"
	}
	return back
}

// applicationRetry queues a parked or failed application again.
func (s *Server) applicationRetry(w http.ResponseWriter, r *http.Request, u *identity.User) {
	if u == nil {
		http.Redirect(w, r, "/login", http.StatusSeeOther)
		return
	}
	appID, err := uuid.Parse(r.PathValue("id"))
	if err != nil || s.Apps == nil {
		s.notFound(w, r, u)
		return
	}
	key := "flash.apps.retry"
	if _, err := s.Apps.Retry(r.Context(), u.ID, appID); errors.Is(err, application.ErrAlreadySubmitted) {
		key = "flash.apps.retry_attempted"
	} else if err != nil {
		key = "flash.apps.retry_none"
	}
	s.flash(w, key)
	s.backToApp(w, r, appID)
}

// applicationReconcile records the user's answer for a run that crashed while sending: it was sent or it was not.
// Nothing is retried; a "not sent" application is parked and the user applies directly (ADR 0014).
func (s *Server) applicationReconcile(w http.ResponseWriter, r *http.Request, u *identity.User) {
	if u == nil {
		http.Redirect(w, r, "/login", http.StatusSeeOther)
		return
	}
	appID, err := uuid.Parse(r.PathValue("id"))
	if err != nil || s.Apps == nil {
		s.notFound(w, r, u)
		return
	}
	ev, key := application.EvReconciled, "flash.apps.sent"
	if r.PostFormValue("decision") == "not_sent" {
		ev, key = application.EvNotSent, "flash.apps.not_sent"
	}
	if _, err := s.Apps.Fire(r.Context(), u.ID, appID, ev, application.ActorUser, map[string]any{"reason": "decided by user"}); err != nil {
		key = "flash.apps.unchanged"
	}
	s.flash(w, key)
	s.backToApp(w, r, appID)
}

// backToApp returns to the start page when the action came from there, else to the application.
func (s *Server) backToApp(w http.ResponseWriter, r *http.Request, appID uuid.UUID) {
	if startBack(r) {
		http.Redirect(w, r, "/", http.StatusSeeOther)
		return
	}
	http.Redirect(w, r, "/applications/"+appID.String(), http.StatusSeeOther) //nolint:gosec // G710: appID is a parsed UUID
}

// appActions are the next steps for a state; every button says what it does.
func appActions(d views.AppDetailData, st application.State) []views.AppAction {
	base := "/applications/" + d.AppID
	var out []views.AppAction
	switch {
	case d.ApprovalAsked:
		out = append(out, views.AppAction{Key: "apps.action.review", Icon: "check-circle", Href: "/?app=" + d.AppID, Variant: "primary"})
	case len(d.Questions) > 0:
		out = append(out, views.AppAction{Key: "apps.action.answer", Icon: "message", Href: base + "#questions", Variant: "primary"})
	}
	switch st {
	case application.NeedsInput:
		out = append(out, views.AppAction{Key: "apps.action.watch", Icon: "live", Href: base + "?tab=live"},
			views.AppAction{Key: "apps.action.park", Icon: "pause", Post: base + "/park"})
	case application.Queued, application.Running, application.Submitting:
		out = append(out, views.AppAction{Key: "apps.action.watch", Icon: "live", Href: base + "?tab=live", Variant: "primary"})
		if st != application.Submitting {
			out = append(out, views.AppAction{Key: "apps.action.park", Icon: "pause", Post: base + "/park"})
		}
	case application.Parked, application.Failed:
		v := "primary"
		if len(out) > 0 {
			v = ""
		}
		switch {
		case d.Attempted && d.JobID > 0: // never sent again by getafjob: the user checks and applies directly
			out = append(out, views.AppAction{Key: "apply.mark_applied", Icon: "check",
				Post: "/jobs/" + strconv.FormatInt(d.JobID, 10) + "/apply-external", Variant: v})
		case d.ApplyMode == "form" && !d.Attempted:
			out = append(out, views.AppAction{Key: "apps.action.retry", Icon: "refresh", Post: base + "/retry", Variant: v})
		}
		if d.ExternalURL != "" {
			out = append(out, views.AppAction{Key: "apps.action.open_external", Icon: "external", Href: d.ExternalURL, New: true})
		}
	case application.SubmitUnknown:
		out = append(out,
			views.AppAction{Key: "apps.action.sent", Icon: "check", Post: base + "/reconcile", Value: "sent", Variant: "primary"},
			views.AppAction{Key: "apps.action.not_sent", Icon: "x", Post: base + "/reconcile", Value: "not_sent"})
		if d.ConfirmationURL != "" || d.BeforeSubmitURL != "" {
			out = append(out, views.AppAction{Key: "apps.action.evidence", Icon: "eye", Href: base + "?tab=evidence", Variant: "ghost"})
		}
	case application.Matched, application.Discovered:
		switch {
		case d.JobID > 0 && d.ApplyMode == "form":
			out = append(out, views.AppAction{Key: "apps.action.apply", Icon: "send", Href: "/jobs/" + strconv.FormatInt(d.JobID, 10) + "/apply", Variant: "primary"})
		case d.ExternalURL != "": // the user applies on the employer's site
			out = append(out, views.AppAction{Key: "apps.action.open_external", Icon: "external", Href: d.ExternalURL, New: true, Variant: "primary"})
		}
	case application.Submitted, application.Confirmed, application.Interview, application.Offer:
		out = append(out, views.AppAction{Key: "apps.action.notes", Icon: "edit", Href: base + "?tab=notes"})
	default: // closed: nothing to do
	}
	return out
}
