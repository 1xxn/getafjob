//go:build !windows && !darwin

package device

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
)

// tokenFile keeps the token in a file only this user can read. Not every Linux has a keyring, and none without a desktop.
type tokenFile struct{ path string }

// NewVault returns the vault of this system for the files in dir.
func NewVault(dir string) Vault { return tokenFile{filepath.Join(dir, "token")} }

func (v tokenFile) Load() (string, error) {
	b, err := os.ReadFile(v.path)
	if errors.Is(err, fs.ErrNotExist) {
		return "", nil
	}
	return strings.TrimSpace(string(b)), err
}

func (v tokenFile) Save(token string) error {
	if err := v.Clear(); err != nil { // an old file could have looser rights
		return err
	}
	return os.WriteFile(v.path, []byte(token), 0o600)
}

func (v tokenFile) Clear() error {
	if err := os.Remove(v.path); !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	return nil
}
