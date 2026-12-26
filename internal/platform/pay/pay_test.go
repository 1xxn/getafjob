package pay

import "testing"

func TestOf(t *testing.T) {
	for title, want := range map[string]string{
		"Senior Backend Engineer (m/w/d)": "development", "Softwareentwickler Java": "development", "Go Developer": "development", "Data Engineer": "development",
		"DevOps Engineer": "operations", "Senior Site Reliability Engineer": "operations", "IT-Systemadministrator (m/w/d)": "admin", "SAP Consultant": "consulting", "IT-Berater": "consulting",
		"Head of Engineering": "dev_lead", "Engineering Manager": "dev_lead", "Teamleitung Softwareentwicklung": "dev_lead", "IT Leiter": "it_lead",
		"Data Scientist": "it", "IT Security Specialist": "it",
		"Werkstudent Softwareentwicklung": "", "Internship Software Engineering": "", "Account Executive": "", "Product Manager": "", "Nurse": "",
	} {
		u, ok := Of(title)
		if u.Field != want && ok || ok != (want != "") {
			t.Errorf("%q: %+v %v, want %q", title, u, ok, want)
		}
	}
}
