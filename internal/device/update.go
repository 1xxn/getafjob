package device

import (
	"bufio"
	"bytes"
	"context"
	"crypto/sha256"
	_ "embed"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/1xxn/getafjob/internal/device/minisign"
	"github.com/1xxn/getafjob/internal/platform/buildinfo"
)

// releases is where the files of the newest release lie.
const releases = "https://github.com/1xxn/getafjob/releases/latest/download/"

// updateKey is the public key of the releases; while the file is empty no build updates itself (docs/operations.md).
//
//go:embed update.pub
var updateKey string

const (
	sumsFile    = "checksums.txt"
	updateEvery = 12 * time.Hour
	updateFirst = time.Minute
	updateRetry = time.Minute // until nothing is being filled in
	maxProgram  = 200 << 20
	// VersionComment starts the signed comment that names the version of a release.
	VersionComment = "version:"
)

// Updater replaces the program with the one of a newer release whose signature fits.
type Updater struct {
	URL     string // of the files, ending with a slash
	Key     minisign.PublicKey
	Version string // of the running program
	Exe     string // its file
	Args    []string
	Client  *http.Client

	mu   sync.Mutex
	next string // a newer version that is about to take over
}

// NewUpdater returns the updater of a release build, nil for any other.
func NewUpdater(args []string) *Updater {
	key, err := minisign.ParsePublicKey(updateKey)
	if _, ok := version(buildinfo.Version); err != nil || !ok {
		return nil
	}
	exe, err := os.Executable()
	if err != nil {
		return nil
	}
	_ = os.Remove(exe + ".old") // of the last update; it was still running then
	return &Updater{URL: releases, Key: key, Version: buildinfo.Version, Exe: exe, Args: args, Client: &http.Client{Timeout: 10 * time.Minute}}
}

// Next is the version that takes over as soon as nothing is being filled in, "" for none.
func (u *Updater) Next() string {
	if u == nil {
		return ""
	}
	u.mu.Lock()
	defer u.mu.Unlock()
	return u.next
}

func (u *Updater) loop(ctx context.Context, idle func() bool, done chan<- func() error, log *slog.Logger) {
	wait := updateFirst
	for {
		select {
		case <-ctx.Done():
			return
		case <-time.After(wait):
		}
		wait = updateEvery
		next, file, err := u.fetch(ctx)
		if err != nil {
			log.Warn("update", "err", err)
			continue
		}
		if file == "" {
			continue
		}
		u.mu.Lock()
		u.next = next
		u.mu.Unlock()
		for !idle() {
			select {
			case <-ctx.Done():
				return
			case <-time.After(updateRetry):
			}
		}
		if err := u.replace(file); err != nil {
			log.Warn("update not put in place", "version", next, "err", err)
			continue
		}
		log.Info("updated", "version", next)
		select {
		case done <- u.restart:
		case <-ctx.Done():
		}
		return
	}
}

// fetch downloads a newer version next to the running one and returns its file, "" when there is none. The version comes
// from the signed comment, so nobody can offer an old release as a new one.
func (u *Updater) fetch(ctx context.Context) (next, file string, err error) {
	sums, err := u.get(ctx, sumsFile, 1<<20)
	if err != nil {
		return "", "", err
	}
	sig, err := u.get(ctx, sumsFile+".minisig", 64<<10)
	if err != nil {
		return "", "", err
	}
	comment, err := u.Key.Verify(sums, sig)
	if err != nil {
		return "", "", err
	}
	next, ok := strings.CutPrefix(comment, VersionComment)
	if !ok || !newer(next, u.Version) {
		return "", "", nil
	}
	name := "getafjob-device_" + system() + "_" + runtime.GOARCH
	if runtime.GOOS == "windows" {
		name += ".exe"
	}
	want, err := sumOf(sums, name)
	if err != nil {
		return "", "", err
	}
	file = u.Exe + ".new"
	if runtime.GOOS == "windows" {
		file = strings.TrimSuffix(u.Exe, ".exe") + ".new.exe" // it has to start for the check below
	}
	if err := u.download(ctx, name, file, want); err != nil {
		_ = os.Remove(file)
		return "", "", err
	}
	out, err := exec.CommandContext(ctx, file, "version").Output() // its signature was just checked
	if got := strings.TrimSpace(string(out)); err != nil || got != next {
		_ = os.Remove(file)
		return "", "", fmt.Errorf("version %s does not start: %q, %w", next, got, err)
	}
	return next, file, nil
}

func (u *Updater) open(ctx context.Context, name string) (io.ReadCloser, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u.URL+name, nil)
	if err != nil {
		return nil, err
	}
	res, err := u.Client.Do(req)
	if err != nil {
		return nil, err
	}
	if res.StatusCode != http.StatusOK {
		_ = res.Body.Close()
		return nil, fmt.Errorf("%s: %s", name, res.Status)
	}
	return res.Body, nil
}

func (u *Updater) get(ctx context.Context, name string, most int64) ([]byte, error) {
	body, err := u.open(ctx, name)
	if err != nil {
		return nil, err
	}
	defer func() { _ = body.Close() }()
	return io.ReadAll(io.LimitReader(body, most))
}

func (u *Updater) download(ctx context.Context, name, file, want string) error {
	body, err := u.open(ctx, name)
	if err != nil {
		return err
	}
	defer func() { _ = body.Close() }()
	f, err := os.OpenFile(file, os.O_CREATE|os.O_TRUNC|os.O_WRONLY, 0o700) //nolint:gosec // a program has to be executable
	if err != nil {
		return err
	}
	h := sha256.New()
	_, err = io.Copy(io.MultiWriter(f, h), io.LimitReader(body, maxProgram))
	if err = errors.Join(err, f.Close()); err != nil {
		return err
	}
	if got := hex.EncodeToString(h.Sum(nil)); got != want {
		return fmt.Errorf("%s is not the file that was signed: %s, want %s", name, got, want)
	}
	return nil
}

// replace puts the new file where the running one lies. Windows lets a running program be renamed, not deleted.
func (u *Updater) replace(file string) error {
	old := u.Exe + ".old"
	_ = os.Remove(old)
	if err := os.Rename(u.Exe, old); err != nil {
		return err
	}
	if err := os.Rename(file, u.Exe); err != nil {
		return errors.Join(err, os.Rename(old, u.Exe))
	}
	return nil
}

// restart starts the new version, which waits for this one to end.
func (u *Updater) restart() error {
	cmd := exec.CommandContext(context.Background(), u.Exe, append([]string{"-background", "-after-update"}, u.Args...)...) //nolint:gosec // this program
	cmd.Dir = filepath.Dir(u.Exe)
	return cmd.Start()
}

// sumOf is the checksum of a file in the list of a release.
func sumOf(sums []byte, name string) (string, error) {
	for sc := bufio.NewScanner(bytes.NewReader(sums)); sc.Scan(); {
		if f := strings.Fields(sc.Text()); len(f) == 2 && strings.TrimPrefix(f[1], "*") == name {
			return f[0], nil
		}
	}
	return "", fmt.Errorf("the release has no %s", name)
}

// version reads "1.2.3" or "v1.2.3"; anything else, versions before a release too, is none.
func version(s string) (v [3]int, ok bool) {
	parts := strings.Split(strings.TrimPrefix(s, "v"), ".")
	if len(parts) != 3 {
		return v, false
	}
	for i, p := range parts {
		n, err := strconv.Atoi(p)
		if err != nil || n < 0 {
			return v, false
		}
		v[i] = n
	}
	return v, true
}

func newer(a, b string) bool {
	x, okA := version(a)
	y, okB := version(b)
	if !okA || !okB {
		return false
	}
	for i := range x {
		if x[i] != y[i] {
			return x[i] > y[i]
		}
	}
	return false
}
