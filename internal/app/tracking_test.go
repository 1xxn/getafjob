package app

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"encoding/base64"
	"errors"
	"io"
	"log/slog"
	"net"
	gosmtp "net/smtp"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/emersion/go-msgauth/dkim"
	gosrv "github.com/emersion/go-smtp"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/1xxn/getafjob/internal/application"
	applicationstore "github.com/1xxn/getafjob/internal/application/adapters/pgstore"
	"github.com/1xxn/getafjob/internal/identity"
	identitystore "github.com/1xxn/getafjob/internal/identity/adapters/pgstore"
	"github.com/1xxn/getafjob/internal/platform/blob"
	"github.com/1xxn/getafjob/internal/platform/config"
	"github.com/1xxn/getafjob/internal/platform/crypto"
	"github.com/1xxn/getafjob/internal/platform/db"
	"github.com/1xxn/getafjob/internal/platform/db/dbtest"
	"github.com/1xxn/getafjob/internal/profile"
	profilestore "github.com/1xxn/getafjob/internal/profile/adapters/pgstore"
	"github.com/1xxn/getafjob/internal/tracking"
	"github.com/1xxn/getafjob/internal/tracking/adapters/smtp"
)

// provider stands in for the operator's mail server; it keeps what it gets.
type provider struct {
	mu    sync.Mutex
	mails []providerMail
}

type providerMail struct{ from, to, raw string }

type providerSession struct {
	p *provider
	m providerMail
}

func (s *providerSession) Reset()                                       { s.m = providerMail{} }
func (s *providerSession) Logout() error                                { return nil }
func (s *providerSession) Mail(from string, _ *gosrv.MailOptions) error { s.m.from = from; return nil }
func (s *providerSession) Rcpt(to string, _ *gosrv.RcptOptions) error   { s.m.to = to; return nil }
func (s *providerSession) Data(r io.Reader) error {
	b, err := io.ReadAll(r)
	s.p.mu.Lock()
	defer s.p.mu.Unlock()
	s.m.raw = string(b)
	s.p.mails = append(s.p.mails, s.m)
	return err
}

func (p *provider) last(t *testing.T, n int) providerMail {
	t.Helper()
	p.mu.Lock()
	defer p.mu.Unlock()
	if len(p.mails) != n {
		t.Fatalf("%d mails sent, want %d", len(p.mails), n)
	}
	return p.mails[n-1]
}

type txtZone map[string]string

func (z txtZone) LookupTXT(_ context.Context, name string) ([]string, error) {
	if v, ok := z[strings.TrimSuffix(name, ".")]; ok {
		return []string{v}, nil
	}
	return nil, &net.DNSError{Err: "no such host", IsNotFound: true}
}
func (txtZone) LookupMX(context.Context, string) ([]*net.MX, error)        { return nil, nil }
func (txtZone) LookupIPAddr(context.Context, string) ([]net.IPAddr, error) { return nil, nil }
func (txtZone) LookupAddr(context.Context, string) ([]string, error)       { return nil, nil }

// sameThread does the jobs at once.
type sameThread struct{ svc *tracking.Service }

func (s *sameThread) Read(ctx context.Context, u, id uuid.UUID) error { return s.svc.Read(ctx, u, id) }
func (s *sameThread) Send(ctx context.Context, u, id uuid.UUID) error { return s.svc.Send(ctx, u, id) }

type waitingRun struct{ code string }

func (w *waitingRun) DeliverCode(_ context.Context, _, _ uuid.UUID, code string) error {
	w.code = code
	return nil
}
func (w *waitingRun) DeliverLink(context.Context, uuid.UUID, uuid.UUID, string) error {
	return errors.New("nothing waits for a link")
}

func listen(t *testing.T) net.Listener {
	t.Helper()
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	return l
}

func TestMailFromArrivalToAnswer(t *testing.T) {
	pool := dbtest.AppPool(t)
	ctx, log := t.Context(), slog.New(slog.DiscardHandler)
	out := &provider{}
	srv := gosrv.NewServer(gosrv.BackendFunc(func(*gosrv.Conn) (gosrv.Session, error) { return &providerSession{p: out}, nil }))
	ol := listen(t)
	go func() { _ = srv.Serve(ol) }()
	t.Cleanup(func() { _ = srv.Close() })

	key := make([]byte, 32)
	_, _ = rand.Read(key)
	ring, err := crypto.NewKeyring(config.Secret(base64.RawURLEncoding.EncodeToString(key)), "")
	if err != nil {
		t.Fatal(err)
	}
	env := crypto.NewEnvelope(ring, pool)
	files, err := blob.NewDir(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = files.Close() })
	var user, app uuid.UUID
	if err := db.InSystemTx(ctx, pool, func(tx pgx.Tx) error {
		if err := tx.QueryRow(ctx, "INSERT INTO users (email, display_name) VALUES ('max@private.example', 'Max Mustermann') RETURNING id").Scan(&user); err != nil {
			return err
		}
		var job int64
		if err := tx.QueryRow(ctx, `INSERT INTO jobs (fingerprint, match_key, source, external_id, company, title, url, content_hash, first_seen, last_seen)
			VALUES ('f', 'k', 'test', 'f', 'Kieselstein Systems AG', 'Senior DevOps Engineer', 'https://acme.example/jobs/1', 'h', now(), now()) RETURNING id`).Scan(&job); err != nil {
			return err
		}
		return tx.QueryRow(ctx, `INSERT INTO applications (user_id, job_id, state, created_at, updated_at) VALUES ($1, $2, 'needs_input', now(), now())
			RETURNING id`, user, job).Scan(&app)
	}); err != nil {
		t.Fatal(err)
	}

	apps := application.NewService(applicationstore.New(pool).WithSealer(env))
	jobs := &sameThread{}
	svc := newTracking(pool, env, config.Config{MailDomain: "post.example", MailFrom: "getafjob@post.example", TimeZone: time.UTC,
		SMTPURL: config.Secret("smtp+insecure://" + ol.Addr().String())}, tracking.Options{Files: blob.NewSealed(files, env), Apps: mailMoves{apps}, Jobs: jobs,
		People: mailPeople{identity.NewService(identitystore.New(pool), nil, nil), profile.NewService(profilestore.New(pool), env)}}, log)
	jobs.svc = svc

	pub, priv, err := ed25519.GenerateKey(nil)
	if err != nil {
		t.Fatal(err)
	}
	record := "v=DKIM1; k=ed25519; p=" + base64.StdEncoding.EncodeToString(pub)
	in, err := smtp.New(svc, smtp.Options{Host: "mx.post.example", Logger: log, DNS: txtZone{"s1._domainkey.acme.example": record, "s1._domainkey.private.example": record}})
	if err != nil {
		t.Fatal(err)
	}
	il := listen(t)
	sctx, stop := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() { done <- in.Serve(sctx, il) }()
	t.Cleanup(func() {
		stop()
		if err := <-done; err != nil {
			t.Error(err)
		}
	})

	send := func(to, from, subject, text string) {
		t.Helper()
		raw := "From: " + from + "\r\nTo: " + to + "\r\nSubject: " + subject + "\r\nMessage-ID: <" + uuid.NewString() + "@acme.example>\r\n" +
			"Content-Type: text/plain; charset=utf-8\r\n\r\n" + text + "\r\n"
		var b bytes.Buffer
		if err := dkim.Sign(&b, strings.NewReader(raw), &dkim.SignOptions{Domain: from[strings.LastIndex(from, "@")+1 : len(from)-1], Selector: "s1", Signer: priv}); err != nil {
			t.Fatal(err)
		}
		if err := gosmtp.SendMail(il.Addr().String(), nil, "bounce@acme.example", []string{to}, b.Bytes()); err != nil {
			t.Fatal(err)
		}
	}
	state := func(want application.State) {
		t.Helper()
		if a, err := apps.Get(ctx, user, app); err != nil || a.State != want {
			t.Fatalf("application is %s, want %s (%v)", a.State, want, err)
		}
	}

	addr, inForms, err := svc.Address(ctx, user)
	if err != nil || !inForms || !strings.HasPrefix(addr, "max.mustermann.") {
		t.Fatalf("address %q, %v, %v", addr, inForms, err)
	}
	ps := profilestore.New(pool)
	data := runData{profiles: profile.NewService(ps, env), items: profile.NewItems(ps, env), docs: profile.NewDocuments(ps, nil, env), mails: svc}
	if a, err := data.applicant(ctx, user); err != nil || facts(a.Profile, a.Preferences)["personal.email"] != addr {
		t.Fatalf("forms get %q, %v", a.Profile.Personal.Email, err)
	}
	hr := "Kieselstein Systems AG <hr@acme.example>"

	// The form waits for a code, the mail brings it, nobody clicks.
	send(addr, hr, "Ihr Bestätigungscode", "Ihr Bestätigungscode lautet 482913. Er ist 10 Minuten gültig.")
	run := &waitingRun{}
	if n, err := svc.DeliverCodes(ctx, run); err != nil || n != 1 || run.code != "482913" {
		t.Fatalf("code: %d, %q, %v", n, run.code, err)
	}
	if m := out.last(t, 1); m.to != "max@private.example" || !strings.Contains(m.raw, "482913") {
		t.Errorf("forwarded %+v", m)
	}
	if _, err := apps.Fire(ctx, user, app, application.EvSubmitted, application.ActorSystem, nil); err != nil {
		t.Fatal(err)
	}

	send(addr, hr, "Eingangsbestätigung", "Vielen Dank, Ihre Bewerbung als Senior DevOps Engineer ist bei uns eingegangen.")
	state(application.Confirmed)
	send(addr, hr, "Ihre Bewerbung", "Leider müssen wir Ihnen absagen. Wir wünschen Ihnen viel Erfolg bei der weiteren Suche.")
	state(application.Rejected)
	list, err := svc.Thread(ctx, user, app)
	if err != nil || len(list) != 3 || list[2].Kind != tracking.CategoryRejection || !list[2].Auth.Proven() {
		t.Fatalf("thread %+v, %v", list, err)
	}
	if err := svc.Undo(ctx, user, list[2].ID); err != nil {
		t.Fatal(err)
	}
	state(application.Confirmed)
	if err := svc.Undo(ctx, user, list[1].ID); err != nil {
		t.Fatal(err)
	}
	state(application.Submitted)

	at := time.Now().UTC().AddDate(0, 0, 7).Truncate(24 * time.Hour).Add(10 * time.Hour)
	send(addr, hr, "Einladung", "Gern laden wir Sie zu einem Gespräch ein: "+at.Format("02.01.2006")+" um 10:00 Uhr.")
	state(application.Interview)
	list, err = svc.Thread(ctx, user, app)
	if err != nil || len(list[3].Slots) != 1 || !list[3].Slots[0].Equal(at) {
		t.Fatalf("slots %+v, %v", list[3], err)
	}
	text, err := svc.Draft(ctx, user, list[3].ID, tracking.DraftAccept, list[3].Slots)
	if err != nil {
		t.Fatal(err)
	}
	if err := svc.Accept(ctx, user, list[3].ID, at, text); err != nil {
		t.Fatal(err)
	}
	if m := out.last(t, 5); m.to != "hr@acme.example" || strings.Contains(m.raw, "private.example") {
		t.Errorf("answer %+v", m)
	}
	if n, err := apps.GetNotes(ctx, user, app); err != nil || n.InterviewAt == nil || !n.InterviewAt.Equal(at) {
		t.Errorf("interview noted as %+v, %v", n.InterviewAt, err)
	}

	// The user answers the forwarded invitation in their own mail program.
	_, reply, _ := strings.Cut(out.mails[3].raw, "<r-")
	reply, _, _ = strings.Cut("r-"+reply, ">")
	send(reply, "Max <max@private.example>", "Re: Einladung", "Bringe ich etwas mit?")
	if m := out.last(t, 6); m.to != "hr@acme.example" || !strings.Contains(m.raw, "Bringe ich etwas mit?") || strings.Contains(m.raw, "private.example") {
		t.Errorf("answer from the own mail program %+v", m)
	}
	if err := svc.PurgeFiles(ctx, user); err != nil {
		t.Error(err)
	}
}
