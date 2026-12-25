package matching

import (
	"os"
	"testing"

	"github.com/1xxn/getafjob/internal/matching/embed"
)

// posting is an invented posting and whether an agent should apply to it.
type posting struct {
	title, place, text string
	fits               bool
}

// people are invented applicants with a settled profile and postings of the sort their search brings up.
var people = []struct {
	name     string
	criteria Criteria
	postings []posting
}{
	{"backend Go in Berlin", Criteria{Titles: []string{"Backend Engineer", "Go Developer"}, ExcludeTitles: []string{"Werkstudent"}, Locations: []string{"Berlin"}, Remote: true, RemoteRegions: []string{"Germany"},
		Settled: true, Skills: []string{"Go", "PostgreSQL", "Kubernetes", "gRPC", "Docker", "Kafka", "AWS"}, Languages: []Language{{"German", "native"}, {"English", "C1"}}, YearsTotal: "7"}, []posting{
		{"Senior Backend Engineer (Go)", "Berlin, Germany", "You design and run services in Go behind gRPC and Kafka. PostgreSQL, Kubernetes on AWS. 5+ years of backend experience.", true},
		{"Backend Engineer, Payments", "Remote - Germany", "Our payment platform is written in Go. You bring solid experience with Go, PostgreSQL and event driven systems on Kafka.", true},
		{"Go-Entwickler (m/w/d)", "Berlin", "Du entwickelst Schnittstellen in Go mit PostgreSQL und Docker. Erfahrung mit Kubernetes ist von Vorteil.", true},
		{"Senior Software Engineer Backend", "Berlin, Germany", "Go or Rust, PostgreSQL, Kubernetes. You own services from design to operation.", true},
		{"Senior Backend Engineer Java", "Berlin, Germany", "Java 21, Spring Boot, PostgreSQL, Kafka and Kubernetes. 5+ years with Java.", false},
		{"Backend Developer (m/w/d)", "Berlin", "Weiterentwicklung unseres Shops in PHP mit Symfony. Sehr gute Kenntnisse in PHP und MySQL, Docker.", false},
		{"Backend Engineer", "Berlin, Germany", "Our backend is Java and Spring Boot. You know Java well, write clean Java and mentor others in Java. A few tools are in Go. PostgreSQL, Kafka, Kubernetes, AWS.", false},
		{"Backend Engineer .NET", "Berlin, Germany", "C#, .NET 9, Azure, SQL Server. Experience with Kubernetes and Docker.", false},
		{"Node.js Backend Developer", "Berlin, Germany", "TypeScript, Node.js, NestJS, PostgreSQL, Docker.", false},
		{"Junior Backend Developer", "Berlin, Germany", "Your first job: you learn Go and PostgreSQL with us. No experience needed.", false},
		{"Head of Backend Engineering", "Berlin, Germany", "Lead four teams with 30 engineers. 12+ years of experience, 6 of them leading. Go, Kubernetes.", false},
		{"Go-to-Market Manager", "Berlin, Germany", "You bring our product to new markets and work with sales and marketing.", false},
		{"Senior Backend Engineer (Go)", "Munich, Germany", "On site in Munich, five days a week. Go, PostgreSQL, Kafka.", false},
	}},
	{"frontend React in Vienna", Criteria{Titles: []string{"Frontend Developer"}, Locations: []string{"Wien"}, Settled: true,
		Skills: []string{"React", "TypeScript", "JavaScript", "CSS", "HTML", "Next.js", "Jest"}, Languages: []Language{{"Deutsch", "Muttersprache"}, {"Englisch", "B2"}}, YearsTotal: "4"}, []posting{
		{"Frontend Developer React (m/w/d)", "Wien, Austria", "Du baust unsere Oberflächen mit React, TypeScript und CSS. Mindestens 3 Jahre Erfahrung.", true},
		{"Frontend Engineer", "Vienna, Austria", "React, Next.js and TypeScript. You care about accessibility and tests with Jest.", true},
		{"Webentwickler (m/w/d)", "Wien", "HTML, CSS, JavaScript und React für unsere Kundenportale.", true},
		{"Frontend Developer Angular (m/w/d)", "Wien, Austria", "Angular, RxJS und TypeScript. Mehrjährige Erfahrung mit Angular.", false},
		{"Frontend Developer (m/w/d)", "Wien, Austria", "Unsere Anwendung ist in Angular geschrieben, dazu TypeScript, HTML und CSS.", false},
		{"Vue.js Entwickler (m/w/d)", "Wien", "Vue, Nuxt, TypeScript, CSS.", false},
		{"Java Entwickler Backend", "Wien, Austria", "Java, Spring Boot, Oracle. Etwas Frontend mit React.", false},
		{"Webdesigner", "Wien", "Gestaltung mit Figma, Pflege der Inhalte in WordPress.", false},
		{"Frontend Developer React (m/w/d)", "Graz, Austria", "Vor Ort in Graz. React, TypeScript.", false},
	}},
	{"data engineer, remote in Germany", Criteria{Titles: []string{"Data Engineer"}, Remote: true, RemoteRegions: []string{"Germany"}, Settled: true,
		Skills: []string{"Python", "SQL", "Airflow", "dbt", "Spark", "AWS", "Snowflake"}, Languages: []Language{{"English", "native"}, {"German", "B1"}}, YearsTotal: "5"}, []posting{
		{"Data Engineer", "Remote - Germany", "You build data pipelines in Python and SQL with Airflow and dbt on Snowflake.", true},
		{"Senior Data Engineer", "Remote, Germany", "Python, Spark and AWS. You model data with dbt and run Airflow. 5+ years of experience.", true},
		{"Analytics Engineer", "Remote - Europe", "dbt, SQL, Snowflake, some Python. You own our data models.", true},
		{"Data Engineer (Scala)", "Remote - Germany", "Scala, Spark, Kafka. Strong Scala skills required.", false},
		{"Data Engineer", "Remote - Germany", "Our pipelines are written in Scala and Java on Flink and Kafka.", false},
		{"Data Engineer SAP BW", "Remote - Germany", "SAP BW, ABAP, HANA. Reports for finance.", false},
		{"Data Analyst Power BI", "Remote - Germany", "Dashboards in Power BI for sales, DAX, Excel.", false},
		{"Data Engineer", "Munich, Germany", "On site in Munich. Python, SQL, Airflow.", false},
		{"Data Engineer (m/w/d)", "Remote - Deutschland", "Du entwickelst Datenpipelines mit Python, SQL und Airflow. Wir arbeiten auf Deutsch, du sprichst es fließend.", false},
		{"Data Center Technician", "Remote - Germany", "Racks, cabling, hardware exchange in our data centers.", false},
	}},
}

// TestPeople: an agent applies to what fits and to nothing else, with the rules alone and with the model.
func TestPeople(t *testing.T) {
	embedders := map[string]Embedder{"rules": nil}
	if d := os.Getenv("GETAFJOB_EMBED_MODEL"); d != "" {
		m, err := embed.Load(d, 0)
		if err != nil {
			t.Fatal(err)
		}
		embedders["model"] = m
	}
	for name, emb := range embedders {
		for _, w := range people {
			m := NewMatcher(w.criteria, emb)
			for _, p := range w.postings {
				r := m.Evaluate(Job{Title: p.title, Location: p.place, Description: p.text, FirstSeen: now}, now)
				codes := ""
				for _, x := range r.Reasons {
					codes += " " + x.Code
				}
				t.Logf("%s, %s: %3d %-5s %s, %s:%s", name, w.name, r.Score, r.Decision, p.title, p.place, codes)
				if applies := r.Decision == Match && r.Score >= matchFrom; applies != p.fits {
					t.Errorf("%s, %s: %s in %s: %d %s, fits %v", name, w.name, p.title, p.place, r.Score, r.Decision, p.fits)
				}
			}
		}
	}
}
