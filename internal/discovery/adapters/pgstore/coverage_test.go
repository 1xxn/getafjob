package pgstore_test

import (
	"context"
	"slices"
	"testing"
	"time"

	"github.com/1xxn/getafjob/internal/discovery"
	"github.com/1xxn/getafjob/internal/discovery/adapters/pgstore"
	"github.com/1xxn/getafjob/internal/platform/db/dbtest"
)

// Jobs found elsewhere add up per outcome and channel, with the hosts behind the misses; older ones fall out of the
// window (#674).
func TestCoverage(t *testing.T) {
	pool := dbtest.AppPool(t)
	ctx := context.Background()
	st := pgstore.New(pool)
	now := time.Date(2026, 12, 3, 10, 0, 0, 0, time.UTC)
	for _, r := range []discovery.Sighting{
		{URL: "https://www.linkedin.com/jobs/view/1", Host: "www.linkedin.com", Channel: discovery.ChannelPortal, Outcome: discovery.OutcomeNew},
		{URL: "https://www.linkedin.com/jobs/view/2", Host: "www.linkedin.com", Channel: discovery.ChannelPortal, Outcome: discovery.OutcomeNew},
		{URL: "https://www.xing.com/jobs/3", Host: "www.xing.com", Channel: discovery.ChannelPortal, Outcome: discovery.OutcomeKnown},
		{URL: "https://muster.jobs.personio.de/job/4", Host: "muster.jobs.personio.de", Channel: discovery.ChannelATS, Outcome: discovery.OutcomeHidden},
		{URL: "https://www.muster-gmbh.de/karriere/5", Host: "www.muster-gmbh.de", Channel: discovery.ChannelCareers, Outcome: discovery.OutcomeUnreadable},
	} {
		r.At = now
		if err := st.RecordSighting(ctx, r); err != nil {
			t.Fatal(err)
		}
	}
	old := discovery.Sighting{URL: "https://www.stepstone.de/6", Host: "www.stepstone.de", Channel: discovery.ChannelPortal,
		Outcome: discovery.OutcomeNew, At: now.AddDate(0, 0, -100)}
	if err := st.RecordSighting(ctx, old); err != nil {
		t.Fatal(err)
	}

	c, err := st.Coverage(ctx, now.AddDate(0, 0, -90), 5)
	if err != nil {
		t.Fatal(err)
	}
	if c.Reports != 5 || c.Known != 1 || c.Hidden != 1 || c.New != 2 || c.Unreadable != 1 {
		t.Fatalf("coverage = %+v", c)
	}
	// Of four readable jobs the index held two, the list one.
	if c.Indexed() != 50 || c.Listed() != 25 {
		t.Errorf("indexed %d%%, listed %d%%", c.Indexed(), c.Listed())
	}
	var portal discovery.ChannelCoverage
	for _, ch := range c.Channels {
		if ch.Channel == discovery.ChannelPortal {
			portal = ch
		}
	}
	if portal.Reports != 3 || portal.Missed != 2 || !slices.Equal(portal.MissedHosts, []string{"www.linkedin.com"}) {
		t.Errorf("portal = %+v", portal)
	}
	if len(c.Channels) != 3 { // portal, ats, careers; channels without reports stay out
		t.Errorf("channels = %+v", c.Channels)
	}
}
