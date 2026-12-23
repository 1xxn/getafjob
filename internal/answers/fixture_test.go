package answers

import "time"

// today is the day the tests run on.
var today = time.Date(2026, 12, 23, 12, 0, 0, 0, time.UTC)

// applicant is an invented person: a software engineer in Berlin with EU citizenship.
func applicant() Knowledge {
	return Knowledge{
		Mandate: true,
		Facts: map[string]string{
			"personal.first_name": "Max", "personal.last_name": "Mustermann", "personal.full_name": "Max Mustermann",
			"personal.email": "max@example.org", "personal.phone": "+49 30 23125000", "personal.street": "Musterstr. 12", "personal.postal_code": "10115",
			"personal.city": "Berlin", "personal.country": "Germany", "personal.linkedin": "https://www.linkedin.com/in/example",
			"personal.github": "https://github.com/example", "personal.website": "https://example.org", "personal.salutation": "mr",
			"personal.birth_date": "1992-05-17", "personal.nationality": "German",
			"work.years_total": "8", "work.years_relevant": "6", "work.notice_period": "3 months", "work.earliest_start": "2027-04-01",
			"work.salary_expectation": "75000", "work.work_countries": "EU", "work.willing_to_relocate": "true", "work.drivers_license": "B",
			"work.office_days": "3", "work.travel": "25",
			"preferences.diversity": "decline", "preferences.remote": "true",
		},
		Skills:    []string{"Go", "TypeScript", "React", "Kubernetes", "Docker", "PostgreSQL", "AWS", "Terraform", "Python", "SQL", "Git", "CI/CD"},
		Languages: []Language{{Name: "German", Level: "native"}, {Name: "English", Level: "C1"}},
		Work: []Station{
			{Name: "Beispiel Software GmbH", Title: "Senior Software Engineer", Location: "Berlin", Start: "2022-03", Current: true,
				Bullets: []string{"Build payment services in Go on Kubernetes and AWS", "Run PostgreSQL and Terraform in production"}},
			{Name: "Muster IT AG", Title: "Software Engineer", Location: "Hamburg", Start: "2018-10", End: "2022-02",
				Bullets: []string{"Web applications with TypeScript and React", "Reports in Python and SQL"}},
		},
		Education: []Station{
			{Name: "Universität Beispielstadt", Title: "Master Computer Science", Degree: "Master", Field: "Computer Science", Start: "2016-10", End: "2018-09"},
			{Name: "Hochschule Musterstadt", Title: "Bachelor Computer Science", Degree: "Bachelor", Field: "Computer Science", Start: "2013-10", End: "2016-09"},
		},
		Job: Job{Company: "Example Corp", Title: "Backend Engineer", Location: "Berlin, Germany", Source: "greenhouse:example", Language: "en"},
	}
}
