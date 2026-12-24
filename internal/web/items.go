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
		var err error
		if kind == profile.ItemText {
			_, err = s.Items.SaveTextBlock(r.Context(), u.ID, profile.TextBlock{ID: id, Name: r.PostFormValue("name"), Language: r.PostFormValue("language"), Body: r.PostFormValue("body")})
		} else {
			_, err = s.Items.SaveAnswer(r.Context(), u.ID, profile.Answer{ID: id, Question: r.PostFormValue("question"), Answer: r.PostFormValue("answer")})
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
	var ve *profile.ValidationError
	switch {
	case err == nil:
		s.flash(w, "flash.saved")
		http.Redirect(w, r, "/profile#answers", http.StatusSeeOther)
	case errors.As(err, &ve) && len(ve.Fields) > 0:
		s.profileInvalid(w, r, u, http.StatusUnprocessableEntity, ve.Fields[0].Code)
	case errors.Is(err, profile.ErrTooManyItems):
		s.profileInvalid(w, r, u, http.StatusConflict, "profile.error.too_many")
	case errors.Is(err, profile.ErrNotFound):
		s.notFound(w, r, u)
	default:
		s.failed(w, r, u, err)
	}
}
