package tracking

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/mail"
	"slices"
	"strings"
	"time"

	"github.com/google/uuid"

	pmail "github.com/1xxn/getafjob/internal/platform/mail"
)

const (
	// codeWindow is how long a form waits for a code: the browser is kept for 15 minutes.
	codeWindow = 30 * time.Minute
	// FileDays is how long the original of a mail is kept, with its attachments; then only the text stays.
	FileDays = 30
	// secondTry is after how long a mail that was stored but not read or sent on is queued again.
	secondTry = 15 * time.Minute
	maxStored = 200 << 10 // of the text
	// maxSent is how many mails a user may write in a day: nobody applies like that, but somebody could send spam.
	maxSent = 50
)

// Options are the parts a role needs; what is nil is off for it.
type Options struct {
	Domain    string // of the application addresses; empty: no such addresses
	Suffix    string // behind the sender's name of a forwarded mail
	Zone      *time.Location
	Key       func(ctx context.Context) ([]byte, error) // signs reply addresses
	Files     Files
	Transport Transport
	Apps      ApplicationUpdater
	People    People
	Notifier  Notifier
	Jobs      Jobs
	Mailbox   MailboxClient              // the users' own mailboxes
	MailboxOn func(context.Context) bool // the operator's switch for them; nil: on
	Logger    *slog.Logger
	Now       func() time.Time
}

// Service is the mail of the applications.
type Service struct {
	store  Store
	cipher Cipher
	o      Options
	now    func() time.Time
}

// NewService returns the mail service.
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
	if o.Suffix == "" {
		o.Suffix = "via getafjob"
	}
	o.Domain = strings.ToLower(o.Domain)
	return &Service{store: store, cipher: cipher, o: o, now: o.Now}
}

func fileKey(id uuid.UUID) string { return "mail/" + id.String() }

// Receive stores a mail before the sending server hears that it was taken, and queues it for reading. sender is the
// envelope's sender.
func (s *Service) Receive(ctx context.Context, t Target, sender string, auth pmail.Auth, raw []byte) error {
	id, now := uuid.New(), s.now()
	r := Record{ID: id, UserID: t.UserID, Via: ViaAddress, Folder: FolderInbox, Kind: CategoryOther, HasFile: true, At: now, CreatedAt: now}
	if t.Answers != uuid.Nil {
		r.Via = ViaReply
	}
	if t.Bounce {
		sender = "" // what comes back to the envelope's sender is a report, whoever claims to send it
	}
	var err error
	if r.Sealed, err = s.cipher.SealMail(ctx, r.UserID, id, Content{Auth: auth, Envelope: sender, Answers: t.Answers}); err != nil {
		return err
	}
	if err := s.o.Files.Put(ctx, r.UserID, fileKey(id), raw); err != nil {
		return fmt.Errorf("store mail: %w", err)
	}
	if _, err := s.store.AddMessage(ctx, r); err != nil {
		return errors.Join(err, s.o.Files.Delete(ctx, r.UserID, fileKey(id)))
	}
	if err := s.o.Jobs.Read(ctx, r.UserID, id); err != nil {
		s.o.Logger.WarnContext(ctx, "mail stored but not queued, tried again later", "err", err)
	}
	return nil
}

// Read reads a stored mail, finds its application, acts on it and queues it for the user.
func (s *Service) Read(ctx context.Context, userID, id uuid.UUID) error {
	r, err := s.store.Message(ctx, userID, id)
	if errors.Is(err, ErrNotFound) || err == nil && r.Read {
		return nil
	}
	if err != nil {
		return err
	}
	c, err := s.cipher.OpenMail(ctx, userID, id, r.Sealed)
	if err != nil {
		return err
	}
	raw, err := s.o.Files.Get(ctx, userID, fileKey(id))
	if err != nil {
		return fmt.Errorf("read mail: %w", err)
	}
	p, err := pmail.Parse(raw)
	if err != nil {
		// Not a mail anybody can read: it stays in the spam folder with its original.
		r.Folder, r.Read = FolderSpam, true
		return s.store.UpdateMessage(ctx, r)
	}
	if c.Answers != uuid.Nil {
		if c.Envelope == "" {
			return s.bounced(ctx, r, c)
		}
		return s.relay(ctx, r, c, p)
	}
	r.Hash = messageHash(userID, p.MessageID)
	if known, err := s.store.Known(ctx, userID, r.Hash, id); err != nil {
		return err
	} else if known {
		r.Hash = nil // some senders use a Message-ID twice; better the same mail twice than one lost
	}
	auth := c.Auth
	c = content(p)
	c.Auth = auth
	return s.take(ctx, r, c, Mail{Parsed: p}, false)
}

// drop forgets a mail that is for nobody to read.
func (s *Service) drop(ctx context.Context, r Record) error {
	return errors.Join(s.o.Files.Delete(ctx, r.UserID, fileKey(r.ID)), s.store.DeleteMessage(ctx, r.UserID, r.ID))
}

func content(p pmail.Parsed) Content {
	text := p.Text
	if len(text) > maxStored {
		text = strings.ToValidUTF8(text[:maxStored], "")
	}
	return Content{MessageID: p.MessageID, From: (&mail.Address{Name: p.FromName, Address: p.From}).String(), Address: p.From,
		ReplyTo: p.ReplyTo, Subject: cut(p.Subject, 500), Text: text, Files: p.Files[:min(len(p.Files), 50)], References: p.References}
}

func cut(s string, n int) string {
	if r := []rune(s); len(r) > n {
		return string(r[:n])
	}
	return s
}

// take reads a mail of a company by the rules and does what follows from it. own is set for mails of the user's own
// mailbox: they are new to the store, stay where they are and are only kept when they are about an application.
func (s *Service) take(ctx context.Context, r Record, c Content, m Mail, own bool) error {
	apps, err := s.store.Applications(ctx, r.UserID)
	if err != nil {
		return err
	}
	// The first check of a mailbox also finds mails about applications from long ago.
	apps = slices.DeleteFunc(apps, func(a Application) bool { return a.CreatedAt.After(r.At.Add(time.Hour)) })
	read, list, certain := Judge(m, apps, r.At, s.o.Zone)
	if id, ok, err := s.threadOf(ctx, r.UserID, c.References); err != nil {
		return err
	} else if ok {
		list, certain = []uuid.UUID{id}, true
	}
	if own && (len(list) == 0 || !certain && read.Kind == CategoryOther) {
		return nil // private mail
	}
	r.Kind, r.Slots, r.Deadline = read.Kind, read.Slots, read.Deadline
	c.Language, c.Informal = read.Language, read.Informal
	r.Candidates, r.Application = list, nil
	if certain {
		r.Application, r.Candidates = &list[0], nil
	}
	r.Read = true
	if !own && c.Auth.Spam() {
		r.Folder = FolderSpam
		return s.save(ctx, r, c, own)
	}
	// Somebody else can write in a company's name; such a mail is shown, but it changes nothing.
	trusted := own || c.Auth.Proven()
	switch to := effect(read.Kind); {
	case to == "":
	case !read.Sure || !trusted:
		r.Unsure = true
	case certain:
		if r.Before, r.State, err = s.move(ctx, r, to, false); err != nil {
			return err
		}
	}
	if read.Kind == CategoryCode {
		c.Code, c.Link = read.Code, read.Link
		// A link names its site, so it may be offered to every candidate; a code goes to the one form it is for.
		r.CodeWaits = certain || c.Link != "" && len(list) > 0
	}
	if !own {
		r.Delivery = DeliveryPending
	}
	if err := s.save(ctx, r, c, own); err != nil {
		return err
	}
	if (r.Kind == CategoryInvitation || r.Kind == CategoryOffer) && s.o.Notifier != nil {
		if err := s.o.Notifier.MailCame(ctx, r.UserID, message(r, c)); err != nil {
			s.o.Logger.WarnContext(ctx, "no notification about a mail", "err", err)
		}
	}
	if r.Delivery == DeliveryPending {
		return s.queueSend(ctx, r)
	}
	return nil
}

func (s *Service) save(ctx context.Context, r Record, c Content, isNew bool) (err error) {
	if r.Sealed, err = s.cipher.SealMail(ctx, r.UserID, r.ID, c); err != nil {
		return err
	}
	if isNew {
		_, err = s.store.AddMessage(ctx, r)
		return err
	}
	return s.store.UpdateMessage(ctx, r)
}

// queueSend queues the way out. A failure is no failure of the mail: Sweep queues it again.
func (s *Service) queueSend(ctx context.Context, r Record) error {
	if err := s.o.Jobs.Send(ctx, r.UserID, r.ID); err != nil {
		s.o.Logger.WarnContext(ctx, "mail not queued for sending, tried again later", "err", err)
	}
	return nil
}

func (s *Service) threadOf(ctx context.Context, userID uuid.UUID, refs []string) (uuid.UUID, bool, error) {
	var hashes [][]byte
	for _, id := range refs {
		hashes = append(hashes, messageHash(userID, id))
	}
	if len(hashes) == 0 {
		return uuid.Nil, false, nil
	}
	r, err := s.store.ByHash(ctx, userID, hashes)
	if errors.Is(err, ErrNotFound) || err == nil && r.Application == nil {
		return uuid.Nil, false, nil
	}
	if err != nil {
		return uuid.Nil, false, err
	}
	return *r.Application, true, nil
}

// move sets the state a mail proves. It returns both states, empty when nothing changed.
func (s *Service) move(ctx context.Context, r Record, to string, byUser bool) (before, now string, err error) {
	if to == "" || r.Application == nil || s.o.Apps == nil {
		return "", "", nil
	}
	before, moved, err := s.o.Apps.Move(ctx, r.UserID, *r.Application, to, byUser, r.ID)
	if err != nil || !moved {
		return "", "", err
	}
	return before, to, nil
}

// Send takes a mail to where it has to go: on to the user, or from the user to the company. An error means that it is to
// be tried again.
func (s *Service) Send(ctx context.Context, userID, id uuid.UUID) error {
	r, err := s.store.Message(ctx, userID, id)
	if errors.Is(err, ErrNotFound) || err == nil && r.Delivery != DeliveryPending && r.Delivery != DeliveryFailed {
		return nil // a failed one goes out when the operator queues the job again
	}
	if err != nil {
		return err
	}
	if !s.On() {
		return ErrOff
	}
	c, err := s.cipher.OpenMail(ctx, userID, id, r.Sealed)
	if err != nil {
		return err
	}
	var raw []byte
	var to string
	switch {
	case !r.Out:
		raw, to, err = s.forward(ctx, r)
	case r.HasFile:
		if raw, err = s.o.Files.Get(ctx, userID, fileKey(id)); err == nil {
			raw, err = pmail.Relay(raw, letter(c), r.At.Format(time.RFC1123Z))
		}
		to = c.To
	default:
		raw, err = letter(c).Render(r.At.Format(time.RFC1123Z))
		to = c.To
	}
	if errors.Is(err, pmail.ErrLoop) {
		return s.delivered(ctx, r, DeliveryFailed)
	}
	if err != nil {
		return err
	}
	from, err := s.signed(ctx, bounceMark, id)
	if err != nil {
		return err
	}
	if err := s.o.Transport.Deliver(ctx, from, to, raw); err != nil {
		return err
	}
	return s.delivered(ctx, r, DeliverySent)
}

// GiveUp marks a mail that could not be sent after every try. It stays readable in getafjob.
func (s *Service) GiveUp(ctx context.Context, userID, id uuid.UUID) error {
	r, err := s.store.Message(ctx, userID, id)
	if err != nil || r.Delivery != DeliveryPending {
		return err
	}
	return s.delivered(ctx, r, DeliveryFailed)
}

func (s *Service) delivered(ctx context.Context, r Record, state string) error {
	r.Delivery = state
	return s.store.UpdateMessage(ctx, r)
}

func (s *Service) forward(ctx context.Context, r Record) (raw []byte, to string, err error) {
	p, err := s.o.People.Person(ctx, r.UserID)
	if err != nil {
		return nil, "", err
	}
	if raw, err = s.o.Files.Get(ctx, r.UserID, fileKey(r.ID)); err != nil {
		return nil, "", err
	}
	via, err := s.signed(ctx, replyMark, r.ID)
	if err != nil {
		return nil, "", err
	}
	raw, err = pmail.Forward(raw, via, s.o.Suffix)
	return raw, p.Email, err
}

// bounced notes that a mail came back.
func (s *Service) bounced(ctx context.Context, r Record, c Content) error {
	sent, err := s.store.Message(ctx, r.UserID, c.Answers)
	if err == nil && sent.Delivery == DeliverySent {
		err = s.delivered(ctx, sent, DeliveryFailed)
	}
	if err != nil && !errors.Is(err, ErrNotFound) {
		return err
	}
	return s.drop(ctx, r)
}

// relay sends on what the user answered in their own mail program. Only a mail that is proven to come from the user's own
// address goes out; everything else is dropped into the spam folder.
func (s *Service) relay(ctx context.Context, r Record, c Content, p pmail.Parsed) error {
	person, err := s.o.People.Person(ctx, r.UserID)
	if err != nil {
		return err
	}
	auth, first := c.Auth, c.Answers
	c = content(p)
	c.Auth, r.Out, r.Read = auth, true, true
	if !strings.EqualFold(p.From, person.Email) || !auth.Proven() {
		r.Folder = FolderSpam
		return s.save(ctx, r, c, false)
	}
	if p.Auto { // the user's absence note is not for the company
		return s.drop(ctx, r)
	}
	q, err := s.store.Message(ctx, r.UserID, first)
	if err != nil {
		return err
	}
	to, err := s.cipher.OpenMail(ctx, r.UserID, q.ID, q.Sealed)
	if err != nil {
		return err
	}
	a, err := s.address(ctx, r.UserID)
	if err != nil {
		return err
	}
	s.answers(&r, &c, q, to, a, person)
	c.Subject = cut(p.Subject, 500)
	r.Delivery = DeliveryPending
	if err := s.mayWrite(ctx, r.UserID); err != nil && !errors.Is(err, ErrTooMany) {
		return err
	} else if err != nil || noAnswer(c.To) {
		r.Delivery = DeliveryFailed // the user sees that it did not go out
	}
	if err := s.save(ctx, r, c, false); err != nil {
		return err
	}
	if r.Delivery == DeliveryPending {
		return s.queueSend(ctx, r)
	}
	return nil
}

// answers fills the mail r, c as an answer of the user to q.
func (s *Service) answers(r *Record, c *Content, q Record, to Content, a Address, p Person) {
	c.MessageID = pmail.NewMessageID("@" + s.o.Domain)
	c.Address = a.Local + "@" + s.o.Domain
	c.From = (&mail.Address{Name: p.Name, Address: c.Address}).String()
	c.ReplyTo, c.To = c.Address, to.ReplyTo
	if c.To == "" {
		c.To = to.Address
	}
	c.References = append(slices.Clone(to.References), to.MessageID)
	c.Language, c.Informal = to.Language, to.Informal
	r.Out, r.Application, r.Candidates = true, q.Application, nil
	r.Hash = messageHash(r.UserID, c.MessageID)
}

func letter(c Content) pmail.Letter {
	from, err := mail.ParseAddress(c.From)
	if err != nil {
		from = &mail.Address{Address: c.Address}
	}
	l := pmail.Letter{From: *from, To: c.To, Subject: c.Subject, Text: c.Text, MessageID: c.MessageID}
	refs := slices.DeleteFunc(slices.Clone(c.References), func(id string) bool { return id == "" })
	if n := len(refs); n > 0 {
		l.References, l.InReplyTo = refs, refs[n-1]
	}
	return l
}

func (s *Service) mayWrite(ctx context.Context, userID uuid.UUID) error {
	n, err := s.store.CountSent(ctx, userID, s.now().AddDate(0, 0, -1))
	if err == nil && n >= maxSent {
		return ErrTooMany
	}
	return err
}

// DeliverCodes hands codes and links to the forms that wait for them and forgets the ones nobody took in time. It
// returns how many were taken.
func (s *Service) DeliverCodes(ctx context.Context, runs Runs) (int, error) {
	list, err := s.store.WaitingCodes(ctx)
	if err != nil {
		return 0, err
	}
	n := 0
	for _, ref := range list {
		r, err := s.store.Message(ctx, ref.UserID, ref.ID)
		if errors.Is(err, ErrNotFound) {
			continue
		}
		if err != nil {
			return n, err
		}
		c, err := s.cipher.OpenMail(ctx, r.UserID, r.ID, r.Sealed)
		if err != nil {
			return n, err
		}
		to := r.Candidates
		if r.Application != nil {
			to = []uuid.UUID{*r.Application}
		}
		taken := false
		for _, id := range to {
			if c.Code != "" {
				taken = runs.DeliverCode(ctx, r.UserID, id, c.Code) == nil
			} else {
				taken = runs.DeliverLink(ctx, r.UserID, id, c.Link) == nil
			}
			if taken {
				r.Application, r.Candidates = &id, nil
				n++
				break
			}
		}
		if !taken && s.now().Sub(r.At) < codeWindow {
			continue
		}
		c.Code, c.Link, r.CodeWaits = "", "", false
		if err := s.save(ctx, r, c, false); err != nil {
			return n, err
		}
	}
	return n, nil
}

// Sweep queues what got stuck and deletes originals past their time.
func (s *Service) Sweep(ctx context.Context) error {
	now := s.now()
	stuck, err := s.store.Undone(ctx, now.Add(-secondTry))
	if err != nil {
		return err
	}
	for _, r := range stuck {
		queue := s.o.Jobs.Send
		if !r.Read {
			queue = s.o.Jobs.Read
		}
		if err := queue(ctx, r.UserID, r.ID); err != nil {
			return err
		}
	}
	old, err := s.store.OldFiles(ctx, now.AddDate(0, 0, -FileDays))
	if err != nil {
		return err
	}
	for _, ref := range old {
		r, err := s.store.Message(ctx, ref.UserID, ref.ID)
		if err != nil {
			return err
		}
		if err := s.o.Files.Delete(ctx, r.UserID, fileKey(r.ID)); err != nil {
			return err
		}
		r.HasFile = false
		if err := s.store.UpdateMessage(ctx, r); err != nil {
			return err
		}
	}
	return nil
}

// PurgeFiles deletes the originals of a user whose account goes; the rows go with the account.
func (s *Service) PurgeFiles(ctx context.Context, userID uuid.UUID) error {
	ids, err := s.store.UserFiles(ctx, userID)
	for _, id := range ids {
		err = errors.Join(err, s.o.Files.Delete(ctx, userID, fileKey(id)))
	}
	return err
}
