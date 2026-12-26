package application

import (
	"context"
	"slices"
	"time"

	"github.com/google/uuid"
)

// Outcome is an application that went out, with what the company did and when. A zero time: not (yet).
type Outcome struct {
	ID              uuid.UUID
	State           State
	Title, Company  string
	Workplace       string
	Score           int
	Appeared        time.Time // of the posting
	Sent, Confirmed time.Time
	Invited         time.Time
	Declined        time.Time
}

// Answered is when the company gave its first answer, zero without one. That a form arrived is no answer.
func (o Outcome) Answered() time.Time {
	if o.Invited.IsZero() || !o.Declined.IsZero() && o.Declined.Before(o.Invited) {
		return o.Declined
	}
	return o.Invited
}

// settle drops what was entered by mistake and taken back: the state the application is in now decides.
func (o Outcome) settle() Outcome {
	switch o.State {
	case Submitted, Confirmed:
		o.Invited, o.Declined = time.Time{}, time.Time{}
	case Interview, Offer:
		o.Declined = time.Time{}
	default:
	}
	if !o.Invited.IsZero() && o.Confirmed.IsZero() {
		o.Confirmed = o.Invited // who invites has it
	}
	return o
}

// Outcomes lists every application of the user that went out with what came of it, the newest first.
func (s *Service) Outcomes(ctx context.Context, userID uuid.UUID) ([]Outcome, error) {
	list, err := s.store.Outcomes(ctx, userID)
	if err != nil {
		return nil, err
	}
	for i := range list {
		list[i] = list[i].settle()
	}
	return list, nil
}

// AnswerDays is how many days companies took to answer, the one in the middle; false below five answers.
func AnswerDays(list []Outcome) (int, bool) {
	var days []int
	for _, o := range list {
		if at := o.Answered(); !at.IsZero() {
			days = append(days, max(0, int(at.Sub(o.Sent).Hours()/24+0.5)))
		}
	}
	if len(days) < 5 {
		return 0, false
	}
	slices.Sort(days)
	return days[len(days)/2], true
}
