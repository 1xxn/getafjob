package views

import (
	"context"

	"github.com/1xxn/getafjob/internal/web/views/ui"
)

func noticeOptions(ctx context.Context) []ui.Option {
	return []ui.Option{{Value: "1", Label: T(ctx, "styleguide.s.month1")}, {Value: "3", Label: T(ctx, "styleguide.s.month3"), Selected: true, Hint: T(ctx, "styleguide.s.tooltip")}}
}

// sgColors are the color tokens shown as swatches; the stylesheet has one .sg-<token> rule per entry.
var sgColors = []string{
	"bg", "surface", "surface-2", "sunken", "border", "border-strong", "text", "text-2", "text-3",
	"accent", "accent-soft", "accent-text", "on-accent", "success", "success-soft", "success-text",
	"warning", "warning-soft", "warning-text", "danger", "danger-soft", "danger-text", "info", "info-soft",
	"info-text", "focus",
}

// sgIcons lists every symbol of static/icons.svg; TestIconSprite keeps both in sync.
var sgIcons = []string{
	"home", "search", "briefcase", "bookmark", "live", "inbox", "check-circle", "check", "x", "chevron-down",
	"chevron-left", "chevron-right", "file", "copy", "user", "message", "settings", "shield", "bell", "sun",
	"moon", "monitor", "plus", "external", "more", "logout", "globe", "upload", "download", "trash", "filter",
	"refresh", "play", "pause", "clock", "send", "compass", "alert", "info", "calendar", "server", "database",
	"star", "lock", "ban",
}

// SGIcons returns the icon names of the sprite, for tests.
func SGIcons() []string { return sgIcons }

// ParseTheme accepts the manual theme values; anything else means "follow the system".
func ParseTheme(s string) string {
	if s == "light" || s == "dark" {
		return s
	}
	return ""
}
