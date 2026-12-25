package profile

import (
	"cmp"
	"regexp"
	"slices"
	"strings"
	"unicode/utf8"

	"github.com/1xxn/getafjob/internal/platform/prose"
	"github.com/1xxn/getafjob/internal/platform/vocab"
)

// Story is a short text in the user's own words on something forms ask for in free text. Only what the user confirmed is
// stored; a draft is none.
type Story struct {
	Topic    string `json:"topic"`
	Language string `json:"language"` // en or de
	Text     string `json:"text"`
}

// Topics of a story.
const (
	StoryNext    = "next"    // what they look for next and why they change
	StoryProud   = "proud"   // a project they are proud of
	StoryAI      = "ai"      // how they use AI tools
	StoryTeam    = "team"    // how they work with others, also remote
	StoryProblem = "problem" // a hard problem or incident and how it was solved
	StoryLearn   = "learn"   // how they keep learning
)

// StoryTopics are the topics in the order forms ask for them.
var StoryTopics = []string{StoryNext, StoryProud, StoryAI, StoryProblem, StoryTeam, StoryLearn}

const maxStory = 1500

func (c *checker) stories(ss []Story) {
	type key struct{ topic, language string }
	seen := map[key]bool{}
	for _, s := range ss {
		c.text("stories", s.Text, maxStory)
		k := key{s.Topic, s.Language}
		if !slices.Contains(StoryTopics, s.Topic) || s.Language != prose.English && s.Language != prose.German || strings.TrimSpace(s.Text) == "" || seen[k] {
			c.add("stories", "profile.error.invalid")
		}
		seen[k] = true
	}
}

// SetStory keeps one story per topic and language; an empty text removes it.
func (p *Profile) SetStory(s Story) {
	p.Stories = slices.DeleteFunc(slices.Clone(p.Stories), func(o Story) bool { return o.Topic == s.Topic && o.Language == s.Language })
	if s.Text = strings.TrimSpace(s.Text); s.Text != "" && utf8.ValidString(s.Text) {
		p.Stories = append(p.Stories, s)
	}
}

// AITools are the assistants a skill may name.
var AITools = []string{"GitHub Copilot", "Claude Code", "Cursor", "ChatGPT", "Claude", "Codex", "Gemini", "Windsurf", "JetBrains AI"}

var (
	resultRx  = regexp.MustCompile(`\d+ ?(%|percent|prozent|x\b)`)
	madeRx    = regexp.MustCompile(`(?i)\b(built|build|launched|designed|design|created|introduced|migrated|rebuilt|developed|develop|entwickelt|gebaut|aufgebaut|konzipiert|eingeführt|migriert|aufbau|entwicklung|einführung)\b`)
	teamRx    = regexp.MustCompile(`(?i)\b(team\w*|mentor\w*|lead|led|leitung|leite\w*|geleitet|colleagues|stakeholders?|kolleg\w+|abstimmung|zusammenarbeit)\b`)
	trickyRx  = regexp.MustCompile(`(?i)\b(reduc\w+|cut|fix\w*|solv\w+|debug\w*|incidents?|outages?|failures?|failed|bottlenecks?|replac\w+|migrat\w+|reduzier\w*|gesenkt|behoben|behebung|störung\w*|ausfäll\w*|ausfall\w*|engpäss\w*|abgelöst|ablösung|migriert)\b`)
	workSpots = map[string][2]string{WorkplaceRemote: {"I work remotely", "Ich arbeite remote"}, WorkplaceHybrid: {"I work partly from home and partly in the office", "Ich arbeite teils von zu Hause und teils im Büro"},
		WorkplaceOnsite: {"I work in the office with my team", "Ich arbeite mit meinem Team im Büro"}}
)

// DraftStories drafts the stories from the CV in a language, for the user to confirm or change. Every sentence rests on
// a station, a skill or a certificate; a topic the CV says nothing about has no draft, and neither has one whose lines are
// written in the other language.
func DraftStories(p Profile, work []WorkExperience, edu []EducationStation, lang string) []Story {
	d := drafter{p: p, work: slices.Clone(work), de: lang == prose.German, lang: lang}
	slices.SortStableFunc(d.work, func(a, b WorkExperience) int { // the present position first, then by its start
		if a.IsCurrent != b.IsCurrent {
			return map[bool]int{true: -1, false: 1}[a.IsCurrent]
		}
		return cmp.Compare(b.StartDate, a.StartDate)
	})
	var out []Story
	for _, x := range []struct{ topic, text string }{{StoryNext, d.next()}, {StoryProud, d.proud()}, {StoryAI, d.ai()}, {StoryProblem, d.problem()}, {StoryTeam, d.team()}, {StoryLearn, d.learn(edu)}} {
		if x.text != "" {
			out = append(out, Story{Topic: x.topic, Language: lang, Text: x.text})
		}
	}
	return out
}

type drafter struct {
	p    Profile
	work []WorkExperience
	lang string
	de   bool
}

func (d drafter) say(en, de string) string {
	if d.de {
		return de
	}
	return en
}

// main are up to three skills the last position names, else the first of the profile.
func (d drafter) main() []string {
	var named []string
	text := " " + strings.TrimSpace(vocab.Normalize(d.work[0].Title+" "+strings.Join(d.work[0].DescriptionBullets, " "))) + " "
	for _, s := range d.p.Skills {
		if w := strings.TrimSpace(vocab.Normalize(s)); w != "" && strings.Contains(text, " "+w+" ") {
			named = append(named, s)
		}
	}
	if len(named) == 0 {
		named = d.p.Skills
	}
	return named[:min(3, len(named))]
}

func (d drafter) next() string {
	if len(d.work) == 0 || d.work[0].Title == "" || d.work[0].Company == "" {
		return ""
	}
	w := d.work[0]
	text := d.say("I work as "+w.Title+" at "+w.Company, "Ich arbeite als "+w.Title+" "+prose.Bei(w.Company))
	if !w.IsCurrent {
		text = d.say("I last worked as "+w.Title+" at "+w.Company, "Zuletzt war ich "+w.Title+" "+prose.Bei(w.Company))
	}
	if skills := d.main(); len(skills) > 0 {
		text += d.say(", mostly with ", ", vor allem mit ") + prose.List(skills, d.lang)
	}
	return text + d.say(". I am looking for a role where I can use this experience on a new product.", ". Ich suche eine Stelle, in der ich diese Erfahrung in ein neues Produkt einbringen kann.")
}

// line is a line of the CV with its position.
type line struct {
	text string
	at   WorkExperience
	n    int // how recent the position is, 0 the last one
}

// lines are the lines in the language of the draft that pass.
func (d drafter) lines(rx *regexp.Regexp) []line {
	var out []line
	for i, w := range d.work {
		for _, b := range w.DescriptionBullets {
			if l := prose.Language(b); rx.MatchString(b) && (l == d.lang || l == "") && w.Company != "" {
				out = append(out, line{b, w, i})
			}
		}
	}
	return out
}

func (d drafter) duty(l line) string {
	return prose.Duty(l.text, l.at.Company, d.lang, l.at.IsCurrent)
}

// proud takes the line with a result in numbers and the most technologies, the more recent one first.
func (d drafter) proud() string {
	ls := d.lines(madeRx)
	if len(ls) == 0 {
		return ""
	}
	score := func(l line) int {
		n := len(vocab.KnownSkills(l.text)) - l.n
		if resultRx.MatchString(l.text) {
			n += 2
		}
		return n
	}
	best := slices.MaxFunc(ls, func(a, b line) int { return score(a) - score(b) })
	return d.duty(best) + d.say(" This is the work I am most proud of.", " Darauf bin ich am meisten stolz.")
}

func (d drafter) problem() string {
	ls := d.lines(trickyRx)
	if len(ls) == 0 {
		return ""
	}
	return d.duty(ls[0])
}

func (d drafter) team() string {
	var out []string
	for _, l := range d.lines(teamRx) {
		if out = append(out, d.duty(l)); len(out) == 2 {
			break
		}
	}
	if len(d.work) > 0 && d.work[0].IsCurrent {
		if s, ok := workSpots[d.work[0].WorkplaceType]; ok {
			out = append(out, d.say(s[0], s[1])+".")
		}
	}
	return strings.Join(out, " ")
}

func (d drafter) ai() string {
	var tools []string
	for _, s := range d.p.Skills {
		if slices.ContainsFunc(AITools, func(t string) bool { return strings.EqualFold(t, strings.TrimSpace(s)) }) {
			tools = append(tools, s)
		}
	}
	use := d.p.Work.AIUse
	if use == "none" {
		return d.say("I do not use AI tools in my work at the moment.", "Ich nutze zurzeit keine KI-Werkzeuge bei der Arbeit.")
	}
	if len(tools) == 0 {
		return ""
	}
	names := prose.List(tools, d.lang)
	switch use {
	case "sometimes":
		return d.say("I use "+names+" now and then in my work.", "Ich nutze "+names+" gelegentlich bei der Arbeit.")
	case "daily":
		return d.say("I use "+names+" every day in my work.", "Ich nutze "+names+" jeden Tag bei der Arbeit.")
	case "builder":
		return d.say("I use "+names+" every day in my work and build my own automations with AI tools.", "Ich nutze "+names+" jeden Tag bei der Arbeit und baue eigene Automatisierungen mit KI-Werkzeugen.")
	}
	return d.say("I use "+names+" in my work.", "Ich nutze "+names+" bei der Arbeit.")
}

func (d drafter) learn(edu []EducationStation) string {
	var out []string
	if cs := d.p.Certifications; len(cs) > 0 {
		out = append(out, d.say("I keep learning by working towards certificates: ", "Ich bilde mich mit Zertifikaten weiter: ")+prose.List(cs[:min(3, len(cs))], d.lang)+".")
	}
	for _, e := range edu {
		if e.IsCurrent && e.Institution != "" {
			en, de := strings.TrimSpace(e.Degree+" "+e.FieldOfStudy), cmp.Or(e.FieldOfStudy, e.Degree)
			if e.Degree != "" && e.FieldOfStudy != "" {
				de += " (" + e.Degree + ")"
			}
			out = append(out, d.say("I am studying "+en+" at "+e.Institution+".", strings.Join(strings.Fields("Ich studiere "+de+" "+prose.An(e.Institution)), " ")+"."))
			break
		}
	}
	return strings.Join(out, " ")
}
