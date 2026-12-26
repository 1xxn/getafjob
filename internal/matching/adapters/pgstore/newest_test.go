package pgstore_test

import (
	"testing"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/1xxn/getafjob/internal/matching"
	"github.com/1xxn/getafjob/internal/matching/adapters/pgstore"
	"github.com/1xxn/getafjob/internal/platform/db"
	"github.com/1xxn/getafjob/internal/platform/db/dbtest"
)

// Newest first orders by when a job came out: the time it was found, unless its posting date is an older day; jobs
// rated after a list was shown count as new to it (ADR 0039).
func TestNewestFirst(t *testing.T) {
	pool := dbtest.AppPool(t)
	ctx := t.Context()
	now := time.Now().UTC().Truncate(time.Minute)
	day := func(t time.Time) time.Time { return time.Date(t.Year(), t.Month(), t.Day(), 0, 0, 0, 0, time.UTC) }
	uID := user(t, pool, "newest@example.org")
	st := pgstore.New(pool)
	ls := matching.NewListings(st)
	insert := func(fp string, found, posted time.Time) int64 {
		t.Helper()
		var id int64
		if err := db.InSystemTx(ctx, pool, func(tx pgx.Tx) error {
			return tx.QueryRow(ctx, `
				INSERT INTO jobs (fingerprint, match_key, source, external_id, company, title, location, url, description,
				                  posted, content_hash, first_seen, last_seen)
				VALUES ($1, $1, 'greenhouse:acme', $1, 'ACME', 'Go Developer', 'Berlin', 'https://example.org/' || $1, 'Go.',
				        $2, 'h', $3, $3)
				RETURNING id`, fp, posted, found).Scan(&id)
		}); err != nil {
			t.Fatal(err)
		}
		return id
	}
	early := insert("found-1h", now.Add(-time.Hour), day(now.Add(-time.Hour)))
	late := insert("found-3h", now.Add(-3*time.Hour), day(now.Add(-3*time.Hour)))
	old := insert("posted-5d", now.Add(-10*time.Minute), day(now).AddDate(0, 0, -5))
	rate := func(ids ...int64) {
		t.Helper()
		rs := make([]matching.Result, len(ids))
		for i, id := range ids {
			rs[i] = matching.Result{JobID: id, Score: 80, Decision: matching.Match}
		}
		if err := st.SaveMatches(ctx, uID, rs, now); err != nil {
			t.Fatal(err)
		}
	}
	rate(early, late, old)
	f := matching.Filter{Sort: "newest", Decisions: []matching.Decision{matching.Match, matching.Maybe}}
	l, err := ls.List(ctx, uID, f)
	if err != nil || len(l.Items) != 3 || l.Items[0].JobID != early || l.Items[1].JobID != late || l.Items[2].JobID != old {
		t.Fatalf("newest = %+v, %v", l.Items, err)
	}
	if got := l.Items[2].Appeared(); !got.Equal(day(now).AddDate(0, 0, -5)) {
		t.Errorf("posted 5 days ago appeared %v", got)
	}
	fresh := insert("found-now", now, day(now))
	rate(fresh)
	f.AfterJob = old
	if l, err := ls.List(ctx, uID, f); err != nil || l.Total != 1 || l.Items[0].JobID != fresh {
		t.Fatalf("after the oldest: %+v, %v", l, err)
	}
	f.Decisions = []matching.Decision{matching.Skip}
	if l, err := ls.List(ctx, uID, f); err != nil || l.Total != 0 || l.Counts[matching.Match]+l.Counts[matching.Maybe] != 1 {
		t.Fatalf("other view: %+v, %v", l, err)
	}
}

// An alert finds the new jobs at or above the minimum fit, best first, without blocked companies (#717).
func TestNewFits(t *testing.T) {
	pool := dbtest.AppPool(t)
	ctx := t.Context()
	now := time.Now().UTC().Truncate(time.Minute)
	uID := user(t, pool, "fits@example.org")
	st := pgstore.New(pool)
	ls := matching.NewListings(st)
	insert := func(fp, company string) int64 {
		t.Helper()
		var id int64
		if err := db.InSystemTx(ctx, pool, func(tx pgx.Tx) error {
			return tx.QueryRow(ctx, `
				INSERT INTO jobs (fingerprint, match_key, source, external_id, company, title, location, url, description,
				                  content_hash, first_seen, last_seen)
				VALUES ($1, $1, 'greenhouse:acme', $1, $2, 'Go Developer', 'Berlin', 'https://example.org/' || $1, 'Go.',
				        'h', $3, $3)
				RETURNING id`, fp, company, now).Scan(&id)
		}); err != nil {
			t.Fatal(err)
		}
		return id
	}
	seen := insert("seen", "ACME GmbH")
	good, fair, low, blocked := insert("good", "ACME GmbH"), insert("fair", "Globex AG"), insert("low", "Initech"),
		insert("blocked", "Umbrella Corp")
	rs := []matching.Result{{JobID: seen, Score: 95, Decision: matching.Match}, {JobID: good, Score: 85, Decision: matching.Match},
		{JobID: fair, Score: 64, Decision: matching.Maybe}, {JobID: low, Score: 40, Decision: matching.Maybe},
		{JobID: blocked, Score: 99, Decision: matching.Match}}
	if err := st.SaveMatches(ctx, uID, rs, now); err != nil {
		t.Fatal(err)
	}
	if err := ls.AddBlocklist(ctx, uID, "company", "Umbrella"); err != nil {
		t.Fatal(err)
	}
	got, err := ls.NewFits(ctx, uID, seen, 60, 1)
	if err != nil || got.Total != 2 || len(got.Best) != 1 || got.Best[0].JobID != good || got.Through != blocked {
		t.Fatalf("new fits = %+v, %v", got, err)
	}
	if got, err = ls.NewFits(ctx, uID, blocked, 60, 1); err != nil || got.Total != 0 || got.Through != blocked {
		t.Fatalf("nothing new = %+v, %v", got, err)
	}
}
