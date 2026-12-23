package profile

import (
	"encoding/json"
	"slices"
	"testing"
)

func TestNewTitles(t *testing.T) {
	if got := newTitles([]string{"DevOps Engineer", "SRE"}, []string{"devops engineer", "Platform Engineer"}); !slices.Equal(got, []string{"Platform Engineer"}) {
		t.Errorf("new titles = %v", got)
	}
}

// Profiles stored before a yes/no fact could be unanswered hold booleans; their false was never an answer.
func TestTriReadsOldProfiles(t *testing.T) {
	for in, want := range map[string]Work{
		`{"work_authorized_eu":true,"needs_sponsorship":false}`:    {WorkAuthorizedEU: Yes},
		`{"work_authorized_eu":"yes","needs_sponsorship":"no"}`:    {WorkAuthorizedEU: Yes, NeedsSponsorship: No},
		`{"willing_to_relocate":"maybe","needs_sponsorship":null}`: {},
	} {
		var w Work
		if err := json.Unmarshal([]byte(in), &w); err != nil {
			t.Fatalf("%s: %v", in, err)
		}
		if w.WorkAuthorizedEU != want.WorkAuthorizedEU || w.NeedsSponsorship != want.NeedsSponsorship || w.WillingToRelocate != want.WillingToRelocate {
			t.Errorf("%s = %+v", in, w)
		}
	}
}
