package views

import (
	"context"
	"strings"
	"time"

	"github.com/a-h/templ"
	"github.com/google/uuid"

	"github.com/1xxn/getafjob/internal/operator"
	"github.com/1xxn/getafjob/internal/support"
	"github.com/1xxn/getafjob/internal/web/views/ui"
)

// InboxView is a choice above the inbox.
type InboxView struct {
	Key    string
	States []support.State
}

// InboxData is what customers wrote.
type InboxData struct {
	Name   string
	Off    bool // support is switched off
	List   List
	Views  []InboxView
	Rows   []support.Conversation
	Counts map[support.State]int
	Report support.Report
	Here   bool // the reader's live chat is on
}

func (d InboxData) headline(ctx context.Context) string {
	switch n := d.Report.Open; {
	case d.Off:
		return T(ctx, "admin.inbox.off")
	case n == 0:
		return T(ctx, "admin.inbox.calm")
	case d.Report.Late > 0:
		return T(ctx, "admin.inbox.late", "n", n, "late", d.Report.Late)
	default:
		return T(ctx, "admin.inbox.waiting", "n", n)
	}
}

// lead says how fast answers came lately, once there are enough of them.
func (d InboxData) lead(ctx context.Context) string {
	r := d.Report
	if d.Off {
		return T(ctx, "admin.inbox.off_text")
	}
	if r.Answered == 0 {
		return ""
	}
	t := T(ctx, "admin.inbox.speed", "half", Span(ctx, r.Half))
	if r.Yes+r.No > 0 {
		t += " " + T(ctx, "admin.inbox.helped", "share", Percent(ctx, r.Yes, r.Yes+r.No))
	}
	return t
}

func (d InboxData) choices(ctx context.Context) []ui.Choice {
	var out []ui.Choice
	for _, v := range d.Views {
		c := ui.Choice{Label: T(ctx, "admin.inbox.view."+or(v.Key, "open")), Href: d.List.With("state", v.Key), Active: d.List.Get("state") == v.Key}
		if v.Key != "mine" && len(v.States) > 0 {
			n := 0
			for _, s := range v.States {
				n += d.Counts[s]
			}
			if n > 0 {
				c.Count = Number(ctx, n)
			}
		}
		out = append(out, c)
	}
	return out
}

func (d InboxData) topicOptions(ctx context.Context) []ui.Option {
	out := []ui.Option{{Label: T(ctx, "admin.inbox.any_topic")}}
	for _, t := range support.Topics {
		out = append(out, ui.Option{Value: string(t), Label: T(ctx, "help.topic."+string(t)), Selected: d.List.Get("topic") == string(t)})
	}
	return out
}

// chatWho is whom a conversation is with.
func chatWho(ctx context.Context, c support.Conversation) string {
	return or(strings.TrimSpace(or(c.Name, c.Visitor.Name)), or(or(c.Email, c.Visitor.Email), T(ctx, "admin.inbox.somebody")))
}

func waits(c support.Conversation) bool {
	return c.State == support.New || c.State == support.WaitsForUs
}

// about is the line below the name in the inbox: topic, where it stands and who takes care of it.
func about(ctx context.Context, c support.Conversation) string {
	parts := []string{T(ctx, "help.topic."+string(c.Topic))}
	if c.User == uuid.Nil {
		parts = append(parts, T(ctx, "admin.inbox.visitor"))
	}
	if c.Assignee != "" {
		parts = append(parts, c.Assignee)
	}
	return strings.Join(parts, " · ")
}

// ThreadData is one conversation.
type ThreadData struct {
	Name          string
	Me            uuid.UUID
	T             support.Thread
	Customer      *CustomerData // nil: a visitor
	Colleagues    []support.Colleague
	Snippets      []support.Snippet
	Text, Problem string // an answer that was not taken
}

func (d ThreadData) self() string { return "/admin/messages/" + d.T.ID.String() }

func (d ThreadData) lead(ctx context.Context) string {
	c := d.T.Conversation
	state := T(ctx, "admin.chat.state."+string(c.State))
	if !c.WaitingSince.IsZero() && waits(c) {
		state = T(ctx, "admin.chat.waits", "time", Span(ctx, time.Since(c.WaitingSince)))
	}
	return strings.Join([]string{T(ctx, "help.topic."+string(c.Topic)), "#" + i64(c.Number), state}, " · ")
}

func (d ThreadData) assignOptions(ctx context.Context) []ui.Option {
	out := []ui.Option{{Label: T(ctx, "admin.chat.nobody"), Selected: d.T.Assigned == uuid.Nil}}
	for _, c := range d.Colleagues {
		out = append(out, ui.Option{Value: c.ID.String(), Label: c.Name, Selected: c.ID == d.T.Assigned})
	}
	return out
}

// readAt is the index of the last answer the customer has read; -1: none.
func (d ThreadData) readAt() int {
	at := -1
	for i, m := range d.T.Messages {
		if m.Kind == support.FromOperator && (m.Mail == support.MailRead || !m.At.After(d.T.CustomerReadAt)) {
			at = i
		}
	}
	return at
}

func (d ThreadData) mayLook() bool { return d.T.LookUntil.After(time.Now()) }

// SnippetsData are the saved answers.
type SnippetsData struct {
	Name    string
	List    []support.Snippet
	Typed   support.Snippet // what was not taken
	Problem string
}

// AnnouncementsData are the messages to everybody.
type AnnouncementsData struct {
	Name  string
	List  []operator.Announcement
	Form  Form
	Mail  bool
	Plans [][2]string
	Now   time.Time
}

func (d AnnouncementsData) running() (n int) {
	for _, a := range d.List {
		if d.runs(a) {
			n++
		}
	}
	return n
}

func (d AnnouncementsData) runs(a operator.Announcement) bool {
	return a.Stopped == nil && (a.Until.IsZero() || a.Until.After(d.Now))
}

func (d AnnouncementsData) headline(ctx context.Context) string {
	if n := d.running(); n > 0 {
		return T(ctx, "admin.announce.running", "n", n)
	}
	return T(ctx, "admin.announce.quiet")
}

func (d AnnouncementsData) state(ctx context.Context, a operator.Announcement) ui.StatusProps {
	switch {
	case a.Stopped != nil:
		return ui.StatusProps{Label: T(ctx, "admin.announce.stopped")}
	case !d.runs(a):
		return ui.StatusProps{Label: T(ctx, "admin.announce.over")}
	case a.From.After(d.Now):
		return ui.StatusProps{Label: T(ctx, "admin.announce.from", "when", DateTime(ctx, a.From)), Tone: ui.Info}
	}
	return ui.StatusProps{Label: T(ctx, "admin.announce.now"), Tone: ui.Success}
}

// reach is whom an announcement goes to and how.
func (d AnnouncementsData) reach(ctx context.Context, a operator.Announcement) string {
	var parts []string
	if a.Audience == operator.AudienceAll {
		parts = append(parts, T(ctx, "admin.announce.all"))
	} else {
		parts = append(parts, T(ctx, "admin.announce.plan", "plan", planLabel(ctx, d.Plans, a.Audience)))
	}
	if a.Banner {
		parts = append(parts, T(ctx, "admin.announce.in_app"))
	}
	if a.Mail {
		parts = append(parts, T(ctx, "admin.announce.mailed", "n", Number(ctx, a.Mailed), "of", Number(ctx, a.People)))
	}
	if a.Failed > 0 {
		parts = append(parts, T(ctx, "admin.announce.failed", "n", a.Failed))
	}
	return strings.Join(parts, " · ")
}

func (d AnnouncementsData) audiences(ctx context.Context) []ui.Option {
	out := []ui.Option{{Value: operator.AudienceAll, Label: T(ctx, "admin.announce.all")}}
	if len(d.Plans) > 0 {
		out = append(out, ui.Option{Value: operator.PlanFree, Label: T(ctx, "admin.announce.plan", "plan", planLabel(ctx, d.Plans, operator.PlanFree))})
	}
	for _, p := range d.Plans {
		out = append(out, ui.Option{Value: p[0], Label: T(ctx, "admin.announce.plan", "plan", p[1])})
	}
	for i := range out {
		out[i].Selected = out[i].Value == d.Form.Values["audience"]
	}
	return out
}

// appName is the application a conversation is about, by its company when it is one of the last ones.
func (d ThreadData) appName(ctx context.Context) string {
	for _, a := range d.Customer.Customer.Applications {
		if a.ID == d.T.Application {
			return a.Company
		}
	}
	return T(ctx, "help.topic.application")
}

func hereMode(on bool) string {
	if on {
		return "on"
	}
	return "off"
}

func hereNext(on bool) string {
	if on {
		return "0"
	}
	return "1"
}

func disabledUnless(ok bool) templ.Attributes {
	if ok {
		return nil
	}
	return templ.Attributes{"disabled": true}
}
