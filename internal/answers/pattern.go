package answers

import (
	"regexp"
	"sync"
)

var patterns sync.Map // pattern to *regexp.Regexp

// match returns the compiled pattern; each one is compiled once.
func match(pattern string) *regexp.Regexp {
	if rx, ok := patterns.Load(pattern); ok {
		return rx.(*regexp.Regexp) //nolint:errcheck,forcetypeassert // only compiled patterns are stored
	}
	rx := regexp.MustCompile(pattern)
	patterns.Store(pattern, rx)
	return rx
}

func has(text, pattern string) bool { return match(pattern).MatchString(text) }
