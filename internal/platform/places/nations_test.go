package places

import (
	"slices"
	"testing"
)

func TestPlaces(t *testing.T) {
	codes := func(ps []Area) []string {
		var out []string
		for _, p := range ps {
			for _, c := range p.Countries {
				if !slices.Contains(out, c) {
					out = append(out, c)
				}
			}
		}
		if len(out) > 4 {
			return []string{"many"}
		}
		return out
	}
	for text, want := range map[string][]string{
		"Can you join us in Germany?":                              {"DE"},
		"Are you authorized to work in the US?":                    {"US"},
		"Are you authorized to work for us?":                       nil,
		"Bist du berechtigt, in Österreich zu arbeiten?":           {"AT"},
		"Do you have the right to work in the UK or in Ireland?":   {"GB", "IE"},
		"Do you need sponsorship in the U.S.?":                     {"US"},
		"Are you located in the EU?":                               {"many"},
		"Do you live in Munich?":                                   {"DE"},
		"Which languages do you speak (English, German, Turkish)?": nil,
	} {
		if got := codes(AreasIn(text)); !slices.Equal(got, want) {
			t.Errorf("%q = %v, want %v", text, got, want)
		}
	}
	for loc, want := range map[string][]string{
		"Berlin, DE; Leipzig, DE": {"DE"}, "Cambridge, MA": {"US"}, "Bengaluru, India": {"IN"}, "SF Office; NYC Office": {"US"},
		"Eschweiler": {"DE"}, "CH-Bronschhofen": {"CH"}, "DE_Ulm": {"DE"}, "Remote": nil, "Kalix, SE": {"SE"}, "Atlanta, GA - Remote; Denver, CO": {"US"},
		"London; Malmö": {"GB", "SE"}, "Remote - Germany": {"DE"}, "Buenos Aires, AR": {"AR"}, "Göteborg, SE": {"SE"},
	} {
		if got := codes(JobAreas(loc)); !slices.Equal(got, want) {
			t.Errorf("job location %q = %v, want %v", loc, got, want)
		}
	}
	for name, want := range map[string]string{"Deutschland": "DE", "germany": "DE", "UK": "GB", "Berlin": "", "German": "DE", "EU": "", "at": "AT", "Ghana": "GH", "Côte d’Ivoire": "CI", "Atlantis": ""} {
		if got := CountryCode(name); got != want {
			t.Errorf("CountryCode(%q) = %q, want %q", name, got, want)
		}
	}
	if !SameCity("Munich", "München") || SameCity("Berlin", "Bonn") {
		t.Error("SameCity")
	}
}

// States of the USA after "Remote" are not other countries or unknown.
func TestStates(t *testing.T) {
	for _, loc := range []string{"Remote - AZ; Remote - FL", "Remote, Alabama", "Remote - Washington", "Bozeman, MT", "Austin, TX"} {
		for _, a := range JobAreas(loc) {
			if len(a.Countries) != 1 || a.Countries[0] != "US" {
				t.Errorf("%s: %v", loc, a)
			}
		}
		if len(JobAreas(loc)) == 0 {
			t.Errorf("%s: nothing", loc)
		}
	}
}
