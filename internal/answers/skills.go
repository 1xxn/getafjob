package answers

import (
	"regexp"
	"slices"
	"strings"

	"github.com/1xxn/getafjob/internal/platform/vocab"
)

// skill is a skill of the profile with the key it is compared by.
type skill struct{ name, key string }

// sameTech are spellings of the same technology. Related ones (Vue and Nuxt, MySQL and MariaDB) are not the same:
// saying yes to one because of the other would be a lie.
var sameTech = func() map[string]string {
	out := map[string]string{}
	for _, l := range []string{"go|golang", "javascript|js|java script|ecmascript", "typescript|ts|type script", "kubernetes|k8s", "postgresql|postgres|postgre sql",
		"gcp|google cloud|google cloud platform|google cloud platform gcp", "aws|amazon web services|amazon web services aws|aws cloud", "azure|microsoft azure|ms azure|azure cloud", "nodejs|node|node js",
		"react|reactjs|react js", "vue|vuejs|vue js", "nextjs|next js", "angular|angularjs 2", "sql server|mssql|ms sql|microsoft sql server|ms sql server",
		"dotnet|dotnet core|asp net|net core|dotnet dotnet core", "csharp|c sharp", "cpp|c plus plus", "ci cd|cicd|continuous integration|ci cd pipelines|cicd pipelines", "rest|rest api|rest apis|restful apis|rest http apis",
		"machine learning|ml|maschinelles lernen", "llm|llms|large language models", "docker|docker container|containers docker or similar", "terraform|terraform what we use", "spring boot|springboot", "elasticsearch|elastic search",
		"infrastructure as code|iac|infrastructure as code iac", "power bi|powerbi|microsoft power bi", "github actions|gh actions", "gitlab ci|gitlab ci cd|gitlab cicd", "active directory|ad", "microsoft fabric|ms fabric",
		"apache kafka|kafka", "apache airflow|airflow", "apache spark|spark", "bash|bash scripting", "html|html5", "css|css3", "ruby on rails|rails", "objective c|objc", "react native|reactnative", "scrum|scrum master"} {
		f := strings.Split(l, "|")
		for _, n := range f {
			out[n] = f[0]
		}
	}
	return out
}()

// kindsOf are kinds of tools with the ones that belong to them: who uses Docker uses containers. The other way round
// it would be a guess.
var kindsOf = func() map[string][]string {
	out := map[string][]string{}
	for _, l := range []string{
		"infrastructure as code,infrastructure as code tools:terraform|opentofu|pulumi|cloudformation|aws cloudformation|bicep|crossplane|ansible",
		"containers,container,containerization,containerisation,container technologies,containerized applications:docker|podman|kubernetes|containerd",
		"container orchestration,orchestration:kubernetes|openshift|nomad|docker swarm", "version control,version control systems,source control:git|svn|mercurial",
		"cloud,cloud platforms,cloud platform,public cloud,cloud services,cloud infrastructure,cloud technologies,cloud providers:aws|azure|gcp",
		"relational databases,sql databases,relational database,rdbms:postgresql|mysql|mariadb|sql server|oracle", "nosql,nosql databases:mongodb|redis|cassandra|dynamodb|couchbase",
		"ci cd,ci cd pipelines,ci cd tools:gitlab ci|github actions|jenkins|circleci|azure devops|argocd|teamcity", "frontend frameworks,javascript frameworks,js frameworks:react|vue|angular|svelte",
		"scripting languages,scripting language,scripting:python|bash|powershell|perl", "message brokers,message queues:apache kafka|rabbitmq|nats|activemq", "monitoring tools,observability tools:prometheus|grafana|datadog|new relic|dynatrace",
	} {
		names, tools, _ := strings.Cut(l, ":")
		for n := range strings.SplitSeq(names, ",") {
			out[n] = strings.Split(tools, "|")
		}
	}
	return out
}()

// techKey folds the spellings of a technology.
func techKey(s string) string {
	w := words(s)
	if k, ok := sameTech[w]; ok {
		return k
	}
	return w
}

// knows returns the skill of the profile that is this technology, or one that belongs to the kind of tools it names.
func (p *person) knows(key string) (skill, bool) {
	for _, s := range p.skills {
		if s.key == key {
			return s, true
		}
	}
	for _, tool := range kindsOf[key] {
		for _, s := range p.skills {
			if s.key == techKey(tool) {
				return s, true
			}
		}
	}
	return skill{}, false
}

// usedAt returns the positions whose title or description names the technology.
func (p *person) usedAt(key string) []stint {
	var out []stint
	for _, s := range p.work {
		if textNames(s.text, key) || slices.ContainsFunc(kindsOf[key], func(tool string) bool { return textNames(s.text, techKey(tool)) }) {
			out = append(out, s)
		}
	}
	return out
}

func textNames(text, key string) bool {
	padded := " " + text + " "
	if strings.Contains(padded, " "+key+" ") && key != "go" && len(key) > 1 {
		return true
	}
	for alias, k := range sameTech {
		if k == key && alias != "go" && alias != "ad" && alias != "node" && len(alias) > 2 && strings.Contains(padded, " "+alias+" ") {
			return true
		}
	}
	return key == "go" && has(padded, ` (in|with|mit|and|und|using) go | go (services?|backend|microservices?|developer|entwickler|engineer) `)
}

var (
	askSkillRx = regexp.MustCompile(`^((do|did|have|are) you( got)?|(would|could|can) you (be able to )?(interview|code|program|develop|work) (in|with)|hast du|haben sie|verfuegst du|verfuegen sie|besitzt du|kennst du|kennen sie)\b.*\b(aus|experience|experienced|worked|used|use|know|familiar\w*|knowledge|\w*erfahrung\w*|kenntnisse|gearbeitet|vertraut|eingesetzt|interview|code|program|develop)\b`)
	// skillFiller are words around a technology that change nothing about the question.
	skillFiller = wordSet(`do did you have are any the a an of in with on at by to for ever before your prior previous previously currently already working work worked used using use experience experiences experienced
		familiar familiarity knowledge know practical some hast haben du sie verfuegst verfuegen besitzt kennst ueber mit in erfahrung erfahrungen kenntnisse praktische dich sich aus bereits schon gearbeitet vertraut eingesetzt im umgang hands got would could can be able interview code program develop running operating deploying building developing maintaining public environment environments setting settings systems comparable equivalent other another required optional either both
		experience?`)
	// strongFiller ask for more than knowing it: a position has to name it.
	strongFiller = wordSet(`professional professionally production commercial commercially proven hands-on berufserfahrung beruflich berufliche professionelle`)
	joinRx       = regexp.MustCompile(`^(and|or|und|oder|as|well|sowie|e|g|eg|etc|such|like|similar|z|b)$`)
)

func wordSet(s string) map[string]bool {
	out := map[string]bool{}
	for w := range strings.FieldsSeq(s) {
		out[w] = true
	}
	return out
}

// subject is what is left of a question about experience.
type subject struct {
	known  []string // technologies of the profile
	others []string // technologies it does not name
	rest   []string // words that are neither
	any    bool     // "Docker or Podman": one is enough
	strong bool     // "professional experience"
}

const maxTechWords = 5

func (p *person) subjectOf(text string, filler map[string]bool) subject {
	var out subject
	ws := strings.Fields(strings.ReplaceAll(text, "hands on", " "))
	for i := 0; i < len(ws); {
		found := false
		for n := min(maxTechWords, len(ws)-i); n > 0; n-- {
			key := techKey(strings.Join(ws[i:i+n], " "))
			if _, ok := p.knows(key); ok && (n > 1 || !filler[ws[i]] && !strongFiller[ws[i]]) {
				out.known = append(out.known, key)
				i, found = i+n, true
				break
			}
			if _, ok := sameTech[key]; (ok || isTech(key)) && (n > 1 || !filler[ws[i]]) {
				out.others = append(out.others, key)
				i, found = i+n, true
				break
			}
		}
		if found {
			continue
		}
		w := ws[i]
		i++
		switch {
		case strongFiller[w]:
			out.strong = true
		case joinRx.MatchString(w):
			if w == "or" || w == "oder" || w == "like" || w == "such" || w == "similar" {
				out.any = true
			}
		case !filler[w]:
			out.rest = append(out.rest, w)
		}
	}
	return out
}

// techs are the names and spellings of the shared skill dictionary.
var techs = func() map[string]bool {
	out := map[string]bool{}
	for _, s := range vocab.Skills {
		out[words(s.Name)] = true
		for _, a := range s.Aliases {
			out[a] = true
		}
	}
	return out
}()

// isTech reports whether a key is exactly one entry of the shared skill dictionary.
func isTech(key string) bool { return techs[key] }

var (
	yearsRx      = regexp.MustCompile(`\b(how many years|years of .{0,60}\bexperience|years .{0,40}experience|wie viele jahre|jahre\w* .{0,30}erfahrung|(berufs|arbeits)erfahrung in jahren|arbeitserfahrung in jahren|number of .{0,30}experience|how much .{0,30}experience|years have you|years (worked|working)|how long have you (been )?work(ed|ing)|years in \w+|(overall|total|number of) years)\b`)
	yearsFloorRx = regexp.MustCompile(`\b(at least|minimum( of)?|min|mindestens|more than|mehr als|over|have|with)? ?(\d{1,2}|one|two|three|four|five|six|seven|eight|nine|ten|zwei|drei|vier|fuenf) ?(or more )?(plus )?(years|jahre\w*)\b`)
	yearsFiller  = wordSet(`how many much years year yrs of do you have work working worked professional professionally commercial full time fulltime experience experiences total overall in with as a an at the using use used on hands your what is are number
		wie viele jahre jahren jahr berufserfahrung arbeitserfahrung erfahrung hast du haben sie bringst mit im in der als gesamt insgesamt deine ihre dein ihr did been for this field role similar or and to performing relevant relevante relevanter gearbeitet industry sector job career practical long been experience? required optional
		least minimum min mindestens more than over one two three four five six seven eight nine ten 1 2 3 4 5 6 7 8 9 10 12 15 or bereits running workloads building maintaining operating developing tools using production actively environment environments setting settings systems`)
	relevantRx = regexp.MustCompile(`\b(relevant\w*|similar role|this role|this field|in this position|vergleichbare\w*|einschlaegig\w*)\b`)
)

// roleFields are fields of work with the words in a job title that place it there.
var roleFields = []struct{ ask, title *regexp.Regexp }{
	{regexp.MustCompile(`^(software|application) (engineering|development|engineer|developer|entwicklung)$|^softwareentwick\w+$|^as software (engineer|developer)$`), regexp.MustCompile(`\b(software|application|backend|frontend|full ?stack|web) ?(engineer|developer|entwickler\w*|architect|architekt\w*)\b|\bsoftwareentwickler\w*\b|\bprogrammierer\w*\b`)},
	{regexp.MustCompile(`^(software|tech|technology|it)( industry| sector)?$`), regexp.MustCompile(`\b(software|application|backend|frontend|full ?stack|web|devops|data|cloud|platform|it|systems?|site reliability|test|qa) ?(\w+ )?(engineer|developer|entwickler\w*|architect|architekt\w*|administrator|analyst|scientist|consultant)\b|\bsoftwareentwickler\w*\b|\bprogrammierer\w*\b`)},
	{regexp.MustCompile(`^full stack (software )?(engineer|developer|development|engineering)$`), regexp.MustCompile(`\bfull ?stack\b`)},
	{regexp.MustCompile(`^(devops|devops engineering|devops engineer|sre|site reliability engineering( sre)?|platform engineering|infrastructure engineering)$`), regexp.MustCompile(`\b(devops|sre|site reliability|platform engineer\w*|infrastructure engineer\w*)\b`)},
	{regexp.MustCompile(`^data (engineering|engineer)$`), regexp.MustCompile(`\bdata engineer\w*\b|\bdateningenieur\w*\b`)},
	{regexp.MustCompile(`^(product management|product manager|product)$`), regexp.MustCompile(`\bprodu[ck]t ?(manager\w*|owner|management)\b`)},
	{regexp.MustCompile(`^(it support|support)$`), regexp.MustCompile(`\b(it support\w*|help ?desk|service ?desk|systembetreuer\w*)\b`)},
	{regexp.MustCompile(`^(system administration|systemadministration|system administrator)$`), regexp.MustCompile(`\b(system ?administrat\w*|sysadmin)\b`)},
	{regexp.MustCompile(`^(cyber ?security|information security|it security|cybersecurity information security|security engineering)$`), regexp.MustCompile(`\b(security|cyber\w*|informationssicherheit)\b`)},
	{regexp.MustCompile(`^(frontend|front end)( development| engineering)?$`), regexp.MustCompile(`\bfront ?end\b`)},
	{regexp.MustCompile(`^(backend|back end)( development| engineering)?$`), regexp.MustCompile(`\bback ?end\b`)},
}

// yearsWith is the time in positions that name the subject. sure is false when it may be more than that.
func (p *person) yearsIn(s subject, text string) (n float64, basis string, ok bool) {
	switch {
	case len(s.others) > 0 || len(s.known) > 0 && len(s.rest) > 0:
		return 0, "", false
	case len(s.known) > 1: // "React and TypeScript": positions that name them all, or any after an "or"
		n, ok = p.years(false, func(w stint) bool {
			named := 0
			for _, key := range s.known {
				if textNames(w.text, key) {
					named++
				}
			}
			return named == len(s.known) || s.any && named > 0
		})
		basis = "work"
		for _, key := range s.known {
			sk, _ := p.knows(key)
			basis += ";skill:" + sk.name
		}
		return n, basis, ok
	case len(s.known) == 1:
		key := s.known[0]
		n, ok = p.years(false, func(w stint) bool {
			return textNames(w.text, key) || slices.ContainsFunc(kindsOf[key], func(tool string) bool { return textNames(w.text, techKey(tool)) })
		})
		sk, _ := p.knows(key)
		return n, "skill:" + sk.name + ";work", ok
	case len(s.rest) > 0:
		rest := strings.Join(s.rest, " ")
		for _, f := range roleFields {
			if f.ask.MatchString(rest) {
				n, ok = p.years(false, func(w stint) bool { return f.title.MatchString(words(w.Title)) })
				return n, "work", ok
			}
		}
		return 0, "", false
	case relevantRx.MatchString(text):
		n, ok = leadingNumber(p.fact("work.years_relevant"))
		return n, "fact:work.years_relevant", ok
	}
	return p.totalYears()
}

// experience answers years of experience and whether the user knows a technology.
func experience(p *person, r *reading) (*Answer, bool) {
	if yearsRx.MatchString(r.ask) || yearsFloorRx.MatchString(r.ask) && has(r.ask, `\b(experience|erfahrung|berufserfahrung)\b`) {
		return p.experienceYears(r)
	}
	if a, claimed := p.whichSkills(r); claimed {
		return a, true
	}
	if !askSkillRx.MatchString(r.ask) || !r.simplePolar() || !r.q.Choice() && !r.free() {
		return nil, false
	}
	s := p.subjectOf(r.ask, skillFiller)
	if len(s.known) == 0 || len(s.rest) > 0 || len(s.others) > 0 && !s.any {
		return nil, true
	}
	var bs []string
	for _, k := range s.known {
		sk, _ := p.knows(k)
		if s.strong && len(p.usedAt(k)) == 0 {
			if s.any {
				continue
			}
			return nil, true
		}
		bs = append(bs, "skill:"+sk.name)
	}
	if len(bs) == 0 || !r.q.Choice() && r.q.Input == "textarea" { // a text box wants more than yes
		return nil, true
	}
	v, ok := r.yesNo(true, false)
	return derived(v, ok, bs...)
}

func (p *person) experienceYears(r *reading) (*Answer, bool) {
	if r.box() || r.q.Input == "date" || has(r.ask, `\b(leading|managing|managed|led|leadership|people management|line management|manager level|last \d|past \d|publications)\b`) {
		return nil, true
	}
	text := match(`\b(e g|for example|such as|like)\b.*$`).ReplaceAllString(r.ask, "")
	s := p.subjectOf(match(`^\d+ how`).ReplaceAllString(text, "how"), yearsFiller)
	if r.polar() {
		m := yearsFloorRx.FindStringSubmatch(r.ask)
		if m == nil || !r.simplePolar() {
			return nil, true
		}
		floor, ok := number(m[3])
		if !ok {
			return nil, true
		}
		if n, basis, ok := p.yearsIn(s, r.ask); ok && n >= floor {
			v, ok := r.yesNo(true, false)
			return derived(v, ok, strings.Split(basis, ";")...)
		}
		// Nobody has more years with one thing than they have worked at all.
		if n, basis, ok := p.mostYears(); ok && n < floor {
			v, ok := r.yesNo(false, false)
			return derived(v, ok, basis)
		}
		return nil, true
	}
	n, basis, ok := p.yearsIn(s, r.ask)
	if !ok {
		return nil, true
	}
	bs := strings.Split(basis, ";")
	if r.q.Choice() {
		v, ok := r.pickSpan(n, func(o string) (span, bool) {
			if has(words(o), `^(no|none|keine?) `) {
				return span{}, true
			}
			return parseSpan(o)
		})
		return derived(v, ok, bs...)
	}
	return derived(whole(n), n >= 1 && r.free(), bs...)
}

var whichRx = regexp.MustCompile(`\b(select|tick|choose|mark|check) (all )?(of )?(the )?.{0,40}\b(languages?|technologies|tools?|frameworks?|platforms?|databases?|skills)\b.{0,20}\byou\b|\b(which|what|mit welchen|welche\w*)\b.*\b(have you|do you|hast du|haben sie|nutzt du|nutzen sie|you)\b.*\b(used?|using|worked|work|experience|erfahrung\w*|gearbeitet|eingesetzt|nutz\w*|know|program|code|run|operated?|deployed|administered|familiar)\b`)

// whichSkills ticks the technologies of a list that the profile names.
func (p *person) whichSkills(r *reading) (*Answer, bool) {
	if r.q.Input != "checkbox_group" || !r.q.Choice() || !whichRx.MatchString(r.ask) {
		return nil, false
	}
	if has(r.label, `\b(last|past|letzten) (\d+ |\w+ )?(years?|months?|jahre\w*)|write substantial|automated tests|primarily|most|never|not|least|(like|want|love) to (learn|try)\b`) {
		return nil, true
	}
	strong := has(r.label, `\b(professional\w*|production|commercial\w*|personally|customer project|beruflich)\b`)
	named := 0
	var vs, bs []string
	for i, o := range r.q.Options {
		key := techKey(match(`\([^)]*\)`).ReplaceAllString(o, ""))
		if k := techKey(o); key == "" || isTech(k) {
			key = k
		}
		sk, mine := p.knows(key)
		if !mine && strings.Contains(o, "/") { // "Git / Version Control": two names of one thing, or either of two
			for part := range strings.SplitSeq(match(`\([^)]*\)`).ReplaceAllString(o, ""), "/") {
				if s, ok := p.knows(techKey(part)); ok {
					sk, mine, key = s, true, techKey(part)
					break
				}
			}
		}
		if mine || isTech(key) {
			named++
		}
		if mine && (!strong || len(p.usedAt(key)) > 0) && !strings.Contains(o, ";") {
			vs, bs = append(vs, r.q.Options[i]), append(bs, "skill:"+sk.name)
		}
	}
	if named*2 < len(r.opts)-1 {
		return nil, true
	}
	return derived(strings.Join(vs, "; "), len(vs) > 0, bs...)
}
