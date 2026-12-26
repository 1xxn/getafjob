package agent

import (
	"context"
	"time"

	runnerv1 "github.com/1xxn/getafjob/internal/gen/proto/runner/v1"
	"github.com/1xxn/getafjob/internal/runner/browser"
)

// browserClosed is the park reason of a run whose page went away with the user's browser: the server queues it again.
const browserClosed = runnerStopped

// Home is a page in the user's own browser, where the extension carries out the steps, and what a run there needs beside it.
type Home struct {
	Page browser.Far
	// Print turns a page into a PDF.
	Print func(ctx context.Context, page string) ([]byte, error)
	// Resume tells the server that the user did what the page wanted.
	Resume func(ctx context.Context) error
}

// RunHome runs a leased application in the user's own browser.
func (a *Agent) RunHome(ctx context.Context, run *runnerv1.Run, h Home) error {
	return a.runOne(ctx, run, &h)
}

// stayAlive tells the gateway that the run is there; a page at home has no live view that would.
func (a *Agent) stayAlive(ctx context.Context, tok string) func() {
	ctx, stop := context.WithCancel(ctx)
	go func() {
		t := time.NewTicker(20 * time.Second)
		defer t.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-t.C:
				_, _ = a.Client.Handoff(auth(ctx, tok), &runnerv1.HandoffRequest{})
			}
		}
	}()
	return stop
}

// homeLook watches a page the user has in front of them until it wants nothing more. Two looks have to agree, so that a
// code is not taken half typed.
type homeLook struct {
	last    string
	resumed bool
}

func (l *homeLook) done(w *worker) (bool, error) {
	if l.resumed {
		return false, nil
	}
	now, err := w.engine.Cleared(w.page)
	if err != nil {
		return false, err
	}
	l.resumed = now != "" && now == l.last
	l.last = now
	return l.resumed, nil
}

// print makes a PDF of a page for a run in a user's browser.
func (a *Agent) print(ctx context.Context, p *runnerv1.Print) {
	ctx, cancel := context.WithTimeout(ctx, 90*time.Second)
	defer cancel()
	pdf, err := func() ([]byte, error) {
		b, err := browser.Launch(ctx, a.Browser)
		if err != nil {
			return nil, err
		}
		defer func() { _ = b.Close(context.WithoutCancel(ctx)) }()
		return b.PagePDF(p.GetPage())
	}()
	if err != nil {
		a.log().WarnContext(ctx, "document not printed", "err", err)
	}
	if _, err := a.Client.Printed(auth(ctx, a.Secret), &runnerv1.PrintedRequest{Id: p.GetId(), Pdf: pdf}); err != nil {
		a.log().WarnContext(ctx, "printed document not taken", "err", err)
	}
}
