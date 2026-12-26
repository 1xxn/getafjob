package app

import (
	"context"
	"log/slog"
	"testing"
	"testing/synctest"
	"time"
)

type drainFunc func(ctx context.Context) error

func (f drainFunc) Drain(ctx context.Context) error { return f(ctx) }

func TestAfterDrain(t *testing.T) {
	quiet := slog.New(slog.DiscardHandler)
	for name, c := range map[string]struct {
		sends time.Duration // how long the last application takes
		want  time.Duration // when the servers stop
	}{
		"nothing on the way":     {0, 0},
		"waits for the last one": {30 * time.Second, 30 * time.Second},
		"not for ever":           {time.Hour, 90 * time.Second},
	} {
		t.Run(name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				ctx, stop := context.WithCancel(t.Context())
				out, cancel := afterDrain(ctx, drainFunc(func(ctx context.Context) error {
					select {
					case <-time.After(c.sends):
						return nil
					case <-ctx.Done():
						return ctx.Err()
					}
				}), 90*time.Second, quiet)
				defer cancel()
				time.Sleep(time.Minute)
				if out.Err() != nil {
					t.Fatal("ended before the signal")
				}
				stop()
				begin := time.Now()
				<-out.Done()
				if got := time.Since(begin); got != c.want {
					t.Errorf("stopped after %s, want %s", got, c.want)
				}
			})
		})
	}
}

func TestAfterDrainEndsWithoutSignal(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		_, cancel := afterDrain(t.Context(), drainFunc(func(context.Context) error {
			t.Error("drained without a signal")
			return nil
		}), time.Minute, slog.New(slog.DiscardHandler))
		cancel()
		synctest.Wait()
	})
}
