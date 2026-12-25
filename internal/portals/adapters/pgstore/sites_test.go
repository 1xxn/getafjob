package pgstore_test

import (
	"errors"
	"testing"
	"time"

	"github.com/1xxn/getafjob/internal/platform/db/dbtest"
	"github.com/1xxn/getafjob/internal/portals"
	"github.com/1xxn/getafjob/internal/portals/adapters/pgstore"
)

func TestSiteAccountsStore(t *testing.T) {
	pool := dbtest.AppPool(t)
	st, ctx := pgstore.New(pool), t.Context()
	u, other := user(t, pool, "site1@example.org"), user(t, pool, "site2@example.org")
	now := time.Now().Truncate(time.Microsecond)
	a := portals.SealedAccount{Site: "jobs.example.org", Sealed: []byte("sealed"), CreatedAt: now}
	if ok, err := st.AddSiteAccount(ctx, u, a); err != nil || !ok {
		t.Fatalf("add: %v, %v", ok, err)
	}
	a.Sealed = []byte("another")
	if ok, err := st.AddSiteAccount(ctx, u, a); err != nil || ok {
		t.Fatalf("a second account for the site: %v, %v", ok, err)
	}
	if err := st.SiteAccountWorks(ctx, u, a.Site, now); err != nil {
		t.Fatal(err)
	}
	if err := st.SiteAccountWorks(ctx, u, a.Site, now.Add(time.Hour)); err != nil {
		t.Fatal(err)
	}
	got, err := st.SiteAccount(ctx, u, a.Site)
	if err != nil || string(got.Sealed) != "sealed" || got.WorksAt == nil || !got.WorksAt.Equal(now) {
		t.Fatalf("account %+v, %v", got, err)
	}
	if _, err := st.SiteAccount(ctx, other, a.Site); !errors.Is(err, portals.ErrNoSiteAccount) {
		t.Fatalf("another user: %v", err)
	}
	if list, err := st.SiteAccounts(ctx, other); err != nil || len(list) != 0 {
		t.Fatalf("another user's list: %v, %v", list, err)
	}
	if err := st.DeleteSiteAccount(ctx, u, a.Site); err != nil {
		t.Fatal(err)
	}
	if list, err := st.SiteAccounts(ctx, u); err != nil || len(list) != 0 {
		t.Fatalf("after deleting: %v, %v", list, err)
	}
}
