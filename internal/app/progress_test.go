package app

import (
	"context"
	"io"
	"log/slog"
	"testing"

	"github.com/1xxn/getafjob/internal/discovery"
)

// The sink writes only the latest progress of each run per flush, and nothing when no run reported (#755).
func TestProgressSink(t *testing.T) {
	var saved []discovery.Progress
	s := newProgressSink(func(_ context.Context, p discovery.Progress) error {
		saved = append(saved, p)
		return nil
	}, slog.New(slog.NewTextHandler(io.Discard, nil)))
	s.report(discovery.Progress{Run: 1, Read: 1})
	s.report(discovery.Progress{Run: 1, Read: 2})
	s.report(discovery.Progress{Run: 2, Read: 5})
	s.flush(t.Context())
	if len(saved) != 2 {
		t.Fatalf("saved %+v", saved)
	}
	for _, p := range saved {
		if p.Run == 1 && p.Read != 2 {
			t.Errorf("run 1 saved %+v, want the latest", p)
		}
	}
	s.flush(t.Context())
	if len(saved) != 2 {
		t.Errorf("second flush wrote %d", len(saved)-2)
	}
}
