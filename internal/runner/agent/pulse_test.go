package agent

import (
	"context"
	"errors"
	"testing"
	"time"
)

func TestPulse(t *testing.T) {
	const stall = 200 * time.Millisecond
	ctx, p := watch(t.Context(), stall)
	for range 6 { // it works: longer than the limit in all, never without a beat
		time.Sleep(stall / 3)
		p.beat()
	}
	p.rest(true) // waiting for somebody
	time.Sleep(2 * stall)
	if ctx.Err() != nil {
		t.Fatalf("stopped while it worked or waited: %v", context.Cause(ctx))
	}
	p.rest(false)
	select {
	case <-ctx.Done():
	case <-time.After(5 * time.Second):
		t.Fatal("a run that hangs is not stopped")
	}
	if !errors.Is(context.Cause(ctx), errStalled) {
		t.Fatalf("cause: %v", context.Cause(ctx))
	}
}
