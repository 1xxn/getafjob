package profile

import (
	"slices"
	"strings"
)

// Ask is something the setup asks the user because forms do.
type Ask struct {
	Key     string   // fact key (work.notice_period), or settled, languages, skill_years, skills.*, story.*, documents.certificate
	Kind    string   // how to ask, one of the Ask constants
	Options []string // values to offer; for skill_years the skills without a time
	Forms   int      // how many of the 368 real forms that need no answer from the user would need one without it
}

// Kinds of asks.
const (
	AskText    = "text"
	AskNumber  = "number"
	AskDate    = "date"
	AskYesNo   = "yes_no"  // true or false
	AskConfirm = "confirm" // a statement to tick: the only option, or true
	AskChoice  = "choice"  // one of the options
	AskMulti   = "multi"   // any of the options
	AskYears   = "years"   // full years for each of the options
	AskStory   = "story"   // a draft of DraftStories to confirm or change
	AskFile    = "file"
)

// Practices are kinds of work many forms ask for and CVs seldom name. Those the user ticks become skills.
var Practices = []string{"REST APIs", "SQL", "Scrum", "Automated tests", "Code reviews", "Microservices", "On-call", "Mentoring", "Technical documentation", "Customer contact", "Startup", "B2B SaaS"}

type setupAsk struct {
	Ask
	given func(p Profile) bool // nil: the fact is not empty
}

// setupAsks in the order of how many forms need them, measured by TestAsks in internal/app.
var setupAsks = func() []setupAsk {
	ask := func(key, kind string, forms int, options ...string) setupAsk {
		return setupAsk{Ask: Ask{Key: key, Kind: kind, Options: options, Forms: forms}}
	}
	with := func(a setupAsk, given func(p Profile) bool) setupAsk { a.given = given; return a }
	statement := func(name string, forms int) setupAsk {
		values := StatementValues["statement."+name]
		kind := AskChoice
		if len(values) == 1 {
			kind = AskConfirm
		}
		return ask("statement."+name, kind, forms, values...)
	}
	story := func(topic string, forms int) setupAsk {
		return with(ask("story."+topic, AskStory, forms), func(p Profile) bool {
			return slices.ContainsFunc(p.Stories, func(s Story) bool { return s.Topic == topic })
		})
	}
	settled := func(p Profile) bool { return p.Settled }
	return []setupAsk{
		ask("personal.phone", AskText, 244),
		ask("work.salary_expectation", AskNumber, 136),
		ask("personal.city", AskText, 126),
		ask("personal.country", AskText, 109),
		ask("personal.linkedin", AskText, 58),
		with(ask("languages", AskText, 57), func(p Profile) bool { return len(p.Languages) > 0 }),
		ask("work.heard_from", AskText, 56),
		with(ask("work.work_countries", AskMulti, 50, "EU"), func(p Profile) bool { _, ok := p.Work.MayWork(); return ok }),
		ask("work.willing_to_relocate", AskYesNo, 47),
		// The next three free next to no form by themselves, but "what is not here I have not done" is only true with them.
		with(ask("skills.practices", AskMulti, 0, Practices...), settled),
		with(ask("skills.ai", AskMulti, 0, AITools...), settled),
		with(ask("skill_years", AskYears, 1), settled),
		with(ask("settled", AskConfirm, 35, "true"), settled),
		ask("personal.nationality", AskText, 24),
		ask("work.office_days", AskChoice, 23, "0", "1", "2", "3", "4", "5"),
		ask("work.notice_period", AskChoice, 22, "none", "2 weeks", "1 month", "2 months", "3 months", "6 months"),
		ask("personal.street", AskText, 22),
		story(StoryNext, 12),
		with(ask("documents.certificate", AskFile, 12), func(Profile) bool { return false }),
		statement("relatives", 9),
		ask("work.ai_use", AskChoice, 8, AIUses...),
		ask("personal.postal_code", AskText, 8),
		story(StoryProud, 6),
		ask("work.years_relevant", AskNumber, 5),
		statement("restrictions", 5), statement("recording", 5),
		story(StoryProblem, 4),
		statement("ties", 4), statement("checks", 4), statement("working_time", 4),
		ask("personal.website", AskText, 4),
		statement("side_jobs", 3),
		ask("personal.github", AskText, 3),
		ask("work.travel", AskChoice, 2, "0", "25", "50", "75", "100"),
		statement("contract", 2), statement("clearance", 2), statement("military", 2), statement("interview_rules", 2),
		statement("public_office", 1),
		ask("work.operating_system", AskChoice, 1, OperatingSystems...),
		ask("personal.birth_date", AskDate, 1),
		ask("work.years_total", AskNumber, 0),  // the positions tell
		ask("work.earliest_start", AskDate, 0), // the notice period tells
		ask("personal.salutation", AskChoice, 0, "mr", "ms"),
		story(StoryTeam, 0), story(StoryAI, 0),
	}
}()

// SetupAsks lists what a profile lacks and forms ask for, what most forms need first. What the user ticked and how long
// they have used it is asked until they confirm that the profile is complete.
func SetupAsks(p Profile) []Ask {
	var out []Ask
	for _, a := range setupAsks {
		if a.given != nil && a.given(p) {
			continue
		}
		if a.given == nil {
			if v, _, _ := p.Fact(a.Key); strings.TrimSpace(v) != "" {
				continue
			}
		}
		x := a.Ask
		switch {
		case strings.HasPrefix(x.Key, "skills."):
			x.Options = slices.DeleteFunc(slices.Clone(x.Options), p.hasSkill)
		case x.Kind == AskYears:
			x.Options = slices.DeleteFunc(slices.Clone(p.Skills), func(s string) bool { _, ok := p.SkillYears[s]; return ok })
		}
		if len(x.Options) == 0 && (x.Kind == AskYears || x.Kind == AskMulti) {
			continue
		}
		out = append(out, x)
	}
	return out
}

func (p *Profile) hasSkill(name string) bool {
	return slices.ContainsFunc(p.Skills, func(s string) bool { return strings.EqualFold(s, name) })
}
