// Package views holds the templ components of the web UI. Every text comes from the message catalogs.
package views

//go:generate go tool templ generate
//go:generate go run ./staticpage

import (
	"context"
	"time"

	"github.com/1xxn/getafjob/internal/platform/i18n"
)

type (
	localeKey   struct{}
	zoneKey     struct{}
	featuresKey struct{}
)

// Features are the optional features the operator switched on (ADR 0034); pages show nothing of the others.
type Features struct {
	Extension, HomeRunner, Ntfy, Mailbox, EasyApply bool
}

// Connections reports whether Settings > Connections has anything to offer.
func (f Features) Connections() bool {
	return f.Extension || f.HomeRunner || f.Mailbox || f.EasyApply
}

// Runners are the places applications can be sent from: the server, and the home runner and the extension when on.
func (f Features) Runners() []string {
	out := []string{"server"}
	if f.HomeRunner {
		out = append(out, "home_runner")
	}
	if f.Extension {
		out = append(out, "extension")
	}
	return out
}

// WithFeatures stores the switched-on features for the pages of a request.
func WithFeatures(ctx context.Context, f Features) context.Context {
	return context.WithValue(ctx, featuresKey{}, f)
}

// Enabled returns the switched-on features of the request (none without WithFeatures).
func Enabled(ctx context.Context) Features {
	f, _ := ctx.Value(featuresKey{}).(Features)
	return f
}

// WithZone stores the instance time zone for When; nil keeps UTC.
func WithZone(ctx context.Context, loc *time.Location) context.Context {
	if loc == nil {
		return ctx
	}
	return context.WithValue(ctx, zoneKey{}, loc)
}

// Zone returns the instance time zone of the request (UTC without one).
func Zone(ctx context.Context) *time.Location {
	if loc, ok := ctx.Value(zoneKey{}).(*time.Location); ok {
		return loc
	}
	return time.UTC
}

// WithLocale stores the reader's locale for T.
func WithLocale(ctx context.Context, l i18n.Locale) context.Context {
	return context.WithValue(ctx, localeKey{}, l)
}

// Locale returns the reader's locale (default English).
func Locale(ctx context.Context) i18n.Locale {
	if l, ok := ctx.Value(localeKey{}).(i18n.Locale); ok {
		return l
	}
	return i18n.Default
}

// T renders a catalog text in the reader's locale; params come in name/value pairs.
func T(ctx context.Context, key string, params ...any) string {
	var m map[string]any
	if len(params) > 1 {
		m = make(map[string]any, len(params)/2)
		for i := 0; i+1 < len(params); i += 2 {
			if k, ok := params[i].(string); ok {
				m[k] = params[i+1]
			}
		}
	}
	return i18n.T(Locale(ctx), key, m)
}

// Page is the frame data of every page.
type Page struct {
	Title    string
	UserName string // empty: signed out
	// Passkeys loads the passkey script (pages with passkey buttons).
	Passkeys bool
	// Theme forces "light" or "dark"; empty follows the system setting.
	Theme string
	// StyleGuide loads the style guide styles (development builds only).
	StyleGuide bool
	// Width WidthForm keeps the page in one column of form width; empty is the full page.
	Width string
	// Focus frames a task without the navigation: the brand and a way out (the setup).
	Focus bool
}

// WidthForm is the width of forms, see Page.Width.
const WidthForm = "form"
