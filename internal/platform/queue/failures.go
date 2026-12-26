package queue

import (
	"context"
	"errors"
	"fmt"

	"github.com/riverqueue/river"
	"github.com/riverqueue/river/rivertype"
)

// failures is a worker middleware that tells of jobs that failed. A job that put itself off or was canceled on purpose
// did not fail, and neither did one that was cut off because the worker stops.
type failures struct {
	river.MiddlewareDefaults
	tell func(ctx context.Context, kind string, err error)
}

var _ rivertype.WorkerMiddleware = (*failures)(nil)

// Work implements rivertype.WorkerMiddleware.
func (f *failures) Work(ctx context.Context, job *rivertype.JobRow, doInner func(context.Context) error) error {
	defer func() {
		if p := recover(); p != nil {
			f.tell(ctx, job.Kind, fmt.Errorf("panic: %v", p))
			panic(p) // River notes it at the job
		}
	}()
	err := doInner(ctx)
	var snooze *river.JobSnoozeError
	var cancel *river.JobCancelError
	if err != nil && !errors.As(err, &snooze) && !errors.As(err, &cancel) && !errors.Is(ctx.Err(), context.Canceled) {
		f.tell(ctx, job.Kind, err)
	}
	return err
}
