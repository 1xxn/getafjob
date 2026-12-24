package web

import (
	"cmp"
	"context"
	"errors"
	"net/http"
	"slices"
	"strconv"
	"strings"

	"github.com/1xxn/getafjob/internal/application"
	"github.com/1xxn/getafjob/internal/identity"
	"github.com/1xxn/getafjob/internal/matching"
	"github.com/1xxn/getafjob/internal/profile"
	"github.com/1xxn/getafjob/internal/profile/cvimport"
	"github.com/1xxn/getafjob/internal/web/views"
)

// oldSetupSteps lead bookmarks of the earlier assistants to the step that holds their fields now.
var oldSetupSteps = map[string]string{"contact": "check", "work": "check", "history": "check", "profile": "check", "search": "check",
	"matches": "start", "automation": "start", "done": "start"}

// setupStart resumes the onboarding where something is still open.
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
	step := "check"
	switch {
	case setupDone(snap):
		step = "start"
	case snap.Version == 0 && len(snap.Preferences.Titles) == 0:
		step = "cv"
	}
	http.Redirect(w, r, "/setup/"+step, http.StatusSeeOther)
}

// setupDone reports whether the autopilot could start: it knows what to look for and who applies.
func setupDone(snap profile.Snapshot) bool {
	pe := snap.Profile.Personal
	return len(snap.Preferences.Titles) > 0 && pe.FirstName != "" && pe.LastName != "" && pe.Email != ""
}

// setupPage shows one step with the stored data.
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
	s.renderSetup(w, r, u, step, http.StatusOK, nil)
}

// renderSetup shows a step; f replaces the stored values after an error.
func (s *Server) renderSetup(w http.ResponseWriter, r *http.Request, u *identity.User, step string, status int, f *views.Form) {
	ctx := r.Context()
	snap, err := s.Profile.Get(ctx, u.ID)
	if err != nil {
		s.failed(w, r, u, err)
		return
	}
	d := views.SetupData{Name: u.DisplayName, Step: step}
	switch step {
	case "cv":
		d.CVs, err = s.readableCVs(ctx, u)
	case "check":
		d.Form = checkForm(snap, u.Email)
		d.Skills = len(snap.Profile.Skills)
		if s.Stations != nil {
			work, werr := s.Stations.WorkExperiences(ctx, u.ID)
			edu, eerr := s.Stations.Educations(ctx, u.ID)
			d.Positions, d.Degrees, err = len(work), len(edu), errors.Join(werr, eerr)
		}
		cvs, cerr := s.readableCVs(ctx, u)
		d.Read, err = len(cvs) > 0, errors.Join(err, cerr)
	case "start":
		var st application.Settings
		if st, err = s.settings(ctx, u); err != nil {
			break
		}
		if !st.On() {
			st.Level = application.LevelAutonomous
		}
		d.Mail, d.Model = s.Identity.MailEnabled(), s.Public.Model
		d.Form = views.Form{Values: map[string]string{"mode": string(st.Level), "daily_limit": strconv.Itoa(st.DailyLimit)},
			Checks: map[string]bool{"mandate": st.Mandate != nil, "assist": st.Assist != nil, "mail_needs_you": true}}
		if s.Apps != nil {
			d.Fits, err = s.Apps.Reach(ctx, u.ID, st.MinScore)
		}
	}
	if err != nil {
		s.failed(w, r, u, err)
		return
	}
	if f != nil {
		d.Form = *f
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

// checkForm holds what the second step shows. A first search starts from the profile: the current title and the city
// are the likeliest answers.
func checkForm(snap profile.Snapshot, email string) views.Form {
	p := snap.Preferences
	if first := firstSearch(snap); len(first.Titles)+len(first.Locations) > 0 {
		p.Titles, p.Locations = first.Titles, first.Locations
	}
	f := lookForForm(p)
	pe, wk := snap.Profile.Personal, snap.Profile.Work
	places, _ := wk.MayWork()
	for k, v := range map[string]string{"first_name": pe.FirstName, "last_name": pe.LastName, "email": cmp.Or(pe.Email, email), "phone": pe.Phone,
		"city": pe.City, "country": pe.Country, "notice_period": wk.NoticePeriod, "salary_expectation": wk.SalaryExpectation,
		"work_countries": joinLines(slices.DeleteFunc(slices.Clone(places), func(p string) bool { return p == euCountries }))} {
		f.Values[k] = v
	}
	f.Checks["work_eu"] = slices.Contains(places, euCountries)
	return f
}

// firstSearch is the search a profile suggests when the user has none yet: the current title when it is a known
// role, and the city. Empty when the user saved a search before.
func firstSearch(snap profile.Snapshot) profile.Preferences {
	var p profile.Preferences
	if len(snap.Preferences.Titles) > 0 || len(snap.Preferences.Locations) > 0 {
		return p
	}
	if t := strings.TrimSpace(snap.Profile.Work.CurrentTitle); matching.IsKnownRole(t) {
		p.Titles = []string{t}
	}
	if c := strings.TrimSpace(snap.Profile.Personal.City); c != "" {
		p.Locations = []string{c}
	}
	return p
}

// setupSave stores a step and moves on; errors show the step again with the typed values.
func (s *Server) setupSave(w http.ResponseWriter, r *http.Request, u *identity.User) {
	if u == nil {
		http.Redirect(w, r, "/login", http.StatusSeeOther)
		return
	}
	switch r.PathValue("step") {
	case "check":
		s.setupSaveCheck(w, r, u)
	case "start":
		s.setupSaveStart(w, r, u)
	default:
		s.notFound(w, r, u)
	}
}

func (s *Server) setupInvalid(w http.ResponseWriter, r *http.Request, u *identity.User, step string, errs []profile.FieldError) {
	f := posted(r)
	f.Errors = fieldErrors(r, &profile.ValidationError{Fields: errs})
	f.Notice, f.Failed = views.T(r.Context(), "profile.invalid"), true
	s.renderSetup(w, r, u, step, http.StatusUnprocessableEntity, &f)
}

func (s *Server) setupSaveCheck(w http.ResponseWriter, r *http.Request, u *identity.User) {
	snap, err := s.Profile.Get(r.Context(), u.ID)
	if err != nil {
		s.failed(w, r, u, err)
		return
	}
	v := func(name string) string { return strings.TrimSpace(r.PostFormValue(name)) }
	p := snap.Profile
	pe, wk := &p.Personal, &p.Work
	pe.FirstName, pe.LastName, pe.Email, pe.Phone, pe.City, pe.Country = v("first_name"), v("last_name"), v("email"), v("phone"), v("city"), v("country")
	wk.NoticePeriod, wk.SalaryExpectation = v("notice_period"), v("salary_expectation")
	readVisaFree(r, wk)
	prefs := snap.Preferences
	prefs.Titles, prefs.Locations = profile.Lines(v("titles")), profile.Lines(v("locations"))
	prefs.Remote = v("remote") == "on"

	errs := append(p.Validate(), prefs.Validate()...)
	if len(prefs.Titles) == 0 {
		errs = append(errs, profile.FieldError{Field: "titles", Code: "profile.error.required"})
	}
	if len(errs) > 0 {
		s.setupInvalid(w, r, u, "check", errs)
		return
	}
	if err = s.Profile.SaveProfile(r.Context(), u.ID, p, snap.Version); err == nil {
		err = s.Profile.SavePreferences(r.Context(), u.ID, prefs)
	}
	if err != nil {
		s.failed(w, r, u, err)
		return
	}
	http.Redirect(w, r, "/setup/start", http.StatusSeeOther)
}

// setupSaveStart starts the autopilot: mode, mandate and limit are stored and Today shows what happens. The search
// began when the titles were saved.
func (s *Server) setupSaveStart(w http.ResponseWriter, r *http.Request, u *identity.User) {
	ctx := r.Context()
	st, err := s.settings(ctx, u)
	if err != nil {
		s.failed(w, r, u, err)
		return
	}
	st, bad := s.readMode(r, st)
	if len(bad) > 0 {
		errs := make([]profile.FieldError, len(bad))
		for i, name := range bad {
			errs[i] = profile.FieldError{Field: name, Code: "profile.error.invalid"}
		}
		s.setupInvalid(w, r, u, "start", errs)
		return
	}
	st.Paused = nil
	err = s.Apps.SaveSettings(ctx, u.ID, st)
	if err == nil && s.Notify != nil && s.Identity.MailEnabled() {
		err = s.mailNeedsYou(ctx, u, r.PostFormValue("mail_needs_you") == "on")
	}
	if err != nil {
		s.failed(w, r, u, err)
		return
	}
	http.Redirect(w, r, "/", http.StatusSeeOther)
}

func (s *Server) mailNeedsYou(ctx context.Context, u *identity.User, on bool) error {
	np, err := s.notifyPreferences(ctx, u)
	if err != nil {
		return err
	}
	np.EmailNeedsInput, np.EmailApprovals = on, on
	np.EmailEnabled = np.AnyEmailEvent()
	return s.Notify.SavePreferences(ctx, np)
}

// setupCVUpload stores an uploaded CV and fills the profile from it.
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
		s.setupImport(w, r, u, doc.ID.String())
		return
	}
	if key := uploadErrorKey(err); key != "" {
		s.setupCVFailed(w, r, u, key)
		return
	}
	s.failed(w, r, u, err)
}

func (s *Server) setupCVFailed(w http.ResponseWriter, r *http.Request, u *identity.User, key string) {
	s.renderSetup(w, r, u, "cv", http.StatusUnprocessableEntity, &views.Form{Notice: views.T(r.Context(), key), Failed: true})
}

func (s *Server) setupCVImport(w http.ResponseWriter, r *http.Request, u *identity.User) {
	if u == nil {
		http.Redirect(w, r, "/login", http.StatusSeeOther)
		return
	}
	s.setupImport(w, r, u, r.PathValue("id"))
}

func (s *Server) setupImport(w http.ResponseWriter, r *http.Request, u *identity.User, rawID string) {
	r.SetPathValue("id", rawID)
	id, ok := docID(r)
	if !ok || s.Importer == nil {
		http.Redirect(w, r, "/setup/check", http.StatusSeeOther)
		return
	}
	_, err := s.Importer.Import(r.Context(), u.ID, id)
	switch {
	case err == nil:
		http.Redirect(w, r, "/setup/check", http.StatusSeeOther)
	case errors.Is(err, profile.ErrNotFound):
		s.notFound(w, r, u)
	case errors.Is(err, cvimport.ErrNoText):
		s.setupCVFailed(w, r, u, "documents.import_no_text")
	case errors.Is(err, profile.ErrFileType), errors.Is(err, profile.ErrFileTooLarge):
		s.setupCVFailed(w, r, u, "documents.import_unreadable")
	default:
		s.failed(w, r, u, err)
	}
}

// uploadErrorKey says why a file was refused; empty for any other error.
func uploadErrorKey(err error) string {
	switch {
	case errors.Is(err, profile.ErrFileTooLarge):
		return "documents.error.size"
	case errors.Is(err, profile.ErrTooManyFiles):
		return "documents.error.count"
	case errors.Is(err, profile.ErrFileType):
		return "documents.error.type"
	}
	return ""
}
