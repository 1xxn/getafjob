package backup

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
)

func (s *Service) walDir() string    { return filepath.Join(s.set.Dir, "wal") }
func (s *Service) basesFile() string { return filepath.Join(s.set.Dir, "bases.json") }

// segments is how long the name of a file of the log is: timeline, then the position.
const segments = 24

// receive follows the log of changes into walDir until ctx ends. The slot makes the server keep what is not here yet.
func (s *Service) receive(ctx context.Context) error {
	if err := os.MkdirAll(s.walDir(), 0o700); err != nil {
		return err
	}
	conn, err := pgx.ConnectConfig(ctx, s.pg)
	if err != nil {
		return err
	}
	// Without a slot the server did not keep what is missing here (first start, after a restore, too far behind), so the
	// log has a gap: start again, with a new copy of the cluster.
	var whole bool
	_, err = conn.Exec(ctx, `SELECT pg_drop_replication_slot(slot_name) FROM pg_replication_slots
		WHERE slot_name = $1 AND wal_status = 'lost' AND NOT active`, slot)
	if err == nil {
		err = conn.QueryRow(ctx, "SELECT EXISTS (SELECT FROM pg_replication_slots WHERE slot_name = $1)", slot).Scan(&whole)
	}
	_ = conn.Close(ctx)
	if err != nil {
		return err
	}
	if !whole {
		s.logger.InfoContext(ctx, "the log of changes begins anew, with a new copy of the cluster")
		if err := errors.Join(os.RemoveAll(s.walDir()), os.RemoveAll(s.basesFile()), os.MkdirAll(s.walDir(), 0o700)); err != nil {
			return err
		}
		s.anew.Store(true)
	}
	args := []string{"--directory", s.walDir(), "--slot", slot, "--no-password"}
	if err := s.run(ctx, nil, "pg_receivewal", append(args, "--create-slot", "--if-not-exists")...); err != nil {
		return err
	}
	return s.run(ctx, nil, "pg_receivewal", args...)
}

// base copies the cluster while it runs; it needs the log from its start to its end, which receive collects.
func (s *Service) base(ctx context.Context) (Result, error) {
	start, err := s.walFile(ctx)
	if err != nil {
		return Result{}, err
	}
	r, err := s.save(ctx, Base, "--stdin-filename", "base.tar", "--stdin-from-command", "--",
		"pg_basebackup", "--pgdata=-", "--format=tar", "--wal-method=none", "--checkpoint=fast", "--no-password")
	if err != nil {
		return r, err
	}
	var starts []string
	if b, err := os.ReadFile(s.basesFile()); err == nil {
		_ = json.Unmarshal(b, &starts) // without the list nothing is removed this time
	}
	if starts = append(starts, start); len(starts) > 2 {
		starts = starts[len(starts)-2:]
	}
	b, err := json.Marshal(starts)
	if err != nil {
		return r, err
	}
	if err := os.WriteFile(s.basesFile(), b, 0o600); err != nil {
		return r, err
	}
	if len(starts) == 2 {
		err = dropBefore(s.walDir(), starts[0])
	}
	return r, err
}

// walFile names the file of the log that is being written, and waits until receive has begun to follow.
func (s *Service) walFile(ctx context.Context) (string, error) {
	conn, err := pgx.ConnectConfig(ctx, s.pg)
	if err != nil {
		return "", err
	}
	defer func() { _ = conn.Close(context.WithoutCancel(ctx)) }()
	for range 60 {
		var name string
		var follows bool
		if err := conn.QueryRow(ctx, `SELECT pg_walfile_name(pg_current_wal_lsn()),
			EXISTS (SELECT FROM pg_replication_slots WHERE slot_name = $1 AND active)`, slot).Scan(&name, &follows); err != nil {
			return "", err
		}
		if follows {
			return name, nil
		}
		select {
		case <-ctx.Done():
			return "", ctx.Err()
		case <-time.After(time.Second):
		}
	}
	return "", errors.New("nothing follows the log of changes; a copy of the cluster alone cannot be restored")
}

// dropBefore removes the files of the log before first. Files of other timelines go by their position alone.
func dropBefore(dir, first string) error {
	if len(first) != segments {
		return fmt.Errorf("%q is no file of the log", first)
	}
	entries, err := os.ReadDir(dir)
	if err != nil {
		return err
	}
	var errs []error
	for _, e := range entries {
		name := strings.TrimSuffix(e.Name(), ".partial")
		if len(name) == segments && name[8:] < first[8:] {
			errs = append(errs, os.Remove(filepath.Join(dir, e.Name())))
		}
	}
	return errors.Join(errs...)
}

// finish makes the last, unfinished file of the log readable for the server.
func finish(dir string) error {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return err
	}
	var errs []error
	for _, e := range entries {
		if name, ok := strings.CutSuffix(e.Name(), ".partial"); ok {
			errs = append(errs, os.Rename(filepath.Join(dir, e.Name()), filepath.Join(dir, name)))
		}
	}
	return errors.Join(errs...)
}
