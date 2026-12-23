package views

import (
	"context"
	"strings"

	"github.com/1xxn/getafjob/internal/web/views/ui"
)

// NavCounts are the numbers next to navigation items.
type NavCounts struct {
	NeedsYou int // everything that waits for the user
	Running  int
}

// Shell is what the app frame needs besides the page: who is signed in, the theme, the current path and the
// counters. The page middleware stores it in the request context.
type Shell struct {
	UserName string
	Admin    bool
	Theme    string            // light, dark or empty (system)
	Path     string            // current path, for the active navigation item
	Back     string            // current path and query, where the theme and language forms return to
	Flash    string            // catalog key of a one-time message, shown as a toast
	Counts   func() *NavCounts // nil or returning nil: no counters
	// Maintenance shows admins the banner that the instance is in maintenance, with the button to end it.
	Maintenance bool
}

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
	Icon string
}

// navItems are the five pages of the product; everything else is reached from them or from the user menu.
var navItems = []navItem{
	{Key: "nav.today", Href: "/", Icon: "home"},
	{Key: "nav.jobs", Href: "/jobs", Icon: "briefcase"},
	{Key: "nav.applications", Href: "/applications", Icon: "send"},
	{Key: "nav.profile", Href: "/profile", Icon: "user"},
	{Key: "nav.autopilot", Href: "/autopilot", Icon: "compass"},
}

// active reports whether the navigation item is the current page or one of its sub pages.
func (n navItem) active(path string) bool {
	return path == n.Href || n.Href != "/" && strings.HasPrefix(path, n.Href+"/")
}

// layoutTheme is the page's forced theme, else the reader's choice.
func layoutTheme(ctx context.Context, p Page) string {
	if p.Theme != "" {
		return p.Theme
	}
	return ShellFrom(ctx).Theme
}

func themeIcon(t string) string {
	switch t {
	case "light":
		return "sun"
	case "dark":
		return "moon"
	}
	return "monitor"
}

func themeLabel(t string) string {
	if t == "" {
		return "nav.theme.system"
	}
	return "nav.theme." + t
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
