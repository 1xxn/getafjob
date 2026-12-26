package answers

import (
	"context"
	"strings"
	"testing"
	"time"
)

// ask runs one question through the rules.
func ask(k Knowledge, q Question) *Answer {
	got, _ := Solve(context.Background(), []Solver{Derived{Now: func() time.Time { return today }}}, k, []Question{q})
	return got[0]
}

// with is the applicant with changed facts: "key=value", an empty value removes the fact.
func with(changes ...string) Knowledge {
	k := applicant()
	for _, c := range changes {
		key, v, _ := strings.Cut(c, "=")
		switch key {
		case "job":
			k.Job.Location = v
		case "posting":
			k.Job.Description = v
		case "company":
			k.Job.Company = v
		case "source":
			k.Job.Source = v
		case "language":
			k.Job.Language = v
		default:
			if v == "" {
				delete(k.Facts, key)
			} else {
				k.Facts[key] = v
			}
		}
	}
	return k
}

type wording struct {
	label   string
	options string // separated by "|"; empty: a text field
	want    string // empty: stays open
	changes []string
}

func check(t *testing.T, cases []wording) {
	t.Helper()
	for _, c := range cases {
		q := Question{Label: c.label, Input: "text", Required: true}
		if c.options != "" {
			q.Input, q.Options = "radio", strings.Split(c.options, "|")
		}
		a := ask(with(c.changes...), q)
		if got := value(a); got != c.want {
			t.Errorf("%q %v = %q, want %q", c.label, c.changes, got, c.want)
		}
		if a != nil && a.Basis == "" {
			t.Errorf("%q has no basis", c.label)
		}
	}
}

const yn = "Yes|No"

func TestWorkRights(t *testing.T) {
	check(t, []wording{
		{"Are you legally authorized to work in Germany?", yn, "Yes", nil},
		{"Do you have the right to work in the UK?", yn, "No", nil},
		{"Do you have the right to work in the UK?", yn, "Yes", []string{"work.work_countries=EU; United Kingdom"}},
		{"Are you authorized to work in the United States?", yn, "No", nil},
		{"Are you legally authorized to work in the US?", yn, "No", nil},
		{"Will you now or in the future require sponsorship to work in the United States?", yn, "Yes", nil},
		{"Will you now or in the future require sponsorship for employment visa status?", yn, "No", nil},
		{"Will you now or in the future require sponsorship for employment visa status?", yn, "Yes", []string{"job=Austin, TX, United States"}},
		{"Will you now or in the future require sponsorship for employment visa status?", yn, "No", []string{"job=Remote"}}, // from home
		{"Will you now or in the future require sponsorship for employment visa status?", yn, "", []string{"job=Remote", "posting=You must be based in the United States."}},
		{"Are you authorised to work in Germany without sponsorship?", yn, "Yes", nil},
		{"Are you authorized to work in the U.S. without sponsorship?", yn, "No", nil},
		{"We cannot provide visa sponsorship. Are you authorised to work in your current country of residence without sponsorship?", yn, "Yes", []string{"job=London"}},
		{"Can you confirm that you are legally authorized to work in your country of residence and do not require visa sponsorship?", yn, "Yes", nil},
		{"Do you require a visa and/or work permit to work in the Netherlands or Belgium?", yn, "No", nil},
		{"Do you have the legal right to work in the country this role is based?", "Yes|No, I require sponsorship/work permit|Yes, but I will require sponsorship later", "Yes", nil},
		{"Work Authorization", "I am authorized to work for any employer in the country of this position|I require/will require sponsorship|My status is limited to one employer", "I am authorized to work for any employer in the country of this position", nil},
		{"Work Authorization", "I am authorized to work for any employer in the country of this position|I require/will require sponsorship|My status is limited to one employer", "I require/will require sponsorship", []string{"job=New York"}},
		{"What is your right to work in Germany?", "I'm an EU/EEA or Swiss citizen|I hold permanent residence in Germany|I would need a new visa", "I'm an EU/EEA or Swiss citizen", nil},
		{"What is your right to work in Germany?", "I'm an EU/EEA or Swiss citizen|I hold permanent residence in Germany|I would need a new visa", "", []string{"personal.nationality="}},
		{"Are you an EU citizen?", yn, "Yes", nil},
		{"Are you an EU citizen?", yn, "", []string{"personal.nationality="}}, // a permit makes nobody a citizen
		{"Besitzt du eine Arbeitserlaubnis für Deutschland?", "Ja|Nein", "Ja", nil},
		{"Ich habe eine Arbeitserlaubnis für Österreich.", "JA|NEIN", "JA", nil},
		{"Hast du derzeit unbeschränkten Zugang zum österreichischen Arbeitsmarkt?", "Ja|Nein", "Ja", nil},
		{"Are you currently located in Ireland and holding the necessary right to work?", yn, "No", nil},
		{"Will you require visa sponsorship to work in the location you selected in the previous question?", yn, "", nil},
		{"If yes, what type of visa are you on?", "", "N/A", nil}, // a German in Germany
		{"If yes, what type of visa are you on?", "", "", []string{"personal.nationality=Indian", "work.work_countries=Germany"}},
		{"Until when is your current visa valid?", "", "", []string{"personal.nationality=Indian", "work.work_countries=Germany"}},
		{"In what countries do you have the unrestricted right to work?", "", "EU, EEA and Switzerland", nil},
		{"Please share more about your right to work.", "", "", nil},
		// Every U.S. person may work in the US, and the user said where they may work.
		{"Are you a U.S. person?", yn, "No", nil},
		{"Are you a U.S. person?", yn, "", []string{"work.work_countries="}},
		{"Are you a U.S. person?", yn, "", []string{"work.work_countries=EU;United States"}},
		{"Are you a U.S. citizen, permanent resident or refugee?", yn, "No", nil},
		{"Are you a U.S. citizen, permanent resident or refugee?", yn, "", []string{"work.work_countries=EU;United States"}},
		{"Are you a U.S. citizen?", yn, "No", nil},
		{"Are you a citizen of the United Kingdom?", yn, "No", nil},
		{"Are you a citizen of the United Kingdom?", yn, "", []string{"personal.nationality="}},
		{"Are you a citizen of the United Kingdom?", yn, "", []string{"personal.nationality=German, British"}},
		{"Are you a national of a NATO member country?", yn, "Yes", nil},
		{"Are you a national of a NATO member country?", yn, "No", []string{"personal.nationality=Austrian"}},
		{"Are you a national of an EU country?", yn, "No", []string{"personal.nationality=Indian"}},
		{"Are you a citizen or resident of Cuba, Iran or Syria?", yn, "No", nil},
		{"Are you a citizen or resident of Cuba, Iran or Syria?", yn, "", []string{"personal.nationality=German, Iranian"}},
		{"Are you a citizen or resident of Cuba, Iran or Syria?", yn, "", []string{"personal.nationality="}},
		{"Do you hold another citizenship besides Cuba, Iran or Syria?", yn, "", nil},
		{"Are you a foreign person of an embargoed country?", yn, "No", nil},
		{"What is your right to work status in Germany?", "", "Citizen of Germany, no visa or sponsorship needed", nil},
		{"What is your right to work status in France?", "", "EU citizen (Germany), no visa or sponsorship needed", nil},
		{"What is your right to work status in Germany?", "", "", []string{"personal.nationality=Indian", "work.work_countries=Germany"}},
		{"What is your right to work status in the United States?", "", "", nil},
		{"Hast du für das Land, in dem du derzeit wohnst, eine dauerhafte Arbeitserlaubnis?", "Ja|Nein", "Ja", nil},
		{"Hast du für das Land, in dem du derzeit wohnst, eine dauerhafte Arbeitserlaubnis?", "Ja|Nein", "", []string{"personal.nationality=Indian", "work.work_countries=Germany"}},
		{"Your right to work in the UK", "British citizen|Skilled worker visa|I am not currently authorised to work in the UK|Other", "I am not currently authorised to work in the UK", nil},
		{"Do you have the right to work in New Zealand?", "NZ citizen or resident|Work visa|Would need sponsorship", "Would need sponsorship", nil},
		{"Which describes your right to work in the UK?", "I have the unrestricted right|I have it but may require sponsorship later|I require sponsorship to work in the UK", "I require sponsorship to work in the UK", nil},
		{"Work authorization in the country of the role", "I am authorized (citizen, permanent resident etc)|I require sponsorship now or later|Unknown", "I am authorized (citizen, permanent resident etc)", nil},
		{"Work authorization in the country of the role", "I am a citizen|I have a work permit|I require sponsorship", "", []string{"personal.nationality=Indian", "work.work_countries=Germany"}},
		{"Your authorization to work in the country where you live. Please choose what applies.", "I am authorized to work due to my nationality|I have a valid work permit and need no sponsor|I am not authorized and need a visa", "I am authorized to work due to my nationality", nil},
		{"Is your work authorization linked to an H-1B or another work visa?", yn, "No", nil},
		{"If yes, is your work authorization linked to an H-1B, TN or STEM OPT visa?", yn, "No", []string{"job=Torrance"}},
		{"What is your employment eligibility?", "U.S. citizen|Non-citizen allowed to work for any employer|Non-citizen seeking work authorization", "Non-citizen seeking work authorization", []string{"job=New York"}},
		{"Will you need visa sponsorship in the country of this position?", yn, "Yes", []string{"job=Honduras"}},
		{"Is your work authorization linked to an H-1B or another work visa?", yn, "", []string{"personal.nationality=Indian", "work.work_countries=Germany"}},
		{"Will you now or in the future require visa sposorship?", yn, "No", nil}, // written like that
		{"Are you authorized to work in the country you plan to work from?", yn, "Yes", []string{"job=Remote"}},
		{"Are you authorized to work in the country where the job is located?", yn, "Yes", []string{"job=Remote"}},
		{"Are you authorized to work in the country where the job is located?", yn, "", []string{"job=Remote", "posting=Remote within the US only."}},
		// A permit for Germany alone.
		{"Are you authorized to work in Germany?", yn, "Yes", []string{"work.work_countries=Germany", "personal.nationality=Indian"}},
		{"Do you have an EU passport or a valid work permit?", yn, "Yes", []string{"work.work_countries=Germany", "personal.nationality=Indian"}},
		{"Do you have the right to work in the European Union?", yn, "", []string{"work.work_countries=Germany", "personal.nationality=Indian"}},
		{"Are you authorized to work in France?", yn, "No", []string{"work.work_countries=Germany", "personal.nationality=Indian"}},
		{"Are you an EU citizen?", yn, "No", []string{"work.work_countries=Germany", "personal.nationality=Indian"}},
		// Nothing known: nothing said.
		{"Are you legally authorized to work in Germany?", yn, "", []string{"work.work_countries=", "personal.nationality="}},
		{"Are you legally authorized to work in Germany?", yn, "Yes", []string{"work.work_countries="}}, // from the nationality
		{"Are you authorized to work in the United States?", yn, "", []string{"work.work_countries="}},
	})
}

func TestSalary(t *testing.T) {
	check(t, []wording{
		{"What are your salary expectations (annual gross base salary in EUR)?", "", "75000", nil},
		{"Salary expectation", "", "75000 EUR gross per year", nil},
		{"Gehaltsvorstellung", "", "75000 EUR brutto pro Jahr", nil},
		{"What is your expected monthly base salary in EUR gross?", "", "6250", nil},
		{"Bitte geben Sie uns Ihren Gehaltswunsch bekannt (brutto/Monat)", "", "6250 EUR", nil},
		{"What are your monthly gross salary expectations (in USD)?", "", "6700 USD", nil},
		{"What are your salary expectations in GBP?", "", "63000 GBP gross per year", nil},
		{"What is your expected annual salary (GBP, gross)? Please put numbers only.", "", "63000", nil},
		{"What are your hourly salary expectations in USD?", "", "39 USD", nil},
		{"What are your salary expectations in dirhams (AED)?", "", "", nil}, // no rate for it
		{"What is your current salary?", "£50,000 - £60,000|£60,000 - £70,000", "", nil},
		{"What is your salary expectation?", "", "75000 EUR gross per year", []string{"job=London, United Kingdom"}},
		{"What is your annual salary expectation?", "", "75000 EUR gross per year", []string{"job=Zürich, Schweiz"}},
		{"What is your salary expectation?", "Under 70,000|70,000 - 90,000|Over 90,000", "Under 70,000", []string{"job=Zürich, Schweiz"}},
		{"What is your current salary?", "", "Not stated. I expect 75000 EUR gross per year.", nil},
		{"Expected salary / day rate", "", "75000 EUR gross per year", nil},
		{"Expected day rate", "", "", nil},
		{"Wat is je salarisindicatie? (bruto per maand)", "", "6250 EUR", nil},
		{"What is your expected day rate (in euros)?", "", "", nil},
		{"What are your salary expectations?", "< 60.000 €|60.000 - 70.000 €|70.000 - 75.000 €|75.000 - 80.000 €|> 80.000 €", "75.000 - 80.000 €", nil},
		{"What are your salary expectations?", "$60,000 - $80,000|$80,000 - $100,000", "$80,000 - $100,000", nil},
		{"What is your target gross annual salary in euros?", "Under €80,000|€80,000–€90,000|Over €90,000", "Under €80,000", nil},
		{"Select the currency for your salary expectation.", "USD|EUR|GBP", "EUR", nil},
		{"Are you comfortable with the salary range listed in the job description?", yn, "", nil},
		{"Salary expectation", "", "70000-80000 EUR gross per year", []string{"work.salary_expectation=70-80k"}},
		{"Wie ist Dein gewünschtes Jahresbruttoeinkommen?", "", "75000 EUR", nil},
		{"Salary expectation in EUR (number only)", "", "80000", []string{"work.salary_expectation=70-80k"}},
		{"Salary expectation", "", "", []string{"work.salary_expectation=5000 per month"}},
	})
}

// Somebody who names no number says so where words are taken; a field that needs a number waits for them.
func TestSalaryNegotiable(t *testing.T) {
	k := newcomer()
	k.Facts["work.salary_expectation"] = "negotiable"
	for _, c := range []struct {
		q    Question
		want string
	}{
		{Question{Label: "What are your salary expectations?", Required: true}, "Negotiable"},
		{Question{Label: "Wie hoch ist deine Gehaltsvorstellung?", Required: true}, "Verhandelbar"},
		{Question{Label: "Salary expectation", Input: "number", Required: true}, ""},
		{Question{Label: "What are your salary expectations?", Options: []string{"50-60k", "60-70k", "Negotiable"}, Required: true}, "Negotiable"},
		{Question{Label: "What are your salary expectations?", Options: []string{"50-60k", "60-70k"}, Required: true}, ""},
		{Question{Label: "What is your current salary?", Required: true}, ""},
	} {
		got := ""
		if a := ask(k, c.q); a != nil {
			got = a.Value
		}
		if got != c.want {
			t.Errorf("%s %v: %q, want %q", c.q.Label, c.q.Options, got, c.want)
		}
	}
}

func TestStartAndNotice(t *testing.T) {
	const terms = "Available immediately|1 week|2 weeks|1 month|2 months|3 months|More than 3 months"
	check(t, []wording{
		{"What is your notice period?", "", "3 months", nil},
		{"Wie lange ist deine Kündigungsfrist?", "", "3 Monate", nil},
		{"Please indicate your notice period in months", "", "3", nil},
		{"Notice period", terms, "3 months", nil},
		{"Notice period", terms, "1 month", []string{"work.notice_period=4 weeks"}},
		{"Notice period", terms, "Available immediately", []string{"work.notice_period=none"}},
		{"Notice period", terms, "", []string{"work.notice_period=6 weeks"}},
		{"Notice Period", "Less than 15 days|30 Days|45 Days|60 Days|More than 60 Days", "More than 60 Days", nil},
		{"What is your notice period?", "0 to 1 month|2 months|3+ months", "3+ months", nil},
		{"When can you start?", "", "1 April 2027", nil},
		{"Verfügbar ab", "", "01.04.2027", nil},
		{"What is your earliest start date? (DD/MM/YYYY)", "", "01/04/2027", nil},
		{"Kündigungsfrist / frühestmöglicher Eintrittstermin", "", "3 Monate, verfügbar ab 01.04.2027", nil},
		{"What is your notice period? When can you start?", "", "3 months. 1 April 2027", nil},
		{"When can you start?", "", "1 April 2027", []string{"work.earliest_start="}}, // three months from today, next first
		{"When can you start?", "", "immediately", []string{"work.earliest_start=", "work.notice_period=none"}},
		{"When can you start?", "", "", []string{"work.earliest_start=", "work.notice_period="}},
		{"Wie lange ist deine Kündigungsfrist?", "", "3 Monate zum Quartalsende", []string{"work.notice_period=3 Monate zum Quartalsende"}},
		{"When did you start to code?", "", "", nil},
		{"Are you available for an internship lasting at least 4 months?", yn, "", nil},
	})
	if a := ask(applicant(), Question{Label: "Verfügbar ab", Input: "date"}); value(a) != "2027-04-01" {
		t.Errorf("date field = %q", value(a))
	}
}

func TestSpokenLanguages(t *testing.T) {
	const cefr = "A1|A2|B1|B2|C1|C2"
	check(t, []wording{
		{"Wie gut sind deine Deutschkenntnisse?", cefr, "C2", nil},
		{"Wie gut sind deine Englischkenntnisse?", cefr, "C1", nil},
		{"Deutschkenntnisse", cefr + "|Muttersprache", "Muttersprache", nil},
		{"What is your level of English?", "Basic|Intermediate|Upper Intermediate|Advanced|Fluent|Native", "Advanced", nil},
		{"What is your level of proficiency in English?", "Native or bilingual proficiency|Full professional working proficiency|Professional working proficiency|Limited working proficiency|None", "Full professional working proficiency", nil},
		{"Wie schätzt du deine Englischkenntnisse ein?", "Muttersprache (C2)|Verhandlungssicher (C1)|Fließend (B1,B2)|Anfänger (A1,A2)", "Verhandlungssicher (C1)", nil},
		{"Sprachkenntnisse Deutsch", "keine Kenntnisse|min. A1|min. B1|min. C1|Muttersprachler", "Muttersprachler", nil},
		{"Do you speak German?", yn, "Yes", nil},
		{"Do you speak native-level German and fluent English?", yn, "Yes", nil},
		{"Do you speak at least B2 French?", yn, "No", nil}, // two languages listed, French is none of them
		{"Do you speak French?", yn, "", nil},               // a little would be no news
		{"Are you fluent in Spanish and English?", yn, "No", nil},
		{"Ist dein Englisch mindestens auf C2 Niveau?", "Ja|Nein", "Nein", nil},
		{"Which languages do you speak fluently?", "", "German (native), English (C1)", nil},
		{"What is your level of German?", "", "native", nil},
		{"What programming language can you confidently code in?", "", "Go, TypeScript, Python", nil},
		{"Do you have a German work permit?", yn, "Yes", nil}, // no language question
	})
	if a := ask(applicant(), Question{Label: "Which languages do you speak fluently?", Input: "checkbox_group", Options: []string{"English", "French", "German"}}); value(a) != "English; German" {
		t.Errorf("languages = %q", value(a))
	}
}

func TestPlaces(t *testing.T) {
	check(t, []wording{
		{"Current location", "", "Berlin, Germany", nil},
		{"In welcher Stadt lebst du im Moment?", "", "Berlin", nil},
		{"What is your current country of residence?", "", "Germany", nil},
		{"Which country do you currently reside in?", "Austria|Germany|Poland", "Germany", nil},
		{"Country of residence", "Austria|Poland|Not Listed", "Not Listed", nil},
		{"Where are you currently located?", "Within the EU|UK|None of the above", "Within the EU", nil},
		{"Are you currently located in the United States?", yn, "No", nil},
		{"Are you based in the UK or EU?", yn, "Yes", nil},
		{"Are you located in the Americas or Europe?", yn, "Yes", nil},
		{"How did you hear about us in the city?", yn, "", nil},
		{"Are you based in Berlin?", yn, "Yes", nil},
		{"Do you live in Munich?", yn, "No", nil},
		{"Are you based in or near Potsdam?", yn, "Yes", nil}, // a commute
		{"Are you based in Hamburg or willing to relocate?", yn, "Yes", nil},
		{"Are you based in Hamburg or willing to relocate?", yn, "No", []string{"work.willing_to_relocate=false"}},
		{"Are you based in Hamburg or willing to relocate?", yn, "", []string{"work.willing_to_relocate="}},
		{"Do you live near our office?", "Yes, I live nearby|I would relocate|No, I only want to work remotely", "", []string{"job=Hamburg", "work.willing_to_relocate=false"}},
		{"Are you willing to relocate to San Francisco?", yn, "Yes", nil}, // willing, but not allowed to work there
		{"Do you live in the city where this role is based?", "Yes|No, but I am considering relocation|No, and I would prefer not to relocate", "No, but I am considering relocation", []string{"job=Wien, Österreich"}},
		{"Wohnst du bereits in München? Falls nicht, bist du bereit, nach München zu ziehen?", "Ja, ich wohne in München.|Nein, aber ich bin bereit, nach München zu ziehen.|Nein, und ich plane aktuell keinen Umzug.", "Nein, aber ich bin bereit, nach München zu ziehen.", nil},
		{"Where are you based? Are you willing to relocate to Hamburg?", "", "Berlin, Germany. Yes", nil},
		{"What is your preferred work location?", "Berlin|Hamburg|Remote", "Berlin", nil},
		{"Which location are you applying for?", "Berlin, Germany|Hamburg, Germany", "Hamburg, Germany", []string{"job=Hamburg"}},
		{"Gewünschter Arbeitsort", "Hamburg|Köln|Remote", "Remote", []string{"job=Deutschland"}},
		{"Do you live in one of the following states: Alabama, Kansas or Ohio?", yn, "", nil},
		{"Where is your emergency contact based?", "", "", nil},
		{"Country of birth", "Austria|Germany", "", nil},
		{"I understand that these questions are for U.S.-based applicants only.", yn, "", nil},
	})
}

func TestOfficeAndTravel(t *testing.T) {
	check(t, []wording{
		{"Can you work 3 days per week in our Berlin office?", yn, "Yes", nil},
		{"Can you work 4 days per week in our Berlin office?", yn, "No", nil},
		{"Being present in our Berlin office every weekday is important. Can you accommodate this?", yn, "No", nil},
		{"Are you willing to work from the office two days a week?", yn, "Yes", nil},
		{"Are you willing to work from the office two days a week?", yn, "", []string{"work.office_days="}},
		{"Bist du bereit, mindestens 3 Tage pro Woche im Büro in Berlin zu arbeiten?", "Ja|Nein", "Ja", nil},
		{"Can you work 4 days from the office and 1 day per week from home?", yn, "No", nil},
		{"We work hybrid, 3 days in the office and 2 days remotely. Does this work for you?", yn, "Yes", nil},
		{"Our hybrid model asks for 2 days per week in Hamburg. Can you commute or relocate?", yn, "Yes", nil},
		{"Our hybrid model asks for 2 days per week in Hamburg. Can you commute or relocate?", yn, "No", []string{"work.willing_to_relocate=false"}},
		{"Are you open to hybrid work?", yn, "", []string{"job=Hamburg", "work.willing_to_relocate=false"}},
		{"Are you open to hybrid work?", yn, "Yes", nil},
		{"Are you willing to travel up to 10% of the time?", yn, "Yes", nil},
		{"Are you willing to travel up to 50% of the time?", yn, "No", nil},
		{"How often are you willing to travel for business?", "50% or more|Between 25% and 50%|I am not willing to travel", "Between 25% and 50%", nil},
		{"How often are you willing to travel for business?", "50% or more|Between 25% and 50%|I am not willing to travel", "I am not willing to travel", []string{"work.travel=0"}},
		{"Last name as per your travel passport", "", "Mustermann", nil},
		{"Are you comfortable working in a remote setting?", yn, "Yes", nil},
	})
}

func TestEmployers(t *testing.T) {
	check(t, []wording{
		{"Have you ever worked at Example Corp before?", yn, "No", nil},
		{"Have you previously worked for us?", yn, "No", nil},
		{"Have you previously been employed by Muster IT or one of its subsidiaries?", yn, "Yes", []string{"company=Muster IT AG"}},
		{"Do you currently or have you previously worked for Example Corp?", "No|Yes, currently|Yes, previously", "No", nil},
		{"Have you been employed by Example Corp?", "I was never employed at Example Corp|Example Corp|Example Corp Ltd", "I was never employed at Example Corp", nil},
		{"Have you previously been employed by Example Corp?", "I was never employed at Example Corp|Example Corp SE|Example Corp Ltd", "I was never employed at Example Corp", nil},
		{"Have you applied to Example Corp before?", yn, "", nil}, // only what was sent from here is known
		{"Do you have experience working with Example Corp products?", yn, "", nil},
		{"Do you have relatives who worked at Example Corp before?", yn, "", nil},
		{"What is the name of your current employer?", "", "Beispiel Software GmbH", nil},
		{"Current / Most Recent Job Title", "", "Senior Software Engineer", nil},
		{"Aktueller Arbeitgeber", "", "Beispiel Software GmbH", nil},
		{"Why are you interested in this position?", "", "", nil},
		{"Will you require employer sponsorship?", yn, "No", nil},
		{"What was your previous company's biggest challenge?", "", "", nil},
	})
	k := applicant()
	k.Applied = []string{"Example Corp GmbH"}
	if a := ask(k, Question{Label: "Have you applied to Example Corp before?", Input: "radio", Options: []string{"Yes", "No"}}); value(a) != "Yes" || a.Basis != "applied" {
		t.Errorf("applied before = %+v", a)
	}
}

func TestExperience(t *testing.T) {
	check(t, []wording{
		{"How many years of professional experience do you have?", "", "8", nil},
		{"How many years of relevant experience do you have?", "Less than 2|2-5|5+", "5+", nil},
		{"Berufserfahrung in Jahren", "weniger als 1 Jahr|1–3 Jahre|3–5 Jahre|5–10 Jahre|mehr als 10 Jahre", "5–10 Jahre", nil},
		{"How many years of experience do you have with Go?", "", "4", nil}, // the position that names it, not the total
		{"How many years of experience do you have with TypeScript?", "0-1 years|2-4 years|5-7 years", "2-4 years", nil},
		{"How many years of experience do you have with Power BI?", "", "", nil},
		{"How many years of experience do you have with Docker?", "", "", nil}, // a skill no position names
		{"How many years of experience do you have with Go and Rust?", "", "", nil},
		{"How many years of leadership experience do you have?", "", "", nil},
		{"Do you have at least 5 years of experience as a Software Engineer?", yn, "Yes", nil},
		{"Do you have at least 5 years of experience with Go?", yn, "", nil},
		{"Do you have at least 15 years of experience with Go?", yn, "No", nil}, // more than the whole career
		{"Do you have experience with TypeScript?", yn, "Yes", nil},
		{"Hast du Erfahrung mit Kubernetes?", "Ja|Nein", "Ja", nil},
		{"Do you have experience with K8s?", yn, "Yes", nil},
		{"Do you have experience with Rust?", yn, "", nil}, // not in the profile: no is not certain
		{"Do you have experience with Docker and Kubernetes?", yn, "Yes", nil},
		{"Do you have experience with Docker and Podman?", yn, "", nil},
		{"Do you have experience with Docker or Podman?", yn, "Yes", nil},
		{"Do you have professional experience with Docker?", yn, "", nil}, // no position names it
		{"Do you have professional experience with Go?", yn, "Yes", nil},
		{"Do you have experience with Go in embedded systems?", yn, "", nil},
		{"Do you have experience managing a team of Go developers?", yn, "", nil},
		{"Have you worked in the automotive industry?", yn, "", nil},
	})
	if a := ask(applicant(), Question{Label: "Which of these have you used in production?", Input: "checkbox_group", Options: []string{"Kubernetes", "Docker", "Pulumi", "Terraform (what we use)", "None"}}); value(a) != "Kubernetes; Terraform (what we use)" {
		t.Errorf("tools = %q", value(a))
	}
}

// A student job is no professional experience, unless the user states another number.
func TestExperienceWithoutStudentJobs(t *testing.T) {
	k := newcomer()
	k.Work = []Station{{Name: "Beispiel AG", Title: "Backend Engineer", Start: "2020-01", End: "2023-12", Bullets: []string{"Services in Go"}},
		{Name: "Beispiel Labor GmbH", Title: "Werkstudent Backend", Start: "2017-01", End: "2019-12", Bullets: []string{"Tests in Go"}}}
	k.Skills = []string{"Go"}
	for _, q := range []string{"How many years of professional experience do you have?", "How many years of experience do you have with Go?"} {
		if a := ask(k, Question{Label: q, Required: true}); a == nil || a.Value != "4" {
			t.Errorf("%s: %+v", q, a)
		}
	}
}

func TestEducation(t *testing.T) {
	check(t, []wording{
		{"Highest level of education?", "", "Master, Computer Science", nil},
		{"Höchster Bildungsabschluss", "Abitur|Ausbildung|Bachelor|Master|Promotion", "Master", nil},
		{"What is your highest level of education?", "Bachelor|Master|Diplom|PhD", "Master", nil},
		{"Do you have a Bachelor's degree?", yn, "Yes", nil},
		{"Do you have a PhD?", yn, "", nil},
		{"Do you hold a law degree?", yn, "", nil},
		{"Are you currently enrolled as a student?", yn, "No", nil},
		{"Field of study", "", "Computer Science", nil},
		{"What was your final grade?", "", "1.7 (German scale, 1.0 is the best grade)", nil},
	})
}

func TestHeardFrom(t *testing.T) {
	const list = "LinkedIn|StepStone|Company website|Friend|Other"
	check(t, []wording{
		{"How did you hear about us?", "", "Company website", nil},
		{"Wie bist du auf uns aufmerksam geworden?", "", "Karriereseite des Unternehmens", nil},
		{"How did you hear about us?", list, "Company website", nil},
		{"How did you hear about us?", list, "LinkedIn", []string{"source=linkedin"}},
		{"How did you hear about us?", list, "Friend", []string{"work.heard_from=Friend"}},
		{"How did you hear about us?", "LinkedIn Jobs|LinkedIn Post|LinkedIn InMail|Other", "LinkedIn Jobs", []string{"source=linkedin"}},
		{"Wie bist du auf uns aufmerksam geworden?", "Karrieremesse|Jobbörse|LinkedIn|Sonstiges", "Jobbörse", []string{"source=arbeitnow"}},
		{"How did you hear about us?", "Career fair|News website|Friend|Other", "Other", nil},
		{"How did you hear about us?", "Career fair|Friend", "", nil},
		{"Were you referred by an employee?", yn, "No", nil},
		{"Were you referred by an employee?", yn, "", []string{"work.heard_from=An employee"}},
		{"Who referred you to us?", "", "N/A", nil},
		{"How did you find out about the bug, and what did you do?", "", "", nil},
	})
}

func TestPersonalData(t *testing.T) {
	check(t, []wording{
		{"First", "", "Max", nil},
		{"Vor- und Nachname", "", "Max Mustermann", nil},
		{"E-Mail-Adresse", "", "max@example.org", nil},
		{"Address", "", "Musterstr. 12, 10115 Berlin, Germany", nil},
		{"Date of birth (DD/MM/YYYY)", "", "17/05/1992", nil},
		{"Geburtsdatum", "", "17.05.1992", nil},
		{"Nationality", "Austrian|French|German|Polish", "German", nil},
		{"Staatsangehörigkeit", "Deutschland|Frankreich|Österreich", "Deutschland", nil},
		{"Anrede", "Frau|Herr|Divers", "Herr", nil},
		{"Are you at least 18 years of age?", yn, "Yes", nil},
		{"Are you at least 18 years of age?", yn, "Yes", []string{"personal.birth_date="}}, // from a career of eight years
		{"Hast du einen Führerschein?", "Ja|Nein", "Ja", nil},
		{"Gender", "Male|Female|I don't wish to answer", "I don't wish to answer", nil},
		{"Gender", "Male|Female", "", nil},
		{"Do you have a disability?", "Yes|No|I don't wish to answer", "I don't wish to answer", nil},
		{"Do you have a disability?", yn, "", nil},
		{"Name of your emergency contact", "", "", nil},
		{"Please describe a project and link your GitHub profile", "", "", nil},
		{"Have you been convicted of a crime?", yn, "", nil},
		{"Passport number", "", "", nil},
	})
	// An optional field gets no personal data that only a few forms need.
	for _, l := range []string{"Date of birth", "Nationality", "Gender"} {
		if a := ask(applicant(), Question{Label: l, Input: "text"}); a != nil {
			t.Errorf("optional %q = %q", l, a.Value)
		}
	}
	// Street and house number of one page.
	k := applicant()
	got, _ := Solve(context.Background(), []Solver{Derived{}}, k, []Question{{Label: "Straße", Input: "text"}, {Label: "Hausnummer", Input: "text"}})
	if value(got[0]) != "Musterstr." || value(got[1]) != "12" {
		t.Errorf("street = %q, number = %q", value(got[0]), value(got[1]))
	}
	if a := ask(k, Question{Label: "First", Section: "Reference", Input: "text"}); a != nil {
		t.Errorf("first name of a reference = %q", a.Value)
	}
}

// Every rule must cope with an empty profile and with odd questions.
func TestNothingKnown(t *testing.T) {
	d := Derived{Now: func() time.Time { return today }}
	for _, l := range []string{"Salary expectation", "Notice period", "Where are you based?", "Are you authorized to work in Germany?", "Do you speak German?", "How did you hear about us?",
		"Have you worked here before?", "Highest degree", "Years of experience", "", "?", "???", "1 2 3", "Do you have experience with", "Nationality", "Can you work 3 days a week in the office?"} {
		for _, in := range []string{"text", "radio", "checkbox", "checkbox_group", "date", "file", "combobox"} {
			q := Question{Label: l, Input: in, Required: true}
			if in == "radio" || in == "checkbox_group" {
				q.Options = []string{"Yes", "No", ""}
			}
			got, err := d.Solve(context.Background(), Knowledge{}, []Question{q})
			if err != nil || got[0] != nil {
				t.Errorf("%q (%s) = %+v, %v", l, in, got[0], err)
			}
		}
	}
}

func BenchmarkPage(b *testing.B) {
	qs := []Question{{Label: "Are you legally authorized to work in Germany?", Input: "radio", Options: []string{"Yes", "No"}}, {Label: "What are your salary expectations?", Input: "text"},
		{Label: "Can you work 3 days per week in our Berlin office?", Input: "radio", Options: []string{"Yes", "No"}}, {Label: "How many years of experience do you have with Go?", Input: "text"},
		{Label: "Tell us about a technical problem you solved and what you learned from it.", Input: "textarea"}}
	var page []Question
	for range 6 {
		page = append(page, qs...)
	}
	k := applicant()
	for b.Loop() {
		_, _ = Derived{}.Solve(context.Background(), k, page)
	}
}
