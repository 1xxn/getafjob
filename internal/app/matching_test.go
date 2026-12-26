package app

import (
	"slices"
	"testing"
	"time"

	"github.com/1xxn/getafjob/internal/preview"

	"github.com/google/uuid"

	"github.com/1xxn/getafjob/internal/matching"
	"github.com/1xxn/getafjob/internal/profile"
)

func TestUnion(t *testing.T) {
	lists := [][]string{{"Go Developer", "SRE", "Platform Engineer"}, {"go developer", " Data Engineer "}, nil}
	if got := union(lists, 10); !slices.Equal(got, []string{"Go Developer", "SRE", "Data Engineer", "Platform Engineer"}) {
		t.Fatalf("union = %q", got)
	}
	if got := union(lists, 2); !slices.Equal(got, []string{"Go Developer", "SRE"}) {
		t.Fatalf("limited = %q", got)
	}
	if got := union(nil, 5); got != nil {
		t.Fatalf("empty = %q", got)
	}
}

func TestMatchArgsUniqueOnlyForAll(t *testing.T) {
	if !(MatchArgs{}).InsertOpts().UniqueOpts.ByArgs {
		t.Error("run over all users is not unique")
	}
	if (MatchArgs{UserID: uuid.New()}).InsertOpts().UniqueOpts.ByState != nil {
		t.Error("per-user runs are merged")
	}
}

// The case of the audit: an address in Hamburg without a country and a permit for the EU. A remote job in the USA is no
// match, so the agent never plans, prepares or shows it; one that does not say where is not sure.
func TestNoJobOutsideThePermit(t *testing.T) {
	snap := profile.Snapshot{Profile: profile.Profile{Skills: []string{"Go"}, Personal: profile.Personal{City: "Hamburg", PostalCode: "20095"},
		Work: profile.Work{WorkCountries: []string{"EU"}, YearsTotal: "7"}}, Preferences: profile.Preferences{Titles: []string{"Senior Backend Engineer"}, Locations: []string{"Hamburg"}, Remote: true}}
	m := matching.NewMatcher(preview.Criteria(snap), nil)
	for loc, want := range map[string]matching.Decision{"Remote - USA": matching.Skip, "Remote - Germany": matching.Match, "Remote": matching.Maybe} {
		if r := m.Evaluate(matching.Job{Title: "Senior Backend Engineer", Location: loc, Workplace: "remote", Description: "Go"}, time.Now()); r.Decision != want {
			t.Errorf("%s: %s %+v, want %s", loc, r.Decision, r.Reasons, want)
		}
	}
}
