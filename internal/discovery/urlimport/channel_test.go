package urlimport

import (
	"testing"

	"github.com/1xxn/getafjob/internal/discovery"
)

// Every link of a job found elsewhere names the channel that should have found it (#674).
func TestChannelOf(t *testing.T) {
	for url, want := range map[string]discovery.Channel{
		"https://www.linkedin.com/jobs/view/4012345678":                     discovery.ChannelPortal,
		"https://de.indeed.com/viewjob?jk=abc":                              discovery.ChannelPortal,
		"https://www.stepstone.de/stellenangebote--Platform-Engineer-123":   discovery.ChannelPortal,
		"https://www.xing.com/jobs/berlin-platform-engineer-123":            discovery.ChannelPortal,
		"https://www.arbeitsagentur.de/jobsuche/jobdetail/10000-123-S":      discovery.ChannelPublic,
		"https://www.service.bund.de/IMPORTE/Stellenangebote/123.html":      discovery.ChannelPublic,
		"https://muster-gmbh.jobs.personio.de/job/123456":                   discovery.ChannelATS,
		"https://jobs.lever.co/muster/0b6c1c3e-1111-2222-3333-444455556666": discovery.ChannelATS,
		"https://boards.greenhouse.io/muster/jobs/4123456":                  discovery.ChannelATS,
		"https://muster.rexx-recruitment.com/stellenangebote.html":          discovery.ChannelATSOther,
		"https://muster.onlyfy.jobs/job/abc123":                             discovery.ChannelATS,
		"https://muster.hr4you.org/job/view/123/backend":                    discovery.ChannelATSOther,
		"https://www.muster-gmbh.de/karriere/platform-engineer":             discovery.ChannelCareers,
	} {
		if got := ChannelOf(url); got != want {
			t.Errorf("ChannelOf(%s) = %s, want %s", url, got, want)
		}
	}
}
