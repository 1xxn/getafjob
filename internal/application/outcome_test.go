package application

import (
	"testing"
	"time"
)

func TestOutcomeFollowsTheState(t *testing.T) {
	day := func(n int) time.Time { return time.Date(2026, 12, n, 12, 0, 0, 0, time.UTC) }
	for name, c := range map[string]struct {
		in       Outcome
		answered time.Time
		invited  bool
	}{
		"nothing yet":               {Outcome{State: Confirmed, Sent: day(1), Confirmed: day(1)}, time.Time{}, false},
		"invited by mistake":        {Outcome{State: Submitted, Sent: day(1), Invited: day(4)}, time.Time{}, false},
		"invited, then declined":    {Outcome{State: Rejected, Sent: day(1), Invited: day(4), Declined: day(9)}, day(4), true},
		"declined, then after all":  {Outcome{State: Interview, Sent: day(1), Invited: day(9), Declined: day(4)}, day(9), true},
		"declined":                  {Outcome{State: Rejected, Sent: day(1), Declined: day(4)}, day(4), false},
		"withdrawn after an answer": {Outcome{State: Withdrawn, Sent: day(1), Invited: day(3)}, day(3), true},
	} {
		o := c.in.settle()
		if !o.Answered().Equal(c.answered) || o.Invited.IsZero() == c.invited {
			t.Errorf("%s: answered %v, invited %v", name, o.Answered(), o.Invited)
		}
	}
	if _, ok := AnswerDays(make([]Outcome, 9)); ok {
		t.Error("says how long companies take without an answer")
	}
}
