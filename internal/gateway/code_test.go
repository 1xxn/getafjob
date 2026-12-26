package gateway

import (
	"errors"
	"testing"
	"time"

	"connectrpc.com/connect/v2"

	"github.com/1xxn/getafjob/internal/application"
)

// The runner tells an approval (the user decides) from a guard (the server parked) and from a failure by the code.
func TestCodeOfSubmitAnswers(t *testing.T) {
	for err, want := range map[error]connect.Code{
		&application.ApprovalError{}:   connect.CodeAborted,
		application.ErrExcluded:        connect.CodePermissionDenied,
		application.ErrDuplicate:       connect.CodePermissionDenied,
		application.ErrCompanyWindow:   connect.CodePermissionDenied,
		application.ErrTransition:      connect.CodeFailedPrecondition,
		errors.New("database is down"): connect.CodeUnknown,
	} {
		if got := connect.CodeOf(code(err)); got != want {
			t.Errorf("%v: %v, want %v", err, got, want)
		}
	}
}

// A page goes to the runner that asks, once, and its PDF back to whoever waits.
func TestPrint(t *testing.T) {
	s := &Server{}
	done := make(chan error, 1)
	go func() {
		pdf, err := s.print(t.Context(), "<!doctype html>x")
		if err == nil && string(pdf) != "%PDF-1.7" {
			err = errors.New(string(pdf))
		}
		done <- err
	}()
	job := s.nextPrint()
	for ; job == nil; job = s.nextPrint() {
		time.Sleep(time.Millisecond)
	}
	if s.nextPrint() != nil || job.GetPage() != "<!doctype html>x" {
		t.Error("the page is handed out twice, or is another one")
	}
	v, _ := s.printed.LoadAndDelete(job.GetId())
	v.(*printJob).done <- []byte("%PDF-1.7")
	if err := <-done; err != nil {
		t.Error(err)
	}
}
