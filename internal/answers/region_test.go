package answers

import "testing"

func TestRegions(t *testing.T) {
	const states = "California|New York|Texas|Outside the United States"
	us := []string{"personal.country=United States", "personal.city=Boston"}
	check(t, []wording{
		{"State", "", "Berlin", nil},
		{"Province/State", "", "Bavaria", []string{"personal.city=Nürnberg"}},
		{"Bundesland", "", "Bayern", []string{"personal.city=München"}},
		{"What state are you located in?", "", "Berlin, Germany", nil},
		{"State", "", "", []string{"personal.city=Kleinkleckersdorf"}},
		{"In which US state are you located?", "", "None, I live in Germany", nil},
		{"In which US state are you located?", "", "", us},
		{"Which state do you reside in?", states, "Outside the United States", nil},
		{"Which state do you reside in?", "California|New York|Texas", "", nil},
		{"Do you live in one of the following states? Alabama, Alaska, Kansas or Maine", yn, "No", nil},
		{"Do you live in one of the following states? Alabama, Alaska, Kansas or Maine", yn, "", us},
		{"What is the state of your current project?", "", "", nil},
		{`Zip code (Non-U.S. candidates, please enter "00000")`, "", "00000", nil},
		{`Zip code (Non-U.S. candidates, please enter "00000")`, "", "", append([]string{"personal.postal_code="}, us...)},
		{"Are you based in the Central or Eastern Time Zone?", yn, "No", nil},
		{"Are you available to work Eastern Time hours?", yn, "", nil},
		{"Our core working hours are aligned with CET. Would this work for you?", yn, "Yes", nil},
		{"Our core working hours are aligned with CET. Would this work for you?", yn, "", us},
		{"Can you work evenings until 22:00 CET hours?", yn, "", nil},
		{"What location (city, country, zip code) will you work from?", "", "10115 Berlin, Germany", []string{"job=Remote"}},
		{"What location (city, country) will you work from?", "", "", []string{"job=Paris"}},
	})
}

func TestPlacesFarAway(t *testing.T) {
	stays := []string{"work.willing_to_relocate=false"}
	with := func(job string, more ...string) []string { return append([]string{"job=" + job}, more...) }
	check(t, []wording{
		{"Which office location are you applying for?", "Palo Alto, CA|London, United Kingdom|Zurich, Switzerland", "Zurich, Switzerland", with("Palo Alto; London; Zurich")},
		{"Which office location are you applying for?", "Palo Alto, CA|London, United Kingdom|Zurich, Switzerland", "", with("Palo Alto; London; Zurich", stays...)},
		{"Which location are you applying for?", "Vienna|Graz|Linz", "", with("Vienna; Graz; Linz")}, // three are possible, one must be chosen
		{"Would you need to relocate for this role?", yn, "Yes", with("Lisbon")},
		{"Would you need to relocate for this role?", yn, "No", with("Berlin")},
		{"Would you need to relocate for this role?", yn, "", with("Remote")},
		{"Would you need to relocate for this role?", yn, "Yes", with("Mexico")},
		{"Would you need to relocate for this role?", yn, "", with("Germany")},
		{"Do you require relocation?", "No, I don't|Yes, and I am willing to relocate|Yes, but I am not willing to relocate", "Yes, and I am willing to relocate", with("Lisbon")},
		{"Do you require relocation?", "No, I don't|Yes, and I am willing to relocate|Yes, but I am not willing to relocate", "Yes, but I am not willing to relocate", with("Lisbon", stays...)},
		{"Do you require relocation assistance?", yn, "", with("Lisbon")},
		{"We expect people near our Tampa office to come in. Which applies?", "I'm not local to Tampa|I'm local and can come in|I'm local but cannot come in", "I'm not local to Tampa", with("Remote")},
		{"Woon je in de buurt van Utrecht?", "Ja|Nee", "Nee", nil},
		{"Bor du i Sverige?", "Ja|Nej", "Nej", nil},
		{"Wohnst du in Unterfranken?", "Ja|Nein", "", with("Berlin")},
		{"Can you ensure that you will be resident in Germany by the start date?", yn, "Yes", with("Remote, Berlin")},
	})
	for _, c := range []struct{ job, want string }{{"Lyon; Paris", "Lyon; Paris"}, {"Lyon; New York", "Lyon"}} {
		k := applicant()
		k.Job.Location = c.job
		first, second := "Lyon", c.job[6:]
		if v := value(ask(k, Question{Label: "Locations", Input: "checkbox_group", Options: []string{first, second}, Required: true})); v != c.want {
			t.Errorf("%s = %q, want %q", c.job, v, c.want)
		}
	}
}
