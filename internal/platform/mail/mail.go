// Package mail renders and sends mail over SMTP, optionally through the egress proxy (HTTP CONNECT), and reads and
// rewrites received mail.
package mail

import (
	"context"
	"crypto/rand"
	"crypto/tls"
	"encoding/hex"
	"errors"
	"fmt"
	"mime"
	"mime/quotedprintable"
	"net"
	"net/smtp"
	"net/url"
	"strings"
	"time"

	gotel "go.opentelemetry.io/otel"
	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/metric"

	"github.com/1xxn/getafjob/internal/platform/netguard"
)

// Message is a mail; Notice renders one with both versions.
type Message struct {
	Kind        string // what the mail is, for the log: magic_link, billing_ordered ...
	ID          string // Message-ID; made when empty
	To          string
	Subject     string
	Text        string
	HTML        string // empty: plain text only
	ReplyTo     string // answers go there; empty: to the sender
	Unsubscribe string // link that switches such mails off, also with one click in the mail program (RFC 8058)
	Thread      string // Message-ID that all mails of a conversation refer to, so that mail programs keep them together
}

// senderName stands before the address in From.
const senderName = "getafjob"

// Sender delivers mail to one SMTP server.
type Sender struct {
	// Sent hears of every mail to a person and how it went; nil: nobody.
	Sent func(ctx context.Context, m Message, err error)
	// Frame is what stands around notices; nil: nothing.
	Frame    func(ctx context.Context) Frame
	host     string // host:port
	tls      bool   // implicit TLS (smtps)
	starttls bool   // STARTTLS required (smtp)
	auth     *url.Userinfo
	from     string
	proxy    *url.URL
	timeout  time.Duration
}

// ErrHeaderInjection reports CR or LF in a header value.
var ErrHeaderInjection = errors.New("mail: line break in header")

// New parses smtps://user:pass@host:465, smtp://user:pass@host:587 (STARTTLS) or smtp+insecure://host:1025
// (development only, no TLS). proxy may be nil. smtp+insecure is the local mail catcher on the internal network,
// which the egress proxy refuses by design, so it is dialed directly.
func New(rawURL, from string, proxy *url.URL) (*Sender, error) {
	u, err := url.Parse(rawURL)
	if err != nil || u.Host == "" {
		return nil, errors.New("mail: invalid SMTP URL")
	}
	s := &Sender{host: u.Host, auth: u.User, from: from, proxy: proxy, timeout: 30 * time.Second}
	switch u.Scheme {
	case "smtps":
		s.tls = true
	case "smtp":
		s.starttls = true
	case "smtp+insecure":
		s.proxy = nil
	default:
		return nil, errors.New("mail: scheme must be smtps, smtp or smtp+insecure")
	}
	if _, _, err := net.SplitHostPort(s.host); err != nil {
		return nil, errors.New("mail: SMTP URL needs host:port")
	}
	if strings.ContainsAny(from, "\r\n") || !strings.Contains(from, "@") {
		return nil, errors.New("mail: invalid from address")
	}
	return s, nil
}

// Send delivers m and counts whether that worked (metric getafjob.mail.sent).
func (s *Sender) Send(ctx context.Context, m Message) error {
	if m.ID == "" {
		m.ID = NewMessageID(s.from)
	}
	err := s.send(ctx, m)
	count(ctx, err)
	if s.Sent != nil {
		s.Sent(ctx, m, err)
	}
	return err
}

// count records a delivery; without telemetry it does nothing.
func count(ctx context.Context, err error) {
	c, cerr := gotel.Meter("github.com/1xxn/getafjob/internal/platform/mail").Int64Counter("getafjob.mail.sent",
		metric.WithDescription("Mails handed to the mail server, by result."))
	if cerr != nil {
		return
	}
	result := "ok"
	if err != nil {
		result = "error"
	}
	c.Add(ctx, 1, metric.WithAttributes(attribute.String("result", result)))
}

func (s *Sender) send(ctx context.Context, m Message) error {
	for _, v := range []string{m.To, m.Subject, m.ReplyTo, m.Unsubscribe, m.Thread, m.ID} {
		if strings.ContainsAny(v, "\r\n") {
			return ErrHeaderInjection
		}
	}
	return s.Deliver(ctx, s.from, m.To, Compose(s.from, m, time.Now()))
}

// Deliver hands a complete message to the mail server; from and to are the addresses of the envelope.
func (s *Sender) Deliver(ctx context.Context, from, to string, raw []byte) error {
	if strings.ContainsAny(from+to, "\r\n<> ") {
		return ErrHeaderInjection
	}
	// A mail with attachments needs its time on a slow line: at least 100 kB a second.
	ctx, cancel := context.WithTimeout(ctx, s.timeout+time.Duration(len(raw)/100_000)*time.Second)
	defer cancel()
	conn, err := s.dial(ctx)
	if err != nil {
		return fmt.Errorf("mail: connect: %w", err)
	}
	if dl, ok := ctx.Deadline(); ok {
		_ = conn.SetDeadline(dl)
	}
	host, _, _ := net.SplitHostPort(s.host)
	if s.tls {
		conn = tls.Client(conn, &tls.Config{ServerName: host, MinVersion: tls.VersionTLS12})
	}
	c, err := smtp.NewClient(conn, host)
	if err != nil {
		_ = conn.Close()
		return fmt.Errorf("mail: handshake: %w", err)
	}
	defer func() { _ = c.Close() }()
	if s.starttls {
		if err := c.StartTLS(&tls.Config{ServerName: host, MinVersion: tls.VersionTLS12}); err != nil {
			return fmt.Errorf("mail: starttls: %w", err)
		}
	}
	if s.auth != nil {
		pw, _ := s.auth.Password()
		if err := c.Auth(smtp.PlainAuth("", s.auth.Username(), pw, host)); err != nil {
			return errors.New("mail: authentication failed")
		}
	}
	if err := c.Mail(from); err != nil {
		return fmt.Errorf("mail: from: %w", err)
	}
	if err := c.Rcpt(to); err != nil {
		return fmt.Errorf("mail: recipient: %w", err)
	}
	w, err := c.Data()
	if err != nil {
		return fmt.Errorf("mail: data: %w", err)
	}
	if _, err := w.Write(raw); err != nil {
		return fmt.Errorf("mail: write: %w", err)
	}
	if err := w.Close(); err != nil {
		return fmt.Errorf("mail: send: %w", err)
	}
	_ = c.Quit() // the server has taken the mail; an error now must not send it twice
	return nil
}

// dial connects directly or through an HTTP CONNECT proxy.
func (s *Sender) dial(ctx context.Context) (net.Conn, error) {
	d := &net.Dialer{Timeout: 10 * time.Second}
	if s.proxy == nil {
		return d.DialContext(ctx, "tcp", s.host)
	}
	return netguard.Connect(ctx, d, s.proxy, s.host)
}

// Compose renders an RFC 5322 message (UTF-8, quoted-printable), with a plain and an HTML version when m has both.
func Compose(from string, m Message, now time.Time) []byte {
	var b strings.Builder
	fmt.Fprintf(&b, "From: %s <%s>\r\n", senderName, from)
	fmt.Fprintf(&b, "To: %s\r\n", m.To)
	if m.ReplyTo != "" {
		fmt.Fprintf(&b, "Reply-To: %s\r\n", m.ReplyTo)
	}
	fmt.Fprintf(&b, "Subject: %s\r\n", mime.QEncoding.Encode("utf-8", m.Subject))
	fmt.Fprintf(&b, "Date: %s\r\n", now.UTC().Format(time.RFC1123Z))
	id := m.ID
	if id == "" {
		id = NewMessageID(from)
	}
	fmt.Fprintf(&b, "Message-ID: <%s>\r\n", id)
	if m.Thread != "" {
		fmt.Fprintf(&b, "In-Reply-To: <%s>\r\nReferences: <%s>\r\n", m.Thread, m.Thread)
	}
	if m.Unsubscribe != "" {
		fmt.Fprintf(&b, "List-Unsubscribe: <%s>\r\nList-Unsubscribe-Post: List-Unsubscribe=One-Click\r\n", m.Unsubscribe)
	}
	b.WriteString("Auto-Submitted: auto-generated\r\nMIME-Version: 1.0\r\n")
	if m.HTML == "" {
		b.WriteString(textPart(m.Text))
		return []byte(b.String())
	}
	boundary := "=_" + randomHex(12)
	fmt.Fprintf(&b, "Content-Type: multipart/alternative; boundary=%q\r\n\r\n", boundary)
	fmt.Fprintf(&b, "--%s\r\n%s\r\n--%s\r\n%s\r\n--%s--\r\n", boundary, textPart(m.Text), boundary, bodyPart("text/html", m.HTML), boundary)
	return []byte(b.String())
}

// NewMessageID returns a new Message-ID under the domain of the address from.
func NewMessageID(from string) string {
	return randomHex(12) + "@" + from[strings.LastIndex(from, "@")+1:]
}

func randomHex(n int) string {
	b := make([]byte, n)
	_, _ = rand.Read(b)
	return hex.EncodeToString(b)
}

// textPart writes a plain text with its part header.
func textPart(text string) string {
	return bodyPart("text/plain", text)
}

func bodyPart(kind, text string) string {
	return "Content-Type: " + kind + "; charset=utf-8\r\nContent-Transfer-Encoding: quoted-printable\r\n\r\n" + quoted(text)
}

func quoted(text string) string {
	var b strings.Builder
	qp := quotedprintable.NewWriter(&b)
	_, _ = qp.Write([]byte(strings.ReplaceAll(text, "\n", "\r\n")))
	_ = qp.Close()
	return b.String() + "\r\n"
}
