package places

import (
	"testing"
)

// The spellings of a place lead to it (#598).
func TestLookupSpellings(t *testing.T) {
	for want, names := range map[string][]string{
		"München":    {"München", "Munich", "muenchen", "MUNCHEN"},
		"Köln":       {"Cologne", "Koeln", "Köln"},
		"Wien":       {"Vienna", "Wien"},
		"Zürich":     {"Zurich", "Zuerich", "zürich"},
		"Genf":       {"Geneva", "Genève", "Geneve", "Genf"},
		"Düsseldorf": {"Dusseldorf", "Duesseldorf"},
	} {
		for _, n := range names {
			p, ok := Resolve(n)
			if !ok || p.Name != want {
				t.Errorf("%q: %+v, %v; want %s", n, p, ok, want)
			}
		}
	}
	if p, ok := Resolve("Frankfurt"); !ok || p.Name != "Frankfurt am Main" {
		t.Errorf("Frankfurt: %+v", p)
	}
}

// A job location names its places; the longest name wins, so Frankfurt (Oder) is not Frankfurt am Main, and words
// that are no place name nothing.
func TestIn(t *testing.T) {
	names := func(text string) []string {
		var out []string
		for _, group := range In(text) {
			out = append(out, group[0].Name)
		}
		return out
	}
	for text, want := range map[string][]string{
		"Munich, Bavaria, Germany":      {"München"},
		"Frankfurt (Oder), Brandenburg": {"Frankfurt (Oder)"},
		"Frankfurt am Main / Remote":    {"Frankfurt am Main"},
		"Greater Cologne Area":          {"Köln"},
		"Hybrid - Berlin; Hamburg":      {"Berlin", "Hamburg"},
		"Remote, Germany (Home Office)": nil,
		"Zürich, Switzerland":           {"Zürich"},
		"Garching bei München":          {"Garching bei München"},
	} {
		if got := names(text); !equal(got, want) {
			t.Errorf("%q: %v, want %v", text, got, want)
		}
	}
}

func equal(a, b []string) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}

func TestDistanceAndSuggest(t *testing.T) {
	m, _ := Resolve("München")
	g, _ := Resolve("Garching bei München")
	b, _ := Resolve("Berlin")
	if d := Distance(m, g); d < 10 || d > 20 {
		t.Errorf("München to Garching: %.0f km", d)
	}
	if d := Distance(m, b); d < 480 || d > 520 {
		t.Errorf("München to Berlin: %.0f km", d)
	}
	got := Suggest("mün", 3)
	if len(got) != 3 || got[0].Name != "München" || got[0].Label("en") != "Munich" {
		t.Fatalf("suggest mün: %+v", got)
	}
	if Suggest("m", 5) != nil {
		t.Error("one letter suggests")
	}
}

func TestWanted(t *testing.T) {
	for entry, want := range map[string]struct {
		name string
		km   int
	}{
		"Berlin":          {"Berlin", DefaultRadius},
		"Berlin +50 km":   {"Berlin", 50},
		"München (+0km)":  {"München", 0},
		"Köln +5000 km":   {"Köln", MaxRadius},
		"C++ Hub":         {"C++ Hub", DefaultRadius},
		" Hamburg + 10KM": {"Hamburg", 10},
	} {
		if name, km := Wanted(entry); name != want.name || km != want.km {
			t.Errorf("%q: %q %d, want %q %d", entry, name, km, want.name, want.km)
		}
	}
}
