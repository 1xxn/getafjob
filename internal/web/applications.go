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
	"time"

	"github.com/google/uuid"

	"github.com/1xxn/getafjob/internal/answers"
	"github.com/1xxn/getafjob/internal/application"
	runnerv1 "github.com/1xxn/getafjob/internal/gen/proto/runner/v1"
	"github.com/1xxn/getafjob/internal/identity"
	"github.com/1xxn/getafjob/internal/platform/applymode"
	"github.com/1xxn/getafjob/internal/platform/blob"
	"github.com/1xxn/getafjob/internal/tracking"
	"github.com/1xxn/getafjob/internal/web/views"
)

// Screenshots reads sealed run screenshots per user.
type Screenshots interface {
	Get(ctx context.Context, userID uuid.UUID, key string) ([]byte, error)
}

// FoundAnswers lists the values the server found for the questions of an application, with what each rests on.
type FoundAnswers interface {
	List(ctx context.Context, userID, appID uuid.UUID) ([]answers.Resolution, error)
}

// appsPageSize bounds one page of the application list.
const appsPageSize = 50

// oldPhases are the filters of the earlier list.
var oldPhases = map[string]string{"planned": phaseWorking, "in_progress": phaseWorking}

type appsQuery struct {
	Query, Phase string
	Page         int
}

func parseAppsQuery(v url.Values) appsQuery {
	q := appsQuery{Query: strings.TrimSpace(v.Get("q")), Phase: cmp.Or(oldPhases[v.Get("phase")], v.Get("phase"))}
	if len(q.Query) > 200 {
		q.Query = q.Query[:200]
	}
	if !slices.Contains(phases, q.Phase) {
		q.Phase = ""
	}
	if n, err := strconv.Atoi(v.Get("page")); err == nil && n > 1 && n <= 1000 {
		q.Page = n
	}
	return q
}

func (q appsQuery) url() string {
	v := url.Values{}
	if q.Query != "" {
		v.Set("q", q.Query)
	}
	if q.Phase != "" {
		v.Set("phase", q.Phase)
	}
	if q.Page > 1 {
		v.Set("page", strconv.Itoa(q.Page))
	}
	if len(v) == 0 {
		return "/applications"
	}
	return "/applications?" + v.Encode()
}

// applicationsPage lists all applications by phase, what needs the user first.
func (s *Server) applicationsPage(w http.ResponseWriter, r *http.Request, u *identity.User) {
	if u == nil {
		http.Redirect(w, r, "/login", http.StatusSeeOther)
		return
	}
	q := parseAppsQuery(r.URL.Query())
	d := views.AppsData{Name: u.DisplayName, Query: q.Query, Phase: q.Phase, Self: q.url()}
	if s.Apps != nil {
		apps, _, err := s.appRows(r.Context(), u)
		if err != nil {
			s.failed(w, r, u, err)
			return
		}
		listApps(&d, q, apps)
	}
	if partial(r) {
		s.render(w, r, http.StatusOK, views.AppsList(d))
		return
	}
	s.render(w, r, http.StatusOK, views.AppsPage(d))
}

// appRows are the user's applications as list rows, and the jobs they only saved.
func (s *Server) appRows(ctx context.Context, u *identity.User) (rows []views.AppRow, saved []int64, err error) {
	apps, reasons, err := s.Apps.List(ctx, u.ID)
	if err != nil {
		return nil, nil, err
	}
	queue, err := s.Apps.QueueItems(ctx, u.ID)
	if err != nil {
		return nil, nil, err
	}
	order, held := map[uuid.UUID]int{}, map[uuid.UUID]bool{}
	for i, x := range queue {
		order[x.ID], held[x.ID] = i, x.Paused
	}
	for _, a := range apps {
		st := stand{State: a.State, Reason: reasons[a.ID], RetryAt: a.RetryAt, Paused: held[a.ID],
			Review: a.ApprovalAskedAt != nil && a.ApprovedAt == nil && (a.State == application.NeedsInput || a.State == application.Parked)}
		phase, key, tone := st.status()
		if phase == "" {
			saved = append(saved, a.JobID)
			continue
		}
		rows = append(rows, views.AppRow{ID: a.ID.String(), JobID: a.JobID, Title: a.Title, Company: a.Company, Phase: phase, Status: st.words(ctx), Tone: tone,
			Live: key == "running" || key == "submitting", Order: order[a.ID], Planned: a.State == application.Queued, Held: key == "held",
			Moves: movesFrom(a.State), Updated: a.UpdatedAt})
	}
	return rows, saved, nil
}

// listApps filters by search and phase, counts the phases after the search and cuts one page.
func listApps(d *views.AppsData, q appsQuery, apps []views.AppRow) {
	d.Any = len(apps) > 0
	needle := strings.ToLower(q.Query)
	counts, all := map[string]int{}, 0
	var rows []views.AppRow
	for _, a := range apps {
		if needle != "" && !strings.Contains(strings.ToLower(a.Title+" "+a.Company), needle) {
			continue
		}
		all++
		counts[a.Phase]++
		if q.Phase == "" || q.Phase == a.Phase {
			rows = append(rows, a)
		}
	}
	// What needs the user comes first, then the newest change; planned ones in the order they start.
	slices.SortStableFunc(rows, func(x, y views.AppRow) int {
		if q.Phase == "" && (x.Phase == phaseNeeds) != (y.Phase == phaseNeeds) {
			return map[bool]int{true: -1, false: 1}[x.Phase == phaseNeeds]
		}
		if x.Planned && y.Planned {
			return cmp.Compare(x.Order, y.Order)
		}
		return y.Updated.Compare(x.Updated)
	})
	d.Phases = append(d.Phases, views.AppPhase{Href: appsQuery{Query: q.Query}.url(), Count: all, Active: q.Phase == ""})
	for _, p := range phases {
		if p == phaseUnfinished && counts[p] == 0 && q.Phase != p {
			continue // shown only when something could not be completed
		}
		d.Phases = append(d.Phases, views.AppPhase{Key: p, Href: appsQuery{Query: q.Query, Phase: p}.url(), Count: counts[p], Active: p == q.Phase})
	}
	page := max(q.Page, 1)
	start := min((page-1)*appsPageSize, len(rows))
	end := min(start+appsPageSize, len(rows))
	d.Rows = rows[start:end]
	if page > 1 {
		d.PrevURL = appsQuery{Query: q.Query, Phase: q.Phase, Page: page - 1}.url()
	}
	if end < len(rows) {
		d.NextURL = appsQuery{Query: q.Query, Phase: q.Phase, Page: page + 1}.url()
	}
}

// appID reads the application of a route; ok is false when the answer is written already.
func (s *Server) appID(w http.ResponseWriter, r *http.Request, u *identity.User) (uuid.UUID, bool) {
	if u == nil {
		http.Redirect(w, r, "/login", http.StatusSeeOther)
		return uuid.Nil, false
	}
	id, err := uuid.Parse(r.PathValue("id"))
	if err != nil || s.Apps == nil {
		s.notFound(w, r, u)
		return uuid.Nil, false
	}
	return id, true
}

// applicationPage shows one application: where it stands, what it needs, what was sent and from where, the proof,
// notes and its history.
func (s *Server) applicationPage(w http.ResponseWriter, r *http.Request, u *identity.User) {
	id, ok := s.appID(w, r, u)
	if !ok {
		return
	}
	d, err := s.appDetail(r.Context(), u, id)
	if err != nil {
		s.appFailed(w, r, u, err)
		return
	}
	if partial(r) {
		s.render(w, r, http.StatusOK, views.AppBody(d))
		return
	}
	s.render(w, r, http.StatusOK, views.AppPage(d))
}

func (s *Server) appFailed(w http.ResponseWriter, r *http.Request, u *identity.User, err error) {
	if errors.Is(err, application.ErrNotFound) {
		s.notFound(w, r, u)
		return
	}
	s.failed(w, r, u, err)
}

func (s *Server) appDetail(ctx context.Context, u *identity.User, id uuid.UUID) (views.AppDetail, error) {
	app, err := s.Apps.Get(ctx, u.ID, id)
	if err != nil {
		return views.AppDetail{}, err
	}
	reason, err := s.Apps.ParkReason(ctx, u.ID, id)
	if err != nil {
		return views.AppDetail{}, err
	}
	st := stand{State: app.State, Reason: reason, RetryAt: app.RetryAt, Review: app.AwaitingApproval()}
	d := views.AppDetail{Name: u.DisplayName, ID: id.String(), JobID: app.JobID, State: string(app.State), Status: st.words(ctx),
		Why: st.why(ctx), Watchable: liveStates[app.State], Attempted: app.Attempted, Moves: movesFrom(app.State)}
	d.Phase, d.Key, d.Tone = st.status()
	if d.Phase == "" {
		d.Key, d.Status = "saved", T(ctx, "apps.is.saved")
	}
	for _, re := range app.ApprovalReasons {
		if st.Review && re != application.ReasonLevel { // that the user checks each one needs no explanation
			d.Reasons = append(d.Reasons, T(ctx, "rule.reason."+string(re)))
		}
	}
	if s.Jobs != nil {
		if j, err := s.Jobs.Detail(ctx, u.ID, app.JobID); err == nil {
			d.Title, d.Company, d.Location = j.Title, j.Company, j.Location
			d.ApplyURL, d.Mail = webLink(cmp.Or(j.ApplyURL, j.URL)), applymode.Of(j.URL, j.ApplyURL) == applymode.Email
			d.CanRetry = applymode.Of(j.URL, j.ApplyURL) == applymode.Form && !app.Attempted
			if st.Review {
				d.CV = s.cvChoice(ctx, u.ID, j)
			}
		}
	}
	if d.Phase == phaseNeeds {
		if d.Needs, err = s.needs(ctx, u, id); err != nil {
			return d, err
		}
	}
	if err := s.appProof(ctx, u, id, &d); err != nil {
		return d, err
	}
	if st.Review {
		s.reviewEdits(ctx, u, &d)
	}
	if n, err := s.Apps.GetNotes(ctx, u.ID, id); err == nil {
		d.Notes = views.AppNotes{Text: n.Notes, Salary: n.SalaryDiscussed}
		if n.InterviewAt != nil {
			d.InterviewAt = *n.InterviewAt
			d.Notes.Interview = n.InterviewAt.In(views.Zone(ctx)).Format("2006-01-02T15:04")
		}
		if n.FollowUpAt != nil {
			d.Notes.FollowUp = n.FollowUpAt.Format(time.DateOnly)
		}
	}
	if s.Tracking != nil {
		if sugs, err := s.Tracking.SuggestionsForApplication(ctx, u.ID, id); err == nil {
			for _, sg := range sugs {
				if sg.Status == tracking.SuggestionPending {
					d.Suggestion = &views.Suggestion{ID: sg.ID.String(), State: sg.SuggestedState, From: sg.MessageFrom, Subject: sg.MessageSubject}
					break
				}
			}
		}
	}
	return d, nil
}

// appProof fills what was entered with where it came from, the screenshots and the history.
func (s *Server) appProof(ctx context.Context, u *identity.User, id uuid.UUID, d *views.AppDetail) error {
	ev, err := s.Apps.Evidence(ctx, u.ID, id)
	if err != nil {
		return err
	}
	found := map[string]answers.Method{}
	if s.Found != nil && slices.ContainsFunc(ev.Fields, func(f application.EvidenceField) bool {
		return strings.HasPrefix(f.Source, application.ResolvedSource)
	}) {
		list, err := s.Found.List(ctx, u.ID, id)
		if err != nil {
			return err
		}
		for _, a := range list {
			found[application.ResolvedSource+a.ID.String()] = a.Answer.Method
		}
	}
	shot := func(id int64) string {
		if id <= 0 {
			return ""
		}
		return "/applications/" + d.ID + "/screenshots/" + strconv.FormatInt(id, 10)
	}
	for _, f := range ev.Fields {
		d.Fields = append(d.Fields, views.SentField{Label: f.Label, Value: f.Value, Source: f.Source, Kind: f.Kind, From: sourceKey(f.Source, found[f.Source])})
	}
	d.BeforeShot, d.AfterShot, d.ConfirmationURL = shot(ev.BeforeSubmitCheckpointID), shot(ev.ConfirmationCheckpointID), webLink(ev.ConfirmationURL)
	d.Confirmed = ev.Confirmed || d.State == string(application.Confirmed)
	for _, t := range ev.Timeline {
		if t.Kind != "event" {
			if t.CheckpointID > 0 {
				d.History = append(d.History, views.HistoryRow{At: t.At, Text: T(ctx, "apps.history.shot", "page", max(t.Page, 1)), Shot: shot(t.CheckpointID)})
			}
			continue
		}
		if d.SentAt.IsZero() && (t.ToState == application.Submitted || t.ToState == application.Confirmed) {
			d.SentAt = t.At
		}
		if t.ToState != "" && t.ToState != t.FromState {
			d.History = append(d.History, views.HistoryRow{At: t.At, Text: T(ctx, "apps.history."+string(t.ToState))})
		}
	}
	return nil
}

// sourceKey names where an entered value came from; the raw source stays internal.
func sourceKey(source string, found answers.Method) string {
	kind, _ := splitSource(source)
	switch kind {
	case "resolved":
		return "apps.from." + map[answers.Method]string{answers.MethodConsent: "consent", answers.MethodBank: "answer",
			answers.MethodAI: "written", answers.MethodDerived: "derived", "": "derived"}[found]
	case "profile", "answer", "document", "input":
		return "apps.from." + kind
	case "textblock":
		return "apps.from.answer"
	}
	return "apps.from.input"
}

// appDo runs one step of the user on an application and returns to where the form came from; done and failed are the
// messages. An application that moved on meanwhile is not an error.
func (s *Server) appDo(do func(r *http.Request, u *identity.User, id uuid.UUID) error, done string) func(http.ResponseWriter, *http.Request, *identity.User) {
	return func(w http.ResponseWriter, r *http.Request, u *identity.User) {
		id, ok := s.appID(w, r, u)
		if !ok {
			return
		}
		key := done
		switch err := do(r, u, id); {
		case errors.Is(err, application.ErrAlreadySubmitted):
			key = "flash.apps.attempted_failed"
		case errors.Is(err, application.ErrTransition), errors.Is(err, application.ErrConflict):
			key = "flash.apps.moved_on_failed"
		case errors.Is(err, application.ErrNotFound):
			s.notFound(w, r, u)
			return
		case err != nil:
			s.failed(w, r, u, err)
			return
		}
		s.flash(w, key)
		http.Redirect(w, r, localBack(cmp.Or(r.PostFormValue("back"), "/applications/"+id.String())), http.StatusSeeOther) //nolint:gosec // localBack keeps only paths on this site
	}
}

// appSend is the user's yes to a filled in application.
func (s *Server) appSend(r *http.Request, u *identity.User, id uuid.UUID) error {
	st, err := s.Apps.Approve(r.Context(), u.ID, id)
	if err != nil || st != application.NeedsInput {
		return err
	}
	_, err = s.Apps.Resume(r.Context(), u.ID, id)
	return err
}

// appResume opens the page again after the user missed their turn.
func (s *Server) appResume(r *http.Request, u *identity.User, id uuid.UUID) error {
	_, err := s.Apps.Resume(r.Context(), u.ID, id)
	return err
}

// appRetry tries a stopped application again by the user's decision.
func (s *Server) appRetry(r *http.Request, u *identity.User, id uuid.UUID) error {
	_, err := s.Apps.Retry(r.Context(), u.ID, id)
	return err
}

// appRelease lets a planned application start that an earlier version held back.
func (s *Server) appRelease(r *http.Request, u *identity.User, id uuid.UUID) error {
	_, err := s.Apps.PauseQueued(r.Context(), u.ID, id, false)
	return err
}

// appStop stops the work on an application; the user may start it again.
func (s *Server) appStop(r *http.Request, u *identity.User, id uuid.UUID) error {
	return s.stopRun(r.Context(), u, id)
}

func (s *Server) stopRun(ctx context.Context, u *identity.User, id uuid.UUID) error {
	_, err := s.Apps.Fire(ctx, u.ID, id, application.EvPark, application.ActorUser, map[string]any{"reason": "parked by user"})
	s.endSession(id)
	return err
}

// endSession tells a run that holds a browser for the application to stop.
func (s *Server) endSession(id uuid.UUID) {
	if sess, ok := s.session(id); ok {
		select {
		case sess.Input <- &runnerv1.HandoffEvent{Msg: &runnerv1.HandoffEvent_Park{Park: true}}:
		default:
		}
	}
}

// appSkip drops an application before it is sent.
func (s *Server) appSkip(r *http.Request, u *identity.User, id uuid.UUID) error {
	_, err := s.Apps.Fire(r.Context(), u.ID, id, application.EvSkip, application.ActorUser, map[string]any{"reason": "not applying"})
	s.endSession(id)
	return err
}

// appReconcile records what the user knows about a submit whose result was not visible (ADR 0014).
func (s *Server) appReconcile(r *http.Request, u *identity.User, id uuid.UUID) error {
	ev := application.EvReconciled
	if r.PostFormValue("sent") == "no" {
		ev = application.EvNotSent
	}
	_, err := s.Apps.Fire(r.Context(), u.ID, id, ev, application.ActorUser, map[string]any{"reason": "decided by user"})
	return err
}

// appMove records what came back from the employer; the state machine refuses what does not fit.
func (s *Server) appMove(r *http.Request, u *identity.User, id uuid.UUID) error {
	i := slices.IndexFunc(moves, func(m struct {
		Key string
		Ev  application.Event
	}) bool {
		return m.Key == r.PostFormValue("to")
	})
	if i < 0 {
		return application.ErrTransition
	}
	_, err := s.Apps.Fire(r.Context(), u.ID, id, moves[i].Ev, application.ActorUser, map[string]any{"source": "list"})
	return err
}

// appSuggestion takes or drops the status a mail suggests.
func (s *Server) appSuggestion(r *http.Request, u *identity.User, _ uuid.UUID) error {
	sug, err := uuid.Parse(r.PathValue("suggestion"))
	if err != nil || s.Tracking == nil {
		return application.ErrNotFound
	}
	if r.PostFormValue("take") == "1" {
		return s.Tracking.AcceptSuggestion(r.Context(), u.ID, sug)
	}
	return s.Tracking.DismissSuggestion(r.Context(), u.ID, sug)
}

// appNotes saves the user's private notes and dates.
func (s *Server) appNotes(r *http.Request, u *identity.User, id uuid.UUID) error {
	v := func(name string) string { return strings.TrimSpace(r.PostFormValue(name)) }
	var interview, followUp *time.Time
	// datetime-local carries no zone: the user means the instance's local time.
	if t, err := time.ParseInLocation("2006-01-02T15:04", v("interview"), views.Zone(r.Context())); err == nil {
		interview = &t
	}
	if t, err := time.Parse(time.DateOnly, v("follow_up")); err == nil {
		followUp = &t
	}
	return s.Apps.SaveNotes(r.Context(), u.ID, id, v("notes"), v("salary"), interview, followUp)
}

// appCalendar hands out the interview as a calendar entry.
func (s *Server) appCalendar(w http.ResponseWriter, r *http.Request, u *identity.User) {
	id, ok := s.appID(w, r, u)
	if !ok {
		return
	}
	d, err := s.appDetail(r.Context(), u, id)
	if err != nil {
		s.appFailed(w, r, u, err)
		return
	}
	if d.InterviewAt.IsZero() {
		s.notFound(w, r, u)
		return
	}
	w.Header().Set("Content-Type", "text/calendar; charset=utf-8")
	w.Header().Set("Content-Disposition", `attachment; filename="interview.ics"`)
	_, _ = w.Write([]byte(interviewICS(d.ID, d.Title+", "+d.Company, d.InterviewAt, time.Now())))
}

// interviewICS writes one VEVENT of an hour (RFC 5545).
func interviewICS(id, what string, at, now time.Time) string {
	const f = "20060102T150405Z"
	lines := []string{"BEGIN:VCALENDAR", "VERSION:2.0", "PRODID:-//getafjob//applications//EN", "BEGIN:VEVENT",
		"UID:" + id + "@getafjob", "DTSTAMP:" + now.UTC().Format(f), "DTSTART:" + at.UTC().Format(f),
		"DURATION:PT1H", "SUMMARY:" + icsText("Interview: "+what), "END:VEVENT", "END:VCALENDAR"}
	return strings.Join(lines, "\r\n") + "\r\n"
}

// icsText escapes a text value: backslash, semicolon, comma and line breaks.
func icsText(s string) string {
	return strings.NewReplacer(`\`, `\\`, ";", `\;`, ",", `\,`, "\r\n", `\n`, "\n", `\n`, "\r", `\n`).Replace(s)
}

// applicationAdd records an application the user sent themselves, found by the link of its posting.
func (s *Server) applicationAdd(w http.ResponseWriter, r *http.Request, u *identity.User) {
	if u == nil {
		http.Redirect(w, r, "/login", http.StatusSeeOther)
		return
	}
	if s.Discovery == nil || s.Apps == nil {
		s.failed(w, r, u, errors.New("service unavailable"))
		return
	}
	key := "flash.apps.added"
	imp, err := s.Discovery.ImportJob(r.Context(), u.ID, strings.TrimSpace(r.PostFormValue("url")))
	if err != nil {
		s.Logger.InfoContext(r.Context(), "application by link not added", "err", err)
		key = "flash.apps.link_failed"
	} else if _, err := s.Apps.ApplyExternal(r.Context(), u.ID, imp.JobID); errors.Is(err, application.ErrTransition) {
		key = "flash.apps.moved_on_failed"
	} else if err != nil {
		s.failed(w, r, u, err)
		return
	}
	s.flash(w, key)
	http.Redirect(w, r, "/applications", http.StatusSeeOther)
}

// applicationScreenshot serves a decrypted checkpoint screenshot belonging to an application of the signed-in user.
func (s *Server) applicationScreenshot(w http.ResponseWriter, r *http.Request, u *identity.User) {
	appID, ok := s.appID(w, r, u)
	if !ok {
		return
	}
	cpID, err := strconv.ParseInt(r.PathValue("checkpoint"), 10, 64)
	if err != nil || cpID <= 0 || s.Shots == nil {
		s.notFound(w, r, u)
		return
	}
	key, err := s.Apps.CheckpointScreenshot(r.Context(), u.ID, appID, cpID)
	if err != nil {
		s.appFailed(w, r, u, err)
		return
	}
	png, err := s.Shots.Get(r.Context(), u.ID, key)
	if err != nil {
		if errors.Is(err, blob.ErrNotFound) {
			s.notFound(w, r, u)
			return
		}
		s.failed(w, r, u, err)
		return
	}
	h := w.Header()
	h.Set("Content-Type", "image/png")
	h.Set("Content-Length", strconv.Itoa(len(png)))
	h.Set("Content-Security-Policy", "sandbox; default-src 'none'")
	_, _ = w.Write(png) //nolint:gosec // G705: PNG screenshot verified at upload, served as image/png under a sandbox CSP
}
