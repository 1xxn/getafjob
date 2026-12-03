package vocab

import "testing"

func TestIsITJob(t *testing.T) {
	const devopsText = "You run Kubernetes on AWS with Terraform and write Go services."
	const mechText = "Sie konstruieren Bauteile in CAD und rechnen mit MATLAB."
	cases := []struct {
		title, description string
		want               bool
	}{
		// IT roles
		{"Senior Backend Engineer (m/w/d)", "", true},
		{"Softwareentwickler Java (m/w/d)", "", true},
		{"Fachinformatiker für Systemintegration (m/w/d)", "", true},
		{"Wirtschaftsinformatikerin", "", true},
		{"Platform Engineer", "", true},
		{"Site Reliability Engineer", "", true},
		{"Entwickler (m/w/d)", "", true},
		{"Scrum Master", "", true},
		{"IT-Support Mitarbeiter 1st Level", "", true},
		{"Software Engineer, Sales Platform", "", true},
		{"Datenbankadministrator Oracle", "", true},
		{"Netzwerktechniker", "", true},
		{"CTO", "", true},
		// IT domains
		{"IT Manager", "", true},
		{"Cloud Consultant", "", true},
		{"SAP Berater FI/CO", "", true},
		{"Kubernetes Specialist", "", true},
		{"Werkstudent Data & Analytics", "", true},
		{"Embedded Systems Ingenieur", "", true},
		{"UX/UI Designer", "", true},
		{"KI-Experte (w/m/d)", "", true},
		// never IT
		{"Business Developer DACH", "", false},
		{"IT-Recruiter (m/w/d)", "", false},
		{"Account Executive Cloud", "", false},
		{"Sales Engineer", devopsText, false},
		{"Produktentwickler Lebensmittel", "", false},
		{"CNC-Programmierer", "", false},
		{"Go-to-Market Manager", "", false},
		{"Datenschutzbeauftragter", "", false},
		{"Pflegefachkraft", "", false},
		{"Lagerist", "", false},
		{"Steuerfachangestellte", "", false},
		{"Quality Assurance Manager GMP", "", false},
		{"Office Administrator", "", false},
		// role only: the description decides
		{"Engineer (m/w/d)", devopsText, true},
		{"Engineer (m/w/d)", mechText, false},
		{"Engineer (m/w/d)", "", false},
		{"Werkstudent (m/w/d)", "Du unterstützt uns mit Python, PostgreSQL und React.", true},
		{"Maschinenbauingenieur", mechText, false},
		{"", devopsText, false},
	}
	for _, c := range cases {
		if got := IsITJob(c.title, c.description); got != c.want {
			t.Errorf("IsITJob(%q, %q) = %v, want %v", c.title, c.description, got, c.want)
		}
	}
}

func FuzzIsITJob(f *testing.F) {
	f.Add("Senior Go Developer (m/w/d)", "Kubernetes")
	f.Fuzz(func(_ *testing.T, title, description string) { _ = IsITJob(title, description) })
}
