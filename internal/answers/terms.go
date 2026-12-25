package answers

import (
	"regexp"
	"slices"
	"strings"

	"github.com/1xxn/getafjob/internal/platform/vocab"
)

// What a question asks experience with is taken apart into terms: technologies, kinds of work and industries, and words
// nothing here knows. Each is held against the skills, the positions, the certificates and the stories of the user.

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
		"machine learning|ml|maschinelles lernen", "llm|llms|large language model|large language models", "infrastructure as code|iac|infrastructure as code iac", "spring boot|springboot", "elasticsearch|elastic search",
		"power bi|powerbi|microsoft power bi", "github actions|gh actions", "gitlab ci|gitlab ci cd|gitlab cicd", "active directory|ad", "microsoft fabric|ms fabric", "github copilot|copilot",
		"apache kafka|kafka", "apache airflow|airflow", "apache spark|spark|pyspark", "bash|bash scripting", "html|html5", "css|css3", "ruby on rails|rails", "objective c|objc", "react native|reactnative"} {
		f := strings.Split(l, "|")
		for _, n := range f {
			out[n] = f[0]
		}
	}
	return out
}()

// kindsOf are kinds of tools with the ones that belong to them: who uses Docker uses containers, who runs PostgreSQL
// uses SQL. The other way round it would be a guess.
var kindsOf = func() map[string][]string {
	out := map[string][]string{}
	for _, s := range vocab.Skills { // "Kubernetes" with EKS and k3s
		for _, a := range s.Aliases {
			if n := techKey(s.Name); techKey(a) != n {
				out[n] = append(out[n], techKey(a))
			}
		}
	}
	for _, l := range []string{
		"infrastructure as code,infrastructure as code tools:terraform|opentofu|pulumi|cloudformation|aws cloudformation|bicep|crossplane|ansible",
		"containers,container,containerization,containerisation,container technologies,containerized applications:docker|podman|kubernetes|containerd",
		"container orchestration,orchestration:kubernetes|openshift|nomad|docker swarm", "version control,version control systems,source control:git|svn|mercurial|github|gitlab",
		"cloud,cloud platforms,cloud platform,public cloud,cloud services,cloud infrastructure,cloud technologies,cloud providers,cloud plattformen,cloud anbieter,cloud environments:aws|azure|gcp",
		"databases,database,datenbank,datenbanken,relational databases,sql databases,relational database,rdbms,sql:postgresql|mysql|mariadb|sql server|oracle|oracle database|sqlite", "nosql,nosql databases:mongodb|redis|cassandra|dynamodb|couchbase",
		"ci cd,ci cd tools:gitlab ci|github actions|jenkins|circleci|azure devops|argocd|teamcity", "frontend frameworks,javascript frameworks,js frameworks:react|vue|angular|svelte",
		"javascript:typescript|react|vue|angular|svelte|nodejs|nextjs", "html,css:react|vue|angular|svelte|nextjs", "scripting languages,scripting language,scripting:python|bash|powershell|perl",
		"high level programming language,programming language,programming languages,programmiersprache,programmiersprachen:python|java|go|csharp|typescript|javascript|kotlin|ruby|php|scala|swift",
		"message brokers,message queues:apache kafka|rabbitmq|nats|activemq", "monitoring tools,observability tools,monitoring,observability:prometheus|grafana|datadog|new relic|dynatrace|opentelemetry",
		"ai coding tools,ai coding agents,ai coding assistants,ai assistants,ai tools,ki tools,ki werkzeuge,ki assistenten:github copilot|claude code|cursor|codex|windsurf",
	} {
		names, tools, _ := strings.Cut(l, ":")
		for n := range strings.SplitSeq(names, ",") {
			out[n] = append(out[n], strings.Split(tools, "|")...)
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

// techs are the names and spellings of the shared skill dictionary with the name to write.
var techs = func() map[string]string {
	out := map[string]string{}
	for _, s := range vocab.Skills {
		out[techKey(s.Name)] = s.Name
		for _, a := range s.Aliases {
			if k := techKey(a); out[k] == "" {
				out[k] = ""
			}
		}
	}
	out["llm"] = "LLMs"
	for _, n := range strings.Split("libuv|Redux|Zustand|Electron|Tauri|Snowflake|Databricks|Palantir Foundry|OpenShift|Ceph|n8n|Sentry|LangGraph|LangChain|MCP|Razor|SwiftUI|Selenium|Cypress|Playwright|Splunk|SAP S/4HANA|Intune|BPMN|Data Vault|"+
		"GitHub Copilot|Claude Code|Cursor|Codex|ChatGPT|Gemini|Windsurf|Claude|Vertex AI|Momentum|FIRST|G-Invoicing|Microsoft 365|Dynamics 365|Power Platform|Power Automate|Zapier|Business Central|Google Workspace|Cloudflare|Vercel|Supabase|Firebase|Stripe|Jira|Confluence|dbt|Solidity", "|") {
		out[techKey(n)] = n
	}
	return out
}()

// isTech reports whether a key is exactly one entry of the shared skill dictionary.
func isTech(key string) bool { _, ok := techs[key]; return ok }

// ambiguousTech are names of technologies that are also ordinary words or letters.
var ambiguousTech = wordSet("go r c safe agile agil security networking statistics phoenix express spring chef ad node sketch excel accessibility embedded rest ml ts ai dart swift ruby flask bun helm puppet julia assembly unity apex first momentum cursor claude gemini electron")

// gapWords are the words of the fields with gaps themselves.
var gapWords = wordSet("leadership management leader leaders manager managers responsibility people reports staff colleagues mitarbeiter mitarbeitende mitarbeitern entwickler entwicklern personen mentoring mentored coaching coached supervising supervised gefuehrt geleitet leitung fuehrung taking drove driving programme programmes")

const maxTechWords = 5

// evidence are the keys that show a technology: itself and what belongs to it.
func evidence(key string) []string {
	out := []string{key}
	for _, t := range kindsOf[key] {
		out = append(out, techKey(t))
	}
	return out
}

// knows returns the skill of the profile that is this technology, or one that belongs to the kind of tools it names.
func (p *person) knows(key string) (skill, bool) {
	for _, k := range evidence(key) {
		for _, s := range p.skills {
			if s.key == k {
				return s, true
			}
		}
	}
	return skill{}, false
}

func textNames(text, key string) bool {
	padded := " " + text + " "
	if strings.Contains(padded, " "+key+" ") && !ambiguousTech[key] && len(key) > 1 {
		return true
	}
	for alias, k := range sameTech {
		if k == key && !ambiguousTech[alias] && len(alias) > 2 && strings.Contains(padded, " "+alias+" ") {
			return true
		}
	}
	return ambiguousTech[key] && has(padded, ` (in|with|mit|and|und|using|von|write|writing|schreibst) `+key+` | `+key+` (and|und|services?|backend|microservices?|developer|entwickler|engineer|on|auf) `)
}

func wordSet(s string) map[string]bool {
	out := map[string]bool{}
	for w := range strings.FieldsSeq(s) {
		out[w] = true
	}
	return out
}

// field is a kind of work or an industry. Its words show it in a question and in a CV alike; title narrows the time in
// it to positions with such a title.
type field struct {
	rx    *regexp.Regexp
	cv    *regexp.Regexp // what shows it in a CV when that is more than rx
	title *regexp.Regexp
	gaps  bool // rx skips words, which then have to be shown on their own: "managed a security team"
}

const (
	codeTitles = `\b(software|application|backend|frontend|full ?stack|web|mobile|devops|data|cloud|platform|systems?|site reliability|machine learning) ?(\w+ )?(engineer|developer|entwickler\w*|architect|architekt\w*)\b|\bsoftwareentwickler\w*\b|\bprogrammierer\w*\b`
	madeWords  = `(built|build|building|develop\w*|implement\w*|deliver\w*|launch\w*|ship\w*|releas\w*|deploy\w*|entwickl\w*|entwickelt\w*|gebaut|baue|aufgebaut)`
)

var fields = func() []field {
	rx := func(p string) *regexp.Regexp {
		if p == "" {
			return nil
		}
		return regexp.MustCompile(p)
	}
	var out []field
	for _, f := range [][3]string{ // words, what else shows it in a CV, titles
		// Kinds of work.
		{`\b(full ?stack)( software)?( engineer(ing)?| develop\w+)?\b`, ``, `\bfull ?stack\b`},
		{`\b(both )?(front ?end and back ?end|back ?end and front ?end)( development| systems)?\b`, `\bfull ?stack\b`, ``},
		{`\b(back ?end)( systems?| services?| engineer(ing)?| develop\w+)?\b`, `\b(services?|apis?|server|microservices?|backend) `, ``},
		{`\b(front ?end)( systems?| engineer(ing)?| develop\w+)?\b`, `\b(web applications?|react|angular|vue|frontend|webanwendung\w*)\b`, ``},
		{`\bweb (applications?|apps?|development)\b|\bwebanwendung\w*\b`, ``, ``},
		{`\b(software|application) (engineer(ing)?|develop\w+|entwicklung)\b|\bsoftwareentwickl\w*\b|\bwrites? code\b`, codeTitles, codeTitles},
		{`\b(ship\w*|operat\w*|releas\w*|deliver\w*|deploy\w*|running) (and \w+ )?(production( grade)? (software|systems?|code|services?)|software (in|to) production)\b|\bproduction (software|code|systems)\b`, madeWords + `\b.*\b(services?|applications?|systems?|platforms?|software|products?)\b`, ``},
		{`\b(devops|sre|site reliability( engineering)?|platform engineering|infrastructure engineering)( engineer| practices)?\b`, ``, `\b(devops|sre|site reliability|platform engineer\w*|infrastructure engineer\w*)\b`},
		{`\b(data|analytics) engineer(ing)?\b|\bdateningenieur\w*\b`, ``, `\b(data|analytics) engineer\w*\b|\bdateningenieur\w*\b`},
		{`\bdata (scien\w+|analy\w+)\b|\bdatenanalyse\w*\b`, ``, `\bdata (scien\w+|analyst\w*)\b`},
		{`\b(etl|elt|data pipelines?|datenpipelines?)\b`, ``, ``},
		{`\b(test automation|automated tests?|automated testing|unit tests?|unit testing|integration tests?|testautomatisierung|software testing|system testing|regression testing|quality assurance|qa)\b`, `\b(junit|pytest|jest|vitest|selenium|cypress|playwright|tdd|automatisierte tests)\b`, `\b(test|qa|quality)\b`},
		{`\b(rest(ful)?|http|soap|graphql|api|apis|api based|web services?|schnittstell\w*)( (apis?|integrations?|design|development))*\b`, `\b(grpc|graphql|rest|apis?|openapi|schnittstell\w*)\b`, ``},
		{`\b(distributed|decentralized|verteilte\w*) systems?\w*\b`, `\bmicroservices?\b`, ``},
		{`\b(microservices?)( architectures?)?\b`, ``, ``},
		{`\b(agile\w*|agil|scrum|kanban)( (environments?|teams?|methods?|methodologies|development|methoden|umfeld))?\b`, `\b(sprints?|safe)\b`, ``},
		{`\b(code reviews?|peer reviews?)\b`, ``, ``},
		{`\b((technical )?documentation|dokumentation\w*)\b`, `\bdocument(ed|s)\b`, ``},
		{`\b(on ?call|rufbereitschaft|bereitschaftsdienst)\b`, ``, ``},
		{`\b(product manage\w+|product owner\w*|product lead|produktmanage\w+|product (role|experience|area|initiative|roadmap)|(in|with) product)\b`, ``, `\bprodu[ck]t ?(manager\w*|owner|management|lead)\b`},
		{`\b(project manage\w+|projektleit\w*|projektmanage\w+)\b`, ``, `\bproje[ck]t ?(manager\w*|leit\w*)\b`},
		{`\b(it support|application support|help ?desk|service ?desk|tier 2)\b`, ``, `\b(support\w*|help ?desk|service ?desk|systembetreuer\w*)\b`},
		{`\b(system administration|systemadministration|system administrator)\b`, ``, `\b(system ?administrat\w*|sysadmin)\b`},
		{`\b(cyber ?security|information security|it security|security engineering|informationssicherheit)\b`, `\b(security|sicherheit)\b`, `\b(security|cyber\w*|informationssicherheit)\b`},
		{`\b(open source)( (contributions?|projects?))?\b`, ``, ``},
		{`\b(mobile (apps?|applications?|features?|development|ux)|mobile)\b`, `\b(ios|android|flutter|react native|swift|kotlin)\b`, `\bmobile\b`},
		{`\b(machine learning|ml models?|deep learning)\b`, ``, `\b(machine learning|ml)\b`},
		{`\b((ai|artificial intelligence|llm|llms|genai|generative ai|agentic|ki)( |$)(\w+ )?(products?|features?|agents?|applications?|components?|systems?|based|powered|projekt\w*|development|native|solutions?)?|ai|artificial intelligence|llms?|ai agents?|ki)\b`, `\b(rag|langchain|machine learning)\b`, ``},
		// People and responsibility.
		{`\b(led|lead\w*|own(ed)?|manag\w*|driv\w*|drove|taking ownership( leadership)? of|ownership( leadership)? of|verantwort\w*|geleitet)( \w+){0,3} (projects?|initiatives?|programs?|programmes?|projekt\w*)\b`, ``, ``},
		{`\b(lead\w*|led|manag\w*|mentor\w*|coach\w*|supervis\w*|gefuehrt|geleitet|leite\w*|fuehr\w*|managing)( \w+){0,3} (people|teams?|engineers?|developers?|reports|staff|colleagues|others|mitarbeite\w*|entwickler\w*|personen)\b|\b(people|line|personnel) (management|leadership|manager|responsibility)\b|\bdirect reports\b|\b(technical |team )?leadership\b|\bteam ?lead\w*\b|\bengineering manager\b|\bpersonalverantwortung\b|\bmentoring\b|\bmentored\b|\b(fuehrung|leitung)( \w+){0,3} (teams?|mitarbeite\w*|entwickler\w*|personen)\b`, ``, `\b(lead|leiter\w*|manager\w*|head|director|vp|cto)\b`},
		{`\b(customers?|clients?|kunden\w*|stakeholders?|customer facing|client facing)\b`, ``, ``},
		{`\b(sales|selling|sold|presales|pre sales|verkauf\w*|vertrieb\w*|\w*verkaufserfahrung|neukunden|quota)\b`, ``, `\b(sales|account executive|vertrieb\w*|presales)\b`},
		// Ways of working and kinds of companies.
		{`\b(start ?ups?|scale ?ups?|hypergrowth|early stage)( (environments?|compan\w+))?\b`, ``, ``},
		{`\b(saas|software as a service)( (compan\w+|products?|platforms?|organi[sz]ations?|solutions?))?\b`, ``, ``},
		{`\b(b2b2?c?|b2c|business to business)\b`, ``, ``},
		{`\b(enterprise|large enterprise|konzern\w*)( (software|environments?|compan\w+))?\b`, ``, ``},
		{`\b(public sector|government|federal|public administration|oeffentliche\w* (dienst|sektor|verwaltung)|behoerde\w*)\b`, ``, ``},
		{`\b(consult(ing|ancy|ancies)|beratung\w*|agency|agencies|integrator|outsourcing)\b`, ``, `\b(consultant|berater\w*)\b`},
		// Industries.
		{`\b(fin ?tech|payments?|financial (services?|industry)|zahlungs\w*)( (industry|domain|sector|compan\w+))?\b`, ``, ``},
		{`\b(banking|banks?|bank\w*|financial (risk|crime))( (industry|domain|sector))?\b`, ``, ``}, {`\b(trading|traders?|hedge funds?|tradfi|commodit\w+)\b`, ``, ``},
		{`\b(crypto\w*|stablecoins?|digital assets?|defi|web3|blockchain)( (industry|projects?|related))*\b`, ``, ``},
		{`\b(insurance|insurtech|versicherung\w*)\b`, ``, ``}, {`\b(health ?care|health ?tech|medical( devices?)?|medtech|pharma\w*|hospital\w*|medizin\w*|gesundheitswesen)\b`, ``, ``},
		{`\b(automotive|automobil\w*|vehicles?|fahrzeug\w*)\b`, ``, ``}, {`\b(aerospace|space industry|aviation|luftfahrt|raumfahrt)\b`, ``, ``},
		{`\b(gaming|video games?|mobile games?|games? (industry|development)|spieleentwicklung)( industry)?\b`, ``, ``}, {`\b(i ?gaming|gambling|betting|casino|online gambling)( (industry|betting))*\b`, ``, ``},
		{`\b(e ?commerce|retail|online ?handel|handel|online shops?)\b`, ``, ``}, {`\b(logistics?|supply chain|logistik)\b`, ``, ``}, {`\b(ad ?tech|mar ?tech|advertising|publisher)( industry)?\b`, ``, ``},
		{`\b(energy|energie\w*|utilities)\b`, ``, ``}, {`\b(telecom\w*|telekommunikation)\b`, ``, ``}, {`\b(manufacturing|fertigung|industrie 4 0|produktion)\b`, ``, ``},
		{`\b(travel|hospitality|hotel|vacation rental|tourism\w*)( (or \w+ )?industry)\b`, ``, ``}, {`\b(defen[cs]e|ruestung\w*)( industry)?\b`, ``, ``}, {`\b(edtech|legal ?tech|prop ?tech|real estate|immobilien)\b`, ``, ``},
		{`\b(erp|crm|hris|idp|plm)( (systems?|solutions?|platforms?))?\b`, `\b(sap|salesforce|dynamics|hubspot|workday)\b`, ``},
	} {
		out = append(out, field{rx(f[0]), rx(f[1]), rx(f[2]), strings.Contains(f[0], `( \w+){0,`)})
	}
	return out
}()

// term is one thing a question asks experience with.
type term struct {
	name  string   // how to write it in an answer; empty when only the question has words for it
	tech  string   // key of a technology
	field *field   // a kind of work or an industry
	words []string // words nothing here knows, by themselves
}

// proof is what the profile shows of a term.
type proof struct {
	shown bool
	at    []stint  // positions that show it
	years float64  // full time in them, or as the user stated
	dated bool     // years is known
	basis []string // what shows it
}

// prove holds a term against the profile.
func (p *person) prove(t term) proof {
	var out proof
	add := func(basis string) { out.shown, out.basis = true, append(out.basis, basis) }
	in := func(text string) bool {
		switch {
		case t.tech != "":
			return slices.ContainsFunc(evidence(t.tech), func(k string) bool { return textNames(text, k) })
		case t.field != nil:
			return t.field.rx.MatchString(text) || t.field.cv != nil && t.field.cv.MatchString(text+" ")
		}
		return len(t.words) > 0 && !slices.ContainsFunc(t.words, func(w string) bool { return !stemIn(text, w) })
	}
	if t.tech != "" {
		if s, ok := p.knows(t.tech); ok {
			add("skill:" + s.name)
			if n, ok := p.skillYears(s); ok {
				out.years, out.dated = n, true
			}
		}
	} else {
		for _, s := range p.skills {
			if in(words(s.name)) {
				add("skill:" + s.name)
				if n, ok := p.skillYears(s); ok {
					out.years, out.dated = max(out.years, n), true
				}
				break
			}
		}
	}
	for _, s := range p.work {
		if in(s.text) || t.field != nil && t.field.title != nil && t.field.title.MatchString(words(s.Title)) || in(words(s.Name)) && t.tech == "" {
			out.at = append(out.at, s)
			add("work:" + s.Name)
		}
	}
	timed := out.at
	if t.field != nil && t.field.title != nil {
		timed = slices.DeleteFunc(slices.Clone(out.at), func(s stint) bool { return !t.field.title.MatchString(words(s.Title)) })
	}
	if n, ok := p.years(false, func(s stint) bool {
		return slices.ContainsFunc(timed, func(o stint) bool { return o.Name == s.Name && o.Title == s.Title && o.Start == s.Start })
	}); ok {
		out.years, out.dated = max(out.years, n), true
	}
	if out.shown {
		return out
	}
	for _, c := range p.k.Certificates {
		if in(words(c)) {
			add("certificate:" + c)
			return out
		}
	}
	for _, s := range p.k.Stories {
		if in(words(s.Text)) {
			add("story:" + s.Topic)
			return out
		}
	}
	if in(words(p.fact("profile.summary"))) {
		add("fact:profile.summary")
	}
	return out
}

// certified holds a term against the certificates alone.
func (p *person) certified(t term) proof {
	for _, c := range p.k.Certificates {
		w := words(c)
		if t.tech != "" && textNames(w, t.tech) || t.field != nil && t.field.rx.MatchString(w) || len(t.words) > 0 && !slices.ContainsFunc(t.words, func(x string) bool { return !stemIn(w, x) }) {
			return proof{shown: true, basis: []string{"certificate:" + c}}
		}
	}
	return proof{}
}

// skillYears is how long the user worked with a skill as they stated it.
func (p *person) skillYears(s skill) (float64, bool) {
	for name, n := range p.k.SkillYears {
		if techKey(name) == s.key {
			return float64(n), true
		}
	}
	return 0, false
}

// stemIn reports a word of a text that starts like w: "scaling" and "scaled".
func stemIn(text, w string) bool {
	padded := " " + text + " "
	if n := len(w); n > 5 {
		return strings.Contains(padded, " "+w[:max(5, n-3)])
	}
	return strings.Contains(padded, " "+w+" ") || strings.Contains(padded, " "+w+"s ")
}
