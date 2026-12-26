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

	"github.com/1xxn/getafjob/internal/preview"

	"github.com/google/uuid"

	"github.com/1xxn/getafjob/internal/application"
	"github.com/1xxn/getafjob/internal/discovery/urlimport"
	"github.com/1xxn/getafjob/internal/identity"
	"github.com/1xxn/getafjob/internal/matching"
	"github.com/1xxn/getafjob/internal/platform/applymode"
	"github.com/1xxn/getafjob/internal/platform/pay"
	"github.com/1xxn/getafjob/internal/platform/places"
	"github.com/1xxn/getafjob/internal/profile"
	"github.com/1xxn/getafjob/internal/web/views"
)

// newDays is how long a job counts as new.
const newDays = 3

// jobsPage is the list of the jobs: the ones that fit, or all of them.
func (s *Server) jobsPage(w http.ResponseWriter, r *http.Request, u *identity.User) {
	q := parseListQuery(r.URL.Query())
	pageSize(w, r, &q)
	s.renderJobs(w, r, u, http.StatusOK, q, nil)
}

// renderJobs shows the list; change puts in what an action has to say.
func (s *Server) renderJobs(w http.ResponseWriter, r *http.Request, u *identity.User, status int, q listQuery, change func(*views.JobsData)) {
	if u == nil {
		http.Redirect(w, r, "/login", http.StatusSeeOther)
		return
	}
	ctx := r.Context()
	q.F.Browser = s.browserSystems(ctx)
	l, err := s.Jobs.List(ctx, u.ID, q.F)
	if last := (l.Total + q.F.Size - 1) / q.F.Size; err == nil && len(l.Items) == 0 && l.Total > 0 {
		q.F.Page = last // the list got shorter since the address was written
		l, err = s.Jobs.List(ctx, u.ID, q.F)
	}
	if err != nil {
		s.failed(w, r, u, err)
		return
	}
	d := views.JobsData{Name: u.DisplayName, Self: q.url(), Query: q.F.Query, Sort: q.F.Sort, CanImport: s.Discovery != nil, CanSave: s.Searches != nil, Views: jobViews(ctx, q, l),
		TakeBack: q.Show == showLeft, Show: showJobs(ctx, l.Total)}
	s.jobFilters(ctx, q, &d)
	d.Panel = jobPanel(ctx, q, nil, len(q.F.Browser) > 0)
	jobPages(ctx, q, l.Total, &d)
	count := []any{"n", views.Amount(ctx, strconv.Itoa(l.Total)), "count", l.Total}
	switch {
	case q.filtered():
		d.Headline = T(ctx, "jobs.head_found", count...)
	case q.Show == showMaybe:
		d.Headline = T(ctx, "jobs.head_maybe", count...)
	case q.Show == showAll:
		d.Headline = T(ctx, "jobs.head_all", count...)
	case q.Show == showLeft:
		d.Headline = T(ctx, "jobs.head_left", count...)
	default:
		d.Headline = T(ctx, "jobs.head", count...)
	}
	if l.Total == 0 {
		d.Headline = T(ctx, "jobs.head_none")
		if q.filtered() || q.Show != showFits {
			d.Headline = T(ctx, "jobs.not_found")
		}
		if d.Empty, err = s.noJobs(ctx, u, q); err != nil {
			s.failed(w, r, u, err)
			return
		}
	}
	if d.Lead, err = s.market(ctx); err != nil {
		s.failed(w, r, u, err)
		return
	}
	plan, err := s.jobPlan(ctx, u)
	if err != nil {
		s.failed(w, r, u, err)
		return
	}
	now := time.Now()
	for _, it := range l.Items {
		row := jobRow(ctx, it, now)
		plan.fill(ctx, &row)
		if row.AppID == "" && (it.Decision != matching.Match || it.Skipped || it.Blocked) {
			row.Why = whyNot(ctx, it)
			row.Status = ""
		}
		title := ""
		if q.F.Sort == "match" && q.Show == showFits {
			title = row.Fit(ctx) // said once for all of them
		}
		if n := len(d.Groups); n == 0 || d.Groups[n-1].Title != title {
			d.Groups = append(d.Groups, views.JobGroup{Title: title})
		}
		g := &d.Groups[len(d.Groups)-1]
		g.Rows = append(g.Rows, row)
	}
	if change != nil {
		change(&d)
	}
	if partial(r) {
		if r.Method == http.MethodGet {
			w.Header().Set("HX-Push-Url", q.url()) // without the fields of the panel nobody filled in
		}
		s.render(w, r, status, views.JobResults(d))
		return
	}
	s.render(w, r, status, views.JobsPage(d))
}

// market says what the jobs were chosen from; "" while there is nothing.
func (s *Server) market(ctx context.Context) (string, error) {
	m, err := s.Jobs.Market(ctx)
	if err != nil || m.Jobs == 0 {
		return "", err
	}
	amount := func(n int) string { return views.Amount(ctx, strconv.Itoa(n)) }
	text := T(ctx, "jobs.market", "n", amount(m.Jobs), "count", m.Jobs, "companies", amount(m.Companies), "of", m.Companies)
	if m.New > 0 && m.New < m.Jobs {
		text = T(ctx, "jobs.market_new", "n", amount(m.Jobs), "count", m.Jobs, "companies", amount(m.Companies), "of", m.Companies, "new", amount(m.New))
	}
	return text, nil
}

// jobPlan says what happens with each job: its application, or whether the agent takes it.
type jobPlan struct {
	apps map[int64]listedApp
	auto bool
	min  int
}

func (s *Server) jobPlan(ctx context.Context, u *identity.User) (jobPlan, error) {
	p := jobPlan{apps: map[int64]listedApp{}}
	st, err := s.settings(ctx, u)
	if err != nil {
		return p, err
	}
	p.auto, p.min = st.AutoQueue(), st.MinScore
	if s.Apps == nil {
		return p, nil
	}
	rows, err := s.appRows(ctx, u)
	for _, a := range rows {
		p.apps[a.JobID] = a
	}
	return p, err
}

// fill sets what happens with the job in words, and its application if there is one.
func (p jobPlan) fill(ctx context.Context, row *views.JobRow) {
	switch a, ok := p.apps[row.ID]; {
	case ok && a.State == application.Skipped:
		row.Left, row.Status = true, T(ctx, "jobs.now.left")
	case ok:
		row.AppID, row.Status = a.ID, a.Text
	case row.ByHand:
		row.Status = T(ctx, "jobs.now.hand")
	}
}

// jobDetail is everything the page of a job shows.
func (s *Server) jobDetail(ctx context.Context, u *identity.User, id int64, plan jobPlan) (views.JobDetail, error) {
	j, err := s.Jobs.Detail(ctx, u.ID, id)
	if err != nil {
		return views.JobDetail{}, err
	}
	d := views.JobDetail{JobRow: jobRow(ctx, j.Item, time.Now()), Description: j.Description, URL: webLink(j.URL), Closed: !j.Open}
	plan.fill(ctx, &d.JobRow)
	excluded := ""
	reasons := slices.Clone(j.Reasons)
	slices.SortStableFunc(reasons, func(a, b matching.Reason) int {
		if a.Hard != b.Hard {
			return map[bool]int{true: -1, false: 1}[a.Hard]
		}
		return cmp.Compare(max(b.Points, -b.Points), max(a.Points, -a.Points))
	})
	for _, rs := range reasons {
		text := reasonText(ctx, rs)
		if strings.HasPrefix(rs.Code, "doubt.") {
			d.Warning = text
			continue
		}
		if rs.Hard && j.Decision == matching.Skip && excluded == "" {
			excluded = text // the same rule as the guard of the queue
		}
		if part, _, _ := strings.Cut(rs.Code, "."); part != "skills" && part != "weights" { // shown on their own, or no help
			d.Reasons = append(d.Reasons, views.Reason{Text: text, Good: rs.Points > 0 && !rs.Hard})
		}
	}
	if inGermany(j.Location) {
		d.Usual = usualPay(j.Title)
	}
	if s.Profile != nil {
		snap, err := s.Profile.Get(ctx, u.ID)
		if err != nil {
			return d, err
		}
		fit := matching.SkillsFor(preview.Criteria(snap), matchingJob(j))
		d.Skills = views.JobSkills{JobID: id, Have: fit.Have, Missing: fit.Missing}
	}
	d.CV = s.cvChoice(ctx, u.ID, j)
	switch {
	case d.AppID != "", d.Left:
		d.Next = T(ctx, "jobs.next.app")
		if d.Left {
			d.Next = T(ctx, "jobs.next.left")
		}
	case d.Closed:
		d.Next = T(ctx, "jobs.next.closed")
	case d.ByHand:
		d.Next = T(ctx, "jobs.next.hand")
	case excluded != "":
		d.Next = T(ctx, "jobs.next.excluded", "why", excluded)
	case plan.auto && j.Decision == matching.Match && j.Score >= plan.min && !j.Blocked:
		d.Next = T(ctx, "jobs.next.auto")
	default:
		d.Next = T(ctx, "jobs.next.manual")
	}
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

func (s *Server) jobPage(w http.ResponseWriter, r *http.Request, u *identity.User) {
	id, ok := s.jobID(w, r, u)
	if !ok {
		return
	}
	plan, err := s.jobPlan(r.Context(), u)
	if err != nil {
		s.failed(w, r, u, err)
		return
	}
	switch d, err := s.jobDetail(r.Context(), u, id, plan); {
	case errors.Is(err, matching.ErrNotFound):
		s.notFound(w, r, u)
	case err != nil:
		s.failed(w, r, u, err)
	default:
		s.render(w, r, http.StatusOK, views.JobPage(u.DisplayName, d))
	}
}

// planUsedKey says that the applications of the plan are used up.
const planUsedKey = "flash.jobs.not_started.plan"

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
		if key == planUsedKey && s.features(r.Context()).Billing {
			http.Redirect(w, r, "/plans", http.StatusSeeOther) // where they can go on
			return
		}
		http.Redirect(w, r, localBack(cmp.Or(r.PostFormValue("back"), "/jobs/"+strconv.FormatInt(id, 10))), http.StatusSeeOther) //nolint:gosec // localBack keeps only paths on this site
	}
}

// jobApply starts the application the user chose: it runs at once and needs no fit and no free place of the day. When the
// plan is used up it waits for the next free place.
func (s *Server) jobApply(ctx context.Context, u *identity.User, j matching.Detail) (string, error) {
	if byMail(j) {
		return "flash.jobs.not_started.mail", nil
	}
	// What the wishes rule out is theirs to choose all the same.
	if err := s.Apps.CheckGuard(ctx, u.ID, j.JobID); err != nil && !errors.Is(err, application.ErrExcluded) {
		return guardFlash(err), nil
	}
	id, _, err := s.Apps.Choose(ctx, u.ID, j.JobID)
	if err != nil {
		return "", err
	}
	if app, err := s.Apps.Get(ctx, u.ID, id); err == nil && app.State == application.Queued && app.PlaceAt == nil {
		return "flash.jobs.waits_plan", nil
	}
	return "flash.jobs.started", nil
}

// jobLeave drops a job, or takes that back. A planned application goes with it; the row of the agent page swaps in place.
func (s *Server) jobLeave(w http.ResponseWriter, r *http.Request, u *identity.User) {
	id, ok := s.jobID(w, r, u)
	if !ok {
		return
	}
	ctx, undo := r.Context(), r.PostFormValue("undo") != ""
	j, err := s.Jobs.Detail(ctx, u.ID, id)
	if errors.Is(err, matching.ErrNotFound) {
		s.notFound(w, r, u)
		return
	}
	key := "flash.jobs.left"
	switch {
	case err != nil:
	case undo:
		key, err = s.unskip(ctx, u, j, true)
	default:
		err = s.Apps.SkipJob(ctx, u.ID, id)
	}
	moved := errors.Is(err, application.ErrTransition) || errors.Is(err, application.ErrConflict)
	if err != nil && !moved {
		s.failed(w, r, u, err)
		return
	}
	if partial(r) && !moved {
		snap, err := s.Profile.Get(ctx, u.ID)
		if err != nil {
			s.failed(w, r, u, err)
			return
		}
		s.render(w, r, http.StatusOK, views.PlanItem(views.PlanRow{JobID: id, Title: j.Title, Left: !undo,
			Company: strings.Join(nonEmpty(j.Company, jobRow(ctx, j.Item, time.Now()).Place(ctx)), ", "), Why: whyLine(ctx, snap, j)}))
		return
	}
	if moved {
		key = "flash.apps.moved_on_failed"
	}
	s.flash(w, key)
	seeOther(w, r, localBack(cmp.Or(r.PostFormValue("back"), "/jobs/"+strconv.FormatInt(id, 10))))
}

// jobsMany starts or leaves out the jobs picked in the list, or takes back what was left out, and says what came of it.
func (s *Server) jobsMany(w http.ResponseWriter, r *http.Request, u *identity.User) {
	if u == nil {
		http.Redirect(w, r, "/login", http.StatusSeeOther)
		return
	}
	ctx, do := r.Context(), r.PostFormValue("do")
	count, last := map[string]int{}, ""
	var changed []int64
	for _, v := range r.PostForm["job"][:min(len(r.PostForm["job"]), matching.PageSizes[len(matching.PageSizes)-1])] {
		id, err := strconv.ParseInt(v, 10, 64)
		if err != nil {
			continue
		}
		j, err := s.Jobs.Detail(ctx, u.ID, id)
		if errors.Is(err, matching.ErrNotFound) {
			continue
		}
		key := ""
		if err == nil {
			switch do {
			case "apply":
				if key = "jobs.now.hand"; !jobRow(ctx, j.Item, time.Now()).ByHand {
					key, err = s.jobApply(ctx, u, j)
				}
			case "undo":
				key, err = s.unskip(ctx, u, j, false)
			default:
				key, err = "flash.jobs.left", s.Apps.SkipJob(ctx, u.ID, id)
			}
		}
		if errors.Is(err, application.ErrTransition) || errors.Is(err, application.ErrConflict) {
			key, err = "flash.apps.moved_on_failed", nil
		}
		if err != nil {
			s.failed(w, r, u, err)
			return
		}
		count[key]++
		last = key
		if key == "flash.jobs.left" {
			changed = append(changed, id)
		}
	}
	back, _ := url.Parse(r.PostFormValue("back"))
	if back == nil {
		back = &url.URL{}
	}
	s.renderJobs(w, r, u, http.StatusOK, parseListQuery(back.Query()), func(d *views.JobsData) {
		if last != "" {
			d.Done = &views.JobsDone{Text: manyWords(ctx, count, last), Undo: changed}
		}
	})
}

// manyWords says what came of the picked jobs: the message of the one when they all went the same way, else a count
// of each.
func manyWords(ctx context.Context, count map[string]int, last string) string {
	if len(count) == 1 && count[last] == 1 {
		return T(ctx, last)
	}
	var out []string
	other := 0
	for key, n := range count {
		if !slices.Contains([]string{"flash.jobs.started", "flash.jobs.waits_plan", "flash.jobs.left", "flash.jobs.listed"}, key) {
			other += n
		}
	}
	for _, k := range []string{"started", "waits_plan", "left", "listed"} {
		if n := count["flash.jobs."+k]; n > 0 {
			out = append(out, T(ctx, "jobs.many."+k, "n", n))
		}
	}
	if other > 0 {
		out = append(out, T(ctx, "jobs.many.not", "n", other))
	}
	return strings.Join(out, " ")
}

// unskip lets the agent take a job again that the user had dropped.
func (s *Server) unskip(ctx context.Context, u *identity.User, j matching.Detail, plan bool) (key string, err error) {
	if key = "flash.jobs.back"; !plan || s.Apps.CheckGuard(ctx, u.ID, j.JobID) != nil {
		key, plan = "flash.jobs.listed", false
	}
	if err = s.Apps.Unskip(ctx, u.ID, j.JobID, plan); errors.Is(err, application.ErrNotFound) {
		err = application.ErrTransition // it was never left out
	}
	return key, err
}

// jobHand makes the folder for a site that only lets people in: an application the user sends by hand.
func (s *Server) jobHand(w http.ResponseWriter, r *http.Request, u *identity.User) {
	id, ok := s.jobID(w, r, u)
	if !ok {
		return
	}
	appID, _, err := s.Apps.Queue(r.Context(), u.ID, id)
	if err == nil {
		_, err = s.Apps.Fire(r.Context(), u.ID, appID, application.EvPark, application.ActorUser, map[string]any{"reason": "external: the site only lets people in"})
	}
	if err != nil && !errors.Is(err, application.ErrTransition) && !errors.Is(err, application.ErrConflict) {
		s.failed(w, r, u, err)
		return
	}
	if appID == uuid.Nil {
		s.flash(w, "flash.apps.moved_on_failed")
		http.Redirect(w, r, "/jobs/"+strconv.FormatInt(id, 10), http.StatusSeeOther)
		return
	}
	http.Redirect(w, r, "/applications/"+appID.String(), http.StatusSeeOther) //nolint:gosec // an ID on this site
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
	case errors.Is(err, application.ErrClosed):
		return "flash.jobs.not_started.closed"
	case errors.Is(err, application.ErrPlan):
		return planUsedKey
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
	skill := posted(r)("skill")
	if skill == "" || len(skill) > 100 {
		http.Error(w, "invalid skill", http.StatusBadRequest)
		return
	}
	if err := s.addSkills(r.Context(), u, []string{skill}); err != nil {
		s.failed(w, r, u, err)
		return
	}
	if !partial(r) {
		http.Redirect(w, r, "/jobs/"+strconv.FormatInt(id, 10), http.StatusSeeOther)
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
		http.Redirect(w, r, "/jobs/"+strconv.FormatInt(id, 10), http.StatusSeeOther)
		return
	}
	j, err := s.Jobs.Detail(r.Context(), u.ID, id)
	if err != nil {
		s.failed(w, r, u, err)
		return
	}
	s.render(w, r, http.StatusOK, views.CVPicker(s.cvChoice(r.Context(), u.ID, j)))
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

// byMail reports a job that takes applications by mail.
func byMail(j matching.Detail) bool { return applymode.Of(j.URL, j.ApplyURL) == applymode.Email }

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
		ByHand:    applymode.Of(it.URL, it.ApplyURL) != applymode.Form,
		Age:       age,
		Score:     it.Score,
		No:        it.Decision == matching.Skip,
		Fixed:     it.Blocked && !it.Skipped,
	}
}

// usualPay is what full-time jobs of a title's occupation pay in Germany.
func usualPay(title string) views.UsualPay {
	u, ok := pay.Of(title)
	if !ok {
		return views.UsualPay{}
	}
	return views.UsualPay{Field: u.Field, Amount: u.Median, Year: pay.Year, URL: pay.URL}
}

// inGermany reports a job whose places are all in Germany, or that names none but Germany as its region.
func inGermany(location string) bool {
	areas := places.JobAreas(location)
	return len(areas) > 0 && !slices.ContainsFunc(areas, func(a places.Area) bool { return len(a.Countries) != 1 || a.Countries[0] != "DE" })
}

// formatSalary is a yearly salary in words, "" when the posting names none.
func formatSalary(ctx context.Context, from, to int, currency string) string {
	sign := map[string]string{"USD": "$", "GBP": "£", "CHF": "CHF"}[currency]
	if sign == "" {
		sign = "€"
	}
	money := func(n int) string { return views.Amount(ctx, strconv.Itoa(n)) }
	switch {
	case from <= 0 && to <= 0:
		return ""
	case from > 0 && to > 0 && from != to:
		return T(ctx, "salary.range", "from", money(from), "to", money(to), "sign", sign)
	case from > 0 && to <= 0:
		return T(ctx, "salary.from", "from", money(from), "sign", sign)
	case from <= 0:
		return T(ctx, "salary.to", "to", money(to), "sign", sign)
	}
	return T(ctx, "salary.one", "n", money(from), "sign", sign)
}

// reasonText translates a reason; levels and languages in its parameters are translated too.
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

// importJob adds a job by the link of its posting and opens it.
func (s *Server) importJob(w http.ResponseWriter, r *http.Request, u *identity.User) {
	if u == nil {
		http.Redirect(w, r, "/login", http.StatusSeeOther)
		return
	}
	if s.Discovery == nil {
		s.failed(w, r, u, errors.New("discovery service unavailable"))
		return
	}
	rawURL := posted(r)("url")
	imp, err := s.Discovery.ImportJob(r.Context(), u.ID, rawURL)
	if err != nil {
		s.Logger.WarnContext(r.Context(), "job import failed", "url", rawURL, "err", err)
		s.renderJobs(w, r, u, http.StatusUnprocessableEntity, parseListQuery(nil), func(d *views.JobsData) {
			d.URL, d.Problem = rawURL, T(r.Context(), importErrorKey(err))
		})
		return
	}
	// The job page says whether the job was known: a job found elsewhere measures the sources (#674).
	s.flash(w, "flash.import."+string(imp.Outcome))
	http.Redirect(w, r, "/jobs/"+strconv.FormatInt(imp.JobID, 10), http.StatusSeeOther)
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
