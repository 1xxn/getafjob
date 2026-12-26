package app

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/1xxn/getafjob/internal/backup"
	"github.com/1xxn/getafjob/internal/platform/blob"
	"github.com/1xxn/getafjob/internal/platform/config"
	"github.com/1xxn/getafjob/internal/platform/db"
	"github.com/1xxn/getafjob/internal/platform/httpx"
	"github.com/1xxn/getafjob/internal/platform/log"
)

// backupDir is where the backup keeps the log of changes until it is saved, and restores for the check (a volume).
const backupDir = "/var/lib/getafjob/backup"

const backupUsage = `Usage:
  getafjob backup                                    run: make every backup when it is due
  getafjob backup now [base|wal|dump|keys|files|check ...]
  getafjob backup list                               what the repository holds
  getafjob backup restore-cluster [-to <time>]       into the data directory of a stopped Postgres
  getafjob backup restore-database [-snapshot <id>]  an older dump into the running Postgres
  getafjob backup restore-files                      the files into the store of GETAFJOB_BLOB_URL

deploy/restore.sh runs the restore commands in the right order.
`

// journal notes backups in the table backups.
type journal struct{ pool *pgxpool.Pool }

func (j journal) Done(ctx context.Context, kind backup.Kind, r backup.Result, failure error) error {
	text := ""
	if failure != nil {
		text = failure.Error()
		text = strings.ToValidUTF8(text[:min(len(text), 2000)], "")
	}
	_, err := j.pool.Exec(ctx, "SELECT note_backup($1, $2, $3, $4)", string(kind), r.Bytes, r.Note, text)
	if err != nil {
		return fmt.Errorf("note the backup: %w", err)
	}
	return nil
}

func (j journal) Last(ctx context.Context) (map[backup.Kind]time.Time, error) {
	states, err := backupStates(ctx, j.pool)
	out := map[backup.Kind]time.Time{}
	for _, b := range states {
		if b.Last != nil {
			out[backup.Kind(b.Kind)] = *b.Last
		}
	}
	return out, err
}

// backupState is how one kind of backup does.
type backupState struct {
	Kind  string
	Last  *time.Time // last success, nil: none yet
	Bytes int64      // of the last success
	Note  string     // of the last success
	Error string     // of the last try, empty when it worked
}

// backupStates reads every kind that was tried.
func backupStates(ctx context.Context, pool *pgxpool.Pool) (out []backupState, err error) {
	err = db.InSystemTx(ctx, pool, func(tx pgx.Tx) error {
		rows, err := tx.Query(ctx, `SELECT l.kind, g.finished_at, coalesce(g.bytes, 0), coalesce(g.note, ''), l.error
			FROM (SELECT DISTINCT ON (kind) kind, error FROM backups ORDER BY kind, finished_at DESC, id DESC) l
			LEFT JOIN (SELECT DISTINCT ON (kind) kind, finished_at, bytes, note FROM backups WHERE error = ''
				ORDER BY kind, finished_at DESC, id DESC) g USING (kind)
			ORDER BY l.kind`)
		if err != nil {
			return err
		}
		out, err = pgx.CollectRows(rows, pgx.RowToStructByPos[backupState])
		return err
	})
	return out, err
}

func newBackup(cfg config.Config, pool *pgxpool.Pool, logger *slog.Logger) (*backup.Service, error) {
	if !cfg.Backup.Elsewhere() && !cfg.Backup.Local && !cfg.Local() {
		return nil, errors.New("GETAFJOB_BACKUP_REPOSITORY has to be in another place (s3:, sftp: or rest:): " +
			"a backup on the same server is lost with it. GETAFJOB_BACKUP_LOCAL=true if you copy it away yourself")
	}
	set := backup.Settings{Backup: cfg.Backup, Database: cfg.DatabaseURL, DatabasePassword: cfg.DatabasePassword,
		Dir: backupDir, Zone: cfg.TimeZone}
	s3, dir, err := fileStore(cfg)
	if err != nil {
		return nil, err
	}
	set.FilesDir = dir
	if s3 != nil {
		set.FilesDir, set.Mirror = filepath.Join(backupDir, "files"), s3.Mirror
	}
	return backup.New(set, journal{pool}, logger)
}

// fileStore returns the bucket of the files, or their directory.
func fileStore(cfg config.Config) (*blob.S3, string, error) {
	if dir, ok := strings.CutPrefix(cfg.BlobURL, "file://"); ok {
		return nil, dir, nil
	}
	store, err := blob.Open(cfg.BlobURL, blob.S3Credentials{AccessKey: cfg.BlobAccessKey, SecretKey: cfg.BlobSecretKey})
	if err != nil {
		return nil, "", err
	}
	s3, ok := store.(*blob.S3)
	if !ok {
		return nil, "", errors.New("GETAFJOB_BLOB_URL is not set")
	}
	return s3, "", nil
}

// backupRole makes the backups. Its health says that it runs; whether they succeed is in the table and the alerts, so
// that a target that is away for a while never undoes an update.
func backupRole(ctx context.Context, cfg config.Config, logger *slog.Logger) error {
	pool, err := db.Open(ctx, cfg.DatabaseURL, cfg.DatabasePassword, "getafjob-backup")
	if err != nil {
		return err
	}
	defer pool.Close()
	svc, err := newBackup(cfg, pool, logger)
	if err != nil {
		return err
	}
	ctx, stop := context.WithCancel(ctx)
	defer stop()
	done := make(chan error, 1)
	go func() { done <- svc.Run(ctx); stop() }()
	err = serveHealth(ctx, cfg, httpx.NewHealth(logger), logger)
	stop()
	return errors.Join(err, <-done)
}

// backupCommand runs one step by hand.
func backupCommand(ctx context.Context, args []string, env Env) int {
	usage := func() int {
		_, _ = fmt.Fprint(env.Stderr, backupUsage)
		return ExitUsage
	}
	cmd, rest, _ := subcommand(args)
	if !slices.Contains([]string{"now", "list", "restore-cluster", "restore-database", "restore-files"}, cmd) {
		return usage()
	}
	fs := flag.NewFlagSet("backup "+cmd, flag.ContinueOnError)
	fs.SetOutput(env.Stderr)
	to := fs.String("to", "", "time of the state to restore, such as 2026-12-24T18:30:00+01:00; empty: the newest")
	snapshot := fs.String("snapshot", "", "ID of a dump (backup list); empty: the newest")
	if err := fs.Parse(rest); err != nil {
		return usage()
	}
	var at time.Time
	if *to != "" {
		var err error
		if at, err = time.Parse(time.RFC3339, *to); err != nil {
			return usage()
		}
	}
	kinds := []backup.Kind{backup.Base, backup.WAL, backup.Dump, backup.Keys, backup.Files}
	if fs.NArg() > 0 {
		kinds = nil
	}
	for _, a := range fs.Args() {
		if cmd != "now" || !slices.Contains(backup.Kinds, backup.Kind(a)) {
			return usage()
		}
		kinds = append(kinds, backup.Kind(a))
	}
	cfg, err := config.Load(env.Config)
	if err != nil {
		_, _ = fmt.Fprintf(env.Stderr, "configuration error:\n%v\n", err)
		return ExitUsage
	}
	pool, err := db.Open(ctx, cfg.DatabaseURL, cfg.DatabasePassword, "getafjob-backup")
	if err != nil {
		_, _ = fmt.Fprintln(env.Stderr, err)
		return ExitError
	}
	defer pool.Close()
	svc, err := newBackup(cfg, pool, log.New(env.Stderr, slog.LevelWarn, "text"))
	if err == nil {
		switch cmd {
		case "now":
			err = backupNow(ctx, svc, kinds, env)
		case "list":
			err = backupList(ctx, svc, env)
		case "restore-cluster":
			err = restoreCluster(ctx, svc, os.Getenv("PGDATA"), at, env)
		case "restore-database":
			err = restoreDatabase(ctx, svc, pool, *snapshot, env)
		case "restore-files":
			err = restoreFiles(ctx, svc, cfg)
		}
	}
	if err != nil {
		_, _ = fmt.Fprintln(env.Stderr, "backup:", err)
		return ExitError
	}
	return ExitOK
}

func backupNow(ctx context.Context, svc *backup.Service, kinds []backup.Kind, env Env) error {
	if _, err := svc.Open(ctx); err != nil {
		return err
	}
	var errs []error
	for _, k := range kinds {
		r, err := svc.Now(ctx, k)
		if err != nil {
			errs = append(errs, fmt.Errorf("%s: %w", k, err))
			continue
		}
		_, _ = fmt.Fprintln(env.Stdout, strings.TrimSpace(fmt.Sprintf("%-6s %8.1f MB  %s", k, float64(r.Bytes)/(1<<20), r.Note)))
	}
	return errors.Join(errs...)
}

func backupList(ctx context.Context, svc *backup.Service, env Env) error {
	list, err := svc.Snapshots(ctx, "")
	for _, s := range list {
		_, _ = fmt.Fprintf(env.Stdout, "%s  %.8s  %-6s %8.1f MB\n", s.Time.Format(time.RFC3339), s.ID, strings.Join(s.Tags, ","), float64(s.Sum.Bytes)/(1<<20))
	}
	return err
}

// restoreCluster puts the restored cluster in the place of the old one, which stays beside it.
func restoreCluster(ctx context.Context, svc *backup.Service, data string, at time.Time, env Env) error {
	if data == "" {
		return errors.New("PGDATA is not set")
	}
	if err := os.MkdirAll(filepath.Dir(data), 0o700); err != nil { //nolint:gosec // the data directory the image names
		return err
	}
	fresh := data + "-restored"
	if err := os.RemoveAll(fresh); err != nil { //nolint:gosec // of a try that broke off; the image names the directory
		return err
	}
	r, err := svc.Cluster(ctx, fresh, at, nil)
	if err != nil {
		return err
	}
	if _, err := os.Stat(data); err == nil { //nolint:gosec // the data directory the image names
		aside := data + "-before-" + time.Now().UTC().Format("20060102T150405")
		if err := os.Rename(data, aside); err != nil { //nolint:gosec // the data directory the image names
			return err
		}
		_, _ = fmt.Fprintf(env.Stdout, "the old cluster is in %s of the volume; remove it once all is well\n", aside)
	}
	if err := os.Rename(fresh, data); err != nil { //nolint:gosec // the data directory the image names
		return err
	}
	_, _ = fmt.Fprintf(env.Stdout, "restored up to %s\n", r.Until.UTC().Format(time.RFC3339))
	return nil
}

func restoreDatabase(ctx context.Context, svc *backup.Service, pool *pgxpool.Pool, id string, env Env) error {
	conn, err := pool.Acquire(ctx)
	if err != nil {
		return err
	}
	defer conn.Release()
	deleted, err := svc.Database(ctx, conn.Conn(), id)
	if err != nil {
		return err
	}
	_, _ = fmt.Fprintf(env.Stdout, "dump restored; %d accounts that were deleted since then were deleted again\n", deleted)
	return nil
}

func restoreFiles(ctx context.Context, svc *backup.Service, cfg config.Config) error {
	s3, dir, err := fileStore(cfg)
	if err != nil {
		return err
	}
	if s3 == nil {
		return svc.RestoreFiles(ctx, dir)
	}
	if dir, err = os.MkdirTemp(backupDir, "restore-"); err != nil {
		return err
	}
	defer func() { _ = os.RemoveAll(dir) }()
	if err := svc.RestoreFiles(ctx, dir); err != nil {
		return err
	}
	return s3.Upload(ctx, dir)
}
