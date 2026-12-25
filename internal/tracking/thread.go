package tracking

import (
	"context"
	"slices"

	"github.com/google/uuid"
)

// maxMessages bounds the lists of mails.
const maxMessages = 1000

// maxOpen bounds the mails that ask the user something at once.
const maxOpen = 20

func message(r Record, c Content) Message {
	return Message{ID: r.ID, Out: r.Out, From: c.From, Subject: c.Subject, Text: c.Text, At: r.At, Kind: r.Kind, Slots: r.Slots,
		To: c.To, Files: c.Files, Deadline: r.Deadline, Agreed: r.Agreed, Folder: r.Folder, Via: r.Via, Delivery: r.Delivery,
		Auth: c.Auth, Application: r.Application, Candidates: r.Candidates, Unsure: r.Unsure, State: r.State,
		CanAnswer: !r.Out && !noAnswer(answerTo(c))}
}

func (s *Service) open(ctx context.Context, list []Record) ([]Message, error) {
	out := make([]Message, 0, len(list))
	for _, r := range list {
		c, err := s.cipher.OpenMail(ctx, r.UserID, r.ID, r.Sealed)
		if err != nil {
			return nil, err
		}
		out = append(out, message(r, c))
	}
	return out, nil
}

// Thread returns the mails of an application in both directions, the oldest first.
func (s *Service) Thread(ctx context.Context, userID, appID uuid.UUID) ([]Message, error) {
	list, err := s.store.Thread(ctx, userID, appID)
	if err != nil {
		return nil, err
	}
	return s.open(ctx, list)
}

// Messages returns all mails of the user, the newest first, the spam folder included.
func (s *Service) Messages(ctx context.Context, userID uuid.UUID) ([]Message, error) {
	list, err := s.store.Messages(ctx, userID, maxMessages)
	if err != nil {
		return nil, err
	}
	return s.open(ctx, list)
}

// Open returns the mails that wait for a word of the user, the newest first: which application they belong to
// (Message.Open), or whether they mean what they seem to (Message.Unsure).
func (s *Service) Open(ctx context.Context, userID uuid.UUID) ([]Message, error) {
	list, err := s.store.OpenMessages(ctx, userID, maxOpen)
	if err != nil {
		return nil, err
	}
	return s.open(ctx, list)
}

// CountOpen counts what Open lists, without opening a mail.
func (s *Service) CountOpen(ctx context.Context, userID uuid.UUID) (int, error) {
	return s.store.CountOpen(ctx, userID)
}

// Assign says which application a mail belongs to; uuid.Nil: to none. What the mail proves happens to that application,
// and what it did to another one is taken back.
func (s *Service) Assign(ctx context.Context, userID, id, appID uuid.UUID) error {
	r, err := s.store.Message(ctx, userID, id)
	if err != nil {
		return err
	}
	if r.Out {
		return ErrInvalid
	}
	if appID == uuid.Nil {
		if err := s.takeBack(ctx, &r); err != nil {
			return err
		}
		r.Application, r.Candidates, r.Kind, r.Unsure, r.CodeWaits = nil, nil, CategoryOther, false, false
		return s.store.UpdateMessage(ctx, r)
	}
	if r.Application != nil && *r.Application == appID {
		return nil
	}
	apps, err := s.store.Applications(ctx, userID)
	if err != nil {
		return err
	}
	if !slices.ContainsFunc(apps, func(a Application) bool { return a.ID == appID }) {
		return ErrNotFound
	}
	if err := s.takeBack(ctx, &r); err != nil {
		return err
	}
	r.Application, r.Candidates = &appID, nil
	if r.Kind == CategoryCode {
		c, err := s.cipher.OpenMail(ctx, userID, id, r.Sealed)
		if err != nil {
			return err
		}
		r.CodeWaits = c.Code != "" || c.Link != ""
	}
	if !r.Unsure {
		if r.Before, r.State, err = s.move(ctx, r, effect(r.Kind), true); err != nil {
			return err
		}
	}
	return s.store.UpdateMessage(ctx, r)
}

// SetKind says what a mail is; the application follows at once.
func (s *Service) SetKind(ctx context.Context, userID, id uuid.UUID, k Category) error {
	r, err := s.store.Message(ctx, userID, id)
	if err != nil {
		return err
	}
	if r.Out || !slices.Contains(Categories, k) {
		return ErrInvalid
	}
	if r.State == "" || effect(k) != r.State {
		if err := s.takeBack(ctx, &r); err != nil {
			return err
		}
		if r.Before, r.State, err = s.move(ctx, r, effect(k), true); err != nil {
			return err
		}
	}
	r.Kind, r.Unsure, r.CodeWaits = k, false, false
	return s.store.UpdateMessage(ctx, r)
}

// Undo takes back what a mail made of its application. The mail stays.
func (s *Service) Undo(ctx context.Context, userID, id uuid.UUID) error {
	r, err := s.store.Message(ctx, userID, id)
	if err != nil {
		return err
	}
	if r.State == "" {
		return ErrUndone
	}
	if err := s.takeBack(ctx, &r); err != nil {
		return err
	}
	return s.store.UpdateMessage(ctx, r)
}

func (s *Service) takeBack(ctx context.Context, r *Record) error {
	if r.State == "" || r.Application == nil {
		return nil
	}
	if err := s.o.Apps.Restore(ctx, r.UserID, *r.Application, r.State, r.Before); err != nil {
		return err
	}
	r.State, r.Before = "", ""
	return nil
}
