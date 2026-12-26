package web

import (
	"context"
	"errors"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/1xxn/getafjob/internal/answers"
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

// changeable reports an application whose answers can be corrected at their source: before a browser has them for this
// form too, after it was sent for the later ones.
func changeable(app application.App) bool {
	return app.AwaitingApproval() || app.State == application.Queued || app.State.Sent()
}

// composed is from how many characters on an answer without words of the user counts as a text put together.
const composed = 80

// sentField is a value of a form with where it came from. Concluded are the answers nobody but the agent has said: a no
// because the profile does not name something, and texts put together from it.
func sentField(label, value, source, kind string, method answers.Method, basis string, options []string) views.SentField {
	f := views.SentField{Label: label, Value: value, Source: source, Kind: kind, From: sourceKey(source, method), Options: options}
	if from, _ := splitSource(source); from != "resolved" || method == answers.MethodBank || method == answers.MethodConsent {
		return f
	}
	reasons := answers.Reasons(basis)
	theirs := len(reasons) > 0 && !slices.ContainsFunc(reasons, func(r string) bool {
		return !strings.HasPrefix(r, "story:") && r != "fact:profile.summary" && !strings.HasPrefix(r, "saved:") && !strings.HasPrefix(r, "consent:")
	})
	absent := slices.Contains(reasons, "settled")
	f.Concluded = !theirs && (absent || len(reasons) == 0 || method == answers.MethodAI || slices.Contains(reasons, "text:draft") || kind == "textarea" || kind == "richtext" || utf8.RuneCountInString(value) > composed)
	if absent {
		f.From = "app.from.absent"
	}
	return f
}

// boundTo reports a question whose answer fits one company only: a correction could not count for later forms.
func boundTo(label, company string) bool {
	return specific(views.OpenQuestion{Label: label, Consent: profile.IsConsent(label), Apps: []views.AppRef{{Company: company}}})
}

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
		case "resolved":
			if f.From == "app.from.consent" || d.Out && boundTo(f.Label, d.Company) {
				continue
			}
			f.Current = f.Value
			switch {
			case yesNoKind(f.Kind):
				f.Edit, f.Current = "yesno", strconv.FormatBool(f.Value == "checked")
			case len(f.Options) > 0:
				f.Edit = "choice"
			case f.Kind == "textarea" || f.Kind == "richtext" || utf8.RuneCountInString(f.Value) > composed:
				f.Edit = "long"
			default:
				f.Edit = "text"
			}
			a, ok := profile.FindAnswer(profile.AnswersFor(bank, d.ID), f.Label, d.ID)
			if !ok {
				a, ok = profile.FindAnswer(bank, f.Label, "")
			}
			if ok {
				v := a.Answer
				if f.Edit == "yesno" {
					v = strconv.FormatBool(a.Answer == "Yes")
				}
				f.Changed, f.Current = v != f.Current, v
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

// appField changes a value at its source, the profile or the saved answers (#624). A run that waits for the user is
// stopped, so sending fills the form in again with the new value.
func (s *Server) appField(w http.ResponseWriter, r *http.Request, u *identity.User) {
	id, ok := s.appID(w, r, u)
	if !ok {
		return
	}
	app, err := s.Apps.Get(r.Context(), u.ID, id)
	if err != nil || !changeable(app) {
		s.notFound(w, r, u)
		return
	}
	d, err := s.appDetail(r.Context(), u, id)
	if err != nil {
		s.appFailed(w, r, u, err)
		return
	}
	source, label, value := r.PostFormValue("source"), r.PostFormValue("label"), strings.TrimSpace(r.PostFormValue("value"))
	i := slices.IndexFunc(d.Fields, func(f views.SentField) bool {
		return f.Source == source && (label == "" || f.Label == label) && f.Edit != ""
	})
	if i < 0 || !utf8.ValidString(value) || utf8.RuneCountInString(value) > 5000 {
		http.Error(w, "bad request", http.StatusBadRequest)
		return
	}
	status := http.StatusOK
	if f := d.Fields[i]; value != strings.TrimSpace(f.Current) {
		if code := s.changeField(r.Context(), u, d, f, value); code != "" {
			d.Error, status = T(r.Context(), "app.change_failed", "reason", T(r.Context(), code)), http.StatusUnprocessableEntity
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
		d.Fields[j].Saved = status == http.StatusOK && d.Fields[j].Source == source && (label == "" || d.Fields[j].Label == label)
	}
	s.render(w, r, status, views.SentFields(d))
}

// changeField corrects a value: an answer the agent concluded becomes one of the user, which wins from then on.
func (s *Server) changeField(ctx context.Context, u *identity.User, d views.AppDetail, f views.SentField, value string) string {
	if kind, _ := splitSource(f.Source); kind != "resolved" {
		return s.changeSource(ctx, u, f.Source, f.Edit, value)
	}
	switch {
	case s.Items == nil:
		return "profile.error.invalid"
	case value == "":
		return "profile.error.required"
	case f.Edit == "choice" && !slices.Contains(f.Options, value):
		return "profile.error.invalid"
	case f.Edit == "yesno":
		value = map[bool]string{true: "Yes", false: "No"}[value == "true"]
	}
	a := profile.Answer{Question: f.Label, Answer: value}
	if boundTo(f.Label, d.Company) {
		a.Application = d.ID
	}
	if _, err := s.Items.SaveAnswer(ctx, u.ID, a); err != nil {
		return "profile.error.invalid"
	}
	return ""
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
		value, code := profile.ReadFact(rest, value)
		if code != "" {
			return code
		}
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
