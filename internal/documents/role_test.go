package documents

import "testing"

func TestRole(t *testing.T) {
	for _, x := range []struct {
		title, name, detail string
		person              bool
	}{
		{"Senior Software Engineer (f/m/d)", "Senior Software Engineer", "", true},
		{"(Senior) AWS Architekt (w/d/m)", "AWS Architekt", "", true},
		{"849/B - Full-Stack-Entwickler Kreditkarten (m/w/d)", "Full-Stack-Entwickler Kreditkarten", "", true},
		{"Softwareentwickler (m/w/d), Beispiel", "Softwareentwickler", "", true},
		{"DevOps Engineer / KI-Orchestrator (m/w/d)", "DevOps Engineer", "", true},
		{"Senior Software Engineer - Platform", "Senior Software Engineer", "Platform", true},
		{"IT-Support Außendienst (m/w/d) – Minijob | 15–18 €/Std. | Leipzig", "IT-Support Außendienst", "", false},
		{"Systemadministrator*in (m/w/d)", "Systemadministrator*in", "", true},
		{"Systemadministrator/-in", "Systemadministrator/-in", "", true},
		{"Head of People Tech & Analytics", "Head of People Tech & Analytics", "", true},
		{"Test Automation Engineer with DevOps Skills (m/f/d)", "Test Automation Engineer with DevOps Skills", "", true},
		{"IT Business Process Engineer (AMOS) - Aviation", "IT Business Process Engineer", "Aviation", true},
		{"Join Our Talent Community: Solutions Engineer", "Solutions Engineer", "", true},
		{"Duales Studium Wirtschaftsinformatik - Data Engineering (m/w/d)", "Duales Studium Wirtschaftsinformatik", "Data Engineering", false},
		{"Senior ICT Security Spezialist DLP", "Senior ICT Security Spezialist DLP", "", true},
		{"Senior Manager Reactivation Strategy ( all genders)", "Senior Manager Reactivation Strategy", "", true},
		{"Software Engineer, Web Crawling", "Software Engineer", "Web Crawling", true},
	} {
		if r := roleOf(x.title, "Beispiel GmbH"); r.Name != x.name || r.Detail != x.detail || r.Person != x.person {
			t.Errorf("%q: %+v", x.title, r)
		}
	}
}

func TestCalled(t *testing.T) {
	r := roleOf("Systemadministrator*in (m/w/d) Netzwerk", "")
	for salutation, want := range map[string]string{"ms": "Systemadministratorin Netzwerk", "mr": "Systemadministrator Netzwerk"} {
		if got := r.called(Person{Salutation: salutation}); got != want {
			t.Errorf("%s: %q", salutation, got)
		}
	}
}

func TestArticle(t *testing.T) {
	for title, want := range map[string]string{"Engineer": "an ", "Senior Engineer": "a ", "SRE": "an ", "UX Designer": "a ", "IT Manager": "an ", "SAP Consultant": "an ",
		"AI Engineer": "an ", "ML Engineer": "an ", "QA Engineer": "a ", "Head of IT": "", "iOS Developer": "an ", "Backend Developer": "a ", "DevOps Engineer": "a "} {
		if got := article(title); got != want {
			t.Errorf("%s: %q", title, got)
		}
	}
}
