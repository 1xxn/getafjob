package tracking

import (
	"context"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base32"
	"errors"
	"fmt"
	"math/big"
	"strings"

	"github.com/google/uuid"
)

const (
	// letters of the random part: none that looks like another one.
	letters    = "abcdefghjkmnpqrstuvwxyz23456789"
	maxName    = 40
	replyMark  = "r-" // a reply address: answers of the user go to the company
	bounceMark = "b-" // the sender of the envelope: reports of failed delivery come back to it
	macSize    = 10
)

var token = base32.NewEncoding("abcdefghijklmnopqrstuvwxyz234567").WithPadding(base32.NoPadding)

// newLocal makes the part before the @: the name as it would stand in any address, and four random letters.
func newLocal(name string, random int) (string, error) {
	words := strings.FieldsFunc(umlauts.Replace(strings.ToLower(name)), func(r rune) bool { return r < 'a' || r > 'z' })
	base := strings.Join(words, ".")
	if len(base) > maxName {
		base = strings.TrimRight(base[:maxName], ".")
	}
	if base == "" {
		base = "post"
	}
	var b strings.Builder
	b.WriteString(base + ".")
	for range random {
		n, err := rand.Int(rand.Reader, big.NewInt(int64(len(letters))))
		if err != nil {
			return "", err
		}
		b.WriteByte(letters[n.Int64()])
	}
	return b.String(), nil
}

// AddressHash is what stays of an address, so that nobody gets it again.
func AddressHash(local string) []byte {
	h := sha256.Sum256([]byte("getafjob/mail/address/" + local))
	return h[:]
}

// messageHash finds a mail again by its Message-ID; it differs from user to user.
func messageHash(userID uuid.UUID, id string) []byte {
	if id == "" {
		return nil
	}
	h := sha256.Sum256([]byte("getafjob/mail/id/" + userID.String() + "/" + id))
	return h[:]
}

// On reports that the instance has a domain for application addresses and a server to send with.
func (s *Service) On() bool { return s.o.Domain != "" && s.o.Transport != nil }

// Address returns the user's address for employers and whether forms get it. It is made at the first call. Without a
// mail domain it is empty.
func (s *Service) Address(ctx context.Context, userID uuid.UUID) (string, bool, error) {
	if s.o.Domain == "" {
		return "", false, nil
	}
	a, err := s.address(ctx, userID)
	if err != nil {
		return "", false, err
	}
	return a.Local + "@" + s.o.Domain, a.InForms, nil
}

// ExportAddress returns the address of a user who has one, for the data export; it makes none.
func (s *Service) ExportAddress(ctx context.Context, userID uuid.UUID) (string, error) {
	a, err := s.store.Address(ctx, userID)
	if errors.Is(err, ErrNotFound) {
		return "", nil
	}
	if s.o.Domain == "" {
		return a.Local, err
	}
	return a.Local + "@" + s.o.Domain, err
}

func (s *Service) address(ctx context.Context, userID uuid.UUID) (Address, error) {
	a, err := s.store.Address(ctx, userID)
	if !errors.Is(err, ErrNotFound) {
		return a, err
	}
	p, err := s.o.People.Person(ctx, userID)
	if err != nil {
		return Address{}, fmt.Errorf("address: %w", err)
	}
	for try := range 10 {
		local, err := newLocal(p.Name, 4+try/3)
		if err != nil {
			return Address{}, err
		}
		if _, err := s.store.CreateAddress(ctx, userID, local, s.now()); err != nil {
			return Address{}, err
		}
		if a, err = s.store.Address(ctx, userID); !errors.Is(err, ErrNotFound) {
			return a, err
		}
	}
	return Address{}, errors.New("no free address found")
}

// SetAddress says whether forms get the application address and whether the question to a silent company goes out by
// itself.
func (s *Service) SetAddress(ctx context.Context, userID uuid.UUID, inForms, autoFollowUp bool) error {
	if s.o.Domain == "" {
		return ErrOff
	}
	a, err := s.address(ctx, userID)
	if err != nil {
		return err
	}
	a.InForms, a.AutoFollowUp = inForms, autoFollowUp
	return s.store.SetAddress(ctx, a)
}

// AddressSettings returns the switches of SetAddress.
func (s *Service) AddressSettings(ctx context.Context, userID uuid.UUID) (Address, error) {
	if s.o.Domain == "" {
		return Address{}, ErrOff
	}
	return s.address(ctx, userID)
}

// ReadsCodes reports that codes and links from mails reach the user's waiting forms by themselves.
func (s *Service) ReadsCodes(ctx context.Context, userID uuid.UUID) bool {
	if s.On() {
		if a, err := s.store.Address(ctx, userID); err == nil && a.InForms {
			return true
		}
	}
	if s.o.Mailbox == nil || s.o.MailboxOn != nil && !s.o.MailboxOn(ctx) {
		return false
	}
	acc, err := s.store.GetMailbox(ctx, userID)
	return err == nil && acc.Enabled && acc.LastError == ""
}

// signed is an address only getafjob can make: it names a mail and proves it.
func (s *Service) signed(ctx context.Context, mark string, id uuid.UUID) (string, error) {
	mac, err := s.mac(ctx, mark, id)
	if err != nil {
		return "", err
	}
	return mark + token.EncodeToString(append(id[:], mac...)) + "@" + s.o.Domain, nil
}

func (s *Service) mac(ctx context.Context, mark string, id uuid.UUID) ([]byte, error) {
	key, err := s.o.Key(ctx)
	if err != nil {
		return nil, fmt.Errorf("mail key: %w", err)
	}
	h := hmac.New(sha256.New, key)
	h.Write([]byte(mark))
	h.Write(id[:])
	return h.Sum(nil)[:macSize], nil
}

// verify returns the mail a signed address names.
func (s *Service) verify(ctx context.Context, mark, local string) (uuid.UUID, bool, error) {
	b, err := token.DecodeString(strings.TrimPrefix(local, mark))
	if err != nil || len(b) != 16+macSize {
		return uuid.Nil, false, nil //nolint:nilerr // a wrong address is an answer, not a failure
	}
	id := uuid.UUID(b[:16])
	mac, err := s.mac(ctx, mark, id)
	if err != nil {
		return uuid.Nil, false, err
	}
	return id, hmac.Equal(mac, b[16:]), nil
}

// Target is where a mail to one of the instance's addresses belongs.
type Target struct {
	UserID  uuid.UUID
	Answers uuid.UUID // the mail this one answers or reports about; zero: a new mail to the application address
	Bounce  bool
	Support string // the address belongs to support, which takes the mail itself
	// Returned: the sender address of the service itself, where its own mails come back.
	Returned bool
}

// Recipient finds out whose address it is; ErrNotFound for every address that is not ours.
func (s *Service) Recipient(ctx context.Context, addr string) (Target, error) {
	local, domain, ok := strings.Cut(strings.ToLower(strings.Trim(addr, "<> ")), "@")
	if !ok || s.o.Domain == "" || domain != s.o.Domain || len(local) > 64 {
		return Target{}, ErrNotFound
	}
	for _, mark := range []string{replyMark, bounceMark} {
		if !strings.HasPrefix(local, mark) {
			continue
		}
		id, ok, err := s.verify(ctx, mark, local)
		if err != nil {
			return Target{}, err
		}
		if !ok {
			return Target{}, ErrNotFound
		}
		u, err := s.store.MessageOwner(ctx, id)
		return Target{UserID: u, Answers: id, Bounce: mark == bounceMark}, err
	}
	u, err := s.store.AddressOwner(ctx, local)
	return Target{UserID: u}, err
}
