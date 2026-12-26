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
	"github.com/1xxn/getafjob/internal/matching"
	"github.com/1xxn/getafjob/internal/platform/applymode"
	"github.com/1xxn/getafjob/internal/platform/blob"
	"github.com/1xxn/getafjob/internal/web/views"
	"github.com/1xxn/getafjob/internal/web/views/ui"
)

// Screenshots reads sealed run screenshots per user.
type Screenshots interface {
	Get(ctx context.Context, userID uuid.UUID, key string) ([]byte, error)
}

// FoundAnswers lists the values the server found for the questions of an application, with what each rests on.
type FoundAnswers interface {
	List(ctx context.Context, userID, appID uuid.UUID) ([]answers.Resolution, error)
}

// The list shows the first rows of each part, and one part in full on its own address.
const appsPageSize = 50

var groupShown = map[string]int{groupYou: 30, groupTalk: 10, groupHand: 5, groupWork: 5, groupWaiting: 10, groupOver: 5}

// oldPhases are the filters of the earlier list.
var oldPhases = map[string]string{"needs_you": groupYou, "sent": groupWaiting, "interview": groupYou, "offer": groupYou, "unfinished": groupHand, "closed": groupOver}

type appsQuery struct {
	Query, Group string
	Page         int
}

func parseAppsQuery(v url.Values) appsQuery {
	q := appsQuery{Query: strings.TrimSpace(v.Get("q")), Group: cmp.Or(v.Get("group"), oldPhases[v.Get("phase")])}
	if len(q.Query) > 200 {
		q.Query = strings.ToValidUTF8(q.Query[:200], "")
	}
	if !slices.Contains(groups, q.Group) {
		q.Group = ""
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
	if q.Group != "" {
		v.Set("group", q.Group)
	}
	if q.Page > 1 {
		v.Set("page", strconv.Itoa(q.Page))
	}
	if len(v) == 0 {
		return "/applications"
	}
	return "/applications?" + v.Encode()
}

// applicationsPage lists all applications: what waits for the user, what the company has and what is over.
func (s *Server) applicationsPage(w http.ResponseWriter, r *http.Request, u *identity.User) {
	s.renderApplications(w, r, u, http.StatusOK, "")
}

func (s *Server) renderApplications(w http.ResponseWriter, r *http.Request, u *identity.User, status int, problem string) {
	if u == nil {
		http.Redirect(w, r, "/login", http.StatusSeeOther)
		return
	}
	q := parseAppsQuery(r.URL.Query())
	d := views.AppsData{Name: u.DisplayName, Query: q.Query, Group: q.Group, Self: q.url(), CanAdd: s.Discovery != nil && s.Apps != nil, AddError: problem}
	if s.Apps != nil {
		apps, _, err := s.Apps.List(r.Context(), u.ID)
		if err == nil {
			d.Mails, err = s.openMails(r.Context(), u, apps)
		}
		if err != nil {
			s.failed(w, r, u, err)
			return
		}
		rows, err := s.appRows(r.Context(), u)
		if err != nil {
			s.failed(w, r, u, err)
			return
		}
		if s.Foresight != nil && len(rows) > 0 {
			rows = append(rows, s.handRows(r.Context(), u)...)
		}
		listApps(r.Context(), &d, q, rows)
		d.Headline, d.Lead = appsHeadline(r.Context(), rows, len(d.Mails))
	}
	if partial(r) {
		s.render(w, r, status, views.AppsList(d))
		return
	}
	s.render(w, r, status, views.AppsPage(d))
}

// handShown is how many jobs that only people may apply to are proposed.
const handShown = 3

// handRows are very good fits whose site only lets people in; the page of the job makes everything ready to copy.
func (s *Server) handRows(ctx context.Context, u *identity.User) []listedApp {
	list, err := s.Foresight.ByHand(ctx, u.ID, handShown)
	if err != nil {
		s.Logger.WarnContext(ctx, "jobs to apply to by hand", "err", err)
		return nil
	}
	var out []listedApp
	for _, c := range list {
		out = append(out, listedApp{Group: groupHand, AppRow: views.AppRow{JobID: c.JobID, Title: c.Title, Company: c.Company, Key: "by_hand", Text: T(ctx, "apps.hand_fit"),
			Href: "/jobs/" + strconv.FormatInt(c.JobID, 10)}})
	}
	return out
}

// listedApp is an application with its place in the list.
type listedApp struct {
	views.AppRow
	Group string
	State application.State
	Order int // of planned ones
}

// waits reports a planned application whose turn has not come.
func (a listedApp) waits() bool {
	return a.State == application.Queued && a.Key != "sending" && a.Key != "waits_device"
}

// appRows are the user's applications as list rows; jobs they only saved are left out.
func (s *Server) appRows(ctx context.Context, u *identity.User) ([]listedApp, error) {
	apps, reasons, err := s.Apps.List(ctx, u.ID)
	if err != nil {
		return nil, err
	}
	queue, err := s.Apps.QueueItems(ctx, u.ID)
	if err != nil {
		return nil, err
	}
	waits := s.deviceWaits(ctx, u, queue)
	order, held := map[uuid.UUID]int{}, map[uuid.UUID]bool{}
	for i, x := range queue {
		order[x.ID], held[x.ID] = i, x.Paused
	}
	var rows []listedApp
	for _, a := range apps {
		st := standOf(a, reasons[a.ID], held[a.ID])
		st.Device = waits.Apps[a.ID]
		group, key := st.status()
		if group == "" {
			continue
		}
		rows = append(rows, listedApp{Group: group, State: a.State, Order: order[a.ID], AppRow: views.AppRow{ID: a.ID.String(), JobID: a.JobID, Title: a.Title, Company: a.Company,
			Key: key, Text: st.words(ctx), Good: a.State == application.Interview || a.State == application.Offer, At: a.UpdatedAt}})
	}
	return rows, nil
}

// appsHeadline counts what matters in one sentence; mails wait for a word as well.
func appsHeadline(ctx context.Context, rows []listedApp, mails int) (title, lead string) {
	var sent, invited, declined int
	you := mails
	for _, a := range rows {
		if a.State.Sent() {
			sent++
		}
		switch a.State {
		case application.Interview, application.Offer:
			invited++
		case application.Rejected:
			declined++
		default:
		}
		if a.Group == groupYou {
			you++
		}
	}
	switch {
	case sent == 0:
		title = T(ctx, "apps.head.none")
	case invited == 0 && declined == 0:
		title = T(ctx, "apps.head.sent", "n", sent)
	default:
		title = T(ctx, "apps.head.all", "n", sent, "invited", invited, "declined", declined)
	}
	if you > 0 {
		return title, T(ctx, "apps.lead.you", "n", you)
	}
	return title, T(ctx, "apps.lead.none")
}

// listApps filters by search and puts the rows into their parts; planned ones show only when they are searched for.
func listApps(ctx context.Context, d *views.AppsData, q appsQuery, apps []listedApp) {
	d.Any = len(apps) > 0
	needle := strings.ToLower(q.Query)
	parts := map[string][]listedApp{}
	for _, a := range apps {
		if needle != "" && !strings.Contains(strings.ToLower(a.Title+" "+a.Company), needle) {
			continue
		}
		if a.waits() && needle == "" && q.Group != groupWork {
			d.Planned++
			continue
		}
		parts[a.Group] = append(parts[a.Group], a)
	}
	for _, g := range groups {
		rows := parts[g]
		planned := g == groupWork && d.Planned > 0 // these have a line of their own there
		if len(rows) == 0 && !planned || q.Group != "" && q.Group != g {
			continue
		}
		// The newest change first; planned ones after it, in the order they start.
		slices.SortStableFunc(rows, func(x, y listedApp) int {
			switch {
			case x.waits() && y.waits():
				return cmp.Compare(x.Order, y.Order)
			case x.waits():
				return 1
			case y.waits():
				return -1
			}
			return y.At.Compare(x.At)
		})
		part := views.AppGroup{Key: g, Count: len(rows)}
		start, end := 0, min(len(rows), groupShown[g])
		if q.Group == g {
			page := min(max(q.Page, 1), max((len(rows)+appsPageSize-1)/appsPageSize, 1))
			start = min((page-1)*appsPageSize, len(rows))
			end = min(start+appsPageSize, len(rows))
			pages := (len(rows) + appsPageSize - 1) / appsPageSize
			d.Pager = ui.PagerProps{Label: T(ctx, "apps.pages"), Prev: T(ctx, "jobs.prev"), Next: T(ctx, "jobs.next"), Go: T(ctx, "jobs.show"), Page: page, Pages: pages,
				Href:   func(n int) string { return appsQuery{Query: q.Query, Group: g, Page: n}.url() },
				PageOf: func(n int) string { return T(ctx, "word.page_of", "page", n, "pages", pages) }}
		} else if end < len(rows) {
			part.All = appsQuery{Query: q.Query, Group: g}.url()
		}
		for _, a := range rows[start:end] {
			part.Rows = append(part.Rows, a.AppRow)
		}
		d.Groups = append(d.Groups, part)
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
	d := views.AppDetail{Name: u.DisplayName, ID: id.String(), JobID: app.JobID, State: string(app.State),
		Watchable: liveStates[app.State] && app.State != application.Queued && !s.atHome(app.ID), Moves: movesFrom(app.State)}
	st := stand{State: app.State, Reason: reason, RetryAt: app.RetryAt, Review: app.AwaitingApproval(), Approved: app.Approved != nil,
		NoPlace: app.State == application.Queued && app.PlaceAt == nil}
	var queue []application.QueueItem
	if app.State == application.Queued {
		if queue, err = s.Apps.QueueItems(ctx, u.ID); err != nil {
			return d, err
		}
		waits := s.deviceWaits(ctx, u, queue)
		st.Device, d.DeviceUntil = waits.Apps[id], waits.Until
	}
	d.NoDevice = st.stop() == application.StopDevice && app.State == application.Parked
	if n, err := s.Apps.GetNotes(ctx, u.ID, id); err == nil {
		d.Notes = views.AppNotes{Text: n.Notes, Salary: n.SalaryDiscussed}
		if st.Interview = n.InterviewAt; n.InterviewAt != nil {
			d.InterviewAt = *n.InterviewAt
			d.Notes.Interview = n.InterviewAt.In(views.Zone(ctx)).Format("2006-01-02T15:04")
		}
	}
	d.Out = app.State.Sent()
	group, key := st.status()
	if d.Key = key; group == "" {
		d.Key = "saved"
	}
	for _, re := range app.ApprovalReasons {
		if st.Review && re != application.ReasonLevel { // that the user checks each one needs no explanation
			d.Reasons = append(d.Reasons, T(ctx, "rule.reason."+string(re)))
		}
	}
	job, err := s.appJob(ctx, u, app, &d)
	if err != nil {
		return d, err
	}
	if group == groupYou {
		if d.Needs, err = s.needs(ctx, u, id); err != nil {
			return d, err
		}
		if key == "waiting" && len(d.Needs.Questions) > 0 && len(d.Needs.Checks) == 0 {
			d.Key = "answers" // the page is open, but all it wants is an answer in words
		}
	}
	if key == "account" {
		set, err := s.settings(ctx, u)
		if err != nil {
			return d, err
		}
		d.AccountsOn = set.Accounts
	}
	if err := s.appProof(ctx, u, id, &d); err != nil {
		return d, err
	}
	if app.State == application.Queued {
		s.appPlanned(ctx, u, app, queue, &d)
	}
	if changeable(app) {
		s.reviewEdits(ctx, u, &d)
	}
	if err := s.appMail(ctx, u, id, app.State, &d); err != nil {
		return d, err
	}
	s.appPapers(ctx, u, app, &d)
	s.appWords(ctx, st, app, &d)
	switch {
	case group == groupHand:
		d.Kit, err = s.handKit(ctx, u, job, d.Letter)
	case job != nil && (app.State == application.Interview || app.State == application.Offer):
		d.Prep, err = s.prep(ctx, u, job.JobID)
	}
	return d, err
}

// appJob fills what the posting says; nil when the job is gone.
func (s *Server) appJob(ctx context.Context, u *identity.User, app application.App, d *views.AppDetail) (*matching.Detail, error) {
	if s.Jobs == nil {
		return nil, nil
	}
	j, err := s.Jobs.Detail(ctx, u.ID, app.JobID)
	if errors.Is(err, matching.ErrNotFound) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	d.Title, d.Company, d.Location = j.Title, j.Company, jobRow(ctx, j.Item, time.Now()).Place(ctx)
	d.ApplyURL = webLink(cmp.Or(j.ApplyURL, j.URL))
	d.CanAsk = s.Support.On() && !slices.Contains([]string{"saved", "planned", "running", "sending", "submitting"}, d.Key)
	d.CanRetry = applymode.Of(j.URL, j.ApplyURL) == applymode.Form && !app.Attempted && j.Open
	d.CV = s.cvChoice(ctx, u.ID, j)
	return &j, nil
}

// appPlanned shows what the company will get and when the agent starts.
func (s *Server) appPlanned(ctx context.Context, u *identity.User, app application.App, queue []application.QueueItem, d *views.AppDetail) {
	if s.Foresight != nil && len(d.Fields) == 0 {
		fields, err := s.Foresight.Preview(ctx, u.ID, app.JobID)
		if err != nil {
			s.Logger.WarnContext(ctx, "preview of an application", "err", err)
		}
		for _, f := range fields {
			d.Fields = append(d.Fields, sentField(f.Label, f.Value, f.Source, "", "", f.Basis, nil))
		}
	}
	for _, q := range queue {
		if q.ID == app.ID && q.StartAt != nil && q.StartAt.After(time.Now()) {
			d.StartsAt, d.CanStart = *q.StartAt, true
		}
	}
}

// appWords says where the application stands, what it is and what comes next.
func (s *Server) appWords(ctx context.Context, st stand, app application.App, d *views.AppDetail) {
	company := cmp.Or(d.Company, T(ctx, "app.the_company"))
	d.Headline = T(ctx, "app.head."+d.Key, "company", company)
	sent := ""
	if !d.SentAt.IsZero() {
		sent = T(ctx, "app.sent", "when", views.Since(ctx, d.SentAt))
	}
	d.Lead = strings.Join(nonEmpty(d.Title, d.Location, sent), ", ")
	why := st.why(ctx)
	switch d.Key {
	case "submitted", "confirmed":
		d.Next = T(ctx, "app.text."+d.Key)
	case "interview":
		switch {
		case st.Interview != nil:
			d.Next = T(ctx, "app.text.interview_at", "when", views.DateTime(ctx, *st.Interview))
		case len(d.Thread) == 0:
			d.Next = T(ctx, "app.text.interview")
		}
	case "planned":
		d.Next = T(ctx, "app.text.planned")
		if d.CanStart {
			d.Next = T(ctx, "app.text.planned_at", "when", startWords(ctx, d.StartsAt))
		}
	case "waits_device":
		d.Next = T(ctx, "app.text.waits_device")
		if !d.DeviceUntil.IsZero() {
			d.Next += " " + T(ctx, "app.text.waits_device_until", "when", startWords(ctx, d.DeviceUntil))
		}
	case "retry":
		d.Next = strings.TrimSpace(why + " " + T(ctx, "app.text.retry", "when", views.Clock(ctx, *app.RetryAt)))
	case "unfinished", "by_hand", "left_out":
		d.Next = strings.TrimSpace(why + " " + T(ctx, "app.text."+d.Key))
		if app.Attempted && d.Key == "unfinished" {
			d.Next = strings.TrimSpace(why + " " + T(ctx, "app.text.attempted"))
		}
	case "account":
		d.Next = T(ctx, "app.text.account")
		if d.AccountsOn {
			d.Next = T(ctx, "app.text.account_refused")
		}
	default:
		d.Next = T(ctx, "app.text."+d.Key)
	}
}

// appProof fills what was entered with where it came from, the screenshots and the history.
func (s *Server) appProof(ctx context.Context, u *identity.User, id uuid.UUID, d *views.AppDetail) error {
	ev, err := s.Apps.Evidence(ctx, u.ID, id)
	if err != nil {
		return err
	}
	found := map[string]answers.Resolution{}
	if s.Found != nil && slices.ContainsFunc(ev.Fields, func(f application.EvidenceField) bool {
		return strings.HasPrefix(f.Source, application.ResolvedSource)
	}) {
		list, err := s.Found.List(ctx, u.ID, id)
		if err != nil {
			return err
		}
		for _, a := range list {
			found[application.ResolvedSource+a.ID.String()] = a
		}
	}
	shot := func(id int64) string {
		if id <= 0 {
			return ""
		}
		return "/applications/" + d.ID + "/screenshots/" + strconv.FormatInt(id, 10)
	}
	for _, f := range ev.Fields {
		r := found[f.Source]
		d.Fields = append(d.Fields, sentField(f.Label, f.Value, f.Source, f.Kind, r.Answer.Method, r.Answer.Basis, r.Question.Options))
	}
	d.BeforeShot, d.AfterShot, d.ConfirmationURL = shot(ev.BeforeSubmitCheckpointID), shot(ev.ConfirmationCheckpointID), webLink(ev.ConfirmationURL)
	d.ConfirmationText = ev.ConfirmationText
	d.Confirmed = ev.Confirmed || d.State == string(application.Confirmed)
	for _, t := range ev.Timeline {
		if t.Kind != "event" {
			if t.CheckpointID > 0 {
				d.History = append(d.History, views.HistoryRow{At: t.At, Text: T(ctx, "app.history.shot", "page", max(t.Page, 1)), Shot: shot(t.CheckpointID)})
			}
			continue
		}
		if d.SentAt.IsZero() && (t.ToState == application.Submitted || t.ToState == application.Confirmed) {
			d.SentAt = t.At
		}
		if t.ToState != "" && t.ToState != t.FromState {
			d.History = append(d.History, views.HistoryRow{At: t.At, Text: T(ctx, "app.history."+string(t.ToState))})
		}
	}
	return nil
}

// sourceKey names where an entered value came from; the raw source stays internal.
func sourceKey(source string, found answers.Method) string {
	kind, _ := splitSource(source)
	switch kind {
	case "resolved":
		return "app.from." + map[answers.Method]string{answers.MethodConsent: "consent", answers.MethodBank: "answer",
			answers.MethodAI: "written", answers.MethodDerived: "derived", "": "derived"}[found]
	case "profile", "answer", "document", "input":
		return "app.from." + kind
	case "textblock":
		return "app.from.answer"
	}
	return "app.from.input"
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
		case errors.Is(err, errLetterLocked):
			key = "flash.apps.letter_locked_failed"
		case err != nil && mailProblem(err) != "":
			key = mailProblem(err)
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
	if err == nil && st == application.NeedsInput {
		_, err = s.Apps.Resume(r.Context(), u.ID, id)
	}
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

// appStart lets a planned application start now instead of at its time.
func (s *Server) appStart(r *http.Request, u *identity.User, id uuid.UUID) error {
	return s.Apps.StartNow(r.Context(), u.ID, id)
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

// appNotes saves the user's private notes and dates.
func (s *Server) appNotes(r *http.Request, u *identity.User, id uuid.UUID) error {
	v := func(name string) string { return strings.TrimSpace(r.PostFormValue(name)) }
	old, err := s.Apps.GetNotes(r.Context(), u.ID, id)
	if err != nil {
		return err
	}
	var interview *time.Time
	if t, err := localTime(r.Context(), v("interview")); err == nil {
		interview = &t
	}
	return s.Apps.SaveNotes(r.Context(), u.ID, id, v("notes"), v("salary"), interview, old.FollowUpAt)
}

// setInterview keeps when the interview is; the other notes stay.
func (s *Server) setInterview(ctx context.Context, u *identity.User, id uuid.UUID, at time.Time) error {
	n, err := s.Apps.GetNotes(ctx, u.ID, id)
	if err != nil {
		return err
	}
	return s.Apps.SaveNotes(ctx, u.ID, id, n.Notes, n.SalaryDiscussed, &at, n.FollowUpAt)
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
	if ics := s.calendar(r.Context(), u, id); ics != nil {
		_, _ = w.Write(ics) //nolint:gosec // G705: a calendar file to download, never a page
		return
	}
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
	imp, err := s.Discovery.ImportJob(r.Context(), u.ID, strings.TrimSpace(r.PostFormValue("url")))
	if err != nil {
		s.Logger.InfoContext(r.Context(), "application by link not added", "err", err)
		s.renderApplications(w, r, u, http.StatusUnprocessableEntity, T(r.Context(), importErrorKey(err)))
		return
	}
	id, err := s.Apps.ApplyExternal(r.Context(), u.ID, imp.JobID)
	switch {
	case errors.Is(err, application.ErrTransition):
		s.flash(w, "flash.apps.moved_on_failed")
		http.Redirect(w, r, "/applications", http.StatusSeeOther)
	case err != nil:
		s.failed(w, r, u, err)
	default:
		s.flash(w, "flash.apps.added")
		http.Redirect(w, r, "/applications/"+id.String(), http.StatusSeeOther) //nolint:gosec // an ID on this site
	}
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
