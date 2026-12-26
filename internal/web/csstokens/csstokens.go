// Package csstokens takes the colors of the app from ui.css for the pages that have to work without it: the page Caddy
// shows during an update and the status page.
package csstokens

import (
	"errors"
	"fmt"
	"regexp"
	"strings"
)

// Declarations returns the custom properties called names from the light scheme (their first definition), and those of
// them that the dark scheme changes.
func Declarations(css string, names ...string) (light, dark string, err error) {
	at := strings.Index(css, "prefers-color-scheme: dark")
	if at < 0 {
		return "", "", errors.New("no dark scheme")
	}
	var l, d strings.Builder
	for _, name := range names {
		rx := regexp.MustCompile(`--` + regexp.QuoteMeta(name) + `:\s*([^;]+);`)
		m := rx.FindStringSubmatch(css)
		if m == nil {
			return "", "", fmt.Errorf("no token --%s", name)
		}
		fmt.Fprintf(&l, "--%s:%s;", name, m[1])
		if m := rx.FindStringSubmatch(css[at:]); m != nil {
			fmt.Fprintf(&d, "--%s:%s;", name, m[1])
		}
	}
	return l.String(), d.String(), nil
}
