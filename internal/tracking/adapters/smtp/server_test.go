package smtp_test

import (
	"bytes"
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/pem"
	"errors"
	"log/slog"
	"math/big"
	"net"
	gosmtp "net/smtp"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/1xxn/getafjob/internal/platform/mail"
	"github.com/1xxn/getafjob/internal/tracking"
	"github.com/1xxn/getafjob/internal/tracking/adapters/smtp"
)

type inbox struct {
	mu   sync.Mutex
	got  []string
	auth mail.Auth
	fail bool
}

func (i *inbox) Recipient(_ context.Context, addr string) (tracking.Target, error) {
	if addr != "max.mustermann.k7qp@post.example" {
		return tracking.Target{}, tracking.ErrNotFound
	}
	return tracking.Target{UserID: uuid.New()}, nil
}

func (i *inbox) Receive(_ context.Context, _ tracking.Target, _ string, auth mail.Auth, raw []byte) error {
	i.mu.Lock()
	defer i.mu.Unlock()
	if i.fail {
		return errors.New("disk full")
	}
	i.got, i.auth = append(i.got, string(raw)), auth
	return nil
}

type noDNS struct{}

var errNoDNS = &net.DNSError{Err: "no such host", IsNotFound: true}

func (noDNS) LookupTXT(context.Context, string) ([]string, error)        { return nil, errNoDNS }
func (noDNS) LookupMX(context.Context, string) ([]*net.MX, error)        { return nil, errNoDNS }
func (noDNS) LookupIPAddr(context.Context, string) ([]net.IPAddr, error) { return nil, errNoDNS }
func (noDNS) LookupAddr(context.Context, string) ([]string, error)       { return nil, errNoDNS }

func start(t *testing.T, in *inbox) string {
	t.Helper()
	cert, key := pair(t)
	s, err := smtp.New(in, smtp.Options{Host: "mx.post.example", Certificate: cert, Key: key, DNS: noDNS{}, Logger: slog.New(slog.DiscardHandler)})
	if err != nil {
		t.Fatal(err)
	}
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	ctx, stop := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() { done <- s.Serve(ctx, l) }()
	t.Cleanup(func() {
		stop()
		if err := <-done; err != nil {
			t.Error(err)
		}
	})
	return l.Addr().String()
}

func pair(t *testing.T) (cert, key string) {
	t.Helper()
	k, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	c := &x509.Certificate{SerialNumber: big.NewInt(1), Subject: pkix.Name{CommonName: "mx.post.example"}, DNSNames: []string{"mx.post.example"},
		NotBefore: time.Now().Add(-time.Hour), NotAfter: time.Now().Add(time.Hour)}
	der, err := x509.CreateCertificate(rand.Reader, c, c, &k.PublicKey, k)
	if err != nil {
		t.Fatal(err)
	}
	kb, err := x509.MarshalECPrivateKey(k)
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	cert, key = filepath.Join(dir, "c.pem"), filepath.Join(dir, "k.pem")
	for name, b := range map[string]*pem.Block{cert: {Type: "CERTIFICATE", Bytes: der}, key: {Type: "EC PRIVATE KEY", Bytes: kb}} {
		if err := os.WriteFile(name, pem.EncodeToMemory(b), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	return cert, key
}

func dial(t *testing.T, addr string) *gosmtp.Client {
	t.Helper()
	c, err := gosmtp.Dial(addr)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = c.Close() })
	return c
}

func send(c *gosmtp.Client, to, body string) error {
	if err := c.Mail("hr@acme.example"); err != nil {
		return err
	}
	if err := c.Rcpt(to); err != nil {
		return err
	}
	w, err := c.Data()
	if err != nil {
		return err
	}
	if _, err := w.Write([]byte(body)); err != nil {
		return err
	}
	return w.Close()
}

const text = "From: HR <hr@acme.example>\r\nSubject: Hello\r\n\r\nHello Max\r\n"

func TestReceivesOverTLS(t *testing.T) {
	in := &inbox{}
	c := dial(t, start(t, in))
	if err := c.StartTLS(&tls.Config{InsecureSkipVerify: true}); err != nil {
		t.Fatal(err)
	}
	if err := send(c, "max.mustermann.k7qp@post.example", text); err != nil {
		t.Fatal(err)
	}
	if len(in.got) != 1 || !strings.Contains(in.got[0], "Hello Max") || !strings.Contains(in.got[0], "Received: from") {
		t.Fatalf("got %q", in.got)
	}
	if in.auth.Proven() || in.auth.Spam() {
		t.Errorf("auth = %+v, want neither proven nor spam", in.auth)
	}
}

func TestRefuses(t *testing.T) {
	in := &inbox{}
	addr := start(t, in)
	c := dial(t, addr)
	if err := send(c, "someone@elsewhere.example", text); err == nil || !strings.Contains(err.Error(), "No such address") {
		t.Errorf("relay: %v", err)
	}
	_ = c.Reset()
	if err := send(c, "max.mustermann.k7qp@post.example", "Subject: big\r\n\r\n"+strings.Repeat(strings.Repeat("x", 1000)+"\r\n", smtp.MaxMail/1000)); err == nil {
		t.Error("a mail over the limit was taken")
	}
	c = dial(t, addr)
	if err := send(c, "max.mustermann.k7qp@post.example", mail.ForwardedHeader+": 1\r\n"+text); err == nil {
		t.Error("a forwarded mail was taken again")
	}
	_ = c.Reset()
	in.fail = true
	if err := send(c, "max.mustermann.k7qp@post.example", text); err == nil || !strings.Contains(err.Error(), "again later") {
		t.Errorf("a mail that was not stored: %v", err)
	}
	if len(in.got) != 0 {
		t.Errorf("stored %d mails", len(in.got))
	}
}

func TestEndsAfterGuessing(t *testing.T) {
	c := dial(t, start(t, &inbox{}))
	if err := c.Mail("a@guess.example"); err != nil {
		t.Fatal(err)
	}
	var err error
	for range 5 {
		err = c.Rcpt("nobody@post.example")
	}
	if err == nil || !strings.Contains(err.Error(), "421") {
		t.Errorf("after five unknown addresses: %v", err)
	}
}

func TestLimitsConnections(t *testing.T) {
	addr := start(t, &inbox{})
	for range 10 {
		dial(t, addr)
	}
	conn, err := net.Dial("tcp", addr)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = conn.Close() }()
	b := make([]byte, 100)
	n, _ := conn.Read(b)
	if !bytes.HasPrefix(b[:n], []byte("421")) {
		t.Errorf("the eleventh connection got %q", b[:n])
	}
}
