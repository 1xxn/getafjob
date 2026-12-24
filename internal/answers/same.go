package answers

import (
	"context"
	"strings"
	"time"
)

// Same takes the saved answer to the same question.
type Same struct{}

// Solve implements Solver.
func (Same) Solve(_ context.Context, k Knowledge, qs []Question) ([]*Answer, error) {
	out := make([]*Answer, len(qs))
	var p *person
	for i, q := range qs {
		label := folded(q.Label)
		for _, s := range k.Saved {
			if label == "" || folded(s.Question) != label {
				continue
			}
			if v, ok := pick(q, s.Answer); ok {
				// "Do you need sponsorship?" was answered for another job: the facts decide where they can.
				if JobBound(q.Label) {
					if p == nil {
						p = newPerson(k, time.Now())
					}
					if p.derive(q) != nil {
						break
					}
				}
				out[i] = &Answer{Value: v, Method: MethodBank, Basis: savedPrefix + s.Question}
			}
			break
		}
	}
	return out, nil
}

// pick writes a saved answer the way the question takes it; ok is false when none of its options says the same.
func pick(q Question, answer string) (string, bool) {
	if !q.Choice() {
		return strings.TrimSpace(answer), true
	}
	one := func(want string) (string, bool) {
		for _, o := range q.Options {
			if folded(o) == folded(want) {
				return o, true
			}
		}
		return "", false
	}
	if q.Input != "checkbox_group" {
		return one(answer)
	}
	var vs []string
	for part := range strings.SplitSeq(answer, ";") {
		v, ok := one(part)
		if !ok {
			return "", false
		}
		vs = append(vs, v)
	}
	return strings.Join(vs, "; "), len(vs) > 0
}
