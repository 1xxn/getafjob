package web

import (
	"cmp"
	"context"
	"errors"
	"maps"
	"net/http"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/google/uuid"

	"github.com/1xxn/getafjob/internal/application"
	"github.com/1xxn/getafjob/internal/documents"
	"github.com/1xxn/getafjob/internal/identity"
	"github.com/1xxn/getafjob/internal/matching"
	"github.com/1xxn/getafjob/internal/platform/places"
	"github.com/1xxn/getafjob/internal/profile"
	"github.com/1xxn/getafjob/internal/profile/cvimport"
	"github.com/1xxn/getafjob/internal/web/views"
	"github.com/1xxn/getafjob/internal/wishes"
)

// The setup: the CV, what it leads to, then one question per screen. Every answer is stored at once, so the way can be
// left and taken up again; every question has a default and can be skipped.

const (
	setupCookie = "setup" // the screen to go on with
	setupAsks   = 12      // technologies asked about
)

// oldSetupSteps lead bookmarks of the earlier assistants to the screen that holds their fields now.
var oldSetupSteps = map[string]string{"contact": "found", "work": "start", "history": "found", "profile": "found", "check": "found", "search": "look",
	"matches": "found", "automation": "apply", "done": "apply"}

// setupStart goes on where the setup was left.
func (s *Server) setupStart(w http.ResponseWriter, r *http.Request, u *identity.User) {
	if u == nil {
		http.Redirect(w, r, "/login", http.StatusSeeOther)
		return
	}
	snap, err := s.Profile.Get(r.Context(), u.ID)
	if err != nil {
		s.failed(w, r, u, err)
		return
	}
	step := "look"
	if snap.Version == 0 && len(snap.Preferences.Titles) == 0 {
		step = "cv"
	} else if c, err := r.Cookie(setupCookie); err == nil && slices.Contains(views.SetupSteps, c.Value) {
		step = c.Value
	} else if setupDone(snap) {
		step = "apply"
	}
	http.Redirect(w, r, "/setup/"+step, http.StatusSeeOther) //nolint:gosec // G710: a step of the list
}

// setupDone reports whether the agent could start: it knows what to look for and who applies.
func setupDone(snap profile.Snapshot) bool {
	pe := snap.Profile.Personal
	return len(snap.Preferences.Titles) > 0 && pe.FirstName != "" && pe.LastName != "" && pe.Email != ""
}

func (s *Server) setupPage(w http.ResponseWriter, r *http.Request, u *identity.User) {
	if u == nil {
		http.Redirect(w, r, "/login", http.StatusSeeOther)
		return
	}
	step := r.PathValue("step")
	if to, ok := oldSetupSteps[step]; ok {
		http.Redirect(w, r, "/setup/"+to, http.StatusMovedPermanently)
		return
	}
	if !slices.Contains(views.SetupSteps, step) {
		s.notFound(w, r, u)
		return
	}
	http.SetCookie(w, &http.Cookie{Name: setupCookie, Value: step, Path: "/setup", MaxAge: laterAge, HttpOnly: true, Secure: true, SameSite: http.SameSiteLaxMode})
	s.renderSetup(w, r, u, step, http.StatusOK, nil)
}

// setupWay are the screens this user sees: stories only when there is something to show.
func (s *Server) setupWay(ctx context.Context, u *identity.User) ([]string, []profile.Story, error) {
	stories, err := s.storyDrafts(ctx, u)
	if err != nil {
		return nil, nil, err
	}
	way := slices.Clone(views.SetupSteps)
	if len(stories) == 0 {
		way = slices.DeleteFunc(way, func(x string) bool { return x == "stories" })
	}
	if s.Papers == nil {
		way = slices.DeleteFunc(way, func(x string) bool { return x == "papers" })
	}
	return way, stories, nil
}

// storyDrafts are the user's stories, or what the CV suggests for the topics without one.
func (s *Server) storyDrafts(ctx context.Context, u *identity.User) ([]profile.Story, error) {
	snap, err := s.Profile.Get(ctx, u.ID)
	if err != nil {
		return nil, err
	}
	var work []profile.WorkExperience
	var edu []profile.EducationStation
	if s.Stations != nil {
		if work, err = s.Stations.WorkExperiences(ctx, u.ID); err != nil {
			return nil, err
		}
		if edu, err = s.Stations.Educations(ctx, u.ID); err != nil {
			return nil, err
		}
	}
	drafts := profile.DraftStories(snap.Profile, snap.Preferences.Titles, work, edu, string(views.Locale(ctx)))
	var out []profile.Story
	for _, topic := range profile.StoryTopics {
		st := story(ctx, snap.Profile, topic)
		if i := slices.IndexFunc(drafts, func(d profile.Story) bool { return d.Topic == topic }); st.Text == "" && i >= 0 {
			st = drafts[i]
		}
		if st.Text != "" {
			out = append(out, st)
		}
	}
	return out, nil
}

// renderSetup shows a screen; f replaces the stored values after an error.
func (s *Server) renderSetup(w http.ResponseWriter, r *http.Request, u *identity.User, step string, status int, change func(*views.SetupData)) {
	ctx := r.Context()
	m, err := s.mine(ctx, u)
	if err != nil {
		s.failed(w, r, u, err)
		return
	}
	d := views.SetupData{Name: u.DisplayName, Step: step, First: m.snap.Profile.Personal.FirstName}
	var stories []profile.Story
	if d.Steps, stories, err = s.setupWay(ctx, u); err != nil {
		s.failed(w, r, u, err)
		return
	}
	if !slices.Contains(d.Steps, step) {
		http.Redirect(w, r, "/setup/apply", http.StatusSeeOther)
		return
	}
	switch step {
	case "cv":
		d.CVs, err = s.readableCVs(ctx, u)
	case "found":
		err = s.setupFound(ctx, u, m, unsureValues(r), &d)
	case "look":
		err = s.setupLook(ctx, u, m, &d)
	case "pay":
		err = s.setupPay(ctx, u, m, &d)
	case "start":
		d.Form = m.form(ctx, "start")
	case "permit":
		d.Form = m.form(ctx, "permit")
		if _, known := m.snap.Profile.Work.MayWork(); !known && livesInEU(m.snap.Profile.Personal) {
			d.Suggested, d.Form.Checks["work_eu"] = places.CountryName(m.snap.Profile.Personal.Home(), string(views.Locale(ctx))), true
		}
	case "skills":
		d.Known = m.skills()
		d.Form = m.form(ctx, "settled")
		err = s.skillAsks(ctx, u, m.snap.Profile, &d)
	case "stories":
		for _, x := range stories {
			d.Stories = append(d.Stories, views.StoryRow{Topic: x.Topic, Text: x.Text})
		}
	case "papers":
		err = s.setupPapers(ctx, u, &d)
	case "apply":
		d.Form, err = s.applyForm(ctx, u)
		if d.Form.Values["mode"] == "" {
			d.Form.Values["mode"] = "first" // answers are seen before anything goes out alone
		}
	}
	if err != nil {
		s.failed(w, r, u, err)
		return
	}
	if change != nil {
		change(&d)
	}
	if step == "found" && partial(r) && r.Method == http.MethodGet {
		s.render(w, r, status, views.FoundPart(d))
		return
	}
	s.render(w, r, status, views.SetupPage(d))
}

// readableCVs are the uploaded CVs whose text can be read.
func (s *Server) readableCVs(ctx context.Context, u *identity.User) ([]views.DocumentRow, error) {
	if s.Documents == nil {
		return nil, nil
	}
	docs, err := s.Documents.List(ctx, u.ID)
	if err != nil {
		return nil, err
	}
	var out []views.DocumentRow
	for _, d := range docs {
		if d.Kind == profile.KindCV && (d.Mime == profile.MimePDF || d.Mime == profile.MimeDOCX) {
			out = append(out, views.DocumentRow{ID: d.ID.String(), Name: d.Name})
		}
	}
	return out, nil
}

// unsureCookie names the values of the CV read last that need a look: keys only, never a value.
const unsureCookie = "setup-check"

var unsureKey = regexp.MustCompile(`^((experience|education)\.\d{1,2}|[a-z_]{1,20})$`)

// keepUnsure remembers what the reader was not sure of until the user has seen it.
func keepUnsure(w http.ResponseWriter, cv cvimport.ParsedCV) {
	var keys []string
	for _, f := range cv.Open() {
		key := f.Key
		if parts := strings.Split(key, "."); len(parts) == 3 { // experience.0.dates: the station needs a look
			key = parts[0] + "." + parts[1]
		}
		if f.Key != key && f.State == cvimport.Missing || !unsureKey.MatchString(key) || slices.Contains(keys, key) {
			continue // a detail the CV never had is no doubt about the station
		}
		keys = append(keys, key)
	}
	http.SetCookie(w, &http.Cookie{Name: unsureCookie, Value: strings.Join(keys, "|"), Path: "/setup", MaxAge: laterAge, HttpOnly: true, Secure: true, SameSite: http.SameSiteLaxMode})
}

func unsureValues(r *http.Request) []string {
	c, err := r.Cookie(unsureCookie)
	if err != nil {
		return nil
	}
	return slices.DeleteFunc(strings.Split(c.Value, "|"), func(k string) bool { return !unsureKey.MatchString(k) })
}

// checked are the facts the setup asks for when the CV does not say them for sure. The years of experience are always
// shown: letters and forms name them.
var checked = []string{"first_name", "last_name", "phone", "city", "country", "years_total", "linkedin"}

// setupFound shows what fits and what the CV says; open are the values the reader is not sure of.
func (s *Server) setupFound(ctx context.Context, u *identity.User, m mine, open []string, d *views.SetupData) error {
	p := m.snap.Profile
	unsure := append(p.Missing(), open...)
	for _, a := range profile.SetupAsks(p) {
		unsure = append(unsure, strings.TrimPrefix(a.Key, "personal."))
	}
	for _, f := range checked {
		if f == "years_total" || slices.Contains(unsure, f) {
			d.Check = append(d.Check, f)
		}
	}
	if s.Stations != nil {
		work, err := s.Stations.WorkExperiences(ctx, u.ID)
		if err != nil {
			return err
		}
		edu, err := s.Stations.Educations(ctx, u.ID)
		if err != nil {
			return err
		}
		for i, x := range work {
			row := experienceRow(x)
			row.Unsure = slices.Contains(open, "experience."+strconv.Itoa(i))
			d.Work = append(d.Work, row)
		}
		for i, x := range edu {
			row := educationRow(x)
			row.Unsure = slices.Contains(open, "education."+strconv.Itoa(i))
			d.Education = append(d.Education, row)
		}
	}
	d.Form = m.form(ctx, "contact")
	d.Form.Values["years_total"] = p.Work.YearsTotal
	d.Read = readLine(ctx, p)
	if s.Jobs == nil {
		return nil
	}
	l, err := s.Jobs.List(ctx, u.ID, matching.Filter{Decisions: []matching.Decision{matching.Match}, Sort: "match", Page: 1})
	if err != nil {
		return err
	}
	d.Fits = l.Total
	d.Comparing = len(l.Counts) == 0 && l.LeftOut == 0 && len(m.snap.Preferences.Titles) > 0
	seen := map[string]bool{}
	for _, it := range l.Items {
		if !seen[it.Company] && len(d.Jobs) < 3 { // three companies say more than one three times
			seen[it.Company] = true
			d.Jobs = append(d.Jobs, jobRow(ctx, it, time.Now()))
		}
	}
	return nil
}

// readLine is what the CV says, in a line: Backend Engineer, 7 years of experience, above all Go and Kubernetes.
func readLine(ctx context.Context, p profile.Profile) string {
	var out []string
	if p.Work.CurrentTitle != "" {
		out = append(out, p.Work.CurrentTitle)
	}
	if n, err := strconv.Atoi(p.Work.YearsTotal); err == nil {
		out = append(out, T(ctx, "me.years", "n", n))
	}
	if len(p.Skills) > 0 {
		out = append(out, T(ctx, "setup.found.skills", "what", views.SentenceList(ctx, p.Skills[:min(3, len(p.Skills))])))
	}
	if len(out) == 0 {
		return ""
	}
	return strings.Join(out, ", ") + "."
}

func (s *Server) setupLook(ctx context.Context, u *identity.User, m mine, d *views.SetupData) error {
	d.CanTell = s.Looks != nil
	d.Form = m.form(ctx, "look")
	for k, v := range m.form(ctx, "place").Values {
		d.Form.Values[k] = v
	}
	d.Form.Checks["remote"] = m.snap.Preferences.Remote || len(m.snap.Preferences.Titles) == 0
	if !d.CanTell {
		return nil
	}
	look, err := s.look(ctx, u, m.snap)
	if err != nil {
		return err
	}
	d.Sentence = lookSentence(ctx, look)
	d.Understood, d.Unknown = understood(ctx, d.Sentence)
	return nil
}

// lookSentence says a search the way people write it, so that reading it gives the same search.
func lookSentence(ctx context.Context, l wishes.Look) string {
	if len(l.Titles) == 0 {
		return ""
	}
	places := slices.Clone(l.Places)
	if l.Remote {
		places = append(places, "remote")
	}
	out := orList(ctx, l.Titles)
	if len(places) > 0 {
		out += ", " + orList(ctx, places)
	}
	if l.OfficeDays != nil {
		out += ", " + T(ctx, "search.office", "n", *l.OfficeDays)
	}
	if l.MinSalary > 0 {
		out += ", " + T(ctx, "search.salary", "n", views.Amount(ctx, strconv.Itoa(l.MinSalary)))
	}
	out += "."
	var no []string
	for _, k := range l.NotKinds {
		no = append(no, T(ctx, "kind."+string(k)))
	}
	if no = append(no, l.NotTitles...); len(no) > 0 {
		out += " " + T(ctx, "setup.look.no", "what", orList(ctx, no))
	}
	return out
}

// understood is what a sentence about the whole search means, as chips, and the parts nobody understood.
func understood(ctx context.Context, sentence string) (chips, unknown []string) {
	res := wishes.Parse(sentence, wishes.Options{Now: time.Now().In(views.Zone(ctx)), Fresh: true})
	order := []wishes.Field{wishes.Titles, wishes.Places, wishes.Remote, wishes.Regions} // what and where first
	slices.SortStableFunc(res.Changes, func(a, b wishes.Change) int {
		at := func(f wishes.Field) int {
			if i := slices.Index(order, f); i >= 0 {
				return i
			}
			return len(order)
		}
		return cmp.Compare(at(a.Field), at(b.Field))
	})
	for _, c := range res.Changes {
		switch {
		case c.Field == wishes.Titles && c.Op != wishes.Drop && c.Value != "":
			chips = append(chips, c.Value)
		case c.Field == wishes.Places && c.Op != wishes.Drop && c.Value != "":
			chips = append(chips, placeWords(ctx, c.Value))
		default:
			chips = append(chips, views.UpperFirst(changeWords(ctx, c)))
		}
	}
	return chips, res.Unknown
}

// setupRead shows what the sentence means while the user writes it.
func (s *Server) setupRead(w http.ResponseWriter, r *http.Request, u *identity.User) {
	if u == nil {
		http.Error(w, "unauthorized", http.StatusUnauthorized)
		return
	}
	chips, unknown := understood(r.Context(), posted(r)("text"))
	s.render(w, r, http.StatusOK, views.Understood(chips, unknown))
}

// salaries are what the fitting jobs that name one pay: the middle half of them; zero when too few do.
func (s *Server) salaries(ctx context.Context, u *identity.User) (from, to int, err error) {
	if s.Jobs == nil {
		return 0, 0, nil
	}
	l, err := s.Jobs.List(ctx, u.ID, matching.Filter{Decisions: []matching.Decision{matching.Match, matching.Maybe}, MinSalary: 1, Sort: "match", Page: 1, ItemsOnly: true})
	if err != nil {
		return 0, 0, err
	}
	var pays []int
	for _, it := range l.Items {
		if it.SalaryCurrency != "" && it.SalaryCurrency != "EUR" {
			continue
		}
		pay := (it.SalaryMin + it.SalaryMax) / 2
		if it.SalaryMin <= 0 || it.SalaryMax <= 0 {
			pay = max(it.SalaryMin, it.SalaryMax)
		}
		if pay >= 20_000 && pay <= 400_000 { // a year, not an hour or a day
			pays = append(pays, pay)
		}
	}
	if len(pays) < 5 {
		return 0, 0, nil
	}
	slices.Sort(pays)
	round := func(n int) int { return (n + 500) / 1000 * 1000 }
	return round(pays[len(pays)/4]), round(pays[len(pays)*3/4]), nil
}

func (s *Server) setupPay(ctx context.Context, u *identity.User, m mine, d *views.SetupData) error {
	d.Form = m.form(ctx, "pay")
	if ts := m.snap.Preferences.Titles; len(ts) > 0 && (m.snap.Profile.Personal.Home() == "DE" || slices.ContainsFunc(m.snap.Preferences.Locations, inGermany)) {
		d.Usual = usualPay(ts[0])
	}
	from, to, err := s.salaries(ctx, u)
	if err != nil {
		return err
	}
	have, ok := profile.ReadSalary(m.snap.Profile.Work.SalaryExpectation)
	if !ok {
		have = ""
	}
	if from > 0 && to > from {
		d.From, d.To = from, to
		named := (from + to) / 2000 * 1000
		if n, err := strconv.Atoi(have); err == nil {
			named = n // what the user said before is one of the choices
		} else if have == profile.Negotiable {
			named = 0
			d.Form.Values["amount"] = have
		} else if have != "" {
			named = 0
			d.Form.Values["amount"] = "other"
		}
		for _, n := range []int{from, named, to} {
			if n > 0 && !slices.Contains(d.Amounts, n) {
				d.Amounts = append(d.Amounts, n)
			}
		}
		slices.Sort(d.Amounts)
		if named > 0 {
			d.Form.Values["amount"] = strconv.Itoa(named)
		}
	}
	return nil
}

// skillAsks are what the user may have worked with: what their jobs ask for, and the kinds of work and AI tools forms ask
// about and CVs seldom name. What the CV shows is marked.
func (s *Server) skillAsks(ctx context.Context, u *identity.User, p profile.Profile, d *views.SetupData) error {
	var work []profile.WorkExperience
	if s.Stations != nil {
		var err error
		if work, err = s.Stations.WorkExperiences(ctx, u.ID); err != nil {
			return err
		}
	}
	shown := profile.Shown(p, work)
	seen := map[string]bool{}
	add := func(list *[]views.SkillAsk, name, label string) {
		if key := strings.ToLower(name); !seen[key] {
			seen[key] = true
			*list = append(*list, views.SkillAsk{Name: name, Label: label, Shown: shown(name)})
		}
	}
	for _, a := range profile.SetupAsks(p) {
		for _, o := range a.Options {
			switch a.Key {
			case "skills.practices":
				add(&d.Kinds, o, practiceName(ctx, o))
			case "skills.ai":
				add(&d.Tools, o, o)
			}
		}
	}
	if s.Foresight == nil {
		return nil
	}
	asks, err := s.Foresight.SkillAsks(ctx, u.ID, setupAsks)
	for _, a := range asks {
		add(&d.Asks, a.Name, a.Name)
	}
	return err
}

// practiceName is a kind of work in the reader's language; the profile keeps the English name.
func practiceName(ctx context.Context, name string) string {
	key := "practice." + strings.NewReplacer(" ", "_", "-", "_").Replace(strings.ToLower(name))
	if w := T(ctx, key); w != key {
		return w
	}
	return name
}

// livesInEU reports a home in a country whose people may work in the whole EU.
func livesInEU(p profile.Personal) bool { return places.InEU(p.Home()) }

// setupSave stores the answer of a screen and moves on; what is wrong shows the screen again.
func (s *Server) setupSave(w http.ResponseWriter, r *http.Request, u *identity.User) {
	if u == nil {
		http.Redirect(w, r, "/login", http.StatusSeeOther)
		return
	}
	step := r.PathValue("step")
	if !slices.Contains(views.SetupSteps, step) || step == "cv" {
		s.notFound(w, r, u)
		return
	}
	ctx := r.Context()
	m, err := s.mine(ctx, u)
	if err != nil {
		s.failed(w, r, u, err)
		return
	}
	var errs []profile.FieldError
	switch step {
	case "found":
		errs, err = s.saveFound(r, u, m)
	case "look":
		errs, err = s.saveLook(r, u, m)
	case "pay":
		old := m
		v := posted(r)
		pick := func(name string) string {
			if a := v("amount"); a != "" && a != "other" {
				return a
			}
			return v(name)
		}
		if errs = readFacts(pick, map[string]*string{"salary_expectation": &m.snap.Profile.Work.SalaryExpectation}); len(errs) == 0 {
			err = s.saveMine(ctx, u, old, m)
		}
	case "start", "permit":
		old := m
		if step == "permit" {
			errs = readVisaFree(r, &m.snap.Profile.Work)
			m.snap.Profile.Work.WillingToRelocate = profile.ParseTri(posted(r)("relocate"))
			if posted(r)("work_eu") == "on" && livesInEU(m.snap.Profile.Personal) {
				m.snap.Profile.Work.NeedsSponsorship = profile.No // may work where they live
			}
		} else {
			errs = readStart(r, &m.snap.Profile.Work)
		}
		if len(errs) == 0 {
			err = s.saveMine(ctx, u, old, m)
		}
	case "skills":
		err = s.saveKnowledge(r, u)
	case "stories":
		err = s.saveStories(r, u)
	case "papers":
		if s.Papers != nil {
			err = s.Papers.SetOptions(ctx, u.ID, documents.Options{TailorCV: r.PostFormValue("tailor_cv") == "on", Letters: r.PostFormValue("letters") == "on"})
		}
	case "apply":
		s.setupApply(w, r, u, m)
		return
	}
	if len(errs) == 0 {
		errs = invalidFields(err)
	}
	if len(errs) > 0 {
		s.renderSetup(w, r, u, step, http.StatusUnprocessableEntity, func(d *views.SetupData) { typed(r, d, errs) })
		return
	}
	if err != nil {
		s.failed(w, r, u, err)
		return
	}
	way, _, err := s.setupWay(ctx, u)
	if err != nil {
		s.failed(w, r, u, err)
		return
	}
	next := way[min(slices.Index(way, step)+1, len(way)-1)]
	http.Redirect(w, r, "/setup/"+next, http.StatusSeeOther) //nolint:gosec // G710: a step of the list
}

// typed puts what the user typed back into the screen, with what is wrong about it.
func typed(r *http.Request, d *views.SetupData, errs []profile.FieldError) {
	for k := range r.PostForm {
		d.Form.Values[k] = r.PostForm.Get(k)
		if d.Form.Checks != nil {
			d.Form.Checks[k] = r.PostForm.Get(k) == "on"
		}
	}
	d.Form.Errors = fieldErrors(r.Context(), errs)
	d.Problem = T(r.Context(), "me.invalid")
	if v := r.PostForm.Get("text"); v != "" {
		d.Sentence = v
		d.Understood, d.Unknown = understood(r.Context(), v)
	}
}

// saveFound stores the facts the CV left open; an empty one stays open.
func (s *Server) saveFound(r *http.Request, u *identity.User, m mine) ([]profile.FieldError, error) {
	old, v := m, posted(r)
	for _, f := range checked {
		val := v(f)
		switch {
		case f == "years_total" && r.PostForm.Has(f):
			if _, code := profile.ReadFact("work."+f, val); code != "" {
				return []profile.FieldError{{Field: f, Code: code}}, nil
			}
			m.snap.Profile.Work.YearsTotal = val
		case val != "":
			if _, code := profile.ReadFact("personal."+f, val); code != "" {
				return []profile.FieldError{{Field: f, Code: code}}, nil
			}
			m.snap.Profile.SetFact("personal."+f, val)
		}
	}
	m.snap.Profile.Personal.Email = cmp.Or(m.snap.Profile.Personal.Email, u.Email)
	return nil, s.saveMine(r.Context(), u, old, m)
}

// saveLook stores what to look for, from the sentence or, without the module for it, from the lists.
func (s *Server) saveLook(r *http.Request, u *identity.User, m mine) ([]profile.FieldError, error) {
	ctx, v := r.Context(), posted(r)
	if s.Looks == nil {
		old := m
		if errs := m.apply(r, "look"); len(errs) > 0 {
			return errs, nil
		}
		m.snap.Preferences.ExcludeTitles = old.snap.Preferences.ExcludeTitles
		m.snap.Preferences.Locations, m.snap.Preferences.Remote = profile.Lines(r.PostFormValue("locations")), v("remote") == "on"
		return nil, s.saveMine(ctx, u, old, m)
	}
	before, err := s.Looks.Look(ctx, u.ID)
	if err != nil {
		return nil, err
	}
	res := wishes.Parse(v("text"), wishes.Options{Now: time.Now().In(views.Zone(ctx)), Fresh: true})
	after, _ := wishes.Apply(before, res.Changes)
	if !slices.ContainsFunc(res.Changes, func(c wishes.Change) bool { return c.Field == wishes.Titles && c.Op != wishes.Drop }) || len(after.Titles) == 0 {
		return []profile.FieldError{{Field: "text", Code: "setup.look.no_title"}}, nil
	}
	return nil, s.Looks.SaveLook(ctx, u.ID, before, after)
}

// saveKnowledge adds the technologies the user knows. That they have not done the rest is a question of its own: only a
// clear yes settles the profile.
func (s *Server) saveKnowledge(r *http.Request, u *identity.User) error {
	add := slices.DeleteFunc(slices.Clone(r.PostForm["know"]), func(k string) bool { return !slices.Contains(r.PostForm["asked"], k) })
	add = append(add, profile.Lines(r.PostFormValue("new_skills"))...)
	_, years := postedSkills(r)
	return s.changeProfile(r.Context(), u, func(p *profile.Profile) {
		withSkills(p, add)
		p.SkillYears = maps.Clone(p.SkillYears)
		for name, n := range years {
			if p.SkillYears == nil {
				p.SkillYears = map[string]int{}
			}
			p.SkillYears[name] = n
		}
		if v := r.PostFormValue("settled"); v != "" {
			p.Settled = v == "1"
		}
	})
}

// saveStories keeps the stories the user confirmed.
func (s *Server) saveStories(r *http.Request, u *identity.User) error {
	ctx, v := r.Context(), posted(r)
	return s.changeProfile(ctx, u, func(p *profile.Profile) {
		for i := range profile.StoryTopics {
			n := strconv.Itoa(i)
			topic, text := v("topic-"+n), v("story-"+n)
			if !slices.Contains(profile.StoryTopics, topic) {
				continue
			}
			if v("use-"+n) != "on" {
				text = ""
			}
			st := story(ctx, *p, topic)
			st.Text = text
			p.SetStory(st)
		}
	})
}

// setupApply starts the agent. It needs the user's consent, and to know who applies for what.
func (s *Server) setupApply(w http.ResponseWriter, r *http.Request, u *identity.User, m mine) {
	ctx := r.Context()
	if !setupDone(m.snap) {
		step := "found"
		if len(m.snap.Preferences.Titles) == 0 {
			step = "look"
		}
		s.renderSetup(w, r, u, step, http.StatusUnprocessableEntity, func(d *views.SetupData) { d.Problem = T(ctx, "setup.missing."+step) })
		return
	}
	st, err := s.settings(ctx, u)
	if err != nil {
		s.failed(w, r, u, err)
		return
	}
	st, errs := s.readApply(r, st)
	if len(errs) > 0 {
		s.renderSetup(w, r, u, "apply", http.StatusUnprocessableEntity, func(d *views.SetupData) {
			typed(r, d, errs)
			d.Problem = ""
		})
		return
	}
	st.Paused = nil
	if err := s.saveApply(ctx, u, st); err != nil {
		s.failed(w, r, u, err)
		return
	}
	http.SetCookie(w, &http.Cookie{Name: setupCookie, Path: "/setup", MaxAge: -1, HttpOnly: true, Secure: true, SameSite: http.SameSiteLaxMode})
	http.Redirect(w, r, "/", http.StatusSeeOther)
}

// applyForm is how the agent applies: alone, the first ones shown, or each one shown.
func (s *Server) applyForm(ctx context.Context, u *identity.User) (views.Form, error) {
	st, err := s.settings(ctx, u)
	if err != nil {
		return views.Form{}, err
	}
	f := views.Form{Values: map[string]string{"daily_limit": strconv.Itoa(st.DailyLimit), "fit": "good"}, Checks: map[string]bool{"mandate": st.Mandate != nil, "assist": st.Assist != nil, "accounts": st.Accounts}}
	if st.MinScore >= strongFit {
		f.Values["fit"] = "strong"
	}
	switch st.Level {
	case application.LevelAutonomous:
		f.Values["mode"] = "alone"
		if st.FirstLook > 0 {
			f.Values["mode"] = "first"
		}
	case application.LevelApprove:
		f.Values["mode"] = "each"
	default:
	}
	return f, nil
}

// firstLooks is how many applications "show me the first ones" shows.
const firstLooks = 3

// readApply applies the posted way to apply. Saving "the first ones" again does not start their count anew.
func (s *Server) readApply(r *http.Request, st application.Settings) (_ application.Settings, errs []profile.FieldError) {
	v := posted(r)
	switch v("mode") {
	case "alone":
		st.Level, st.FirstLook = application.LevelAutonomous, 0
	case "first":
		if st.Level != application.LevelAutonomous || st.FirstLook == 0 {
			st.Level, st.FirstLook = application.LevelAutonomous, firstLooks
		}
	case "each":
		st.Level, st.FirstLook = application.LevelApprove, 0
	default:
		errs = append(errs, profile.FieldError{Field: "mode", Code: "profile.error.invalid"})
	}
	if raw := v("daily_limit"); raw != "" {
		if n, err := strconv.Atoi(raw); err == nil && n >= 1 && n <= application.MaxDailyLimit {
			st.DailyLimit = n
		} else {
			errs = append(errs, profile.FieldError{Field: "daily_limit", Code: "profile.error.invalid"})
		}
	}
	if st.Mandate = readConsent(r, "mandate", st.Mandate); st.Mandate == nil {
		errs = append(errs, profile.FieldError{Field: "mandate", Code: "consent.needed"})
	}
	st.Accounts = st.Mandate != nil && v("accounts") == "on" // a part of acting for the user, asked for on its own
	return st, errs
}

func (s *Server) saveApply(ctx context.Context, u *identity.User, st application.Settings) error {
	if s.Apps == nil {
		return errors.New("no application service")
	}
	return s.Apps.SaveSettings(ctx, u.ID, st)
}

// readConsent keeps the time the user gave a consent, starts it with a new tick and ends it without one.
func readConsent(r *http.Request, name string, old *time.Time) *time.Time {
	if r.PostFormValue(name) != "on" {
		return nil
	}
	if old != nil {
		return old
	}
	now := time.Now()
	return &now
}

// setupCVUpload stores a CV and fills the profile from it. The script that shows the progress asks for JSON.
func (s *Server) setupCVUpload(w http.ResponseWriter, r *http.Request, u *identity.User) {
	if u == nil {
		http.Redirect(w, r, "/login", http.StatusSeeOther)
		return
	}
	_, name, data, err := readUpload(r)
	var doc profile.Document
	if err == nil {
		doc, err = s.Documents.Upload(r.Context(), u.ID, profile.KindCV, name, data)
	}
	if err == nil {
		s.setupImport(w, r, u, doc.ID)
		return
	}
	if key := uploadErrorKey(err); key != "" {
		s.setupCVFailed(w, r, u, key)
		return
	}
	s.failed(w, r, u, err)
}

func (s *Server) setupCVImport(w http.ResponseWriter, r *http.Request, u *identity.User) {
	if u == nil {
		http.Redirect(w, r, "/login", http.StatusSeeOther)
		return
	}
	id, ok := docID(r)
	if !ok {
		s.notFound(w, r, u)
		return
	}
	s.setupImport(w, r, u, id)
}

func wantsJSON(r *http.Request) bool { return r.Header.Get("Accept") == "application/json" }

func (s *Server) setupCVFailed(w http.ResponseWriter, r *http.Request, u *identity.User, key string) {
	if wantsJSON(r) {
		s.jsonError(w, r, http.StatusUnprocessableEntity, key)
		return
	}
	s.renderSetup(w, r, u, "cv", http.StatusUnprocessableEntity, func(d *views.SetupData) { d.Problem = T(r.Context(), key) })
}

func (s *Server) setupImport(w http.ResponseWriter, r *http.Request, u *identity.User, id uuid.UUID) {
	if s.Importer != nil {
		cv, _, err := s.Importer.Import(r.Context(), u.ID, id)
		switch {
		case err == nil:
			keepUnsure(w, cv)
			err = s.firstSearch(r.Context(), u, cvimport.ProposeTitles(cv))
		case errors.Is(err, profile.ErrNotFound):
			s.notFound(w, r, u)
			return
		case errors.Is(err, cvimport.ErrNoText):
			s.setupCVFailed(w, r, u, "document.error.no_text")
			return
		case errors.Is(err, cvimport.ErrLocked):
			s.setupCVFailed(w, r, u, "document.error.locked")
			return
		case errors.Is(err, profile.ErrFileType), errors.Is(err, profile.ErrFileTooLarge):
			s.setupCVFailed(w, r, u, "document.error.unreadable")
			return
		}
		if err != nil {
			s.failed(w, r, u, err)
			return
		}
	}
	if wantsJSON(r) {
		writeJSON(w, http.StatusOK, map[string]string{"next": "/setup/found"})
		return
	}
	http.Redirect(w, r, "/setup/found", http.StatusSeeOther)
}

// firstSearch starts the search with what the CV suggests, so that fitting jobs show before the first question. What
// the user said before stays.
func (s *Server) firstSearch(ctx context.Context, u *identity.User, titles []string) error {
	snap, err := s.Profile.Get(ctx, u.ID)
	if err != nil {
		return err
	}
	now := snap
	now.Profile.Personal.Email = cmp.Or(snap.Profile.Personal.Email, u.Email)
	if p := &now.Preferences; len(p.Titles)+len(p.Locations) == 0 {
		p.Titles = titles
		if t := strings.TrimSpace(snap.Profile.Work.CurrentTitle); len(p.Titles) == 0 && matching.IsKnownRole(t) {
			p.Titles = []string{t}
		}
		if c := strings.TrimSpace(snap.Profile.Personal.City); c != "" {
			p.Locations = []string{c}
		}
		p.Remote = true
	}
	return s.saveProfile(ctx, u, snap, now)
}
