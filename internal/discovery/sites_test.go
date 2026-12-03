package discovery_test

import (
	"context"
	"errors"
	"sync"
	"testing"
	"time"

	"github.com/1xxn/getafjob/internal/discovery"
)

type fakeSites struct {
	mu       sync.Mutex
	releases map[string]string
	saved    []discovery.Site
	due      []discovery.Site
	checks   []discovery.SiteCheck
}

func (f *fakeSites) SiteListRelease(_ context.Context, list string) (string, error) {
	return f.releases[list], nil
}

func (f *fakeSites) SaveSiteList(_ context.Context, list, release string, sites []discovery.Site, _ time.Time) (int, error) {
	f.releases[list] = release
	f.saved = append(f.saved, sites...)
	return len(sites), nil
}

func (f *fakeSites) DueSites(context.Context, time.Time, int) ([]discovery.Site, error) {
	return f.due, nil
}

func (f *fakeSites) RecordSiteChecks(_ context.Context, checks []discovery.SiteCheck, _ time.Time) (int, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.checks = append(f.checks, checks...)
	n := 0
	for _, c := range checks {
		n += len(c.Boards)
	}
	return n, nil
}

type fakeList struct {
	name, release string
	err           error
	reads         int
}

func (l *fakeList) Name() string { return l.name }

func (l *fakeList) Release(context.Context) (string, error) { return l.release, l.err }

func (l *fakeList) Sites(context.Context, string) ([]discovery.Site, error) {
	l.reads++
	return []discovery.Site{{Domain: "muster.de"}, {Domain: "beispiel.at"}}, nil
}

type fakeSiteFinder map[string][]discovery.Board

func (f fakeSiteFinder) FindJobs(_ context.Context, s discovery.Site) ([]discovery.Board, error) {
	if s.Domain == "down.example" {
		return nil, errors.New("no answer")
	}
	return f[s.Domain], nil
}

func TestSiteDiscovery(t *testing.T) {
	ctx := context.Background()
	store := &fakeSites{releases: map[string]string{"old": "2023-12"},
		due: []discovery.Site{{Domain: "muster.de"}, {Domain: "leer.de"}, {Domain: "down.example"}}}
	fresh := &fakeList{name: "jobposting", release: "2024-12"}
	known := &fakeList{name: "old", release: "2023-12"}
	broken := &fakeList{name: "broken", err: errors.New("down")}
	finder := fakeSiteFinder{"muster.de": {{ATS: "personio", Slug: "muster"}}}
	st, err := discovery.NewSiteDiscovery(store, finder, fresh, known, broken).Run(ctx)
	if err != nil {
		t.Fatal(err)
	}
	want := discovery.SiteStats{Listed: 2, ListErrors: 1, Checked: 3, Found: 1, Added: 1, Errors: 1}
	if st != want {
		t.Errorf("stats = %+v, want %+v", st, want)
	}
	if fresh.reads != 1 || known.reads != 0 || store.releases["jobposting"] != "2024-12" {
		t.Errorf("reads %d/%d, releases %v", fresh.reads, known.reads, store.releases)
	}
	results := map[string]discovery.SiteResult{}
	for _, c := range store.checks {
		results[c.Domain] = c.Result
	}
	if results["muster.de"] != discovery.SiteFound || results["leer.de"] != discovery.SiteNone ||
		results["down.example"] != discovery.SiteError {
		t.Errorf("results = %v", results)
	}
	if discovery.SiteError.RecheckAfter() >= discovery.SiteNone.RecheckAfter() {
		t.Error("a site that did not answer waits as long as one without jobs")
	}
}

func TestSiteDiscoveryBudget(t *testing.T) {
	store := &fakeSites{releases: map[string]string{}, due: []discovery.Site{{Domain: "a.de"}, {Domain: "b.de"}}}
	now := time.Date(2026, 12, 3, 12, 0, 0, 0, time.UTC)
	st, err := discovery.NewSiteDiscovery(store, fakeSiteFinder{}).WithBudget(0).WithClock(func() time.Time { return now }).
		Run(context.Background())
	if err != nil || st.Checked != 0 || len(store.checks) != 0 {
		t.Fatalf("stats %+v, checks %v, %v", st, store.checks, err)
	}
}

func TestSiteDiscoveryCanceled(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	store := &fakeSites{releases: map[string]string{}, due: []discovery.Site{{Domain: "a.de"}}}
	if _, err := discovery.NewSiteDiscovery(store, fakeSiteFinder{}).Run(ctx); !errors.Is(err, context.Canceled) {
		t.Fatalf("err = %v", err)
	}
	if len(store.checks) != 0 {
		t.Errorf("recorded %v after cancel", store.checks)
	}
}
