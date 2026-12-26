package application_test

import (
	"strings"
	"testing"
	"time"

	"github.com/1xxn/getafjob/internal/application"
)

// The lease finds a system by the last two parts of a host, so an entry of another form would never apply.
func TestSystems(t *testing.T) {
	index := application.SystemIndex(application.Systems)
	n := len(application.Systems)
	for _, s := range application.Systems {
		n += len(s.Hosts)
		for _, h := range s.Hosts {
			if strings.Count(h, ".") != 1 || strings.ToLower(h) != h {
				t.Errorf("%s: %q is not a domain of two parts", s.Key, h)
			}
		}
		if s.Parallel < 1 || s.Parallel > 4 || s.Gap < 30*time.Second {
			t.Errorf("%s takes %d at a time, one every %v: that is not polite", s.Key, s.Parallel, s.Gap)
		}
	}
	if len(index) != n {
		t.Errorf("%d entries for %d keys and domains: one is there twice", len(index), n)
	}
}
