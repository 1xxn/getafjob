package prose

import "testing"

func TestFirstPerson(t *testing.T) {
	for _, c := range []struct {
		line, language string
		current        bool
		want           string
	}{
		{"Built web applications with TypeScript", English, false, "I built web applications with TypeScript."},
		{"Build payment services in Go;", English, true, "I build payment services in Go."},
		{"Leads a team of four engineers.", English, true, "I lead a team of four engineers."},
		{"Lead a team", English, false, ""}, // over, and not written in the past
		{"Responsible for the release train", English, false, "I was responsible for the release train."},
		{"Payment services in Go", English, true, ""},
		{"Experienced engineer in Go", English, true, ""},
		{"Zahlungsdienste in Go entwickelt", German, true, "Ich habe Zahlungsdienste in Go entwickelt."},
		{"Leitete ein Team von vier Personen", German, false, "Ich leitete ein Team von vier Personen."},
		{"Verantwortlich für den Betrieb", German, true, "Ich bin verantwortlich für den Betrieb."},
		{"Entwicklung von Zahlungsdiensten", German, true, ""},
		{"API", English, true, ""},
	} {
		got, ok := FirstPerson(c.line, c.language, c.current)
		if got != c.want || ok != (c.want != "") {
			t.Errorf("FirstPerson(%q) = %q, %v, want %q", c.line, got, ok, c.want)
		}
	}
}

func TestLanguage(t *testing.T) {
	for text, want := range map[string]string{"Build payment services in Go on Kubernetes and AWS": English, "Aufbau von Zahlungsdiensten mit Go": German, "Go, Kubernetes": ""} {
		if got := Language(text); got != want {
			t.Errorf("Language(%q) = %q, want %q", text, got, want)
		}
	}
}

func TestFit(t *testing.T) {
	const text = "One two three. Four five. Six."
	for _, c := range []struct {
		limit Limit
		want  string
	}{{Limit{}, text}, {Limit{Sentences: 2}, "One two three. Four five."}, {Limit{Words: 4}, "One two three."}, {Limit{Runes: 5}, ""}, {Limit{Runes: 30}, text}} {
		if got := c.limit.Fit(text); got != c.want {
			t.Errorf("%+v = %q, want %q", c.limit, got, c.want)
		}
	}
	if got := List([]string{"Go", "SQL", "AWS"}, German); got != "Go, SQL und AWS" {
		t.Error(got)
	}
}

func TestNames(t *testing.T) {
	for name, want := range map[string]string{"Isarsoft GmbH": "bei der Isarsoft GmbH", "Muster IT AG": "bei der Muster IT AG", "Klinikverbund Süd": "bei Klinikverbund Süd", "Musterstädter Klinikverbund": "beim Musterstädter Klinikverbund",
		"Widget Works": "bei Widget Works", "Stadtwerke Musterstadt": "bei den Stadtwerken Musterstadt", "": ""} {
		if got := Bei(name); got != want {
			t.Errorf("Bei(%q) = %q, want %q", name, got, want)
		}
	}
	for name, want := range map[string]string{"Universität Beispielstadt": "an der Universität Beispielstadt", "Technische Hochschule Musterstadt": "an der Technischen Hochschule Musterstadt",
		"Beispieler Institut für Technologie": "am Beispieler Institut für Technologie"} {
		if got := An(name); got != want {
			t.Errorf("An(%q) = %q, want %q", name, got, want)
		}
	}
}
