package support

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/google/uuid"

	"github.com/1xxn/getafjob/internal/platform/i18n"
	pmail "github.com/1xxn/getafjob/internal/platform/mail"
	"github.com/1xxn/getafjob/internal/platform/prose"
)

// sendLink asks a visitor to confirm their address. The mail says nothing of what they wrote: with a foreign address in
// the form it would be spam in our name.
func (s *Service) sendLink(ctx context.Context, c Conversation) error {
	link, err := s.VisitorLink(ctx, c.ID)
	if err != nil {
		return err
	}
	l := c.Locale
	n := pmail.Notice{Kind: "support_confirm", Locale: l, Subject: i18n.T(l, "mail.support.confirm.subject", nil), Button: i18n.T(l, "mail.support.confirm.button", nil),
		Text: i18n.T(l, "mail.support.confirm.text", map[string]any{"link": s.o.BaseURL + "/help/m/" + link}), Reason: i18n.T(l, "mail.support.confirm.reason", nil)}
	n.Frame = s.frame(ctx)
	return s.o.Transport.Deliver(ctx, s.o.From, c.Visitor.Email, pmail.Compose(s.o.From, n.Message(c.Visitor.Email), s.now()))
}

func (s *Service) frame(ctx context.Context) pmail.Frame {
	if s.o.Frame == nil {
		return pmail.Frame{}
	}
	return s.o.Frame(ctx)
}

// send mails what support wrote and the customer has not read.
func (s *Service) send(ctx context.Context, c Conversation, to string, l i18n.Locale, list []Message) error {
	path := "/help/messages/" + c.ID.String()
	if c.User == uuid.Nil {
		link, err := s.VisitorLink(ctx, c.ID)
		if err != nil {
			return err
		}
		path = "/help/m/" + link
	}
	reply, err := s.signedMail(ctx, replyMark, c.ID)
	if err != nil {
		return err
	}
	envelope, err := s.signedMail(ctx, bounceMark, c.ID)
	if err != nil {
		return err
	}
	if reply == "" {
		reply, envelope = s.o.Email, s.o.From
	}
	var parts []string
	files := 0
	for _, m := range list {
		if t := alone(m.Text); t != "" {
			parts = append(parts, t)
		}
		files += len(m.Files)
	}
	if files > 0 {
		parts = append(parts, i18n.T(l, "mail.support.files", map[string]any{"n": files}))
	}
	if name := list[len(list)-1].Name; name != "" {
		parts = append(parts, name)
	}
	parts = append(parts, s.o.BaseURL+path)
	n := pmail.Notice{Kind: "support_answer", Locale: l, Subject: i18n.T(l, "mail.support.answer.subject", map[string]any{"number": c.Number}), Text: strings.Join(parts, "\n\n"),
		Button: i18n.T(l, "mail.support.answer.button", nil), Reason: i18n.T(l, "mail.support.answer.reason", nil), ReplyTo: reply}
	n.Frame = s.frame(ctx)
	msg := n.Message(to)
	msg.Thread = "support-" + c.ID.String() + "@" + s.o.From[strings.LastIndex(s.o.From, "@")+1:]
	return s.o.Transport.Deliver(ctx, envelope, to, pmail.Compose(s.o.From, msg, s.now()))
}

// alone keeps a link in an answer a link: a paragraph that is nothing else would become the button of the mail.
func alone(text string) string {
	paras := strings.Split(text, "\n\n")
	for i, p := range paras {
		p = strings.TrimSpace(p)
		if strings.HasPrefix(p, "http") && !strings.ContainsAny(p, " \n") {
			p = "- " + p
		}
		paras[i] = strings.TrimPrefix(p, "# ")
	}
	return strings.Join(paras, "\n\n")
}

// Owns reports whether a mail address belongs to support; ErrNotFound when it does not.
func (s *Service) Owns(ctx context.Context, addr string) error {
	_, err := s.recipient(ctx, addr)
	return err
}

// envelope is what the receiving server knows about a mail; it lies before the mail in the file store.
type envelope struct {
	To, Sender string
	Auth       pmail.Auth
}

func mailKey(id uuid.UUID) string { return "support-mail/" + id.String() }

// Receive stores a mail to support before the sending server hears that it was taken. The worker reads it.
func (s *Service) Receive(ctx context.Context, to, sender string, auth pmail.Auth, raw []byte) error {
	head, err := json.Marshal(envelope{To: to, Sender: sender, Auth: auth})
	if err != nil {
		return err
	}
	id := uuid.New()
	if err := s.o.Files.Put(ctx, uuid.Nil, mailKey(id), append(append(head, '\n'), raw...)); err != nil {
		return fmt.Errorf("store mail: %w", err)
	}
	if err := s.o.Jobs.Read(ctx, id); err != nil {
		return errors.Join(err, s.o.Files.Delete(ctx, uuid.Nil, mailKey(id))) // the other server sends it again
	}
	return nil
}

// ReadMail puts a stored mail into its thread.
func (s *Service) ReadMail(ctx context.Context, id uuid.UUID) error {
	data, err := s.o.Files.Get(ctx, uuid.Nil, mailKey(id))
	if err != nil {
		return err
	}
	head, raw, _ := bytes.Cut(data, []byte("\n"))
	var e envelope
	if err := json.Unmarshal(head, &e); err != nil {
		return err
	}
	if err := s.take(ctx, e, raw); err != nil {
		return err
	}
	return s.o.Files.Delete(ctx, uuid.Nil, mailKey(id))
}

func (s *Service) take(ctx context.Context, e envelope, raw []byte) error {
	to, err := s.recipient(ctx, e.To)
	if errors.Is(err, ErrNotFound) {
		return nil
	}
	if err != nil {
		return err
	}
	p, err := pmail.Parse(raw)
	if to.bounce {
		return s.bounced(ctx, to.conversation)
	}
	// What a machine wrote gets no place here, so that two machines never talk to each other.
	if err != nil || e.Sender == "" || p.Bulk || p.Generated || p.From == "" {
		s.o.Logger.InfoContext(ctx, "mail to support left out", "automatic", p.Generated, "list", p.Bulk)
		return nil //nolint:nilerr // a mail nobody can read is left out for good
	}
	id := p.MessageID
	if id == "" {
		id = string(raw)
	}
	hash, err := s.mac(ctx, "mail", []byte(to.conversation.String()+id))
	if err != nil {
		return err
	}
	content := s.mailContent(p, raw)
	if content.Text == "" && len(content.Files) == 0 {
		return nil
	}
	if to.conversation == uuid.Nil {
		return s.newByMail(ctx, p, e.Auth, content, hash)
	}
	return s.replyByMail(ctx, to.conversation, p, e.Auth, content, hash)
}

func (s *Service) mailContent(p pmail.Parsed, raw []byte) Content {
	c := Content{Text: clip(clean(pmail.OwnWords(p.Text)), MaxText)}
	files, left := pmail.Files(raw, MaxFiles, MaxFile)
	for _, f := range files {
		if x, ok := accepted(File{Name: f.Name, Data: f.Data}); ok {
			c.Files = append(c.Files, x)
		}
	}
	if left {
		c.Code = CodeLeftOut
	}
	return c
}

func (s *Service) bounced(ctx context.Context, id uuid.UUID) error {
	c, err := s.get(ctx, id)
	if errors.Is(err, ErrNotFound) {
		return nil
	}
	if err != nil {
		return err
	}
	return s.store.MailFailed(ctx, c)
}

func (s *Service) replyByMail(ctx context.Context, id uuid.UUID, p pmail.Parsed, auth pmail.Auth, content Content, hash []byte) error {
	c, err := s.get(ctx, id)
	if errors.Is(err, ErrNotFound) {
		return nil // the account or the conversation is gone
	}
	if err != nil {
		return err
	}
	own := c.Email
	if c.User != uuid.Nil {
		person, err := s.store.Person(ctx, c.User)
		if err != nil {
			return err
		}
		own = person.Email
	}
	if !strings.EqualFold(p.From, own) || !auth.Proven() {
		content.From = p.From // people answer from another address; the operator sees that
	}
	n, err := s.store.Written(ctx, c.Who(), c.ID, s.now().Add(-24*time.Hour))
	if err != nil {
		return err
	}
	if n >= maxMailsPerDay {
		s.o.Logger.WarnContext(ctx, "too many mails in one conversation, one left out", "conversation", c.Number)
		return nil
	}
	added, err := s.write(ctx, c, FromCustomer, content, hash)
	if added {
		s.wake(ctx)
	}
	return err
}

// newByMail makes a conversation of a mail to the support address. It gets no automatic answer. Who is proven to write
// from the address of an account finds the thread in the app.
func (s *Service) newByMail(ctx context.Context, p pmail.Parsed, auth pmail.Auth, content Content, hash []byte) error {
	if auth.Spam() {
		s.o.Logger.InfoContext(ctx, "mail to support left out", "spam", true)
		return nil
	}
	if p.Subject != "" {
		content.Text = clip(p.Subject+"\n\n"+content.Text, MaxText)
	}
	now := s.now()
	c := Stored{Conversation: Conversation{ID: uuid.New(), Locale: i18n.Parse(prose.Language(content.Text)), Topic: TopicOther, State: New,
		OpenedAt: now, LastAt: now, WaitingSince: now, CustomerReadAt: now}}
	if auth.Proven() {
		u, err := s.store.UserByEmail(ctx, p.From)
		if err != nil && !errors.Is(err, ErrNotFound) {
			return err
		}
		c.User = u
	}
	if c.User == uuid.Nil {
		c.Visitor = Visitor{Email: p.From, Name: clip(oneLine(p.FromName), MaxName)}
		if !auth.Proven() {
			content.From = p.From // the sender could not be checked
		}
		if err := s.sealVisitor(ctx, &c); err != nil {
			return err
		}
	}
	if err := s.mayOpen(ctx, c, now); errors.Is(err, ErrTooMany) {
		s.o.Logger.WarnContext(ctx, "too many new mails of one address, one left out")
		return nil
	} else if err != nil {
		return err
	}
	if _, err := s.create(ctx, &c, content, hash); err != nil && !errors.Is(err, ErrKnown) {
		return err
	}
	s.wake(ctx)
	return nil
}
