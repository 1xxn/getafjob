package documents

import "time"

var testNow = time.Date(2026, 12, 25, 12, 0, 0, 0, time.UTC)

// Invented people. max writes English lines and has German stories too, erika writes German ones, jonas is at the start.
var (
	maxM = Person{FirstName: "Max", LastName: "Mustermann", Email: "max.mustermann@example.org", Phone: "+49 30 0000000", Street: "Musterstraße 1", PostalCode: "10115", City: "Berlin", Country: "Germany",
		GitHub: "https://github.com/max-example", Salutation: "mr", Title: "Senior Backend Engineer",
		Summary:   "Backend engineer who likes simple services, clear interfaces and quiet nights on call.",
		Skills:    []string{"Go", "Java", "Spring Boot", "PostgreSQL", "Kafka", "Kubernetes", "Docker", "Terraform", "AWS", "gRPC", "Redis", "TypeScript", "React", "Prometheus", "Grafana", "GitHub Actions", "Git"},
		Languages: []Language{{"German", "native"}, {"English", "C1"}}, Certificates: []string{"Certified Kubernetes Administrator (CKA)"},
		Work: []Station{
			{Company: "Nordwind Pay GmbH", Title: "Senior Backend Engineer", Location: "Berlin", Start: "2021-03", Current: true, Lines: []string{
				"Built the settlement service in Go and PostgreSQL that books 3 million card payments a day",
				"Moved 14 services from virtual machines to Kubernetes on AWS and cut hosting costs by 35%",
				"Introduced Kafka for events between teams, replaced nightly batch jobs",
				"Mentor two junior engineers and run the weekly code review session",
				"On-call for payment services, wrote runbooks after each incident",
			}},
			{Company: "Kaufhaus Digital AG", Title: "Backend Developer", Location: "Hamburg", Start: "2017-08", End: "2021-02", Lines: []string{
				"Developed REST APIs in Java and Spring Boot for the checkout of three online shops",
				"Reduced response times of the product search from 900 to 200 ms",
				"Wrote integration tests and built CI pipeline with Jenkins",
			}},
			{Company: "Webwerk Beispiel GmbH", Title: "Web Developer", Location: "Kiel", Start: "2015-10", End: "2017-07", Lines: []string{
				"Built customer websites with React and Node.js", "Maintained the company website"}},
		},
		Education: []School{{Institution: "Fachhochschule Musterstadt", Degree: "B.Sc.", Field: "Computer Science", Start: "2012-10", End: "2015-09"}},
		Stories: []Story{
			{"next", "en", "I am looking for a team that owns its services from design to operation. After five years in payments I would like to work on a product with more direct contact to its users."},
			{"next", "de", "Ich suche ein Team, das seine Dienste vom Entwurf bis zum Betrieb selbst verantwortet. Nach fünf Jahren im Zahlungsverkehr möchte ich näher an den Nutzern eines Produkts arbeiten."},
			{"ai", "en", "I use Claude Code every day for tests and refactoring and review every line before it is merged."},
			{"team", "de", "Ich betreue zwei jüngere Kollegen und bespreche mit ihnen jede Woche ihren Code."},
			{"team", "en", "I like to pair on hard changes and write decisions down so that nobody has to ask twice."},
		},
		Start: "2027-04-01", Notice: "3 months", Salary: "85000"}

	erika = Person{FirstName: "Erika", LastName: "Musterfrau", Email: "erika.musterfrau@example.org", Phone: "+49 221 0000000", PostalCode: "50667", City: "Köln", Country: "Deutschland", Salutation: "ms",
		Title: "Systemadministratorin", Skills: []string{"Windows Server", "Active Directory", "Microsoft 365", "Intune", "PowerShell", "VMware", "Linux", "Veeam", "Ansible", "Cisco", "Entra ID", "Python"},
		Languages: []Language{{"Deutsch", "Muttersprache"}, {"Englisch", "B2"}}, Certificates: []string{"ITIL Foundation", "Microsoft Certified: Azure Administrator Associate (AZ-104)"},
		Work: []Station{
			{Company: "Rheinblick Klinikverbund gGmbH", Title: "Systemadministratorin", Location: "Köln", Start: "2019-05", Current: true, Lines: []string{
				"Betreuung von 180 Windows-Servern und 1.200 Arbeitsplätzen an vier Standorten",
				"Umstieg auf Microsoft 365 für 1.500 Anwender geplant und umgesetzt",
				"Softwareverteilung mit Intune eingeführt, Aufwand für neue Geräte um 60 % gesenkt",
				"Wiederkehrende Aufgaben mit PowerShell automatisiert",
				"Aufbau und Betrieb der Datensicherung mit Veeam",
				"Einarbeitung neuer Kolleginnen und Kollegen",
			}},
			{Company: "Stadtwerke Musterhausen", Title: "IT-Technikerin", Location: "Musterhausen", Start: "2014-09", End: "2019-04", Lines: []string{
				"Anwender im First- und Second-Level-Support betreut",
				"Netzwerk mit Cisco-Switches an sechs Standorten erneuert",
				"Verantwortlich für die Beschaffung von Hardware"}},
		},
		Education: []School{{Institution: "Industrie- und Handelskammer zu Köln", Degree: "Fachinformatikerin für Systemintegration", Start: "2011-09", End: "2014-07"}},
		Start:     "", Notice: "3 Monate zum Quartalsende", Salary: "62.000 €"}

	jonas = Person{FirstName: "Jonas", LastName: "Beispiel", Email: "jonas.beispiel@example.org", City: "Leipzig", Country: "Germany", Title: "Working Student Data Engineering",
		Skills: []string{"Python", "SQL", "Pandas", "scikit-learn", "Airflow", "dbt", "Docker", "PyTorch", "Git"}, Languages: []Language{{"German", "C2"}, {"English", "C1"}, {"Spanish", "B1"}},
		Work: []Station{{Company: "Fahrplan Analytics GmbH", Title: "Working Student Data Engineering", Location: "Leipzig", Start: "2024-10", Current: true, Lines: []string{
			"Build data pipelines in Python and Airflow for the delay forecast of 40 bus lines",
			"Wrote dbt models for the weekly report of the operations team",
		}}},
		Education: []School{{Institution: "Universität Musterstadt", Degree: "M.Sc.", Field: "Data Science", Start: "2024-10", Current: true}, {Institution: "Universität Musterstadt", Degree: "B.Sc.", Field: "Informatik", Start: "2021-10", End: "2024-09"}},
		Start:     "sofort", Salary: "55k"}
)

// petra is between two jobs, sofia has moved to Zurich and learned German late, lena has only the drafts of the setup.
var (
	petra = Person{FirstName: "Petra", LastName: "Weiß", Email: "petra.weiss@example.org", City: "Frankfurt am Main", Country: "Deutschland", Title: "IT-Projektmanagerin",
		Skills: []string{"Scrum", "Jira", "Confluence", "SAP S/4HANA", "Power BI", "SQL"}, Languages: []Language{{"Deutsch", "Muttersprache"}, {"Englisch", "verhandlungssicher"}},
		Certificates: []string{"Professional Scrum Master I", "PRINCE2 Practitioner"},
		Work: []Station{
			{Company: "Mainblick Versicherung AG", Title: "IT-Projektmanagerin", Location: "Frankfurt", Start: "2018-01", End: "2026-09", Lines: []string{
				"Leitung von Projekten mit bis zu 14 Beteiligten und einem Budget von 1,8 Mio. Euro",
				"Einführung einer neuen Schadenbearbeitung für 600 Mitarbeitende",
				"Abstimmung mit Fachbereichen, Betriebsrat und externen Dienstleistern",
				"Anforderungen mit den Fachbereichen aufgenommen und als User Stories beschrieben",
				"Projektberichte für den Vorstand in Power BI aufgebaut"}},
			{Company: "Beispiel Consulting GmbH", Title: "IT-Beraterin", Location: "Mannheim", Start: "2012-04", End: "2017-12", Lines: []string{
				"Kunden aus Handel und Logistik bei der Einführung von SAP beraten", "Schulungen für Anwender durchgeführt"}}},
		Education: []School{{Institution: "Hochschule Beispielstadt", Degree: "Diplom", Field: "Wirtschaftsinformatik", Start: "2006-10", End: "2012-03"}},
		Start:     "2027-01-15", Salary: "78000"}

	sofia = Person{FirstName: "Sofia", LastName: "Ejemplo", Email: "sofia.ejemplo@example.org", City: "Zürich", Country: "Switzerland", Title: "Data Engineer", Salutation: "ms",
		Skills:    []string{"Python", "Scala", "Spark", "Databricks", "Airflow", "dbt", "Snowflake", "AWS", "Terraform", "SQL", "Power BI", "Kafka"},
		Languages: []Language{{"Spanish", "native"}, {"English", "C2"}, {"German", "B2"}},
		Work: []Station{
			{Company: "Alpenrail SA", Title: "Data Engineer", Location: "Zürich", Start: "2022-06", Current: true, Lines: []string{
				"Design and run the lakehouse on Databricks for the ticketing data of 30 railway operators",
				"Replaced 60 nightly SQL scripts with dbt models and tests",
				"Cut the monthly Snowflake bill by a third",
				"Datenmodelle mit den Fachbereichen Vertrieb und Betrieb abgestimmt"}},
			{Company: "Mercado Ejemplo S.L.", Title: "Junior Data Engineer", Location: "Madrid", Start: "2019-02", End: "2022-05", Lines: []string{
				"Built streaming jobs in Scala, Spark and Kafka for order events", "Maintain Airflow pipelines for the finance department"}}},
		Education: []School{{Institution: "Universidad de Ejemplo", Degree: "BSc", Field: "Mathematics", Start: "2014-09", End: "2018-07"}}, Notice: "3 months to the end of a month", Salary: "110000"}

	lena = Person{FirstName: "Lena", LastName: "Muster", Email: "lena.muster@example.org", City: "München", Country: "Deutschland", Title: "Softwareentwicklerin",
		Skills:    []string{"Java", "Spring Boot", "Angular", "TypeScript", "PostgreSQL", "Docker", "Kubernetes", "Jenkins", "Keycloak", "JUnit", "C#", "Azure"},
		Languages: []Language{{"Deutsch", "C2"}, {"Englisch", "C1"}},
		Work: []Station{
			{Company: "Isarsoft GmbH", Title: "Softwareentwicklerin", Location: "München", Start: "2020-02", Current: true, Lines: []string{
				"Entwicklung einer Plattform für Krankenkassen mit Java, Spring Boot und Angular",
				"Schnittstellen zu elf Partnern entworfen und mit OpenAPI beschrieben",
				"Monolithen in acht Dienste aufgeteilt, Auslieferung von monatlich auf täglich umgestellt",
				"Code Reviews und Einarbeitung neuer Teammitglieder",
				"Testabdeckung von 35 auf 80 % erhöht"}},
			{Company: "Bayern Beispiel AG", Title: "Junior Softwareentwicklerin", Location: "Augsburg", Start: "2017-10", End: "2020-01", Lines: []string{
				"Fachanwendung für Kommunen in C# weiterentwickelt", "Betreute die Anmeldung mit Keycloak"}}},
		Education: []School{{Institution: "Hochschule Beispielstadt", Degree: "B.Sc. Informatik", Field: "Informatik", Start: "2014-10", End: "2017-09"}},
		Stories: []Story{{"next", "de", "Ich arbeite als Softwareentwicklerin bei Isarsoft GmbH, vor allem mit Java, Spring Boot und Angular. Ich suche eine Stelle, in der ich diese Erfahrung in ein neues Produkt einbringen kann."},
			{"team", "de", "Am liebsten arbeite ich in kleinen Teams, in denen jeder den Code der anderen liest."}},
		Start: "", Notice: "6 Wochen zum Quartalsende", Salary: "72.000"}
)
