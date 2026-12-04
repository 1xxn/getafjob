package sources

import (
	"encoding/json"
	"testing"
	"time"
)

// A publication time needs a zone; a bare day or a local time is no time for the detection lag (#718).
func TestStamp(t *testing.T) {
	want := time.Date(2026, 10, 20, 13, 0, 0, 0, time.UTC)
	for in, ok := range map[string]bool{
		"2026-10-20T09:00:00-04:00":       true,
		"2026-10-20T13:00:00.000Z":        true,
		"2026-10-20 13:00:00 UTC":         true,
		"Tue, 20 Oct 2026 13:00:00 GMT":   true,
		"Tue, 20 Oct 2026 15:00:00 +0200": true,
		"2026-10-20":                      false,
		"2026-10-20T13:00:00":             false,
		"Tue, 20 Oct 2026 13:00:00 CET":   false,
		"2026-10-20T00:00:00Z":            false, // a day written as a time
		"2026-10-20T00:00:00+02:00":       false,
		"":                                false,
	} {
		got := stamp(in)
		if ok && !got.Equal(want) || !ok && !got.IsZero() {
			t.Errorf("stamp(%q) = %v", in, got)
		}
	}
	if got := epochStamp(json.Number("1792501200000")); !got.Equal(want) {
		t.Errorf("epoch ms = %v", got)
	}
	if got := epochStamp(json.Number("1792501200")); !got.Equal(want) {
		t.Errorf("epoch s = %v", got)
	}
	if got := epochStamp(json.Number("1792454400")); !got.IsZero() {
		t.Errorf("epoch at midnight = %v", got)
	}
	if got := epochStamp(""); !got.IsZero() {
		t.Errorf("no epoch = %v", got)
	}
}
