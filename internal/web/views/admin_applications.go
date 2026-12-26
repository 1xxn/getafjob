package views

import (
	"context"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/1xxn/getafjob/internal/operator"
	"github.com/1xxn/getafjob/internal/support"
	"github.com/1xxn/getafjob/internal/web/views/ui"
)

// ApplicationsConsoleData is how applications fare, over all systems or for one of them.
type ApplicationsConsoleData struct {
	Name    string
	List    List
	Spans   []int
	Days    int
	Systems []operator.System
	System  *operator.System // nil: all of them
	Failed  []operator.ApplicationRow
}

// all adds up the systems.
func (d ApplicationsConsoleData) all() operator.System {
	if d.System != nil {
		return *d.System
	}
	var out operator.System
	why, days := map[string]int{}, map[time.Time]*operator.Progress{}
	for _, x := range d.Systems {
		out.Reached, out.Filled, out.Sent, out.Confirmed = out.Reached+x.Reached, out.Filled+x.Filled, out.Sent+x.Sent, out.Confirmed+x.Confirmed
		out.Stopped, out.Unclear = out.Stopped+x.Stopped, out.Unclear+x.Unclear
		for _, c := range x.Why {
			why[c.Code] += c.Count
		}
		for _, p := range x.Course {
			if days[p.Day] == nil {
				days[p.Day] = &operator.Progress{Day: p.Day}
			}
			days[p.Day].Sent += p.Sent
			days[p.Day].Stopped += p.Stopped
		}
	}
	for c, n := range why {
		out.Why = append(out.Why, operator.Cause{Code: c, Count: n})
	}
	slices.SortFunc(out.Why, func(a, b operator.Cause) int {
		if a.Count != b.Count {
			return b.Count - a.Count
		}
		return strings.Compare(a.Code, b.Code)
	})
	for _, p := range days {
		out.Course = append(out.Course, *p)
	}
	slices.SortFunc(out.Course, func(a, b operator.Progress) int { return a.Day.Compare(b.Day) })
	return out
}

func (d ApplicationsConsoleData) headline(ctx context.Context) string {
	x := d.all()
	of := x.Sent + x.Stopped
	switch {
	case of == 0 && d.System != nil:
		return T(ctx, "admin.apps.none_system", "system", SystemName(ctx, x.Name))
	case of == 0:
		return T(ctx, "admin.apps.none")
	case d.System != nil:
		return T(ctx, "admin.apps.system", "system", SystemName(ctx, x.Name), "share", Percent(ctx, x.Sent, of))
	}
	// The one that loses most, when it is more than it sends.
	if w := d.worst(); w != nil {
		return T(ctx, "admin.apps.worst", "share", Percent(ctx, x.Sent, of), "system", SystemName(ctx, w.Name))
	}
	return T(ctx, "admin.apps.fine", "share", Percent(ctx, x.Sent, of))
}

func (d ApplicationsConsoleData) worst() *operator.System {
	for i, x := range d.Systems { // most stops first
		if x.Stopped >= 5 && x.Stopped > x.Sent {
			return &d.Systems[i]
		}
	}
	return nil
}

func (d ApplicationsConsoleData) lead(ctx context.Context) string {
	x := d.all()
	return T(ctx, "admin.apps.lead", "sent", Number(ctx, x.Sent), "stopped", Number(ctx, x.Stopped), "unclear", Number(ctx, x.Unclear))
}

func (d ApplicationsConsoleData) choices(ctx context.Context) []ui.Choice {
	var out []ui.Choice
	for _, n := range []int{1, 7, 30} {
		to := strconv.Itoa(n)
		if n == d.Spans[0] {
			to = ""
		}
		out = append(out, ui.Choice{Label: T(ctx, "admin.apps.days."+strconv.Itoa(n)), Href: d.List.With("days", to), Active: d.Days == n})
	}
	return out
}

func progress(ctx context.Context, list []operator.Progress) ui.BarsProps {
	p := ui.BarsProps{Good: T(ctx, "admin.apps.sent"), Bad: T(ctx, "admin.apps.stopped")}
	sent, stopped := 0, 0
	for _, x := range list {
		sent, stopped = sent+x.Sent, stopped+x.Stopped
		p.Days = append(p.Days, ui.Bar{Label: calendarDay(ctx, x.Day), Text: T(ctx, "admin.apps.day", "sent", Number(ctx, x.Sent), "stopped", Number(ctx, x.Stopped)), Good: x.Sent, Bad: x.Stopped})
	}
	p.Text = T(ctx, "admin.apps.course", "days", len(list), "sent", Number(ctx, sent), "stopped", Number(ctx, stopped))
	return p
}

// step is a step of an application with how many got that far.
type step struct {
	Key string
	N   int
}

func steps(x operator.System) []step {
	return []step{{"reached", x.Reached}, {"filled", x.Filled}, {"sent", x.Sent}, {"confirmed", x.Confirmed}}
}

func systemColumns(ctx context.Context) []ui.Column {
	return []ui.Column{{Label: T(ctx, "admin.sources.system")}, {Label: T(ctx, "admin.apps.sent"), Num: true}, {Label: T(ctx, "admin.apps.confirmed"), Num: true}, {Label: T(ctx, "admin.apps.stopped"), Num: true}, {Label: T(ctx, "admin.apps.share"), Num: true}, {Label: T(ctx, "admin.apps.why")}}
}

func (d ApplicationsConsoleData) reasons(ctx context.Context) []ui.Option {
	out := []ui.Option{{Label: T(ctx, "admin.apps.any_reason")}}
	for _, r := range []string{"form", "refused", "technical", "external"} {
		out = append(out, ui.Option{Value: r, Label: UpperFirst(T(ctx, "admin.stop."+r)), Selected: d.List.Get("reason") == r})
	}
	return out
}

// ApplicationConsoleData is one application without its contents.
type ApplicationConsoleData struct {
	Name         string
	A            operator.Application
	Customer     string
	Conversation *support.Conversation // about it; nil: none
	LookUntil    time.Time
}

func (d ApplicationConsoleData) headline(ctx context.Context) string {
	key := "admin.app_is." + d.A.State
	if d.A.Reason != "" && (d.A.State == "failed" || d.A.State == "parked" || d.A.State == "needs_input") {
		key = "admin.app_is." + d.A.Reason
	}
	if t := T(ctx, key, "company", d.A.Company); t != key {
		return t
	}
	return T(ctx, "admin.app_is.other", "company", d.A.Company)
}

func (d ApplicationConsoleData) mayLook() bool { return d.LookUntil.After(time.Now()) }

// did says what led to a change of state: who did it, and why it stopped.
func did(ctx context.Context, e operator.ApplicationEvent) string {
	t := T(ctx, "admin.actor."+e.Actor)
	if t == "admin.actor."+e.Actor {
		t = T(ctx, "admin.actor.system")
	}
	if e.Reason != "" {
		t += " · " + T(ctx, "admin.stop."+e.Reason)
	}
	return t
}

func runOutcome(ctx context.Context, r operator.Run) ui.StatusProps {
	switch r.Outcome {
	case "":
		return ui.StatusProps{Label: T(ctx, "admin.run.now"), Tone: ui.Info, Live: true}
	case "submitted":
		return ui.StatusProps{Label: T(ctx, "admin.run.submitted"), Tone: ui.Success}
	case "parked", "asked", "guard":
		return ui.StatusProps{Label: T(ctx, "admin.run."+r.Outcome)}
	case "expired":
		return ui.StatusProps{Label: T(ctx, "admin.run.expired"), Tone: ui.Warning}
	}
	return ui.StatusProps{Label: T(ctx, "admin.run.failed"), Tone: ui.Warning}
}

// lookStep is a state in words, or a step as the runner named it.
func lookStep(ctx context.Context, text string) string {
	if t := T(ctx, "admin.app."+text); t != "admin.app."+text {
		return t
	}
	return text
}
