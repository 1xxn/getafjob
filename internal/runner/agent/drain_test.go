package agent

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/1xxn/getafjob/internal/application"
	runnerv1 "github.com/1xxn/getafjob/internal/gen/proto/runner/v1"
	"github.com/1xxn/getafjob/internal/gen/proto/runner/v1/runnerv1connect"
	"github.com/1xxn/getafjob/internal/runner/browser"
)

type submits struct {
	runnerv1connect.RunnerServiceClient
	begun, bounced int
}

func (s *submits) BeginSubmit(context.Context, *runnerv1.BeginSubmitRequest) (*runnerv1.BeginSubmitResponse, error) {
	s.begun++
	return &runnerv1.BeginSubmitResponse{}, nil
}

func (s *submits) Bounced(context.Context, *runnerv1.BouncedRequest) (*runnerv1.BouncedResponse, error) {
	s.bounced++
	return &runnerv1.BouncedResponse{}, nil
}

func (s *submits) Submitted(context.Context, *runnerv1.SubmittedRequest) (*runnerv1.SubmittedResponse, error) {
	return &runnerv1.SubmittedResponse{}, nil
}

// Draining ends a run that fills in a form at once and one that is submitting only when the result is known; nothing is
// submitted afterwards.
func TestDrainLetsASubmitFinish(t *testing.T) {
	a, client := &Agent{}, &submits{}
	join := func() (*coordinator, context.Context, func()) {
		ctx, stop := context.WithCancelCause(t.Context())
		c := &coordinator{client: client, stop: stop}
		return c, ctx, a.drain.join(c)
	}
	filling, fillCtx, fillDone := join()
	sending, sendCtx, sendDone := join()
	if err := sending.BeginSubmit(sendCtx); err != nil {
		t.Fatal(err)
	}
	short, cancel := context.WithTimeout(t.Context(), 300*time.Millisecond)
	defer cancel()
	if err := a.Drain(short); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("drained during a submit: %v", err)
	}
	if !errors.Is(context.Cause(fillCtx), errDraining) || sendCtx.Err() != nil {
		t.Fatalf("filling run: %v, submitting run: %v", context.Cause(fillCtx), sendCtx.Err())
	}
	if err := filling.BeginSubmit(t.Context()); !errors.Is(err, errDraining) || client.begun != 1 {
		t.Fatalf("a drained run began a submit: %v, %d calls", err, client.begun)
	}
	fillDone()
	if err := sending.Submitted(sendCtx, true, browser.Effect{}); err != nil {
		t.Fatal(err)
	}
	if !errors.Is(context.Cause(sendCtx), errDraining) {
		t.Fatal("the run goes on after its submit")
	}
	sendDone()
	if err := a.Drain(t.Context()); err != nil {
		t.Fatal(err)
	}
	if _, late, _ := join(); !errors.Is(context.Cause(late), errDraining) {
		t.Fatal("a run leased while draining began goes on")
	}
	if runnerStopped != application.RunnerStopped || stepKept != application.StepKept {
		t.Fatal("runner and server use other words")
	}
}
