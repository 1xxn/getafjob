package app

import (
	"context"
	"log/slog"
	"strconv"

	"github.com/google/uuid"

	"github.com/1xxn/getafjob/internal/application"
	"github.com/1xxn/getafjob/internal/matching"
	"github.com/1xxn/getafjob/internal/notify"
)

// newJobAlert announces a user's new jobs at or above their minimum fit once per match run (#717, ADR 0039): the
// best one by name, the others as a count. It remembers the newest job it covered, so a crawl that overlaps a watch
// pass announces no job twice.
type newJobAlert struct {
	settings interface {
		Settings(ctx context.Context, userID uuid.UUID) (application.Settings, error)
	}
	jobs interface {
		NewFits(ctx context.Context, userID uuid.UUID, after int64, minScore, n int) (matching.Fresh, error)
	}
	progress interface {
		NewJobsThrough(ctx context.Context, userID uuid.UUID) (int64, error)
		SaveNewJobsThrough(ctx context.Context, userID uuid.UUID, through int64) error
	}
	notify interface {
		Notify(ctx context.Context, n notify.Notification) error
	}
	logger *slog.Logger
}

// alert announces the user's fitting jobs after job after that no alert covered yet.
func (a newJobAlert) alert(ctx context.Context, u uuid.UUID, after int64) {
	if err := a.send(ctx, u, after); err != nil {
		a.logger.WarnContext(ctx, "new job alert", "user_id", u, "err", err)
	}
}

func (a newJobAlert) send(ctx context.Context, u uuid.UUID, after int64) error {
	done, err := a.progress.NewJobsThrough(ctx, u)
	if err != nil {
		return err
	}
	st, err := a.settings.Settings(ctx, u)
	if err != nil {
		return err
	}
	fresh, err := a.jobs.NewFits(ctx, u, max(after, done), st.MinScore, 1)
	if err != nil {
		return err
	}
	if fresh.Total > 0 && len(fresh.Best) > 0 {
		best := fresh.Best[0]
		n := notify.Notification{UserID: u, Event: notify.EventNewJobs, Key: "new_jobs", URL: "/jobs",
			Priority: notify.PriorityNormal,
			Params:   map[string]any{"n": fresh.Total, "title": best.Title, "company": best.Company, "fit": best.Score}}
		if fresh.Total == 1 {
			n.Key, n.URL = "new_job", "/jobs/"+strconv.FormatInt(best.JobID, 10)
		}
		if err := a.notify.Notify(ctx, n); err != nil {
			// A channel failed; the others may have delivered, so the jobs count as announced.
			a.logger.WarnContext(ctx, "new job alert not delivered everywhere", "user_id", u, "err", err)
		}
	}
	return a.progress.SaveNewJobsThrough(ctx, u, fresh.Through)
}
