package pgstore_test

import (
	"context"
	"testing"
	"time"

	"github.com/1xxn/getafjob/internal/discovery"
	"github.com/1xxn/getafjob/internal/discovery/adapters/pgstore"
	"github.com/1xxn/getafjob/internal/platform/db/dbtest"
)

func TestCareerSites(t *testing.T) {
	pool := dbtest.AppPool(t)
	st := pgstore.New(pool)
	ctx := context.Background()
	at := time.Date(2026, 12, 3, 12, 0, 0, 0, time.UTC)
	if r, err := st.SiteListRelease(ctx, "jobposting"); err != nil || r != "" {
		t.Fatalf("release before = %q, %v", r, err)
	}
	sites := []discovery.Site{{Domain: "muster.de"}, {Domain: "beispiel.at", Company: "Beispiel GmbH"}, {Domain: "leer.ch"}}
	if added, err := st.SaveSiteList(ctx, "jobposting", "2024-12", sites, at); err != nil || added != 3 {
		t.Fatalf("added %d, %v", added, err)
	}
	// A new release adds only new sites; known ones keep their state.
	if added, err := st.SaveSiteList(ctx, "jobposting", "2025-12", append(sites[:1:1], discovery.Site{Domain: "neu.de"}), at.Add(time.Hour)); err != nil || added != 1 {
		t.Fatalf("added again %d, %v", added, err)
	}
	if r, err := st.SiteListRelease(ctx, "jobposting"); err != nil || r != "2025-12" {
		t.Fatalf("release = %q, %v", r, err)
	}
	due, err := st.DueSites(ctx, at, 10)
	if err != nil || len(due) != 4 {
		t.Fatalf("due = %v, %v", due, err)
	}
	if due[0] != (discovery.Site{Domain: "beispiel.at", Company: "Beispiel GmbH"}) {
		t.Errorf("due[0] = %+v", due[0])
	}
	if _, _, err := st.ImportBoards(ctx, []discovery.Board{{ATS: "personio", Slug: "Muster", Company: "Muster AG"}}); err != nil {
		t.Fatal(err)
	}
	checks := []discovery.SiteCheck{
		{Domain: "muster.de", Result: discovery.SiteFound, Boards: []discovery.Board{{ATS: "personio", Slug: "muster"}}},
		{Domain: "beispiel.at", Result: discovery.SiteFound, Boards: []discovery.Board{{ATS: "careers", Slug: "beispiel.at",
			Company: "Beispiel GmbH", Config: []byte(`{"url":"https://beispiel.at/karriere/","employers":true}`)}}},
		{Domain: "leer.ch", Result: discovery.SiteNone},
		{Domain: "neu.de", Result: discovery.SiteError},
	}
	added, err := st.RecordSiteChecks(ctx, checks, at)
	if err != nil || added != 1 {
		t.Fatalf("boards added %d, %v", added, err)
	}
	if due, err := st.DueSites(ctx, at.Add(discovery.SiteRetry), 10); err != nil || len(due) != 1 || due[0].Domain != "neu.de" {
		t.Fatalf("due after the retry wait = %v, %v", due, err)
	}
	if due, err := st.DueSites(ctx, at.Add(discovery.SiteRecheck), 10); err != nil || len(due) != 4 {
		t.Fatalf("due after the recheck wait = %v, %v", due, err)
	}
	var origin string
	if err := pool.QueryRow(ctx, `SELECT origin FROM boards WHERE ats = 'careers' AND slug = 'beispiel.at'`).Scan(&origin); err != nil || origin != "discovered" {
		t.Errorf("careers board origin %q, %v", origin, err)
	}
}
