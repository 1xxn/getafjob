package planner

import (
	"context"
	"testing"

	"github.com/1xxn/getafjob/internal/runner/browser"
)

// said plans a page of questions for an applicant in Berlin who may work in the EU and returns the values by label.
func said(t *testing.T, location string, fields ...browser.Field) map[string]string {
	t.Helper()
	k := applicant(corpusForm{Language: "en", Location: location})
	for i := range fields {
		fields[i].ID, fields[i].Required = "0-"+string(rune('a'+i)), true
	}
	plan, _, err := (&Planner{K: k}).Plan(context.Background(), &browser.State{Frames: []*browser.Frame{{Fields: fields}}})
	if err != nil {
		t.Fatal(err)
	}
	out := map[string]string{}
	for _, v := range plan.Values {
		out[v.Label] = v.Text
	}
	return out
}

func TestQuestionsThatHangOnAnother(t *testing.T) {
	yn := options("Yes", "No")
	may := browser.Field{Kind: "radio", Label: "Are you authorized to work in Germany?", Options: yn}
	mayUS := browser.Field{Kind: "radio", Label: "Are you authorized to work in the United States?", Options: yn}
	heard := browser.Field{Kind: "select", Label: "How did you hear about us?", Options: options("LinkedIn", "Indeed", "Other")}
	for _, c := range []struct {
		before browser.Field
		then   browser.Field
		want   string
	}{
		{mayUS, browser.Field{Kind: "text", Label: "If yes, which permit do you hold?"}, "N/A"},
		{mayUS, browser.Field{Kind: "text", Label: "If the answer to the question above is \"Yes\", which permit do you hold?"}, "N/A"},
		{mayUS, browser.Field{Kind: "select", Label: "If yes, which permit?", Options: options("H-1B", "Green card", "Not applicable")}, "Not applicable"},
		{mayUS, browser.Field{Kind: "select", Label: "If yes, which permit?", Options: options("H-1B", "Green card")}, ""},
		{mayUS, browser.Field{Kind: "text", Label: "If no, what kind of help do you need?"}, ""},
		{may, browser.Field{Kind: "text", Label: "If no, what kind of help do you need?"}, "N/A"},
		{may, browser.Field{Kind: "text", Label: "If yes, please describe your permit."}, ""},
		{may, browser.Field{Kind: "radio", Label: "If yes, will you need visa sponsorship later?", Options: yn}, "No"},
		{mayUS, browser.Field{Kind: "text", InputType: "number", Label: "If yes, for how many years?"}, ""},
		{heard, browser.Field{Kind: "text", Label: "If you selected \"Other\", please specify."}, "N/A"},
		{browser.Field{Kind: "text", Label: "What motivates you?"}, browser.Field{Kind: "text", Label: "If yes, why?"}, ""}, // nobody knows what to
	} {
		if got := said(t, "Berlin", c.before, c.then)[c.then.Label]; got != c.want {
			t.Errorf("%q after %q = %q, want %q", c.then.Label, c.before.Label, got, c.want)
		}
	}
}

func TestRemoteJobsWithoutACountry(t *testing.T) {
	yn := options("Yes", "No")
	need := browser.Field{Kind: "radio", Label: "Will you require visa sponsorship?", Options: yn}
	for _, c := range []struct {
		location string
		others   []browser.Field
		want     string
	}{
		{"Remote", nil, "No"},
		{"Remote, Global", nil, "No"},
		{"Remote - US", nil, "Yes"},
		{"Remote", []browser.Field{{Kind: "radio", Label: "Are you authorized to work in the United States?", Options: yn}}, "Yes"},                                                                // the page names the country
		{"Remote", []browser.Field{{Kind: "select", Label: "Veteran status", Options: options("Veteran", "Not a veteran", "I don't wish to answer")}}, ""},                                         // an American form
		{"Remote", []browser.Field{{Kind: "radio", Label: "Are you authorized to work in the UK?", Options: yn}, {Kind: "radio", Label: "Do you need a visa to work in Spain?", Options: yn}}, ""}, // which of the two
	} {
		if got := said(t, c.location, append(c.others, need)...)[need.Label]; got != c.want {
			t.Errorf("%s with %d other questions = %q, want %q", c.location, len(c.others), got, c.want)
		}
	}
	seat := browser.Field{Kind: "radio", Label: "Are you authorized to work in the country where this job is located?", Options: yn}
	if got := said(t, "Remote", seat)[seat.Label]; got != "" {
		t.Errorf("the country of a remote job is unknown, got %q", got)
	}
}

// An option may attach a condition to its yes; the planner takes it only without one.
func TestTiedOptions(t *testing.T) {
	const ask = "Are you legally authorized to work in this country?"
	for _, c := range []struct {
		location string
		options  []string
		want     string
	}{
		{"Berlin", []string{"Yes, no restriction.", "Yes, but I will need sponsorship in the future.", "No, I need sponsorship now."}, "Yes"},
		{"Berlin", []string{"Yes, with sponsorship", "No"}, ""},
		{"Berlin", []string{"Yes, until my visa expires", "No"}, ""},
		{"London", []string{"Yes", "No, I would require sponsorship"}, "No"},
	} {
		if got := said(t, c.location, browser.Field{Kind: "radio", Label: ask, Options: options(c.options...)})[ask]; got != c.want {
			t.Errorf("%s %q = %q, want %q", c.location, c.options, got, c.want)
		}
	}
	const notice = "What is your notice period?"
	if got := said(t, "Berlin", browser.Field{Kind: "radio", Label: notice, Options: options("< 1 month", "1-2 months", "2-3 months", "> 3 months")})[notice]; got != "" {
		t.Errorf("3 months became %q", got)
	}
}
