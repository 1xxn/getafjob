package views

import (
	"context"
	"slices"
	"strings"
	"time"

	"github.com/1xxn/getafjob/internal/operator"
	"github.com/1xxn/getafjob/internal/web/views/ui"
)

// Console is the frame of the operator's pages. Shell.Console is nil on all others.
type Console struct {
	Owner    bool   // false: somebody of support, who sees customers and messages
	Messages int    // conversations that wait for an answer
	Query    string // what was searched for last
}

// WithConsole puts the operator's frame around the pages of a request.
func WithConsole(ctx context.Context, c *Console) context.Context {
	s := ShellFrom(ctx)
	s.Console = c
	return WithShell(ctx, s)
}

// place is a page of the console in its navigation.
type place struct {
	Key, Href, Icon string
	Support         bool // open to support
	Sub             []place
}

// consolePlaces are the pages an operator goes to, in the order of their questions; the last two are looked up now and then.
var consolePlaces = []place{
	{Key: "admin.nav.overview", Href: "/admin", Icon: "overview", Support: true},
	{Key: "admin.nav.customers", Href: "/admin/customers", Icon: "people", Support: true},
	{Key: "admin.nav.messages", Href: "/admin/messages", Icon: "message", Support: true, Sub: []place{
		{Key: "admin.nav.snippets", Href: "/admin/messages/answers", Support: true}, {Key: "admin.nav.announcements", Href: "/admin/messages/announcements"}}},
	{Key: "admin.nav.applications", Href: "/admin/applications", Icon: "send", Support: true},
	{Key: "admin.nav.jobs", Href: "/admin/jobs", Icon: "case", Sub: []place{
		{Key: "admin.nav.sources", Href: "/admin/jobs/sources"}, {Key: "admin.nav.crawler", Href: "/admin/jobs/crawler"}}},
	{Key: "admin.nav.money", Href: "/admin/money", Icon: "euro", Sub: []place{
		{Key: "admin.nav.plans", Href: "/admin/money/plans"}, {Key: "admin.nav.codes", Href: "/admin/money/codes"}, {Key: "admin.nav.records", Href: "/admin/money/records"}}},
	{Key: "admin.nav.operation", Href: "/admin/operation", Icon: "server", Sub: []place{
		{Key: "admin.nav.errors", Href: "/admin/operation/errors"}, {Key: "admin.nav.mails", Href: "/admin/operation/mails"}}},
	{Key: "admin.nav.settings", Href: "/admin/settings", Icon: "settings"},
	{Key: "admin.nav.log", Href: "/admin/log", Icon: "log"},
}

func (c *Console) places() []place {
	open := func(list []place) []place {
		return slices.DeleteFunc(slices.Clone(list), func(p place) bool { return !c.Owner && !p.Support })
	}
	out := open(consolePlaces)
	for i := range out {
		out[i].Sub = open(out[i].Sub)
	}
	return out
}

// holds reports whether the path is this place or a page in it.
func (p place) holds(path string) bool {
	return path == p.Href || p.Href != "/admin" && strings.HasPrefix(path, p.Href+"/")
}

// current is true for the innermost place of the path, so that one entry of the navigation is marked.
func (p place) current(path string) bool {
	return p.holds(path) && !slices.ContainsFunc(p.Sub, func(s place) bool { return s.holds(path) })
}

// MayOpen reports whether the reader of the console may open an address of it.
func (c *Console) MayOpen(href string) bool {
	path, _, _ := strings.Cut(href, "?")
	return slices.ContainsFunc(c.places(), func(p place) bool {
		return p.holds(path) && (p.Href != "/admin" || path == p.Href)
	})
}

func (s Shell) console() Console {
	if s.Console == nil {
		return Console{}
	}
	return *s.Console
}

// List is where a page of a list stands: the search and filters in its address, and the way on.
type List struct {
	Path   string
	Params [][2]string // of the filters in force, in the order of the address
	Next   string      // cursor of the next page
	Paged  bool        // not the first page
}

// With is the address of the list with one filter changed, from its first page on.
func (l List) With(name, value string) string {
	var parts []string
	for _, p := range l.Params {
		if p[0] != name && p[1] != "" {
			parts = append(parts, p[0]+"="+urlQuery(p[1]))
		}
	}
	if value != "" {
		parts = append(parts, name+"="+urlQuery(value))
	}
	if len(parts) == 0 {
		return l.Path
	}
	return l.Path + "?" + strings.Join(parts, "&")
}

// Get is the value of a filter.
func (l List) Get(name string) string {
	for _, p := range l.Params {
		if p[0] == name {
			return p[1]
		}
	}
	return ""
}

// Narrowed reports whether a search or filter is in force.
func (l List) Narrowed() bool {
	return slices.ContainsFunc(l.Params, func(p [2]string) bool { return p[1] != "" && p[0] != "sort" })
}

func (l List) nextHref() string {
	if l.Next == "" {
		return ""
	}
	return l.With("after", l.Next)
}

func (l List) firstHref() string {
	if !l.Paged {
		return ""
	}
	return l.With("", "")
}

// Severity of an alert as a color and a word.
func severity(n int) (ui.Tone, string) {
	switch {
	case n >= operator.Urgent:
		return ui.Danger, "admin.level.urgent"
	case n == operator.Soon:
		return ui.Warning, "admin.level.soon"
	}
	return ui.Neutral, "admin.level.note"
}

func iso(t time.Time) string { return t.UTC().Format(time.RFC3339) }

// Percent of n in of as a whole number, or a word when there is nothing to count.
func Percent(ctx context.Context, n, of int) string {
	if of == 0 {
		return T(ctx, "admin.none")
	}
	return itoa((100*n+of/2)/of) + "\u00a0%"
}

// systemNames are the application systems as their makers write them.
var systemNames = map[string]string{"smartrecruiters": "SmartRecruiters", "successfactors": "SuccessFactors", "icims": "iCIMS", "join": "JOIN", "dvinci": "d.vinci",
	"softgarden": "softgarden", "onlyfy": "onlyfy", "rexx": "rexx", "concludis": "concludis", "coveto": "coveto", "heyrecruit": "heyrecruit", "linkedin": "LinkedIn",
	"stepstone": "StepStone", "bamboohr": "BambooHR"}

// SystemName is the name of an application system; the others get a capital letter.
func SystemName(ctx context.Context, key string) string {
	switch key {
	case "":
		return T(ctx, "admin.system.unknown")
	case "generic", "other", "web":
		return T(ctx, "admin.system.generic")
	}
	if n, ok := systemNames[strings.ToLower(key)]; ok {
		return n
	}
	return UpperFirst(key)
}
