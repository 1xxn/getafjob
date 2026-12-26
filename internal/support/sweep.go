package support

import (
	"context"
	"errors"
	"time"

	"github.com/google/uuid"

	"github.com/1xxn/getafjob/internal/platform/i18n"
)

// mailTries is how often an answer is mailed, over about two days; then the operator reads that it did not arrive.
const mailTries = 12

// Sweep does what waits: answers nobody read go out, operators hear of new messages, old conversations go. The worker calls
// it every minute and whenever somebody writes; one at a time.
func (s *Service) Sweep(ctx context.Context) error {
	if !s.On() {
		return nil
	}
	return errors.Join(s.mailAnswers(ctx), s.tellOperators(ctx), s.tidy(ctx))
}

func (s *Service) mailAnswers(ctx context.Context) error {
	due, err := s.store.DueMails(ctx, s.now())
	if err != nil {
		return err
	}
	var errs []error
	for _, d := range due {
		if err := s.mailOne(ctx, d); err != nil {
			errs = append(errs, err)
		}
	}
	return errors.Join(errs...)
}

func (s *Service) mailOne(ctx context.Context, d Due) error {
	c, err := s.get(ctx, d.ID)
	if err != nil {
		return err
	}
	sealed, err := s.store.Thread(ctx, d.ID)
	if err != nil {
		return err
	}
	var open []Sealed
	var last time.Time
	for _, m := range sealed {
		if m.Mail != MailPending {
			continue
		}
		last = m.At
		if m.At.After(c.CustomerReadAt) {
			open = append(open, m)
		}
	}
	if len(open) == 0 {
		return s.store.SetMails(ctx, d.ID, MailRead, last, nil)
	}
	list, err := s.openAll(ctx, c.User, open)
	if err != nil {
		return err
	}
	to, l := c.Email, c.Locale
	if c.User != uuid.Nil {
		p, err := s.store.Person(ctx, c.User)
		if err != nil {
			return err
		}
		to, l = p.Email, p.Locale
		if d.Tries == 0 && s.o.Notifier != nil {
			if err := s.o.Notifier.Answered(ctx, c.User, c); err != nil {
				s.o.Logger.WarnContext(ctx, "answer not pushed", "err", err)
			}
		}
	}
	if s.o.Transport == nil {
		return s.store.SetMails(ctx, d.ID, "", last, nil)
	}
	if err := s.send(ctx, c, to, i18n.Parse(string(l)), list); err != nil {
		if d.Tries+1 >= mailTries {
			return errors.Join(err, s.store.SetMails(ctx, d.ID, MailFailed, last, nil))
		}
		again := s.now().Add(min(time.Minute<<d.Tries, 8*time.Hour))
		return errors.Join(err, s.store.SetMails(ctx, d.ID, MailPending, last, &again))
	}
	return s.store.SetMails(ctx, d.ID, MailSent, last, nil)
}

// tellOperators reports a message once per stretch of waiting: to the operator it belongs to, else to all of them.
// While somebody is here, their page shows it.
func (s *Service) tellOperators(ctx context.Context) error {
	if s.o.Notifier == nil {
		return nil
	}
	now := s.now()
	list, err := s.store.Untold(ctx)
	if err != nil || len(list) == 0 {
		return err
	}
	here, err := s.store.Here(ctx, now.Add(-connected))
	if err != nil {
		return err
	}
	ops, err := s.store.Operators(ctx)
	if err != nil {
		return err
	}
	for _, c := range list {
		if here && now.Sub(c.WaitingSince) < 2*time.Minute {
			continue // they get two minutes to see it by themselves
		}
		to := ops
		if c.Assigned != uuid.Nil {
			to = []uuid.UUID{c.Assigned}
		}
		for _, op := range to {
			if err := s.o.Notifier.Wrote(ctx, op, c); err != nil {
				s.o.Logger.WarnContext(ctx, "operator not told of a message", "err", err)
			}
		}
		if err := s.store.Told(ctx, c.ID, now); err != nil {
			return err
		}
	}
	return nil
}

func (s *Service) tidy(ctx context.Context) error {
	now := s.now()
	silent, err := s.store.Silent(ctx, now.Add(-closeSilent))
	if err != nil {
		return err
	}
	for _, c := range silent {
		if _, err := s.close(ctx, c, CodeSilent); err != nil {
			return err
		}
	}
	old, err := s.store.Old(ctx, now.Add(-KeepClosed), now.Add(-keepUnconfirmed))
	if err != nil {
		return err
	}
	for _, c := range old {
		if err := s.remove(ctx, c); err != nil {
			return err
		}
	}
	return s.store.ForgetNetworks(ctx, now.Add(-keepNetworks))
}

// remove deletes a conversation with everything in it.
func (s *Service) remove(ctx context.Context, c Conversation) error {
	ids, err := s.store.ConversationFiles(ctx, c.ID)
	if err != nil {
		return err
	}
	if len(ids) > 0 && s.o.Files != nil {
		if err := s.dropFiles(ctx, c.User, ids); err != nil {
			return err
		}
	}
	return s.store.Delete(ctx, c.ID)
}
