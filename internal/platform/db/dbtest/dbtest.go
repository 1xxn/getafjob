// Package dbtest starts throwaway PostgreSQL databases for integration tests (testcontainers, needs Docker).
package dbtest

import (
	"context"
	"net"
	"net/url"
	"os"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/testcontainers/testcontainers-go"
	tcpostgres "github.com/testcontainers/testcontainers-go/modules/postgres"

	"github.com/1xxn/getafjob/internal/platform/config"
	"github.com/1xxn/getafjob/internal/platform/db"
	"github.com/1xxn/getafjob/internal/platform/queue"
)

// Image must match the Compose stack (deploy/compose.yaml); Renovate keeps both current.
const Image = "postgres:19.0-alpine@sha256:6b82e2d3451fb17269ec8993e3aaad8e02f8d729c8c207a0a3cb83a3e938b6b8"

const (
	ownerPassword = "test-only-password"
	appPassword   = "app-test-password"
)

// Start runs a fresh PostgreSQL and returns the owner's connection URL. Skipped with -short.
func Start(t *testing.T) config.Secret {
	t.Helper()
	if testing.Short() {
		t.Skip("integration test (needs Docker); runs without -short")
	}
	if os.Getenv("GETAFJOB_SKIP_DOCKER") == "1" {
		t.Skip("GETAFJOB_SKIP_DOCKER=1")
	}
	if server := os.Getenv("GETAFJOB_TEST_POSTGRES"); server != "" {
		return database(t, server)
	}
	ctx := t.Context()
	c, err := tcpostgres.Run(ctx, Image,
		tcpostgres.WithDatabase("getafjob"),
		tcpostgres.WithUsername("getafjob"),
		tcpostgres.WithPassword(ownerPassword),
		tcpostgres.BasicWaitStrategies(),
	)
	testcontainers.CleanupContainer(t, c)
	if err != nil {
		t.Fatalf("start postgres: %v", err)
	}
	dsn, err := c.ConnectionString(ctx, "sslmode=disable")
	if err != nil {
		t.Fatal(err)
	}
	return config.Secret(dsn)
}

// database creates a database of its own for the test on a running server (GETAFJOB_TEST_POSTGRES, the owner's
// connection URL with the password of this package): much faster than a container per test.
func database(t *testing.T, server string) config.Secret {
	t.Helper()
	pool, err := pgxpool.New(t.Context(), server)
	if err != nil {
		t.Fatal(err)
	}
	defer pool.Close()
	name := "test_" + strings.ReplaceAll(uuid.NewString(), "-", "")
	if _, err := pool.Exec(t.Context(), "CREATE DATABASE "+name); err != nil {
		t.Fatalf("create database: %v", err)
	}
	u, err := url.Parse(server)
	if err != nil {
		t.Fatal(err)
	}
	u.Path = "/" + name
	return config.Secret(u.String())
}

// AppURL migrates a fresh database (schema and queue) as owner and returns the application role's URL and password.
func AppURL(t *testing.T) (config.Secret, config.Secret) {
	t.Helper()
	url := Start(t)
	ctx, cancel := context.WithTimeout(t.Context(), 2*time.Minute)
	defer cancel()
	owner, err := db.Open(ctx, url, "", "getafjob-test-owner")
	if err != nil {
		t.Fatal(err)
	}
	defer owner.Close()
	if _, err := db.Migrate(ctx, owner); err != nil {
		t.Fatalf("migrate: %v", err)
	}
	if _, err := queue.Migrate(ctx, owner); err != nil {
		t.Fatalf("migrate queue: %v", err)
	}
	if err := db.SetRolePassword(ctx, owner, db.AppRole, appPassword); err != nil {
		t.Fatal(err)
	}
	return config.Secret(strings.Replace(url.Reveal(), "getafjob:"+ownerPassword+"@", db.AppRole+"@", 1)), appPassword
}

// AppPool returns a pool of the application role on a fresh, migrated database (RLS applies).
func AppPool(t *testing.T) *pgxpool.Pool {
	t.Helper()
	appURL, pw := AppURL(t)
	pool, err := db.Open(t.Context(), appURL, pw, "getafjob-test-app")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(pool.Close)
	return pool
}

// Owner is the owner's connection URL to the database of pool, for what the application role may not do.
func Owner(t *testing.T, pool *pgxpool.Pool) string {
	t.Helper()
	c := pool.Config().ConnConfig
	u := url.URL{Scheme: "postgres", User: url.UserPassword("getafjob", ownerPassword), Host: net.JoinHostPort(c.Host, strconv.Itoa(int(c.Port))),
		Path: "/" + c.Database, RawQuery: "sslmode=disable"}
	return u.String()
}
