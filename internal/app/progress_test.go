package app

import (
	"context"
	"io"
	"log/slog"
	"testing"
	"time"

	"github.com/1xxn/getafjob/internal/discovery"
)

// The sink writes only the latest progress of each run per flush, with the Workday lanes of the moment (#802), and
// nothing when no run reported (#755).
func TestProgressSink(t *testing.T) {
	var saved []discovery.Progress
	lanes := func(time.Time) []discovery.LaneState { return []discovery.LaneState{{Lane: "wd5", Requests: 3}} }
	s := newProgressSink(func(_ context.Context, p discovery.Progress) error {
		saved = append(saved, p)
		return nil
	}, lanes, slog.New(slog.NewTextHandler(io.Discard, nil)))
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
		if len(p.Lanes) != 1 || p.Lanes[0].Requests != 3 {
			t.Errorf("run %d saved lanes %+v", p.Run, p.Lanes)
		}
	}
	s.flush(t.Context())
	if len(saved) != 2 {
		t.Errorf("second flush wrote %d", len(saved)-2)
	}
}
