package discovery_test

import (
	"testing"

	"github.com/1xxn/getafjob/internal/discovery"
)

func TestInDACH(t *testing.T) {
	cases := []struct {
		location string
		wp       discovery.Workplace
		want     bool
	}{
		{"Berlin", "", true},
		{"München, Bayern", "", true},
		{"Germany, Bavaria, Munich", "", true},
		{"Berlin,Germany", "", true},
		{"Köln; Düsseldorf", "", true},
		{"Frankfurt am Main, DE", "", true},
		{"Wien, Österreich", "", true},
		{"Zürich", "", true},
		{"Genève, Suisse", "", true},
		{"Remote - AT", "", true},
		{"Basel (CH)", "", true},
		{"London, UK; Berlin, Germany", "", true},
		{"Remote", "", true},
		{"Remote (Europe)", "", true},
		{"Remote - EMEA", "", true},
		{"Remote (US or EMEA)", "", true},
		{"Anywhere", discovery.WorkplaceRemote, true},
		{"Remote-first", "", true},
		{"", discovery.WorkplaceRemote, true},
		{"", "", true},
		{"Remote, Europe", "", true},
		{"EMEA", discovery.WorkplaceRemote, true},
		{"Worldwide", discovery.WorkplaceRemote, true},
		{"Head office", "", true}, // unknown: kept
		{"Remote - US", "", false},
		{"Remote (U.S.)", "", false},
		{"United States", discovery.WorkplaceRemote, false},
		{"Remote, Spain", "", false},
		{"Poland (Remote)", "", false},
		{"Remote, Canada", "", false},
		{"Remote - Americas", "", false},
		{"San Francisco, CA", "", false},
		{"Pittsburgh, PA", "", false},
		{"Toronto, ON", "", false},
		{"London, UK", "", false},
		{"Dublin, Ireland", discovery.WorkplaceHybrid, false},
		{"Amsterdam", "", false},
		{"Bengaluru, Karnataka, India", "", false},
		{"Delaware", "", false},
		{"Paris, Frankreich", "", false},
		{"Zagreb", "", false},
		{"Kuwait City, Kuwait", "", false},
		{"Doha, Qatar ", "", false},
		{"Abu Dhabi, United Arab Emirates", "", false},
		{"Ukraine Anywhere; Kyiv Coworking", "", false},
		{"Anywhere in the US", discovery.WorkplaceRemote, false},
		{"BLANK,BLANK,Multiple Locations; Cary", "", false},
		{"Atlanta, GA; Portland, ME; Wilmington, DE; United States- remote", "", false},
		{"Wilmington, DE", "", true}, // a lone code: Germany
	}
	for _, c := range cases {
		if got := discovery.InDACH(discovery.Posting{Location: c.location, Workplace: c.wp}); got != c.want {
			t.Errorf("InDACH(%q, %q) = %v, want %v", c.location, c.wp, got, c.want)
		}
	}
}

func TestInScope(t *testing.T) {
	cases := []struct {
		title, location string
		want            bool
	}{
		{"Backend Engineer (m/w/d)", "Berlin", true},
		{"Backend Engineer", "Austin, TX", false},
		{"Koch (m/w/d)", "Berlin", false},
	}
	for _, c := range cases {
		if got := discovery.InScope(discovery.Posting{Title: c.title, Location: c.location}); got != c.want {
			t.Errorf("InScope(%q, %q) = %v, want %v", c.title, c.location, got, c.want)
		}
	}
}

func FuzzInDACH(f *testing.F) {
	for _, s := range []string{"Berlin, DE", "Remote (US or EMEA)", "Austin, TX", "", "Zürich"} {
		f.Add(s)
	}
	f.Fuzz(func(_ *testing.T, location string) { _ = discovery.InDACH(discovery.Posting{Location: location}) })
}
