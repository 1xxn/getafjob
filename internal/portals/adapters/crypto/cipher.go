package crypto

import (
	"context"
	"encoding/json"

	"github.com/google/uuid"

	"github.com/1xxn/getafjob/internal/platform/crypto"
	"github.com/1xxn/getafjob/internal/portals"
)

// Cipher implements portals.SessionCipher using envelope encryption.
type Cipher struct {
	envelope *crypto.Envelope
}

var _ portals.SessionCipher = (*Cipher)(nil)

// NewCipher returns a new envelope-backed session cipher.
func NewCipher(envelope *crypto.Envelope) *Cipher {
	return &Cipher{envelope: envelope}
}

func purpose(portal string) string {
	return "portal_session:" + portal
}

// SealCookies seals the plaintext cookies JSON bound to the user and portal.
func (c *Cipher) SealCookies(ctx context.Context, userID uuid.UUID, portal string, cookiesJSON []byte) ([]byte, error) {
	return c.envelope.Seal(ctx, userID, purpose(portal), cookiesJSON)
}

// OpenCookies opens the ciphertext cookies bound to the user and portal.
func (c *Cipher) OpenCookies(ctx context.Context, userID uuid.UUID, portal string, ciphertext []byte) ([]byte, error) {
	return c.envelope.Open(ctx, userID, purpose(portal), ciphertext)
}

var _ portals.SiteCipher = (*Cipher)(nil)

type login struct {
	Login    string `json:"login"`
	Password string `json:"password"`
}

func sitePurpose(site string) string { return "site_account:" + site }

// SealLogin seals the login of an account bound to the user and the site.
func (c *Cipher) SealLogin(ctx context.Context, userID uuid.UUID, site, name, password string) ([]byte, error) {
	b, err := json.Marshal(login{Login: name, Password: password}) //nolint:gosec // sealed on the next lines
	if err != nil {
		return nil, err
	}
	return c.envelope.Seal(ctx, userID, sitePurpose(site), b)
}

// OpenLogin opens the login of an account.
func (c *Cipher) OpenLogin(ctx context.Context, userID uuid.UUID, site string, sealed []byte) (name, password string, err error) {
	b, err := c.envelope.Open(ctx, userID, sitePurpose(site), sealed)
	if err != nil {
		return "", "", err
	}
	var l login
	if err := json.Unmarshal(b, &l); err != nil {
		return "", "", err
	}
	return l.Login, l.Password, nil
}
