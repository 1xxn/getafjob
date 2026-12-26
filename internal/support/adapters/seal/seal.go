// Package seal encrypts what people write to support: for users with their own key, so that it goes with the account, for
// visitors with a key of the instance.
package seal

import (
	"context"

	"github.com/google/uuid"

	"github.com/1xxn/getafjob/internal/platform/blob"
	"github.com/1xxn/getafjob/internal/platform/crypto"
	"github.com/1xxn/getafjob/internal/support"
)

// Cipher implements support.Cipher.
type Cipher struct {
	env *crypto.Envelope
	key func(ctx context.Context) ([]byte, error)
}

var (
	_ support.Cipher = (*Cipher)(nil)
	_ support.Files  = (*Files)(nil)
)

// New returns a cipher; key is a secret of the instance.
func New(env *crypto.Envelope, key func(ctx context.Context) ([]byte, error)) *Cipher {
	return &Cipher{env: env, key: key}
}

func (c *Cipher) box(ctx context.Context) (*crypto.Box, error) {
	k, err := c.key(ctx)
	if err != nil {
		return nil, err
	}
	return crypto.NewBox(k, "support")
}

// Seal implements support.Cipher.
func (c *Cipher) Seal(ctx context.Context, user uuid.UUID, name string, data []byte) ([]byte, error) {
	if user != uuid.Nil {
		return c.env.Seal(ctx, user, "support:"+name, data)
	}
	b, err := c.box(ctx)
	if err != nil {
		return nil, err
	}
	return b.Seal(name, data)
}

// Open implements support.Cipher.
func (c *Cipher) Open(ctx context.Context, user uuid.UUID, name string, sealed []byte) ([]byte, error) {
	if user != uuid.Nil {
		return c.env.Open(ctx, user, "support:"+name, sealed)
	}
	b, err := c.box(ctx)
	if err != nil {
		return nil, err
	}
	return b.Open(name, sealed)
}

// Files implements support.Files on the file store of the instance.
type Files struct {
	users  *blob.Sealed
	store  blob.Store
	cipher *Cipher
}

// NewFiles returns the files of support.
func NewFiles(users *blob.Sealed, store blob.Store, c *Cipher) *Files {
	return &Files{users: users, store: store, cipher: c}
}

const visitors = "visitors/"

// Put implements support.Files.
func (f *Files) Put(ctx context.Context, user uuid.UUID, key string, data []byte) error {
	if user != uuid.Nil {
		return f.users.Put(ctx, user, key, data)
	}
	if !blob.ValidKey(visitors + key) {
		return blob.ErrBadKey
	}
	sealed, err := f.cipher.Seal(ctx, uuid.Nil, "file:"+key, data)
	if err != nil {
		return err
	}
	return f.store.Put(ctx, visitors+key, sealed)
}

// Get implements support.Files.
func (f *Files) Get(ctx context.Context, user uuid.UUID, key string) ([]byte, error) {
	if user != uuid.Nil {
		return f.users.Get(ctx, user, key)
	}
	sealed, err := f.store.Get(ctx, visitors+key)
	if err != nil {
		return nil, err
	}
	return f.cipher.Open(ctx, uuid.Nil, "file:"+key, sealed)
}

// Delete implements support.Files.
func (f *Files) Delete(ctx context.Context, user uuid.UUID, key string) error {
	if user != uuid.Nil {
		return f.users.Delete(ctx, user, key)
	}
	return f.store.Delete(ctx, visitors+key)
}
