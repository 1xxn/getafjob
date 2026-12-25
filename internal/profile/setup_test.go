package profile

import (
	"slices"
	"testing"
)

func TestSetupAsks(t *testing.T) {
	keys := func(p Profile) []string {
		var out []string
		for _, a := range SetupAsks(p) {
			if a.Kind == "" || (a.Kind == AskChoice || a.Kind == AskMulti || a.Kind == AskYears) && len(a.Options) == 0 {
				t.Errorf("%s cannot be asked: %+v", a.Key, a)
			}
			out = append(out, a.Key)
		}
		return out
	}
	p := Profile{Skills: []string{"Go", "sql"}, SkillYears: map[string]int{"Go": 4}}
	all := keys(p)
	if all[0] != "personal.phone" || !slices.Contains(all, "settled") || !slices.Contains(all, "statement.ties") {
		t.Errorf("asks = %v", all)
	}
	for key := range StatementValues {
		if !slices.Contains(all, key) {
			t.Errorf("%s is never asked", key)
		}
	}
	for _, a := range SetupAsks(p) {
		switch a.Key {
		case "skill_years":
			if !slices.Equal(a.Options, []string{"sql"}) {
				t.Errorf("years asked for %v", a.Options)
			}
		case "skills.practices":
			if slices.Contains(a.Options, "SQL") {
				t.Error("asks for a skill the profile has")
			}
		}
	}
	// What is given is not asked again.
	p.Personal.Phone, p.Work.SalaryExpectation, p.Work.WorkAuthorizedEU, p.Settled = "+49 30 23125000", "75000", Yes, true
	p.Languages, p.Stories = []Language{{Name: "German"}}, []Story{{StoryNext, "en", "I look for a new role."}}
	for _, k := range keys(p) {
		if slices.Contains([]string{"personal.phone", "work.salary_expectation", "work.work_countries", "languages", "settled", "skill_years", "skills.ai", "story.next"}, k) {
			t.Errorf("%s asked again", k)
		}
	}
}
