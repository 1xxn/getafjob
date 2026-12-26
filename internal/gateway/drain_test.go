package gateway_test

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/1xxn/getafjob/internal/application"
	runnerv1 "github.com/1xxn/getafjob/internal/gen/proto/runner/v1"
	"github.com/1xxn/getafjob/internal/platform/db"
)

// A server that is told to stop hands out nothing, lets a submit finish and only then reports that it is ready.
func TestDrainWaitsForTheSubmit(t *testing.T) {
	pool, apps, client, _, srv := setupWithServer(t)
	ctx := t.Context()
	u := queue(t, pool, apps)
	reg, err := client.Register(with(ctx, secret), &runnerv1.RegisterRequest{})
	if err != nil {
		t.Fatal(err)
	}
	lease := func() *runnerv1.Run {
		t.Helper()
		l, err := client.Lease(with(ctx, secret), &runnerv1.LeaseRequest{RunnerId: reg.GetRunnerId()})
		if err != nil {
			t.Fatal(err)
		}
		return l.GetRun()
	}
	run := lease()
	if run == nil {
		t.Fatal("no run")
	}
	if _, err := client.BeginSubmit(with(ctx, run.GetToken()), &runnerv1.BeginSubmitRequest{}); err != nil {
		t.Fatal(err)
	}
	short, cancel := context.WithTimeout(ctx, 700*time.Millisecond)
	defer cancel()
	if err := srv.Drain(short); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("drained during a submit: %v", err)
	}
	done := make(chan error, 1)
	go func() { done <- srv.Drain(ctx) }()
	if _, err := client.Submitted(with(ctx, run.GetToken()), &runnerv1.SubmittedRequest{Confirmed: true}); err != nil {
		t.Fatalf("the submit could not be reported: %v", err)
	}
	select {
	case err := <-done:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("still draining after the submit")
	}
	list, err := apps.UserApplications(ctx, u)
	if err != nil || len(list) != 1 || list[0].State != application.Confirmed {
		t.Fatalf("application: %+v, %v", list, err)
	}
	var next int64
	if err := db.InSystemTx(ctx, pool, func(tx pgx.Tx) error {
		return tx.QueryRow(ctx, `INSERT INTO jobs (fingerprint, match_key, source, external_id, company, title, url, content_hash,
			first_seen, last_seen) VALUES ('f2', 'muster|go', 'lever:muster', '2', 'Muster', 'Go Developer',
			'https://muster.example.org/2', 'h', now(), now()) RETURNING id`).Scan(&next)
	}); err != nil {
		t.Fatal(err)
	}
	if _, _, err := apps.Choose(ctx, u, next); err != nil {
		t.Fatal(err)
	}
	if r := lease(); r != nil {
		t.Fatal("a drained server handed out a run")
	}
}
