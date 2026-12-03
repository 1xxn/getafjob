package web

import (
	"context"
	"errors"
	"net/http"
	"slices"
	"strings"
	"unicode/utf8"

	"github.com/google/uuid"

	"github.com/1xxn/getafjob/internal/application"
	"github.com/1xxn/getafjob/internal/identity"
	"github.com/1xxn/getafjob/internal/profile"
	"github.com/1xxn/getafjob/internal/web/views"
)

func (s *Server) approvalApprove(w http.ResponseWriter, r *http.Request, u *identity.User) {
	if u == nil {
		http.Redirect(w, r, "/login", http.StatusSeeOther)
		return
	}
	appID, err := uuid.Parse(r.PathValue("id"))
	if err != nil {
		s.notFound(w, r, u)
		return
	}
	key := "flash.approvals.approve"
	if s.Apps != nil {
		if _, err := s.Apps.Approve(r.Context(), u.ID, appID); errors.Is(err, application.ErrAlreadySubmitted) {
			key = "flash.apps.retry_attempted"
		} else if err != nil {
			key = "flash.approvals.approve_none" // it moved on meanwhile
		}
	}
	s.flash(w, key)
	http.Redirect(w, r, "/", http.StatusSeeOther)
}

// approvalBulkActions are the actions of the approval list's bulk bar.
var approvalBulkActions = map[string]string{"approve": "approve", "reject": "reject"}

// approvalsBulk approves the selected applications, or rejects them: a rejected one is skipped and never sent.
func (s *Server) approvalsBulk(w http.ResponseWriter, r *http.Request, u *identity.User) {
	if u == nil {
		http.Redirect(w, r, "/login", http.StatusSeeOther)
		return
	}
	if err := r.ParseForm(); err != nil {
		http.Error(w, "bad request", http.StatusBadRequest)
		return
	}
	action, known := approvalBulkActions[r.PostFormValue("action")]
	var ids []uuid.UUID
	for _, v := range r.PostForm["ids"] {
		if id, err := uuid.Parse(v); err == nil && !slices.Contains(ids, id) {
			ids = append(ids, id)
		}
	}
	if !known || len(ids) == 0 || len(ids) > appsPageSize || s.Apps == nil {
		http.Redirect(w, r, "/", http.StatusSeeOther)
		return
	}
	done := 0
	for _, id := range ids {
		var err error
		if action == "approve" {
			_, err = s.Apps.Approve(r.Context(), u.ID, id)
		} else {
			_, err = s.Apps.Fire(r.Context(), u.ID, id, application.EvSkip, application.ActorUser,
				map[string]any{"reason": "rejected at approval"})
		}
		if err != nil {
			s.Logger.DebugContext(r.Context(), "approval refused", "action", action, "app", id, "err", err)
			continue
		}
		done++
	}
	key := "flash.approvals." + action
	switch {
	case done == 0:
		key += "_none"
	case done < len(ids):
		key += "_partial"
	}
	s.flash(w, key)
	http.Redirect(w, r, "/", http.StatusSeeOther)
}

// approvalReview renders what an approval would send, for the review drawer.
func (s *Server) approvalReview(w http.ResponseWriter, r *http.Request, u *identity.User) {
	if u == nil {
		http.Error(w, "unauthorized", http.StatusUnauthorized)
		return
	}
	appID, err := uuid.Parse(r.PathValue("id"))
	if err != nil {
		s.notFound(w, r, u)
		return
	}
	d, ok := s.applicationDetail(w, r, u, appID)
	if !ok {
		return
	}
	s.reviewEdits(r.Context(), u, &d)
	s.renderReview(w, r, u, d, http.StatusOK)
}

// renderReview renders the review drawer with the CV switcher.
func (s *Server) renderReview(w http.ResponseWriter, r *http.Request, u *identity.User, d views.AppDetailData, status int) {
	var cv views.CVVariantData
	if s.Jobs != nil {
		if j, err := s.Jobs.Detail(r.Context(), u.ID, d.JobID); err == nil {
			cv = s.buildCVVariantData(r.Context(), u.ID, j, "")
		}
	}
	cv.ActionURL = "/approvals/" + d.AppID + "/cv"
	s.render(w, r, status, views.ApprovalReview(d, cv))
}

// splitSource cuts a value's source into its kind and the rest: "profile.personal.city", "answer#<id>".
func splitSource(source string) (kind, rest string) {
	if i := strings.IndexAny(source, "#.:"); i >= 0 {
		return source[:i], source[i+1:]
	}
	return source, ""
}

// typedKind reports a form field whose filled value is the typed text, so it compares with its source.
func typedKind(kind string) bool {
	switch kind {
	case "", "text", "textarea", "email", "tel", "url", "number", "date", "richtext":
		return true
	}
	return false
}

// yesNoKind reports a form field that takes yes or no.
func yesNoKind(kind string) bool { return kind == "checkbox" || kind == "aria_checkbox" }

// reviewEdits marks the values the review can change at their source, profile facts and bank answers, and those
// whose source holds another value by now (#624).
func (s *Server) reviewEdits(ctx context.Context, u *identity.User, d *views.AppDetailData) {
	var prof *profile.Profile
	if s.Profile != nil {
		if snap, err := s.Profile.Get(ctx, u.ID); err == nil {
			prof = &snap.Profile
		}
	}
	var bank []profile.Answer
	if s.Items != nil {
		bank, _ = s.Items.Answers(ctx, u.ID)
	}
	for i := range d.Fields {
		f := &d.Fields[i]
		switch kind, rest := splitSource(f.Source); kind {
		case "profile":
			if prof == nil {
				continue
			}
			v, yn, ok := prof.Fact(rest)
			if !ok {
				continue
			}
			f.Edit, f.Current = "text", v
			f.Changed = typedKind(f.Kind) && strings.TrimSpace(v) != strings.TrimSpace(f.Value)
			if yn {
				f.Edit, f.Changed = "yesno", yesNoKind(f.Kind) && (f.Value == "checked") != (v == "true")
			}
		case "answer":
			for _, a := range bank {
				if a.ID.String() != rest {
					continue
				}
				f.Edit, f.Current = "text", a.Answer
				f.Changed = typedKind(f.Kind) && strings.TrimSpace(a.Answer) != strings.TrimSpace(f.Value)
				if yesNoKind(f.Kind) {
					yes := a.Answer == "Yes"
					f.Edit, f.Current, f.Changed = "yesno", map[bool]string{true: "true", false: "false"}[yes], (f.Value == "checked") != yes
				}
			}
		}
	}
}

// approvalField changes a reviewed value at its source, the profile or the answer bank (#624). A run that waits
// for the approval is parked, so sending fills the form in again with the new value.
func (s *Server) approvalField(w http.ResponseWriter, r *http.Request, u *identity.User) {
	if u == nil {
		http.Redirect(w, r, "/login", http.StatusSeeOther)
		return
	}
	appID, err := uuid.Parse(r.PathValue("id"))
	if err != nil || s.Apps == nil {
		s.notFound(w, r, u)
		return
	}
	app, err := s.Apps.Get(r.Context(), u.ID, appID)
	if err != nil || !app.AwaitingApproval() {
		s.notFound(w, r, u)
		return
	}
	d, ok := s.applicationDetail(w, r, u, appID)
	if !ok {
		return
	}
	s.reviewEdits(r.Context(), u, &d)
	source, value := r.PostFormValue("source"), strings.TrimSpace(r.PostFormValue("value"))
	i := slices.IndexFunc(d.Fields, func(f views.EvidenceFieldRow) bool { return f.Source == source && f.Edit != "" })
	if i < 0 || !utf8.ValidString(value) || utf8.RuneCountInString(value) > 5000 {
		http.Error(w, "bad request", http.StatusBadRequest)
		return
	}
	if f := d.Fields[i]; value != strings.TrimSpace(f.Current) {
		if code := s.changeSource(r.Context(), u, source, f.Edit, value); code != "" {
			d.ReviewError = views.T(r.Context(), "approvals.change_failed", "reason", views.T(r.Context(), code))
			s.renderReview(w, r, u, d, http.StatusUnprocessableEntity)
			return
		}
		if app.State == application.NeedsInput {
			_ = s.parkApplication(r, u, appID) // its browser holds the old value
		}
	}
	if !partial(r) {
		http.Redirect(w, r, "/?app="+appID.String(), http.StatusSeeOther) //nolint:gosec // G710: appID is a parsed UUID
		return
	}
	s.reviewEdits(r.Context(), u, &d)
	for j := range d.Fields { // the same source may fill several fields
		d.Fields[j].Saved = d.Fields[j].Source == source
	}
	s.renderReview(w, r, u, d, http.StatusOK)
}

// changeSource writes a value to a profile fact or a bank answer; it returns an i18n code when it was refused.
func (s *Server) changeSource(ctx context.Context, u *identity.User, source, edit, value string) string {
	kind, rest := splitSource(source)
	switch {
	case kind == "profile" && s.Profile != nil:
		snap, err := s.Profile.Get(ctx, u.ID)
		if err != nil {
			return "profile.error.invalid"
		}
		p := snap.Profile
		if !p.SetFact(rest, value) {
			return "profile.error.invalid"
		}
		if err := s.Profile.SaveProfile(ctx, u.ID, p, snap.Version); err != nil {
			var ve *profile.ValidationError
			if errors.As(err, &ve) && len(ve.Fields) > 0 {
				return ve.Fields[0].Code
			}
			return "profile.error.invalid"
		}
		return ""
	case kind == "answer" && s.Items != nil:
		if value == "" {
			return "profile.error.required"
		}
		bank, err := s.Items.Answers(ctx, u.ID)
		if err != nil {
			return "profile.error.invalid"
		}
		for _, a := range bank {
			if a.ID.String() == rest {
				if edit == "yesno" {
					value = map[bool]string{true: "Yes", false: "No"}[value == "true"]
				}
				a.Answer = value
				if _, err := s.Items.SaveAnswer(ctx, u.ID, a); err != nil {
					return "profile.error.invalid"
				}
				return ""
			}
		}
	}
	return "profile.error.invalid"
}

func (s *Server) approvalSetCV(w http.ResponseWriter, r *http.Request, u *identity.User) {
	if u == nil {
		http.Redirect(w, r, "/login", http.StatusSeeOther)
		return
	}
	appID, err := uuid.Parse(r.PathValue("id"))
	if err != nil {
		s.notFound(w, r, u)
		return
	}
	if err := r.ParseForm(); err != nil {
		http.Error(w, "bad request", http.StatusBadRequest)
		return
	}
	cvIDStr := r.PostFormValue("cv_id")
	var cvDocID *uuid.UUID
	if cvIDStr != "" {
		parsed, err := uuid.Parse(cvIDStr)
		if err != nil {
			http.Error(w, "invalid cv id", http.StatusBadRequest)
			return
		}
		cvDocID = &parsed
	}

	if s.Apps != nil {
		if err := s.Apps.SetCV(r.Context(), u.ID, appID, cvDocID); err != nil {
			s.failed(w, r, u, err)
			return
		}
	}

	if partial(r) {
		if s.Jobs != nil && s.Apps != nil {
			if app, err := s.Apps.Get(r.Context(), u.ID, appID); err == nil {
				if j, err := s.Jobs.Detail(r.Context(), u.ID, app.JobID); err == nil {
					cv := s.buildCVVariantData(r.Context(), u.ID, j, views.T(r.Context(), "jobs.cv_switcher.saved"))
					cv.ActionURL = "/approvals/" + appID.String() + "/cv"
					s.render(w, r, http.StatusOK, views.CVVariantSwitcher(cv))
					return
				}
			}
		}
		http.Redirect(w, r, "/?app="+appID.String(), http.StatusSeeOther) //nolint:gosec // G710: appID is a parsed UUID
		return
	}
	http.Redirect(w, r, "/", http.StatusSeeOther)
}
