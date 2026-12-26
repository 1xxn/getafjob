package support

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base32"
	"fmt"
	"strings"

	"github.com/google/uuid"
)

// Marks keep the uses of the key apart: an address of a mail never opens a page.
const (
	replyMark  = "support+"
	bounceMark = "support-back+" // the sender of the envelope: reports of failed delivery come back to it
	pageMark   = "page"
	desk       = "support" // the address for a new conversation

	mailMAC = 10 // bytes; the part before the @ has room for 64 characters
	pageMAC = 20
)

var token = base32.NewEncoding("abcdefghijklmnopqrstuvwxyz234567").WithPadding(base32.NoPadding)

func (s *Service) mac(ctx context.Context, mark string, data []byte) ([]byte, error) {
	key, err := s.o.Key(ctx)
	if err != nil {
		return nil, fmt.Errorf("support key: %w", err)
	}
	h := hmac.New(sha256.New, key)
	h.Write([]byte(mark + "\x00"))
	h.Write(data)
	return h.Sum(nil), nil
}

func (s *Service) sign(ctx context.Context, mark string, size int, id uuid.UUID) (string, error) {
	mac, err := s.mac(ctx, mark, id[:])
	if err != nil {
		return "", err
	}
	return token.EncodeToString(append(id[:], mac[:size]...)), nil
}

func (s *Service) verify(ctx context.Context, mark string, size int, signed string) (uuid.UUID, bool, error) {
	b, err := token.DecodeString(signed)
	if err != nil || len(b) != 16+size {
		return uuid.Nil, false, nil //nolint:nilerr // a wrong link is an answer, not a failure
	}
	mac, err := s.mac(ctx, mark, b[:16])
	if err != nil {
		return uuid.Nil, false, err
	}
	return uuid.UUID(b[:16]), hmac.Equal(mac[:size], b[16:]), nil
}

// VisitorLink is the secret part of the page of a visitor's conversation.
func (s *Service) VisitorLink(ctx context.Context, id uuid.UUID) (string, error) {
	return s.sign(ctx, pageMark, pageMAC, id)
}

// VisitorOf returns who holds a link; ErrNotFound for one that is not ours.
func (s *Service) VisitorOf(ctx context.Context, link string) (Who, error) {
	id, ok, err := s.verify(ctx, pageMark, pageMAC, link)
	if err != nil {
		return Who{}, err
	}
	if !ok {
		return Who{}, ErrNotFound
	}
	return Who{Visitor: id}, nil
}

// signedMail is an address that names a conversation, "" without a mail domain.
func (s *Service) signedMail(ctx context.Context, mark string, id uuid.UUID) (string, error) {
	if s.o.Domain == "" {
		return "", nil
	}
	t, err := s.sign(ctx, mark, mailMAC, id)
	return mark + t + "@" + s.o.Domain, err
}

// recipient is what a mail address of support stands for.
type recipient struct {
	conversation uuid.UUID // zero: a new one
	bounce       bool
}

func (s *Service) recipient(ctx context.Context, addr string) (recipient, error) {
	local, domain, ok := strings.Cut(strings.ToLower(strings.Trim(addr, "<> ")), "@")
	if !ok || !s.On() || s.o.Domain == "" || domain != s.o.Domain {
		return recipient{}, ErrNotFound
	}
	if local == desk {
		return recipient{}, nil
	}
	for _, mark := range []string{replyMark, bounceMark} {
		signed, found := strings.CutPrefix(local, mark)
		if !found {
			continue
		}
		id, ok, err := s.verify(ctx, mark, mailMAC, signed)
		if err != nil {
			return recipient{}, err
		}
		if ok {
			return recipient{conversation: id, bounce: mark == bounceMark}, nil
		}
	}
	return recipient{}, ErrNotFound
}

// Address is where people write a mail to support, "" when mail does not come in.
func (s *Service) Address() string {
	if s.o.Domain == "" || !s.On() {
		return ""
	}
	return desk + "@" + s.o.Domain
}

// addressHash finds a visitor's address again without keeping it readable.
func (s *Service) addressHash(ctx context.Context, email string) ([]byte, error) {
	return s.mac(ctx, "address", []byte(strings.ToLower(strings.TrimSpace(email))))
}
