package executor

import "testing"

func TestValidSource(t *testing.T) {
	good := []string{"profile.email", "profile.personal.first_name", "answer#123", "textblock#4",
		"document#0192f3a4-5b6c-7d8e-9f01-23456789abcd",
		"answer#0192f3a4-5b6c-7d8e-9f01-23456789abcd", "textblock#0192f3a4-5b6c-7d8e-9f01-23456789abcd",
		"profile.work_experience.0.company",
		"profile.education.1.institution", "input"}
	bad := []string{"", "profile.", "Profile.email", "answer#", "answer#x", "textblock#4 ", "ai_draft#9 (approved)",
		"station#0192f3a4-5b6c-7d8e-9f01-23456789abcd", "document#123",
		"answer#0192F3A4-5b6c-7d8e-9f01-23456789abcd", "guess", "page", "input#1", "Input", "profile.email; answer#1"}
	for _, s := range good {
		if !ValidSource(s) {
			t.Errorf("%q refused", s)
		}
	}
	for _, s := range bad {
		if ValidSource(s) {
			t.Errorf("%q accepted", s)
		}
	}
}

func TestMatch(t *testing.T) {
	cases := []struct {
		want    string
		options []string
		at      int
		ok      bool
	}{
		{"Germany", []string{"France", "Germany", "Austria"}, 1, true},
		{"germany ", []string{"France", "GERMANY"}, 1, true},
		{"Yes", []string{"Bitte wählen", "Ja", "Nein"}, 1, true},
		{"Nein", []string{"Yes", "No"}, 1, true},
		{"Keine Angabe", []string{"Male", "Female", "Prefer not to say"}, 2, true},
		{"Prefer not to say", []string{"Male", "I don't wish to answer"}, 1, true},
		{"Köln", []string{"Berlin", "Koeln", "Hamburg"}, 1, true},
		{"Deutschland", []string{"France", "Germany", "Austria"}, 1, true},
		{"Österreich", []string{"Germany", "Austria"}, 1, true},
		{"UK", []string{"Ireland", "United Kingdom"}, 1, true},
		{"Englisch", []string{"German", "English"}, 1, true},
		{"Germany", []string{"Österreich +43", "Deutschland +49", "Schweiz +41"}, 1, true},
		{"Café", []string{"Cafe", "Bar"}, 0, true},
		{"Bachelor", []string{"Bachelor of Science", "Master of Science"}, 0, true},
		{"Bachelor of Science", []string{"Bachelor", "Master"}, 0, true},
		{"Master of Science in Computer Science", []string{"Master of Arts", "Master of Science"}, 1, true},
		{"Science", []string{"Bachelor of Science", "Master of Science"}, -1, false},
		{"Spain", []string{"France", "Germany"}, -1, false},
		{"", []string{"Yes"}, -1, false},
		{"Yes", []string{"Yes, full time", "Yes, part time"}, -1, false}, // two "yes" answers: no guessing

		// yes and no as sentences
		{"Yes", []string{"Yes, I am authorized to work in this location.", "No, I'm not authorized"}, 0, true},
		{"No", []string{"Yes, now", "Yes, in the future", "No, not now or in the future"}, 2, true},
		{"No", []string{"Ja / Yes", "Nein / No"}, 1, true},
		{"Yes", []string{"No", "Yes, but I will need sponsorship"}, -1, false}, // says more than yes
		{"No", []string{"No, because I hold an EU citizenship", "No, because I have a permit", "Yes"}, -1, false},
		{"I am authorized to work here", []string{"I am not authorized to work here", "Other"}, -1, false},
		{"Prefer not to say", []string{"Man", "Woman", "Prefer not to disclose"}, 2, true},
		{"Prefer not to say", []string{"Yes", "No", "I don't wish to answer"}, 2, true},
		{"Prefer not to say", []string{"Yes", "No"}, -1, false},

		// numbers and ranges
		{"8", []string{"0-1 years", "2-4 years", "5-10 years", "10+ years"}, 2, true},
		{"8", []string{"<1 year", "1–3 years", "3–5 years", "5+ years"}, 3, true},
		{"8", []string{"Weniger als 3 Jahre", "3–5 Jahre", "6–8 Jahre", "Mehr als 8 Jahre"}, 2, true},
		{"5", []string{"1-5 years", "5-10 years"}, -1, false}, // both contain it
		{"8 years", []string{"8 weeks", "8 months"}, -1, false},
		{"8", []string{"5 years or less", "6 to 9 years", "10 to 15 years", "16 years +"}, 1, true},
		{"8", []string{"Yes", "No"}, -1, false},
		{"75000", []string{"Under €60,000", "€60,000–€70,000", "€70,001–€80,000", "Over €80,000"}, 2, true},
		{"75000", []string{"< 60.000 €", "60.000 - 70.000 €", "70.000 - 80.000 €", "> 80.000 €"}, 2, true},
		{"75.000 €", []string{"50-60k", "60-70k", "70-80k"}, 2, true},
		{"75000", []string{"gross annual", "gross monthly"}, -1, false},

		// notice periods
		{"3 months", []string{"Immediately", "1 month", "2 months", "3 months"}, 3, true},
		{"3 Monate", []string{"0 to 1 month", "2 months", "3+ months"}, 2, true},
		{"4 weeks", []string{"1 week", "2 weeks", "1 month"}, -1, false},
		{"Immediately", []string{"No Notice Period (able to start as soon as possible)", "30 days (1 Month)"}, 0, true},

		// language levels
		{"C1", []string{"Basic", "Intermediate", "Fluent", "Native"}, 2, true},
		{"C1", []string{"Grundkenntnisse", "Gute Kenntnisse", "Verhandlungssicher", "Muttersprache"}, 2, true},
		{"C1", []string{"A1-A2", "B1-B2", "C1-C2"}, 2, true},
		{"C1", []string{"Advanced", "Fluent"}, -1, false},
		{"Native", []string{"C2", "Muttersprache"}, 1, true},
		{"B2", []string{"B1 or lower", "B2 or higher"}, 1, true},

		// places
		{"Germany", []string{"Austria", "Remote - Germany"}, 1, true},
		{"Berlin, Germany", []string{"Berlin, State of Berlin, Germany", "Berlin Buch, State of Berlin, Germany", "Berlin, Maryland, United States"}, 0, true},
		{"Berlin, Germany", []string{"Berlin, New Hampshire, United States", "Bernau bei Berlin, Germany"}, -1, false},
		{"Köln, Deutschland", []string{"Koeln, NRW, Germany", "Köln, Germany"}, 1, true},
		{"Germany", []string{"Berlin", "Outside of Germany"}, -1, false},
		{"Software Engineer", []string{"Senior Software Engineer", "Designer"}, -1, false},
		{"C", []string{"C++", "C#", "C"}, 2, true},
	}
	for _, tc := range cases {
		at, ok := Match(tc.want, tc.options)
		if at != tc.at || ok != tc.ok {
			t.Errorf("Match(%q, %q) = %d, %v; want %d, %v", tc.want, tc.options, at, ok, tc.at, tc.ok)
		}
	}
}

func TestMatchValue(t *testing.T) {
	home := Value{Text: "Berlin, Germany", Alt: []string{"Berlin", "Germany", "europe"}}
	for _, c := range []struct {
		options []string
		at      int
	}{
		{[]string{"Berlin", "Munich"}, 0},
		{[]string{"Berlin Office", "Munich Office"}, 0},
		{[]string{"Berlin, New Hampshire, United States"}, -1}, // another Berlin
		{[]string{"Austria", "Germany"}, 1},
		{[]string{"Asia", "Europe"}, 1},
		{[]string{"Paris", "London"}, -1},
	} {
		if at, _, _ := MatchValue(home, c.options); at != c.at {
			t.Errorf("%q = %d, want %d", c.options, at, c.at)
		}
	}
}

// The groups of synonyms are addressed by position.
func TestSynonymGroups(t *testing.T) {
	for word, want := range map[string]int{"ja": groupYes, "nein": groupNo, "i dont wish to answer": groupDecline,
		"deutschland": groupCountries, "deutsch": groupLanguages} {
		if got := synonymGroup(word); got != want {
			t.Errorf("group of %q = %d, want %d", word, got, want)
		}
	}
}

func FuzzMatch(f *testing.F) {
	f.Add("Ja", "Yes", "No")
	f.Fuzz(func(t *testing.T, want, a, b string) {
		if at, ok := Match(want, []string{a, b}); ok != (at >= 0) || at > 1 {
			t.Fatalf("Match = %d, %v", at, ok)
		}
	})
}
