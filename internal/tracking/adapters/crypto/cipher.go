package crypto

import (
	"context"
	"encoding/json"

	"github.com/google/uuid"

	"github.com/1xxn/getafjob/internal/platform/crypto"
	"github.com/1xxn/getafjob/internal/tracking"
)

const purposeMailPassword = "mail_password"

// Cipher implements tracking.Cipher with envelope encryption.
type Cipher struct {
	envelope *crypto.Envelope
}

var _ tracking.Cipher = (*Cipher)(nil)

// NewCipher returns a new envelope-backed password cipher.
func NewCipher(envelope *crypto.Envelope) *Cipher {
	return &Cipher{envelope: envelope}
}

// SealPassword seals the plaintext password bound to the user.
func (c *Cipher) SealPassword(ctx context.Context, userID uuid.UUID, password string) ([]byte, error) {
	return c.envelope.Seal(ctx, userID, purposeMailPassword, []byte(password))
}

// OpenPassword opens the ciphertext password bound to the user.
func (c *Cipher) OpenPassword(ctx context.Context, userID uuid.UUID, ciphertext []byte) (string, error) {
	b, err := c.envelope.Open(ctx, userID, purposeMailPassword, ciphertext)
	if err != nil {
		return "", err
	}
	return string(b), nil
}

func mailPurpose(id uuid.UUID) string { return "tracking_mail:" + id.String() }

// SealMail seals what a mail says, bound to the user and the mail.
func (c *Cipher) SealMail(ctx context.Context, userID, id uuid.UUID, m tracking.Content) ([]byte, error) {
	b, err := json.Marshal(m)
	if err != nil {
		return nil, err
	}
	return c.envelope.Seal(ctx, userID, mailPurpose(id), b)
}

// OpenMail opens a sealed mail.
func (c *Cipher) OpenMail(ctx context.Context, userID, id uuid.UUID, sealed []byte) (tracking.Content, error) {
	var m tracking.Content
	b, err := c.envelope.Open(ctx, userID, mailPurpose(id), sealed)
	if err != nil {
		return m, err
	}
	return m, json.Unmarshal(b, &m)
}
