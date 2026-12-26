package views

import (
	"context"
	"strings"
	"time"

	"github.com/1xxn/getafjob/internal/web/views/ui"
)

// RunState is what the agent does right now, in the top bar.
type RunState struct {
	Mode            string     // on, paused or off
	Sent, Limit     int        // today
	Month, PerMonth int        // the plan's applications; PerMonth 0: no limit
	FreeAt          *time.Time // when the oldest of them stops counting
}

// Done reports that nothing more goes out today, Used that the plan's applications are used up.
func (r RunState) Done() bool { return r.Limit > 0 && r.Sent >= r.Limit }

// Used reports that the plan's applications are used up.
func (r RunState) Used() bool { return r.PerMonth > 0 && r.Month >= r.PerMonth }

// NavState are the numbers of the frame: what waits for the user, and what the agent does.
type NavState struct {
	NeedsYou int
	Answers  int // of support, not read yet
	Run      RunState
}

// Shell is what the app frame needs besides the page: who is signed in, the theme, the current path and the
// counters. The page middleware stores it in the request context.
type Shell struct {
	UserName string
	Admin    bool
	Theme    string           // light, dark or empty (system)
	Path     string           // current path, for the active navigation item
	Back     string           // current path and query, where the forms of the frame return to
	Flash    string           // catalog key of a one-time message, shown as a toast
	Nav      func() *NavState // nil or returning nil: no numbers
	// Announcements reads what the operator tells everybody; nil: nothing to show.
	Announcements func() []Announcement
	// Plan reads the plan of the user; nil, or returning nil: the instance sells none.
	Plan func() *PlanBar
	// NewTerms reports whether the user has yet to agree to the terms as they are now; nil: nobody asks.
	NewTerms func() bool
	// Maintenance shows admins the banner that the instance is in maintenance, with the button to end it.
	Maintenance bool
	Console     *Console // the operator's frame; nil: the user's own
	// Operator reports that somebody has put their name to this instance: there is an imprint and there are terms.
	Operator bool
}

// Announcement is a message of the operator in the language of the reader.
type Announcement struct{ ID, Title, Text string }

type shellKey struct{}

// WithShell stores the frame data for Layout.
func WithShell(ctx context.Context, s Shell) context.Context {
	return context.WithValue(ctx, shellKey{}, s)
}

// ShellFrom returns the frame data of the request (zero value if none).
func ShellFrom(ctx context.Context) Shell {
	s, _ := ctx.Value(shellKey{}).(Shell)
	return s
}

type navItem struct {
	Key  string // catalog key of the label
	Href string
	Icon string   // on phones
	Also []string // paths that belong to the place
}

// navItems are the four places of the product; everything else is reached from them or from the menu.
var navItems = []navItem{
	{Key: "nav.agent", Href: "/", Icon: "play", Also: []string{"/results", "/report", "/history"}},
	{Key: "nav.jobs", Href: "/jobs", Icon: "search"},
	{Key: "nav.applications", Href: "/applications", Icon: "send", Also: []string{"/round"}},
	{Key: "nav.me", Href: "/me", Icon: "user"},
}

// active reports whether the navigation item is the current page or one of its sub pages.
func (n navItem) active(path string) bool {
	under := func(p string) bool { return path == p || p != "/" && strings.HasPrefix(path, p+"/") }
	for _, p := range n.Also {
		if under(p) {
			return true
		}
	}
	return under(n.Href)
}

// layoutTheme is the page's forced theme, else the reader's choice.
func layoutTheme(ctx context.Context, p Page) string {
	if p.Theme != "" {
		return p.Theme
	}
	return ShellFrom(ctx).Theme
}

// ParseTheme accepts the manual theme values; anything else means "follow the system".
func ParseTheme(s string) string {
	if s == "light" || s == "dark" {
		return s
	}
	return ""
}

func boolAttr(b bool) string {
	if b {
		return "true"
	}
	return "false"
}

// shellFor returns the frame data of the request; the page's user name wins when the context has none.
func shellFor(ctx context.Context, p Page) Shell {
	s := ShellFrom(ctx)
	if s.UserName == "" {
		s.UserName = p.UserName
	}
	if s.Back == "" {
		s.Back = "/"
	}
	return s
}

// flashTone shows what did not work out as a warning.
func flashTone(key string) ui.Tone {
	if strings.HasSuffix(key, "_failed") || strings.Contains(key, ".not_started.") {
		return ui.Warning
	}
	return ui.Success
}

// runLabel is the running state in words, short on phones.
func runLabel(ctx context.Context, r RunState, short bool) string {
	key := "run." + r.Mode
	switch {
	case r.Mode == "on" && r.Used():
		key = "run.used"
	case r.Mode == "on" && r.Done():
		key = "run.done"
	}
	if short {
		key += ".short"
	}
	return T(ctx, key, "sent", r.Sent, "limit", r.Limit)
}
