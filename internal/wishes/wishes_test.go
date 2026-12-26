package wishes

import (
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/1xxn/getafjob/internal/platform/jobkind"
)

// thursday is the day the test sentences are said.
var thursday = time.Date(2026, 12, 24, 15, 0, 0, 0, time.UTC)

// say writes changes in one line: "titles+Backend Engineer; min_salary=80000".
func say(r Result) string {
	var out []string
	for _, c := range r.Changes {
		s := string(c.Field) + map[Op]string{Add: "+", Drop: "-", Only: "!", Set: "=", Off: "~"}[c.Op] + c.Value
		if c.N != 0 || c.Op == Set && c.Value == "" && (c.Field == OfficeDays || c.Field == Travel) {
			s += fmt.Sprint(c.N)
		}
		if !c.At.IsZero() {
			s += c.At.Format("2006-01-02")
		}
		out = append(out, s)
	}
	slices.Sort(out)
	for _, u := range r.Unknown {
		out = append(out, "?"+u)
	}
	return strings.Join(out, "; ")
}

func TestParse(t *testing.T) {
	for _, c := range []struct{ in, want string }{
		// kinds of employers
		{"Keine Beratungen mehr", "not_kinds+consulting"},
		{"no consultancies", "not_kinds+consulting"},
		{"Keine Zeitarbeit, Beratung oder Agenturen", "not_kinds+agency; not_kinds+consulting; not_kinds+temp_work"},
		{"please stop applying to staffing agencies and consultancies", "not_kinds+consulting; not_kinds+temp_work"},
		{"Bitte keine Rüstung und kein Glücksspiel", "not_kinds+defense; not_kinds+gambling"},
		{"nothing with crypto", "not_kinds+crypto"},
		{"nichts mit Krypto", "not_kinds+crypto"},
		{"Beratungen sind wieder ok", "not_kinds-consulting"},
		{"consultancies are fine again", "not_kinds-consulting"},
		{"Beratungen und Agenturen sind wieder ok", "not_kinds-agency; not_kinds-consulting"},
		{"keine Rufbereitschaft", "not_kinds+on_call"},
		{"no on-call duty", "not_kinds+on_call"},
		{"keine Personalverantwortung", "not_kinds+lead"},
		{"Keine Werkstudentenstellen oder Praktika", "not_kinds+student"},
		{"no startups", "not_kinds+startup"},
		{"keine Bank", "not_kinds+finance"},
		{"keine Banken und Versicherungen", "not_kinds+finance"},
		{"no banks or insurance companies", "not_kinds+finance"},
		{"no companies from the USA", "?USA"},
		// companies
		{"Nicht bei Acme bewerben", "not_companies+Acme"},
		{"don't apply to Acme Robotics", "not_companies+Acme Robotics"},
		{"Nicht zu Muster Bank AG, Acme oder Beispiel GmbH", "not_companies+Acme; not_companies+Beispiel GmbH; not_companies+Muster Bank AG"},
		{"never apply at Globex", "not_companies+Globex"},
		{"Acme ist wieder erlaubt", "?Acme ist wieder erlaubt"},
		// remote and places
		{"nur remote", "places~; remote="},
		{"only remote jobs please", "places~; remote="},
		{"100 % Homeoffice", "places~; remote="},
		{"fully remote", "places~; remote="},
		{"kein Remote", "remote~"},
		{"Auch in Hamburg", "places+Hamburg"},
		{"also in Munich", "places+Munich"},
		{"Lieber München als Berlin", "places+München; places-Berlin"},
		{"Hamburg statt Berlin", "places+Hamburg; places-Berlin"},
		{"Munich instead of Berlin", "places+Munich; places-Berlin"},
		{"nicht mehr in Berlin", "places-Berlin"},
		{"nur Berlin oder Potsdam", "places!Berlin; places!Potsdam"},
		{"im Umkreis von 50 km um Leipzig", "places+Leipzig +50 km"},
		{"within 30 km of Vienna", "places+Vienna +30 km"},
		{"Köln und 40 km Umkreis", "places+Köln +40 km"},
		{"remote in ganz Europa", "regions+EU; remote="},
		{"remote in Germany or Austria", "regions+Austria; regions+Germany; remote="},
		{"überall in Deutschland", "places+Germany"},
		// office, travel, money
		{"höchstens zwei Tage Büro", "office_days=2"},
		{"max. 2 days in the office", "office_days=2"},
		{"nur 1 Tag pro Woche im Büro", "office_days=1"},
		{"three days a week on site at most", "office_days=3"},
		{"keine Reisen", "travel=0"},
		{"no travel", "travel=0"},
		{"höchstens 20 % Reisetätigkeit", "travel=20"},
		{"travel up to 10 percent", "travel=10"},
		{"mindestens 80.000 €", "min_salary=80000"},
		{"ab 80k", "min_salary=80000"},
		{"at least 90k", "min_salary=90000"},
		{"Gehalt ab 75000", "min_salary=75000"},
		{"over €95,000 per year", "min_salary=95000"},
		{"80-90k", "min_salary=80000"},
		{"70 bis 85 tausend Euro", "min_salary=70000"},
		{"6.500 € im Monat", "min_salary=78000"},
		{"Gehalt ist egal", "min_salary~"},
		// how it applies
		{"5 Bewerbungen am Tag", "per_day=5"},
		{"apply to 20 jobs a day", "per_day=20"},
		{"höchstens drei pro Tag", "per_day=3"},
		{"sei wählerischer", "strict="},
		{"be more selective", "strict="},
		{"Nur sehr gute Treffer", "strict="},
		{"only strong matches", "strict="},
		{"mehr Bewerbungen", "strict~"},
		{"Pause", "paused="},
		{"mach Pause bis Montag", "paused=2026-12-28"},
		{"pause until January 7", "paused=2027-01-07"},
		{"Pause für zwei Wochen", "paused=2027-01-07"},
		{"stop everything", "paused="},
		{"Pausiere bis 7.1.", "paused=2027-01-07"},
		{"weiter", "paused~"},
		{"resume", "paused~"},
		{"pause until the moon is full", "?pause until the moon is full"},
		// titles and technologies
		{"auch Data Engineer", "titles+Data Engineer"},
		{"keine Frontend-Stellen", "not_titles+Frontend; titles-Frontend Engineer"},
		{"kein Java, PHP oder .NET", "not_titles+.NET; not_titles+Java; not_titles+PHP; titles-.NET Developer; titles-Java Developer; titles-PHP Developer"},
		{"no Java", "not_titles+Java; titles-Java Developer"},
		{"Senior Go Entwickler", "titles+Senior Go Entwickler"},
		{"nur noch Platform Engineer", "titles!Platform Engineer"},
		{"I also want DevOps", "titles+DevOps Engineer"},
		{"Suche auch nach Python", "titles+Python Developer"},
		// language, contract, time
		{"nur deutschsprachige Stellen", "language=de"},
		{"English-speaking jobs only", "language=en"},
		{"kein Deutsch", "language=en"},
		{"nur Festanstellung", "contract=permanent"},
		{"no freelance", "contract=permanent"},
		{"Freelance ist auch ok", "contract=either"},
		{"Teilzeit", "time=part_time"},
		{"30 Stunden pro Woche", "time=part_time"},
		{"only full-time", "time=full_time"},
		// several at once
		{"Nur remote, ab 80k und keine Beratungen", "min_salary=80000; not_kinds+consulting; places~; remote="},
		{"Backend in Hamburg, no agencies, at least 70k", "min_salary=70000; not_kinds+agency; places+Hamburg; titles+Backend Engineer"},
		{"Berlin, Hamburg oder komplett remote", "places+Berlin; places+Hamburg; remote="},
		{"exclude Acme and Globex", "not_companies+Acme; not_companies+Globex"},
		{"Acme und Globex ausschließen", "not_companies+Acme; not_companies+Globex"},
		{"Homeoffice mindestens 3 Tage", "office_days=2; remote="},
		{"kein Gehaltslimit", "min_salary~"},
		{"Reisen ist ok", "travel~"},
		{"nichts unter 65000", "min_salary=65000"},
		{"keine Leitungsfunktion", "not_kinds+lead"},
		{"Senior Backend Engineer (Go), remote DACH", "regions+DACH; remote=; titles+Go Developer; titles+Senior Backend Engineer"},
		// not understood
		{"Keine Überstunden", "?Keine Überstunden"},
		{"bring me a coffee", "?bring me a coffee"},
		{"Berlin mit Hund", "places+Berlin; ?Hund"},
		{"", ""},
	} {
		if got := say(Parse(c.in, Options{Now: thursday})); got != c.want {
			t.Errorf("%q\n got %s\nwant %s", c.in, got, c.want)
		}
	}
}

func TestParseFresh(t *testing.T) {
	for _, c := range []struct{ in, want string }{
		{"Backend oder Plattform, Berlin oder remote, höchstens zwei Tage Büro. Keine Zeitarbeit.",
			"not_kinds+temp_work; office_days=2; places!Berlin; remote=; titles!Backend Engineer; titles!Platform Engineer"},
		{"Backend or platform engineer in Berlin or remote, two days in the office at most, no temp agencies",
			"not_kinds+temp_work; office_days=2; places!Berlin; remote=; titles!Backend Engineer; titles!Platform Engineer"},
		{"Ich suche eine Stelle als Frontend Entwicklerin in Wien, Teilzeit, ab 55.000 Euro",
			"min_salary=55000; places!Wien; time=part_time; titles!Frontend Entwicklerin"},
		{"I'm looking for a data engineering job, remote in Germany, at least 85k", "min_salary=85000; regions!Germany; remote=; titles!Data Engineer"},
		{"Go und Kubernetes, Hamburg hybrid", "office_days=3; places!Hamburg; titles!Go Developer; titles!Kubernetes Engineer"},
		{"DevOps, SRE oder Cloud in München oder Umgebung", "places!München; titles!Cloud Engineer; titles!DevOps Engineer; titles!Site Reliability Engineer"},
	} {
		if got := say(Parse(c.in, Options{Now: thursday, Fresh: true})); got != c.want {
			t.Errorf("%q\n got %s\nwant %s", c.in, got, c.want)
		}
	}
}

func TestApply(t *testing.T) {
	two := 2
	l := Look{Titles: []string{"Backend Engineer"}, Places: []string{"Berlin +50 km", "Hamburg"}, Remote: true, OfficeDays: &two, NotKinds: []jobkind.Kind{jobkind.Consulting}}
	after, done := Apply(l, Parse("Lieber München als Berlin, keine Beratungen, ab 80k", Options{Now: thursday}).Changes)
	if fmt.Sprint(after.Places) != "[Hamburg München]" || after.MinSalary != 80000 || len(done) != 3 { // consultancies were out already
		t.Errorf("after %+v, done %+v", after, done)
	}
	if fmt.Sprint(l.Places) != "[Berlin +50 km Hamburg]" {
		t.Error("Apply changed its input")
	}
	after, _ = Apply(l, Parse("nur Leipzig oder Dresden", Options{Now: thursday}).Changes)
	if fmt.Sprint(after.Places) != "[Leipzig Dresden]" {
		t.Errorf("only: %v", after.Places)
	}
	after, _ = Apply(after, Parse("nur remote", Options{Now: thursday}).Changes)
	if len(after.Places) != 0 || !after.Remote {
		t.Errorf("remote only: %+v", after)
	}
	if _, done = Apply(after, Parse("nur remote", Options{Now: thursday}).Changes); len(done) != 0 {
		t.Errorf("saying it again changes %v", done)
	}
}

func FuzzParse(f *testing.F) {
	for _, s := range []string{"nur remote, ab 80k", "within 50 km of Berlin", "ß€ kein .NET / Java", "|||", "pause bis 31.2."} {
		f.Add(s)
	}
	f.Fuzz(func(_ *testing.T, s string) {
		r := Parse(s, Options{Now: thursday})
		Apply(Look{}, r.Changes)
	})
}
