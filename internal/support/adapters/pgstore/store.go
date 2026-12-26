// Package pgstore implements support.Store on PostgreSQL. What a customer does runs in their own transaction, where
// row-level security shows nothing else; visitors, operators and the worker use the system context.
package pgstore

//go:generate go tool sqlc generate -f ../../../../sqlc.yaml

import (
	"context"
	"errors"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/1xxn/getafjob/internal/platform/db"
	"github.com/1xxn/getafjob/internal/platform/events"
	"github.com/1xxn/getafjob/internal/platform/i18n"
	"github.com/1xxn/getafjob/internal/support"
	"github.com/1xxn/getafjob/internal/support/adapters/pgstore/q"
)

// Store is the PostgreSQL store of the conversations.
type Store struct{ pool *pgxpool.Pool }

var _ support.Store = (*Store)(nil)

// New returns a store on pool (application role).
func New(pool *pgxpool.Pool) *Store { return &Store{pool: pool} }

// Sides an event comes from.
const (
	fromCustomer = "customer"
	fromDesk     = "desk"
)

type queries struct {
	*q.Queries
	ctx context.Context //nolint:containedctx // lives for one transaction
}

// tell publishes an event when the transaction commits.
func (x queries) tell(to, conversation uuid.UUID, event, from string) error {
	p, err := events.Payload(events.Event{User: to, Topic: events.TopicSupport, App: conversation, Event: event, From: from})
	if err != nil {
		return err
	}
	return x.Tell(x.ctx, q.TellParams{Channel: events.Channel, Payload: p})
}

// both tells the customer's pages and those of the operators.
func (x queries) both(w support.Who, conversation uuid.UUID, event, from string) error {
	return errors.Join(x.tell(room(w), conversation, event, from), x.tell(events.Desk, conversation, event, from))
}

// room is whom the pages of a customer listen as: a visitor has only the conversation.
func room(w support.Who) uuid.UUID {
	if w.User != uuid.Nil {
		return w.User
	}
	return w.Visitor
}

func (s *Store) system(ctx context.Context, fn func(queries) error) error {
	return notFound(db.InSystemTx(ctx, s.pool, func(tx pgx.Tx) error { return fn(queries{q.New(tx), ctx}) }))
}

func (s *Store) as(ctx context.Context, w support.Who, fn func(queries) error) error {
	if w.User == uuid.Nil {
		return s.system(ctx, fn)
	}
	return notFound(db.InUserTx(ctx, s.pool, w.User, func(tx pgx.Tx) error { return fn(queries{q.New(tx), ctx}) }))
}

func notFound(err error) error {
	if errors.Is(err, pgx.ErrNoRows) {
		return support.ErrNotFound
	}
	return err
}

func ref(id uuid.UUID) *uuid.UUID {
	if id == uuid.Nil {
		return nil
	}
	return &id
}

func at(t time.Time) *time.Time {
	if t.IsZero() {
		return nil
	}
	return &t
}

func value[T any](p *T) (v T) {
	if p != nil {
		v = *p
	}
	return v
}

func stored(r q.SupportConversation) support.Stored {
	return support.Stored{Conversation: support.Conversation{ID: r.ID, Number: r.Number, User: value(r.UserID), Locale: i18n.Locale(r.Locale), Topic: support.Topic(r.Topic),
		Application: value(r.ApplicationID), State: support.State(r.State), Assigned: value(r.AssignedTo), OpenedAt: r.OpenedAt, LastAt: r.LastAt,
		WaitingSince: value(r.WaitingSince), FirstAnswerAt: value(r.FirstAnswerAt), ClosedAt: value(r.ClosedAt), Helpful: r.Helpful,
		CustomerReadAt: r.CustomerReadAt, OperatorReadAt: r.OperatorReadAt}, Sealed: r.Visitor, AddressHash: r.AddressHash, NetworkHash: r.NetworkHash}
}

func message(r q.SupportMessage) support.Sealed {
	return support.Sealed{Message: support.Message{ID: r.ID, Kind: support.Kind(r.Kind), Actor: value(r.Actor), At: r.At, Mail: r.Mail}, Bytes: r.Sealed}
}

func (x queries) add(c, user uuid.UUID, m support.Sealed) (bool, error) {
	n, err := x.AddMessage(x.ctx, q.AddMessageParams{ID: m.ID, ConversationID: c, UserID: ref(user), Kind: string(m.Kind), Actor: ref(m.Actor), Sealed: m.Bytes, At: m.At,
		Mail: m.Mail, MailDue: at(m.Due), MailHash: m.Hash})
	if err != nil || n == 0 {
		return false, err
	}
	for _, f := range m.Files {
		if err := x.AddFile(x.ctx, q.AddFileParams{ID: f, MessageID: m.ID, ConversationID: c, UserID: ref(user), CreatedAt: m.At}); err != nil {
			return false, err
		}
	}
	return true, nil
}

// Create implements support.Store.
func (s *Store) Create(ctx context.Context, c support.Stored, m support.Sealed) (number int64, err error) {
	err = s.as(ctx, c.Who(), func(x queries) error {
		r, err := x.AddConversation(ctx, q.AddConversationParams{ID: c.ID, UserID: ref(c.User), Visitor: c.Sealed, Locale: string(c.Locale), Topic: string(c.Topic),
			ApplicationID: ref(c.Application), State: string(c.State), At: c.OpenedAt, WaitingSince: at(c.WaitingSince), AddressHash: c.AddressHash, NetworkHash: c.NetworkHash})
		if err != nil {
			return err
		}
		number = r.Number
		if ok, err := x.add(c.ID, c.User, m); err != nil {
			return err
		} else if !ok {
			return support.ErrKnown // and the conversation goes with the transaction
		}
		if c.State == support.Unconfirmed {
			return nil
		}
		return x.both(c.Who(), c.ID, support.EventMessage, fromCustomer)
	})
	return number, err
}

// Own implements support.Store.
func (s *Store) Own(ctx context.Context, w support.Who, id uuid.UUID) (c support.Stored, err error) {
	err = s.as(ctx, w, func(x queries) error {
		r, err := x.OwnConversation(ctx, q.OwnConversationParams{ID: id, UserID: ref(w.User)})
		c = stored(r)
		return err
	})
	return c, err
}

// Mine implements support.Store.
func (s *Store) Mine(ctx context.Context, userID uuid.UUID, limit int) (out []support.Stored, err error) {
	err = s.as(ctx, support.Who{User: userID}, func(x queries) error {
		rows, err := x.UserConversations(ctx, q.UserConversationsParams{UserID: userID, MaxRows: int32(min(max(limit, 0), 100_000))})
		for _, r := range rows {
			c := stored(r.SupportConversation)
			c.Unread = int(r.Unread)
			out = append(out, c)
		}
		return err
	})
	return out, err
}

// Unread implements support.Store.
func (s *Store) Unread(ctx context.Context, userID uuid.UUID) (n int, err error) {
	err = s.as(ctx, support.Who{User: userID}, func(x queries) error {
		c, err := x.UserUnread(ctx, userID)
		n = int(c)
		return err
	})
	return n, err
}

func (x queries) messages(id uuid.UUID) (out []support.Sealed, err error) {
	rows, err := x.Messages(x.ctx, id)
	for _, r := range rows {
		out = append(out, message(r))
	}
	return out, err
}

// Messages implements support.Store. A visitor's transaction would show notes too, so they are left out here as well.
func (s *Store) Messages(ctx context.Context, w support.Who, id uuid.UUID) (out []support.Sealed, err error) {
	err = s.as(ctx, w, func(x queries) error {
		all, err := x.messages(id)
		for _, m := range all {
			if m.Kind != support.Note {
				out = append(out, m)
			}
		}
		return err
	})
	return out, err
}

// Write implements support.Store.
func (s *Store) Write(ctx context.Context, w support.Who, id uuid.UUID, m support.Sealed) (added bool, err error) {
	err = s.as(ctx, w, func(x queries) error {
		if added, err = x.add(id, w.User, m); err != nil || !added {
			return err
		}
		if m.Kind == support.FromCustomer {
			if err := x.CustomerWrote(ctx, q.CustomerWroteParams{At: m.At, ID: id}); err != nil {
				return err
			}
		}
		return x.both(w, id, support.EventMessage, fromCustomer)
	})
	return added, err
}

// CustomerRead implements support.Store.
func (s *Store) CustomerRead(ctx context.Context, w support.Who, id uuid.UUID, now time.Time) error {
	return s.as(ctx, w, func(x queries) error {
		n, err := x.CustomerRead(ctx, q.CustomerReadParams{At: now, ID: id, UserID: ref(w.User)})
		if err != nil || n == 0 {
			return err
		}
		return x.both(w, id, support.EventRead, fromCustomer)
	})
}

// Solve implements support.Store.
func (s *Store) Solve(ctx context.Context, w support.Who, id uuid.UUID, m support.Sealed, helpful *bool) error {
	return s.as(ctx, w, func(x queries) error {
		n, err := x.CloseConversation(ctx, q.CloseConversationParams{At: &m.At, ID: id})
		if err != nil || n == 0 {
			return err
		}
		if helpful != nil {
			if err := x.SetHelpful(ctx, q.SetHelpfulParams{ID: id, Helpful: helpful}); err != nil {
				return err
			}
		}
		if _, err := x.add(id, w.User, m); err != nil {
			return err
		}
		return x.both(w, id, support.EventMessage, fromCustomer)
	})
}

// SetHelpful implements support.Store.
func (s *Store) SetHelpful(ctx context.Context, w support.Who, id uuid.UUID, helpful bool) error {
	return s.as(ctx, w, func(x queries) error {
		if err := x.SetHelpful(ctx, q.SetHelpfulParams{ID: id, Helpful: &helpful}); err != nil {
			return err
		}
		return x.both(w, id, support.EventMessage, fromCustomer)
	})
}

// Confirm implements support.Store.
func (s *Store) Confirm(ctx context.Context, id uuid.UUID, now time.Time) (ok bool, err error) {
	err = s.system(ctx, func(x queries) error {
		n, err := x.ConfirmVisitor(ctx, q.ConfirmVisitorParams{At: now, ID: id})
		if ok = n > 0; err != nil || !ok {
			return err
		}
		return x.both(support.Who{Visitor: id}, id, support.EventMessage, fromCustomer)
	})
	return ok, err
}

// Counts implements support.Store.
func (s *Store) Counts(ctx context.Context, w support.Who, address, network []byte, since time.Time) (c support.Counts, err error) {
	err = s.as(ctx, w, func(x queries) error {
		r, err := x.ConversationsSince(ctx, q.ConversationsSinceParams{UserID: ref(w.User), AddressHash: address, NetworkHash: network, Since: since})
		c = support.Counts{ByUser: int(r.ByUser), ByAddress: int(r.ByAddress), ByNetwork: int(r.ByNetwork), Unconfirmed: int(r.Unconfirmed)}
		return err
	})
	return c, err
}

// Written implements support.Store.
func (s *Store) Written(ctx context.Context, w support.Who, id uuid.UUID, since time.Time) (n int, err error) {
	err = s.as(ctx, w, func(x queries) error {
		c, err := x.MessagesSince(ctx, q.MessagesSinceParams{ConversationID: id, At: since})
		n = int(c)
		return err
	})
	return n, err
}

func (x queries) file(id uuid.UUID) (uuid.UUID, support.Sealed, error) {
	r, err := x.FileMessage(x.ctx, id)
	return r.ConversationID, support.Sealed{Message: support.Message{ID: r.MessageID}, Bytes: r.Sealed}, err
}

// File implements support.Store.
func (s *Store) File(ctx context.Context, w support.Who, id uuid.UUID) (c uuid.UUID, m support.Sealed, err error) {
	err = s.as(ctx, w, func(x queries) error { c, m, err = x.file(id); return err })
	return c, m, err
}

// OperatorFile implements support.Store.
func (s *Store) OperatorFile(ctx context.Context, id uuid.UUID) (c uuid.UUID, m support.Sealed, err error) {
	return s.File(ctx, support.Who{}, id)
}

// Files implements support.Store.
func (s *Store) Files(ctx context.Context, userID uuid.UUID) (ids []uuid.UUID, err error) {
	err = s.as(ctx, support.Who{User: userID}, func(x queries) error { ids, err = x.UserFiles(ctx, userID); return err })
	return ids, err
}

// AllowLook implements support.Store.
func (s *Store) AllowLook(ctx context.Context, userID, app uuid.UUID, now, until time.Time) (ok bool, err error) {
	err = s.as(ctx, support.Who{User: userID}, func(x queries) error {
		n, err := x.AllowLook(ctx, q.AllowLookParams{At: now, Until: until, ApplicationID: app, UserID: userID})
		ok = n > 0
		return err
	})
	return ok, err
}

// EndLook implements support.Store.
func (s *Store) EndLook(ctx context.Context, userID, app uuid.UUID) (ok bool, err error) {
	err = s.as(ctx, support.Who{User: userID}, func(x queries) error {
		n, err := x.EndLook(ctx, q.EndLookParams{ApplicationID: app, UserID: userID})
		ok = n > 0
		return err
	})
	return ok, err
}

// LookUntil implements support.Store.
func (s *Store) LookUntil(ctx context.Context, w support.Who, app uuid.UUID, now time.Time) (until time.Time, err error) {
	err = s.as(ctx, w, func(x queries) error {
		r, err := x.Look(ctx, q.LookParams{ApplicationID: app, At: now})
		until = r.Until
		return err
	})
	if errors.Is(err, support.ErrNotFound) {
		return time.Time{}, nil
	}
	return until, err
}

// Look implements support.Store.
func (s *Store) Look(ctx context.Context, app uuid.UUID, now time.Time) (user uuid.UUID, until time.Time, err error) {
	err = s.system(ctx, func(x queries) error {
		r, err := x.Look(ctx, q.LookParams{ApplicationID: app, At: now})
		user, until = r.UserID, r.Until
		return err
	})
	return user, until, err
}

// About implements support.Store.
func (s *Store) About(ctx context.Context, app uuid.UUID) (ids []uuid.UUID, err error) {
	err = s.system(ctx, func(x queries) error { ids, err = x.ApplicationConversations(ctx, app); return err })
	return ids, err
}

// Get implements support.Store.
func (s *Store) Get(ctx context.Context, id uuid.UUID) (c support.Stored, err error) {
	err = s.system(ctx, func(x queries) error {
		r, err := x.Conversation(ctx, id)
		c = stored(r)
		return err
	})
	return c, err
}

// Thread implements support.Store.
func (s *Store) Thread(ctx context.Context, id uuid.UUID) (out []support.Sealed, err error) {
	err = s.system(ctx, func(x queries) error { out, err = x.messages(id); return err })
	return out, err
}

var like = strings.NewReplacer(`\`, `\\`, `%`, `\%`, `_`, `\_`)

// Inbox implements support.Store; it returns one more than a page when there is a next one.
func (s *Store) Inbox(ctx context.Context, f support.Filter, address []byte) (out []support.Stored, err error) {
	states := make([]string, len(f.States))
	for i, st := range f.States {
		states[i] = string(st)
	}
	err = s.system(ctx, func(x queries) error {
		rows, err := x.Inbox(ctx, q.InboxParams{States: states, UserID: ref(f.User), AssignedTo: ref(f.Assigned), Topic: string(f.Topic),
			Query: like.Replace(f.Query), AddressHash: address, Skip: int32(f.Page * f.PerPage), MaxRows: int32(f.PerPage + 1)}) //nolint:gosec // the service bounds both
		for _, r := range rows {
			c := stored(r.SupportConversation)
			c.Name, c.Email, c.Assignee, c.Unread = r.Name, r.Email, r.Assignee, int(r.Unread)
			out = append(out, c)
		}
		return err
	})
	return out, err
}

// InboxCounts implements support.Store.
func (s *Store) InboxCounts(ctx context.Context) (map[support.State]int, error) {
	out := map[support.State]int{}
	err := s.system(ctx, func(x queries) error {
		rows, err := x.InboxCounts(ctx)
		for _, r := range rows {
			out[support.State(r.State)] = int(r.N)
		}
		return err
	})
	return out, err
}

// Answer implements support.Store.
func (s *Store) Answer(ctx context.Context, c support.Conversation, m support.Sealed) error {
	return s.system(ctx, func(x queries) error {
		if _, err := x.add(c.ID, c.User, m); err != nil {
			return err
		}
		if err := x.OperatorWrote(ctx, q.OperatorWroteParams{At: m.At, Actor: ref(m.Actor), ID: c.ID}); err != nil {
			return err
		}
		return x.both(c.Who(), c.ID, support.EventMessage, fromDesk)
	})
}

// AddNote implements support.Store; only operators hear of it.
func (s *Store) AddNote(ctx context.Context, c support.Conversation, m support.Sealed) error {
	return s.system(ctx, func(x queries) error {
		if _, err := x.add(c.ID, c.User, m); err != nil {
			return err
		}
		return x.tell(events.Desk, c.ID, support.EventMessage, fromDesk)
	})
}

// Happened implements support.Store.
func (s *Store) Happened(ctx context.Context, c support.Conversation, m support.Sealed) error {
	return s.system(ctx, func(x queries) error {
		if _, err := x.add(c.ID, c.User, m); err != nil {
			return err
		}
		return x.both(c.Who(), c.ID, support.EventMessage, fromDesk)
	})
}

// Close implements support.Store.
func (s *Store) Close(ctx context.Context, c support.Conversation, m support.Sealed) (ok bool, err error) {
	err = s.system(ctx, func(x queries) error {
		n, err := x.CloseConversation(ctx, q.CloseConversationParams{At: &m.At, ID: c.ID})
		if ok = n > 0; err != nil || !ok {
			return err
		}
		if _, err := x.add(c.ID, c.User, m); err != nil {
			return err
		}
		return x.both(c.Who(), c.ID, support.EventMessage, fromDesk)
	})
	return ok, err
}

// Assign implements support.Store.
func (s *Store) Assign(ctx context.Context, c support.Conversation, to uuid.UUID) error {
	return s.system(ctx, func(x queries) error {
		if _, err := x.AssignConversation(ctx, q.AssignConversationParams{ID: c.ID, AssignedTo: ref(to)}); err != nil {
			return err
		}
		return x.tell(events.Desk, c.ID, support.EventMessage, fromDesk)
	})
}

// OperatorRead implements support.Store.
func (s *Store) OperatorRead(ctx context.Context, c support.Conversation, now time.Time) (fresh bool, err error) {
	err = s.system(ctx, func(x queries) error {
		n, err := x.OperatorRead(ctx, q.OperatorReadParams{At: now, ID: c.ID})
		if fresh = n > 0; err != nil || !fresh {
			return err
		}
		return x.both(c.Who(), c.ID, support.EventRead, fromDesk)
	})
	return fresh, err
}

// Person implements support.Store.
func (s *Store) Person(ctx context.Context, userID uuid.UUID) (p support.Person, err error) {
	err = s.system(ctx, func(x queries) error {
		r, err := x.PersonName(ctx, userID)
		p = support.Person{Name: r.DisplayName, Email: r.Email, Locale: i18n.Parse(r.Locale)}
		return err
	})
	return p, err
}

// UserByEmail implements support.Store.
func (s *Store) UserByEmail(ctx context.Context, email string) (id uuid.UUID, err error) {
	err = s.system(ctx, func(x queries) error { id, err = x.UserWithEmail(ctx, email); return err })
	return id, err
}

// Operators implements support.Store.
func (s *Store) Operators(ctx context.Context) (ids []uuid.UUID, err error) {
	err = s.system(ctx, func(x queries) error { ids, err = x.Operators(ctx); return err })
	return ids, err
}

// Tell implements support.Store.
func (s *Store) Tell(ctx context.Context, w support.Who, id uuid.UUID, toDesk bool, event string) error {
	return s.system(ctx, func(x queries) error {
		if toDesk {
			return x.tell(events.Desk, id, event, fromCustomer)
		}
		return x.tell(room(w), id, event, fromDesk)
	})
}

// SetHere implements support.Store. Every open page hears of it.
func (s *Store) SetHere(ctx context.Context, operator uuid.UUID, here bool, now time.Time) error {
	return s.system(ctx, func(x queries) error {
		if err := x.SetHere(ctx, q.SetHereParams{UserID: operator, Here: here, SeenAt: now}); err != nil {
			return err
		}
		return x.tell(uuid.Nil, uuid.Nil, support.EventHere, fromDesk)
	})
}

// Beat implements support.Store.
func (s *Store) Beat(ctx context.Context, operator uuid.UUID, now time.Time) error {
	return s.system(ctx, func(x queries) error {
		return x.Beat(ctx, q.BeatParams{UserID: operator, SeenAt: now})
	})
}

// Switched implements support.Store.
func (s *Store) Switched(ctx context.Context, operator uuid.UUID) (on bool, err error) {
	err = s.system(ctx, func(x queries) error { on, err = x.Switched(ctx, operator); return err })
	if errors.Is(err, support.ErrNotFound) {
		return false, nil
	}
	return on, err
}

// Here implements support.Store.
func (s *Store) Here(ctx context.Context, since time.Time) (here bool, err error) {
	err = s.system(ctx, func(x queries) error { here, err = x.SomebodyHere(ctx, since); return err })
	return here, err
}

func seconds(f float64) time.Duration { return time.Duration(f * float64(time.Second)) }

// FirstAnswers implements support.Store.
func (s *Store) FirstAnswers(ctx context.Context, since time.Time) (n int, half, most time.Duration, err error) {
	err = s.system(ctx, func(x queries) error {
		r, err := x.FirstAnswers(ctx, since)
		n, half, most = int(r.N), seconds(r.Half), seconds(r.Most)
		return err
	})
	return n, half, most, err
}

// Waiting implements support.Store.
func (s *Store) Waiting(ctx context.Context) (out []time.Time, err error) {
	err = s.system(ctx, func(x queries) error { out, err = x.Waiting(ctx); return err })
	return out, err
}

// Verdicts implements support.Store.
func (s *Store) Verdicts(ctx context.Context, since time.Time) (yes, no int, err error) {
	err = s.system(ctx, func(x queries) error {
		r, err := x.Verdicts(ctx, since)
		yes, no = int(r.Yes), int(r.No)
		return err
	})
	return yes, no, err
}

// Days implements support.Store.
func (s *Store) Days(ctx context.Context, from, to time.Time, zone string) (out []support.Day, err error) {
	err = s.system(ctx, func(x queries) error {
		rows, err := x.Days(ctx, q.DaysParams{Zone: zone, Since: from, Until: to})
		for _, r := range rows {
			out = append(out, support.Day{Day: r.Day, Opened: int(r.Opened), Answered: int(r.Answered), Half: seconds(r.Half)})
		}
		return err
	})
	return out, err
}

// Snippets implements support.Store.
func (s *Store) Snippets(ctx context.Context) (out []support.Snippet, err error) {
	err = s.system(ctx, func(x queries) error {
		rows, err := x.Snippets(ctx)
		for _, r := range rows {
			out = append(out, support.Snippet{ID: r.ID, Title: r.Title, EN: r.TextEn, DE: r.TextDe})
		}
		return err
	})
	return out, err
}

// SaveSnippet implements support.Store.
func (s *Store) SaveSnippet(ctx context.Context, x support.Snippet, now time.Time) error {
	return s.system(ctx, func(t queries) error {
		return t.SaveSnippet(ctx, q.SaveSnippetParams{ID: x.ID, Title: x.Title, TextEn: x.EN, TextDe: x.DE, ChangedAt: now})
	})
}

// DeleteSnippet implements support.Store.
func (s *Store) DeleteSnippet(ctx context.Context, id uuid.UUID) error {
	return s.system(ctx, func(x queries) error {
		n, err := x.DeleteSnippet(ctx, id)
		if err == nil && n == 0 {
			return support.ErrNotFound
		}
		return err
	})
}

// DueMails implements support.Store.
func (s *Store) DueMails(ctx context.Context, now time.Time) (out []support.Due, err error) {
	err = s.system(ctx, func(x queries) error {
		rows, err := x.DueMails(ctx, &now)
		for _, r := range rows {
			out = append(out, support.Due{ID: r.ConversationID, Tries: int(r.Tries)})
		}
		return err
	})
	return out, err
}

// SetMails implements support.Store.
func (s *Store) SetMails(ctx context.Context, id uuid.UUID, state string, until time.Time, due *time.Time) error {
	return s.system(ctx, func(x queries) error {
		if _, err := x.SetMails(ctx, q.SetMailsParams{State: state, Due: due, ID: id, Until: until}); err != nil {
			return err
		}
		if state == support.MailPending {
			return nil
		}
		return x.tell(events.Desk, id, support.EventRead, fromDesk)
	})
}

// MailFailed implements support.Store.
func (s *Store) MailFailed(ctx context.Context, c support.Conversation) error {
	return s.system(ctx, func(x queries) error {
		if _, err := x.LastMailFailed(ctx, c.ID); err != nil {
			return err
		}
		return x.tell(events.Desk, c.ID, support.EventRead, fromDesk)
	})
}

func plain(rows []q.SupportConversation) []support.Conversation {
	out := make([]support.Conversation, len(rows))
	for i, r := range rows {
		out[i] = stored(r).Conversation
	}
	return out
}

// Untold implements support.Store.
func (s *Store) Untold(ctx context.Context) (out []support.Conversation, err error) {
	err = s.system(ctx, func(x queries) error {
		rows, err := x.Untold(ctx)
		out = plain(rows)
		return err
	})
	return out, err
}

// Told implements support.Store.
func (s *Store) Told(ctx context.Context, id uuid.UUID, now time.Time) error {
	return s.system(ctx, func(x queries) error { return x.SetTold(ctx, q.SetToldParams{ID: id, ToldAt: &now}) })
}

// Silent implements support.Store.
func (s *Store) Silent(ctx context.Context, before time.Time) (out []support.Conversation, err error) {
	err = s.system(ctx, func(x queries) error {
		rows, err := x.Silent(ctx, before)
		out = plain(rows)
		return err
	})
	return out, err
}

// Old implements support.Store.
func (s *Store) Old(ctx context.Context, closed, unconfirmed time.Time) (out []support.Conversation, err error) {
	err = s.system(ctx, func(x queries) error {
		rows, err := x.Old(ctx, q.OldParams{Closed: closed, Unconfirmed: unconfirmed})
		for _, r := range rows {
			out = append(out, support.Conversation{ID: r.ID, User: value(r.UserID)})
		}
		return err
	})
	return out, err
}

// ConversationFiles implements support.Store.
func (s *Store) ConversationFiles(ctx context.Context, id uuid.UUID) (ids []uuid.UUID, err error) {
	err = s.system(ctx, func(x queries) error { ids, err = x.ConversationFiles(ctx, id); return err })
	return ids, err
}

// Delete implements support.Store.
func (s *Store) Delete(ctx context.Context, id uuid.UUID) error {
	return s.system(ctx, func(x queries) error { return x.DeleteConversation(ctx, id) })
}

// ForgetNetworks implements support.Store.
func (s *Store) ForgetNetworks(ctx context.Context, before time.Time) error {
	return s.system(ctx, func(x queries) error { return x.ForgetNetworks(ctx, before) })
}
