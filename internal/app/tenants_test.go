package app

import (
	"context"
	"io"
	"log/slog"
	"testing"
	"time"

	"github.com/riverqueue/river"

	"github.com/1xxn/getafjob/internal/discovery"
	"github.com/1xxn/getafjob/internal/discovery/adapters/sources"
)

type fakeIndex struct {
	crawl string
	reads int
}

func (f *fakeIndex) Latest(context.Context) (string, error) { return f.crawl, nil }

func (f *fakeIndex) Tenants(_ context.Context, crawl string, _ []sources.TenantSystem) (sources.Tenants, error) {
	f.reads++
	return sources.Tenants{Crawl: crawl, Boards: []sources.Board{{ATS: "personio", Slug: "muster"}},
		Counts: map[string]int{"personio": 1, "teamtailor": 4}}, nil
}

type fakeTenants struct {
	crawl  string
	boards []discovery.Board
	counts []discovery.TenantCount
}

func (f *fakeTenants) TenantCrawl(context.Context) (string, error) { return f.crawl, nil }

func (f *fakeTenants) SaveTenants(_ context.Context, crawl string, boards []discovery.Board, counts []discovery.TenantCount, _ time.Time) (int, error) {
	f.crawl, f.boards, f.counts = crawl, boards, counts
	return len(boards), nil
}

// The index is read once per crawl: a daily run with no new index does nothing.
func TestTenantsWorker(t *testing.T) {
	index, store := &fakeIndex{crawl: "CC-MAIN-2026-47"}, &fakeTenants{crawl: "CC-MAIN-2026-43"}
	w := &tenantsWorker{index: index, store: store, logger: slog.New(slog.NewTextHandler(io.Discard, nil))}
	job := &river.Job[TenantsArgs]{Args: TenantsArgs{}}
	if err := w.Work(t.Context(), job); err != nil {
		t.Fatal(err)
	}
	if store.crawl != "CC-MAIN-2026-47" || len(store.boards) != 1 || store.boards[0].Slug != "muster" {
		t.Fatalf("saved %q %+v", store.crawl, store.boards)
	}
	got := map[string]discovery.TenantCount{}
	for _, c := range store.counts {
		got[c.System] = c
	}
	if len(got) != len(store.counts) || got["teamtailor"].Tenants != 4 || got["teamtailor"].Supported ||
		!got["personio"].Supported || got["lever"].Tenants != 0 || !got["lever"].Supported {
		t.Errorf("counts %+v", store.counts)
	}
	if err := w.Work(t.Context(), job); err != nil || index.reads != 1 {
		t.Errorf("second run: %d reads, %v", index.reads, err)
	}
}
