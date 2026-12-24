package web

import (
	"errors"
	"io"
	"testing"

	"github.com/1xxn/getafjob/internal/discovery/urlimport"
)

func TestBoardErrorKey(t *testing.T) {
	for err, want := range map[error]string{
		urlimport.ErrInvalidURL:                       "flash.board.invalid_failed",
		errors.Join(urlimport.ErrFetchFailed, io.EOF): "flash.board.fetch_failed",
		urlimport.ErrUnsupportedBoard:                 "flash.board.unknown_failed",
		errors.New("database is gone"):                "",
	} {
		if got := boardErrorKey(err); got != want {
			t.Errorf("boardErrorKey(%v) = %q, want %q", err, got, want)
		}
	}
}
