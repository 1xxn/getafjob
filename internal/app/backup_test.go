package app

import (
	"errors"
	"net/url"
	"strings"
	"testing"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/1xxn/getafjob/internal/backup"
	"github.com/1xxn/getafjob/internal/platform/config"
	"github.com/1xxn/getafjob/internal/platform/db"
	"github.com/1xxn/getafjob/internal/platform/db/dbtest"
)

// The role of the backup reads what every account has, notes its backups and can change nothing.
func TestBackupRoleOnlyReads(t *testing.T) {
	ctx := t.Context()
	dsn := dbtest.Start(t)
	owner, err := db.Open(ctx, dsn, "", "getafjob-test-owner")
	if err != nil {
		t.Fatal(err)
	}
	defer owner.Close()
	if _, err := db.Migrate(ctx, owner); err != nil {
		t.Fatal(err)
	}
	const password = "backup-test-password"
	if err := db.SetRolePassword(ctx, owner, db.BackupRole, password); err != nil {
		t.Fatal(err)
	}
	if _, err := owner.Exec(ctx, "INSERT INTO users (email, created_at) VALUES ('max@example.org', now())"); err != nil {
		t.Fatal(err)
	}
	pc, err := pgxpool.ParseConfig(dsn.Reveal())
	if err != nil {
		t.Fatal(err)
	}
	pc.ConnConfig.User, pc.ConnConfig.Password = db.BackupRole, password
	pool, err := pgxpool.NewWithConfig(ctx, pc)
	if err != nil {
		t.Fatal(err)
	}
	defer pool.Close()

	var users int
	if err := pool.QueryRow(ctx, "SELECT count(*) FROM users").Scan(&users); err != nil || users != 1 {
		t.Fatalf("reads %d accounts, %v", users, err)
	}
	// No table, no sequence, no role that could write.
	var writable []string
	if err := pool.QueryRow(ctx, `SELECT coalesce(array_agg(c.relname::text), '{}') FROM pg_class c JOIN pg_namespace n ON n.oid = c.relnamespace
		WHERE n.nspname = 'public' AND (c.relkind IN ('r', 'p', 'v', 'm') AND has_table_privilege(c.oid, 'INSERT, UPDATE, DELETE, TRUNCATE')
			OR c.relkind = 'S' AND has_sequence_privilege(c.oid, 'UPDATE, USAGE'))`).Scan(&writable); err != nil || len(writable) > 0 {
		t.Errorf("can write %v, %v", writable, err)
	}
	for _, q := range []string{"DELETE FROM users", "UPDATE backups SET bytes = 0", "INSERT INTO sending_holds (reason) VALUES ('operator')",
		"CREATE TABLE public.x (y int)", "SET ROLE getafjob", "SET ROLE getafjob_app", "ALTER ROLE getafjob_backup SUPERUSER"} {
		if _, err := pool.Exec(ctx, q); err == nil {
			t.Errorf("may run %q", q)
		}
	}

	j := journal{pool}
	long := errors.New(strings.Repeat("ä", 3000))
	for _, err := range []error{j.Done(ctx, backup.WAL, backup.Result{Bytes: 1}, nil), j.Done(ctx, backup.WAL, backup.Result{Bytes: 2}, nil),
		j.Done(ctx, backup.Base, backup.Result{}, long)} {
		if err != nil {
			t.Fatal(err)
		}
	}
	states, err := backupStates(ctx, pool)
	if err != nil || len(states) != 2 || states[0].Kind != "base" || states[0].Last != nil || states[0].Error == "" ||
		states[1].Bytes != 2 || states[1].Last == nil {
		t.Fatalf("states = %+v, %v", states, err)
	}
	var rows int
	if err := pool.QueryRow(ctx, "SELECT count(*) FROM backups WHERE kind = 'wal'").Scan(&rows); err != nil || rows != 1 {
		t.Errorf("%d rows for the log, %v", rows, err)
	}
	if last, err := j.Last(ctx); err != nil || len(last) != 1 {
		t.Errorf("last = %v, %v", last, err)
	}
}

func TestBackupNeedsAnotherPlace(t *testing.T) {
	cfg := config.Config{PublicURL: &url.URL{Scheme: "https", Host: "jobs.example.org"}, BlobURL: "file:///tmp/blobs",
		Backup: config.Backup{Repository: "/backups", Password: "x"}}
	if _, err := newBackup(cfg, nil, nil); err == nil {
		t.Error("a public instance keeps its backups on the same server")
	}
	cfg.Backup.Local = true
	if _, err := newBackup(cfg, nil, nil); err != nil {
		t.Error(err)
	}
	cfg.Backup = config.Backup{Repository: "s3:https://s3.example.org/bucket", Password: "x"}
	if _, err := newBackup(cfg, nil, nil); err != nil {
		t.Error(err)
	}
}
