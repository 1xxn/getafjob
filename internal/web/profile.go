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
			"work_authorized_eu": string(w.WorkAuthorizedEU), "needs_sponsorship": string(w.NeedsSponsorship),
			"willing_to_relocate": string(w.WillingToRelocate),
			"languages":           joinLines(langs), "certifications": joinLines(p.Certifications),
		},
	}
}

// readProfile applies the form to p; experience and education are not on this form and stay as they are.
func readProfile(r *http.Request, p profile.Profile) profile.Profile {
	v := func(name string) string { return strings.TrimSpace(r.PostFormValue(name)) }
	tri := func(name string) profile.Tri { return profile.ParseTri(r.PostFormValue(name)) }
	pe, wk := p.Personal, p.Work // what this form does not show stays as it is
	p.Personal = profile.Personal{FirstName: v("first_name"), LastName: v("last_name"), Email: v("email"), Phone: v("phone"),
		Street: v("street"), PostalCode: v("postal_code"), City: v("city"), Country: v("country"), LinkedIn: v("linkedin"),
		GitHub: v("github"), Website: v("website"), Pronouns: v("pronouns"),
		Salutation: pe.Salutation, BirthDate: pe.BirthDate, Nationality: pe.Nationality}
	p.Work = profile.Work{CurrentTitle: v("current_title"), CurrentEmployer: v("current_employer"), YearsTotal: v("years_total"),
		YearsRelevant: v("years_relevant"), NoticePeriod: v("notice_period"), EarliestStart: v("earliest_start"),
		SalaryExpectation: v("salary_expectation"), WorkplacePreferred: v("workplace_preferred"),
		DriversLicense: v("drivers_license"), WorkAuthorizedEU: tri("work_authorized_eu"),
		NeedsSponsorship: tri("needs_sponsorship"), WillingToRelocate: tri("willing_to_relocate"),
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
	notice := ""
	switch {
	case r.URL.Query().Get("saved") == "1":
		notice = views.T(r.Context(), "profile.saved")
	case r.URL.Query().Get("imported") == "1":
		notice = views.T(r.Context(), "profile.imported")
	}
	s.renderProfile(w, r, u, http.StatusOK, notice, false)
}

func (s *Server) renderProfile(w http.ResponseWriter, r *http.Request, u *identity.User, status int, notice string, failed bool) {
	snap, err := s.Profile.Get(r.Context(), u.ID)
	if err != nil {
		s.failed(w, r, u, err)
		return
	}
	f := profileForm(snap)
	f.Notice, f.Failed = notice, failed
	expRows, eduRows, err := s.stationRows(r.Context(), u.ID)
	if err != nil {
		s.failed(w, r, u, err)
		return
	}
	// After adding a station the page focuses the new (last) entry's first field.
	switch r.URL.Query().Get("added") {
	case "experience":
		if len(expRows) > 0 {
			f.Values["focus"] = "f-title-" + expRows[len(expRows)-1].ID
		}
	case "education":
		if len(eduRows) > 0 {
			f.Values["focus"] = "f-degree-" + eduRows[len(eduRows)-1].ID
		}
	}
	s.render(w, r, status, views.ProfilePage(u.DisplayName, s.candidateHead(r.Context(), u, "profile"), f, expRows, eduRows))
}

// stationFailed shows the profile again when a station was refused for a reason the user can fix (an empty or too
// long entry, the station limit); other errors fail the request.
func (s *Server) stationFailed(w http.ResponseWriter, r *http.Request, u *identity.User, err error) {
	var ve *profile.ValidationError
	switch {
	case errors.Is(err, profile.ErrTooManyStations):
		w.Header().Set("HX-Replace-Url", "/profile")
		s.renderProfile(w, r, u, http.StatusUnprocessableEntity, views.T(r.Context(), "profile.station.too_many"), true)
	case errors.As(err, &ve):
		w.Header().Set("HX-Replace-Url", "/profile")
		s.renderProfile(w, r, u, http.StatusUnprocessableEntity, views.T(r.Context(), "profile.station.invalid"), true)
	default:
		s.failed(w, r, u, err)
	}
}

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
	expRows, eduRows, _ := s.stationRows(r.Context(), u.ID)
	switch {
	case err == nil:
		http.Redirect(w, r, "/profile?saved=1", http.StatusSeeOther)
	case errors.Is(err, profile.ErrInvalid):
		f := profileForm(profile.Snapshot{Profile: p, Version: version})
		f.Errors, f.Notice, f.Failed = fieldErrors(r, err), views.T(r.Context(), "profile.invalid"), true
		s.render(w, r, http.StatusUnprocessableEntity, views.ProfilePage(u.DisplayName, s.candidateHead(r.Context(), u, "profile"), f, expRows, eduRows))
	case errors.Is(err, profile.ErrConflict):
		f := profileForm(snap)
		f.Notice, f.Failed = views.T(r.Context(), "profile.conflict"), true
		s.render(w, r, http.StatusConflict, views.ProfilePage(u.DisplayName, s.candidateHead(r.Context(), u, "profile"), f, expRows, eduRows))
	default:
		s.failed(w, r, u, err)
	}
}

func (s *Server) experienceAdd(w http.ResponseWriter, r *http.Request, u *identity.User) {
	if u == nil {
		http.Redirect(w, r, "/login", http.StatusSeeOther)
		return
	}
	if s.Stations == nil {
		s.notFound(w, r, u)
		return
	}
	we := profile.WorkExperience{
		Title:              strings.TrimSpace(r.PostFormValue("title")),
		Company:            strings.TrimSpace(r.PostFormValue("company")),
		Location:           strings.TrimSpace(r.PostFormValue("location")),
		WorkplaceType:      strings.TrimSpace(r.PostFormValue("workplace_type")),
		StartDate:          strings.TrimSpace(r.PostFormValue("start_date")),
		EndDate:            strings.TrimSpace(r.PostFormValue("end_date")),
		IsCurrent:          r.PostFormValue("is_current") == "on",
		DescriptionBullets: profile.Lines(r.PostFormValue("bullets")),
	}
	_, err := s.Stations.SaveWorkExperience(r.Context(), u.ID, we)
	if err != nil {
		s.stationFailed(w, r, u, err)
		return
	}
	// The new entry is the last one; the page focuses its first field.
	http.Redirect(w, r, "/profile?saved=1&added=experience", http.StatusSeeOther)
}

func (s *Server) experienceSave(w http.ResponseWriter, r *http.Request, u *identity.User) {
	if u == nil {
		http.Redirect(w, r, "/login", http.StatusSeeOther)
		return
	}
	if s.Stations == nil {
		s.notFound(w, r, u)
		return
	}
	id, err := uuid.Parse(r.PathValue("id"))
	if err != nil {
		s.notFound(w, r, u)
		return
	}
	_, err = s.Stations.SaveWorkExperience(r.Context(), u.ID, readExperience(r, id))
	if err != nil {
		s.stationFailed(w, r, u, err)
		return
	}
	http.Redirect(w, r, "/profile?saved=1#stations", http.StatusSeeOther)
}

func (s *Server) experienceMove(direction string) func(http.ResponseWriter, *http.Request, *identity.User) {
	return func(w http.ResponseWriter, r *http.Request, u *identity.User) {
		if u == nil {
			http.Redirect(w, r, "/login", http.StatusSeeOther)
			return
		}
		if s.Stations == nil {
			s.notFound(w, r, u)
			return
		}
		id, err := uuid.Parse(r.PathValue("id"))
		if err != nil {
			s.notFound(w, r, u)
			return
		}
		if err := s.Stations.MoveWorkExperience(r.Context(), u.ID, id, direction); err != nil {
			s.failed(w, r, u, err)
			return
		}
		http.Redirect(w, r, "/profile#stations", http.StatusSeeOther)
	}
}

func (s *Server) experienceDelete(w http.ResponseWriter, r *http.Request, u *identity.User) {
	if u == nil {
		http.Redirect(w, r, "/login", http.StatusSeeOther)
		return
	}
	if s.Stations == nil {
		s.notFound(w, r, u)
		return
	}
	id, err := uuid.Parse(r.PathValue("id"))
	if err != nil {
		s.notFound(w, r, u)
		return
	}
	if err := s.Stations.DeleteWorkExperience(r.Context(), u.ID, id); err != nil {
		s.failed(w, r, u, err)
		return
	}
	http.Redirect(w, r, "/profile#stations", http.StatusSeeOther)
}

func (s *Server) educationAdd(w http.ResponseWriter, r *http.Request, u *identity.User) {
	if u == nil {
		http.Redirect(w, r, "/login", http.StatusSeeOther)
		return
	}
	if s.Stations == nil {
		s.notFound(w, r, u)
		return
	}
	e := profile.EducationStation{
		Degree:       strings.TrimSpace(r.PostFormValue("degree")),
		Institution:  strings.TrimSpace(r.PostFormValue("institution")),
		FieldOfStudy: strings.TrimSpace(r.PostFormValue("field_of_study")),
		StartDate:    strings.TrimSpace(r.PostFormValue("start_date")),
		EndDate:      strings.TrimSpace(r.PostFormValue("end_date")),
		IsCurrent:    r.PostFormValue("is_current") == "on",
		Grade:        strings.TrimSpace(r.PostFormValue("grade")),
	}
	_, err := s.Stations.SaveEducation(r.Context(), u.ID, e)
	if err != nil {
		s.stationFailed(w, r, u, err)
		return
	}
	// The new entry is the last one; the page focuses its first field.
	http.Redirect(w, r, "/profile?saved=1&added=education", http.StatusSeeOther)
}

func (s *Server) educationSave(w http.ResponseWriter, r *http.Request, u *identity.User) {
	if u == nil {
		http.Redirect(w, r, "/login", http.StatusSeeOther)
		return
	}
	if s.Stations == nil {
		s.notFound(w, r, u)
		return
	}
	id, err := uuid.Parse(r.PathValue("id"))
	if err != nil {
		s.notFound(w, r, u)
		return
	}
	_, err = s.Stations.SaveEducation(r.Context(), u.ID, readEducation(r, id))
	if err != nil {
		s.stationFailed(w, r, u, err)
		return
	}
	http.Redirect(w, r, "/profile?saved=1#stations", http.StatusSeeOther)
}

func (s *Server) educationMove(direction string) func(http.ResponseWriter, *http.Request, *identity.User) {
	return func(w http.ResponseWriter, r *http.Request, u *identity.User) {
		if u == nil {
			http.Redirect(w, r, "/login", http.StatusSeeOther)
			return
		}
		if s.Stations == nil {
			s.notFound(w, r, u)
			return
		}
		id, err := uuid.Parse(r.PathValue("id"))
		if err != nil {
			s.notFound(w, r, u)
			return
		}
		if err := s.Stations.MoveEducation(r.Context(), u.ID, id, direction); err != nil {
			s.failed(w, r, u, err)
			return
		}
		http.Redirect(w, r, "/profile#stations", http.StatusSeeOther)
	}
}

func (s *Server) educationDelete(w http.ResponseWriter, r *http.Request, u *identity.User) {
	if u == nil {
		http.Redirect(w, r, "/login", http.StatusSeeOther)
		return
	}
	if s.Stations == nil {
		s.notFound(w, r, u)
		return
	}
	id, err := uuid.Parse(r.PathValue("id"))
	if err != nil {
		s.notFound(w, r, u)
		return
	}
	if err := s.Stations.DeleteEducation(r.Context(), u.ID, id); err != nil {
		s.failed(w, r, u, err)
		return
	}
	http.Redirect(w, r, "/profile#stations", http.StatusSeeOther)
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
		id, err := uuid.Parse(r.PathValue("id"))
		if err != nil || s.Stations == nil {
			s.notFound(w, r, u)
			return
		}
		if kind == "experience" {
			_, err = s.Stations.SaveWorkExperience(r.Context(), u.ID, readExperience(r, id))
		} else {
			_, err = s.Stations.SaveEducation(r.Context(), u.ID, readEducation(r, id))
		}
		s.saveState(w, r, id.String(), err, 0)
	}
}

// stationOrder stores the order of all positions or degrees after a drag (one id per entry, top first).
func (s *Server) stationOrder(kind string) func(http.ResponseWriter, *http.Request, *identity.User) {
	return func(w http.ResponseWriter, r *http.Request, u *identity.User) {
		if u == nil {
			http.Redirect(w, r, "/login", http.StatusSeeOther)
			return
		}
		if s.Stations == nil || r.ParseForm() != nil {
			s.notFound(w, r, u)
			return
		}
		var ids []uuid.UUID
		for _, raw := range r.PostForm["id"] {
			id, err := uuid.Parse(raw)
			if err != nil {
				s.notFound(w, r, u)
				return
			}
			ids = append(ids, id)
		}
		var err error
		if kind == "experience" {
			err = s.Stations.ReorderWorkExperiences(r.Context(), u.ID, ids)
		} else {
			err = s.Stations.ReorderEducations(r.Context(), u.ID, ids)
		}
		switch {
		case errors.Is(err, profile.ErrStationNotFound):
			http.Redirect(w, r, "/profile#stations", http.StatusSeeOther) // changed meanwhile: show what is stored
		case err != nil:
			s.failed(w, r, u, err)
		default:
			http.Redirect(w, r, "/profile#stations", http.StatusSeeOther)
		}
	}
}
