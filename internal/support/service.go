package support

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/mail"
	"slices"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/google/uuid"

	"github.com/1xxn/getafjob/internal/platform/i18n"
	pmail "github.com/1xxn/getafjob/internal/platform/mail"
)

// Options are the parts a role needs; what is nil is off for it.
type Options struct {
	Email     string // of the operator; empty: there is no support here
	Domain    string // where mails to support come in; empty: answers go to the operator's address
	From      string // sender of all mail
	BaseURL   string
	Frame     func(ctx context.Context) pmail.Frame // around every mail; nil: nothing
	Zone      *time.Location
	Key       func(ctx context.Context) ([]byte, error) // signs links and addresses
	Files     Files
	Transport Transport // nil: no mail goes out, so visitors cannot write
	Notifier  Notifier
	Apps      Applications
	Log       Log
	Jobs      Jobs
	// Online reports whether a user has a page open right now; nil: nobody has.
	Online func(user uuid.UUID) bool
	Logger *slog.Logger
	Now    func() time.Time
}

// Service is the support of the instance.
type Service struct {
	store  Store
	cipher Cipher
	o      Options
}

// NewService returns the support service.
func NewService(store Store, cipher Cipher, o Options) *Service {
	if o.Zone == nil {
		o.Zone = time.UTC
	}
	if o.Now == nil {
		o.Now = time.Now
	}
	if o.Logger == nil {
		o.Logger = slog.New(slog.DiscardHandler)
	}
	if o.Online == nil {
		o.Online = func(uuid.UUID) bool { return false }
	}
	o.Domain, o.BaseURL = strings.ToLower(o.Domain), strings.TrimRight(o.BaseURL, "/")
	return &Service{store: store, cipher: cipher, o: o}
}

// On reports whether somebody runs support here; false for an instance people run for themselves.
func (s *Service) On() bool { return s != nil && s.o.Email != "" }

// ForVisitors reports whether people without an account can write: their address has to be confirmed by mail.
func (s *Service) ForVisitors() bool { return s.On() && s.o.Transport != nil }

func (s *Service) now() time.Time { return s.o.Now().UTC().Truncate(time.Microsecond) }

// NewRequest is what somebody writes to start a conversation.
type NewRequest struct {
	User        uuid.UUID // zero: Visitor
	Visitor     Visitor
	Locale      i18n.Locale
	Topic       Topic
	Application uuid.UUID // zero: none; only of the user
	Text        string
	Files       []File // Name and Data
	Look        bool   // support may look at the application
	Client      string // network address, for the limits
}

// Open starts a conversation. A visitor gets a mail with a link first; until they open it, operators do not see it.
func (s *Service) Open(ctx context.Context, r NewRequest) (Conversation, error) {
	if !s.On() {
		return Conversation{}, ErrOff
	}
	content, err := newContent(r.Text, r.Files)
	if err != nil {
		return Conversation{}, err
	}
	now := s.now()
	c := Stored{Conversation: Conversation{ID: uuid.New(), User: r.User, Locale: i18n.Parse(string(r.Locale)), Topic: r.Topic.known(), Application: r.Application,
		State: New, OpenedAt: now, LastAt: now, WaitingSince: now, CustomerReadAt: now}}
	if r.User == uuid.Nil {
		if err := s.visitor(ctx, &c, r); err != nil {
			return Conversation{}, err
		}
	}
	if err := s.mayOpen(ctx, c, now); err != nil {
		return Conversation{}, err
	}
	m, err := s.create(ctx, &c, content, nil)
	if err != nil {
		return Conversation{}, err
	}
	if c.State == Unconfirmed {
		if err := s.sendLink(ctx, c.Conversation); err != nil {
			return Conversation{}, errors.Join(err, s.remove(ctx, c.Conversation))
		}
		return c.Conversation, nil
	}
	if r.Look && c.Application != uuid.Nil {
		if err := s.AllowLook(ctx, r.User, c.Application, m.At.Add(LookTime)); err != nil && !errors.Is(err, ErrNotFound) {
			return c.Conversation, err
		}
	}
	s.wake(ctx)
	return c.Conversation, nil
}

// visitor checks and seals who writes without an account.
func (s *Service) visitor(ctx context.Context, c *Stored, r NewRequest) error {
	if !s.ForVisitors() {
		return ErrOff
	}
	a, err := mail.ParseAddress(strings.TrimSpace(r.Visitor.Email))
	if err != nil || len(a.Address) > 254 || strings.ContainsAny(a.Address, "\r\n<>\" ") || !strings.Contains(a.Address[strings.LastIndex(a.Address, "@")+1:], ".") {
		return ErrAddress
	}
	c.Visitor = Visitor{Email: strings.ToLower(a.Address), Name: clip(oneLine(r.Visitor.Name), MaxName)}
	c.Application, c.State, c.WaitingSince = uuid.Nil, Unconfirmed, time.Time{}
	if r.Client != "" {
		if c.NetworkHash, err = s.mac(ctx, "network", []byte(r.Client)); err != nil {
			return err
		}
	}
	return s.sealVisitor(ctx, c)
}

func (s *Service) sealVisitor(ctx context.Context, c *Stored) (err error) {
	if c.AddressHash, err = s.addressHash(ctx, c.Visitor.Email); err != nil {
		return err
	}
	b, err := json.Marshal(c.Visitor)
	if err != nil {
		return err
	}
	c.Sealed, err = s.cipher.Seal(ctx, uuid.Nil, "visitor:"+c.ID.String(), b)
	return err
}

func (s *Service) mayOpen(ctx context.Context, c Stored, now time.Time) error {
	n, err := s.store.Counts(ctx, c.Who(), c.AddressHash, c.NetworkHash, now.Add(-24*time.Hour))
	if err != nil {
		return err
	}
	if n.ByUser >= maxOpenedByUser || n.ByAddress >= maxOpenedByAddress || n.ByNetwork >= maxOpenedByNetwork ||
		c.State == Unconfirmed && n.Unconfirmed >= maxUnconfirmed {
		return ErrTooMany
	}
	return nil
}

// create stores a conversation with its first message.
func (s *Service) create(ctx context.Context, c *Stored, content Content, hash []byte) (Sealed, error) {
	m := Sealed{Message: Message{ID: newID(), Kind: FromCustomer, At: c.OpenedAt, Content: content}, Hash: hash}
	if err := s.seal(ctx, c.User, &m); err != nil {
		return m, err
	}
	n, err := s.store.Create(ctx, *c, m)
	if err != nil {
		return m, errors.Join(err, s.dropFiles(ctx, c.User, m.Files))
	}
	c.Number = n
	return m, nil
}

// newContent checks what a person wrote and attached.
func newContent(text string, files []File) (Content, error) {
	text = clean(text)
	switch {
	case utf8.RuneCountInString(text) > MaxText:
		return Content{}, ErrTooLong
	case text == "" && len(files) == 0:
		return Content{}, ErrEmpty
	case len(files) > MaxFiles:
		return Content{}, ErrFile
	}
	c := Content{Text: text}
	for _, f := range files {
		ok := false
		if f, ok = accepted(f); !ok {
			return Content{}, ErrFile
		}
		c.Files = append(c.Files, f)
	}
	return c, nil
}

// accepted looks at the data of a file, never at what its name or its sender says.
func accepted(f File) (File, bool) {
	if len(f.Data) == 0 || len(f.Data) > MaxFile {
		return f, false
	}
	kind := pmail.FileKind(f.Data)
	if kind == "" {
		return f, false
	}
	name := oneLine(f.Name)
	if i := strings.LastIndexAny(name, `/\`); i >= 0 {
		name = name[i+1:]
	}
	if name == "" {
		name = "file"
	}
	return File{ID: uuid.New(), Name: clip(name, 120), Mime: kind, Size: len(f.Data), Data: f.Data}, true
}

// clean keeps line breaks and drops other control characters.
func clean(s string) string {
	s = strings.ReplaceAll(strings.ToValidUTF8(s, ""), "\r\n", "\n")
	return strings.TrimSpace(strings.Map(func(r rune) rune {
		if r != '\n' && r != '\t' && unicode.IsControl(r) {
			return -1
		}
		return r
	}, s))
}

func oneLine(s string) string { return strings.Join(strings.Fields(clean(s)), " ") }

func clip(s string, n int) string {
	if r := []rune(s); len(r) > n {
		return strings.TrimSpace(string(r[:n-1])) + "…"
	}
	return s
}

func fileKey(id uuid.UUID) string { return "support/" + id.String() }

// seal puts the files away and seals the content of a message.
func (s *Service) seal(ctx context.Context, user uuid.UUID, m *Sealed) error {
	if len(m.Content.Files) > 0 && s.o.Files == nil {
		return ErrFile
	}
	for _, f := range m.Content.Files {
		if err := s.o.Files.Put(ctx, user, fileKey(f.ID), f.Data); err != nil {
			return errors.Join(fmt.Errorf("store file: %w", err), s.dropFiles(ctx, user, m.Files))
		}
		m.Files = append(m.Files, f.ID)
	}
	b, err := json.Marshal(m.Content)
	if err != nil {
		return err
	}
	m.Bytes, err = s.cipher.Seal(ctx, user, "message:"+m.ID.String(), b)
	return err
}

func (s *Service) openAll(ctx context.Context, user uuid.UUID, list []Sealed) ([]Message, error) {
	out := make([]Message, 0, len(list))
	for _, x := range list {
		b, err := s.cipher.Open(ctx, user, "message:"+x.ID.String(), x.Bytes)
		if err != nil {
			return nil, err
		}
		if err := json.Unmarshal(b, &x.Content); err != nil {
			return nil, err
		}
		out = append(out, x.Message)
	}
	return out, nil
}

// readable opens who a visitor is.
func (s *Service) readable(ctx context.Context, c Stored) (Conversation, error) {
	if c.User != uuid.Nil {
		return c.Conversation, nil
	}
	b, err := s.cipher.Open(ctx, uuid.Nil, "visitor:"+c.ID.String(), c.Sealed)
	if err != nil {
		return c.Conversation, err
	}
	if err := json.Unmarshal(b, &c.Visitor); err != nil {
		return c.Conversation, err
	}
	c.Name, c.Email = c.Visitor.Name, c.Visitor.Email
	return c.Conversation, nil
}

func (s *Service) dropFiles(ctx context.Context, user uuid.UUID, ids []uuid.UUID) error {
	var errs []error
	for _, id := range ids {
		errs = append(errs, s.o.Files.Delete(ctx, user, fileKey(id)))
	}
	return errors.Join(errs...)
}

// wake lets the worker look at what goes out now; when that fails it looks within a minute.
func (s *Service) wake(ctx context.Context) {
	if s.o.Jobs == nil {
		return
	}
	if err := s.o.Jobs.Sweep(ctx); err != nil {
		s.o.Logger.WarnContext(ctx, "support not queued, the worker looks within a minute", "err", err)
	}
}

// Mine lists the conversations of a user, the last one first.
func (s *Service) Mine(ctx context.Context, userID uuid.UUID) ([]Conversation, error) {
	list, err := s.store.Mine(ctx, userID, 100)
	out := make([]Conversation, 0, len(list))
	for _, c := range list {
		out = append(out, c.Conversation)
	}
	return out, err
}

// Unread is how many answers a user has not seen.
func (s *Service) Unread(ctx context.Context, userID uuid.UUID) (int, error) {
	if !s.On() {
		return 0, nil
	}
	return s.store.Unread(ctx, userID)
}

// Read returns a thread to its customer.
func (s *Service) Read(ctx context.Context, w Who, id uuid.UUID) (Thread, error) {
	c, err := s.own(ctx, w, id)
	if err != nil {
		return Thread{}, err
	}
	list, err := s.store.Messages(ctx, w, id)
	if err != nil {
		return Thread{}, err
	}
	t := Thread{Conversation: c}
	if t.Messages, err = s.openAll(ctx, c.User, list); err != nil {
		return t, err
	}
	for i := range t.Messages {
		t.Messages[i].Actor = uuid.Nil
	}
	if c.Application != uuid.Nil {
		t.LookUntil, err = s.store.LookUntil(ctx, w, c.Application, s.now())
	}
	return t, err
}

func (s *Service) own(ctx context.Context, w Who, id uuid.UUID) (Conversation, error) {
	if w.User == uuid.Nil && (w.Visitor == uuid.Nil || w.Visitor != id) {
		return Conversation{}, ErrNotFound
	}
	c, err := s.store.Own(ctx, w, id)
	if err != nil {
		return Conversation{}, err
	}
	return s.readable(ctx, c)
}

// Seen records that the customer read the thread up to now.
func (s *Service) Seen(ctx context.Context, w Who, id uuid.UUID) error {
	if _, err := s.own(ctx, w, id); err != nil {
		return err
	}
	return s.store.CustomerRead(ctx, w, id, s.now())
}

// Reply adds a message of the customer; it opens a closed conversation again.
func (s *Service) Reply(ctx context.Context, w Who, id uuid.UUID, text string, files []File) error {
	content, err := newContent(text, files)
	if err != nil {
		return err
	}
	c, err := s.own(ctx, w, id)
	if err != nil {
		return err
	}
	if c.State == Unconfirmed {
		return ErrNotFound
	}
	n, err := s.store.Written(ctx, w, id, s.now().Add(-time.Hour))
	if err != nil {
		return err
	}
	if n >= maxPerHour {
		return ErrTooMany
	}
	_, err = s.write(ctx, c, FromCustomer, content, nil)
	s.wake(ctx)
	return err
}

// write stores something of the customer's side; false when the mail came in before.
func (s *Service) write(ctx context.Context, c Conversation, k Kind, content Content, hash []byte) (bool, error) {
	m := Sealed{Message: Message{ID: newID(), Kind: k, At: s.now(), Content: content}, Hash: hash}
	if err := s.seal(ctx, c.User, &m); err != nil {
		return false, err
	}
	added, err := s.store.Write(ctx, c.Who(), c.ID, m)
	if err != nil || !added {
		return false, errors.Join(err, s.dropFiles(ctx, c.User, m.Files))
	}
	return true, nil
}

// Solve closes a conversation for the customer: they have what they need, or say later whether it helped.
func (s *Service) Solve(ctx context.Context, w Who, id uuid.UUID, helpful *bool) error {
	c, err := s.own(ctx, w, id)
	if err != nil {
		return err
	}
	if c.State == Unconfirmed {
		return ErrNotFound
	}
	if c.State == Done {
		if helpful == nil {
			return nil
		}
		return s.store.SetHelpful(ctx, w, id, *helpful)
	}
	m := Sealed{Message: Message{ID: newID(), Kind: System, At: s.now(), Content: Content{Code: CodeSolved}}}
	if err := s.seal(ctx, c.User, &m); err != nil {
		return err
	}
	return s.store.Solve(ctx, w, id, m, helpful)
}

// Typing shows the other side that somebody writes.
func (s *Service) Typing(ctx context.Context, w Who, id uuid.UUID) error {
	if _, err := s.own(ctx, w, id); err != nil {
		return err
	}
	return s.store.Tell(ctx, w, id, true, EventTyping)
}

// File returns a file of the customer's own conversation.
func (s *Service) File(ctx context.Context, w Who, id uuid.UUID) (File, error) {
	conversation, m, err := s.store.File(ctx, w, id)
	if err != nil {
		return File{}, err
	}
	if w.User == uuid.Nil && conversation != w.Visitor {
		return File{}, ErrNotFound
	}
	return s.file(ctx, w.User, m, id)
}

func (s *Service) file(ctx context.Context, user uuid.UUID, m Sealed, id uuid.UUID) (File, error) {
	if s.o.Files == nil {
		return File{}, ErrNotFound
	}
	list, err := s.openAll(ctx, user, []Sealed{m})
	if err != nil {
		return File{}, err
	}
	i := slices.IndexFunc(list[0].Files, func(f File) bool { return f.ID == id })
	if i < 0 {
		return File{}, ErrNotFound
	}
	f := list[0].Files[i]
	f.Data, err = s.o.Files.Get(ctx, user, fileKey(id))
	return f, err
}

// ConfirmVisitor hands a visitor's message to the operators; true the first time.
func (s *Service) ConfirmVisitor(ctx context.Context, w Who) (bool, error) {
	if w.Visitor == uuid.Nil {
		return false, ErrNotFound
	}
	ok, err := s.store.Confirm(ctx, w.Visitor, s.now())
	if ok {
		s.wake(ctx)
	}
	return ok, err
}

// AllowLook lets support see one application of the user until a time, at most for LookTime. The thread says so.
func (s *Service) AllowLook(ctx context.Context, userID, app uuid.UUID, until time.Time) error {
	now := s.now()
	if latest := now.Add(LookTime); until.After(latest) {
		until = latest
	}
	if !until.After(now) {
		return s.EndLook(ctx, userID, app)
	}
	ok, err := s.store.AllowLook(ctx, userID, app, now, until)
	if err != nil {
		return err
	}
	if !ok {
		return ErrNotFound
	}
	return s.note(ctx, userID, app, CodeAllowed)
}

// EndLook takes the permission back at once.
func (s *Service) EndLook(ctx context.Context, userID, app uuid.UUID) error {
	ok, err := s.store.EndLook(ctx, userID, app)
	if err != nil || !ok {
		return err
	}
	return s.note(ctx, userID, app, CodeRevoked)
}

// note writes into the user's open conversations about an application what happened with it.
func (s *Service) note(ctx context.Context, userID, app uuid.UUID, code string) error {
	list, err := s.store.Mine(ctx, userID, 100)
	if err != nil {
		return err
	}
	for _, c := range list {
		if c.Application == app && c.State != Done {
			if _, err := s.write(ctx, c.Conversation, System, Content{Code: code}, nil); err != nil {
				return err
			}
		}
	}
	return nil
}

// Promise says honestly when an answer comes.
func (s *Service) Promise(ctx context.Context) (Promise, error) {
	now := s.now()
	here, err := s.store.Here(ctx, now.Add(-connected))
	if err != nil || here {
		return Promise{Here: here}, err
	}
	n, _, most, err := s.store.FirstAnswers(ctx, now.Add(-recentDays))
	if err != nil || n < enough {
		return Promise{}, err
	}
	return Promise{Within: most}, nil
}

// Export returns every thread of a user, for the export of their data, and their files.
func (s *Service) Export(ctx context.Context, userID uuid.UUID) ([]Thread, error) {
	list, err := s.store.Mine(ctx, userID, 10_000)
	if err != nil {
		return nil, err
	}
	var out []Thread
	for _, c := range list {
		t, err := s.Read(ctx, Who{User: userID}, c.ID)
		if err != nil {
			return nil, err
		}
		for i := range t.Messages {
			for j, f := range t.Messages[i].Files {
				if s.o.Files == nil {
					continue
				}
				if t.Messages[i].Files[j].Data, err = s.o.Files.Get(ctx, userID, fileKey(f.ID)); err != nil {
					return nil, err
				}
			}
		}
		out = append(out, t)
	}
	return out, nil
}

// PurgeFiles deletes the files of a user, before the account goes.
func (s *Service) PurgeFiles(ctx context.Context, userID uuid.UUID) error {
	ids, err := s.store.Files(ctx, userID)
	if err != nil || s.o.Files == nil {
		return err
	}
	return s.dropFiles(ctx, userID, ids)
}

// newID grows with time, so that messages of one moment keep their order.
func newID() uuid.UUID { return uuid.Must(uuid.NewV7()) }
