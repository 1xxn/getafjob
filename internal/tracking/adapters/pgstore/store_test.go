package pgstore_test

import (
	"bytes"
	"errors"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/1xxn/getafjob/internal/platform/db"
	"github.com/1xxn/getafjob/internal/platform/db/dbtest"
	"github.com/1xxn/getafjob/internal/tracking"
	"github.com/1xxn/getafjob/internal/tracking/adapters/pgstore"
)

func insert(t *testing.T, pool *pgxpool.Pool, dst any, sql string, args ...any) {
	t.Helper()
	if err := db.InSystemTx(t.Context(), pool, func(tx pgx.Tx) error {
		return tx.QueryRow(t.Context(), sql+" RETURNING id", args...).Scan(dst)
	}); err != nil {
		t.Fatal(err)
	}
}

func user(t *testing.T, pool *pgxpool.Pool, email string) (id uuid.UUID) {
	insert(t, pool, &id, "INSERT INTO users (email) VALUES ($1)", email)
	return id
}

func application(t *testing.T, pool *pgxpool.Pool, userID uuid.UUID, state string, updated time.Time) (id uuid.UUID) {
	t.Helper()
	var job int64
	insert(t, pool, &job, `INSERT INTO jobs (fingerprint, match_key, source, external_id, company, title, url, content_hash, first_seen, last_seen)
		VALUES ($1, $1, 'test', $1, 'Muster GmbH', 'Go Developer', 'https://muster.example/jobs/1', 'hash', now(), now())`, uuid.NewString())
	insert(t, pool, &id, "INSERT INTO applications (user_id, job_id, state, created_at, updated_at) VALUES ($1, $2, $3, $4, $4)", userID, job, state, updated)
	return id
}

func TestMailbox(t *testing.T) {
	pool := dbtest.AppPool(t)
	st, ctx, now := pgstore.New(pool), t.Context(), time.Now().UTC().Truncate(time.Second)
	u, other := user(t, pool, "max@example.org"), user(t, pool, "erika@example.org")
	if _, err := st.GetMailbox(ctx, u); !errors.Is(err, tracking.ErrNotFound) {
		t.Fatalf("no mailbox: %v", err)
	}
	if err := st.SaveMailbox(ctx, tracking.MailboxAccount{UserID: u, Host: "imap.example.org", Port: 993, TLS: true, Username: "max",
		EncryptedPassword: []byte("sealed"), Enabled: true, CreatedAt: now}); err != nil {
		t.Fatal(err)
	}
	if err := st.UpdateMailboxCursor(ctx, u, 7, 9, now, "login failed"); err != nil {
		t.Fatal(err)
	}
	got, err := st.GetMailbox(ctx, u)
	if err != nil || got.LastUID != 7 || got.UIDValidity != 9 || got.LastError != "login failed" || got.Username != "max" {
		t.Fatalf("mailbox = %+v, %v", got, err)
	}
	if _, err := st.GetMailbox(ctx, other); !errors.Is(err, tracking.ErrNotFound) {
		t.Errorf("another user's mailbox: %v", err)
	}
	if all, err := st.EnabledMailboxes(ctx, nil); err != nil || len(all) != 1 || all[0] != u {
		t.Errorf("enabled = %v, %v", all, err)
	}
	since := now.Add(-time.Hour)
	if w, err := st.EnabledMailboxes(ctx, &since); err != nil || len(w) != 0 {
		t.Errorf("nothing waits: %v, %v", w, err)
	}
	application(t, pool, u, "needs_input", now)
	if w, err := st.EnabledMailboxes(ctx, &since); err != nil || len(w) != 1 {
		t.Errorf("one waits: %v, %v", w, err)
	}
}

func TestAddresses(t *testing.T) {
	pool := dbtest.AppPool(t)
	st, ctx, now := pgstore.New(pool), t.Context(), time.Now()
	u, other := user(t, pool, "max@example.org"), user(t, pool, "erika@example.org")
	if ok, err := st.CreateAddress(ctx, u, "max.mustermann.k7qp", now); !ok || err != nil {
		t.Fatalf("create: %v, %v", ok, err)
	}
	if ok, err := st.CreateAddress(ctx, u, "max.mustermann.abcd", now); ok || err != nil {
		t.Errorf("a second address: %v, %v", ok, err)
	}
	if a, err := st.Address(ctx, u); err != nil || a.Local != "max.mustermann.k7qp" || !a.InForms || a.AutoFollowUp {
		t.Errorf("address = %+v, %v", a, err)
	}
	if err := st.SetAddress(ctx, tracking.Address{UserID: u, AutoFollowUp: true}); err != nil {
		t.Fatal(err)
	}
	if l, err := st.FollowUpUsers(ctx); err != nil || len(l) != 1 {
		t.Errorf("follow-up users = %v, %v", l, err)
	}
	if o, err := st.AddressOwner(ctx, "max.mustermann.k7qp"); err != nil || o != u {
		t.Errorf("owner = %v, %v", o, err)
	}
	// The account goes, the address is never given out again.
	if err := db.InSystemTx(ctx, pool, func(tx pgx.Tx) error {
		_, err := tx.Exec(ctx, "DELETE FROM users WHERE id = $1", u)
		return err
	}); err != nil {
		t.Fatal(err)
	}
	if ok, err := st.CreateAddress(ctx, other, "max.mustermann.k7qp", now); ok || err != nil {
		t.Errorf("a used address was given out again: %v, %v", ok, err)
	}
	if ok, err := st.CreateAddress(ctx, other, "max.mustermann.abcd", now); !ok || err != nil {
		t.Errorf("an address that was only tried: %v, %v", ok, err)
	}
}

func TestMessages(t *testing.T) {
	pool := dbtest.AppPool(t)
	st, ctx, now := pgstore.New(pool), t.Context(), time.Now().UTC().Truncate(time.Microsecond)
	u, other := user(t, pool, "max@example.org"), user(t, pool, "erika@example.org")
	app := application(t, pool, u, "submitted", now.AddDate(0, 0, -20))
	quiet := application(t, pool, u, "confirmed", now.AddDate(0, 0, -20))
	in := tracking.Record{ID: uuid.New(), UserID: u, Via: tracking.ViaAddress, Folder: tracking.FolderInbox, Kind: tracking.CategoryCode,
		Hash: []byte("h1"), Sealed: []byte("sealed"), HasFile: true, CodeWaits: true, At: now.AddDate(0, 0, -20), CreatedAt: now.AddDate(0, 0, -31)}
	if ok, err := st.AddMessage(ctx, in); !ok || err != nil {
		t.Fatalf("add: %v, %v", ok, err)
	}
	if l, err := st.Undone(ctx, now); err != nil || len(l) != 1 || l[0].Read {
		t.Errorf("undone = %+v, %v", l, err)
	}
	slot := now.Add(24 * time.Hour)
	in.Read, in.Application, in.Slots, in.Kind, in.State, in.Before = true, &app, []time.Time{slot}, tracking.CategoryInvitation, "interview", "submitted"
	if err := st.UpdateMessage(ctx, in); err != nil {
		t.Fatal(err)
	}
	got, err := st.Message(ctx, u, in.ID)
	if err != nil || got.Application == nil || *got.Application != app || !got.Slots[0].Equal(slot) || !bytes.Equal(got.Sealed, in.Sealed) || got.Before != "submitted" {
		t.Fatalf("message = %+v, %v", got, err)
	}
	if _, err := st.Message(ctx, other, in.ID); !errors.Is(err, tracking.ErrNotFound) {
		t.Errorf("another user reads it: %v", err)
	}
	if err := st.UpdateMessage(ctx, tracking.Record{ID: in.ID, UserID: other, Folder: "inbox", Sealed: []byte("x"), At: now}); !errors.Is(err, tracking.ErrNotFound) {
		t.Errorf("another user changes it: %v", err)
	}
	if r, err := st.ByHash(ctx, u, [][]byte{[]byte("h0"), []byte("h1")}); err != nil || r.ID != in.ID {
		t.Errorf("by hash = %+v, %v", r.ID, err)
	}
	if known, err := st.Known(ctx, u, in.Hash, in.ID); err != nil || known {
		t.Errorf("a mail knows itself: %v, %v", known, err)
	}
	if known, err := st.Known(ctx, u, in.Hash, uuid.Nil); err != nil || !known {
		t.Errorf("known = %v, %v", known, err)
	}
	for name, list := range map[string]func() (int, error){
		"codes": func() (int, error) { l, err := st.WaitingCodes(ctx); return len(l), err },
		"files": func() (int, error) { l, err := st.OldFiles(ctx, now.AddDate(0, 0, -30)); return len(l), err },
		"own":   func() (int, error) { l, err := st.UserFiles(ctx, u); return len(l), err },
		"thread": func() (int, error) {
			l, err := st.Thread(ctx, u, app)
			return len(l), err
		},
		"mails": func() (int, error) { l, err := st.Messages(ctx, u, 10); return len(l), err },
		// quiet has no mail nobody could answer, app has one from 20 days ago.
		"silent": func() (int, error) {
			l, err := st.SilentApplications(ctx, u, now.AddDate(0, 0, -14))
			return len(l), err
		},
	} {
		if n, err := list(); n != 1 || err != nil {
			t.Errorf("%s = %d, %v", name, n, err)
		}
	}
	ask := tracking.Record{ID: uuid.New(), UserID: u, Application: &app, Out: true, Via: tracking.ViaApp, Folder: tracking.FolderInbox,
		Kind: tracking.CategoryFollowUp, Sealed: []byte("s"), Read: true, Delivery: tracking.DeliveryPending, At: now, CreatedAt: now}
	if ok, err := st.AddMessage(ctx, ask); !ok || err != nil {
		t.Fatalf("follow-up: %v, %v", ok, err)
	}
	ask.ID = uuid.New()
	if ok, err := st.AddMessage(ctx, ask); ok || err != nil {
		t.Errorf("a second follow-up: %v, %v", ok, err)
	}
	apps, err := st.Applications(ctx, u)
	if err != nil || len(apps) != 2 || apps[0].Company != "Muster GmbH" {
		t.Errorf("applications = %+v, %v", apps, err)
	}
	if err := st.DeleteMessage(ctx, u, in.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := st.MessageOwner(ctx, in.ID); !errors.Is(err, tracking.ErrNotFound) {
		t.Errorf("deleted: %v", err)
	}
	_ = quiet
}
