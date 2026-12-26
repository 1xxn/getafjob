package views

import (
	"context"
	"math"
	"net/url"
	"time"

	"github.com/a-h/templ"

	"github.com/1xxn/getafjob/internal/support"
	"github.com/1xxn/getafjob/internal/support/articles"
	"github.com/1xxn/getafjob/internal/web/views/ui"
)

// HelpData fills the questions and answers: the page, the panel and the results while somebody types.
type HelpData struct {
	Name     string // of the user; empty: a visitor
	Query    string
	Articles []articles.Article
	Mine     []support.Conversation
	All      bool // show every conversation, not the last ones
	CanWrite bool
	Promise  support.Promise
	Ask      AskData // the form for visitors
}

// recent are the conversations the first page shows: the open ones and the last closed one.
func (d HelpData) recent() []support.Conversation {
	if d.All {
		return d.Mine
	}
	return d.Mine[:min(len(d.Mine), 3)]
}

// AskData fills the form to write to support.
type AskData struct {
	Topic   string
	App     *AppRef // the application it is about
	Look    bool
	Text    string
	Email   string // of a visitor
	Name    string
	Problem string
	Topics  []support.Topic
	Promise support.Promise
}

// ChatData fills a conversation.
type ChatData struct {
	Name    string // of the user; empty: a visitor
	Self    string // its address
	Send    string // where a new message goes
	Events  string // the stream that tells of changes
	Files   string // address of a file, without its ID
	T       support.Thread
	App     *AppRef
	Promise support.Promise
	Problem string
	Text    string // what was not sent
}

func (d ChatData) visitor() bool { return d.Name == "" }

// promise says when an answer comes, only as far as it is known.
func promise(ctx context.Context, p support.Promise) string {
	hours := int(math.Ceil(p.Within.Hours()))
	switch {
	case p.Here:
		return T(ctx, "help.promise.here")
	case hours == 0:
		return T(ctx, "help.promise.unknown")
	case hours == 1:
		return T(ctx, "help.promise.hour")
	case hours <= 24:
		return T(ctx, "help.promise.hours", "n", hours)
	}
	return T(ctx, "help.promise.days", "n", (hours+23)/24)
}

// chatState says in a few words where a conversation stands.
func chatState(ctx context.Context, c support.Conversation) string {
	if c.Unread > 0 {
		return T(ctx, "help.state.answer")
	}
	return T(ctx, "help.state."+string(c.State))
}

// who is the writer of a message above its first bubble, "" for the reader.
func who(ctx context.Context, m support.Message) string {
	if m.Kind != support.FromOperator {
		return ""
	}
	if m.Name == "" {
		return T(ctx, "help.support")
	}
	return T(ctx, "help.support_name", "name", m.Name)
}

// newDay reports whether a message begins another day than the one before.
func newDay(ctx context.Context, list []support.Message, i int) bool {
	return i == 0 || Weekday(ctx, list[i].At)+Date(ctx, list[i].At) != Weekday(ctx, list[i-1].At)+Date(ctx, list[i-1].At)
}

// seenAt is the index of the last message of the customer that support has read; -1: none.
func (d ChatData) seenAt() int {
	at := -1
	for i, m := range d.T.Messages {
		if m.Kind == support.FromCustomer && !m.At.After(d.T.OperatorReadAt) {
			at = i
		}
	}
	return at
}

func (d ChatData) mayLook() bool {
	return d.App != nil && !d.T.LookUntil.IsZero() && d.T.LookUntil.After(time.Now())
}

func helpSlug(a articles.Article) templ.SafeURL { return templ.URL("/help/" + a.Slug) }

func urlQuery(s string) string { return url.QueryEscape(s) }

func ofTopic(list []articles.Article, t support.Topic) (out []articles.Article) {
	for _, a := range list {
		if a.Topic == string(t) {
			out = append(out, a)
		}
	}
	return out
}

func topicOptions(ctx context.Context, d AskData) []ui.Option {
	out := make([]ui.Option, 0, len(d.Topics))
	for _, t := range d.Topics {
		out = append(out, ui.Option{Value: string(t), Label: T(ctx, "help.topic."+string(t)), Selected: string(t) == d.Topic})
	}
	return out
}
