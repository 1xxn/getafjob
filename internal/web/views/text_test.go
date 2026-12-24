package views

import "testing"

func TestQuestionText(t *testing.T) {
	for in, want := range map[string]string{
		"Earliest start * | (placeholder: e.g. 01.01.2027)": "Earliest start *",
		"(placeholder: Your city)":                          "Your city",
		"Salary | per year":                                 "Salary per year",
		"Plain question?":                                   "Plain question?",
	} {
		if got := questionText(in); got != want {
			t.Errorf("questionText(%q) = %q, want %q", in, got, want)
		}
	}
}
