package preview

import (
	"github.com/1xxn/getafjob/internal/matching"
	"github.com/1xxn/getafjob/internal/profile"
)

// Criteria is what a profile and its wishes mean for matching. There is one way to it, so that a visitor sees the same
// jobs before signing up as after.
func Criteria(snap profile.Snapshot) matching.Criteria {
	pr, pf := snap.Preferences, snap.Profile
	c := matching.Criteria{Titles: pr.Titles, ExcludeTitles: pr.ExcludeTitles, ExcludeKinds: pr.NotKinds, Language: pr.Language, Settled: pf.Settled, Locations: pr.Locations,
		Remote: pr.Remote, RemoteRegions: snap.Regions(), Permit: snap.Permit(), Sponsored: pf.Work.NeedsSponsorship == profile.Yes, MinSalary: pr.MinSalary, Skills: pf.Skills,
		YearsTotal: pf.Work.YearsTotal}
	for _, l := range pf.Languages {
		c.Languages = append(c.Languages, matching.Language{Name: l.Name, Level: l.Level})
	}
	return c
}
