package web

import (
	"net/http"
	"slices"
	"strings"

	"github.com/1xxn/getafjob/internal/identity"
	"github.com/1xxn/getafjob/internal/profile"
	"github.com/1xxn/getafjob/internal/web/views"
)

// needsInputPage is the inbox of runs waiting for the user; ?app= opens one beside the list.
func (s *Server) suggestAnswers(r *http.Request, u *identity.User, qs []views.HandoffQuestion) {
	if s.Items == nil || len(qs) == 0 {
		return
	}
	bank, err := s.Items.Answers(r.Context(), u.ID)
	if err != nil || len(bank) == 0 {
		return
	}
	bank = profile.AnswersFor(bank, "")
	for i := range qs {
		// Consent is given to each employer: never ticked in advance (#625).
		if qs[i].Draft != "" || qs[i].Input == "file" || qs[i].Consent {
			continue
		}
		if a, ok := similarAnswer(qs[i].Question, bank); ok && fitsQuestion(qs[i], a.Answer) {
			qs[i].Draft, qs[i].Suggested = a.Answer, true
		}
	}
}

// similarAnswer returns the bank answer whose question shares the most words with this one: at least two, and at
// least three quarters of the shorter question (filler words left out).
func similarAnswer(question string, bank []profile.Answer) (profile.Answer, bool) {
	want := words(question)
	if len(want) == 0 {
		return profile.Answer{}, false
	}
	var best profile.Answer
	bestScore := 0.0
	for _, a := range bank {
		have := words(a.Question)
		inter := 0
		for w := range want {
			if have[w] {
				inter++
			}
		}
		short := min(len(want), len(have))
		oneWord := inter == 1 && len(want) == 1 && len(have) == 1
		if short == 0 || (inter < 2 && !oneWord) {
			continue
		}
		if score := float64(inter) / float64(short); score > bestScore {
			best, bestScore = a, score
		}
	}
	return best, bestScore >= 0.75
}

// fillers are left out when questions are compared.
var fillers = map[string]bool{"the": true, "and": true, "are": true, "you": true, "your": true, "what": true,
	"will": true, "for": true, "per": true, "with": true, "this": true, "that": true, "have": true, "does": true,
	"how": true, "der": true, "die": true, "das": true, "und": true, "sie": true, "ihre": true, "ihr": true,
	"was": true, "wie": true, "haben": true, "sind": true, "fur": true, "mit": true, "ein": true, "eine": true}

func words(s string) map[string]bool {
	out := map[string]bool{}
	for _, w := range strings.FieldsFunc(profile.NormalizeQuestion(s), func(r rune) bool {
		return (r < 'a' || r > 'z') && (r < '0' || r > '9') && r <= 127
	}) {
		if len(w) > 2 && !fillers[w] {
			out[w] = true
		}
	}
	return out
}

// fitsQuestion keeps a suggestion only when the control can show it (a listed option, Yes or No for a checkbox).
func fitsQuestion(q views.HandoffQuestion, answer string) bool {
	switch {
	case q.Input == "checkbox" || q.Input == "aria_checkbox":
		return answer == "Yes" || answer == "No"
	case len(q.Options) > 0:
		return slices.Contains(q.Options, answer)
	}
	return true
}
