package device

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"unsafe"

	"golang.org/x/sys/windows"
)

// dpapi keeps the token in a file only this Windows user on this computer can open (Data Protection API).
type dpapi struct{ path string }

// NewVault returns the vault of this system for the files in dir.
func NewVault(dir string) Vault { return dpapi{filepath.Join(dir, "token")} }

func blob(b []byte) *windows.DataBlob {
	if len(b) == 0 {
		return &windows.DataBlob{}
	}
	return &windows.DataBlob{Size: uint32(len(b)), Data: &b[0]} //nolint:gosec // a token
}

func take(b windows.DataBlob) []byte {
	out := append([]byte(nil), unsafe.Slice(b.Data, b.Size)...)      //nolint:gosec // memory of the system, copied
	_, _ = windows.LocalFree(windows.Handle(unsafe.Pointer(b.Data))) //nolint:gosec // as the call asks for
	return out
}

func (v dpapi) Load() (string, error) {
	b, err := os.ReadFile(v.path)
	if errors.Is(err, fs.ErrNotExist) {
		return "", nil
	}
	if err != nil {
		return "", err
	}
	var out windows.DataBlob
	if err := windows.CryptUnprotectData(blob(b), nil, nil, 0, nil, windows.CRYPTPROTECT_UI_FORBIDDEN, &out); err != nil {
		return "", err
	}
	return string(take(out)), nil
}

func (v dpapi) Save(token string) error {
	var out windows.DataBlob
	if err := windows.CryptProtectData(blob([]byte(token)), nil, nil, 0, nil, windows.CRYPTPROTECT_UI_FORBIDDEN, &out); err != nil {
		return err
	}
	return os.WriteFile(v.path, take(out), 0o600)
}

func (v dpapi) Clear() error {
	if err := os.Remove(v.path); !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	return nil
}
