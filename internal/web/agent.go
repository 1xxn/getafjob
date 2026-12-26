package web

import (
	"cmp"
	"context"
	"errors"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/1xxn/getafjob/internal/preview"

	"github.com/google/uuid"

	"github.com/1xxn/getafjob/internal/application"
	"github.com/1xxn/getafjob/internal/identity"
	"github.com/1xxn/getafjob/internal/matching"
	"github.com/1xxn/getafjob/internal/notify"
	"github.com/1xxn/getafjob/internal/profile"
	"github.com/1xxn/getafjob/internal/web/views"
)

// The first page: one sentence about what happened, at most one thing for the user to do, what the agent works on,
// what comes next and what it did today.

const (
	agentNext = 4  // planned applications shown
	agentLog  = 12 // things that happened today
	agentLast = 5  // earlier ones, on a quiet day

	// strongFit and goodFit are how picky the agent is: the score a job needs.
	strongFit = 80
	goodFit   = 60
)

// home is the agent page. ?app= comes from notifications and earlier pages: the application's own page asks the same.
func (s *Server) home(w http.ResponseWriter, r *http.Request, u *identity.User) {
	if u == nil {
		http.Redirect(w, r, "/login", http.StatusSeeOther)
		return
	}
	if id, err := uuid.Parse(r.URL.Query().Get("app")); err == nil {
		http.Redirect(w, r, "/applications/"+id.String(), http.StatusSeeOther) //nolint:gosec // G710: a parsed UUID
		return
	}
	d, err := s.agent(r, u)
	if err != nil {
		s.failed(w, r, u, err)
		return
	}
	if partial(r) {
		s.render(w, r, http.StatusOK, views.AgentBody(d))
		return
	}
	s.render(w, r, http.StatusOK, views.AgentPage(d))
}

// oldInbox sends the earlier pages for questions, approvals and live runs to the agent or the application they name.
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

// scene is everything the agent page speaks about.
type scene struct {
	snap     profile.Snapshot
	settings application.Settings
	run      views.RunState
	apps     []application.PipelineApplication
	reasons  map[uuid.UUID]string
	perDay   map[time.Time]int
	queue    []application.QueueItem
	device   application.DeviceWait // which of them wait for the user's computer
	needs    views.Needs
	fits     matching.List // the best fitting jobs
	ranked   bool          // jobs were compared at all
	first    *views.FirstSearch
	search   string // what is looked for, in words
}

func (s *Server) agent(r *http.Request, u *identity.User) (views.AgentData, error) {
	ctx := r.Context()
	d := views.AgentData{Name: u.DisplayName}
	sc, err := s.scene(ctx, u)
	if err != nil {
		return d, err
	}
	look, err := s.look(ctx, u, sc.snap)
	if err != nil {
		return d, err
	}
	sc.search = searchSentence(ctx, look)
	d.Search = sc.search
	d.Offer = s.computerOffer(ctx, u, sc.queue)
	d.First, d.Fits = sc.first, sc.fits.Total
	if err := s.nowWorking(ctx, u, sc, &d); err != nil {
		return d, err
	}
	d.Card, d.More = s.card(r, u, sc)
	d.Headline, d.News = headline(ctx, sc)
	d.Calm = calm(ctx, sc, d.Card)
	if d.Now == nil {
		d.Idle = idle(ctx, sc, d.Card)
	}
	if d.Next, err = s.comesNext(ctx, u, sc); err != nil {
		return d, err
	}
	d.NextTitle = T(ctx, "agent.next."+nextKey(sc))
	if err := s.log(ctx, u, sc, &d); err != nil {
		return d, err
	}
	s.ahead(ctx, u, sc, &d)
	if s.Wishes != nil {
		d.Tell = &views.TellData{}
		told, err := s.Wishes.List(ctx, u.ID, 5)
		if err != nil {
			return d, err
		}
		for _, e := range told {
			d.Told = append(d.Told, toldView(ctx, e))
		}
	}
	return d, nil
}

func (s *Server) scene(ctx context.Context, u *identity.User) (scene, error) {
	var sc scene
	var err error
	if sc.snap, err = s.Profile.Get(ctx, u.ID); err != nil {
		return sc, err
	}
	if sc.settings, err = s.settings(ctx, u); err != nil {
		return sc, err
	}
	if sc.run, err = s.runState(ctx, u, sc.settings); err != nil {
		return sc, err
	}
	if s.Apps != nil {
		o, err := s.Apps.Overview(ctx, u.ID)
		if err != nil {
			return sc, err
		}
		sc.apps, sc.reasons, sc.perDay = o.Apps, o.ParkReasons, o.SubmitsByDay
		if sc.queue, err = s.Apps.QueueItems(ctx, u.ID); err != nil {
			return sc, err
		}
		sc.queue = slices.DeleteFunc(slices.Clone(sc.queue), func(q application.QueueItem) bool { // these are not to come, they go out now
			return slices.ContainsFunc(sc.apps, func(a application.PipelineApplication) bool { return a.ID == q.ID && sc.goesOut(a) })
		})
		sc.device = s.deviceWaits(ctx, u, sc.queue)
		if sc.needs, err = s.needs(ctx, u); err != nil {
			return sc, err
		}
	}
	if s.Jobs != nil {
		f := matching.Filter{Decisions: []matching.Decision{matching.Match}, Sort: "match", Page: 1, ItemsOnly: true}
		if sc.fits, err = s.Jobs.List(ctx, u.ID, f); err != nil {
			return sc, err
		}
		if sc.ranked = sc.fits.Total > 0; !sc.ranked { // nothing fits, or nothing is rated yet
			f.ItemsOnly = false
			l, err := s.Jobs.List(ctx, u.ID, f)
			if err != nil {
				return sc, err
			}
			sc.ranked = len(l.Counts) > 0 || l.BlockedCount > 0
		}
	}
	if !sc.ranked && len(sc.apps) == 0 && s.Discovery != nil {
		st, err := s.Discovery.CrawlStatus(ctx)
		if err != nil {
			return sc, err
		}
		sc.first = &views.FirstSearch{Read: st.Read, Sources: st.Sources}
	}
	return sc, nil
}

// settings are the user's settings. An error never turns into the defaults: a page saved on top of them would
// overwrite what the user chose.
func (s *Server) settings(ctx context.Context, u *identity.User) (application.Settings, error) {
	if s.Apps == nil {
		return application.DefaultSettings, nil
	}
	if m, ok := ctx.Value(onceKey{}).(*onceARequest); ok {
		m.settings.Do(func() { m.st, m.stErr = s.Apps.Settings(ctx, u.ID) })
		return m.st, m.stErr
	}
	return s.Apps.Settings(ctx, u.ID)
}

type onceKey struct{}

// onceARequest keeps what both the frame and the page show, so that a page reads it once. Only requests that change
// nothing have one.
type onceARequest struct {
	settings, use sync.Once
	st            application.Settings
	stErr, useErr error
	used          application.Usage
}

func (s *Server) usage(ctx context.Context, u *identity.User) (application.Usage, error) {
	if m, ok := ctx.Value(onceKey{}).(*onceARequest); ok {
		m.use.Do(func() { m.used, m.useErr = s.Apps.Usage(ctx, u.ID) })
		return m.used, m.useErr
	}
	return s.Apps.Usage(ctx, u.ID)
}

// runState is what the agent does right now, for the top bar and the first page.
func (s *Server) runState(ctx context.Context, u *identity.User, st application.Settings) (views.RunState, error) {
	r := views.RunState{Mode: "off", Limit: st.DailyLimit}
	switch {
	case st.On() && st.Paused != nil:
		r.Mode = "paused"
	case st.On():
		r.Mode = "on"
	}
	if s.Apps == nil {
		return r, nil
	}
	use, err := s.usage(ctx, u)
	r.Sent, r.Month, r.PerMonth = use.Today, use.Sent, use.PerMonth
	r.FreeAt = use.FreeAt
	return r, err
}

func (sc scene) setUp() bool { return setupDone(sc.snap) }

// stand is where one of the applications stands.
func (sc scene) stand(a application.PipelineApplication) stand {
	return standOf(a, sc.reasons[a.ID], false)
}

func standOf(a application.PipelineApplication, reason string, held bool) stand {
	return stand{State: a.State, Reason: reason, RetryAt: a.RetryAt, Paused: held, NoPlace: a.NoPlace, Approved: a.ApprovedAt != nil, Interview: a.InterviewAt,
		Review: a.ApprovalAskedAt != nil && a.ApprovedAt == nil && (a.State == application.NeedsInput || a.State == application.Parked)}
}

// goesOut reports an application the user has said yes to, or that is being sent.
func (sc scene) goesOut(a application.PipelineApplication) bool {
	_, key := sc.stand(a).status()
	return key == "sending" || key == "submitting"
}

// working reports that a browser is at work for one of the applications, or about to.
func (sc scene) working() bool {
	return slices.ContainsFunc(sc.apps, func(a application.PipelineApplication) bool {
		return a.State == application.Running || sc.goesOut(a)
	})
}

// waits is how many things wait for the user.
func (sc scene) waits() int {
	return len(sc.needs.Checks) + len(sc.needs.Questions) + len(sc.needs.Reviews) + len(sc.needs.Unclear) + len(sc.needs.Accounts)
}

// invited is the newest invitation or offer the user has not answered yet.
func (sc scene) invited() (application.PipelineApplication, bool) {
	var best application.PipelineApplication
	for _, a := range sc.apps {
		open := a.State == application.Interview && a.InterviewAt == nil || a.State == application.Offer
		if open && a.UpdatedAt.After(best.UpdatedAt) {
			best = a
		}
	}
	return best, best.ID != uuid.Nil
}

// sentSince adds up what went out since a day; the days are counted in UTC.
func (sc scene) sentSince(from time.Time) (n int) {
	for day, c := range sc.perDay {
		if !day.Before(from) {
			n += c
		}
	}
	return n
}

// weekStart is the Monday of t's week, at midnight UTC of the reader's date.
func weekStart(ctx context.Context, t time.Time) time.Time {
	t = t.In(views.Zone(ctx))
	day := time.Date(t.Year(), t.Month(), t.Day(), 0, 0, 0, 0, time.UTC)
	return day.AddDate(0, 0, -(int(day.Weekday())+6)%7)
}

// headline is what happened and matters most, in one sentence; news leads to an invitation.
func headline(ctx context.Context, sc scene) (string, *views.Link) {
	var news *views.Link
	if a, ok := sc.invited(); ok {
		key := "agent.news.invited"
		if a.State == application.Offer {
			key = "agent.news.offer"
		}
		news = &views.Link{Text: T(ctx, key, "company", a.Company), Href: "/applications/" + a.ID.String()}
	}
	week := weekStart(ctx, time.Now())
	n, period := sc.sentSince(week), "week"
	if n == 0 {
		n, period = sc.sentSince(week.AddDate(0, 0, -7)), "last"
	}
	switch {
	case !sc.setUp():
		return T(ctx, "agent.head.setup"), news
	case sc.run.Mode == "off" && n == 0:
		return T(ctx, "agent.head.off"), news
	case sc.run.Mode == "paused":
		return T(ctx, "agent.head.paused"), news
	case n > 0:
		return T(ctx, "agent.head.sent_"+period, "n", n), news
	case sc.first != nil:
		return T(ctx, "agent.head.first"), news
	case news != nil:
		return T(ctx, "agent.head.news"), news
	case slices.ContainsFunc(sc.apps, sc.goesOut):
		return T(ctx, "agent.head.sending"), news
	case sc.working():
		return T(ctx, "agent.head.working"), news
	case len(sc.queue) > 0:
		return T(ctx, "agent.head.planned", "n", len(sc.queue)), news
	case sc.waits() > 0:
		return T(ctx, "agent.head.waits"), news
	case sc.fits.Total == 0:
		return T(ctx, "agent.head.nothing"), news
	default:
		return T(ctx, "agent.head.fits", "n", views.Amount(ctx, strconv.Itoa(sc.fits.Total)), "count", sc.fits.Total), news
	}
}

// calm says what there is to do for the user.
func calm(ctx context.Context, sc scene, c *views.AgentCard) string {
	switch {
	case c != nil:
		return T(ctx, "agent.calm."+c.Kind)
	case sc.run.Mode == "paused" && sc.settings.PausedUntil != nil:
		return T(ctx, "agent.calm.paused_until", "when", startWords(ctx, *sc.settings.PausedUntil))
	case sc.run.Mode == "paused":
		return T(ctx, "agent.calm.paused")
	case sc.first != nil:
		return T(ctx, "agent.calm.first")
	default:
		return T(ctx, "agent.calm.none")
	}
}

// idle says why nothing is being worked on, and when it goes on.
func idle(ctx context.Context, sc scene, c *views.AgentCard) string {
	switch {
	case !sc.setUp():
		return T(ctx, "agent.idle.setup")
	case sc.run.Mode != "on":
		return T(ctx, "agent.idle."+sc.run.Mode)
	case sc.run.Used() && sc.run.FreeAt != nil:
		return T(ctx, "agent.idle.used", "n", sc.run.PerMonth, "when", startWords(ctx, *sc.run.FreeAt))
	case sc.run.Done():
		return T(ctx, "agent.idle.done", "n", sc.run.Limit)
	case sc.first != nil:
		return T(ctx, "agent.idle.first")
	case len(sc.queue) > 0 && sc.device.Apps[sc.queue[0].ID]:
		return T(ctx, "agent.idle.device")
	case len(sc.queue) > 0:
		if at := sc.queue[0].StartAt; at != nil && at.After(time.Now()) {
			return T(ctx, "agent.idle.at", "when", startWords(ctx, *at))
		}
		return T(ctx, "agent.idle.soon")
	case c != nil && sc.waits() > 0:
		return T(ctx, "agent.idle.waits")
	case sc.fits.Total == 0:
		return T(ctx, "agent.idle.nothing")
	default:
		return T(ctx, "agent.idle.choosing")
	}
}

func nextKey(sc scene) string {
	switch {
	case len(sc.queue) == 0:
		return "fits"
	case sc.run.Mode == "paused":
		return "paused"
	case sc.run.Mode == "on" && (sc.run.Done() || sc.run.Used()):
		return "later"
	}
	return "title"
}

// startWords is when something starts: today at 14:30, tomorrow at 09:00, or the date.
func startWords(ctx context.Context, at time.Time) string {
	day := func(t time.Time) string { return t.In(views.Zone(ctx)).Format(time.DateOnly) }
	clock := at.In(views.Zone(ctx)).Format("15:04")
	switch now := time.Now(); day(at) {
	case day(now):
		return T(ctx, "agent.at.today", "time", clock)
	case day(now.AddDate(0, 0, 1)):
		return T(ctx, "agent.at.tomorrow", "time", clock)
	}
	return views.DateTime(ctx, at)
}

// card picks the one thing that matters most, and counts the others that wait.
func (s *Server) card(r *http.Request, u *identity.User, sc scene) (*views.AgentCard, int) {
	ctx, n, off := r.Context(), sc.needs, putOff(r)
	put := func(key string) bool { return slices.Contains(off, key) }
	var round []views.Check
	var code *views.Check
	for i, c := range n.Checks {
		if put("app-" + c.ID) {
			continue
		}
		round = append(round, c)
		if c.Kind == "code" && c.Live && code == nil {
			code = &n.Checks[i]
		}
	}
	questions := n.Questions
	if s.Foresight != nil && sc.run.Mode != "off" {
		if unlocks, err := s.Foresight.Unlocks(ctx, u.ID, 5); err != nil {
			s.Logger.WarnContext(ctx, "questions ahead", "err", err)
		} else {
			questions = withUnlocks(questions, unlocks)
		}
	}
	all := len(questions)
	questions = slices.DeleteFunc(slices.Clone(questions), func(q views.OpenQuestion) bool { return put(q.Key) })
	waits := min(len(round), 1) + all + len(n.Reviews) + len(n.Unclear) + min(len(n.Accounts), 1)
	invite, invited := sc.invited()
	if invited {
		waits++
	}
	mails, err := s.openMails(ctx, u, sc.apps)
	if err != nil {
		s.Logger.WarnContext(ctx, "mails that wait for a word", "err", err)
	}
	waits += len(mails)
	// The card covers some of what waits: all reviews are one card, and an offer of the agent covers nothing.
	pick := func(c views.AgentCard) (*views.AgentCard, int) {
		covered := 0
		switch c.Kind {
		case "review":
			covered = c.N
		case "code", "round", "invite", "mail", "account", "question", "unclear":
			covered = 1
		}
		return &c, max(waits-covered, 0)
	}
	switch {
	case !sc.setUp():
		return &views.AgentCard{Kind: "setup"}, 0
	case code != nil:
		return pick(views.AgentCard{Kind: "code", App: code.AppRef})
	case len(round) > 0 && round[0].Live:
		return pick(roundCard(round))
	case invited:
		return pick(views.AgentCard{Kind: "invite", Text: s.lastWords(ctx, u, invite.ID), App: views.AppRef{ID: invite.ID.String(), Title: invite.Title, Company: invite.Company}})
	case len(mails) > 0:
		return pick(views.AgentCard{Kind: "mail", Mail: mails[0]})
	case sc.run.Mode == "off":
		return pick(views.AgentCard{Kind: "start"})
	case len(n.Reviews) > 0:
		return pick(views.AgentCard{Kind: "review", App: n.Reviews[0], N: len(n.Reviews)})
	case len(round) > 0:
		return pick(roundCard(round))
	case len(n.Accounts) > 0 && !sc.settings.Accounts && !put("accounts"):
		return pick(views.AgentCard{Kind: "account", App: n.Accounts[0], N: len(n.Accounts)})
	case len(questions) > 0:
		return pick(views.AgentCard{Kind: "question", Q: questions[0]})
	case len(n.Unclear) > 0:
		return pick(views.AgentCard{Kind: "unclear", App: n.Unclear[0]})
	case sc.run.Mode == "on" && sc.run.Used():
		return pick(views.AgentCard{Kind: "plan", Text: T(ctx, "ask.plan.text", "n", sc.run.PerMonth)})
	case sc.ranked && sc.fits.Total == 0 && len(sc.queue) == 0 && !sc.working() && !put("widen"):
		return pick(views.AgentCard{Kind: "widen", Text: T(ctx, "ask.widen.text", "search", sc.search)})
	}
	if app := s.silent(ctx, u, sc.apps, off); app.ID != "" {
		return pick(views.AgentCard{Kind: "silent", App: app})
	}
	if len(sc.apps) > 0 && s.offerPasskey(ctx, u) && !put("passkey") {
		return pick(views.AgentCard{Kind: "passkey"})
	}
	if s.VAPIDPublicKey != "" && len(sc.apps) > 0 {
		return pick(views.AgentCard{Kind: "push"}) // the page hides it where the browser cannot or the user has decided
	}
	return nil, waits
}

// secondsPerCheck is what a CAPTCHA takes a person, on average.
const secondsPerCheck = 30

func roundCard(round []views.Check) views.AgentCard {
	return views.AgentCard{Kind: "round", App: round[0].AppRef, N: len(round), Min: max(1, (len(round)*secondsPerCheck+59)/60)}
}

// lastWords are the first words of the company's last mail about an application.
func (s *Server) lastWords(ctx context.Context, u *identity.User, id uuid.UUID) string {
	if s.Mail == nil {
		return ""
	}
	thread, err := s.Mail.Thread(ctx, u.ID, id)
	if err != nil {
		s.Logger.WarnContext(ctx, "mails of an application", "err", err)
		return ""
	}
	for _, m := range slices.Backward(thread) {
		if !m.Out {
			return views.Clip(strings.Join(strings.Fields(m.Text), " "), 200)
		}
	}
	return ""
}

func (s *Server) offerPasskey(ctx context.Context, u *identity.User) bool {
	if s.Identity == nil || !s.Identity.PasskeysEnabled() {
		return false
	}
	keys, err := s.Identity.Passkeys(ctx, u.ID)
	return err == nil && len(keys) == 0
}

// nowWorking fills the application being worked on, with its steps and what stands in the form already.
func (s *Server) nowWorking(ctx context.Context, u *identity.User, sc scene, d *views.AgentData) error {
	var now []application.PipelineApplication
	for _, a := range sc.apps {
		if a.State == application.Running || sc.goesOut(a) {
			now = append(now, a)
		}
	}
	if len(now) == 0 {
		return nil
	}
	slices.SortStableFunc(now, func(a, b application.PipelineApplication) int {
		if qa, qb := a.State == application.Queued, b.State == application.Queued; qa != qb {
			return map[bool]int{true: 1, false: -1}[qa]
		}
		return b.UpdatedAt.Compare(a.UpdatedAt)
	})
	a := now[0]
	ev, err := s.Apps.Evidence(ctx, u.ID, a.ID)
	if err != nil {
		return err
	}
	w := &views.Work{AppRef: views.AppRef{ID: a.ID.String(), Title: a.Title, Company: a.Company}, Place: views.JobRow{Location: a.Location, Workplace: a.Workplace}.Place(ctx)}
	sending := sc.goesOut(a)
	fill := T(ctx, "agent.step.fill")
	if n := len(ev.Fields); n > 0 {
		fill = T(ctx, "agent.step.fill_n", "n", n)
	}
	w.Steps = []views.WorkStep{{Text: T(ctx, "agent.step.checked"), Done: true}, {Text: T(ctx, "agent.step.papers"), Done: true},
		{Text: fill, Done: sending, Now: !sending}, {Text: T(ctx, "agent.step.send"), Now: sending}, {Text: T(ctx, "agent.step.confirm")}}
	for _, f := range ev.Fields[max(0, len(ev.Fields)-4):] {
		w.Form = append(w.Form, views.SentField{Label: f.Label, Value: f.Value, Kind: f.Kind})
	}
	d.Now, d.Others = w, len(now)-1
	return nil
}

// comesNext lists the planned applications, and the best jobs when there are few.
func (s *Server) comesNext(ctx context.Context, u *identity.User, sc scene) ([]views.PlanRow, error) {
	if s.Jobs == nil {
		return nil, nil
	}
	var out []views.PlanRow
	row := func(id int64, title, company string) (views.PlanRow, error) {
		p := views.PlanRow{JobID: id, Title: title, Company: company}
		j, err := s.Jobs.Detail(ctx, u.ID, id)
		if errors.Is(err, matching.ErrNotFound) {
			return p, nil
		}
		if err == nil {
			p.Company, p.Why = strings.Join(nonEmpty(j.Company, jobRow(ctx, j.Item, time.Now()).Place(ctx)), ", "), whyLine(ctx, sc.snap, j)
		}
		return p, err
	}
	planned := map[int64]bool{}
	for i, q := range sc.queue {
		planned[q.JobID] = true
		if len(out) == agentNext {
			break
		}
		p, err := row(q.JobID, q.Title, q.Company)
		if err != nil {
			return nil, err
		}
		p.AppID = q.ID.String()
		open := sc.run.Mode == "on" && !sc.run.Done() && !sc.run.Used()
		if at := q.StartAt; at != nil && open {
			p.When = T(ctx, "agent.at.starts", "when", startWords(ctx, *at))
			if at.Before(time.Now()) {
				p.When = T(ctx, "agent.at.soon")
			}
		} else if i == 0 && open {
			p.When = T(ctx, "agent.at.soon")
		}
		if sc.device.Apps[q.ID] {
			p.When = T(ctx, "apps.is.waits_device")
		}
		out = append(out, p)
	}
	if len(sc.queue) > 0 || !sc.setUp() {
		return out, nil
	}
	taken := map[int64]bool{}
	for _, a := range sc.apps {
		taken[a.JobID] = true
	}
	for _, it := range sc.fits.Items {
		if len(out) == agentNext-1 {
			break
		}
		if taken[it.JobID] || it.Blocked {
			continue
		}
		p, err := row(it.JobID, it.Title, it.Company)
		if err != nil {
			return nil, err
		}
		out = append(out, p)
	}
	return out, nil
}

// whyLine is the best reason for a job: what the user knows of it, the salary it names, or how new it is.
func whyLine(ctx context.Context, snap profile.Snapshot, j matching.Detail) string {
	var out []string
	if have := matching.SkillsFor(preview.Criteria(snap), matchingJob(j)).Have; len(have) > 0 {
		out = append(out, T(ctx, "why.skills", "what", views.SentenceList(ctx, have[:min(3, len(have))]), "n", min(3, len(have))))
	}
	if pay := formatSalary(ctx, j.SalaryMin, j.SalaryMax, j.SalaryCurrency); pay != "" {
		out = append(out, T(ctx, "why.salary", "salary", pay))
	}
	if at := j.Appeared(); !at.IsZero() && time.Since(at) < 24*time.Hour && len(out) < 2 {
		out = append(out, T(ctx, "why.new", "ago", views.Ago(ctx, at)))
	}
	return strings.Join(out, " ")
}

// log lists what happened today; on a quiet day the last things before.
func (s *Server) log(ctx context.Context, u *identity.User, sc scene, d *views.AgentData) error {
	now := time.Now().In(views.Zone(ctx))
	midnight := time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, now.Location())
	var rows []views.LogRow
	if s.Notify != nil {
		a, err := s.Notify.Activity(ctx, u.ID, time.Time{}, 40)
		if err != nil {
			return err
		}
		for _, it := range a.Items {
			if row, ok := logLine(ctx, it, sc.reasons[it.ApplicationID]); ok {
				rows = append(rows, row)
			}
		}
	}
	for _, a := range sc.apps {
		if st := sc.stand(a); a.State == application.Skipped || a.State == application.Parked && st.stop() == application.StopGuard {
			why := T(ctx, "apps.why.not_wanted")
			if a.State == application.Parked {
				why = st.why(ctx)
			}
			rows = append(rows, views.LogRow{At: a.UpdatedAt, Text: T(ctx, "log.left_out", "company", a.Company, "why", why), Href: "/applications/" + a.ID.String()})
		}
	}
	if s.Jobs != nil && sc.ranked {
		l, err := s.Jobs.List(ctx, u.ID, matching.Filter{Decisions: []matching.Decision{matching.Match}, Sort: "newest", SeenAfter: midnight, Page: 1, ItemsOnly: true})
		if err != nil {
			return err
		}
		if l.Total > 0 {
			// Not a line of the log: the number moves as jobs come in and are applied to.
			d.NewToday = l.Total
		}
	}
	slices.SortStableFunc(rows, func(a, b views.LogRow) int { return b.At.Compare(a.At) })
	// The last word on an application is enough: "sent and confirmed", not "sent" below it as well.
	told := map[string]bool{}
	rows = slices.DeleteFunc(rows, func(r views.LogRow) bool {
		again := strings.HasPrefix(r.Href, "/applications/") && told[r.Href]
		told[r.Href] = true
		return again
	})
	today := 0
	for i := range rows {
		if rows[i].At.Before(midnight) {
			rows[i].Day = true
		} else {
			today++
		}
	}
	d.LogTitle = T(ctx, "log.today")
	if today < agentLast && today < len(rows) {
		d.LogTitle = T(ctx, "log.last") // on a quiet day the earlier ones as well
	}
	if len(rows) == 0 && d.NewToday == 0 {
		d.LogNote = T(ctx, "log.none")
	}
	d.Log = rows[:min(len(rows), max(min(today, agentLog), agentLast))]
	return nil
}

// leftOutShown is how many of the jobs left out the page names.
const leftOutShown = 5

// ahead says what the agent knows of the forms it has read: how many it can send alone, and which jobs it leaves out.
func (s *Server) ahead(ctx context.Context, u *identity.User, sc scene, d *views.AgentData) {
	if s.Foresight == nil || !sc.setUp() {
		return
	}
	o, err := s.Foresight.Outlook(ctx, u.ID)
	if err != nil {
		s.Logger.WarnContext(ctx, "outlook", "err", err)
		return
	}
	d.Ready, d.OutAll = min(o.Ready, d.Fits), o.Misfit
	if o.Misfit == 0 {
		return
	}
	list, err := s.Foresight.LeftOut(ctx, u.ID, leftOutShown)
	if err != nil {
		s.Logger.WarnContext(ctx, "jobs left out", "err", err)
		return
	}
	for _, c := range list {
		d.Out = append(d.Out, views.OutRow{Title: c.Title, Company: c.Company, Text: misfitWords(ctx, c.Misfit), Href: "/jobs/" + strconv.FormatInt(c.JobID, 10)})
	}
}

// misfits are the reasons a form gives why a job is not for the user (the codes of the answers package).
var misfits = []string{"place", "country", "permit", "language", "student", "level", "clearance", "contract", "travel"}

func misfitWords(ctx context.Context, code string) string {
	if !slices.Contains(misfits, code) {
		return ""
	}
	return T(ctx, "agent.misfit."+code)
}

// logLine is one change of an application in words; what only repeats another line is left out.
func logLine(ctx context.Context, it notify.ActivityItem, reason string) (views.LogRow, bool) {
	row := views.LogRow{At: it.At, Href: it.Link()}
	if it.Kind == notify.KindMail {
		row.Text = T(ctx, "log.mail", "company", it.Company)
		return row, true
	}
	key := it.State
	switch application.State(it.State) {
	case application.Interview, application.Offer:
		row.Good = true
	case application.Parked:
		st := stand{State: application.Parked, Reason: reason}
		switch _, k := st.status(); k {
		case "answers", "check", "account", "by_hand", "unfinished":
			key = k
		default:
			return row, false // stopped by the user, or left out: said elsewhere
		}
	case application.Failed:
		key = "unfinished"
	case application.Submitted, application.Confirmed, application.Rejected, application.NeedsInput, application.SubmitUnknown:
	default:
		return row, false
	}
	row.Text = T(ctx, "log."+key, "company", cmp.Or(it.Company, it.Title))
	return row, true
}

// orList joins choices for running text: a, b or c.
func orList(ctx context.Context, vs []string) string {
	if len(vs) < 2 {
		return strings.Join(vs, "")
	}
	return strings.Join(vs[:len(vs)-1], ", ") + " " + T(ctx, "word.or") + " " + vs[len(vs)-1]
}

func nonEmpty(vs ...string) []string {
	return slices.DeleteFunc(vs, func(v string) bool { return strings.TrimSpace(v) == "" })
}

// pause stops the agent or lets it go on; nothing else changes.
func (s *Server) pause(w http.ResponseWriter, r *http.Request, u *identity.User) {
	if u == nil {
		http.Redirect(w, r, "/login", http.StatusSeeOther)
		return
	}
	if s.Apps == nil {
		s.failed(w, r, u, errors.New("no application service"))
		return
	}
	st, err := s.Apps.Settings(r.Context(), u.ID)
	if err != nil {
		s.failed(w, r, u, err)
		return
	}
	key := "flash.run.on"
	st.Paused, st.PausedUntil = nil, nil
	if r.PostFormValue("on") == "1" {
		now := time.Now()
		st.Paused, key = &now, "flash.run.paused"
	}
	if err := s.Apps.SaveSettings(r.Context(), u.ID, st); err != nil {
		s.failed(w, r, u, err)
		return
	}
	s.flash(w, key)
	http.Redirect(w, r, localBack(r.PostFormValue("back")), http.StatusSeeOther) //nolint:gosec // localBack keeps only paths on this site
}
