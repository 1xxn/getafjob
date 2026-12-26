package crypto

import (
	"crypto/cipher"
	"crypto/hkdf"
	"crypto/hmac"
	"crypto/sha256"
)

// Box seals data under a secret that belongs to no user: a random token only a visitor holds, or a secret of the
// instance (SystemSecret). The key is derived per purpose, so one secret can serve several.
type Box struct {
	aead    cipher.AEAD
	mark    []byte
	purpose string
}

// NewBox derives the key for purpose from secret, which must be random and at least 32 bytes long.
func NewBox(secret []byte, purpose string) (*Box, error) {
	if len(secret) < KeySize || purpose == "" {
		return nil, ErrDecrypt
	}
	key, err := hkdf.Key(sha256.New, secret, nil, "getafjob/v1/box/"+purpose, KeySize)
	if err != nil {
		return nil, err
	}
	a, err := newAEAD(key)
	if err != nil {
		return nil, err
	}
	mark, err := hkdf.Key(sha256.New, secret, nil, "getafjob/v1/mark/"+purpose, KeySize)
	if err != nil {
		return nil, err
	}
	return &Box{aead: a, mark: mark, purpose: purpose}, nil
}

// Mark is a keyed hash: it finds a value again without storing it. name keeps the marks of different things apart.
func (b *Box) Mark(name, value string) []byte {
	m := hmac.New(sha256.New, b.mark)
	m.Write([]byte(name + "/" + value))
	return m.Sum(nil)
}

// Seal encrypts plaintext; name binds it to its place, such as the ID of its row.
func (b *Box) Seal(name string, plaintext []byte) ([]byte, error) {
	return seal(b.aead, plaintext, []byte(b.purpose+"/"+name))
}

// Open decrypts what Seal returned for the same name.
func (b *Box) Open(name string, ciphertext []byte) ([]byte, error) {
	return open(b.aead, ciphertext, []byte(b.purpose+"/"+name))
}
