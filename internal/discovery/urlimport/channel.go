package urlimport

import (
	"strings"

	"github.com/1xxn/getafjob/internal/discovery"
	"github.com/1xxn/getafjob/internal/discovery/adapters/sources"
	"github.com/1xxn/getafjob/internal/platform/applymode"
)

// Hosts that decide the channel of a link (#674). They only label coverage reports: a wrong guess moves a miss to
// another row of the admin area, nothing else.
var (
	// publicBoards are the job boards of public agencies and public employers.
	publicBoards = []string{"arbeitsagentur.de", "ams.at", "job-room.ch", "interamt.de", "service.bund.de",
		"bund.de", "karriere.nrw", "stellen.bayern.de"}
	// portalsOnly are portals that applymode leaves out because applying there runs through the portals module.
	portalsOnly = []string{"linkedin.com", "indeed.com", "indeed.de", "de.indeed.com", "at.indeed.com",
		"ch.indeed.com", "glassdoor.ch", "glassdoor.at"}
	// otherSystems are applicant tracking systems getafjob cannot read yet (#678).
	otherSystems = []string{"dvinci-hr.com", "dvinci-easy.com", "rexx-recruitment.com", "rexx-systems.com",
		"onlyfy.jobs", "prescreen.io", "umantis.com", "b-ite.com", "b-ite.de", "concludis.de", "hr4you.org",
		"teamtailor.com", "coveto.de", "jobbase.io", "successfactors.com", "successfactors.eu", "jobs.sap.com",
		"bewerbung.dvinci.de", "talention.com", "jobylon.com", "breezy.hr", "bamboohr.com", "taleo.net",
		"icims.com", "jobvite.com", "pinpointhq.com", "homerun.co"}
)

// ChannelOf names the channel a job link belongs to.
func ChannelOf(rawURL string) discovery.Channel {
	host := applymode.Host(rawURL)
	switch {
	case hostIn(host, publicBoards):
		return discovery.ChannelPublic
	case applymode.IsPortal(host) || hostIn(host, portalsOnly):
		return discovery.ChannelPortal
	}
	if _, ok := sources.BoardFromURL(rawURL); ok {
		return discovery.ChannelATS
	}
	if hostIn(host, otherSystems) {
		return discovery.ChannelATSOther
	}
	return discovery.ChannelCareers
}

// hostIn reports whether host is one of list or below one of them.
func hostIn(host string, list []string) bool {
	host = strings.TrimSuffix(host, ".")
	for _, h := range list {
		if host == h || strings.HasSuffix(host, "."+h) {
			return true
		}
	}
	return false
}
