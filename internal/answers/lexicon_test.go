package answers

import "testing"

func TestTranslated(t *testing.T) {
	for _, c := range []struct{ label, ask, lang string }{
		{"Quel est votre préavis ?", "What is your notice period?", "fr"},
		{"Avez-vous le droit de travailler en Suisse ?", "Are you authorized to work in Switzerland?", "fr"},
		{"Avez-vous besoin d'un visa pour travailler en France ?", "Will you require visa sponsorship to work in France?", "fr"}, // the need, not the right
		{"Beheers je de Nederlandse taal vloeiend? Dit is een vereiste.", "Do you speak Dutch fluently?", "nl"},
		{"Oczekiwania finansowe miesięcznie", "What is your expected monthly salary?", "pl"},
		{"¿Has trabajado antes en Example Corp?", "Have you previously worked for us?", "es"},
		{"¿Has trabajado antes en un banco?", "", ""},                         // another employer
		{"Quel est votre salaire actuel ?", "", ""},                           // not the wish
		{"Rémunération souhaitée (K€)", "", ""},                               // 75, not 75000
		{"Pourquoi souhaitez-vous rejoindre notre entreprise ?", "", ""},      // their own words
		{"Combien d'années d'expérience avez-vous avec Kafka ?", "", ""},      // years with something
		{"Avez-vous le droit de travailler en France ou en Suisse ?", "", ""}, // two countries
		{"What is your notice period?", "", ""}, {"Wie lange ist deine Kündigungsfrist?", "", ""}, {"Are you authorized to work in France?", "", ""},
	} {
		q, lang, ok := translated(Question{Label: c.label}, "Example Corp")
		if ok != (c.ask != "") || ok && (q.Label != c.ask || lang != c.lang) {
			t.Errorf("%q = %q in %q, want %q in %q", c.label, q.Label, lang, c.ask, c.lang)
		}
	}
}

func TestInTongue(t *testing.T) {
	for _, c := range []struct{ value, lang, want string }{
		{"3 months", "fr", "3 mois"}, {"1 month", "es", "1 mes"}, {"6 weeks", "sv", "6 veckor"}, {"3 months", "pl", "3 miesiące"}, {"6 months", "pl", "6 miesięcy"},
		{"1 April 2027", "it", "01/04/2027"}, {"1 April 2027", "sv", "2027-04-01"}, {"Yes", "ro", "Da"}, {"immediately", "nl", "per direct"}, {"Germany", "pt", "Alemanha"},
		{"75000 EUR gross per year", "da", "75000 EUR brutto om året"}, {"Berlin", "fr", "Berlin"}, {"Yes", "", "Yes"},
	} {
		if got := inTongue(c.value, c.lang); got != c.want {
			t.Errorf("%q in %s = %q, want %q", c.value, c.lang, got, c.want)
		}
	}
}

// An option counts for what it says as a whole.
func TestReadPermit(t *testing.T) {
	for _, c := range []struct {
		option string
		asks   int
		want   permitOption
	}{
		{"Yes, I need visa and work permit to work in location that I am applying for", 0, permitOption{needs: true}},
		{"No, I don't need a visa nor work permit in the location that I am applying for", 0, permitOption{free: true}},
		{"I don't need a visa, but I will need a work permit if I am going to change employer", 0, permitOption{later: true}},
		{"No, I need sponsorship now", 1, permitOption{needs: true}},
		{"No, I would not require sponsorship", 1, permitOption{free: true}},
		{"Yes, but I will need sponsorship in the future", 1, permitOption{later: true}},
		{"Yes, no restriction", 1, permitOption{free: true}},
		{"I am not currently authorised to work in the UK", 1, permitOption{none: true}},
		{"Valid visa with permission to work with any employer", 0, permitOption{holder: true}},
		{"Yes", -1, permitOption{needs: true}}, {"Yes", 1, permitOption{free: true}}, {"No", -1, permitOption{free: true}}, {"No", 1, permitOption{none: true}},
		{"Not right now, but in the future yes", -1, permitOption{later: true}},
		{"I love travelling", 0, permitOption{}},
	} {
		if got := readPermit(words(c.option), c.asks); got != c.want {
			t.Errorf("%q = %+v, want %+v", c.option, got, c.want)
		}
	}
}

// One no answers a question with several demands, a yes needs all of them, and what is not understood leaves it open.
func TestDemands(t *testing.T) {
	full := []string{"statement.working_time=full_time", "statement.contract=permanent"}
	check(t, []wording{
		{"This role is full time and in our Berlin office three days a week. Is that fine for you?", yn, "Yes", full},
		{"This role is full time and in our Berlin office five days a week. Is that fine for you?", yn, "No", full},
		{"This role is full time and in our Berlin office three days a week. Is that fine for you?", yn, "", nil}, // no statement
		{"This role is full time and based in London (in-person). Are you comfortable with that?", yn, "No", append([]string{"job=London"}, full...)},
		{"Can you work full time, including every second weekend?", yn, "", full},
		{"Can you work full time and wear a uniform while serving guests?", yn, "", full},
		{"This is a contractor role. Are you interested and eligible to work as a contractor?", yn, "No", full},
		{"This is a contractor role. Are you interested and eligible to work as a contractor?", yn, "Yes", []string{"statement.contract=either"}},
		{"Are you based in Europe and available to travel to our headquarters in Rome occasionally?", yn, "Yes", nil},
		{"Are you based in Spain and willing to travel?", yn, "No", nil},
		{"Are you authorized to work full time in Germany?", yn, "Yes", []string{"statement.working_time=part_time"}}, // about the permit
	})
}
