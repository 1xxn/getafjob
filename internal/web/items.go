package web

import (
	"context"
	"errors"
	"net/http"

	"github.com/google/uuid"

	"github.com/1xxn/getafjob/internal/identity"
	"github.com/1xxn/getafjob/internal/profile"
	"github.com/1xxn/getafjob/internal/web/views"
)

// answerRows lists the texts for cover letters and the saved answers.
func (s *Server) answerRows(ctx context.Context, u *identity.User) ([]views.AnswerRow, error) {
	if s.Items == nil {
		return nil, nil
	}
	texts, err := s.Items.TextBlocks(ctx, u.ID)
	if err != nil {
		return nil, err
	}
	list, err := s.Items.Answers(ctx, u.ID)
	if err != nil {
		return nil, err
	}
	var uses map[string]int
	if s.Apps != nil {
		uses, _ = s.Apps.AnswerUsage(ctx, u.ID) // a count, not worth failing the page for
	}
	rows := make([]views.AnswerRow, 0, len(texts)+len(list))
	for _, t := range texts {
		rows = append(rows, views.AnswerRow{ID: t.ID.String(), Question: t.Name, Answer: t.Body, Language: t.Language, Letter: true})
	}
	for _, a := range list {
		rows = append(rows, views.AnswerRow{ID: a.ID.String(), Question: a.Question, Answer: a.Answer, Uses: uses[a.ID.String()], One: a.Application != ""})
	}
	return rows, nil
}

// itemID parses the {id} of an existing item; the add routes have none.
func itemID(r *http.Request) (uuid.UUID, bool) {
	v := r.PathValue("id")
	if v == "" {
		return uuid.Nil, true
	}
	id, err := uuid.Parse(v)
	return id, err == nil && id != uuid.Nil
}

// itemSave stores an answer or a text for cover letters, new without an id.
func (s *Server) itemSave(kind string) func(http.ResponseWriter, *http.Request, *identity.User) {
	return func(w http.ResponseWriter, r *http.Request, u *identity.User) {
		if u == nil {
			http.Redirect(w, r, "/login", http.StatusSeeOther)
			return
		}
		id, ok := itemID(r)
		if !ok {
			s.notFound(w, r, u)
			return
		}
		draft := views.AnswerRow{Letter: kind == profile.ItemText}
		if id != uuid.Nil {
			draft.ID = id.String()
		}
		var err error
		if draft.Letter {
			draft.Question, draft.Answer, draft.Language = r.PostFormValue("name"), r.PostFormValue("body"), r.PostFormValue("language")
			_, err = s.Items.SaveTextBlock(r.Context(), u.ID, profile.TextBlock{ID: id, Name: draft.Question, Language: draft.Language, Body: draft.Answer})
		} else {
			draft.Question, draft.Answer = r.PostFormValue("question"), r.PostFormValue("answer")
			_, err = s.Items.SaveAnswer(r.Context(), u.ID, profile.Answer{ID: id, Question: draft.Question, Answer: draft.Answer})
		}
		if errors.Is(err, profile.ErrInvalid) {
			w.Header().Set("HX-Replace-Url", "/profile")
			s.renderProfile(w, r, u, http.StatusUnprocessableEntity, &views.Form{Notice: views.T(r.Context(), "profile.invalid"), Failed: true, Errors: fieldErrors(r, err)}, &draft)
			return
		}
		s.itemDone(w, r, u, err)
	}
}

func (s *Server) itemDelete(kind string) func(http.ResponseWriter, *http.Request, *identity.User) {
	return func(w http.ResponseWriter, r *http.Request, u *identity.User) {
		if u == nil {
			http.Redirect(w, r, "/login", http.StatusSeeOther)
			return
		}
		id, ok := itemID(r)
		if !ok || id == uuid.Nil {
			s.notFound(w, r, u)
			return
		}
		s.itemDone(w, r, u, s.Items.Delete(r.Context(), u.ID, kind, id))
	}
}

func (s *Server) itemDone(w http.ResponseWriter, r *http.Request, u *identity.User, err error) {
	switch {
	case err == nil:
		s.flash(w, "flash.saved")
		http.Redirect(w, r, "/profile#answers", http.StatusSeeOther)
	case errors.Is(err, profile.ErrTooManyItems):
		s.profileInvalid(w, r, u, http.StatusConflict, "profile.error.too_many")
	case errors.Is(err, profile.ErrNotFound):
		s.notFound(w, r, u)
	default:
		s.failed(w, r, u, err)
	}
}
