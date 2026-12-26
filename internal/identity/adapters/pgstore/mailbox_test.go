package pgstore_test

import (
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/1xxn/getafjob/internal/identity"
	"github.com/1xxn/getafjob/internal/identity/adapters/pgstore"
	"github.com/1xxn/getafjob/internal/platform/db"
	"github.com/1xxn/getafjob/internal/platform/db/dbtest"
)

// One mailbox is one account, and deleting it does not start the free allowance again for 30 days.
func TestDeletedAddressIsRememberedForAMonth(t *testing.T) {
	ctx, pool := t.Context(), dbtest.AppPool(t)
	store := pgstore.New(pool).WithAddressKey([]byte("secret"))
	now := time.Date(2027, 1, 4, 9, 0, 0, 0, time.UTC)
	join := func(email string) identity.User {
		t.Helper()
		_, hash := identity.NewToken()
		if err := store.CreateInvitation(ctx, identity.NewInvitation{Email: email, Role: identity.RoleUser, Hash: hash, ExpiresAt: now.Add(time.Hour)}, identity.AuditEvent{Actor: "user", Code: "identity.signup_requested"}); err != nil {
			t.Fatal(err)
		}
		inv, err := store.InvitationByHash(ctx, hash)
		if err != nil {
			t.Fatal(err)
		}
		_, sess := identity.NewToken()
		u, err := store.AcceptInvitation(ctx, inv, identity.User{Email: email, Role: identity.RoleUser, Locale: "en"}, identity.NewSession{Hash: sess, Method: identity.MethodInvitation, CreatedAt: now, ExpiresAt: now.Add(time.Hour)}, now)
		if err != nil {
			t.Fatal(err)
		}
		return u
	}
	used := func(id uuid.UUID) (sent int) {
		t.Helper()
		if err := db.InSystemTx(ctx, pool, func(tx pgx.Tx) error {
			return tx.QueryRow(ctx, "SELECT coalesce((SELECT sent FROM returned_users WHERE user_id = $1 AND until > $2), 0)", id, now).Scan(&sent)
		}); err != nil {
			t.Fatal(err)
		}
		return sent
	}
	u := join("max.muster@gmail.com")
	for _, same := range []string{"max.muster@gmail.com", "maxmuster+jobs@googlemail.com", "MaxMuster@Gmail.com"} {
		if x, err := store.UserByMailbox(ctx, same); err != nil || x.ID != u.ID {
			t.Errorf("%s: %v", same, err)
		}
	}
	for _, other := range []string{"max.muster@example.org", "max@gmail.com"} {
		if _, err := store.UserByMailbox(ctx, other); err == nil {
			t.Errorf("%s is taken for the same mailbox", other)
		}
	}
	if err := db.InSystemTx(ctx, pool, func(tx pgx.Tx) error {
		_, err := tx.Exec(ctx, `WITH j AS (INSERT INTO jobs (fingerprint, match_key, source, external_id, company, title, url, content_hash, first_seen, last_seen)
				SELECT 'f' || n, 'm' || n, 's', 'x' || n, 'Muster GmbH', 'Go Developer', 'https://example.org', 'x', $2, $2 FROM generate_series(1, 4) n RETURNING id),
			a AS (INSERT INTO applications (user_id, job_id, state, created_at, updated_at) SELECT $1, id, 'submitted', $2, $2 FROM j RETURNING id)
			INSERT INTO submit_attempts (application_id, user_id, started_at, outcome) SELECT id, $1, $2, 'submitted' FROM a`, u.ID, now)
		return err
	}); err != nil {
		t.Fatal(err)
	}
	now = now.AddDate(0, 0, 5)
	if err := store.DeleteUser(ctx, u.ID, now); err != nil {
		t.Fatal(err)
	}
	now = now.AddDate(0, 0, 5)
	again := join("maxmuster+neu@gmail.com")
	if n := used(again.ID); n != 4 {
		t.Errorf("the new account begins with %d used, want 4", n)
	}
	if n := used(join("erika@example.org").ID); n != 0 {
		t.Errorf("somebody else begins with %d used", n)
	}
	if err := store.DeleteUser(ctx, again.ID, now); err != nil {
		t.Fatal(err)
	}
	now = now.AddDate(0, 0, 31)
	if n := used(join("maxmuster@gmail.com").ID); n != 0 {
		t.Errorf("after a month the new account begins with %d used", n)
	}
}
