package pgstore_test

import (
	"context"
	"testing"
	"time"

	"github.com/1xxn/getafjob/internal/discovery"
	"github.com/1xxn/getafjob/internal/discovery/adapters/pgstore"
	"github.com/1xxn/getafjob/internal/platform/db/dbtest"
)

func TestSaveTenants(t *testing.T) {
	pool := dbtest.AppPool(t)
	st := pgstore.New(pool)
	ctx := context.Background()
	at := time.Date(2026, 12, 3, 12, 0, 0, 0, time.UTC)
	if crawl, err := st.TenantCrawl(ctx); err != nil || crawl != "" {
		t.Fatalf("crawl before = %q, %v", crawl, err)
	}
	if _, _, err := st.ImportBoards(ctx, []discovery.Board{{ATS: "greenhouse", Slug: "Known", Company: "Known GmbH"}}); err != nil {
		t.Fatal(err)
	}
	boards := []discovery.Board{{ATS: "greenhouse", Slug: "known"}, {ATS: "personio", Slug: "muster"},
		{ATS: "workday", Slug: "acme", Config: []byte(`{"host":"acme.wd5.myworkdayjobs.com","site":"External"}`)}}
	counts := []discovery.TenantCount{{System: "personio", Supported: true, Tenants: 1}, {System: "teamtailor", Tenants: 7}}
	added, err := st.SaveTenants(ctx, "CC-MAIN-2026-43", boards, counts, at)
	if err != nil || added != 2 {
		t.Fatalf("added %d, %v", added, err)
	}
	// The next index replaces the counts; boards already there stay as they are.
	added, err = st.SaveTenants(ctx, "CC-MAIN-2026-47", boards[1:2], counts[1:], at.Add(time.Hour))
	if err != nil || added != 0 {
		t.Fatalf("added again %d, %v", added, err)
	}
	if crawl, err := st.TenantCrawl(ctx); err != nil || crawl != "CC-MAIN-2026-47" {
		t.Fatalf("crawl = %q, %v", crawl, err)
	}
	var n int
	var origin string
	if err := pool.QueryRow(ctx, `SELECT count(*) FROM ats_tenants`).Scan(&n); err != nil || n != 1 {
		t.Errorf("%d counts, %v", n, err)
	}
	if err := pool.QueryRow(ctx, `SELECT origin FROM boards WHERE ats = 'workday' AND slug = 'acme'`).Scan(&origin); err != nil || origin != "enumerated" {
		t.Errorf("workday board origin %q, %v", origin, err)
	}
	if err := pool.QueryRow(ctx, `SELECT count(*) FROM boards WHERE ats = 'greenhouse' AND lower(slug) = 'known'`).Scan(&n); err != nil || n != 1 {
		t.Errorf("%d greenhouse known boards, %v", n, err)
	}
}
