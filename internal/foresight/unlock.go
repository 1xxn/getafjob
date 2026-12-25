package foresight

import (
	"cmp"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"slices"
	"strings"
	"sync"
	"unicode"

	"github.com/google/uuid"
)

// Unlock is a question whose answer lets the agent apply to more jobs.
type Unlock struct {
	Key        string // for Dismiss
	Question   Question
	Jobs       int      // jobs that have nothing else open
	Asked      int      // jobs that ask it, also those with other open questions
	Companies  []string // who asks, best fitting jobs first
	Suggestion string   // an answer the profile or an earlier answer comes close to; empty without one
}

// SkillAsk is a technology that jobs with the user's titles ask for and their profile does not name.
type SkillAsk struct {
	Key  string // for Dismiss
	Name string
	Jobs int
}

// maxGrouped bounds how many different questions are compared with each other, those of the best jobs first.
const maxGrouped = 150

// key names a question in the words and choices it is asked with.
func (q Question) key() string {
	h := sha256.Sum256([]byte(strings.ToLower(strings.Join(strings.Fields(q.Label), " ")) + "\x1f" + strings.ToLower(strings.Join(q.Options, "\x1f"))))
	return "question:" + hex.EncodeToString(h[:12])
}

// ease is how little work an answer is, from 1 to 4: a tap, a few words, a text, a file to make first.
func (q Question) ease() int {
	switch {
	case q.Input == "file":
		return 1
	case len(q.Options) > 0, strings.Contains(q.Input, "checkbox"):
		return 4
	case q.Input == "textarea", q.Input == "richtext":
		return 2
	}
	return 3
}

// Unlocks lists the questions worth an answer, the most valuable first: those that make the most jobs ready, then those
// most asked, both by the fit of the jobs and by how easy the answer is. Questions that mean the same are one.
func (s *Service) Unlocks(ctx context.Context, userID uuid.UUID, limit int) ([]Unlock, error) {
	asked, err := s.Store.Asked(ctx, userID)
	if err != nil {
		return nil, err
	}
	if s.Stopped != nil {
		stopped, err := s.Stopped(ctx, userID)
		if err != nil {
			return nil, err
		}
		asked = append(stopped, asked...)
	}
	if len(asked) == 0 || limit <= 0 {
		return nil, nil
	}
	gone, err := s.dismissed(ctx, userID)
	if err != nil {
		return nil, err
	}
	a, err := s.Checker.Applicant(ctx, userID)
	if err != nil {
		return nil, err
	}
	return unlocks(ctx, a, asked, gone, limit), nil
}

func unlocks(ctx context.Context, a Applicant, asked []Asked, gone map[string]bool, limit int) []Unlock {
	// The same words first, then what means the same in other words.
	var qs []Question
	at := map[string]int{}
	for _, j := range asked {
		for _, q := range j.Open {
			if k := q.key(); len(qs) < maxGrouped {
				if _, ok := at[k]; !ok {
					at[k] = len(qs)
					qs = append(qs, q)
				}
			}
		}
	}
	covers := make([][]bool, len(qs))
	var wg sync.WaitGroup
	for i, q := range qs {
		wg.Go(func() { covers[i] = a.Covers(ctx, q, qs) })
	}
	wg.Wait()
	type value struct {
		Unlock
		ready, share int
	}
	out := make([]value, 0, len(qs))
	for i, q := range qs {
		v := value{Unlock: Unlock{Key: q.key(), Question: q}}
		bound := !covers[i][i] // the answer is good for one employer
		for _, j := range asked {
			hit, left := false, 0
			for _, o := range j.Open {
				if n, ok := at[o.key()]; ok && (covers[i][n] || n == i) {
					hit = true
				} else {
					left++
				}
			}
			if !hit {
				continue
			}
			v.Asked++
			v.share += j.Score / (1 + left)
			if left == 0 {
				v.Jobs++
				v.ready += j.Score
			}
			if !slices.Contains(v.Companies, j.Company) {
				v.Companies = append(v.Companies, j.Company)
			}
			if bound {
				break
			}
		}
		out = append(out, v)
	}
	better := func(x, y value) int {
		ex, ey := x.Question.ease(), y.Question.ease()
		return cmp.Or(cmp.Compare(y.ready*ey, x.ready*ex), cmp.Compare(y.share*ey, x.share*ex), cmp.Compare(x.Key, y.Key))
	}
	order := make([]int, len(out))
	for i := range order {
		order[i] = i
	}
	slices.SortFunc(order, func(x, y int) int { return better(out[x], out[y]) })
	// A question whose answer comes with that of a better one is not asked again.
	done := make([]bool, len(out))
	var list []Unlock
	for _, i := range order {
		if done[i] || len(list) == limit {
			continue
		}
		dismissed := false
		for n := range out {
			if covers[i][n] || n == i {
				done[n] = true
				dismissed = dismissed || gone[out[n].Key]
			}
		}
		if dismissed {
			continue
		}
		u := out[i].Unlock
		u.Suggestion = a.Suggest(u.Question)
		list = append(list, u)
	}
	return list
}

// SkillAsks lists the technologies the user's jobs ask for and the profile lacks, the most asked first. One posting
// alone is no pattern.
func (s *Service) SkillAsks(ctx context.Context, userID uuid.UUID, limit int) ([]SkillAsk, error) {
	list, err := s.Store.Lacking(ctx, userID)
	if err != nil {
		return nil, err
	}
	gone, err := s.dismissed(ctx, userID)
	if err != nil {
		return nil, err
	}
	var out []SkillAsk
	for _, a := range list {
		a.Key = "skill:" + a.Name
		if a.Jobs > 1 && !gone[a.Key] && len(out) < limit {
			out = append(out, a)
		}
	}
	return out, nil
}

// SameWords reports questions that ask the same in the same words.
func SameWords(a, b Question) bool { return a.key() == b.key() }

// Closeness is the share of words two questions have in common, from 0 to 1.
func Closeness(a, b string) float64 {
	x, y := words(a), words(b)
	if len(x) == 0 || len(y) == 0 {
		return 0
	}
	both := 0
	for w := range x {
		if y[w] {
			both++
		}
	}
	return float64(both) / float64(len(x)+len(y)-both)
}

// words are the words of a question that carry its meaning, roughly.
func words(s string) map[string]bool {
	out := map[string]bool{}
	for _, w := range strings.FieldsFunc(strings.ToLower(s), func(r rune) bool { return !unicode.IsLetter(r) && !unicode.IsDigit(r) }) {
		if len(w) > 2 {
			out[w] = true
		}
	}
	return out
}
