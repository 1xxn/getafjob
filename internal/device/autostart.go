package device

import (
	"io"
	"os"
	"path/filepath"
)

// install copies the running program to a place that stays: people delete what lies in their downloads. It returns the
// file the computer should start.
func install(dir string) (string, error) {
	exe, err := os.Executable()
	if err != nil {
		return "", err
	}
	to := filepath.Join(dir, "bin", "getafjob-device"+filepath.Ext(exe))
	if a, errA := os.Stat(exe); errA == nil {
		if b, errB := os.Stat(to); errB == nil && os.SameFile(a, b) {
			return to, nil
		}
	}
	if err := os.MkdirAll(filepath.Dir(to), 0o700); err != nil {
		return "", err
	}
	in, err := os.Open(exe) //nolint:gosec // this program
	if err != nil {
		return "", err
	}
	defer func() { _ = in.Close() }()
	out, err := os.OpenFile(to+".tmp", os.O_CREATE|os.O_TRUNC|os.O_WRONLY, 0o700) //nolint:gosec // a program has to be executable
	if err != nil {
		return "", err
	}
	_, err = io.Copy(out, in)
	if cerr := out.Close(); err == nil {
		err = cerr
	}
	if err != nil {
		return "", err
	}
	return to, os.Rename(to+".tmp", to)
}
