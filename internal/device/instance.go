package device

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"time"
)

const (
	lockFile = "lock"
	pageFile = "page" // where the page of the running program is, for a second start
)

// ErrRunning reports that the program runs already.
var ErrRunning = errors.New("the program is running already")

// Lock makes this process the only one for a directory. The system frees the lock when the process ends.
func Lock(dir string) (release func(), err error) {
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return nil, err
	}
	f, err := os.OpenFile(filepath.Join(dir, lockFile), os.O_CREATE|os.O_RDWR, 0o600) //nolint:gosec // the directory of the program
	if err != nil {
		return nil, err
	}
	if err := lock(f); err != nil {
		_ = f.Close()
		return nil, ErrRunning
	}
	return func() { _ = f.Close() }, nil
}

// LockSoon waits for a program that is about to end, after an update.
func LockSoon(dir string, wait time.Duration) (release func(), err error) {
	for end := time.Now().Add(wait); ; time.Sleep(200 * time.Millisecond) {
		if release, err = Lock(dir); !errors.Is(err, ErrRunning) || time.Now().After(end) {
			return release, err
		}
	}
}

// RunningPage is the link that opens the page of the program that runs already.
func RunningPage(dir string) (string, error) {
	b, err := os.ReadFile(filepath.Join(dir, pageFile)) //nolint:gosec // the directory of the program
	return strings.TrimSpace(string(b)), err
}
