package web

import (
	"context"
	"errors"
	"net/http"
	"slices"
	"strings"
	"unicode/utf8"

	"github.com/1xxn/getafjob/internal/application"
	"github.com/1xxn/getafjob/internal/identity"
	"github.com/1xxn/getafjob/internal/profile"
	"github.com/1xxn/getafjob/internal/web/views"
)

// A filled in application waits for the user: they see every value with its source and change it there.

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
func (s *Server) reviewEdits(ctx context.Context, u *identity.User, d *views.AppDetail) {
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

// appReview renders what would be sent, for the entry on Today.
func (s *Server) appReview(w http.ResponseWriter, r *http.Request, u *identity.User) {
	id, ok := s.appID(w, r, u)
	if !ok {
		return
	}
	d, err := s.appDetail(r.Context(), u, id)
	if err != nil {
		s.appFailed(w, r, u, err)
		return
	}
	s.render(w, r, http.StatusOK, views.SentFields(d))
}

// appField changes a value at its source, the profile or the saved answers (#624). A run that waits for the user is
// stopped, so sending fills the form in again with the new value.
func (s *Server) appField(w http.ResponseWriter, r *http.Request, u *identity.User) {
	id, ok := s.appID(w, r, u)
	if !ok {
		return
	}
	app, err := s.Apps.Get(r.Context(), u.ID, id)
	if err != nil || !app.AwaitingApproval() {
		s.notFound(w, r, u)
		return
	}
	d, err := s.appDetail(r.Context(), u, id)
	if err != nil {
		s.appFailed(w, r, u, err)
		return
	}
	source, value := r.PostFormValue("source"), strings.TrimSpace(r.PostFormValue("value"))
	i := slices.IndexFunc(d.Fields, func(f views.SentField) bool { return f.Source == source && f.Edit != "" })
	if i < 0 || !utf8.ValidString(value) || utf8.RuneCountInString(value) > 5000 {
		http.Error(w, "bad request", http.StatusBadRequest)
		return
	}
	status := http.StatusOK
	if f := d.Fields[i]; value != strings.TrimSpace(f.Current) {
		if code := s.changeSource(r.Context(), u, source, f.Edit, value); code != "" {
			d.Error, status = T(r.Context(), "apps.change_failed", "reason", T(r.Context(), code)), http.StatusUnprocessableEntity
		} else if app.State == application.NeedsInput {
			_ = s.stopRun(r.Context(), u, id) // its browser holds the old value
		}
	}
	if !partial(r) {
		http.Redirect(w, r, "/applications/"+id.String(), http.StatusSeeOther) //nolint:gosec // G710: a parsed UUID
		return
	}
	s.reviewEdits(r.Context(), u, &d)
	for j := range d.Fields { // the same source may fill several fields
		d.Fields[j].Saved = status == http.StatusOK && d.Fields[j].Source == source
	}
	s.render(w, r, status, views.SentFields(d))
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
