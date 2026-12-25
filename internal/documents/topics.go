package documents

import (
	"regexp"
	"sync"

	"github.com/1xxn/getafjob/internal/platform/vocab"
)

// topic is a field of work or a duty that postings and CVs name in different words. Technologies are in vocab.Skills.
type topic struct {
	key, en, de string
	field       bool // the business it is about, not something one does
	rx          *regexp.Regexp
}

var compiled sync.Map

// rx compiles a constant pattern once, wherever it stands.
func rx(s string) *regexp.Regexp {
	if have, ok := compiled.Load(s); ok {
		return have.(*regexp.Regexp)
	}
	out := regexp.MustCompile(s)
	compiled.Store(s, out)
	return out
}

// words matches one of the alternatives as whole words of normalized text.
func words(s string) *regexp.Regexp { return rx(` (?:` + s + `) `) }

// topics are matched on normalized text (vocab.Normalize): lower case, "ä" as "ae", single spaces.
var topics = []topic{
	{"payments", "Payments", "Zahlungen", true, words(`payments?|psp|sepa|card issuing|kreditkarten?\w*|zahlungs\w+|zahlungen|bezahl\w+|checkout`)},
	{"banking", "Banking", "Banken", true, words(`bank|banks|banking|banken|sparkassen?|fintech|kredit\w*|lending|trading|brokerage|wertpapier\w*|boersen\w*`)},
	{"insurance", "Insurance", "Versicherungen", true, words(`insur(ance|er|ers|tech)|\w*versicherung(en|s\w*)?|versicherer`)},
	{"ecommerce", "Online retail", "Onlinehandel", true, words(`e ?commerce|online ?shops?|onlinehandel|webshops?|marketplace|retail|einzelhandel|warenkorb|order management`)},
	{"health", "Health care", "Gesundheit", true, words(`health ?care|e ?health|digital health|medical|medtech|medizin(technik|isch\w*|produkt\w*)|krankenhaus\w*|klinik\w*|praxissoftware|patienten?|patients?|pflege(heime?|dienste?)`)},
	{"logistics", "Logistics", "Logistik", true, words(`logistics?|\w*logistik\w*|warehouse management|lager(haltung|verwaltung|logistik)|supply chain|shipping|versand\w*|lieferkette\w*`)},
	{"mobility", "Mobility", "Mobilität", true, words(`automotive|automobil\w*|fahrzeug\w*|vehicles?|mobility|mobilitaet\w*|ticketing|railway|bahn(verkehr|betrieb)?|e bikes?|bike ?sharing`)},
	{"energy", "Energy", "Energie", true, words(`energy|energie\w*|stromnetz\w*|smart meter\w*|stadtwerke?|photovolta\w+|solar\w*|erneuerbare\w*|utilities`)},
	{"public", "Public sector", "Öffentliche Verwaltung", true, words(`public (sector|administration)|behoerden?|oeffentliche[nr]? (verwaltung\w*|sektor|dienst|auftraggeber)|e ?government|kommunal\w*|verwaltungsdigitalisierung`)},
	{"telecom", "Telecommunications", "Telekommunikation", true, words(`telecom\w*|telekommunikation\w*|glasfaser\w*|mobilfunk\w*|voip`)},
	{"industry", "Manufacturing", "Industrie", true, words(`manufacturing|fertigung\w*|produktion(s\w+)|maschinenbau|industrie(4|kunden|anlagen)|robotics?|robotik|shop floor|mes`)},
	{"travel", "Travel", "Reisen", true, words(`travel|travelers|hotels?|reise(n|buchung\w*|portal\w*|branche)|booking engine|tourism\w*|buchungs(system|plattform|portal)\w*`)},
	{"media", "Media", "Medien", true, words(`(video|music) streaming|streaming(dienst\w*| service| platform)|broadcast\w*|publishing|newsroom|verlag\w*|medienhaus\w*|video(s|plattform\w*)?`)},
	{"education", "Education", "Bildung", true, words(`edtech|e learning|elearning|learning platform|lernplattform\w*|schulen|universities|hochschulen`)},

	{"apis", "APIs", "Schnittstellen", false, words(`apis?|rest|restful|schnittstellen?\w*|interfaces|graphql|webservices?|web services`)},
	{"architecture", "Architecture", "Architektur", false, words(`architectures?|\w*architektur(en)?|system design|entwurf`)},
	{"performance", "Speed and load", "Geschwindigkeit und Last", false, words(`performance\w*|performant\w*|latency|latenz\w*|throughput|durchsatz|scalab\w+|scal(e|ing)|skalier\w*|antwortzeit\w*|ladezeit\w*|response times?|load times?|high load|hochlast\w*`)},
	{"reliability", "Reliability", "Betriebssicherheit", false, words(`reliab\w+|availability|\w*verfuegbar\w*|slos?|uptime|ausfallsicher\w*|resilien\w+|stabilitaet|fault toleran\w+|disaster recovery|ausfaelle|ausfallzeit\w*|outages?|downtime`)},
	{"monitoring", "Monitoring", "Monitoring", false, words(`\w*monitoring|observability|alerting|logging|ueberwachung|tracing`)},
	{"on_call", "On call duty", "Rufbereitschaft", false, words(`on ?call|rufbereitschaft|bereitschaftsdienst\w*|incidents?|stoerung(en|s\w+)`)},
	{"migration", "Migrations", "Migrationen", false, words(`migrat\w+|\w*migration(en|s\w*)?|migrier\w*|moderni[sz]\w+|abloes\w+|legacy|altsystem\w*|umzug`)},
	{"automation", "Automation", "Automatisierung", false, words(`automat\w+|\w*automatisierung\w*`)},
	{"testing", "Testing", "Tests", false, words(`tests?|testing|\w*tests|qualitaetssicherung|quality assurance|testabdeckung|test coverage|testfaelle`)},
	{"reviews", "Code reviews", "Code Reviews", false, words(`code ?reviews?|pair programming|peer reviews?`)},
	{"mentoring", "Mentoring", "Anleitung von Kollegen", false, words(`mentor\w*|coach\w*|onboarding|einarbeit\w+|juniors?|ausbild(en|ung|er|erin)|auszubildende\w*|anleit\w+|azubis?`)},
	{"leading", "Leading a team", "Teamleitung", false, words(`(lead|led|leading) (a|the|our|an)? ?(\w+ )?team\w*|team ?lead\w*|teamleit\w+|fachliche (leitung|fuehrung)|team (von|of) \w+|people management|direct reports|geleitet`)},
	{"customers", "Work with customers", "Arbeit mit Kunden", false, words(`customers?|clients?|kunden\w*|kundinnen|stakeholders?|auftraggeber|fachbereich\w*|fachabteilung\w*|business teams?|consulting|beratung`)},
	{"requirements", "Requirements", "Anforderungen", false, words(`requirements (engineering|analysis)|gather requirements|anforderungs(analyse\w*|management|aufnahme|erhebung)|anforderungen (auf\w+|analys\w+|erheb\w+|mit)|lastenheft\w*|pflichtenheft\w*|user stories|product backlog|backlog`)},
	{"documentation", "Documentation", "Dokumentation", false, words(`document(s|ed|ation|ing)|\w*dokumentation(en)?|dokumentier\w*|runbooks?|knowledge base|wissensdatenbank`)},
	{"support", "User support", "Betreuung von Anwendern", false, words(`(1st|2nd|3rd|first|second|third) level( support)?|(user|customer|technical|it) support|support|help ?desk|service ?desk|anwender(betreuung|support|innen)?|tickets?|ticketsystem\w*|benutzer(betreuung|support)`)},
	{"clients", "Devices and workplaces", "Endgeräte und Arbeitsplätze", false, words(`intune|endgeraete?\w*|endpoints?|clients?management|client management|laptops?|notebooks?|arbeitsplaetze|arbeitsplatzrechner|mdm|jamf|hardware|drucker|softwareverteilung`)},
	{"office", "Microsoft 365", "Microsoft 365", false, words(`microsoft 365|m365|office 365|o365|exchange( online)?|sharepoint|ms teams|microsoft teams`)},
	{"backup", "Backups", "Datensicherung", false, words(`backups?|datensicherung\w*|veeam|restore|wiederherstellung\w*`)},
	{"networks", "Networks", "Netzwerke", false, words(`netzwerk\w*|network(s|ing)?|firewalls?|switch(es)?|router|routing|wlan|vpn`)},
	{"identity", "Access and identities", "Zugriffe und Identitäten", false, words(`iam|identity|identitaet\w*|berechtigung\w*|single sign on|sso|access management|active directory|entra id|keycloak`)},
	{"compliance", "Compliance and audits", "Vorgaben und Audits", false, words(`compliance|audits?|iso 27001|dsgvo|gdpr|datenschutz\w*|dora|bafin|regulatory|regulatorisch\w*`)},
	{"projects", "Project management", "Projektleitung", false, words(`project management|projekt(management|leitung|steuerung|planung)|(manage|managed|managing|led|lead) (\w+ )?projects?|projekte? (geleitet|gesteuert)|rollouts?|programm?management`)},
	{"budget", "Budgets and suppliers", "Budgets und Dienstleister", false, words(`budgets?|\w*budgetverantwortung|vendors?|suppliers?|dienstleister(n|steuerung)?|lieferanten|procurement|beschaffung`)},
	{"agile", "Agile teams", "Agile Teams", false, words(`agile\w*|scrum|kanban|sprints?`)},
	{"reports", "Reports and dashboards", "Berichte und Dashboards", false, words(`dashboards?|reporting|reports?|berichte|berichtswesen|kennzahlen|kpis?`)},
	{"data", "Data pipelines", "Datenpipelines", false, words(`data (pipelines?|platform|warehouse|lake|lakehouse|models?|modell?ing)|datenpipelines?|datenplattform\w*|data warehouses?|datenmodell\w*|datenstrecken|lakehouse|etl|elt`)},
	{"experiments", "Experiments", "Experimente", false, words(`a b tests?|a b testing|experiment(s|ation|e)?|hypothes\w+|causal \w+`)},
	{"models", "Models in production", "Modelle im Betrieb", false, words(`ml models?|machine learning|recommend\w+|forecast\w*|prognose\w*|modelle|vorhersage\w*|ranking|churn`)},
	{"frontend", "User interfaces", "Oberflächen", false, words(`front ?end\w*|user interfaces?|ui|ux|design systems?|components?|oberflaechen?|komponenten(bibliothek)?|weboberflaeche\w*`)},
	{"backend", "Back end services", "Backend-Dienste", false, words(`back ?end\w*|microservices?|services|dienste|server side|serverseitig\w*`)},
	{"cloud", "Cloud infrastructure", "Cloud-Infrastruktur", false, words(`cloud\w*|infrastructure as code|iac|infrastruktur\w*|infrastructure`)},
	{"product", "Product work", "Produktarbeit", false, words(`roadmaps?|product (strategy|discovery|vision|management)|user research|discovery|priorit\w+|okrs?|go to market`)},
}

func topicNames(s string) map[string]bool {
	out := map[string]bool{}
	n := vocab.Normalize(s)
	for _, t := range topics {
		if t.rx.MatchString(n) {
			out[t.key] = true
		}
	}
	return out
}
