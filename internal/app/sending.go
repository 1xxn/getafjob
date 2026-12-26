package app

import (
	"context"
	"flag"
	"fmt"
	"io"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/1xxn/getafjob/internal/application"
	applicationstore "github.com/1xxn/getafjob/internal/application/adapters/pgstore"
	"github.com/1xxn/getafjob/internal/platform/alerts"
	"github.com/1xxn/getafjob/internal/platform/buildinfo"
	"github.com/1xxn/getafjob/internal/platform/config"
	"github.com/1xxn/getafjob/internal/platform/db"
	"github.com/1xxn/getafjob/internal/platform/maintenance"
)

// withPool runs an admin command that needs the configuration and the database.
func withPool(ctx context.Context, env Env, f func(cfg config.Config, pool *pgxpool.Pool) error) int {
	cfg, err := config.Load(env.Config)
	if err != nil {
		_, _ = fmt.Fprintf(env.Stderr, "configuration error:\n%v\n", err)
		return ExitUsage
	}
	pool, err := db.Open(ctx, cfg.DatabaseURL, cfg.DatabasePassword, "getafjob-admin")
	if err == nil {
		defer pool.Close()
		err = f(cfg, pool)
	}
	if err != nil {
		_, _ = fmt.Fprintln(env.Stderr, err)
		return ExitError
	}
	return ExitOK
}

// adminSending holds applications back for everybody, or lets them go out again.
func adminSending(ctx context.Context, args []string, env Env) int {
	if len(args) != 1 || args[0] != "hold" && args[0] != "release" && args[0] != "status" {
		_, _ = fmt.Fprintln(env.Stderr, "usage: getafjob admin sending hold | release | status")
		return ExitUsage
	}
	return withPool(ctx, env, func(_ config.Config, pool *pgxpool.Pool) error {
		sw := maintenance.New(pool)
		var err error
		switch args[0] {
		case "hold":
			err = sw.Hold(ctx, maintenance.HoldOperator)
		case "release":
			err = sw.Release(ctx)
		}
		if err != nil {
			return err
		}
		st, err := sw.State(ctx)
		if err != nil {
			return err
		}
		writeHolds(env.Stdout, st)
		return nil
	})
}

func writeHolds(w io.Writer, st maintenance.State) {
	if st.On {
		_, _ = fmt.Fprintf(w, "maintenance since %s: only operators get in, nothing is sent\n", st.Since.Format(time.RFC3339))
	}
	for _, h := range st.Holds {
		_, _ = fmt.Fprintf(w, "sending is held since %s (%s): getafjob admin sending release\n", h.Since.Format(time.RFC3339), h.Reason)
	}
	if !st.On && len(st.Holds) == 0 {
		_, _ = fmt.Fprintln(w, "applications go out")
	}
}

// adminAfterRestore makes restored data safe to go on with; deploy/restore.sh runs it before anything starts.
func adminAfterRestore(ctx context.Context, args []string, env Env) int {
	fs := flag.NewFlagSet("admin after-restore", flag.ContinueOnError)
	fs.SetOutput(env.Stderr)
	down := fs.String("down-since", "", "when the old system stopped working, such as 2026-12-24T18:30:00+01:00; empty: now")
	if err := fs.Parse(args); err != nil || fs.NArg() != 0 {
		return ExitUsage
	}
	stopped := time.Now()
	if *down != "" {
		var err error
		if stopped, err = time.Parse(time.RFC3339, *down); err != nil {
			_, _ = fmt.Fprintln(env.Stderr, "-down-since must look like 2026-12-24T18:30:00+01:00")
			return ExitUsage
		}
	}
	return withPool(ctx, env, func(_ config.Config, pool *pgxpool.Pool) error {
		n, err := afterRestore(ctx, pool, stopped)
		if err != nil {
			return err
		}
		_, _ = fmt.Fprintf(env.Stdout, "%d applications may have gone out after the backup: their users are asked, none is sent again by itself\n", n)
		_, _ = fmt.Fprintln(env.Stdout, "sending is held until you had a look: getafjob admin sending release")
		return nil
	})
}

// afterRestore holds everything back and marks what may have been sent between the backup and stopped as unclear: what a
// runner worked on and what was due by then. Everything later is still to come and goes on after the hold.
func afterRestore(ctx context.Context, pool *pgxpool.Pool, stopped time.Time) (int, error) {
	if err := maintenance.New(pool).Hold(ctx, maintenance.HoldRestore); err != nil {
		return 0, err
	}
	err := db.InSystemTx(ctx, pool, func(tx pgx.Tx) error {
		// As if a runner had stopped in the middle of sending: the rule for that case asks the user what happened.
		_, err := tx.Exec(ctx, `WITH due AS (
				UPDATE applications SET state = 'submitting', version = version + 1, updated_at = 'epoch'
				WHERE state IN ('running', 'needs_input') OR (state = 'queued' AND coalesce(start_at, updated_at) <= $1)
				RETURNING id, user_id)
			INSERT INTO submit_attempts (application_id, user_id, started_at) SELECT id, user_id, $1 FROM due
			ON CONFLICT (application_id) DO UPDATE SET started_at = excluded.started_at, finished_at = NULL, outcome = NULL`, stopped)
		if err != nil {
			return err
		}
		_, err = tx.Exec(ctx, "UPDATE runs SET finished_at = $1, outcome = 'expired' WHERE finished_at IS NULL", stopped)
		return err
	})
	if err != nil {
		return 0, err
	}
	n := 0
	apps := application.NewService(applicationstore.New(pool))
	for {
		got, err := apps.RecoverCrashed(ctx)
		n += got
		if err != nil || got == 0 {
			return n, err
		}
	}
}

// adminStatus says in a few lines how the instance does; it ends with 1 when something needs the operator.
func adminStatus(ctx context.Context, args []string, env Env) int {
	if len(args) != 0 {
		_, _ = fmt.Fprintln(env.Stderr, "usage: getafjob admin status")
		return ExitUsage
	}
	wrong := false
	code := withPool(ctx, env, func(cfg config.Config, pool *pgxpool.Pool) error {
		_, _ = fmt.Fprintf(env.Stdout, "version %s\n", buildinfo.Get().Version)
		st, err := maintenance.New(pool).State(ctx)
		if err != nil {
			return err
		}
		writeHolds(env.Stdout, st)
		wrong = st.On || len(st.Holds) > 0
		states, err := backupStates(ctx, pool)
		if err != nil {
			return err
		}
		if len(states) == 0 {
			_, _ = fmt.Fprintln(env.Stdout, "backup: none yet")
			wrong = true
		}
		for _, b := range states {
			last := "never"
			if b.Last != nil {
				last = time.Since(*b.Last).Round(time.Minute).String() + " ago"
			}
			_, _ = fmt.Fprintf(env.Stdout, "backup %-5s %s", b.Kind, last)
			if b.Note != "" {
				_, _ = fmt.Fprintf(env.Stdout, " (%s)", b.Note)
			}
			if b.Error != "" {
				_, _ = fmt.Fprintf(env.Stdout, " FAILED: %s", b.Error)
				wrong = true
			}
			_, _ = fmt.Fprintln(env.Stdout)
		}
		open, err := alerts.New(cfg.AlertmanagerURL).Firing(ctx)
		if err != nil {
			return err
		}
		for _, a := range open {
			_, _ = fmt.Fprintf(env.Stdout, "ALERT since %s: %s. %s\n", a.Since.Format(time.RFC3339), a.Summary, a.Help)
			wrong = true
		}
		return nil
	})
	if code == ExitOK && wrong {
		return ExitError
	}
	return code
}
