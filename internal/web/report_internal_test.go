package web

import (
	"testing"
	"time"

	"github.com/1xxn/getafjob/internal/application"
	"github.com/1xxn/getafjob/internal/platform/i18n"
	"github.com/1xxn/getafjob/internal/web/views"
)

// A week counts what happened in it, not where applications stand now: one sent weeks ago and declined today is today's
// answer, and one invited and then declined stays an invitation.
func TestReportCountsTheWeek(t *testing.T) {
	ctx := views.WithLocale(t.Context(), i18n.EN)
	monday := time.Date(2026, 12, 14, 0, 0, 0, 0, time.UTC)
	at := func(day int) time.Time { return monday.AddDate(0, 0, day).Add(12 * time.Hour) }
	list := []application.Outcome{
		{Company: "A", State: application.Confirmed, Sent: at(1), Confirmed: at(1)},
		{Company: "B", State: application.Rejected, Sent: at(-20), Declined: at(2)},
		{Company: "C", State: application.Rejected, Sent: at(-10), Invited: at(0), Declined: at(8)},
		{Company: "D", State: application.Submitted, Sent: at(-3)},
	}
	d := report(ctx, list, monday)
	got := map[string]int{}
	for _, n := range d.Numbers {
		got[n.Key] = n.N
	}
	if got["sent"] != 1 || got["confirmed"] != 1 || got["invited"] != 1 || got["declined"] != 1 || len(d.News) != 2 {
		t.Errorf("counted %v with %d answers", got, len(d.News))
	}
	if d.Before != "" {
		t.Errorf("one now and one before is no difference: %q", d.Before)
	}
}

// Parts are compared only when each has enough applications, the best one first.
func TestResultsCompareOnlyWithEnough(t *testing.T) {
	ctx := views.WithLocale(t.Context(), i18n.EN)
	now := time.Now()
	var list []application.Outcome
	add := func(n, invited int, title string, score int) {
		for i := range n {
			o := application.Outcome{Title: title, Score: score, Sent: now.Add(-time.Duration(i) * time.Hour)}
			if i < invited {
				o.Invited = now
			}
			list = append(list, o)
		}
	}
	add(20, 1, "Senior Backend Engineer", 90)
	add(15, 3, "Platform Engineer (m/w/d)", 90)
	if got := splits(ctx, list, []string{"Backend Engineer", "Platform Engineer"}); got != nil {
		t.Errorf("35 applications are compared: %v", got)
	}
	add(9, 9, "Data Scientist", 65)
	got := splits(ctx, list, []string{"Backend Engineer", "Platform Engineer"})
	if len(got) != 1 || got[0].Key != "title" || len(got[0].Parts) != 2 || got[0].Parts[0].Label != "Platform Engineer" {
		t.Errorf("compared %+v", got)
	}
}
