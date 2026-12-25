// Package smtp receives mails for the application addresses. It takes mails for known addresses only and passes nothing
// on to other servers.
package smtp

import (
	"bytes"
	"context"
	"crypto/tls"
	"errors"
	"io"
	"log/slog"
	"net"
	"os"
	"sync"
	"time"

	"github.com/emersion/go-smtp"

	"github.com/1xxn/getafjob/internal/platform/mail"
	"github.com/1xxn/getafjob/internal/tracking"
)

// Limits of the server.
const (
	MaxMail       = 25 << 20 // bytes of a mail
	maxRecipients = 10
	maxOpen       = 100 // connections at once
	maxOpenPerIP  = 10
	maxPerMinute  = 60 // mails of one server
	maxUnknown    = 5  // unknown addresses in one connection, then it ends
	maxWrongIP    = 50 // unknown addresses of one server in ten minutes, then it is refused
	wrongWindow   = 10 * time.Minute
	idle          = 2 * time.Minute
	storeTime     = time.Minute
	// maxInMemory is how much of all mails may be read at once.
	maxInMemory = 8
)

// Inbox takes the mails.
type Inbox interface {
	Recipient(ctx context.Context, addr string) (tracking.Target, error)
	Receive(ctx context.Context, t tracking.Target, sender string, auth mail.Auth, raw []byte) error
}

// Options of the server.
type Options struct {
	Addr string
	Host string // the name the server says, as in the MX record
	// Certificate and Key are PEM files; they are read again when they change. Without them there is no STARTTLS.
	Certificate, Key string
	DNS              mail.Resolver
	Logger           *slog.Logger
}

// Server is the receiving mail server.
type Server struct {
	inbox Inbox
	o     Options
	srv   *smtp.Server
	slots chan struct{}

	mu    sync.Mutex
	open  int
	perIP map[string]*client
}

// client is what one server did lately.
type client struct {
	open, mails, wrong int
	minute, tenMinutes time.Time
}

// New returns a server for inbox.
func New(inbox Inbox, o Options) (*Server, error) {
	if o.DNS == nil {
		o.DNS = net.DefaultResolver
	}
	s := &Server{inbox: inbox, o: o, perIP: map[string]*client{}, slots: make(chan struct{}, maxInMemory)}
	s.srv = smtp.NewServer(smtp.BackendFunc(s.session))
	s.srv.Addr, s.srv.Domain = o.Addr, o.Host
	s.srv.MaxMessageBytes, s.srv.MaxRecipients, s.srv.MaxLineLength = MaxMail, maxRecipients, 4000
	s.srv.ReadTimeout, s.srv.WriteTimeout = idle, idle
	s.srv.EnableSMTPUTF8 = true
	s.srv.ErrorLog = slog.NewLogLogger(o.Logger.Handler(), slog.LevelDebug)
	if o.Certificate != "" {
		c := &certificate{cert: o.Certificate, key: o.Key}
		if _, err := c.get(nil); err != nil {
			return nil, err
		}
		s.srv.TLSConfig = &tls.Config{GetCertificate: c.get, MinVersion: tls.VersionTLS12}
	}
	return s, nil
}

// Run listens until ctx ends; then it lets the running connections finish for a moment.
func (s *Server) Run(ctx context.Context) error {
	l, err := (&net.ListenConfig{}).Listen(ctx, "tcp", s.o.Addr)
	if err != nil {
		return err
	}
	return s.Serve(ctx, l)
}

// Serve is Run on a listener.
func (s *Server) Serve(ctx context.Context, l net.Listener) error {
	done := make(chan error, 1)
	go func() { done <- s.srv.Serve(&listener{Listener: l, s: s}) }()
	select {
	case err := <-done:
		return err
	case <-ctx.Done():
	}
	stop, cancel := context.WithTimeout(context.WithoutCancel(ctx), 10*time.Second)
	defer cancel()
	if err := s.srv.Shutdown(stop); err != nil {
		_ = s.srv.Close()
	}
	return nil
}

var (
	errGuess   = &smtp.SMTPError{Code: 421, EnhancedCode: smtp.EnhancedCode{4, 7, 0}, Message: "Too many unknown addresses"}
	errRate    = &smtp.SMTPError{Code: 451, EnhancedCode: smtp.EnhancedCode{4, 7, 1}, Message: "Too many mails, try again later"}
	errUnknown = &smtp.SMTPError{Code: 550, EnhancedCode: smtp.EnhancedCode{5, 1, 1}, Message: "No such address here"}
	errLater   = &smtp.SMTPError{Code: 451, EnhancedCode: smtp.EnhancedCode{4, 3, 0}, Message: "Try again later"}
	errLoop    = &smtp.SMTPError{Code: 554, EnhancedCode: smtp.EnhancedCode{5, 4, 6}, Message: "Mail goes round in a circle"}
)

type session struct {
	s       *Server
	ip      net.IP
	key     string
	helo    string
	from    string
	to      []tracking.Target
	unknown int
}

func (s *Server) session(c *smtp.Conn) (smtp.Session, error) {
	ses := &session{s: s, helo: c.Hostname()}
	ses.ip, ses.key = remote(c.Conn())
	return ses, nil
}

func remote(c net.Conn) (net.IP, string) {
	if a, ok := c.RemoteAddr().(*net.TCPAddr); ok {
		return a.IP, group(a.IP)
	}
	return nil, ""
}

// listener keeps the number of open connections in bounds before a word is said.
type listener struct {
	net.Listener
	s *Server
}

func (l *listener) Accept() (net.Conn, error) {
	for {
		c, err := l.Listener.Accept()
		if err != nil {
			return nil, err
		}
		_, key := remote(c)
		if l.s.enter(key) {
			return &conn{Conn: c, leave: sync.OnceFunc(func() { l.s.leave(key) })}, nil
		}
		_ = c.SetDeadline(time.Now().Add(time.Second))
		_, _ = io.WriteString(c, "421 4.7.0 Too many connections, try again later\r\n")
		_ = c.Close()
	}
}

type conn struct {
	net.Conn
	leave func()
}

func (c *conn) Close() error {
	c.leave()
	return c.Conn.Close()
}

func (s *Server) leave(key string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.open--
	s.client(key).open--
}

// group is what counts as one server: an IPv4 address or an IPv6 network.
func group(ip net.IP) string {
	if v4 := ip.To4(); v4 != nil {
		return v4.String()
	}
	return ip.Mask(net.CIDRMask(64, 128)).String()
}

func (s *Server) client(key string) *client {
	now := time.Now()
	c := s.perIP[key]
	if c == nil {
		if len(s.perIP) > 10_000 { // forget who is not here
			for k, x := range s.perIP {
				if x.open == 0 {
					delete(s.perIP, k)
				}
			}
		}
		c = &client{}
		s.perIP[key] = c
	}
	if now.Sub(c.minute) > time.Minute {
		c.minute, c.mails = now, 0
	}
	if now.Sub(c.tenMinutes) > wrongWindow {
		c.tenMinutes, c.wrong = now, 0
	}
	return c
}

func (s *Server) enter(key string) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	c := s.client(key)
	if s.open >= maxOpen || c.open >= maxOpenPerIP || c.wrong >= maxWrongIP {
		return false
	}
	s.open++
	c.open++
	return true
}

func (ses *session) count(f func(c *client) bool) bool {
	ses.s.mu.Lock()
	defer ses.s.mu.Unlock()
	return f(ses.s.client(ses.key))
}

func (ses *session) Reset() { ses.from, ses.to = "", nil }

func (ses *session) Logout() error { return nil }

func (ses *session) Mail(from string, o *smtp.MailOptions) error {
	if o != nil && o.Size > MaxMail {
		return smtp.ErrDataTooLarge
	}
	if !ses.count(func(c *client) bool { c.mails++; return c.mails <= maxPerMinute }) {
		return errRate
	}
	ses.from = from
	return nil
}

func (ses *session) Rcpt(to string, _ *smtp.RcptOptions) error {
	ctx, cancel := context.WithTimeout(context.Background(), storeTime)
	defer cancel()
	t, err := ses.s.inbox.Recipient(ctx, to)
	switch {
	case errors.Is(err, tracking.ErrNotFound):
		ses.count(func(c *client) bool { c.wrong++; return true })
		if ses.unknown++; ses.unknown >= maxUnknown {
			return errGuess // somebody tries out addresses
		}
		return errUnknown
	case err != nil:
		ses.s.o.Logger.ErrorContext(ctx, "recipient not looked up", "err", err)
		return errLater
	}
	ses.to = append(ses.to, t)
	return nil
}

func (ses *session) Data(r io.Reader) error {
	select {
	case ses.s.slots <- struct{}{}:
		defer func() { <-ses.s.slots }()
	case <-time.After(idle):
		return errLater
	}
	raw, err := io.ReadAll(r) // the server stops at MaxMessageBytes
	if err != nil {
		return err
	}
	if mail.Looped(raw) {
		return errLoop
	}
	ctx, cancel := context.WithTimeout(context.Background(), storeTime)
	defer cancel()
	auth := mail.Check(ctx, ses.s.o.DNS, ses.ip, ses.helo, ses.from, raw)
	raw = append(mail.Trace(auth, ses.s.o.Host, ses.helo, ses.ip, time.Now()), bytes.TrimLeft(raw, "\r\n")...)
	for _, t := range ses.to {
		if err := ses.s.inbox.Receive(ctx, t, ses.from, auth, raw); err != nil {
			ses.s.o.Logger.ErrorContext(ctx, "mail not stored", "err", err)
			return errLater // the other server sends it again, to those who have it already too: better twice than never
		}
	}
	ses.s.o.Logger.InfoContext(ctx, "mail received", "recipients", len(ses.to), "bytes", len(raw), "spf", auth.SPF, "dkim", auth.DKIM, "dmarc", auth.DMARC)
	return nil
}

// certificate reads its files again when they change: certificates are renewed every few weeks.
type certificate struct {
	cert, key string

	mu      sync.Mutex
	loaded  *tls.Certificate
	changed time.Time
	checked time.Time
}

func (c *certificate) get(*tls.ClientHelloInfo) (*tls.Certificate, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.loaded != nil && time.Since(c.checked) < time.Minute {
		return c.loaded, nil
	}
	c.checked = time.Now()
	st, err := os.Stat(c.cert)
	if err == nil && (c.loaded == nil || st.ModTime().After(c.changed)) {
		var pair tls.Certificate
		if pair, err = tls.LoadX509KeyPair(c.cert, c.key); err == nil {
			c.loaded, c.changed = &pair, st.ModTime()
		}
	}
	if c.loaded != nil {
		return c.loaded, nil // a renewal that is half written keeps the old one for a minute
	}
	return nil, err
}
