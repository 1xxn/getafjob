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

	"github.com/1xxn/getafjob/internal/application"
	"github.com/1xxn/getafjob/internal/discovery/urlimport"
	"github.com/1xxn/getafjob/internal/identity"
	"github.com/1xxn/getafjob/internal/matching"
	"github.com/1xxn/getafjob/internal/platform/applymode"
	"github.com/1xxn/getafjob/internal/profile"
	"github.com/1xxn/getafjob/internal/web/views"
	"github.com/1xxn/getafjob/internal/web/views/ui"
)

// newDays is how long a job counts as new.
const newDays = 3

// listQuery is the job list's state in the URL: search, four filters, sort, page and the job open beside the list.
type listQuery struct {
	Query                      string
	Strong, Remote, New, Saved bool
	Sort                       string
	Page                       int
	Job                        int64
}

func parseListQuery(v url.Values) listQuery {
	q := listQuery{Query: v.Get("q"), Sort: v.Get("sort"), Strong: v.Get("fit") == "strong", New: v.Get("new") != "" || v.Get("freshness") != "" && v.Get("freshness") != "all",
		Remote: v.Get("remote") != "" || v.Get("workplace") == "remote", Saved: v.Get("saved") != "" || v.Get("decision") == "saved"}
	if !slices.Contains([]string{"match", "newest", "salary"}, q.Sort) {
		q.Sort = "newest" // the first applicants get read (ADR 0039)
	}
	if n, err := strconv.Atoi(v.Get("page")); err == nil && n > 1 && n <= 1000 {
		q.Page = n
	}
	if n, err := strconv.ParseInt(v.Get("job"), 10, 64); err == nil && n > 0 {
		q.Job = n
	}
	return q
}

// filter turns the URL state into the matching filter (cleaned there).
func (q listQuery) filter() matching.Filter {
	f := matching.Filter{Query: q.Query, Decisions: []matching.Decision{matching.Match, matching.Maybe}, SavedOnly: q.Saved, Sort: q.Sort, Page: max(q.Page, 1)}
	if q.Saved {
		f.Decisions = nil // what the user saved is shown whatever its fit
	}
	if q.Strong {
		f.MinScore = strongFit
	}
	if q.Remote {
		f.Workplace = "remote"
	}
	if q.New {
		f.FreshnessDays = newDays
	}
	return f.Clean()
}

// url writes the state back; defaults are left out so URLs stay short and shareable.
func (q listQuery) url() string {
	v := url.Values{}
	for name, on := range map[string]bool{"remote": q.Remote, "new": q.New, "saved": q.Saved} {
		if on {
			v.Set(name, "1")
		}
	}
	if q.Query != "" {
		v.Set("q", q.Query)
	}
	if q.Strong {
		v.Set("fit", "strong")
	}
	if q.Sort != "newest" {
		v.Set("sort", q.Sort)
	}
	if q.Page > 1 {
		v.Set("page", strconv.Itoa(q.Page))
	}
	if q.Job > 0 {
		v.Set("job", strconv.FormatInt(q.Job, 10))
	}
	if len(v) == 0 {
		return "/jobs"
	}
	return "/jobs?" + v.Encode()
}

func (q listQuery) with(change func(*listQuery)) string {
	change(&q)
	return q.url()
}

// SearchFilter turns the URL query of a saved search into the list filter: its alerts count new jobs with it. Saved
// searches come from earlier versions with more filters than the list has now.
func SearchFilter(query string) matching.Filter {
	v, err := url.ParseQuery(query)
	if err != nil {
		v = url.Values{}
	}
	f := matching.Filter{Query: v.Get("q"), Workplace: v.Get("workplace"), Location: v.Get("location"), Source: v.Get("source"),
		FreshnessDays: map[string]int{"24h": 1, "3d": 3, "7d": 7, "14d": 14, "30d": 30}[v.Get("freshness")], Sort: v.Get("sort"), Page: 1, FormOnly: v.Get("mode") == "form"}
	if n, err := strconv.Atoi(v.Get("min_salary")); err == nil && n > 0 && n <= 10_000_000 {
		f.MinSalary = n
	}
	switch d := v.Get("decision"); d {
	case "match", "maybe", "skip":
		f.Decisions = []matching.Decision{matching.Decision(d)}
	case "saved":
		f.SavedOnly = true
	case "blocked":
		f.Blocked = true
	case "all":
	default:
		f.Decisions = []matching.Decision{matching.Match, matching.Maybe}
	}
	return f.Clean()
}

// sinceURL asks how many jobs of the list's filters came after job latest; empty without results.
func sinceURL(q listQuery, latest int64) string {
	if latest <= 0 {
		return ""
	}
	q.Page, q.Job = 0, 0
	v, _ := url.ParseQuery(strings.TrimPrefix(strings.TrimPrefix(q.url(), "/jobs"), "?"))
	v.Set("latest", strconv.FormatInt(latest, 10))
	return "/jobs/since?" + v.Encode()
}

// jobsSince is the job list's live notice: the jobs of its filters that came after the job it was shown with
// (?latest=), asked again whenever ratings change, so new jobs show without moving the list.
func (s *Server) jobsSince(w http.ResponseWriter, r *http.Request, u *identity.User) {
	if u == nil {
		http.Redirect(w, r, "/login", http.StatusSeeOther)
		return
	}
	lq := parseListQuery(r.URL.Query())
	latest, _ := strconv.ParseInt(r.URL.Query().Get("latest"), 10, 64)
	n, err := s.Jobs.NewSince(r.Context(), u.ID, lq.filter(), latest)
	if err != nil {
		s.failed(w, r, u, err)
		return
	}
	lq.Page, lq.Job = 0, 0
	s.render(w, r, http.StatusOK, views.JobsSince(sinceURL(lq, latest), lq.url(), n))
}

// jobsPage is the ranked list with one job open beside it.
func (s *Server) jobsPage(w http.ResponseWriter, r *http.Request, u *identity.User) {
	if u == nil {
		http.Redirect(w, r, "/login", http.StatusSeeOther)
		return
	}
	ctx := r.Context()
	lq := parseListQuery(r.URL.Query())
	f := lq.filter()
	l, err := s.Jobs.List(ctx, u.ID, f)
	if err != nil {
		s.failed(w, r, u, err)
		return
	}
	d := views.JobsData{Name: u.DisplayName, Query: lq.Query, Sort: lq.Sort, Total: l.Total, SinceURL: sinceURL(lq, l.Latest), Filters: filters(ctx, lq),
		Clear: listQuery{Sort: lq.Sort}.url(), Filtered: lq.Query != "" || lq.Strong || lq.Remote || lq.New || lq.Saved,
		Ranked: len(l.Counts) > 0 || l.BlockedCount > 0}
	plan, err := s.planner(ctx, u)
	if err != nil {
		s.failed(w, r, u, err)
		return
	}
	now := time.Now()
	for _, it := range l.Items {
		row := jobRow(ctx, it, now)
		plan.fill(ctx, &row)
		row.ListURL = lq.with(func(q *listQuery) { q.Job = it.JobID })
		d.Rows = append(d.Rows, row)
	}
	d.PageLinks, d.PrevURL, d.NextURL = pageLinks(lq, (l.Total+matching.PageSize-1)/matching.PageSize)
	if s.Discovery != nil {
		if st, err := s.Discovery.CrawlStatus(ctx); err == nil {
			d.Searching = st.Running || st.Queued
			if st.LastRunAt != nil && !st.LastRunAt.IsZero() {
				d.LastRun = views.Since(ctx, *st.LastRunAt)
			}
		}
	}
	if open := cmp.Or(lq.Job, firstID(d.Rows)); open > 0 {
		if p, err := s.jobDetail(ctx, u, open, plan); err == nil {
			p.Back = lq.with(func(q *listQuery) { q.Job = open })
			d.Open = &p
		}
	}
	if partial(r) {
		s.render(w, r, http.StatusOK, views.JobResults(d))
		return
	}
	s.render(w, r, http.StatusOK, views.JobsPage(d))
}

func firstID(rows []views.JobRow) int64 {
	if len(rows) == 0 {
		return 0
	}
	return rows[0].ID
}

// filters are the four one-click filters; each link turns its filter on or off and keeps the others.
func filters(ctx context.Context, q listQuery) []views.JobFilter {
	link := func(name, value, key string, on bool, set func(*listQuery)) views.JobFilter {
		return views.JobFilter{Name: name, Value: value, Label: T(ctx, "jobs.filter."+key), On: on, URL: q.with(func(c *listQuery) { set(c); c.Page, c.Job = 0, 0 })}
	}
	return []views.JobFilter{
		link("fit", "strong", "strong", q.Strong, func(c *listQuery) { c.Strong = !c.Strong }),
		link("remote", "1", "remote", q.Remote, func(c *listQuery) { c.Remote = !c.Remote }),
		link("new", "1", "new", q.New, func(c *listQuery) { c.New = !c.New }),
		link("saved", "1", "saved", q.Saved, func(c *listQuery) { c.Saved = !c.Saved }),
	}
}

// pageLinks builds a pager with the first, the last and two pages around the current one.
func pageLinks(q listQuery, pages int) (links []ui.PageLink, prev, next string) {
	if pages <= 1 {
		return nil, "", ""
	}
	cur := max(q.Page, 1)
	at := func(p int) string { return q.with(func(c *listQuery) { c.Page = p; c.Job = 0 }) }
	last := 0
	for p := 1; p <= pages; p++ {
		if p != 1 && p != pages && (p < cur-2 || p > cur+2) {
			continue
		}
		if last > 0 && p > last+1 {
			links = append(links, ui.PageLink{Label: "…"})
		}
		links = append(links, ui.PageLink{Label: strconv.Itoa(p), Href: at(p), Current: p == cur})
		last = p
	}
	if cur > 1 {
		prev = at(cur - 1)
	}
	if cur < pages {
		next = at(cur + 1)
	}
	return links, prev, next
}

// jobPlan says what happens with each job: its application, or whether the autopilot takes it.
type jobPlan struct {
	apps  map[int64]views.AppRow
	saved map[int64]bool
	auto  bool
	min   int
}

func (s *Server) planner(ctx context.Context, u *identity.User) (jobPlan, error) {
	p := jobPlan{apps: map[int64]views.AppRow{}, saved: map[int64]bool{}}
	st, err := s.settings(ctx, u)
	if err != nil {
		return p, err
	}
	p.auto, p.min = st.AutoQueue(), st.MinScore
	if s.Apps == nil {
		return p, nil
	}
	rows, saved, err := s.appRows(ctx, u)
	if err != nil {
		return p, err
	}
	for _, a := range rows {
		p.apps[a.JobID] = a
	}
	for _, id := range saved {
		p.saved[id] = true
	}
	return p, nil
}

// fill sets the plan of a row in words, and its application if there is one.
func (p jobPlan) fill(ctx context.Context, row *views.JobRow) {
	row.Saved = p.saved[row.ID]
	switch a, ok := p.apps[row.ID]; {
	case ok:
		row.AppID, row.Phase, row.Plan, row.Tone = a.ID, a.Phase, a.Status, a.Tone
	case row.ApplyMode != string(applymode.Form):
		row.Plan = T(ctx, "jobs.plan.by_hand")
	case p.auto && row.Fits && row.Score >= p.min && !row.Blocked:
		row.Plan = T(ctx, "jobs.plan.auto")
	}
}

// jobDetail is everything the page of a job and the panel beside the list show.
func (s *Server) jobDetail(ctx context.Context, u *identity.User, id int64, plan jobPlan) (views.JobDetail, error) {
	j, err := s.Jobs.Detail(ctx, u.ID, id)
	if err != nil {
		return views.JobDetail{}, err
	}
	d := views.JobDetail{Row: jobRow(ctx, j.Item, time.Now()), Description: j.Description, URL: webLink(j.URL),
		ApplyURL: webLink(cmp.Or(j.ApplyURL, j.URL)), Open: j.Open, Back: "/jobs/" + strconv.FormatInt(id, 10)}
	plan.fill(ctx, &d.Row)
	for _, rs := range j.Reasons {
		d.Reasons = append(d.Reasons, viewReason(ctx, rs))
		// The same rule as the queue guard (HardSkipped): a skip with a hard reason is never applied to.
		d.Excluded = d.Excluded || (rs.Hard && j.Decision == matching.Skip)
	}
	// The hard ones first (they decide on their own), then the weightiest.
	slices.SortStableFunc(d.Reasons, func(a, b views.Reason) int {
		if a.Hard != b.Hard {
			return map[bool]int{true: -1, false: 1}[a.Hard]
		}
		return cmp.Compare(max(b.Points, -b.Points), max(a.Points, -a.Points))
	})
	if s.Profile != nil {
		snap, err := s.Profile.Get(ctx, u.ID)
		if err != nil {
			return d, err
		}
		fit := matching.SkillsFor(criteriaFromSnapshot(snap), matchingJob(j))
		d.Skills = views.JobSkills{JobID: id, Have: fit.Have, Missing: fit.Missing}
	}
	d.CV = s.cvChoice(ctx, u.ID, j)
	return d, nil
}

// jobID reads the job of a route; ok is false when the answer is written already.
func (s *Server) jobID(w http.ResponseWriter, r *http.Request, u *identity.User) (int64, bool) {
	if u == nil {
		http.Redirect(w, r, "/login", http.StatusSeeOther)
		return 0, false
	}
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil || id <= 0 {
		s.notFound(w, r, u)
		return 0, false
	}
	return id, true
}

// showJob renders one job; panel leaves out the frame of the page.
func (s *Server) showJob(panel bool) func(http.ResponseWriter, *http.Request, *identity.User) {
	return func(w http.ResponseWriter, r *http.Request, u *identity.User) {
		id, ok := s.jobID(w, r, u)
		if !ok {
			return
		}
		plan, err := s.planner(r.Context(), u)
		if err != nil {
			s.failed(w, r, u, err)
			return
		}
		d, err := s.jobDetail(r.Context(), u, id, plan)
		switch {
		case errors.Is(err, matching.ErrNotFound):
			s.notFound(w, r, u)
		case err != nil:
			s.failed(w, r, u, err)
		case panel:
			lq := parseListQuery(r.URL.Query())
			d.Back = lq.with(func(q *listQuery) { q.Job = id })
			s.render(w, r, http.StatusOK, views.JobPanel(d))
		default:
			s.render(w, r, http.StatusOK, views.JobPage(u.DisplayName, d))
		}
	}
}

// jobDo runs one step of the user on a job and returns to the list or page it came from; do returns the message.
func (s *Server) jobDo(do func(ctx context.Context, u *identity.User, j matching.Detail) (string, error)) func(http.ResponseWriter, *http.Request, *identity.User) {
	return func(w http.ResponseWriter, r *http.Request, u *identity.User) {
		id, ok := s.jobID(w, r, u)
		if !ok {
			return
		}
		j, err := s.Jobs.Detail(r.Context(), u.ID, id)
		if errors.Is(err, matching.ErrNotFound) {
			s.notFound(w, r, u)
			return
		}
		key := ""
		if err == nil {
			key, err = do(r.Context(), u, j)
		}
		switch {
		case errors.Is(err, application.ErrTransition), errors.Is(err, application.ErrConflict):
			key = "flash.apps.moved_on_failed"
		case err != nil:
			s.failed(w, r, u, err)
			return
		}
		s.flash(w, key)
		http.Redirect(w, r, localBack(cmp.Or(r.PostFormValue("back"), "/jobs/"+strconv.FormatInt(id, 10))), http.StatusSeeOther) //nolint:gosec // localBack keeps only paths on this site
	}
}

// jobApplyMoved leads the address of the earlier preview to the job: applying takes one click there.
func (s *Server) jobApplyMoved(w http.ResponseWriter, r *http.Request, u *identity.User) {
	if id, ok := s.jobID(w, r, u); ok {
		http.Redirect(w, r, "/jobs/"+strconv.FormatInt(id, 10), http.StatusMovedPermanently) //nolint:gosec // G710: a parsed number
	}
}

// jobApply starts the application the user chose: it runs at once and needs no fit and no free place of the day.
func (s *Server) jobApply(ctx context.Context, u *identity.User, j matching.Detail) (string, error) {
	if applymode.Of(j.URL, j.ApplyURL) == applymode.Email {
		return "flash.jobs.not_started.mail", nil
	}
	if err := s.Apps.CheckGuard(ctx, u.ID, j.JobID); err != nil {
		return guardFlash(err), nil
	}
	_, _, err := s.Apps.Choose(ctx, u.ID, j.JobID)
	return "flash.jobs.started", err
}

func (s *Server) jobSave(ctx context.Context, u *identity.User, j matching.Detail) (string, error) {
	_, err := s.Apps.Bookmark(ctx, u.ID, j.JobID)
	return "flash.jobs.saved", err
}

func (s *Server) jobHide(ctx context.Context, u *identity.User, j matching.Detail) (string, error) {
	return "flash.jobs.hidden", s.Apps.SkipJob(ctx, u.ID, j.JobID)
}

func (s *Server) jobHideCompany(ctx context.Context, u *identity.User, j matching.Detail) (string, error) {
	return "flash.jobs.company_hidden", s.Jobs.AddBlocklist(ctx, u.ID, "company", j.Company)
}

// jobApplied records that the user applied on the employer's own site.
func (s *Server) jobApplied(ctx context.Context, u *identity.User, j matching.Detail) (string, error) {
	_, err := s.Apps.ApplyExternal(ctx, u.ID, j.JobID)
	return "flash.apps.sent", err
}

// guardFlash names what keeps an application from starting.
func guardFlash(err error) string {
	switch {
	case errors.Is(err, application.ErrDuplicate):
		return "flash.jobs.not_started.duplicate"
	case errors.Is(err, application.ErrCompanyWindow):
		return "flash.jobs.not_started.company"
	case errors.Is(err, application.ErrExcluded):
		return "flash.jobs.not_started.excluded"
	case errors.Is(err, application.ErrClosed):
		return "flash.jobs.not_started.closed"
	case errors.Is(err, application.ErrPlan):
		return "flash.jobs.not_started.plan"
	case errors.Is(err, application.ErrAlreadySubmitted):
		return "flash.apps.attempted_failed"
	default:
		return "flash.jobs.not_started.other"
	}
}

// addJobSkill adds a skill the posting names to the profile, which ranks the jobs anew.
func (s *Server) addJobSkill(w http.ResponseWriter, r *http.Request, u *identity.User) {
	id, ok := s.jobID(w, r, u)
	if !ok {
		return
	}
	skill := strings.TrimSpace(r.PostFormValue("skill"))
	if skill == "" || len(skill) > 100 {
		http.Error(w, "invalid skill", http.StatusBadRequest)
		return
	}
	for range 3 { // the profile may be saved elsewhere at the same time
		snap, err := s.Profile.Get(r.Context(), u.ID)
		if err != nil {
			s.failed(w, r, u, err)
			return
		}
		if slices.ContainsFunc(snap.Profile.Skills, func(x string) bool { return strings.EqualFold(x, skill) }) {
			break
		}
		snap.Profile.Skills = append(snap.Profile.Skills, skill)
		if err = s.Profile.SaveProfile(r.Context(), u.ID, snap.Profile, snap.Version); err == nil {
			break
		} else if !errors.Is(err, profile.ErrConflict) {
			s.failed(w, r, u, err)
			return
		}
	}
	if !partial(r) {
		http.Redirect(w, r, "/jobs/"+strconv.FormatInt(id, 10), http.StatusSeeOther) //nolint:gosec // G710: a parsed number
		return
	}
	d, err := s.jobDetail(r.Context(), u, id, jobPlan{})
	if err != nil {
		s.failed(w, r, u, err)
		return
	}
	s.render(w, r, http.StatusOK, views.SkillList(d.Skills))
}

// setJobCV keeps the CV the user picked for a job; without a choice the fitting one is taken.
func (s *Server) setJobCV(w http.ResponseWriter, r *http.Request, u *identity.User) {
	id, ok := s.jobID(w, r, u)
	if !ok {
		return
	}
	var cv *uuid.UUID
	if v := strings.TrimSpace(r.PostFormValue("cv_id")); v != "" {
		parsed, err := uuid.Parse(v)
		if err != nil {
			http.Error(w, "invalid cv id", http.StatusBadRequest)
			return
		}
		cv = &parsed
	}
	if s.Apps != nil {
		if _, err := s.Apps.SetJobCV(r.Context(), u.ID, id, cv); err != nil {
			s.failed(w, r, u, err)
			return
		}
	}
	if !partial(r) {
		http.Redirect(w, r, "/jobs/"+strconv.FormatInt(id, 10), http.StatusSeeOther) //nolint:gosec // G710: a parsed number
		return
	}
	j, err := s.Jobs.Detail(r.Context(), u.ID, id)
	if err != nil {
		s.failed(w, r, u, err)
		return
	}
	d := s.cvChoice(r.Context(), u.ID, j)
	d.Saved = true
	s.render(w, r, http.StatusOK, views.CVPicker(d))
}

// cvChoice lists the CVs with the one an application to the job sends: the user's choice, else the fitting one.
func (s *Server) cvChoice(ctx context.Context, userID uuid.UUID, j matching.Detail) views.CVChoice {
	d := views.CVChoice{JobID: j.JobID}
	if s.Documents == nil {
		return d
	}
	docs, err := s.Documents.List(ctx, userID)
	if err != nil {
		return d
	}
	docs = slices.DeleteFunc(docs, func(x profile.Document) bool { return x.Kind != profile.KindCV })
	fits, ok := profile.ChooseCV(docs, "", j.Title, j.Description)
	chosen := fits.ID
	if s.Apps != nil {
		if app, err := s.Apps.ByJob(ctx, userID, j.JobID); err == nil && app.CvDocumentID != nil {
			chosen = *app.CvDocumentID
		}
	}
	for _, x := range docs {
		d.Variants = append(d.Variants, views.CVVariant{ID: x.ID.String(), Name: cmp.Or(x.Label, x.Name), Language: x.Language,
			Selected: x.ID == chosen, Fits: ok && x.ID == fits.ID})
	}
	return d
}

func criteriaFromSnapshot(snap profile.Snapshot) matching.Criteria {
	pr, pf := snap.Preferences, snap.Profile
	c := matching.Criteria{
		Titles:        pr.Titles,
		ExcludeTitles: pr.ExcludeTitles,
		Locations:     pr.Locations,
		Remote:        pr.Remote,
		RemoteRegions: snap.Regions(),
		MinSalary:     pr.MinSalary,
		Skills:        pf.Skills,
		YearsTotal:    pf.Work.YearsTotal,
	}
	for _, l := range pf.Languages {
		c.Languages = append(c.Languages, matching.Language{Name: l.Name, Level: l.Level})
	}
	return c
}

func matchingJob(j matching.Detail) matching.Job {
	return matching.Job{
		ID:             j.JobID,
		Company:        j.Company,
		Title:          j.Title,
		Location:       j.Location,
		Workplace:      j.Workplace,
		Description:    j.Description,
		SalaryMin:      j.SalaryMin,
		SalaryMax:      j.SalaryMax,
		SalaryCurrency: j.SalaryCurrency,
		Posted:         j.Posted,
		FirstSeen:      j.FirstSeen,
	}
}

func jobRow(ctx context.Context, it matching.Item, now time.Time) views.JobRow {
	at := it.Appeared()
	age := -1
	if !at.IsZero() {
		age = max(int(now.Sub(at).Hours()/24), 0)
	}
	return views.JobRow{
		ID:        it.JobID,
		Title:     it.Title,
		Company:   it.Company,
		Location:  it.Location,
		Workplace: it.Workplace,
		Salary:    formatSalary(ctx, it.SalaryMin, it.SalaryMax, it.SalaryCurrency),
		ApplyMode: string(applymode.Of(it.URL, it.ApplyURL)),
		Blocked:   it.Blocked,
		Age:       age,
		Appeared:  at,
		Score:     it.Score,
		Fits:      it.Decision == matching.Match,
	}
}

func formatSalary(ctx context.Context, min, max int, currency string) string {
	if min <= 0 && max <= 0 {
		return ""
	}
	sym := "€"
	switch currency {
	case "USD":
		sym = "$"
	case "GBP":
		sym = "£"
	}
	minStr := sym + views.Amount(ctx, strconv.Itoa(min))
	maxStr := sym + views.Amount(ctx, strconv.Itoa(max))
	if min > 0 && max > 0 && min != max {
		return T(ctx, "jobs.salary_range", "from", minStr, "to", maxStr)
	}
	if min > 0 && max > 0 && min == max {
		return minStr
	}
	if min > 0 {
		return views.T(ctx, "jobs.min_salary.val", "val", views.Amount(ctx, strconv.Itoa(min)))
	}
	return "≤ " + maxStr
}

// reasonText translates a reason; levels and languages in its parameters are translated too.
// viewReason is a reason as the job page and panel show it: text, points and, for a core part, its maximum.
func viewReason(ctx context.Context, rs matching.Reason) views.Reason {
	part, _, _ := strings.Cut(rs.Code, ".")
	return views.Reason{Text: reasonText(ctx, rs), Points: rs.Points, Max: rs.Max, Part: part, Hard: rs.Hard}
}

func reasonText(ctx context.Context, rs matching.Reason) string {
	params := make([]any, 0, 2*len(rs.Params))
	for k, v := range rs.Params {
		switch k {
		case "job", "user":
			v = views.T(ctx, "match.level."+v)
		case "lang":
			v = views.T(ctx, "match.lang."+v)
		case "top", "min":
			v = views.Amount(ctx, v)
		}
		params = append(params, k, v)
	}
	return views.T(ctx, "match.reason."+rs.Code, params...)
}

// webLink keeps http(s) links of postings; anything else is dropped.
func webLink(s string) string {
	u, err := url.Parse(s)
	if err != nil || (u.Scheme != "https" && u.Scheme != "http") || u.Host == "" {
		return ""
	}
	return u.String()
}

// partial reports an htmx request for a fragment; history restores and plain requests get the whole page.
func partial(r *http.Request) bool {
	return r.Header.Get("HX-Request") == "true" && r.Header.Get("HX-Request-Type") != "full" &&
		r.Header.Get("HX-History-Restore-Request") != "true"
}

func (s *Server) importJob(w http.ResponseWriter, r *http.Request, u *identity.User) {
	if u == nil {
		http.Redirect(w, r, "/login", http.StatusSeeOther)
		return
	}
	if s.Discovery == nil {
		s.failed(w, r, u, errors.New("discovery service unavailable"))
		return
	}
	rawURL := strings.TrimSpace(r.FormValue("url"))
	imp, err := s.Discovery.ImportJob(r.Context(), u.ID, rawURL)
	if err != nil {
		s.Logger.WarnContext(r.Context(), "job import failed", "url", rawURL, "err", err)
		if partial(r) {
			w.Header().Set("HX-Reswap", "innerHTML")
			w.Header().Set("HX-Retarget", "#import-result")
			s.render(w, r, http.StatusOK, ui.Alert(ui.AlertProps{Tone: ui.Danger, Text: views.T(r.Context(), importErrorKey(err))}))
			return
		}
		http.Redirect(w, r, "/jobs", http.StatusSeeOther)
		return
	}
	// The job page says whether getafjob knew the job: a job found elsewhere measures the sources (#674).
	s.flash(w, "flash.import."+string(imp.Outcome))
	detailURL := "/jobs/" + strconv.FormatInt(imp.JobID, 10)
	if partial(r) {
		w.Header().Set("HX-Location", detailURL)
		w.WriteHeader(http.StatusOK)
		return
	}
	http.Redirect(w, r, detailURL, http.StatusSeeOther)
}

// importErrorKey names what went wrong with a URL import, so the user knows whether to fix the link or try another.
func importErrorKey(err error) string {
	switch {
	case errors.Is(err, urlimport.ErrInvalidURL):
		return "jobs.import_error.invalid"
	case errors.Is(err, urlimport.ErrNoJobFound):
		return "jobs.import_error.no_job"
	case errors.Is(err, urlimport.ErrFetchFailed):
		return "jobs.import_error.fetch"
	default:
		return "jobs.import_error"
	}
}
