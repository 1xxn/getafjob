package app

import (
	"context"
	"io"
	"log/slog"
	"testing"

	"github.com/google/uuid"

	"github.com/1xxn/getafjob/internal/application"
	"github.com/1xxn/getafjob/internal/matching"
	"github.com/1xxn/getafjob/internal/notify"
)

type minScore int

func (m minScore) Settings(context.Context, uuid.UUID) (application.Settings, error) {
	return application.Settings{MinScore: int(m)}, nil
}

// freshJobs answers like matching.Listings.NewFits over jobs rated through job through.
type freshJobs struct {
	jobs    []matching.Item // best first
	through int64
	asked   []int64
}

func (f *freshJobs) NewFits(_ context.Context, _ uuid.UUID, after int64, min, n int) (matching.Fresh, error) {
	f.asked = append(f.asked, after)
	out := matching.Fresh{Through: f.through}
	for _, j := range f.jobs {
		if j.JobID > after && j.Score >= min {
			if out.Total++; len(out.Best) < n {
				out.Best = append(out.Best, j)
			}
		}
	}
	return out, nil
}

type progress map[uuid.UUID]int64

func (p progress) NewJobsThrough(_ context.Context, u uuid.UUID) (int64, error) { return p[u], nil }

func (p progress) SaveNewJobsThrough(_ context.Context, u uuid.UUID, through int64) error {
	p[u] = max(p[u], through)
	return nil
}

type sent []notify.Notification

func (s *sent) Notify(_ context.Context, n notify.Notification) error {
	*s = append(*s, n)
	return nil
}

// An alert names the best new job at or above the user's minimum fit and counts the others; jobs an earlier alert
// covered are not announced again (#717).
func TestNewJobAlert(t *testing.T) {
	u := uuid.New()
	jobs := &freshJobs{through: 14, jobs: []matching.Item{{JobID: 12, Title: "Go Developer", Company: "Acme GmbH", Score: 88},
		{JobID: 14, Title: "SRE", Company: "Globex AG", Score: 71}, {JobID: 13, Title: "Support", Company: "Initech", Score: 52}}}
	var out sent
	done := progress{}
	a := newJobAlert{settings: minScore(60), jobs: jobs, progress: done, notify: &out,
		logger: slog.New(slog.NewTextHandler(io.Discard, nil))}
	a.alert(t.Context(), u, 10)
	if len(out) != 1 || out[0].Key != "new_jobs" || out[0].Event != notify.EventNewJobs || out[0].URL != "/jobs" ||
		out[0].Params["n"] != 2 || out[0].Params["title"] != "Go Developer" || out[0].Params["fit"] != 88 {
		t.Fatalf("first alert: %+v", out)
	}
	if done[u] != 14 {
		t.Fatalf("covered through %d, want 14", done[u])
	}
	// A crawl that began before the pass asks from its own start: the pass's jobs stay announced once.
	a.alert(t.Context(), u, 8)
	if len(out) != 1 || jobs.asked[1] != 14 {
		t.Fatalf("second alert: %+v, asked %v", out, jobs.asked)
	}
	jobs.jobs, jobs.through = append(jobs.jobs, matching.Item{JobID: 20, Title: "Go Lead", Company: "Acme GmbH", Score: 90}), 20
	a.alert(t.Context(), u, 14)
	if len(out) != 2 || out[1].Key != "new_job" || out[1].URL != "/jobs/20" {
		t.Fatalf("one new job: %+v", out[1:])
	}
}
