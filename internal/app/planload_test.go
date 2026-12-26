package app

import (
	"bytes"
	"context"
	"encoding/base64"
	"fmt"
	"log/slog"
	"os"
	"strconv"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/riverqueue/river"

	"github.com/1xxn/getafjob/internal/application"
	applicationstore "github.com/1xxn/getafjob/internal/application/adapters/pgstore"
	"github.com/1xxn/getafjob/internal/foresight"
	"github.com/1xxn/getafjob/internal/foresight/adapters/forms"
	foresightstore "github.com/1xxn/getafjob/internal/foresight/adapters/pgstore"
	"github.com/1xxn/getafjob/internal/platform/config"
	"github.com/1xxn/getafjob/internal/platform/crypto"
	"github.com/1xxn/getafjob/internal/platform/db"
	"github.com/1xxn/getafjob/internal/platform/db/dbtest"
	"github.com/1xxn/getafjob/internal/profile"
	profilestore "github.com/1xxn/getafjob/internal/profile/adapters/pgstore"
)

// TestPlanLoad measures a round over GETAFJOB_PLAN_LOAD invented users with a profile and 20 matches each among 300 jobs
// whose forms are known: the first one checks every form and plans, the next ones find little to do.
func TestPlanLoad(t *testing.T) {
	n, _ := strconv.Atoi(os.Getenv("GETAFJOB_PLAN_LOAD"))
	if n == 0 {
		t.Skip("GETAFJOB_PLAN_LOAD is not set")
	}
	pool, ctx := dbtest.AppPool(t), t.Context()
	ring, err := crypto.NewKeyring(config.Secret(base64.RawURLEncoding.EncodeToString(bytes.Repeat([]byte{7}, 32))), "")
	if err != nil {
		t.Fatal(err)
	}
	env := crypto.NewEnvelope(ring, pool)
	pstore, astore := profilestore.New(pool), applicationstore.New(pool).WithSealer(env)
	profiles, items := profile.NewService(pstore, env), profile.NewItems(pstore, env)
	apps := application.NewService(astore).WithPace(application.DefaultPace)
	var users []uuid.UUID
	if err := db.InSystemTx(ctx, pool, func(tx pgx.Tx) error {
		rows, err := tx.Query(ctx, `INSERT INTO users (email) SELECT 'user' || i || '@example.org' FROM generate_series(1, $1::int) i RETURNING id`, n)
		if err != nil {
			return err
		}
		users, err = pgx.CollectRows(rows, pgx.RowTo[uuid.UUID])
		return err
	}); err != nil {
		t.Fatal(err)
	}
	web := boards{}
	jobs := make([]int64, 300)
	for i := range jobs {
		jobs[i] = web.job(t, pool, users[0], fmt.Sprint(1000+i), 70+i%30)
	}
	var wg sync.WaitGroup
	next := make(chan uuid.UUID)
	for range 8 {
		wg.Go(func() {
			for u := range next {
				if err := profiles.SaveProfile(ctx, u, invented().Profile, 0); err != nil {
					t.Error(err)
				}
			}
		})
	}
	for _, u := range users {
		next <- u
	}
	close(next)
	wg.Wait()
	if err := db.InSystemTx(ctx, pool, func(tx pgx.Tx) error {
		if _, err := tx.Exec(ctx, `INSERT INTO autonomy_settings (user_id, level, min_score, daily_limit, mandate_at, updated_at)
			SELECT id, 'autonomous', 60, 10, now(), now() FROM users`); err != nil {
			return err
		}
		_, err := tx.Exec(ctx, `INSERT INTO matches (user_id, job_id, score, decision, reasons, rules, computed_at)
			SELECT u.id, ($1::bigint[])[1 + (u.n * 7 + k * 13) % 300], 65 + (u.n + k) % 35, 'match', '[{"code": "title.exact"}]', 0, now()
			FROM (SELECT id, row_number() OVER () AS n FROM users) u CROSS JOIN generate_series(1, 20) k ON CONFLICT DO NOTHING`, jobs)
		return err
	}); err != nil {
		t.Fatal(err)
	}
	if err := db.InSystemTx(ctx, pool, func(tx pgx.Tx) error { _, err := tx.Exec(ctx, "ANALYZE"); return err }); err != nil {
		t.Log("analyze:", err)
	}
	desk := newAnswerDesk(pool, env, runData{profiles: profiles, items: items, docs: profile.NewDocuments(pstore, nil, env), stations: profile.NewStations(pstore, env),
		jobs: astore, apps: astore, now: time.Now}, apps, nil, nil)
	svc := foresight.NewService(foresight.Parts{Store: foresightstore.New(pool), Reader: forms.New(web), Checker: desk, Sealer: env, Stopped: desk.stopped,
		Accounts: func(context.Context, uuid.UUID) (bool, error) { return false, nil }})
	for read := 0; read < len(jobs); { // it reads a part at a time
		st, err := svc.ReadForms(ctx)
		if err != nil || st.Read == 0 {
			t.Fatalf("%+v, %v", st, err)
		}
		read += st.Read
	}
	for round := range 3 {
		begin := time.Now()
		planEverybody(t, n, apps, desk, svc)
		var planned int
		if err := db.InSystemTx(ctx, pool, func(tx pgx.Tx) error {
			return tx.QueryRow(ctx, "SELECT count(*) FROM applications WHERE state = 'queued'").Scan(&planned)
		}); err != nil {
			t.Fatal(err)
		}
		t.Logf("round %d: %d users in %v, %d applications planned", round+1, n, time.Since(begin).Round(100*time.Millisecond), planned)
	}
	exec := "UPDATE applications SET start_at = now() - interval '1 minute' WHERE state = 'queued'"
	if err := db.InSystemTx(ctx, pool, func(tx pgx.Tx) error { _, err := tx.Exec(ctx, exec); return err }); err != nil {
		t.Fatal(err)
	}
	begin := time.Now()
	if _, ok, err := application.NewRuns(apps, astore).Lease(ctx, "r1", application.RunnerServer, nil); err != nil || !ok {
		t.Fatalf("lease: %v, %v", ok, err)
	}
	t.Logf("a lease with all of them due: %v", time.Since(begin).Round(time.Millisecond))
}

// planEverybody works off the slots of a round with as many workers as the queue has, without the time between them.
func planEverybody(t *testing.T, n int, apps *application.Service, desk *answerDesk, svc *foresight.Service) {
	t.Helper()
	w := &planSlotWorker{userPlanner: &userPlanner{svc: apps, desk: desk, forms: svc, logger: slog.New(slog.NewTextHandler(t.Output(), &slog.HandlerOptions{Level: slog.LevelWarn}))}}
	slots := make(chan PlanSlotArgs)
	var wg sync.WaitGroup
	for range 4 {
		wg.Go(func() {
			for s := range slots {
				if err := w.Work(t.Context(), &river.Job[PlanSlotArgs]{Args: s}); err != nil {
					t.Error(err)
				}
			}
		})
	}
	for _, s := range planSlots(n, time.Now()) {
		slots <- s.Args.(PlanSlotArgs)
	}
	close(slots)
	wg.Wait()
}
