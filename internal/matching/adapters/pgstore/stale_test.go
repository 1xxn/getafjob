package pgstore_test

import (
	"slices"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/1xxn/getafjob/internal/matching"
	"github.com/1xxn/getafjob/internal/matching/adapters/pgstore"
	"github.com/1xxn/getafjob/internal/platform/db"
	"github.com/1xxn/getafjob/internal/platform/db/dbtest"
)

// After an update with other rules the ratings are made again.
func TestStale(t *testing.T) {
	pool := dbtest.AppPool(t)
	s := pgstore.New(pool)
	u := user(t, pool, "max.mustermann@example.org")
	exec := func(sql string) {
		t.Helper()
		if err := db.InSystemTx(t.Context(), pool, func(tx pgx.Tx) error {
			_, err := tx.Exec(t.Context(), sql)
			return err
		}); err != nil {
			t.Fatal(err)
		}
	}
	want := func(want bool, when string) {
		t.Helper()
		if got, err := s.Stale(t.Context()); err != nil || got != want {
			t.Errorf("%s: %v, %v", when, got, err)
		}
	}
	exec(`INSERT INTO jobs (source, external_id, url, title, company, status, fingerprint, match_key, location, description, content_hash, first_seen, last_seen) VALUES ('demo', '1', 'https://example.org/1', 'Go Developer', 'Muster GmbH', 'open', 'one', 'one', 'Berlin', '', 'h', now(), now())`)
	want(false, "nothing rated")
	var id int64
	if err := db.InSystemTx(t.Context(), pool, func(tx pgx.Tx) error {
		return tx.QueryRow(t.Context(), `SELECT id FROM jobs`).Scan(&id)
	}); err != nil {
		t.Fatal(err)
	}
	if err := s.SaveMatches(t.Context(), u, []matching.Result{{JobID: id, Score: 80, Decision: matching.Match}}, time.Now()); err != nil {
		t.Fatal(err)
	}
	want(false, "rated by these rules")
	exec(`UPDATE matches SET rules = rules - 1`)
	want(true, "rated by older rules")
	exec(`UPDATE jobs SET status = 'closed'`)
	want(false, "the job is gone")

	// A posting that says only "Remote" comes with the places of the company's other open jobs.
	exec(`INSERT INTO jobs (source, external_id, url, title, company, status, fingerprint, match_key, location, description, content_hash, first_seen, last_seen)
		SELECT 'demo', n, 'https://example.org/' || n, 'Go Developer', c, 'open', n, n, l, '', 'h', now(), now()
		FROM (VALUES ('2', 'muster gmbh', 'Remote'), ('3', 'Muster GmbH', 'Hamburg'), ('4', 'Beispiel AG', 'Ulm')) AS v (n, c, l)`)
	jobs, err := s.OpenJobs(t.Context(), 0, 10)
	if err != nil || len(jobs) != 3 || !slices.Equal(jobs[0].Elsewhere, []string{"Hamburg"}) || len(jobs[1].Elsewhere) != 0 {
		t.Errorf("elsewhere: %+v, %v", jobs, err)
	}
}
