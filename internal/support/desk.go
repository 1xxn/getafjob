package support

import (
	"context"
	"errors"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/google/uuid"
)

// The operators' side. Every action writes the log with who did it.

func (s *Service) record(ctx context.Context, actor uuid.UUID, code string, c Conversation, details map[string]any) error {
	if s.o.Log == nil {
		return nil
	}
	if details == nil {
		details = map[string]any{}
	}
	if c.Number != 0 {
		details["conversation"] = c.Number
	}
	var subject *uuid.UUID
	if c.User != uuid.Nil {
		subject = &c.User
	}
	return s.o.Log.Record(ctx, actor, "support."+code, subject, details)
}

func (s *Service) get(ctx context.Context, id uuid.UUID) (Conversation, error) {
	c, err := s.store.Get(ctx, id)
	if err != nil {
		return Conversation{}, err
	}
	if c.State == Unconfirmed {
		return Conversation{}, ErrNotFound
	}
	return s.readable(ctx, c)
}

// Conversations lists what customers wrote: what waits for an answer first, longest waiting on top.
func (s *Service) Conversations(ctx context.Context, f Filter) (Inbox, error) {
	if f.PerPage <= 0 || f.PerPage > 100 {
		f.PerPage = 25
	}
	f.Page = min(max(f.Page, 0), 100_000)
	f.Query = strings.TrimPrefix(clip(oneLine(f.Query), 200), "#")
	var hash []byte
	if strings.Contains(f.Query, "@") { // a visitor's address is sealed, only a complete one is found
		var err error
		if hash, err = s.addressHash(ctx, f.Query); err != nil {
			return Inbox{}, err
		}
	}
	per := f.PerPage
	list, err := s.store.Inbox(ctx, f, hash)
	if err != nil {
		return Inbox{}, err
	}
	out := Inbox{More: len(list) > per}
	for _, c := range list[:min(len(list), per)] {
		x, err := s.readable(ctx, c)
		if err != nil {
			return Inbox{}, err
		}
		x.Assignee, x.Unread = c.Assignee, c.Unread
		if x.User != uuid.Nil {
			x.Name, x.Email = c.Name, c.Email
		}
		out.List = append(out.List, x)
	}
	out.Counts, err = s.store.InboxCounts(ctx)
	return out, err
}

// Thread returns a conversation to an operator, with its notes.
func (s *Service) Thread(ctx context.Context, id uuid.UUID) (Thread, error) {
	c, err := s.get(ctx, id)
	if err != nil {
		return Thread{}, err
	}
	if c.User != uuid.Nil {
		p, err := s.store.Person(ctx, c.User)
		if err != nil {
			return Thread{}, err
		}
		c.Name, c.Email = p.Name, p.Email
	}
	if c.Assigned != uuid.Nil {
		p, err := s.store.Person(ctx, c.Assigned)
		if err != nil {
			return Thread{}, err
		}
		c.Assignee = p.Name
	}
	list, err := s.store.Thread(ctx, id)
	if err != nil {
		return Thread{}, err
	}
	t := Thread{Conversation: c}
	if t.Messages, err = s.openAll(ctx, c.User, list); err != nil {
		return t, err
	}
	if c.Application != uuid.Nil {
		_, until, err := s.store.Look(ctx, c.Application, s.now())
		if err != nil && !errors.Is(err, ErrNotFound) {
			return t, err
		}
		t.LookUntil = until
	}
	return t, nil
}

// Opened records that an operator read a thread up to now. The log gets it when there was something new.
func (s *Service) Opened(ctx context.Context, actor, id uuid.UUID) error {
	c, err := s.get(ctx, id)
	if err != nil {
		return err
	}
	fresh, err := s.store.OperatorRead(ctx, c, s.now())
	if err != nil || !fresh {
		return err
	}
	return s.record(ctx, actor, "read", c, nil)
}

// Answer writes to the customer: live when they are there, else by mail and as a message on their devices.
func (s *Service) Answer(ctx context.Context, actor, id uuid.UUID, text string, files ...File) error {
	content, err := newContent(text, files)
	if err != nil {
		return err
	}
	c, err := s.get(ctx, id)
	if err != nil {
		return err
	}
	p, err := s.store.Person(ctx, actor)
	if err != nil {
		return err
	}
	content.Name, _, _ = strings.Cut(strings.TrimSpace(p.Name), " ")
	m := Sealed{Message: Message{ID: newID(), Kind: FromOperator, Actor: actor, At: s.now(), Mail: MailPending, Content: content}}
	m.Due = m.At
	if c.User == uuid.Nil || s.o.Online(c.User) {
		m.Due = m.At.Add(readingAlong)
	}
	if err := s.seal(ctx, c.User, &m); err != nil {
		return err
	}
	if err := s.store.Answer(ctx, c, m); err != nil {
		return errors.Join(err, s.dropFiles(ctx, c.User, m.Files))
	}
	s.wake(ctx)
	return s.record(ctx, actor, "answer", c, nil)
}

// Begin starts a conversation with a customer: the operator writes first.
func (s *Service) Begin(ctx context.Context, actor, user, app uuid.UUID, topic Topic, text string) (Conversation, error) {
	if !s.On() {
		return Conversation{}, ErrOff
	}
	if _, err := newContent(text, nil); err != nil { // before anything is stored
		return Conversation{}, err
	}
	p, err := s.store.Person(ctx, user)
	if err != nil {
		return Conversation{}, err
	}
	now := s.now()
	c := Stored{Conversation: Conversation{ID: uuid.New(), User: user, Locale: p.Locale, Topic: topic.known(), Application: app, State: WaitsForYou, OpenedAt: now, LastAt: now}}
	m := Sealed{Message: Message{ID: newID(), Kind: System, At: now, Content: Content{Code: CodeBegun}}}
	if err := s.seal(ctx, user, &m); err != nil {
		return Conversation{}, err
	}
	if c.Number, err = s.store.Create(ctx, c, m); err != nil {
		return Conversation{}, err
	}
	return c.Conversation, s.Answer(ctx, actor, c.ID, text)
}

// Note keeps something for the operators; the customer never sees it.
func (s *Service) Note(ctx context.Context, actor, id uuid.UUID, text string) error {
	content, err := newContent(text, nil)
	if err != nil {
		return err
	}
	c, err := s.get(ctx, id)
	if err != nil {
		return err
	}
	p, err := s.store.Person(ctx, actor)
	if err != nil {
		return err
	}
	content.Name = p.Name
	m := Sealed{Message: Message{ID: newID(), Kind: Note, Actor: actor, At: s.now(), Content: content}}
	if err := s.seal(ctx, c.User, &m); err != nil {
		return err
	}
	if err := s.store.AddNote(ctx, c, m); err != nil {
		return err
	}
	return s.record(ctx, actor, "note", c, nil)
}

// Colleague is somebody who answers.
type Colleague struct {
	ID   uuid.UUID
	Name string
}

// Colleagues are the operators a conversation can be given to.
func (s *Service) Colleagues(ctx context.Context) ([]Colleague, error) {
	ids, err := s.store.Operators(ctx)
	if err != nil {
		return nil, err
	}
	out := make([]Colleague, 0, len(ids))
	for _, id := range ids {
		p, err := s.store.Person(ctx, id)
		if err != nil {
			return nil, err
		}
		if p.Name == "" {
			p.Name = p.Email
		}
		out = append(out, Colleague{ID: id, Name: p.Name})
	}
	return out, nil
}

// Assign gives a conversation to an operator; uuid.Nil: to nobody.
func (s *Service) Assign(ctx context.Context, actor, id, to uuid.UUID) error {
	c, err := s.get(ctx, id)
	if err != nil {
		return err
	}
	if to != uuid.Nil {
		ops, err := s.store.Operators(ctx)
		if err != nil {
			return err
		}
		if !slices.Contains(ops, to) {
			return ErrNotFound
		}
	}
	if err := s.store.Assign(ctx, c, to); err != nil {
		return err
	}
	return s.record(ctx, actor, "assign", c, map[string]any{"to": to.String()})
}

// Close ends a conversation. The customer is asked whether it helped, and opens it again by writing.
func (s *Service) Close(ctx context.Context, actor, id uuid.UUID) error {
	c, err := s.get(ctx, id)
	if err != nil {
		return err
	}
	if ok, err := s.close(ctx, c, CodeClosed); err != nil || !ok {
		return err
	}
	return s.record(ctx, actor, "close", c, nil)
}

func (s *Service) close(ctx context.Context, c Conversation, code string) (bool, error) {
	m := Sealed{Message: Message{ID: newID(), Kind: System, At: s.now(), Content: Content{Code: code}}}
	if err := s.seal(ctx, c.User, &m); err != nil {
		return false, err
	}
	return s.store.Close(ctx, c, m)
}

// AnswerTyping shows the customer that an answer is being written.
func (s *Service) AnswerTyping(ctx context.Context, id uuid.UUID) error {
	c, err := s.get(ctx, id)
	if err != nil {
		return err
	}
	return s.store.Tell(ctx, c.Who(), c.ID, false, EventTyping)
}

// Here switches the live chat of an operator on or off. Customers read "somebody is here" only while it is on and a
// page of the operator is connected.
func (s *Service) Here(ctx context.Context, actor uuid.UUID, on bool) error {
	if err := s.store.SetHere(ctx, actor, on, s.now()); err != nil {
		return err
	}
	return s.record(ctx, actor, map[bool]string{true: "here", false: "away"}[on], Conversation{}, nil)
}

// IsHere reports whether an operator's switch is on.
func (s *Service) IsHere(ctx context.Context, actor uuid.UUID) (bool, error) {
	return s.store.Switched(ctx, actor)
}

// Beat says that a page of an operator is connected; the event stream calls it.
func (s *Service) Beat(ctx context.Context, actor uuid.UUID) error {
	return s.store.Beat(ctx, actor, s.now())
}

// OperatorFile returns a file of any conversation to an operator.
func (s *Service) OperatorFile(ctx context.Context, id uuid.UUID) (File, error) {
	conversation, m, err := s.store.OperatorFile(ctx, id)
	if err != nil {
		return File{}, err
	}
	c, err := s.get(ctx, conversation)
	if err != nil {
		return File{}, err
	}
	return s.file(ctx, c.User, m, id)
}

// Look shows an operator an application the customer released, and only while the permission lasts. Every look is in the
// log, and the customer reads about it in the conversation.
func (s *Service) Look(ctx context.Context, actor, app uuid.UUID) (Application, error) {
	user, until, err := s.store.Look(ctx, app, s.now())
	if err != nil {
		return Application{}, err
	}
	if s.o.Apps == nil {
		return Application{}, ErrOff
	}
	// First the log: what is not written down is not shown.
	if err := s.record(ctx, actor, "look", Conversation{User: user}, map[string]any{"application": app.String()}); err != nil {
		return Application{}, err
	}
	about, err := s.store.About(ctx, app)
	if err != nil {
		return Application{}, err
	}
	for _, id := range about {
		if err := s.looked(ctx, id); err != nil {
			return Application{}, err
		}
	}
	a, err := s.o.Apps.Look(ctx, user, app)
	a.Until = until
	return a, err
}

// looked writes a look into a thread; several in a row within an hour are one line.
func (s *Service) looked(ctx context.Context, id uuid.UUID) error {
	c, err := s.get(ctx, id)
	if err != nil {
		return err
	}
	list, err := s.store.Thread(ctx, id)
	if err != nil {
		return err
	}
	if n := len(list); n > 0 && list[n-1].Kind == System && s.now().Sub(list[n-1].At) < time.Hour {
		last, err := s.openAll(ctx, c.User, list[n-1:])
		if err != nil {
			return err
		}
		if last[0].Code == CodeLooked {
			return nil
		}
	}
	m := Sealed{Message: Message{ID: newID(), Kind: System, At: s.now(), Content: Content{Code: CodeLooked}}}
	if err := s.seal(ctx, c.User, &m); err != nil {
		return err
	}
	return s.store.Happened(ctx, c, m)
}

// Report is how support does right now and in the last 30 days.
func (s *Service) Report(ctx context.Context) (r Report, err error) {
	now := s.now()
	waiting, err := s.store.Waiting(ctx)
	if err != nil {
		return r, err
	}
	r.Open = len(waiting)
	for _, since := range waiting {
		if workingTime(since, now, s.o.Zone) > 24*time.Hour {
			r.Late++
		}
	}
	if r.Open > 0 {
		r.WaitingSince = waiting[0]
	}
	if r.Answered, r.Half, r.Most, err = s.store.FirstAnswers(ctx, now.Add(-recentDays)); err != nil {
		return r, err
	}
	r.Yes, r.No, err = s.store.Verdicts(ctx, now.Add(-recentDays))
	return r, err
}

// Days returns what happened per day, for the console's figures.
func (s *Service) Days(ctx context.Context, from, to time.Time) ([]Day, error) {
	return s.store.Days(ctx, from, to, s.o.Zone.String())
}

// Snippets lists the saved answers by title.
func (s *Service) Snippets(ctx context.Context) ([]Snippet, error) { return s.store.Snippets(ctx) }

// SaveSnippet adds a saved answer, or changes it when it has an ID.
func (s *Service) SaveSnippet(ctx context.Context, actor uuid.UUID, x Snippet) error {
	x.Title, x.EN, x.DE = oneLine(x.Title), clean(x.EN), clean(x.DE)
	if x.Title == "" || x.EN == "" && x.DE == "" {
		return ErrEmpty
	}
	if utf8.RuneCountInString(x.Title) > 120 || max(utf8.RuneCountInString(x.EN), utf8.RuneCountInString(x.DE)) > MaxText {
		return ErrTooLong
	}
	if x.ID == uuid.Nil {
		x.ID = uuid.New()
	}
	if err := s.store.SaveSnippet(ctx, x, s.now()); err != nil {
		return err
	}
	return s.record(ctx, actor, "snippet_saved", Conversation{}, map[string]any{"title": x.Title})
}

// DeleteSnippet deletes a saved answer.
func (s *Service) DeleteSnippet(ctx context.Context, actor, id uuid.UUID) error {
	if err := s.store.DeleteSnippet(ctx, id); err != nil {
		return err
	}
	return s.record(ctx, actor, "snippet_deleted", Conversation{}, map[string]any{"id": id.String()})
}
