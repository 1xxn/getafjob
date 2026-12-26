package profile

import (
	"slices"
	"strings"
	"testing"
)

func draftsOf(p Profile, work []WorkExperience, edu []EducationStation, lang string) map[string]string {
	out := map[string]string{}
	for _, s := range DraftStories(p, []string{"Platform Engineer", "SRE"}, work, edu, lang) {
		out[s.Topic] = s.Text
	}
	return out
}

func TestDraftStories(t *testing.T) {
	p := Profile{Skills: []string{"Python", "Go", "Kubernetes", "Claude Code"}, Work: Work{AIUse: "daily"}, Certifications: []string{"CKA"}}
	work := []WorkExperience{
		{Company: "Muster IT AG", Title: "Entwickler", StartDate: "2018-10", EndDate: "2022-02", DescriptionBullets: []string{"Schnittstellen in Go entwickelt", "Reduced build times by 40 percent"}},
		{Company: "Beispiel GmbH", Title: "Platform Engineer", StartDate: "2022-03", IsCurrent: true, WorkplaceType: WorkplaceRemote,
			DescriptionBullets: []string{"Build payment services in Go on Kubernetes", "Lead a team of four engineers", "Office move"}},
	}
	for lang, want := range map[string]map[string]string{
		"en": {
			StoryNext:    "I work as Platform Engineer at Beispiel GmbH, among other things with Go and Kubernetes. I am looking for a position as Platform Engineer or SRE.",
			StoryProud:   "At Beispiel GmbH I build payment services in Go on Kubernetes.",
			StoryAI:      "I use Claude Code every day in my work.",
			StoryProblem: "At Muster IT AG I reduced build times by 40 percent.",
			StoryTeam:    "At Beispiel GmbH I lead a team of four engineers. I work remotely.",
			StoryLearn:   "My certificates: CKA.",
		},
		"de": {
			StoryNext:  "Ich arbeite als Platform Engineer bei der Beispiel GmbH, unter anderem mit Go und Kubernetes. Ich suche eine Stelle als Platform Engineer oder SRE.",
			StoryProud: "Ich habe Schnittstellen in Go entwickelt. Das war bei der Muster IT AG.",
			StoryAI:    "Ich nutze Claude Code jeden Tag bei der Arbeit.",
			StoryTeam:  "Ich arbeite remote.",
			StoryLearn: "Meine Zertifikate: CKA.",
		},
	} {
		got := draftsOf(p, work, nil, lang)
		for _, topic := range StoryTopics {
			if got[topic] != want[topic] {
				t.Errorf("%s %s = %q, want %q", lang, topic, got[topic], want[topic])
			}
		}
	}
	if got := DraftStories(Profile{}, nil, nil, nil, "en"); len(got) != 0 {
		t.Errorf("drafts out of nothing: %+v", got)
	}
}

// What nobody told is not said: no skills the position does not name, no use of AI tools at work, no feeling and no motive.
func TestDraftsStateFactsOnly(t *testing.T) {
	p := Profile{Skills: []string{"Rust", "ChatGPT"}}
	work := []WorkExperience{{Company: "Beispiel GmbH", Title: "Developer", StartDate: "2022-03", IsCurrent: true, WorkplaceType: WorkplaceOnsite, DescriptionBullets: []string{"Built a shop for 20 customers"}}}
	got := draftsOf(p, work, nil, "en")
	for topic, want := range map[string]string{StoryNext: "I work as Developer at Beispiel GmbH. I am looking for a position as Platform Engineer or SRE.",
		StoryProud: "At Beispiel GmbH I built a shop for 20 customers.", StoryAI: "My skills include ChatGPT.", StoryTeam: "I work in the office."} {
		if got[topic] != want {
			t.Errorf("%s = %q, want %q", topic, got[topic], want)
		}
	}
	if got := DraftStories(p, nil, work, nil, "en"); slices.ContainsFunc(got, func(s Story) bool { return s.Topic == StoryNext }) {
		t.Error("a wish nobody named")
	}
}

func TestStoriesValidate(t *testing.T) {
	ok := Profile{Settled: true, SkillYears: map[string]int{"Go": 4}, Work: Work{AIUse: "builder", OperatingSystem: "linux"},
		Stories: []Story{{StoryNext, "en", "I look for a new role."}, {StoryNext, "de", "Ich suche eine neue Stelle."}}}
	if errs := ok.Validate(); len(errs) != 0 {
		t.Errorf("valid profile refused: %+v", errs)
	}
	bad := Profile{SkillYears: map[string]int{"Go": -1}, Work: Work{AIUse: "always", OperatingSystem: "dos"},
		Stories: []Story{{"weather", "en", "x"}, {StoryAI, "fr", "x"}, {StoryAI, "en", " "}, {StoryTeam, "en", strings.Repeat("x", maxStory+1)}, {StoryTeam, "en", "again"}}}
	var fields []string
	for _, e := range bad.Validate() {
		fields = append(fields, e.Field)
	}
	for _, f := range []string{"skill_years", "ai_use", "operating_system", "stories"} {
		if !slices.Contains(fields, f) {
			t.Errorf("%s not refused: %v", f, fields)
		}
	}
	if n := len(slices.DeleteFunc(fields, func(f string) bool { return f != "stories" })); n != 5 {
		t.Errorf("%d story errors, want 5", n)
	}
	ok.SetStory(Story{StoryNext, "en", " New text. "})
	ok.SetStory(Story{StoryNext, "de", ""})
	if len(ok.Stories) != 1 || ok.Stories[0].Text != "New text." {
		t.Errorf("stories = %+v", ok.Stories)
	}
}
