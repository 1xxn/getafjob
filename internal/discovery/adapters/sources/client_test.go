package sources

import (
	"context"
	"crypto/tls"
	"errors"
	"fmt"
	"io"
	"net"
	"net/url"
	"os"
	"syscall"
	"testing"
)

func TestNetworkCodes(t *testing.T) {
	wrap := func(err error) error {
		return &url.Error{Op: "Get", URL: "https://www.example.de/jobs?q=go", Err: err}
	}
	op := func(errno syscall.Errno) error {
		return &net.OpError{Op: "read", Net: "tcp", Err: os.NewSyscallError("read", errno)}
	}
	for _, tc := range []struct {
		err  error
		want string
	}{
		{&net.DNSError{Err: "no such host", Name: "www.example.de", IsNotFound: true}, "network_dns"},
		{&tls.CertificateVerificationError{Err: errors.New("x509: expired")}, "network_tls"},
		{tls.AlertError(40), "network_tls"},
		{op(syscall.ECONNREFUSED), "network_refused"},
		{op(syscall.ECONNRESET), "network_reset"},
		{errors.New("stream error: stream ID 1; INTERNAL_ERROR; received from peer"), "network_reset"},
		{errors.New("http2: server sent GOAWAY and closed the connection; LastStreamID=1, ErrCode=NO_ERROR"), "network_reset"},
		{io.EOF, "network_closed"},
		{fmt.Errorf("read body: %w", io.ErrUnexpectedEOF), "network_closed"},
		{errors.New("something else"), "network"},
	} {
		if got := code(context.Background(), wrap(tc.err)); got != tc.want {
			t.Errorf("%v: %s, want %s", tc.err, got, tc.want)
		}
	}
}
