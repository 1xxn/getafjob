package app

import (
	"os"
	"slices"
	"strings"
	"testing"

	"github.com/1xxn/getafjob/internal/profile"
)

// TestAsks counts how many of the real forms wait for the user when the setup leaves out one thing. The order of
// profile.SetupAsks comes from it. It takes minutes: run it with FORMS_ASKS=1 and -v after the rules have changed.
func TestAsks(t *testing.T) {
	if os.Getenv("FORMS_ASKS") == "" {
		t.Skip("FORMS_ASKS not set")
	}
	solvers, forms := testSolvers(), readForms(t)
	ready := func(who applicant) int {
		n := 0
		for _, f := range forms {
			if fit := who.fill(t, f, solvers).fit; fit.Misfit == "" && len(fit.Open) == 0 {
				n++
			}
		}
		return n
	}
	all := ready(setUp())
	for _, a := range profile.SetupAsks(profile.Profile{Skills: []string{"Go"}}) {
		who := setUp()
		without(&who, a.Key)
		t.Logf("%-28s %3d forms, %3d before", a.Key, all-ready(who), a.Forms)
	}
}

// without takes back what the user gave for one key.
func without(a *applicant, key string) {
	p := &a.Profile
	switch topic, isStory := strings.CutPrefix(key, "story."); {
	case isStory:
		p.Stories = slices.DeleteFunc(p.Stories, func(s profile.Story) bool { return s.Topic == topic })
	case key == "settled":
		p.Settled = false
	case key == "skill_years":
		p.SkillYears = nil
	case key == "skills.practices":
		p.Skills = slices.DeleteFunc(p.Skills, func(s string) bool { return slices.Contains(profile.Practices, s) })
	case key == "skills.ai":
		p.Skills = slices.DeleteFunc(p.Skills, func(s string) bool { return slices.Contains(profile.AITools, s) })
	case key == "languages":
		p.Languages = nil
	case key == "work.work_countries":
		p.Work.WorkCountries, p.Work.WorkAuthorizedEU = nil, profile.Unknown
	case key == "work.willing_to_relocate":
		p.Work.WillingToRelocate = profile.Unknown
	case key == "documents.certificate":
		a.docs = a.docs[:1]
	default:
		p.SetFact(key, "")
	}
}
