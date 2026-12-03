package sources

import (
	"testing"
	"time"
)

func TestPacerSlots(t *testing.T) {
	p := &pacer{gap: time.Second, next: map[string]time.Time{}}
	now := time.Date(2026, 12, 3, 12, 0, 0, 0, time.UTC)
	for i, want := range []time.Duration{0, time.Second, 2 * time.Second} {
		if got := p.slot("boards-api.greenhouse.io", now); got != want {
			t.Errorf("request %d waits %v, want %v", i, got, want)
		}
	}
	if got := p.slot("api.ashbyhq.com", now); got != 0 {
		t.Errorf("other host waits %v", got)
	}
	if got := p.slot("boards-api.greenhouse.io", now.Add(5*time.Second)); got != 0 {
		t.Errorf("after a pause waits %v", got)
	}
}
