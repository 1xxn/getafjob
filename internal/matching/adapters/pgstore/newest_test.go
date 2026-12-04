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
func TestNewestFirstAndNewSince(t *testing.T) {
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
	if l.Latest != old {
		t.Fatalf("latest = %d, want %d", l.Latest, old)
	}
	fresh := insert("found-now", now, day(now))
	if n, err := ls.NewSince(ctx, uID, f, l.Latest); err != nil || n != 0 {
		t.Fatalf("before rating: %d, %v", n, err)
	}
	rate(fresh)
	if n, err := ls.NewSince(ctx, uID, f, l.Latest); err != nil || n != 1 {
		t.Fatalf("after rating: %d, %v", n, err)
	}
	if n, err := ls.NewSince(ctx, uID, matching.Filter{Decisions: []matching.Decision{matching.Skip}}, l.Latest); err != nil || n != 0 {
		t.Fatalf("other filter: %d, %v", n, err)
	}
}
