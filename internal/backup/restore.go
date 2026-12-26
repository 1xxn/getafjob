package backup

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/jackc/pgx/v5"
)

// pick chooses the copy and the log for a restore of the state at a time (zero: the newest there is): the first log saved
// after it, else the last one, and the last copy that was finished by then and by the time of that log. A server that is
// lost right after a copy leaves that copy without its log; the one before has it, up to the same last change.
func pick(bases, logs []Snapshot, at time.Time) (base, log Snapshot, err error) {
	for _, l := range logs {
		if log = l; !at.IsZero() && l.Time.After(at) {
			break
		}
	}
	early := true
	for _, b := range bases {
		if !at.IsZero() && b.Sum.End.After(at) {
			continue
		}
		early = false
		if log.ID != "" && !b.Sum.End.After(log.Time) {
			base = b
		}
	}
	switch {
	case early:
		return base, log, errors.New("there is no copy of the cluster from that time")
	case base.ID == "":
		return base, log, errors.New("the log of changes for this copy is missing")
	}
	return base, log, nil
}

// Restored says what a restore brought back.
type Restored struct {
	Until time.Time // the last change in it
	Base  Snapshot
	Log   Snapshot
}

// endedEarly is what PostgreSQL says when the log ends before the moment it was told to stop at.
const endedEarly = "recovery ended before configured recovery target was reached"

// Cluster brings the cluster back into dir, which must not exist: the copy, then the log up to at (zero: all of it). look,
// when set, sees the running server before it is stopped.
func (s *Service) Cluster(ctx context.Context, dir string, at time.Time, look func(context.Context, *pgx.Conn) error) (Restored, error) {
	bases, err := s.Snapshots(ctx, Base)
	if err != nil {
		return Restored{}, err
	}
	logs, err := s.Snapshots(ctx, WAL)
	if err != nil {
		return Restored{}, err
	}
	var r Restored
	if r.Base, r.Log, err = pick(bases, logs, at); err != nil {
		return r, err
	}
	if err := os.Mkdir(dir, 0o700); err != nil {
		return r, err
	}
	if err := s.unpack(ctx, r.Base.ID, "base.tar", dir); err != nil {
		return r, err
	}
	// The log lies inside the cluster's directory, so that it is on the same disk and goes with it.
	wal := filepath.Join(dir, "restored-wal")
	if err := s.resticRun(ctx, io.Discard, "restore", r.Log.ID+":"+r.Log.Paths[0], "--target", wal); err != nil {
		return r, err
	}
	if err := finish(wal); err != nil {
		return r, err
	}
	conf := "restore_command = 'cp \"" + wal + "/%f\" \"%p\"'\nrecovery_target_timeline = 'latest'\n"
	target := ""
	if !at.IsZero() {
		target = "recovery_target_time = '" + at.UTC().Format("2006-01-02 15:04:05.999999") + "+00'\nrecovery_target_action = 'promote'\n"
	}
	auto := filepath.Join(dir, "postgresql.auto.conf")
	before, err := os.ReadFile(auto) //nolint:gosec // inside the directory just made
	if err != nil {
		return r, err
	}
	if err := errors.Join(os.WriteFile(auto, []byte(string(before)+conf+target), 0o600), //nolint:gosec // inside the directory just made
		os.WriteFile(filepath.Join(dir, "recovery.signal"), nil, 0o600)); err != nil {
		return r, err
	}
	read := func(ctx context.Context, conn *pgx.Conn) error {
		var until *time.Time
		if err := conn.QueryRow(ctx, "SELECT pg_last_xact_replay_timestamp()").Scan(&until); err != nil {
			return err
		}
		if until != nil {
			r.Until = *until
		} else {
			r.Until = r.Base.Sum.End
		}
		if look == nil {
			return nil
		}
		return look(ctx, conn)
	}
	err = s.serve(ctx, dir, "getafjob", read)
	if target != "" && err != nil && strings.Contains(err.Error(), endedEarly) {
		// Nothing was written any more between the last change in the log and the moment: all of the log is what was asked for.
		if err = os.WriteFile(auto, []byte(string(before)+conf), 0o600); err == nil { //nolint:gosec // inside the directory just made
			err = s.serve(ctx, dir, "getafjob", read)
		}
	}
	if err != nil {
		return r, err
	}
	return r, errors.Join(os.WriteFile(auto, before, 0o600), os.RemoveAll(wal)) //nolint:gosec // inside the directory just made
}

// unpack writes the archive in a snapshot into dir.
func (s *Service) unpack(ctx context.Context, id, name, dir string) error {
	from, fromErrs := s.command(ctx, "restic", append(append([]string{}, s.restic...), "dump", id, name)...)
	to, toErrs := s.command(ctx, "tar", "-x", "-C", dir)
	pipe, err := from.StdoutPipe()
	if err != nil {
		return err
	}
	to.Stdin = pipe
	if err := from.Start(); err != nil {
		return err
	}
	err = ended("tar", toErrs, to.Run())
	if err != nil {
		_ = from.Process.Kill()
	}
	return errors.Join(ended("restic", fromErrs, from.Wait()), err)
}

// serve runs a server on the cluster in dir that only this process can reach, waits until it takes changes, and stops it
// after use.
func (s *Service) serve(ctx context.Context, dir, database string, use func(context.Context, *pgx.Conn) error) error {
	sock, err := os.MkdirTemp("", "pg-")
	if err != nil {
		return err
	}
	defer func() { _ = os.RemoveAll(sock) }()
	hba := filepath.Join(sock, "hba.conf")
	if err := os.WriteFile(hba, []byte("local all all trust\n"), 0o600); err != nil {
		return err
	}
	cmd, errs := s.command(ctx, "postgres", "-D", dir, "-c", "listen_addresses=", "-c", "unix_socket_directories="+sock,
		"-c", "hba_file="+hba, "-c", "hot_standby=off", "-c", "logging_collector=off", "-c", "archive_mode=off",
		"-c", "shared_buffers=128MB")
	cmd.Cancel = func() error { return cmd.Process.Signal(syscall.SIGINT) }
	cmd.WaitDelay = time.Minute
	if err := cmd.Start(); err != nil {
		return err
	}
	done := make(chan error, 1)
	go func() { done <- cmd.Wait() }()
	pc, err := pgx.ParseConfig("host=" + sock + " user=getafjob dbname=" + database)
	if err != nil {
		return err
	}
	var conn *pgx.Conn
	for conn == nil {
		select {
		case err := <-done:
			return errors.Join(ended("postgres", errs, err), errors.New("the server on the restored data ended"))
		case <-time.After(300 * time.Millisecond):
		}
		if c, err := pgx.ConnectConfig(ctx, pc); err == nil {
			conn = c
		}
	}
	err = use(ctx, conn)
	_ = conn.Close(ctx)
	_ = cmd.Process.Signal(syscall.SIGINT)
	return errors.Join(err, ended("postgres", errs, <-done))
}

const checkDir = "check-"

// check restores the newest backups into empty directories and reads everything once. What it says is what a restore
// would bring back right now.
func (s *Service) check(ctx context.Context) (Result, error) {
	// A directory of its own: a check by hand may meet the one of the night.
	dir, err := os.MkdirTemp(s.set.Dir, checkDir)
	if err != nil {
		return Result{}, err
	}
	defer func() { _ = os.RemoveAll(dir) }()
	live, err := pgx.ConnectConfig(ctx, s.pg)
	if err != nil {
		return Result{}, err
	}
	defer func() { _ = live.Close(context.WithoutCancel(ctx)) }()
	var size int64
	if err := live.QueryRow(ctx, "SELECT pg_database_size(current_database())").Scan(&size); err != nil {
		return Result{}, err
	}
	if free, err := s.free(ctx, dir); err != nil || free < 2*size {
		return Result{}, errors.Join(err, fmt.Errorf("the check needs %d MB of free disk, there are %d", 2*size>>20, free>>20))
	}
	want, err := counts(ctx, live)
	if err != nil {
		return Result{}, err
	}

	// The way back after a loss: copy and log.
	begin := s.now()
	r, err := s.Cluster(ctx, filepath.Join(dir, "cluster"), time.Time{}, func(ctx context.Context, conn *pgx.Conn) error {
		got, err := counts(ctx, conn)
		if err != nil {
			return err
		}
		if err := near(got, want); err != nil {
			return err
		}
		return s.run(ctx, io.Discard, "pg_dump", "--host", conn.Config().Host, "--username", "getafjob", "--format=custom", "--compress=none", "getafjob")
	})
	if err != nil {
		return Result{}, fmt.Errorf("copy and log: %w", err)
	}
	took := s.now().Sub(begin)
	if err := os.RemoveAll(filepath.Join(dir, "cluster")); err != nil {
		return Result{}, err
	}

	// The way back to an older day or into another version of Postgres: the dump.
	if err := s.checkDump(ctx, filepath.Join(dir, "dump"), want); err != nil {
		return Result{}, fmt.Errorf("dump: %w", err)
	}
	// A part of the repository is read back in full, every night another one.
	if err := s.resticRun(ctx, io.Discard, "check", "--read-data-subset=5%"); err != nil {
		return Result{}, err
	}
	lost := r.Log.Time.Sub(r.Until).Round(time.Second)
	return Result{Bytes: size, Note: fmt.Sprintf("restored in %s up to %s, %s before the log was saved",
		took.Round(time.Second), r.Until.UTC().Format("2006-01-02 15:04:05 UTC"), max(lost, 0))}, nil
}

func (s *Service) checkDump(ctx context.Context, dir string, want []int64) error {
	list, err := s.Snapshots(ctx, Dump)
	if err != nil {
		return err
	}
	if len(list) == 0 {
		return errors.New("there is none")
	}
	if err := s.run(ctx, io.Discard, "initdb", "--pgdata", dir, "--username", "getafjob", "--auth", "trust", "--no-sync"); err != nil {
		return err
	}
	return s.serve(ctx, dir, "postgres", func(ctx context.Context, conn *pgx.Conn) error {
		if _, err := conn.Exec(ctx, "CREATE DATABASE getafjob"); err != nil {
			return err
		}
		pc := conn.Config().Copy()
		pc.Database = "getafjob"
		db, err := pgx.ConnectConfig(ctx, pc)
		if err != nil {
			return err
		}
		defer func() { _ = db.Close(ctx) }()
		if err := s.load(ctx, db, list[len(list)-1].ID); err != nil {
			return err
		}
		got, err := counts(ctx, db)
		if err != nil {
			return err
		}
		var keys int64
		if err := db.QueryRow(ctx, "SELECT count(*) FROM user_keys").Scan(&keys); err != nil {
			return err
		}
		if keys != 0 {
			return errors.New("it contains keys of accounts, which must go after a week")
		}
		return near(got, want)
	})
}

// load replaces the schema public of an open database with the dump in a snapshot.
func (s *Service) load(ctx context.Context, conn *pgx.Conn, id string) error {
	for _, role := range []string{"getafjob_app NOLOGIN NOBYPASSRLS", "getafjob_backup NOLOGIN REPLICATION BYPASSRLS"} {
		name, _, _ := strings.Cut(role, " ")
		if _, err := conn.Exec(ctx, "DO $$ BEGIN IF NOT EXISTS (SELECT FROM pg_roles WHERE rolname = '"+name+"') THEN CREATE ROLE "+role+"; END IF; END $$"); err != nil {
			return err
		}
	}
	if _, err := conn.Exec(ctx, "DROP SCHEMA public CASCADE; CREATE SCHEMA public; GRANT USAGE ON SCHEMA public TO getafjob_app; GRANT pg_read_all_data TO getafjob_backup"); err != nil {
		return err
	}
	pc := conn.Config()
	from, fromErrs := s.command(ctx, "restic", append(append([]string{}, s.restic...), "dump", id, "database.dump")...)
	to, toErrs := s.command(ctx, "pg_restore", "--exit-on-error", "--host", pc.Host, "--port", strconv.Itoa(int(pc.Port)), "--username", pc.User,
		"--dbname", pc.Database)
	to.Env = append(slices.Clone(s.env), "PGPASSWORD="+pc.Password)
	pipe, err := from.StdoutPipe()
	if err != nil {
		return err
	}
	to.Stdin = pipe
	if err := from.Start(); err != nil {
		return err
	}
	err = ended("pg_restore", toErrs, to.Run())
	if err != nil {
		_ = from.Process.Kill()
	}
	return errors.Join(err, ended("restic", fromErrs, from.Wait()))
}

// Database replaces the running database with an older dump (an empty id: the newest), gives the accounts their keys back
// and deletes the accounts that were deleted since then. conn belongs to the owner of the database.
func (s *Service) Database(ctx context.Context, conn *pgx.Conn, id string) (deleted int64, err error) {
	dumps, err := s.Snapshots(ctx, Dump)
	if err != nil {
		return 0, err
	}
	keys, err := s.Snapshots(ctx, Keys)
	if err != nil {
		return 0, err
	}
	if id == "" && len(dumps) > 0 {
		id = dumps[len(dumps)-1].ID
	}
	if id == "" || len(keys) == 0 {
		return 0, errors.New("there is no dump, or no snapshot with the keys of the accounts")
	}
	if err := s.load(ctx, conn, id); err != nil {
		return 0, err
	}
	tx, err := conn.Begin(ctx)
	if err != nil {
		return 0, err
	}
	defer func() { _ = tx.Rollback(context.WithoutCancel(ctx)) }()
	newest := keys[len(keys)-1]
	if _, err := tx.Exec(ctx, "CREATE TEMP TABLE keys_saved (LIKE user_keys) ON COMMIT DROP; CREATE TEMP TABLE accounts_saved (id uuid) ON COMMIT DROP"); err != nil {
		return 0, err
	}
	for table, file := range map[string]string{"keys_saved": keysFile, "accounts_saved": accountsFile} {
		if err := s.copyIn(ctx, conn, newest.ID, newest.Paths[0]+"/"+file, table); err != nil {
			return 0, err
		}
	}
	tag, err := tx.Exec(ctx, "DELETE FROM users WHERE id NOT IN (SELECT id FROM accounts_saved)")
	if err != nil {
		return 0, fmt.Errorf("delete accounts again: %w", err)
	}
	if _, err := tx.Exec(ctx, "INSERT INTO user_keys SELECT k.* FROM keys_saved k JOIN users u ON u.id = k.user_id"); err != nil {
		return 0, fmt.Errorf("keys of the accounts: %w", err)
	}
	return tag.RowsAffected(), tx.Commit(ctx)
}

func (s *Service) copyIn(ctx context.Context, conn *pgx.Conn, id, path, table string) error {
	cmd, errs := s.command(ctx, "restic", append(append([]string{}, s.restic...), "dump", id, path)...)
	pipe, err := cmd.StdoutPipe()
	if err != nil {
		return err
	}
	if err := cmd.Start(); err != nil {
		return err
	}
	_, err = conn.PgConn().CopyFrom(ctx, pipe, "COPY "+table+" FROM STDIN")
	return errors.Join(err, ended("restic", errs, cmd.Wait()))
}

// RestoreFiles writes the newest files into dir; what is there and not in the backup is removed.
func (s *Service) RestoreFiles(ctx context.Context, dir string) error {
	list, err := s.Snapshots(ctx, Files)
	if err != nil {
		return err
	}
	if len(list) == 0 {
		return errors.New("there is no backup of the files")
	}
	newest := list[len(list)-1]
	return s.resticRun(ctx, io.Discard, "restore", newest.ID+":"+newest.Paths[0], "--target", dir, "--delete")
}

// counted are tables that say whether the data is there; they hardly shrink.
var counted = []string{"users", "applications", "application_events", "submit_attempts", "goose_db_version"}

func counts(ctx context.Context, conn *pgx.Conn) ([]int64, error) {
	out := make([]int64, len(counted))
	for i, t := range counted {
		if err := conn.QueryRow(ctx, "SELECT count(*) FROM "+t).Scan(&out[i]); err != nil {
			return nil, err
		}
	}
	return out, nil
}

// near compares a restored database with the running one, which went on since the backup.
func near(got, want []int64) error {
	for i, t := range counted {
		if got[i] < want[i]-want[i]/5-100 || (got[i] == 0 && want[i] > 0) {
			return fmt.Errorf("the table %s has %d rows, the running database %d", t, got[i], want[i])
		}
	}
	return nil
}

// free is the free disk space at dir in bytes.
func (s *Service) free(ctx context.Context, dir string) (int64, error) {
	var out strings.Builder
	if err := s.run(ctx, &out, "df", "-Pk", dir); err != nil {
		return 0, err
	}
	f := strings.Fields(out.String())
	if len(f) < 6 {
		return 0, errors.New("df: no answer")
	}
	kb, err := strconv.ParseInt(f[len(f)-3], 10, 64)
	return kb << 10, err
}
