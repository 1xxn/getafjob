package tracking

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/google/uuid"
)

// SaveMailbox stores the settings of the user's own mailbox. An empty password keeps the stored one.
func (s *Service) SaveMailbox(ctx context.Context, userID uuid.UUID, host string, port int, tls bool, username, password string, enabled bool) error {
	host, username = strings.TrimSpace(host), strings.TrimSpace(username)
	if host == "" {
		return errors.New("mailbox host is required")
	}
	if username == "" {
		return errors.New("mailbox username is required")
	}
	if port <= 0 {
		port = 993
	}
	acc := MailboxAccount{UserID: userID, Host: host, Port: port, TLS: tls, Username: username, Enabled: enabled, CreatedAt: s.now()}
	if password != "" {
		sealed, err := s.cipher.SealPassword(ctx, userID, password)
		if err != nil {
			return fmt.Errorf("sealing password: %w", err)
		}
		acc.EncryptedPassword = sealed
	} else {
		old, err := s.store.GetMailbox(ctx, userID)
		if err != nil {
			return errors.New("password is required for new mailbox")
		}
		acc.EncryptedPassword = old.EncryptedPassword
	}
	return s.store.SaveMailbox(ctx, acc)
}

// GetMailbox returns the settings of the user's own mailbox.
func (s *Service) GetMailbox(ctx context.Context, userID uuid.UUID) (MailboxAccount, error) {
	return s.store.GetMailbox(ctx, userID)
}

// CheckMailbox reads the new mails of the user's own mailbox and returns how many belong to applications. Only those are
// kept; every other mail is private and forgotten at once. The mailbox itself stays as it is.
func (s *Service) CheckMailbox(ctx context.Context, userID uuid.UUID) (int, error) {
	acc, err := s.store.GetMailbox(ctx, userID)
	if errors.Is(err, ErrNotFound) || err == nil && !acc.Enabled {
		return 0, nil
	}
	if err != nil {
		return 0, err
	}
	pass, err := s.cipher.OpenPassword(ctx, userID, acc.EncryptedPassword)
	if err != nil {
		return 0, errors.Join(fmt.Errorf("opening password: %w", err),
			s.store.UpdateMailboxCursor(ctx, userID, acc.LastUID, acc.UIDValidity, s.now(), "password cannot be read"))
	}
	list, uid, validity, err := s.o.Mailbox.FetchNewMessages(ctx, acc, pass)
	if err != nil {
		return 0, errors.Join(fmt.Errorf("fetching mail: %w", err),
			s.store.UpdateMailboxCursor(ctx, userID, acc.LastUID, acc.UIDValidity, s.now(), err.Error()))
	}
	n := 0
	for _, m := range list {
		took, err := s.takeOwn(ctx, userID, m)
		if err != nil {
			return n, err
		}
		if took {
			n++
		}
	}
	return n, s.store.UpdateMailboxCursor(ctx, userID, uid, validity, s.now(), "")
}

func (s *Service) takeOwn(ctx context.Context, userID uuid.UUID, m Mail) (bool, error) {
	now := s.now()
	if m.Forwarded || m.Auto { // passed on by getafjob: it is known from the application address
		return false, nil
	}
	r := Record{ID: uuid.New(), UserID: userID, Via: ViaMailbox, Folder: FolderInbox, At: now, CreatedAt: now,
		Hash: messageHash(userID, m.MessageID)}
	if d := m.Date; !d.IsZero() && d.Before(now) {
		r.At = d // the first check reads mails that came days ago
	}
	if known, err := s.store.Known(ctx, userID, r.Hash, r.ID); err != nil || known {
		return false, err
	}
	if err := s.take(ctx, r, content(m.Parsed), m, true); err != nil {
		return false, err
	}
	return s.store.Known(ctx, userID, r.Hash, uuid.Nil)
}

// CheckMailboxes checks the users' own mailboxes; waiting limits it to users with a form that waits right now. One that
// fails does not stop the others.
func (s *Service) CheckMailboxes(ctx context.Context, waiting bool) (int, error) {
	var since *time.Time
	if waiting {
		t := s.now().Add(-codeWindow)
		since = &t
	}
	users, err := s.store.EnabledMailboxes(ctx, since)
	if err != nil {
		return 0, err
	}
	n := 0
	for _, u := range users {
		if _, err := s.CheckMailbox(ctx, u); err != nil {
			s.o.Logger.WarnContext(ctx, "mailbox not checked", "user_id", u, "err", err)
			continue
		}
		n++
	}
	return n, ctx.Err()
}
