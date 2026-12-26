package matching

import "testing"

// Where a job may be done that only says "Remote", for somebody in Germany with a permit for the EU.
func TestSettled(t *testing.T) {
	for _, c := range []struct {
		title, text, currency string
		elsewhere             []string
		want                  string
	}{
		{"Go Developer", "We build maps.", "", nil, "location.remote_unknown"},
		{"Go Developer", "You must be based in the United States.", "", nil, "location.permit"},
		{"Go Developer", "This role is open to U.S.-based candidates only.", "", nil, "location.permit"},
		{"Go Developer", "Location: Remote (US only).", "", nil, "location.permit"},
		{"Go Developer, US [IC5]", "We hire almost anywhere in the world.", "", nil, "location.permit"},
		{"Go Developer", "While we hire anywhere in the world, we have a preference for London.", "", nil, "location.remote"},
		{"Go Developer", "We can only hire in the following countries:\nCanada, Germany and Spain. Our staff meets twice a year.", "", nil, "location.remote"},
		{"Go Developer", "You can work remotely from your country of residence, as long as it is in Europe.", "", nil, "location.remote"},
		{"Go Developer", "Du arbeitest remote innerhalb Deutschlands.", "", nil, "location.remote"},
		{"Go Developer", "Wir arbeiten deutschlandweit im Homeoffice.", "", nil, "location.remote"},
		// says nothing about where to live
		{"Go Developer", "We are based in Berlin.", "", nil, "location.remote_unknown"},
		{"Go Developer", "Work from anywhere in the EU for up to 30 days a year.", "", nil, "location.remote_unknown"},
		{"Go Developer", "The pay range for candidates based in the United States is $100,000 to $120,000.", "USD", nil, "location.remote_unknown"},
		{"Go Developer", "We serve customers who must be located in Germany.", "", nil, "location.remote_unknown"},
		{"Go Developer (EMEA)", "We build maps.", "", nil, "location.remote_unknown"},
		{"Go Developer (APAC)", "We build maps.", "", nil, "location.permit"},
		// contradicts itself
		{"Go Developer", "You must be based in Spain. You must live in Germany.", "", nil, "location.remote_unknown"},
		{"Go Developer", "We build maps.", "GBP", nil, "location.permit"},
		{"Go Developer", "We build maps.", "", []string{"Berlin", "München", "Remote", "Hamburg"}, "location.remote"},
		{"Go Developer", "We build maps.", "", []string{"Berlin"}, "location.remote_unknown"},
		{"Go Developer", "We build maps.", "", []string{"Berlin", "Köln", "Austin, TX"}, "location.remote_unknown"},
		{"Go Entwickler (m/w/d)", "Wir suchen dich für unser Team und die Entwicklung von Karten.", "", []string{"Berlin", "Austin, TX"}, "location.remote"},
	} {
		m := NewMatcher(Criteria{Remote: true, RemoteRegions: []string{"Germany"}, Permit: []string{"EU"}}, nil)
		r := m.location(Prepare(Job{Title: c.title, Description: c.text, Location: "Remote", SalaryCurrency: c.currency, Elsewhere: c.elsewhere}, nil))
		if r.Code != c.want {
			t.Errorf("%q, %q, %v: %s, want %s", c.title, c.text, c.elsewhere, r.Code, c.want)
		}
	}
	// A place the posting names stays.
	m := NewMatcher(Criteria{Remote: true, RemoteRegions: []string{"Germany"}, Permit: []string{"EU"}}, nil)
	if r := m.location(Prepare(Job{Title: "Go Developer", Description: "You must be based in the US.", Location: "Remote - Germany"}, nil)); r.Code != "location.remote" {
		t.Errorf("a named country: %s", r.Code)
	}
}
