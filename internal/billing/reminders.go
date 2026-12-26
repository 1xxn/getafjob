package billing

import (
	"context"
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/google/uuid"
)

// reminderDays are the days after a payment failed on which the customer hears of it again. The contract ends with
// Grace, on day 14.
var reminderDays = []int{12, 7, 3}

const (
	// passNotice is how long before its end a pass is announced; one of two weeks or less needs no reminder.
	passNotice = 7 * 24 * time.Hour
	// passReminded marks a contract whose end was announced.
	passReminded = 1
)

// Due is a contract of which the customer is to hear.
type Due struct {
	UserID uuid.UUID
	Sub    Subscription
}

// reminder is the day of the mail that is due for a contract; 0: none.
func reminder(sub Subscription, now time.Time) int {
	if sub.Pass() {
		if sub.Status == SubActive && sub.Days > 14 && sub.Reminded == 0 && now.Before(sub.PeriodEnd) && sub.PeriodEnd.Sub(now) < passNotice {
			return passReminded
		}
		return 0
	}
	if sub.Status != SubPastDue || sub.GraceUntil == nil || !now.Before(*sub.GraceUntil) {
		return 0
	}
	since := now.Sub(sub.GraceUntil.Add(-Grace))
	for _, d := range reminderDays { // only the latest: whoever missed one does not get two at once
		if since >= time.Duration(d)*24*time.Hour {
			if sub.Reminded >= d {
				return 0
			}
			return d
		}
	}
	return 0
}

// remind queues the reminders that are due.
func (s *Service) remind(ctx context.Context, now time.Time) error {
	list, err := s.Store.Reminders(ctx, now, now.Add(passNotice))
	if err != nil {
		return err
	}
	for _, d := range list {
		day := reminder(d.Sub, now)
		if day == 0 {
			continue
		}
		if err := s.Jobs.QueueMail(ctx, MailJob{Kind: MailReminder, UserID: d.UserID, Ref: d.Sub.ID + "|" + strconv.Itoa(day)}); err != nil {
			return err
		}
	}
	return nil
}

// reminded reads the job of a reminder. The contract is looked at again: who has paid since hears nothing.
func (s *Service) reminded(ctx context.Context, j MailJob) (sub Subscription, day int, err error) {
	id, text, _ := strings.Cut(j.Ref, "|")
	n, err := strconv.ParseInt(text, 10, 16)
	if err != nil {
		return sub, 0, fmt.Errorf("billing: reminder %q", j.Ref)
	}
	day = int(n)
	if sub, err = s.Store.Subscription(ctx, j.UserID); err != nil {
		return sub, 0, err
	}
	if sub.ID != id || reminder(sub, s.now()) != day {
		return sub, 0, nil
	}
	return sub, day, nil
}
