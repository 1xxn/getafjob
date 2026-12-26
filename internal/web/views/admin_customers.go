package views

import (
	"context"
	"slices"
	"strings"
	"time"

	"github.com/1xxn/getafjob/internal/identity"
	"github.com/1xxn/getafjob/internal/operator"
	"github.com/1xxn/getafjob/internal/support"
	"github.com/1xxn/getafjob/internal/web/views/ui"
)

// CustomersData is the list of customers.
type CustomersData struct {
	Name   string
	List   List
	Rows   []operator.CustomerRow
	Total  int
	States []string
	Counts map[string]int // by state, "" is everybody
	Plans  [][2]string
	Mail   bool
}

func (d CustomersData) headline(ctx context.Context) string {
	all, help := d.Counts[""], d.Counts[operator.StateHelp]
	switch {
	case all == 0:
		return T(ctx, "admin.customers.none")
	case help > 0:
		return T(ctx, "admin.customers.help", "all", Number(ctx, all), "n", help)
	}
	return T(ctx, "admin.customers.fine", "n", Number(ctx, all))
}

func (d CustomersData) choices(ctx context.Context) []ui.Choice {
	out := make([]ui.Choice, 0, len(d.States))
	for _, s := range d.States {
		c := ui.Choice{Label: T(ctx, "admin.customers.state."+or(s, "all")), Href: d.List.With("state", s), Active: d.List.Get("state") == s}
		if n, ok := d.Counts[s]; ok && s != "" {
			c.Count = Number(ctx, n)
		}
		out = append(out, c)
	}
	return out
}

func (d CustomersData) planOptions(ctx context.Context) []ui.Option {
	now := d.List.Get("plan")
	out := []ui.Option{{Label: T(ctx, "admin.customers.any_plan")}, {Value: operator.PlanFree, Label: planLabel(ctx, d.Plans, operator.PlanFree)}}
	for _, p := range d.Plans {
		out = append(out, ui.Option{Value: p[0], Label: p[1]})
	}
	out = append(out, ui.Option{Value: operator.PlanGift, Label: planLabel(ctx, d.Plans, operator.PlanGift)})
	for i := range out {
		out[i].Selected = out[i].Value == now
	}
	return out
}

func (d CustomersData) sortOptions(ctx context.Context) []ui.Option {
	var out []ui.Option
	for _, s := range []string{"", operator.SortSeen, operator.SortSent} {
		out = append(out, ui.Option{Value: s, Label: T(ctx, "admin.customers.sort."+or(s, operator.SortNew)), Selected: d.List.Get("sort") == s})
	}
	return out
}

// planLabel is a plan in words; the operator names those that are sold.
func planLabel(ctx context.Context, plans [][2]string, key string) string {
	if key == operator.PlanFree || key == operator.PlanGift {
		return T(ctx, "admin.plan."+key)
	}
	for _, p := range plans {
		if p[0] == key {
			return p[1]
		}
	}
	return UpperFirst(key)
}

func customerState(ctx context.Context, r operator.CustomerRow) ui.StatusProps {
	if r.Help != "" {
		return ui.StatusProps{Label: T(ctx, "admin.help."+r.Help), Tone: ui.Warning}
	}
	p := ui.StatusProps{Label: T(ctx, "admin.state."+r.State)}
	switch r.State {
	case operator.StateRunning:
		p.Tone = ui.Success
	case operator.StateBlocked:
		p.Tone = ui.Danger
	}
	return p
}

// CustomerData is one customer.
type CustomerData struct {
	Name          string
	ID            string
	Customer      operator.Customer
	Owner, Self   bool
	Support       bool
	Billing       bool
	Plans         [][2]string
	Conversations []support.Conversation
	Form          Form
	Now           time.Time
}

func (d CustomerData) path(action string) string { return "/admin/customers/" + d.ID + action }

// who is how the headline calls the customer.
func (d CustomerData) who() string {
	if n := strings.TrimSpace(d.Customer.Name); n != "" {
		return n
	}
	return d.Customer.Email
}

// standing is the reason nothing goes out at all, or "" while the agent works. An open question holds up one
// application, not the agent.
func (d CustomerData) standing() string {
	a := d.Customer.Agent
	for _, w := range a.Reasons {
		if (w == operator.WhyQuestions || w == operator.WhyApproval) && (a.SentToday > 0 || a.Waiting["queued"]+a.Waiting["running"] > 0) {
			continue
		}
		return w
	}
	return ""
}

func (d CustomerData) headline(ctx context.Context) string {
	return T(ctx, "admin.customer.is."+or(d.standing(), "working"), "name", d.who(), "n", Number(ctx, d.Customer.Agent.SentToday))
}

func (d CustomerData) lead(ctx context.Context) string {
	c := d.Customer
	parts := []string{c.Email, planLabel(ctx, d.Plans, c.Plan), T(ctx, "admin.customer.since", "date", Date(ctx, c.Since))}
	if c.LastSeen != nil {
		parts = append(parts, T(ctx, "admin.customer.seen", "when", Since(ctx, *c.LastSeen)))
	}
	return strings.Join(parts, " · ")
}

// waiting are the open applications by state, in the order they come.
func (d CustomerData) waiting() (out []operator.Cause) {
	for _, s := range []string{"running", "queued", "needs_input"} {
		if n := d.Customer.Agent.Waiting[s]; n > 0 {
			out = append(out, operator.Cause{Code: s, Count: n})
		}
	}
	return out
}

func (d CustomerData) used(ctx context.Context) string {
	c := d.Customer
	if c.Limit == 0 {
		return T(ctx, "admin.customer.used_free", "n", Number(ctx, c.Used))
	}
	return T(ctx, "admin.customer.used", "n", Number(ctx, c.Used), "of", Number(ctx, c.Limit))
}

// giftFields are the values of the form for another allowance: what was typed, else twice the plan's until in a month.
func (d CustomerData) giftFields() Form {
	if d.Form.Values["per_month"] != "" || d.Form.Errors["per_month"] != "" || d.Form.Errors["reason"] != "" {
		return d.Form
	}
	return Form{Values: map[string]string{"per_month": itoa(max(2*d.Customer.Limit, 10)), "until": d.Now.AddDate(0, 1, 0).Format(time.DateOnly)}}
}

func (d CustomerData) giftOpen() bool {
	return slices.ContainsFunc([]string{"per_month", "reason", "until"}, func(n string) bool { return d.Form.Errors[n] != "" })
}

// stateTone colors the state of an application.
func stateTone(state string) ui.Tone {
	switch state {
	case "failed", "submit_unknown", "parked":
		return ui.Warning
	case "submitted", "confirmed", "interview", "offer":
		return ui.Success
	}
	return ui.Neutral
}

// appState is the state of an application in the operator's words, with the reason it stopped for.
func appState(ctx context.Context, state, reason string) string {
	t := T(ctx, "admin.app."+state)
	if reason != "" && (state == "failed" || state == "parked" || state == "needs_input") {
		return t + ": " + T(ctx, "admin.stop."+reason)
	}
	return t
}

// InvitationsData is the page to invite somebody.
type InvitationsData struct {
	Name          string
	Mail          bool
	Form          Form
	Link, To      string // of the invitation just made; shown once
	Expires       time.Time
	Sent, NotSent bool
	Open          []identity.PendingInvite
}

func (d InvitationsData) headline(ctx context.Context) string {
	if d.Link != "" {
		return T(ctx, "admin.invite.made", "email", d.To)
	}
	return T(ctx, "admin.invite.title")
}

func (d InvitationsData) lead(ctx context.Context) string {
	switch {
	case d.Sent:
		return T(ctx, "admin.invite.sent")
	case d.Link != "":
		return T(ctx, "admin.invite.pass_on")
	}
	return T(ctx, "admin.invite.text")
}

func customerColumns(ctx context.Context) []ui.Column {
	return []ui.Column{{Label: T(ctx, "admin.customers.who")}, {Label: T(ctx, "admin.customers.agent"), Corner: true}, {Label: T(ctx, "admin.customers.plan")}, {Label: T(ctx, "admin.customers.seen")}, {Label: T(ctx, "admin.customers.sent"), Num: true}}
}

func roleOptions(ctx context.Context, now string) []ui.Option {
	var out []ui.Option
	for _, r := range []string{"user", "support", "owner"} {
		out = append(out, ui.Option{Value: r, Label: T(ctx, "admin.role."+r), Selected: r == now})
	}
	return out
}

// firstMails are the latest mails, those that did not arrive first.
func firstMails(list []operator.MailEntry) []operator.MailEntry {
	out := slices.Clone(list)
	slices.SortStableFunc(out, func(a, b operator.MailEntry) int {
		bad := func(m operator.MailEntry) int {
			if m.Result == operator.MailSent {
				return 1
			}
			return 0
		}
		return bad(a) - bad(b)
	})
	return out[:min(len(out), 6)]
}

// mailName is a kind of mail in words.
func mailName(ctx context.Context, kind string) string {
	key := "admin.mail." + kind
	if t := T(ctx, key); t != key {
		return t
	}
	return T(ctx, "admin.mail.other")
}
