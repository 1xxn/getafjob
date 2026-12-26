//go:build browser

package agent

import (
	"bytes"
	"context"
	"os"
	"testing"

	runnerv1 "github.com/1xxn/getafjob/internal/gen/proto/runner/v1"
	"github.com/1xxn/getafjob/internal/gen/proto/runner/v1/runnerv1connect"
	"github.com/1xxn/getafjob/internal/runner/browser"
)

type printClient struct {
	runnerv1connect.RunnerServiceClient
	got *runnerv1.PrintedRequest
}

func (c *printClient) Printed(_ context.Context, r *runnerv1.PrintedRequest) (*runnerv1.PrintedResponse, error) {
	c.got = r
	return &runnerv1.PrintedResponse{}, nil
}

// A runner of the server prints what a run in a user's browser needs.
func TestPrintsForOthers(t *testing.T) {
	c := &printClient{}
	a := &Agent{Client: c, Browser: browser.Options{Bin: os.Getenv("GETAFJOB_BROWSER_BIN")}}
	a.print(t.Context(), &runnerv1.Print{Id: "7", Page: browser.LetterPage("Letter", "en", "Hello,\n\nI build things.")})
	if c.got.GetId() != "7" || !bytes.HasPrefix(c.got.GetPdf(), []byte("%PDF-")) {
		t.Errorf("printed: %q, %d bytes", c.got.GetId(), len(c.got.GetPdf()))
	}
}
