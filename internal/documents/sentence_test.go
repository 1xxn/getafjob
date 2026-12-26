package documents

import "testing"

func TestSay(t *testing.T) {
	for _, x := range []struct {
		line, language string
		current        bool
		lead           lead
		want           string
	}{
		{"Built payment services in Go and PostgreSQL that handle 3 million transactions a day", "en", true, lead{at: "at Nordwind"}, "At Nordwind, I built payment services in Go and PostgreSQL that handle 3 million transactions a day."},
		{"Built payment platform (Go, Kafka), reduced latency by 40%", "en", false, lead{at: "at Nordwind"}, "At Nordwind, I built a payment platform with Go and Kafka and reduced latency by 40 percent."},
		{"Migrated monolith to 12 microservices – now deployed daily", "en", false, lead{}, "I migrated the monolith to 12 microservices, now deployed daily."},
		{"Led team of five engineers", "en", false, lead{front: "there"}, "There, I led a team of five engineers."},
		{"Building and running Kubernetes clusters", "en", true, lead{at: "at Nordwind"}, "At Nordwind, my work includes building and running Kubernetes clusters."},
		{"Development of REST APIs in Java", "en", false, lead{at: "at Nordwind"}, "At Nordwind, my work included the development of REST APIs in Java."},
		{"Responsible for the monitoring of 80 servers", "en", false, lead{at: "at Nordwind"}, "At Nordwind, I was responsible for the monitoring of 80 servers."},
		{"Introduced Terraform for all environments", "en", false, lead{}, "I introduced Terraform for all environments."},
		{"Maintain internal REST API", "en", true, lead{}, "I maintain the internal REST API."},

		{"Zahlungsdienste in Go entwickelt", "de", true, lead{at: "bei Nordwind"}, "Bei Nordwind habe ich Zahlungsdienste in Go entwickelt."},
		{"Zahlungsplattform (Go, Kafka) entwickelt, Latenz um 40 % gesenkt", "de", false, lead{at: "bei Nordwind"}, "Bei Nordwind habe ich eine Zahlungsplattform mit Go und Kafka entwickelt und die Latenz um 40 Prozent gesenkt."},
		{"Neue Plattform für Händler aufgebaut", "de", false, lead{front: "dort"}, "Dort habe ich eine neue Plattform für Händler aufgebaut."},
		{"Team von fünf Entwicklern geleitet", "de", false, lead{front: "dort"}, "Dort habe ich ein Team von fünf Entwicklern geleitet."},
		{"Architektur der Bestellstrecke entworfen und umgesetzt", "de", false, lead{front: "dort"}, "Dort habe ich die Architektur der Bestellstrecke entworfen und umgesetzt."},
		{"Aufbau und Wartung der Kubernetes-Cluster", "de", false, lead{at: "bei Nordwind"}, "Zu meinen Aufgaben bei Nordwind gehörten der Aufbau und die Wartung der Kubernetes-Cluster."},
		{"Betreuung von 200 Anwendern an drei Standorten", "de", true, lead{at: "bei Nordwind"}, "Zu meinen Aufgaben bei Nordwind gehört die Betreuung von 200 Anwendern an drei Standorten."},
		{"Eigenständige Entwicklung von Schnittstellen in Java", "de", false, lead{}, "Zu meinen Aufgaben gehörte die eigenständige Entwicklung von Schnittstellen in Java."},
		{"Führte GitLab CI für 14 Teams ein", "de", false, lead{front: "dort"}, "Dort führte ich GitLab CI für 14 Teams ein."},
		{"Betrieb von Kubernetes auf AWS mit Terraform", "de", true, lead{at: "bei Nordwind"}, "Zu meinen Aufgaben bei Nordwind gehört der Betrieb von Kubernetes auf AWS mit Terraform."},
		{"Betrieb die Plattform für 30 Dienste", "de", false, lead{at: "bei Nordwind"}, "Bei Nordwind betrieb ich die Plattform für 30 Dienste."},
		{"Verantwortlich für die Datensicherung", "de", true, lead{at: "bei Nordwind"}, "Bei Nordwind bin ich für die Datensicherung verantwortlich."},
	} {
		c, ok := say(x.line, x.language, x.current)
		if got := c.sentence(x.lead, x.language); !ok || got != x.want {
			t.Errorf("%q: %v\n got %s\nwant %s", x.line, ok, got, x.want)
		}
	}
	for _, x := range [][2]string{{"Zahlungsdienste in Go entwickelt", "en"}, {"Built services in Go", "de"}, {"Python, SQL, Excel", "en"}, {"Kundenprojekte", "de"}, {"Various tasks", "en"}} {
		if c, ok := say(x[0], x[1], true); ok {
			t.Errorf("%q in %s: %+v", x[0], x[1], c)
		}
	}
}
