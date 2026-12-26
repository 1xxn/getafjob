package db

import (
	"context"
	"errors"
	"fmt"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/1xxn/getafjob/internal/platform/config"
)

// AppRole is the database role of serve and worker; it cannot bypass row-level security.
const AppRole = "getafjob_app"

// BackupRole is the database role of the backup: it reads everything and changes nothing.
const BackupRole = "getafjob_backup"

// ErrNoUser reports a user transaction without a user.
var ErrNoUser = errors.New("user transaction without user id")

// InUserTx runs fn in a transaction that sees only the rows of userID (row-level security).
func InUserTx(ctx context.Context, pool *pgxpool.Pool, userID uuid.UUID, fn func(pgx.Tx) error) error {
	if userID == uuid.Nil {
		return ErrNoUser
	}
	return begin(ctx, pool, "app.user_id", userID.String(), fn)
}

// begin opens the transaction and says whose it is in one way to the database: a page opens many. When the second part
// fails there is no transaction, so fn never runs without it. value is not quoted: only IDs and constants.
func begin(ctx context.Context, pool *pgxpool.Pool, name, value string, fn func(pgx.Tx) error) error {
	return pgx.BeginTxFunc(ctx, pool, pgx.TxOptions{BeginQuery: "BEGIN; SET LOCAL " + name + " = '" + value + "'"}, fn)
}

// InSystemTx runs fn in a transaction that sees all users' rows. Only for reviewed code paths: the global job
// index, admin tasks and sign-in lookups before a user is known.
func InSystemTx(ctx context.Context, pool *pgxpool.Pool, fn func(pgx.Tx) error) error {
	return begin(ctx, pool, "app.system", "on", fn)
}

// SetRolePassword lets AppRole or BackupRole log in with the given password (role migrate); without one nothing changes.
func SetRolePassword(ctx context.Context, pool *pgxpool.Pool, role string, password config.Secret) error {
	if password == "" {
		return nil
	}
	var stmt string
	if err := pool.QueryRow(ctx, "SELECT format('ALTER ROLE %I WITH LOGIN PASSWORD %L', $1::text, $2::text)",
		role, password.Reveal()).Scan(&stmt); err != nil {
		return fmt.Errorf("prepare role %s: %w", role, err)
	}
	if _, err := pool.Exec(ctx, stmt); err != nil {
		return fmt.Errorf("set password of role %s failed", role) // the statement contains the password
	}
	return nil
}
