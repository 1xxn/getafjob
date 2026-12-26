package views

import (
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/1xxn/getafjob/internal/operator"
	"github.com/1xxn/getafjob/internal/platform/i18n"
	"github.com/1xxn/getafjob/internal/web/views/ui"
)

// OverviewData is the first page of the console.
type OverviewData struct {
	Name    string
	Owner   bool
	At      time.Time
	Partly  bool // some of the checks did not answer
	New     bool // nobody uses it yet
	Billing bool
	Alerts  []operator.Alert
	Days    []operator.Day // twice the days shown: the first half is what the second is compared with
	Quality []operator.Quality
	Log     []operator.Entry
}

func (d OverviewData) urgent() (n int) {
	for _, a := range d.Alerts {
		if a.Severity >= operator.Urgent {
			n++
		}
	}
	return n
}

func (d OverviewData) headline(ctx context.Context) string {
	switch n := d.urgent(); {
	case n > 0:
		return T(ctx, "admin.overview.urgent", "n", n)
	case d.New:
		return T(ctx, "admin.overview.new")
	case len(d.Alerts) > 0:
		return T(ctx, "admin.overview.look", "n", len(d.Alerts))
	case d.Partly:
		return T(ctx, "admin.overview.partly")
	}
	return T(ctx, "admin.overview.calm")
}

func (d OverviewData) lead(ctx context.Context) string {
	switch {
	case d.New:
		return T(ctx, "admin.overview.new_text")
	case d.Partly:
		return T(ctx, "admin.overview.partly_text")
	case len(d.Alerts) == 0:
		return T(ctx, "admin.overview.calm_text")
	}
	return T(ctx, "admin.overview.look_text")
}

func alertText(ctx context.Context, a operator.Alert, part string) string {
	subject := a.Subject
	if a.Code == operator.AlertSystem {
		subject = SystemName(ctx, subject)
	}
	return T(ctx, "admin.alert."+a.Code+"."+part, "n", a.Count, "subject", subject)
}

func alertNeed(ctx context.Context, a operator.Alert) ui.NeedProps {
	tone, level := severity(a.Severity)
	p := ui.NeedProps{Tone: tone, Level: T(ctx, level), Title: alertText(ctx, a, "title"), Text: alertText(ctx, a, "text"), Href: a.Href, Action: alertText(ctx, a, "do")}
	if !a.Since.IsZero() {
		p.Since = Since(ctx, a.Since)
	}
	return p
}

// half splits days into those before and those shown.
func half(days []operator.Day) (before, shown []operator.Day) {
	return days[:len(days)/2], days[len(days)/2:]
}

func sum(days []operator.Day, figure string) (n int) {
	for _, d := range days {
		n += d.Figures[figure]
	}
	return n
}

// last is the newest measured value of a figure that is a state; false: never measured.
func last(days []operator.Day, figure string) (int, bool) {
	for i := len(days) - 1; i >= 0; i-- {
		if days[i].Known(figure) {
			return days[i].Figures[figure], true
		}
	}
	return 0, false
}

func course(ctx context.Context, days []operator.Day, figure string, text func(int) string) []ui.Point {
	out := make([]ui.Point, 0, len(days))
	for _, d := range days {
		if d.Known(figure) || len(out) > 0 {
			v := d.Figures[figure]
			out = append(out, ui.Point{Label: calendarDay(ctx, d.Day), Text: text(v), Value: v})
		}
	}
	return out
}

// calendarDay is a day counted in the database, without a zone: Dec 3, 3. Dez.
func calendarDay(ctx context.Context, day time.Time) string {
	if Locale(ctx) == i18n.DE {
		return itoa(day.Day()) + ". " + monthsDE[day.Month()-1]
	}
	return day.Format("Jan 2")
}

// courseText says a course in a sentence: where it began, its highest day and where it is.
func courseText(ctx context.Context, list []ui.Point) string {
	if len(list) == 0 {
		return ""
	}
	top := list[0]
	for _, p := range list {
		if p.Value > top.Value {
			top = p
		}
	}
	end := list[len(list)-1]
	return T(ctx, "admin.figure.course", "from", list[0].Label, "first", list[0].Text, "to", end.Label, "last", end.Text, "day", top.Label, "most", top.Text)
}

// change compares with the days before: "+12 %", "12 more" when the numbers are too small for a share, or nothing.
func change(ctx context.Context, now, before int) (string, ui.Tone) {
	switch diff := now - before; {
	case now == before:
		return T(ctx, "admin.figure.same"), ""
	case before < 20:
		if diff > 0 {
			return T(ctx, "admin.figure.more", "n", Number(ctx, diff)), ui.Success
		}
		return T(ctx, "admin.figure.less", "n", Number(ctx, -diff)), ""
	default:
		share := (100*diff + sign(diff)*before/2) / before
		if share > 0 {
			return fmt.Sprintf("+%s\u00a0%%", Number(ctx, share)), ui.Success
		}
		if share < 0 {
			return fmt.Sprintf("\u2212%s\u00a0%%", Number(ctx, -share)), ""
		}
		return T(ctx, "admin.figure.same"), ""
	}
}

func sign(n int) int {
	if n < 0 {
		return -1
	}
	return 1
}

// summed is a figure that adds up over the days shown.
func summed(ctx context.Context, days []operator.Day, figure, label string) ui.FigureProps {
	before, shown := half(days)
	n, whole, today := sum(shown, figure), shown[:len(shown)-1], shown[len(shown)-1].Figures[figure]
	// Today is not over: its share would look like a fall.
	p := ui.FigureProps{Label: T(ctx, label), Value: Number(ctx, n), Course: course(ctx, whole, figure, func(v int) string { return Number(ctx, v) })}
	p.Note, p.Tone = change(ctx, n, sum(before, figure))
	p.More = T(ctx, "admin.figure.today", "n", Number(ctx, today))
	p.Text = courseText(ctx, p.Course)
	return p
}

// standing is a figure that is a state, such as the revenue a month.
func standing(ctx context.Context, days []operator.Day, figure, label string, text func(int) string) ui.FigureProps {
	before, shown := half(days)
	n, ok := last(shown, figure)
	if !ok {
		return ui.FigureProps{Label: T(ctx, label), Value: T(ctx, "admin.none"), Note: T(ctx, "admin.figure.not_yet")}
	}
	p := ui.FigureProps{Label: T(ctx, label), Value: text(n), Course: course(ctx, shown, figure, text)}
	p.Text = courseText(ctx, p.Course)
	if was, ok := last(before, figure); ok {
		p.Note, p.Tone = change(ctx, n, was)
	}
	return p
}

// Money is an amount with its thousands apart; whole euros from a hundred on, cents below.
func Money(ctx context.Context, cents int) string {
	n := Number(ctx, cents/100)
	if cents < 100_00 && cents%100 != 0 {
		return price(ctx, cents)
	}
	if Locale(ctx) == i18n.DE {
		return n + "\u00a0€"
	}
	return "€" + n
}

// Quality of the service: figures with a goal.
func qualityValue(ctx context.Context, q operator.Quality, v float64) string {
	switch {
	case strings.HasPrefix(q.Code, "minutes_"), q.Code == "first_answer":
		return Span(ctx, time.Duration(v)*time.Minute)
	case q.Code == "sent_twice", q.Code == "company_crowded", q.Code == "refund_late":
		return Number(ctx, int(v))
	}
	return strings.Replace(fmt.Sprintf("%.0f\u00a0%%", v), ".0", "", 1)
}

func reached(q operator.Quality) bool {
	if q.AtMost {
		return q.Value <= q.Goal
	}
	return q.Value >= q.Goal
}

func measured(list []operator.Quality) (out []operator.Quality) {
	for _, q := range list {
		if q.Measured {
			out = append(out, q)
		}
	}
	return out
}

// untoned is a figure whose growth is no good news by itself, such as a delay.
func untoned(p ui.FigureProps) ui.FigureProps {
	p.Tone = ""
	return p
}
