// Package backup keeps the database and the files of the instance in a second place, encrypted with restic: a copy of
// the cluster every night with the log of changes every few minutes, so that little is lost, and a portable dump that is
// kept longer. It also brings them back, and proves every night that it can.
//
// The keys that open what accounts have sealed are left out of the dump and kept for a week only: once an account is
// deleted, its contents cannot be read in any backup after that time.
package backup

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync/atomic"
	"syscall"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/1xxn/getafjob/internal/platform/config"
)

// Kind is a kind of backup, also the tag of its snapshots and the kind in the table backups.
type Kind string

// Kinds.
const (
	Dump  Kind = "dump"
	Keys  Kind = "keys"
	Base  Kind = "base"
	WAL   Kind = "wal"
	Files Kind = "files"
	Check Kind = "check"
)

// Kinds in the order of a night: what a restore needs first comes first, the check looks at all of them.
var Kinds = []Kind{Base, WAL, Dump, Keys, Files, Check}

// keep is how long restic keeps the snapshots of a kind. Base, log and keys hold the keys of deleted accounts, so they
// go after a week; the privacy policy names both times (legal.privacy.retention.text).
var keep = map[Kind][]string{
	Base:  {"--keep-within", "7d"},
	WAL:   {"--keep-within", "1d", "--keep-within-daily", "7d"},
	Keys:  {"--keep-within-hourly", "1d", "--keep-within-daily", "7d"},
	Dump:  {"--keep-within-daily", "7d", "--keep-within-weekly", "35d"},
	Files: {"--keep-within-hourly", "1d", "--keep-within-daily", "7d", "--keep-within-weekly", "35d"},
}

const slot = "getafjob_backup"

// Settings say what is backed up and where to.
type Settings struct {
	config.Backup
	Database         config.Secret // connection of the role getafjob_backup
	DatabasePassword config.Secret
	Dir              string // room for the log of changes, the cache and the check
	FilesDir         string // the files of the instance, or an empty directory of its own with Mirror
	// Mirror brings the files into FilesDir when they are kept elsewhere (S3).
	Mirror func(ctx context.Context, dir string) error
	Zone   *time.Location
}

// Result is what a finished backup says about itself.
type Result struct {
	Bytes int64
	Note  string
}

// Journal notes the end of every backup; the console, the alerts and the next start read it.
type Journal interface {
	Done(ctx context.Context, kind Kind, r Result, failure error) error
	Last(ctx context.Context) (map[Kind]time.Time, error) // the last success per kind
}

// Service makes, checks and restores backups.
type Service struct {
	set     Settings
	journal Journal
	logger  *slog.Logger
	env     []string
	restic  []string // options of every call
	pg      *pgx.ConnConfig
	now     func() time.Time
	anew    atomic.Bool // the log began anew: a copy of the cluster is due
}

// New prepares the tools; the repository is opened by the first call that needs it.
func New(set Settings, journal Journal, logger *slog.Logger) (*Service, error) {
	if set.Repository == "" || set.Password == "" {
		return nil, errors.New("GETAFJOB_BACKUP_REPOSITORY and GETAFJOB_BACKUP_PASSWORD are needed")
	}
	// Quiet matters: while restic waits for a lock it says so on its standard output, in front of the data of a dump.
	s := &Service{set: set, journal: journal, logger: logger, now: time.Now, restic: []string{"--quiet", "--retry-lock", "15m"}}
	s.env = []string{
		"PATH=" + os.Getenv("PATH"), "HOME=" + os.TempDir(), "TMPDIR=" + os.TempDir(), "TZ=UTC",
		"RESTIC_REPOSITORY=" + set.Repository, "RESTIC_PASSWORD=" + set.Password.Reveal(),
	}
	// The restore of a cluster runs as another user, who may not write there.
	cache := filepath.Join(set.Dir, "cache")
	if err := os.MkdirAll(cache, 0o700); err == nil && writable(cache) {
		s.env = append(s.env, "RESTIC_CACHE_DIR="+cache)
	} else {
		s.restic = append(s.restic, "--no-cache")
	}
	switch {
	case strings.HasPrefix(set.Repository, "s3:"):
		s.env = append(s.env, "AWS_ACCESS_KEY_ID="+set.AccessKey.Reveal(), "AWS_SECRET_ACCESS_KEY="+set.SecretKey.Reveal())
	case strings.HasPrefix(set.Repository, "rest:"):
		s.env = append(s.env, "RESTIC_REST_USERNAME="+set.AccessKey.Reveal(), "RESTIC_REST_PASSWORD="+set.SecretKey.Reveal())
	case strings.HasPrefix(set.Repository, "sftp:"):
		// ssh takes keys from files only its user can read; the host key is checked, never learned.
		dir, err := os.MkdirTemp("", "ssh-")
		if err != nil {
			return nil, err
		}
		key, hosts := filepath.Join(dir, "key"), filepath.Join(dir, "known_hosts")
		if err := errors.Join(os.WriteFile(key, []byte(set.SSHKey.Reveal()+"\n"), 0o600),
			os.WriteFile(hosts, []byte(set.KnownHosts+"\n"), 0o600)); err != nil {
			return nil, err
		}
		s.restic = append(s.restic, "-o", "sftp.args=-i "+key+" -o UserKnownHostsFile="+hosts+
			" -o StrictHostKeyChecking=yes -o BatchMode=yes -o ServerAliveInterval=30")
	}
	if set.Database != "" {
		pc, err := pgx.ParseConfig(set.Database.Reveal())
		if err != nil {
			return nil, errors.New("cannot parse GETAFJOB_DATABASE_URL")
		}
		if set.DatabasePassword != "" {
			pc.Password = set.DatabasePassword.Reveal()
		}
		s.pg = pc
		s.env = append(s.env, "PGHOST="+pc.Host, fmt.Sprintf("PGPORT=%d", pc.Port), "PGUSER="+pc.User,
			"PGPASSWORD="+pc.Password, "PGDATABASE="+pc.Database)
	}
	return s, nil
}

func writable(dir string) bool {
	f, err := os.CreateTemp(dir, "try-")
	if err != nil {
		return false
	}
	return errors.Join(f.Close(), os.Remove(f.Name())) == nil
}

// failure is what a tool said when it failed.
type failure struct {
	tool string
	code int
	text string
}

func (f *failure) Error() string { return fmt.Sprintf("%s ended with %d: %s", f.tool, f.code, f.text) }

// tail keeps the end of what a tool writes.
type tail struct{ b []byte }

func (t *tail) Write(p []byte) (int, error) {
	t.b = append(t.b, p...)
	if n := len(t.b) - 1500; n > 0 {
		t.b = t.b[n:]
	}
	return len(p), nil
}

// command prepares a tool; it is asked to stop when ctx ends.
func (s *Service) command(ctx context.Context, name string, args ...string) (*exec.Cmd, *tail) {
	cmd := exec.CommandContext(ctx, name, args...) //nolint:gosec // fixed tools; arguments come from the operator
	cmd.Env = s.env
	cmd.Cancel = func() error { return cmd.Process.Signal(syscall.SIGTERM) }
	cmd.WaitDelay = 20 * time.Second
	errs := &tail{}
	cmd.Stderr = errs
	return cmd, errs
}

func ended(name string, errs *tail, err error) error {
	if exit := (*exec.ExitError)(nil); errors.As(err, &exit) {
		return &failure{tool: name, code: exit.ExitCode(), text: strings.TrimSpace(string(errs.b))}
	}
	if err != nil {
		return fmt.Errorf("%s: %w", name, err)
	}
	return nil
}

func (s *Service) run(ctx context.Context, stdout io.Writer, name string, args ...string) error {
	cmd, errs := s.command(ctx, name, args...)
	cmd.Stdout = stdout
	return ended(name, errs, cmd.Run())
}

func (s *Service) resticRun(ctx context.Context, stdout io.Writer, args ...string) error {
	return s.run(ctx, stdout, "restic", append(append([]string{}, s.restic...), args...)...)
}

// Exit codes of restic.
const (
	noRepository  = 10
	wrongPassword = 12
)

// Open makes sure that the repository is there and the password fits; it reports whether it made a new one.
func (s *Service) Open(ctx context.Context) (created bool, err error) {
	// restic itself tries for a quarter of an hour, which looks like a hang to whoever installs.
	short, cancel := context.WithTimeout(ctx, 45*time.Second)
	defer cancel()
	err = s.resticRun(short, io.Discard, "cat", "config")
	if ctx.Err() == nil && short.Err() != nil {
		if strings.Contains(err.Error(), "bucket does not exist") { // init makes it, when the key may
			return true, s.resticRun(ctx, io.Discard, "init")
		}
		return false, fmt.Errorf("the place for backups does not answer: %w", err)
	}
	f := (*failure)(nil)
	switch {
	case err == nil:
		return false, nil
	case errors.As(err, &f) && f.code == noRepository:
		return true, s.resticRun(ctx, io.Discard, "init")
	case errors.As(err, &f) && f.code == wrongPassword:
		return false, errors.New("the repository was made with another password (backup_password)")
	}
	return false, err
}

// Now makes a backup of the kind and notes how it ended.
func (s *Service) Now(ctx context.Context, kind Kind) (Result, error) {
	begin := s.now()
	var r Result
	var err error
	switch kind {
	case Dump:
		// Not compressed here: restic does it and finds what did not change since yesterday.
		r, err = s.save(ctx, Dump, "--stdin-filename", "database.dump", "--stdin-from-command", "--",
			"pg_dump", "--format=custom", "--compress=none", "--exclude-table-data=public.user_keys")
	case Keys:
		r, err = s.keys(ctx)
	case Base:
		r, err = s.base(ctx)
	case WAL:
		r, err = s.save(ctx, WAL, "--skip-if-unchanged", s.walDir())
	case Files:
		if s.set.Mirror != nil {
			err = s.set.Mirror(ctx, s.set.FilesDir)
		}
		if err == nil {
			r, err = s.save(ctx, Files, s.set.FilesDir)
		}
	case Check:
		r, err = s.check(ctx)
	default:
		return r, fmt.Errorf("no backup of the kind %q", kind)
	}
	took := s.now().Sub(begin).Round(time.Millisecond)
	switch {
	case ctx.Err() != nil:
		return r, ctx.Err()
	case err != nil:
		s.logger.ErrorContext(ctx, "backup failed", "kind", kind, "took", took, "err", err)
	default:
		s.logger.InfoContext(ctx, "backup done", "kind", kind, "took", took, "bytes", r.Bytes, "note", r.Note)
	}
	return r, errors.Join(err, s.journal.Done(ctx, kind, r, err))
}

// save makes a snapshot with the kind as its tag. The host is always the same: the name of a container changes.
func (s *Service) save(ctx context.Context, kind Kind, args ...string) (Result, error) {
	var out bytes.Buffer
	err := s.resticRun(ctx, &out, append([]string{"backup", "--json", "--host", "getafjob", "--tag", string(kind)}, args...)...)
	if err != nil {
		return Result{}, err
	}
	lines := bytes.Split(bytes.TrimSpace(out.Bytes()), []byte("\n"))
	var sum struct {
		Total int64 `json:"total_bytes_processed"`
	}
	if err := json.Unmarshal(lines[len(lines)-1], &sum); err != nil {
		return Result{}, fmt.Errorf("restic said nothing about the snapshot: %w", err)
	}
	return Result{Bytes: sum.Total}, nil
}

// keys saves the keys of the accounts, and which accounts there are: a restore of an older dump deletes the others again.
func (s *Service) keys(ctx context.Context) (Result, error) {
	dir, err := os.MkdirTemp("", "keys-")
	if err != nil {
		return Result{}, err
	}
	defer func() { _ = os.RemoveAll(dir) }()
	conn, err := pgx.ConnectConfig(ctx, s.pg)
	if err != nil {
		return Result{}, err
	}
	defer func() { _ = conn.Close(context.WithoutCancel(ctx)) }()
	// One transaction: a key of an account that is not in the list would not come back.
	tx, err := conn.BeginTx(ctx, pgx.TxOptions{IsoLevel: pgx.RepeatableRead, AccessMode: pgx.ReadOnly})
	if err != nil {
		return Result{}, err
	}
	defer func() { _ = tx.Rollback(context.WithoutCancel(ctx)) }()
	for name, query := range map[string]string{keysFile: "SELECT * FROM user_keys", accountsFile: "SELECT id FROM users"} {
		f, err := os.OpenFile(filepath.Join(dir, name), os.O_CREATE|os.O_WRONLY, 0o600) //nolint:gosec // our own directory and names
		if err != nil {
			return Result{}, err
		}
		_, err = conn.PgConn().CopyTo(ctx, f, "COPY ("+query+") TO STDOUT")
		if err := errors.Join(err, f.Close()); err != nil {
			return Result{}, err
		}
	}
	return s.save(ctx, Keys, dir)
}

const (
	keysFile     = "user_keys.copy"
	accountsFile = "accounts.copy"
)

// Forget removes what is older than the kept time. restic counts from the newest snapshot of a kind, so a backup that
// stands still never loses its last ones.
func (s *Service) Forget(ctx context.Context) error {
	var errs []error
	for _, k := range Kinds {
		if keep[k] != nil {
			errs = append(errs, s.resticRun(ctx, io.Discard, append([]string{"forget", "--group-by", "host,tags", "--tag", string(k)}, keep[k]...)...))
		}
	}
	return errors.Join(append(errs, s.resticRun(ctx, io.Discard, "prune"))...)
}

// Snapshot is one backup in the repository.
type Snapshot struct {
	ID    string    `json:"id"`
	Time  time.Time `json:"time"`
	Tags  []string  `json:"tags"`
	Paths []string  `json:"paths"`
	Sum   struct {
		End   time.Time `json:"backup_end"`
		Bytes int64     `json:"total_bytes_processed"`
	} `json:"summary"`
}

// Snapshots lists what the repository has of a kind (all with ""), oldest first.
func (s *Service) Snapshots(ctx context.Context, kind Kind) ([]Snapshot, error) {
	args := []string{"snapshots", "--json"}
	if kind != "" {
		args = append(args, "--tag", string(kind))
	}
	var out bytes.Buffer
	if err := s.resticRun(ctx, &out, args...); err != nil {
		return nil, err
	}
	var list []Snapshot
	return list, json.Unmarshal(out.Bytes(), &list)
}
