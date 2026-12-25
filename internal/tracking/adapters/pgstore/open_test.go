package pgstore_test

import (
	"bytes"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/1xxn/getafjob/internal/platform/db/dbtest"
	"github.com/1xxn/getafjob/internal/tracking"
	"github.com/1xxn/getafjob/internal/tracking/adapters/pgstore"
)

// Every page asks for the mails that need a word: only those come back, by the same rule as Message.Open and Unsure.
func TestOpenMessages(t *testing.T) {
	pool := dbtest.AppPool(t)
	st, ctx, now := pgstore.New(pool), t.Context(), time.Now().UTC()
	u := user(t, pool, "max@example.org")
	app := application(t, pool, u, "submitted", now.AddDate(0, 0, -20))
	want := 0
	for i := range 500 {
		r := tracking.Record{ID: uuid.New(), UserID: u, Via: tracking.ViaAddress, Folder: tracking.FolderInbox, Kind: tracking.Categories[i%len(tracking.Categories)], Read: true,
			Sealed: bytes.Repeat([]byte{byte(i)}, 8000), At: now.Add(-time.Duration(i) * time.Hour), CreatedAt: now}
		switch i % 50 {
		case 0, 5: // a mail without an application; 5 is "other" and asks nothing
		case 1:
			r.Application, r.Unsure = &app, true
		case 2:
			r.Folder = "spam"
		default:
			r.Application = &app
		}
		if open := (tracking.Message{Kind: r.Kind, Folder: r.Folder, Application: r.Application}).Open(); open || r.Unsure {
			want++
		}
		if ok, err := st.AddMessage(ctx, r); !ok || err != nil {
			t.Fatalf("add: %v, %v", ok, err)
		}
	}
	for range 30 { // companies that confirmed and went silent
		quiet := application(t, pool, u, "confirmed", now.AddDate(0, 0, -20))
		r := tracking.Record{ID: uuid.New(), UserID: u, Application: &quiet, Via: tracking.ViaAddress, Folder: tracking.FolderInbox, Kind: tracking.CategoryReceived, Read: true,
			Sealed: bytes.Repeat([]byte{1}, 8000), At: now.AddDate(0, 0, -20), CreatedAt: now}
		if ok, err := st.AddMessage(ctx, r); !ok || err != nil {
			t.Fatalf("add: %v, %v", ok, err)
		}
	}
	timed := func(what string, f func() (int, error)) int {
		t.Helper()
		start := time.Now()
		n, err := f()
		if err != nil {
			t.Fatal(err)
		}
		t.Logf("%s: %d in %s", what, n, time.Since(start).Round(10*time.Microsecond))
		return n
	}
	for range 2 {
		timed("all mails", func() (int, error) { l, err := st.Messages(ctx, u, 1000); return len(l), err })
		if n := timed("open mails", func() (int, error) { l, err := st.OpenMessages(ctx, u, 100); return len(l), err }); n != want || want == 0 {
			t.Errorf("%d open mails, want %d", n, want)
		}
		if n := timed("silent companies", func() (int, error) {
			l, err := st.SilentApplications(ctx, u, now.AddDate(0, 0, -14))
			return len(l), err
		}); n != 30 {
			t.Errorf("%d silent companies, want 30", n)
		}
		if n := timed("their number", func() (int, error) { return st.CountOpen(ctx, u) }); n != want {
			t.Errorf("counted %d, want %d", n, want)
		}
	}
}
