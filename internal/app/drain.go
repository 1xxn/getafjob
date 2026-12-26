package app

import (
	"context"
	"log/slog"
	"time"
)

// drainer stops taking work and returns once nothing is being sent any more, or with the error of ctx when the time is up.
type drainer interface {
	Drain(ctx context.Context) error
}

// afterDrain returns a context that ends after ctx ended and d has drained, at most timeout later: servers that run on
// it keep answering while the last applications go out.
func afterDrain(ctx context.Context, d drainer, timeout time.Duration, logger *slog.Logger) (context.Context, context.CancelFunc) {
	out, stop := context.WithCancel(context.WithoutCancel(ctx))
	go func() {
		select {
		case <-ctx.Done():
		case <-out.Done():
			return
		}
		defer stop()
		begin := time.Now()
		dctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), timeout)
		defer cancel()
		if err := d.Drain(dctx); err != nil {
			logger.Error("stopping while an application was being sent: it is marked as unclear", "err", err)
			return
		}
		logger.Info("drained, nothing is being sent", "duration_ms", time.Since(begin).Milliseconds())
	}()
	return out, stop
}
