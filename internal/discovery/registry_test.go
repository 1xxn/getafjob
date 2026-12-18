package discovery_test

import (
	"testing"
	"time"

	"github.com/1xxn/getafjob/internal/discovery"
)

func TestRegistryNext(t *testing.T) {
	at := time.Date(2026, 12, 3, 12, 0, 0, 0, time.UTC)
	in := func(d time.Duration) *time.Time { x := at.Add(d); return &x }
	type entry = discovery.RegistryEntry
	cases := []struct {
		name string
		from entry
		o    discovery.SourceOutcome
		want entry
	}{
		{"new board with IT jobs", entry{State: discovery.ITUnknown}, discovery.SourceOutcome{ITJobs: 4},
			entry{State: discovery.ITListed, ITJobs: 4}},
		{"no IT job: weekly", entry{State: discovery.ITListed, ITJobs: 2}, discovery.SourceOutcome{},
			entry{State: discovery.ITNone, NextCheck: in(discovery.NoITRecheck)}},
		{"pending jobs: next crawl", entry{State: discovery.ITUnknown}, discovery.SourceOutcome{Pending: true},
			entry{State: discovery.ITUnknown, Failures: 1}},
		{"pending again: next crawl", entry{State: discovery.ITNone, Failures: 1}, discovery.SourceOutcome{Pending: true},
			entry{State: discovery.ITNone, Failures: 2}},
		{"pending three times: a day later", entry{State: discovery.ITUnknown, Failures: 2},
			discovery.SourceOutcome{Pending: true},
			entry{State: discovery.ITUnknown, Failures: 3, NextCheck: in(discovery.FailedRecheck)}},
		{"judged after pending", entry{State: discovery.ITUnknown, Failures: 3}, discovery.SourceOutcome{},
			entry{State: discovery.ITNone, NextCheck: in(discovery.NoITRecheck)}},
		{"unchanged none board", entry{State: discovery.ITNone}, discovery.SourceOutcome{NotModified: true},
			entry{State: discovery.ITNone, NextCheck: in(discovery.NoITRecheck)}},
		{"unchanged IT board", entry{State: discovery.ITListed, ITJobs: 3, Failures: 1}, discovery.SourceOutcome{NotModified: true},
			entry{State: discovery.ITListed, ITJobs: 3}},
		{"IT board fails: stays", entry{State: discovery.ITListed, ITJobs: 3}, discovery.SourceOutcome{Error: "timeout"},
			entry{State: discovery.ITListed, ITJobs: 3, Failures: 1}},
		{"other board fails: a day later", entry{State: discovery.ITNone}, discovery.SourceOutcome{Error: "http_503"},
			entry{State: discovery.ITNone, Failures: 1, NextCheck: in(discovery.FailedRecheck)}},
		{"not found twice: not yet gone", entry{State: discovery.ITListed, Failures: 1}, discovery.SourceOutcome{Error: "http_404"},
			entry{State: discovery.ITListed, Failures: 2}},
		{"not found three times: gone", entry{State: discovery.ITListed, Failures: 2, ITJobs: 5}, discovery.SourceOutcome{Error: "http_410"},
			entry{State: discovery.ITGone, Failures: 3, NextCheck: in(discovery.GoneRecheck)}},
		{"never read, not found: gone at once", entry{State: discovery.ITUnknown}, discovery.SourceOutcome{Error: "http_404"},
			entry{State: discovery.ITGone, Failures: 1, NextCheck: in(discovery.GoneRecheck)}},
		{"never read, other error: a day later", entry{State: discovery.ITUnknown}, discovery.SourceOutcome{Error: "http_429"},
			entry{State: discovery.ITUnknown, Failures: 1, NextCheck: in(discovery.FailedRecheck)}},
		{"gone board back", entry{State: discovery.ITGone, Failures: 3}, discovery.SourceOutcome{ITJobs: 1},
			entry{State: discovery.ITListed, ITJobs: 1}},
		// #802: a board not read for want of a turn did not fail; bot checks get a few tries soon.
		{"never read, site busy: soon again", entry{State: discovery.ITUnknown, Failures: 1}, discovery.SourceOutcome{Error: discovery.SiteBusy},
			entry{State: discovery.ITUnknown, Failures: 1, NextCheck: in(discovery.DeferRecheck)}},
		{"none board, site paused: soon again", entry{State: discovery.ITNone}, discovery.SourceOutcome{Error: discovery.SitePaused},
			entry{State: discovery.ITNone, NextCheck: in(discovery.DeferRecheck)}},
		{"IT board, site paused: stays, no failure", entry{State: discovery.ITListed, ITJobs: 2}, discovery.SourceOutcome{Error: discovery.SitePaused},
			entry{State: discovery.ITListed, ITJobs: 2}},
		{"first bot check: soon again", entry{State: discovery.ITUnknown}, discovery.SourceOutcome{Error: discovery.BotCheck},
			entry{State: discovery.ITUnknown, Failures: 1, NextCheck: in(discovery.DeferRecheck)}},
		{"third bot check: a day later", entry{State: discovery.ITUnknown, Failures: 2}, discovery.SourceOutcome{Error: discovery.BotCheck},
			entry{State: discovery.ITUnknown, Failures: 3, NextCheck: in(discovery.FailedRecheck)}},
	}
	for _, c := range cases {
		got := c.from.Next(c.o, at)
		same := got.State == c.want.State && got.Failures == c.want.Failures && got.ITJobs == c.want.ITJobs &&
			(got.NextCheck == nil) == (c.want.NextCheck == nil) &&
			(got.NextCheck == nil || got.NextCheck.Equal(*c.want.NextCheck))
		if !same {
			t.Errorf("%s: got %+v (next %v), want %+v (next %v)", c.name, got, got.NextCheck, c.want, c.want.NextCheck)
		}
	}
}

func TestITOnly(t *testing.T) {
	for src, want := range map[string]bool{"greenhouse:acme": true, "google": true, "sitemap:acme": true,
		"linkedin": false, "arbeitnow": false, "portal:stepstone": false, "import:example.org": false} {
		if discovery.ITOnly(src) != want {
			t.Errorf("ITOnly(%q) = %v", src, !want)
		}
	}
}
