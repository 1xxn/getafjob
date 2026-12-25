package tracking

import (
	"context"
	"errors"
	"fmt"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/google/uuid"
)

const (
	maxAnswer = 20_000 // characters of an answer
	// SilentDays is how long a company may be silent before the user is offered to ask.
	SilentDays = 14
)

// noAnswerRx are addresses nobody reads.
var noAnswerRx = regexp.MustCompile(`(?i)(^|[._+-])(no-?_?reply|do-?_?not-?_?reply|donotreply|keine-?antwort|nicht-?antworten|noreply\w*|notifications?|mailer-daemon|postmaster|bounces?)([._+@-]|$)|@(us\.|eu\.)?greenhouse-mail\.io$|@myworkday\.com$|@codility\.com$|@hackerrank\.com$`)

func noAnswer(addr string) bool { return addr == "" || noAnswerRx.MatchString(addr) }

func answerTo(c Content) string {
	if c.ReplyTo != "" {
		return c.ReplyTo
	}
	return c.Address
}

// lastFrom is the newest mail of the company somebody reads answers to.
func (s *Service) lastFrom(ctx context.Context, userID, appID uuid.UUID) (Record, Content, error) {
	list, err := s.store.Thread(ctx, userID, appID)
	if err != nil {
		return Record{}, Content{}, err
	}
	for _, r := range slices.Backward(list) {
		if r.Out {
			continue
		}
		c, err := s.cipher.OpenMail(ctx, userID, r.ID, r.Sealed)
		if err != nil {
			return Record{}, Content{}, err
		}
		// Subject and thread are of the newest mail that takes an answer.
		if !noAnswer(answerTo(c)) {
			return r, c, nil
		}
	}
	return Record{}, Content{}, ErrNoAnswer
}

// Reply answers the company's last mail about an application, in the thread and from the application address. ErrNoAnswer
// when nobody reads there.
func (s *Service) Reply(ctx context.Context, userID, appID uuid.UUID, text string) error {
	return s.answer(ctx, userID, appID, CategoryOther, text)
}

func (s *Service) answer(ctx context.Context, userID, appID uuid.UUID, k Category, text string) error {
	if !s.On() {
		return ErrOff
	}
	q, to, err := s.lastFrom(ctx, userID, appID)
	if err != nil {
		return err
	}
	return s.write(ctx, q, to, k, text)
}

func (s *Service) write(ctx context.Context, q Record, to Content, k Category, text string) error {
	text = strings.TrimSpace(strings.ReplaceAll(text, "\r\n", "\n"))
	if text == "" || len([]rune(text)) > maxAnswer {
		return ErrInvalid
	}
	if err := s.mayWrite(ctx, q.UserID); err != nil {
		return err
	}
	p, err := s.o.People.Person(ctx, q.UserID)
	if err != nil {
		return err
	}
	a, err := s.address(ctx, q.UserID)
	if err != nil {
		return err
	}
	now := s.now()
	r := Record{ID: uuid.New(), UserID: q.UserID, Via: ViaApp, Folder: FolderInbox, Kind: k, Read: true, Delivery: DeliveryPending, At: now, CreatedAt: now}
	c := Content{Text: text, Subject: to.Subject}
	if !replyRx.MatchString(c.Subject) {
		c.Subject = "Re: " + c.Subject
	}
	s.answers(&r, &c, q, to, a, p)
	if r.Sealed, err = s.cipher.SealMail(ctx, r.UserID, r.ID, c); err != nil {
		return err
	}
	added, err := s.store.AddMessage(ctx, r)
	if err != nil {
		return err
	}
	if !added { // the one follow-up of this application was sent already
		return ErrInvalid
	}
	return s.queueSend(ctx, r)
}

// Accept agrees to a time a mail proposes: text goes out as the answer and the time is noted with the application.
func (s *Service) Accept(ctx context.Context, userID, id uuid.UUID, at time.Time, text string) error {
	r, c, err := s.invitation(ctx, userID, id)
	if err != nil {
		return err
	}
	if !at.After(s.now()) {
		return ErrInvalid
	}
	if err := s.write(ctx, r, c, CategoryOther, text); err != nil {
		return err
	}
	return s.agree(ctx, r, at)
}

// Agree notes an agreed time without writing to anybody, for a time that was fixed another way.
func (s *Service) Agree(ctx context.Context, userID, id uuid.UUID, at time.Time) error {
	r, err := s.store.Message(ctx, userID, id)
	if err != nil {
		return err
	}
	if r.Application == nil || r.Out || !at.After(s.now()) {
		return ErrInvalid
	}
	return s.agree(ctx, r, at)
}

func (s *Service) agree(ctx context.Context, r Record, at time.Time) (err error) {
	r.Agreed = &at
	if r.State == "" { // the user talks to the company, so it is an invitation whatever the rules made of the mail
		if r.Before, r.State, err = s.move(ctx, r, StateInterview, true); err != nil {
			return err
		}
	}
	r.Kind, r.Unsure = CategoryInvitation, false
	if err := s.store.UpdateMessage(ctx, r); err != nil {
		return err
	}
	return s.o.Apps.SetInterview(ctx, r.UserID, *r.Application, at)
}

// invitation loads a mail the user can answer.
func (s *Service) invitation(ctx context.Context, userID, id uuid.UUID) (Record, Content, error) {
	if !s.On() {
		return Record{}, Content{}, ErrOff
	}
	r, err := s.store.Message(ctx, userID, id)
	if err != nil {
		return r, Content{}, err
	}
	if r.Out || r.Application == nil {
		return r, Content{}, ErrInvalid
	}
	c, err := s.cipher.OpenMail(ctx, userID, id, r.Sealed)
	if err == nil && noAnswer(answerTo(c)) {
		err = ErrNoAnswer
	}
	return r, c, err
}

// Withdraw takes the application back and tells the company with text.
func (s *Service) Withdraw(ctx context.Context, userID, appID uuid.UUID, text string) error {
	if err := s.Reply(ctx, userID, appID, text); err != nil {
		return err
	}
	return s.o.Apps.Withdraw(ctx, userID, appID)
}

// FollowUp is the offer to ask a company that does not answer.
type FollowUp struct {
	Application uuid.UUID
	To          string
	Text        string // the draft
}

// FollowUps lists the applications whose company has been silent for SilentDays, with a draft of the question. There is
// one question per application at most, and none where nobody reads answers.
func (s *Service) FollowUps(ctx context.Context, userID uuid.UUID) ([]FollowUp, error) {
	if !s.On() {
		return nil, nil
	}
	ids, err := s.store.SilentApplications(ctx, userID, s.now().AddDate(0, 0, -SilentDays))
	if err != nil || len(ids) == 0 {
		return nil, err
	}
	apps, err := s.store.Applications(ctx, userID)
	if err != nil {
		return nil, err
	}
	p, err := s.o.People.Person(ctx, userID)
	if err != nil {
		return nil, err
	}
	var out []FollowUp
	for _, id := range ids {
		i := slices.IndexFunc(apps, func(a Application) bool { return a.ID == id })
		_, c, err := s.lastFrom(ctx, userID, id)
		if errors.Is(err, ErrNoAnswer) || i < 0 {
			continue
		}
		if err != nil {
			return nil, err
		}
		out = append(out, FollowUp{Application: id, To: answerTo(c), Text: draft(DraftFollowUp, c, p.Name, apps[i].Title, nil, s.o.Zone)})
	}
	return out, nil
}

// maxTried bounds how many silent companies are looked at to find one that takes answers.
const maxTried = 5

// Silent is an application whose company has been silent and takes answers, the one that has waited longest first;
// false without one. Those the user put off are left out.
func (s *Service) Silent(ctx context.Context, userID uuid.UUID, putOff func(uuid.UUID) bool) (uuid.UUID, bool, error) {
	if !s.On() {
		return uuid.Nil, false, nil
	}
	ids, err := s.store.SilentApplications(ctx, userID, s.now().AddDate(0, 0, -SilentDays))
	if err != nil {
		return uuid.Nil, false, err
	}
	ids = slices.DeleteFunc(ids, putOff)
	for _, id := range ids[:min(len(ids), maxTried)] {
		switch _, _, err := s.lastFrom(ctx, userID, id); {
		case err == nil:
			return id, true, nil
		case !errors.Is(err, ErrNoAnswer):
			return uuid.Nil, false, err
		}
	}
	return uuid.Nil, false, nil
}

// SendFollowUp sends the question to a silent company; ErrInvalid when it was asked before.
func (s *Service) SendFollowUp(ctx context.Context, userID, appID uuid.UUID, text string) error {
	return s.answer(ctx, userID, appID, CategoryFollowUp, text)
}

// AutoFollowUps sends the questions of the users who let them go out by themselves.
func (s *Service) AutoFollowUps(ctx context.Context) (int, error) {
	if !s.On() {
		return 0, nil
	}
	users, err := s.store.FollowUpUsers(ctx)
	if err != nil {
		return 0, err
	}
	n := 0
	for _, u := range users {
		list, err := s.FollowUps(ctx, u)
		if err != nil {
			return n, fmt.Errorf("follow-ups: %w", err)
		}
		for _, f := range list {
			if err := s.SendFollowUp(ctx, u, f.Application, f.Text); err != nil && !errors.Is(err, ErrInvalid) {
				return n, err
			}
			n++
		}
	}
	return n, nil
}
