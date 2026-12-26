package profile

import (
	"slices"
	"strings"
	"testing"
)

func fields(errs []FieldError) []string {
	var out []string
	for _, e := range errs {
		out = append(out, e.Field+":"+e.Code)
	}
	slices.Sort(out)
	return out
}

func TestProfileValidate(t *testing.T) {
	ok := Profile{
		Personal: Personal{FirstName: "Max", LastName: "Mustermann", Email: "max.mustermann@example.org",
			Phone: "+49 30 1234567", PostalCode: "10115", City: "Berlin", LinkedIn: "https://linkedin.com/in/max", Website: "HTTPS://max.example.org"},
		Work:      Work{NoticePeriod: "3 months", SalaryExpectation: "75000", WorkAuthorizedEU: Yes},
		Skills:    []string{"Go", "PostgreSQL"},
		Languages: []Language{{Name: "German", Level: "native"}},
	}
	if errs := ok.Validate(); len(errs) != 0 {
		t.Fatalf("valid profile: %v", errs)
	}
	bad := ok
	bad.Personal.Email = "Max <max@example.org>"
	bad.Personal.Phone = "call me"
	bad.Personal.GitHub = "javascript:alert(1)"
	bad.Personal.City = strings.Repeat("x", 201)
	bad.Summary = "a\x00b"
	bad.Skills = make([]string, 101)
	bad.Languages = []Language{{Name: " ", Level: "C1"}}
	want := []string{"city:profile.error.too_long", "email:profile.error.email", "github:profile.error.url",
		"languages:profile.error.required", "phone:profile.error.phone", "skills:profile.error.too_many", "summary:profile.error.invalid"}
	if got := fields(bad.Validate()); !slices.Equal(got, want) {
		t.Errorf("errors = %v\nwant %v", got, want)
	}
}

func TestPreferencesValidate(t *testing.T) {
	p := Preferences{Titles: []string{"Platform Engineer"}, MinSalary: 70000, CoverLetterLang: "de", Diversity: "decline", NotKinds: []string{"temp_work"}, Language: "de"}
	if errs := p.Validate(); len(errs) != 0 {
		t.Fatal(errs)
	}
	p.MinSalary, p.CoverLetterLang, p.Diversity = -1, "fr", "maybe"
	p.NotKinds, p.Language = []string{"nice"}, "fr"
	if got := fields(p.Validate()); len(got) != 5 {
		t.Errorf("errors = %v", got)
	}
}

func TestMissing(t *testing.T) {
	p := Profile{Personal: Personal{FirstName: "Max", LastName: "Mustermann", Email: "max@example.org"}}
	want := []string{"phone", "city", "country", "years_total", "notice_period", "earliest_start", "salary_expectation"}
	if got := p.Missing(); !slices.Equal(got, want) {
		t.Errorf("missing = %v", got)
	}
}

// Remote jobs must be where the user named, else where they live, else where they may work (#619).
func TestSnapshotRegions(t *testing.T) {
	for _, c := range []struct {
		name  string
		named []string
		lives Personal
		work  Work
		want  []string
	}{
		{"named", []string{"EU"}, Personal{Country: "Germany"}, Work{}, []string{"EU"}},
		{"country", nil, Personal{Country: " Deutschland "}, Work{}, []string{"Germany"}},
		{"address without a country", nil, Personal{City: "Hamburg", PostalCode: "20095"}, Work{WorkCountries: []string{"EU"}}, []string{"Germany"}},
		{"phone number alone", nil, Personal{Phone: "+43 1 2345678"}, Work{}, []string{"Austria"}},
		{"permit alone", nil, Personal{}, Work{WorkCountries: []string{"EU"}}, []string{"EU"}},
		{"permit of an old profile", nil, Personal{}, Work{WorkAuthorizedEU: Yes}, []string{"EU"}},
		{"lives where they may not work", nil, Personal{Country: "Turkey"}, Work{WorkCountries: []string{"EU"}}, []string{"EU"}},
		{"Switzerland with a permit for the EU", nil, Personal{City: "Zürich"}, Work{WorkCountries: []string{"EU"}}, []string{"Switzerland"}},
		{"nothing", nil, Personal{}, Work{}, nil},
	} {
		s := Snapshot{Profile: Profile{Personal: c.lives, Work: c.work}, Preferences: Preferences{RemoteRegions: c.named}}
		if got := s.Regions(); !slices.Equal(got, c.want) {
			t.Errorf("%s: Regions = %v, want %v", c.name, got, c.want)
		}
	}
}

func TestLinesAndWebURL(t *testing.T) {
	if got := Lines("Go, PostgreSQL\n\n  go \nKubernetes;  Site  Reliability "); !slices.Equal(got, []string{"Go", "PostgreSQL", "Kubernetes", "Site Reliability"}) {
		t.Errorf("Lines = %q", got)
	}
	for in, want := range map[string]string{
		"linkedin.com/in/max": "https://linkedin.com/in/max", "HTTPS://x.org": "HTTPS://x.org", "": "", "//x.org": "https://x.org",
	} {
		if got := WebURL(in); got != want {
			t.Errorf("WebURL(%q) = %q", in, got)
		}
	}
}

// The review changes profile facts by the planner's keys (#624).
func TestProfileFacts(t *testing.T) {
	var p Profile
	if !p.SetFact("personal.city", " Hamburg ") || !p.SetFact("work.needs_sponsorship", "true") || p.SetFact("work.needs_sponsorship", "Yes") ||
		p.SetFact("personal.full_name", "Max") || p.SetFact("skills", "Go") {
		t.Fatal("SetFact accepted or refused the wrong keys")
	}
	if v, yn, ok := p.Fact("personal.city"); v != "Hamburg" || yn || !ok {
		t.Errorf("city = %q %v %v", v, yn, ok)
	}
	if v, yn, ok := p.Fact("work.needs_sponsorship"); v != "true" || !yn || !ok {
		t.Errorf("sponsorship = %q %v %v", v, yn, ok)
	}
	if _, _, ok := p.Fact("preferences.talent_pool"); ok {
		t.Error("a preference is no profile fact")
	}
}

// Every statement has a field, takes its own values and nothing else.
func TestStatements(t *testing.T) {
	for key, values := range StatementValues {
		for _, v := range append([]string{""}, values...) {
			var p Profile
			if !p.SetFact(key, v) {
				t.Fatalf("%s has no field", key)
			}
			if got, _, ok := p.Fact(key); !ok || got != v || len(p.Validate()) != 0 {
				t.Errorf("%s = %q, want %q; problems %v", key, got, v, p.Validate())
			}
		}
		var p Profile
		p.SetFact(key, "maybe")
		if errs := p.Validate(); len(errs) != 1 || "statement."+errs[0].Field != key {
			t.Errorf("%s takes any value: %v", key, errs)
		}
	}
}
