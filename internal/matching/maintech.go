package matching

import (
	"slices"
	"strings"

	"github.com/1xxn/getafjob/internal/platform/vocab"
)

// What a posting is mainly about: the technology its title names, or the language it is written in. Without it nothing
// else in the posting helps, however well the rest reads.

// languages are the programming languages a developer works in all day.
var languages = indexes("Go", "Rust", "Java", "Kotlin", "Scala", "Groovy", "Clojure", "Python", "JavaScript", "TypeScript", "C", "C++", "C#", "F#", ".NET",
	"PHP", "Ruby", "Swift", "Objective-C", "Dart", "Elixir", "Erlang", "Haskell", "OCaml", "R", "Julia", "MATLAB", "Perl", "Solidity", "COBOL", "Fortran", "VHDL")

// frontends are the frameworks a front end is written in.
var frontends = indexes("React", "Angular", "Vue", "Svelte")

// inTitle are the technologies that decide about a job when its title names them. Concepts such as machine learning or
// security are not among them: a profile rarely lists them although its owner knows them.
var inTitle = slices.Concat(languages, frontends, indexes("React Native", "Flutter", "Android", "iOS", "Node.js", "Spring", "Django", "Ruby on Rails", "Laravel",
	"Symfony", "PostgreSQL", "Oracle Database", "SQL Server", "MongoDB", "Elasticsearch", "Kafka", "Spark", "Databricks", "Snowflake", "Power BI", "Tableau",
	"Kubernetes", "OpenStack", "VMware", "AWS", "Azure", "GCP", "SAP", "Salesforce", "ServiceNow", "Embedded", "Blockchain", "Game development", "WordPress",
	"Shopify"))

// kin are technologies of which one stands for the other.
var kin = [][]int{indexes("C#", ".NET"), indexes("JavaScript", "TypeScript"), indexes("Swift", "Objective-C", "iOS")}

// builds are titles of people who write software, runs of those who keep it running: a language in their posting is one tool of
// many.
var (
	builds   = terms([]string{"engineer", "developer", "entwickl", "programmier", "softwareingenieur", "data scientist"})
	runs     = terms([]string{"devops", "reliability", "platform", "plattform", "infrastructure", "infrastruktur", "cloud", "network", "netzwerk", "support", "security", "system", "systems", "test", "qa", "quality", "sales", "solutions", "database", "datenbank", "sre", "it"})
	frontEnd = terms([]string{"frontend", "front end", "ui engineer", "ui developer", "web developer", "webentwickl"})
)

func indexes(names ...string) []int {
	out := make([]int, 0, len(names))
	for _, n := range names {
		i := slices.IndexFunc(skills, func(s vocab.Skill) bool { return s.Name == n })
		if i < 0 {
			panic("matching: unknown skill " + n)
		}
		out = append(out, i)
	}
	return out
}

// mainTech are the choices a posting gives for what it is mainly about: one of each set is enough.
func mainTech(title string, js jobSkills) (sets [][]int) {
	named := skillCounts(title)
	if s := among(inTitle, func(i int) bool { return named[i] > 0 }); len(s) > 0 {
		sets = append(sets, s)
	}
	asked := func(i int) bool { return js.named[i] && !js.preferred[i] }
	_, build := anyIn(builds, title)
	_, run := anyIn(runs, title)
	if build && !run {
		if s := among(languages, asked); len(s) > 0 {
			// Named again and again while the others come up once, a language is what the job is written in.
			most := slices.MaxFunc(s, func(a, b int) int { return int(js.counts[a]) - int(js.counts[b]) })
			if js.counts[most] >= 3 {
				s = slices.DeleteFunc(s, func(i int) bool { return js.counts[i]*3 <= js.counts[most] })
			}
			sets = append(sets, s)
		}
	}
	if _, ok := anyIn(frontEnd, title); ok {
		if s := among(frontends, asked); len(s) > 0 {
			sets = append(sets, s)
		}
	}
	return sets
}

func among(list []int, ok func(int) bool) []int {
	var out []int
	for _, i := range list {
		if ok(i) {
			out = append(out, i)
		}
	}
	return out
}

// lacksMain names what the posting is mainly about when the user confirmed that they have not worked with it. A
// technology of a title they look for counts as theirs.
func (m *Matcher) lacksMain(p *Prepared) string {
	if !m.settled {
		return ""
	}
	has := func(i int) bool {
		if slices.ContainsFunc(m.skills, func(s userSkill) bool { return s.idx == i }) || slices.Contains(m.wanted, i) {
			return true
		}
		for _, k := range kin {
			if slices.Contains(k, i) && slices.ContainsFunc(m.skills, func(s userSkill) bool { return slices.Contains(k, s.idx) }) {
				return true
			}
		}
		return false
	}
	for _, set := range p.main {
		if !slices.ContainsFunc(set, has) {
			names := make([]string, 0, 3)
			for _, i := range set[:min(len(set), 3)] {
				names = append(names, skills[i].Name)
			}
			return strings.Join(names, ", ")
		}
	}
	return ""
}

// wantedTech are the technologies the wanted titles name ("Go Developer").
func wantedTech(titles []string) []int {
	var out []int
	for i, n := range skillCounts(normalize(strings.Join(titles, "; "))) {
		if n > 0 {
			out = append(out, i)
		}
	}
	return out
}
