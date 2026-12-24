package web

import (
	"context"
	"errors"
	"net/http"
	"slices"
	"strconv"
	"strings"

	"github.com/google/uuid"

	"github.com/1xxn/getafjob/internal/identity"
	"github.com/1xxn/getafjob/internal/profile"
	"github.com/1xxn/getafjob/internal/web/views"
)

func joinLines(vs []string) string { return strings.Join(vs, "\n") }

func profileForm(snap profile.Snapshot) views.Form {
	p := snap.Profile
	langs := make([]string, len(p.Languages))
	for i, l := range p.Languages {
		langs[i] = strings.TrimSpace(l.Name + ": " + l.Level)
		langs[i] = strings.TrimSuffix(langs[i], ":")
	}
	pe, w := p.Personal, p.Work
	return views.Form{
		Version: strconv.FormatInt(snap.Version, 10),
		Values: map[string]string{
			"first_name": pe.FirstName, "last_name": pe.LastName, "email": pe.Email, "phone": pe.Phone,
			"street": pe.Street, "postal_code": pe.PostalCode, "city": pe.City, "country": pe.Country,
			"linkedin": pe.LinkedIn, "github": pe.GitHub, "website": pe.Website, "pronouns": pe.Pronouns,
			"current_title": w.CurrentTitle, "current_employer": w.CurrentEmployer, "years_total": w.YearsTotal,
			"years_relevant": w.YearsRelevant, "notice_period": w.NoticePeriod, "earliest_start": w.EarliestStart,
			"salary_expectation": w.SalaryExpectation, "workplace_preferred": w.WorkplacePreferred,
			"drivers_license": w.DriversLicense, "summary": p.Summary, "skills": joinLines(p.Skills),
			"needs_sponsorship": string(w.NeedsSponsorship),
			"languages":         joinLines(langs), "certifications": joinLines(p.Certifications),
		},
	}
}

// readProfile applies the form to p; experience and education are not on this form and stay as they are.
func readProfile(r *http.Request, p profile.Profile) profile.Profile {
	v := func(name string) string { return strings.TrimSpace(r.PostFormValue(name)) }
	pe, wk := p.Personal, p.Work // what this form does not show stays as it is
	p.Personal = profile.Personal{FirstName: v("first_name"), LastName: v("last_name"), Email: v("email"), Phone: v("phone"),
		Street: v("street"), PostalCode: v("postal_code"), City: v("city"), Country: v("country"), LinkedIn: v("linkedin"),
		GitHub: v("github"), Website: v("website"), Pronouns: v("pronouns"),
		Salutation: pe.Salutation, BirthDate: pe.BirthDate, Nationality: pe.Nationality}
	p.Work = profile.Work{CurrentTitle: v("current_title"), CurrentEmployer: v("current_employer"), YearsTotal: v("years_total"),
		YearsRelevant: v("years_relevant"), NoticePeriod: v("notice_period"), EarliestStart: v("earliest_start"),
		SalaryExpectation: v("salary_expectation"), WorkplacePreferred: v("workplace_preferred"),
		DriversLicense: v("drivers_license"), NeedsSponsorship: profile.ParseTri(r.PostFormValue("needs_sponsorship")),
		WorkAuthorizedEU: wk.WorkAuthorizedEU, WillingToRelocate: wk.WillingToRelocate,
		WorkCountries: wk.WorkCountries, OfficeDays: wk.OfficeDays, Travel: wk.Travel, HeardFrom: wk.HeardFrom}
	p.Summary = strings.TrimSpace(r.PostFormValue("summary"))
	p.Skills = profile.Lines(r.PostFormValue("skills"))
	p.Certifications = profile.Lines(r.PostFormValue("certifications"))
	p.Languages = nil
	for _, l := range strings.Split(r.PostFormValue("languages"), "\n") {
		name, level, _ := strings.Cut(l, ":")
		if name = strings.TrimSpace(name); name != "" {
			p.Languages = append(p.Languages, profile.Language{Name: name, Level: strings.TrimSpace(level)})
		}
	}
	return p
}

// fieldErrors translates validation errors for the form.
func fieldErrors(r *http.Request, err error) map[string]string {
	var ve *profile.ValidationError
	if !errors.As(err, &ve) {
		return nil
	}
	out := map[string]string{}
	for _, f := range ve.Fields {
		if _, ok := out[f.Field]; !ok {
			out[f.Field] = views.T(r.Context(), f.Code)
		}
	}
	return out
}

func (s *Server) stationRows(ctx context.Context, userID uuid.UUID) ([]views.ProfileExperienceRow, []views.ProfileEducationRow, error) {
	if s.Stations == nil {
		return nil, nil, nil
	}
	works, err := s.Stations.WorkExperiences(ctx, userID)
	if err != nil {
		return nil, nil, err
	}
	edus, err := s.Stations.Educations(ctx, userID)
	if err != nil {
		return nil, nil, err
	}
	expRows := make([]views.ProfileExperienceRow, len(works))
	for i, w := range works {
		expRows[i] = views.ProfileExperienceRow{
			ID:                 w.ID.String(),
			Company:            w.Company,
			Title:              w.Title,
			Location:           w.Location,
			WorkplaceType:      w.WorkplaceType,
			StartDate:          w.StartDate,
			EndDate:            w.EndDate,
			IsCurrent:          w.IsCurrent,
			DescriptionBullets: strings.Join(w.DescriptionBullets, "\n"),
			SortOrder:          w.SortOrder,
		}
	}
	eduRows := make([]views.ProfileEducationRow, len(edus))
	for i, e := range edus {
		eduRows[i] = views.ProfileEducationRow{
			ID:           e.ID.String(),
			Institution:  e.Institution,
			Degree:       e.Degree,
			FieldOfStudy: e.FieldOfStudy,
			StartDate:    e.StartDate,
			EndDate:      e.EndDate,
			IsCurrent:    e.IsCurrent,
			Grade:        e.Grade,
			SortOrder:    e.SortOrder,
		}
	}
	return expRows, eduRows, nil
}

func (s *Server) profilePage(w http.ResponseWriter, r *http.Request, u *identity.User) {
	if u == nil {
		http.Redirect(w, r, "/login", http.StatusSeeOther)
		return
	}
	s.renderProfile(w, r, u, http.StatusOK, nil, nil)
}

// profileInvalid shows the page with a message; a reload stays on the profile.
func (s *Server) profileInvalid(w http.ResponseWriter, r *http.Request, u *identity.User, status int, key string) {
	w.Header().Set("HX-Replace-Url", "/profile")
	s.renderProfile(w, r, u, status, &views.Form{Notice: views.T(r.Context(), key), Failed: true}, nil)
}

// renderProfile shows the profile; f carries a message and, after an error in the facts, the typed values, draft an
// answer that was not saved.
func (s *Server) renderProfile(w http.ResponseWriter, r *http.Request, u *identity.User, status int, f *views.Form, draft *views.AnswerRow) {
	ctx := r.Context()
	snap, err := s.Profile.Get(ctx, u.ID)
	if err != nil {
		s.failed(w, r, u, err)
		return
	}
	_, visa := snap.Profile.Work.MayWork()
	d := views.ProfileData{Name: u.DisplayName, Form: profileForm(snap), Missing: snap.Profile.Missing(), MissingVisa: !visa, Placeholders: profile.Placeholders, Draft: draft}
	if f != nil {
		if f.Values != nil {
			d.Form.Values = f.Values
		}
		d.Form.Notice, d.Form.Failed, d.Form.Errors = f.Notice, f.Failed, f.Errors
	}
	d.Form.Values["open"] = r.URL.Query().Get("open")
	if d.Work, d.Education, err = s.stationRows(ctx, u.ID); err == nil {
		if d.Documents, err = s.documentRows(ctx, u); err == nil {
			d.Answers, err = s.answerRows(ctx, u)
		}
	}
	if err != nil {
		s.failed(w, r, u, err)
		return
	}
	s.render(w, r, status, views.ProfilePage(d))
}

// profileFacts fills the facts the top of the page asks for; what was left empty stays open.
func (s *Server) profileFacts(w http.ResponseWriter, r *http.Request, u *identity.User) {
	if u == nil {
		http.Redirect(w, r, "/login", http.StatusSeeOther)
		return
	}
	snap, err := s.Profile.Get(r.Context(), u.ID)
	if err != nil {
		s.failed(w, r, u, err)
		return
	}
	p := snap.Profile
	for _, name := range p.Missing() {
		v := strings.TrimSpace(r.PostFormValue(name))
		if v != "" && !p.SetFact("personal."+name, v) {
			p.SetFact("work."+name, v)
		}
	}
	if r.PostFormValue("visa") == "1" {
		readVisaFree(r, &p.Work)
	}
	switch err := s.Profile.SaveProfile(r.Context(), u.ID, p, snap.Version); {
	case err == nil:
		s.flash(w, "flash.saved")
		http.Redirect(w, r, "/profile", http.StatusSeeOther)
	case errors.Is(err, profile.ErrInvalid):
		f := profileForm(profile.Snapshot{Profile: p, Version: snap.Version})
		f.Errors, f.Notice, f.Failed = fieldErrors(r, err), views.T(r.Context(), "profile.invalid"), true
		w.Header().Set("HX-Replace-Url", "/profile")
		s.renderProfile(w, r, u, http.StatusUnprocessableEntity, &f, nil)
	case errors.Is(err, profile.ErrConflict):
		s.profileInvalid(w, r, u, http.StatusConflict, "profile.conflict")
	default:
		s.failed(w, r, u, err)
	}
}

// stationFailed shows the profile again when a station was refused for a reason the user can fix (an empty or too
// long entry, the station limit); other errors fail the request.
func (s *Server) stationFailed(w http.ResponseWriter, r *http.Request, u *identity.User, err error) {
	var ve *profile.ValidationError
	switch {
	case errors.Is(err, profile.ErrTooManyStations):
		s.profileInvalid(w, r, u, http.StatusUnprocessableEntity, "profile.station.too_many")
	case errors.As(err, &ve):
		s.profileInvalid(w, r, u, http.StatusUnprocessableEntity, "profile.station.invalid")
	default:
		s.failed(w, r, u, err)
	}
}

// profileSave stores the form without a script; with one it saves itself.
func (s *Server) profileSave(w http.ResponseWriter, r *http.Request, u *identity.User) {
	if u == nil {
		http.Redirect(w, r, "/login", http.StatusSeeOther)
		return
	}
	snap, err := s.Profile.Get(r.Context(), u.ID)
	if err != nil {
		s.failed(w, r, u, err)
		return
	}
	version, _ := strconv.ParseInt(r.PostFormValue("version"), 10, 64)
	p := readProfile(r, snap.Profile)
	err = s.Profile.SaveProfile(r.Context(), u.ID, p, version)
	switch {
	case err == nil:
		s.flash(w, "flash.saved")
		http.Redirect(w, r, "/profile", http.StatusSeeOther)
	case errors.Is(err, profile.ErrInvalid):
		f := profileForm(profile.Snapshot{Profile: p, Version: version})
		f.Errors, f.Notice, f.Failed = fieldErrors(r, err), views.T(r.Context(), "profile.invalid"), true
		s.renderProfile(w, r, u, http.StatusUnprocessableEntity, &f, nil)
	case errors.Is(err, profile.ErrConflict):
		s.profileInvalid(w, r, u, http.StatusConflict, "profile.conflict")
	default:
		s.failed(w, r, u, err)
	}
}

// Positions and degrees share their handlers; kind is "experience" or "education".

func (s *Server) stationID(w http.ResponseWriter, r *http.Request, u *identity.User) (uuid.UUID, bool) {
	if u == nil {
		http.Redirect(w, r, "/login", http.StatusSeeOther)
		return uuid.Nil, false
	}
	id := uuid.Nil
	var err error
	if v := r.PathValue("id"); v != "" {
		id, err = uuid.Parse(v)
	}
	if err != nil || s.Stations == nil {
		s.notFound(w, r, u)
		return uuid.Nil, false
	}
	return id, true
}

func (s *Server) saveStation(r *http.Request, u *identity.User, kind string, id uuid.UUID) (uuid.UUID, error) {
	if kind == "experience" {
		return s.Stations.SaveWorkExperience(r.Context(), u.ID, readExperience(r, id))
	}
	return s.Stations.SaveEducation(r.Context(), u.ID, readEducation(r, id))
}

// stationSave adds an entry (no id) or stores one without a script.
func (s *Server) stationSave(kind string) func(http.ResponseWriter, *http.Request, *identity.User) {
	return func(w http.ResponseWriter, r *http.Request, u *identity.User) {
		id, ok := s.stationID(w, r, u)
		if !ok {
			return
		}
		if _, err := s.saveStation(r, u, kind, id); err != nil {
			s.stationFailed(w, r, u, err)
			return
		}
		s.flash(w, "flash.saved")
		http.Redirect(w, r, "/profile#"+stationPart(kind), http.StatusSeeOther)
	}
}

func stationPart(kind string) string {
	if kind == "experience" {
		return "stations"
	}
	return "education"
}

// stationStep moves an entry up or down, or deletes it.
func (s *Server) stationStep(kind string) func(http.ResponseWriter, *http.Request, *identity.User) {
	return func(w http.ResponseWriter, r *http.Request, u *identity.User) {
		id, ok := s.stationID(w, r, u)
		if !ok {
			return
		}
		var err error
		switch step := r.PathValue("step"); {
		case step == "delete" && kind == "experience":
			err = s.Stations.DeleteWorkExperience(r.Context(), u.ID, id)
		case step == "delete":
			err = s.Stations.DeleteEducation(r.Context(), u.ID, id)
		case step != "up" && step != "down":
			s.notFound(w, r, u)
			return
		case kind == "experience":
			err = s.Stations.MoveWorkExperience(r.Context(), u.ID, id, step)
		default:
			err = s.Stations.MoveEducation(r.Context(), u.ID, id, step)
		}
		if err != nil {
			s.failed(w, r, u, err)
			return
		}
		http.Redirect(w, r, "/profile#"+stationPart(kind), http.StatusSeeOther)
	}
}

// readExperience reads a position from its form.
func readExperience(r *http.Request, id uuid.UUID) profile.WorkExperience {
	v := func(name string) string { return strings.TrimSpace(r.PostFormValue(name)) }
	return profile.WorkExperience{ID: id, Title: v("title"), Company: v("company"), Location: v("location"),
		WorkplaceType: v("workplace_type"), StartDate: v("start_date"), EndDate: v("end_date"),
		IsCurrent: r.PostFormValue("is_current") == "on", DescriptionBullets: profile.Lines(r.PostFormValue("bullets"))}
}

// readEducation reads a degree from its form.
func readEducation(r *http.Request, id uuid.UUID) profile.EducationStation {
	v := func(name string) string { return strings.TrimSpace(r.PostFormValue(name)) }
	return profile.EducationStation{ID: id, Degree: v("degree"), Institution: v("institution"), FieldOfStudy: v("field_of_study"),
		StartDate: v("start_date"), EndDate: v("end_date"), IsCurrent: r.PostFormValue("is_current") == "on", Grade: v("grade")}
}

// saveState answers an autosave: what happened, in words, in the form's status line.
func (s *Server) saveState(w http.ResponseWriter, r *http.Request, id string, err error, version int64) {
	st := views.SaveState{ID: id, Version: version}
	status := http.StatusOK
	switch {
	case err == nil:
		st.State, st.Text = "saved", views.T(r.Context(), "profile.autosave.saved")
	case errors.Is(err, profile.ErrInvalid):
		status, st.State = http.StatusUnprocessableEntity, "invalid"
		var problems []string
		for field, reason := range fieldErrors(r, err) {
			problems = append(problems, views.T(r.Context(), "profile.field."+field)+": "+reason)
		}
		slices.Sort(problems)
		st.Text = views.T(r.Context(), "profile.autosave.invalid", "fields", strings.Join(problems, " "))
	case errors.Is(err, profile.ErrConflict):
		status, st.State, st.Text = http.StatusConflict, "conflict", views.T(r.Context(), "profile.autosave.conflict")
	case errors.Is(err, profile.ErrStationNotFound):
		status, st.State, st.Text = http.StatusNotFound, "conflict", views.T(r.Context(), "profile.autosave.gone")
	default:
		if s.Logger != nil {
			s.Logger.ErrorContext(r.Context(), "autosave failed", "err", err)
		}
		status, st.State, st.Text = http.StatusInternalServerError, "error", views.T(r.Context(), "profile.autosave.error")
	}
	s.render(w, r, status, views.SaveStateLine(st))
}

// profileAutosave stores the profile form while the user types; the answer is the status line and the new version.
func (s *Server) profileAutosave(w http.ResponseWriter, r *http.Request, u *identity.User) {
	if u == nil {
		w.WriteHeader(http.StatusUnauthorized)
		return
	}
	snap, err := s.Profile.Get(r.Context(), u.ID)
	if err != nil {
		s.saveState(w, r, "profile", err, 0)
		return
	}
	version, _ := strconv.ParseInt(r.PostFormValue("version"), 10, 64)
	err = s.Profile.SaveProfile(r.Context(), u.ID, readProfile(r, snap.Profile), version)
	if err == nil {
		if now, gerr := s.Profile.Get(r.Context(), u.ID); gerr == nil {
			version = now.Version
		}
	}
	s.saveState(w, r, "profile", err, version)
}

// stationAutosave stores one position or degree while the user types.
func (s *Server) stationAutosave(kind string) func(http.ResponseWriter, *http.Request, *identity.User) {
	return func(w http.ResponseWriter, r *http.Request, u *identity.User) {
		if u == nil {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		id, ok := s.stationID(w, r, u)
		if !ok {
			return
		}
		_, err := s.saveStation(r, u, kind, id)
		s.saveState(w, r, id.String(), err, 0)
	}
}
