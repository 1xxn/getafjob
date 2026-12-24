package web

import (
	"context"
	"errors"
	"net/http"
	"reflect"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/1xxn/getafjob/internal/application"
	"github.com/1xxn/getafjob/internal/identity"
	"github.com/1xxn/getafjob/internal/matching"
	"github.com/1xxn/getafjob/internal/profile"
	"github.com/1xxn/getafjob/internal/web/views"
)

// How selective the autopilot is: the score a job needs, on the scale of the fit words (views.ScoreLabel).
const (
	strongFit = 80
	goodFit   = 60
)

// euCountries is how a profile says "the EU, the EEA and Switzerland" (profile.Work.WorkCountries).
const euCountries = "EU"

// settings are the user's settings. An error never turns into the defaults: a page saved on top of them would
// overwrite what the user chose.
func (s *Server) settings(ctx context.Context, u *identity.User) (application.Settings, error) {
	if s.Apps == nil {
		return application.DefaultSettings, nil
	}
	return s.Apps.Settings(ctx, u.ID)
}

// autopilotState is the autopilot in one line: what it did in the last 24 hours, does now and does next.
func (s *Server) autopilotState(ctx context.Context, u *identity.User) (views.AutopilotState, error) {
	a := views.AutopilotState{Mode: "off"}
	st, err := s.settings(ctx, u)
	if err != nil {
		return a, err
	}
	a.Limit = st.DailyLimit
	switch {
	case st.On() && st.Paused != nil:
		a.Mode = "paused"
	case st.On():
		a.Mode = "on"
	}
	if s.Apps == nil {
		return a, nil
	}
	use, err := s.Apps.Usage(ctx, u.ID)
	if err != nil {
		return a, err
	}
	a.Sent, a.Month, a.PerMonth = use.Today, use.Month, use.PerMonth
	if c := views.ShellFrom(ctx).Counts; c != nil {
		if n := c(); n != nil {
			a.Running = n.Running
		}
	}
	queue, err := s.Apps.QueueItems(ctx, u.ID)
	if err != nil {
		return a, err
	}
	if i := slices.IndexFunc(queue, func(q application.QueueItem) bool { return !q.Paused }); i >= 0 {
		a.Next = strings.Trim(queue[i].Title+", "+queue[i].Company, ", ")
	}
	return a, nil
}

func (s *Server) autopilotPage(w http.ResponseWriter, r *http.Request, u *identity.User) {
	if u == nil {
		http.Redirect(w, r, "/login", http.StatusSeeOther)
		return
	}
	snap, err := s.Profile.Get(r.Context(), u.ID)
	if err != nil {
		s.failed(w, r, u, err)
		return
	}
	blocked, err := s.blocklist(r.Context(), u)
	if err != nil {
		s.failed(w, r, u, err)
		return
	}
	st, err := s.settings(r.Context(), u)
	if err != nil {
		s.failed(w, r, u, err)
		return
	}
	s.renderAutopilot(w, r, u, http.StatusOK, autopilotForm(snap, st, blocked))
}

func (s *Server) renderAutopilot(w http.ResponseWriter, r *http.Request, u *identity.User, status int, f views.Form) {
	ctx := r.Context()
	d := views.AutopilotData{Name: u.DisplayName, Form: f, Model: s.Public.Model}
	st, err := s.settings(ctx, u)
	if err == nil {
		d.State, err = s.autopilotState(ctx, u)
	}
	if err != nil {
		s.failed(w, r, u, err)
		return
	}
	d.Mandate, d.Assist = st.Mandate, st.Assist
	if s.Apps != nil {
		if d.Strong, err = s.Apps.Reach(ctx, u.ID, strongFit); err == nil {
			d.Good, err = s.Apps.Reach(ctx, u.ID, goodFit)
		}
		if err != nil {
			s.failed(w, r, u, err)
			return
		}
	}
	s.render(w, r, status, views.AutopilotPage(d))
}

func (s *Server) blocklist(ctx context.Context, u *identity.User) ([]matching.BlocklistItem, error) {
	if s.Jobs == nil {
		return nil, nil
	}
	return s.Jobs.Blocklist(ctx, u.ID)
}

func patterns(items []matching.BlocklistItem, kind string) []string {
	var out []string
	for _, b := range items {
		if b.Kind == kind {
			out = append(out, b.Pattern)
		}
	}
	return out
}

// lookForForm are the wishes both the autopilot page and the onboarding show.
func lookForForm(p profile.Preferences) views.Form {
	salary := ""
	if p.MinSalary > 0 {
		salary = strconv.Itoa(p.MinSalary)
	}
	return views.Form{Values: map[string]string{"titles": joinLines(p.Titles), "locations": joinLines(p.Locations), "min_salary": salary,
		"exclude_titles": joinLines(p.ExcludeTitles), "remote_regions": joinLines(p.RemoteRegions)},
		Checks: map[string]bool{"remote": p.Remote}}
}

func autopilotForm(snap profile.Snapshot, st application.Settings, blocked []matching.BlocklistItem) views.Form {
	f := lookForForm(snap.Preferences)
	pe, wk := snap.Profile.Personal, snap.Profile.Work
	fit := "good"
	if st.MinScore >= strongFit {
		fit = "strong"
	}
	places, _ := wk.MayWork()
	for k, v := range map[string]string{"mode": string(st.Level), "daily_limit": strconv.Itoa(st.DailyLimit), "fit": fit,
		"exclude_companies": joinLines(patterns(blocked, "company")), "exclude_words": joinLines(patterns(blocked, "keyword")),
		"work_countries": joinLines(slices.DeleteFunc(slices.Clone(places), func(p string) bool { return p == euCountries })),
		"office_days":    wk.OfficeDays, "travel": wk.Travel, "willing_to_relocate": string(wk.WillingToRelocate), "heard_from": wk.HeardFrom,
		"salutation": pe.Salutation, "birth_date": pe.BirthDate, "nationality": pe.Nationality} {
		f.Values[k] = v
	}
	f.Checks["mandate"], f.Checks["assist"], f.Checks["work_eu"] = st.Mandate != nil, st.Assist != nil, slices.Contains(places, euCountries)
	f.Checks["diversity_self"], f.Checks["talent_pool"] = snap.Preferences.Diversity == "answer", snap.Preferences.TalentPool
	for key, values := range profile.StatementValues {
		name := strings.TrimPrefix(key, "statement.")
		f.Values[name], _, _ = snap.Profile.Fact(key)
		f.Checks[name] = f.Values[name] == values[0]
	}
	return f
}

// readStatements applies the statements: a tick stands for the only value there is, a choice for its own.
func readStatements(r *http.Request, p *profile.Profile) {
	for key, values := range profile.StatementValues {
		v := strings.TrimSpace(r.PostFormValue(strings.TrimPrefix(key, "statement.")))
		if len(values) == 1 && v == "on" {
			v = values[0]
		}
		p.SetFact(key, v)
	}
}

// posted reads a form for showing it again with its errors.
func posted(r *http.Request) views.Form {
	f := views.Form{Values: map[string]string{}, Checks: map[string]bool{}, Errors: map[string]string{}}
	for k := range r.PostForm {
		f.Values[k], f.Checks[k] = r.PostForm.Get(k), r.PostForm.Get(k) == "on"
	}
	return f
}

// readLookFor applies the posted wishes to p; ok is false when the salary is not a number.
func readLookFor(r *http.Request, p profile.Preferences) (_ profile.Preferences, ok bool) {
	p.Titles, p.Locations = profile.Lines(r.PostFormValue("titles")), profile.Lines(r.PostFormValue("locations"))
	p.Remote, p.MinSalary = r.PostFormValue("remote") == "on", 0
	if v := strings.TrimSpace(r.PostFormValue("min_salary")); v != "" {
		n, err := strconv.Atoi(v)
		if err != nil {
			return p, false
		}
		p.MinSalary = n
	}
	return p, true
}

// readVisaFree reads where the user may work without a visa, the EU by its tick and other countries by name, and
// brings the older yes/no answer about the EU in line with it.
func readVisaFree(r *http.Request, wk *profile.Work) {
	wk.WorkCountries = profile.Lines(r.PostFormValue("work_countries"))
	switch {
	case r.PostFormValue("work_eu") == "on":
		wk.WorkCountries, wk.WorkAuthorizedEU = append([]string{euCountries}, wk.WorkCountries...), profile.Yes
	case len(wk.WorkCountries) > 0:
		wk.WorkAuthorizedEU = profile.No
	case wk.WorkAuthorizedEU == profile.Yes:
		wk.WorkAuthorizedEU = profile.Unknown
	}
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

// readMode applies the posted mode, daily limit and consents; it returns the fields that are wrong.
func (s *Server) readMode(r *http.Request, st application.Settings) (application.Settings, []string) {
	var bad []string
	switch m := application.Level(r.PostFormValue("mode")); m {
	case application.LevelSuggest, application.LevelApprove, application.LevelAutonomous:
		st.Level = m
	default:
		bad = append(bad, "mode")
	}
	if n, err := strconv.Atoi(strings.TrimSpace(r.PostFormValue("daily_limit"))); err == nil && n >= 1 && n <= application.MaxDailyLimit {
		st.DailyLimit = n
	} else {
		bad = append(bad, "daily_limit")
	}
	st.Mandate = readConsent(r, "mandate", st.Mandate)
	if s.Public.Model { // without a model the page does not ask
		st.Assist = readConsent(r, "assist", st.Assist)
	}
	return st, bad
}

// autopilotSave stores the whole page: mode, wishes, selectivity and what may be answered alone.
func (s *Server) autopilotSave(w http.ResponseWriter, r *http.Request, u *identity.User) {
	if u == nil {
		http.Redirect(w, r, "/login", http.StatusSeeOther)
		return
	}
	ctx := r.Context()
	snap, err := s.Profile.Get(ctx, u.ID)
	if err != nil {
		s.failed(w, r, u, err)
		return
	}
	v := func(name string) string { return strings.TrimSpace(r.PostFormValue(name)) }
	st, err := s.settings(ctx, u)
	if err != nil {
		s.failed(w, r, u, err)
		return
	}
	st, bad := s.readMode(r, st)
	// A score set in between stays as long as its fit word does.
	switch strong := v("fit") == "strong"; {
	case strong && st.MinScore < strongFit:
		st.MinScore = strongFit
	case !strong && (st.MinScore < goodFit || st.MinScore >= strongFit):
		st.MinScore = goodFit
	}
	prefs, ok := readLookFor(r, snap.Preferences)
	if !ok {
		bad = append(bad, "min_salary")
	}
	prefs.ExcludeTitles, prefs.RemoteRegions = profile.Lines(v("exclude_titles")), profile.Lines(v("remote_regions"))
	prefs.TalentPool, prefs.Diversity = v("talent_pool") == "on", "decline"
	if v("diversity_self") == "on" {
		prefs.Diversity = "answer"
	}
	p := snap.Profile
	readVisaFree(r, &p.Work)
	readStatements(r, &p)
	p.Work.OfficeDays, p.Work.Travel, p.Work.HeardFrom = v("office_days"), v("travel"), v("heard_from")
	p.Work.WillingToRelocate = profile.ParseTri(v("willing_to_relocate"))
	p.Personal.Salutation, p.Personal.BirthDate, p.Personal.Nationality = v("salutation"), v("birth_date"), v("nationality")

	errs := append(prefs.Validate(), p.Validate()...)
	for _, name := range bad {
		errs = append(errs, profile.FieldError{Field: name, Code: "profile.error.invalid"})
	}
	if len(errs) > 0 {
		f := posted(r)
		f.Errors = fieldErrors(r, &profile.ValidationError{Fields: errs})
		f.Notice, f.Failed = views.T(ctx, "profile.invalid"), true
		s.renderAutopilot(w, r, u, http.StatusUnprocessableEntity, f)
		return
	}
	if err = s.saveAutopilot(ctx, u, snap, p, prefs, st); err == nil {
		err = s.saveBlocklist(ctx, u, map[string][]string{"company": profile.Lines(v("exclude_companies")), "keyword": profile.Lines(v("exclude_words"))})
	}
	if err != nil {
		s.failed(w, r, u, err)
		return
	}
	s.flash(w, "flash.saved")
	http.Redirect(w, r, "/autopilot", http.StatusSeeOther)
}

// saveAutopilot stores what changed; every save ranks the jobs or plans the applications anew.
func (s *Server) saveAutopilot(ctx context.Context, u *identity.User, snap profile.Snapshot, p profile.Profile, prefs profile.Preferences, st application.Settings) error {
	if !reflect.DeepEqual(p, snap.Profile) {
		if err := s.Profile.SaveProfile(ctx, u.ID, p, snap.Version); err != nil {
			return err
		}
	}
	if !reflect.DeepEqual(prefs, snap.Preferences) {
		if err := s.Profile.SavePreferences(ctx, u.ID, prefs); err != nil {
			return err
		}
	}
	if s.Apps == nil {
		return nil
	}
	return s.Apps.SaveSettings(ctx, u.ID, st)
}

// saveBlocklist makes the hidden companies and words the given ones.
func (s *Server) saveBlocklist(ctx context.Context, u *identity.User, want map[string][]string) error {
	have, err := s.blocklist(ctx, u)
	if err != nil {
		return err
	}
	for _, b := range have {
		if !slices.Contains(want[b.Kind], b.Pattern) {
			if err := s.Jobs.RemoveBlocklist(ctx, u.ID, b.ID); err != nil {
				return err
			}
		}
	}
	for kind, list := range want {
		for _, p := range list {
			if !slices.Contains(patterns(have, kind), p) {
				if err := s.Jobs.AddBlocklist(ctx, u.ID, kind, p); err != nil {
					return err
				}
			}
		}
	}
	return nil
}

// autopilotPause pauses the autopilot or lets it go on; nothing else changes.
func (s *Server) autopilotPause(w http.ResponseWriter, r *http.Request, u *identity.User) {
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
	key := "flash.autopilot.on"
	st.Paused = nil
	if r.PostFormValue("on") == "1" {
		now := time.Now()
		st.Paused, key = &now, "flash.autopilot.paused"
	}
	if err := s.Apps.SaveSettings(r.Context(), u.ID, st); err != nil {
		s.failed(w, r, u, err)
		return
	}
	s.flash(w, key)
	http.Redirect(w, r, localBack(r.PostFormValue("back")), http.StatusSeeOther) //nolint:gosec // localBack keeps only paths on this site
}
