package app

import (
	"context"
	"errors"
	"log/slog"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/1xxn/getafjob/internal/operator"
	operatorstore "github.com/1xxn/getafjob/internal/operator/adapters/pgstore"
	"github.com/1xxn/getafjob/internal/platform/db"
	"github.com/1xxn/getafjob/internal/platform/db/dbtest"
	"github.com/1xxn/getafjob/internal/platform/mail"
	"github.com/1xxn/getafjob/internal/tracking"
)

type sentMails struct {
	list []mail.Message
	err  error
}

func (s *sentMails) Notice(_ context.Context, to string, n mail.Notice) error {
	s.list = append(s.list, n.Message(to))
	return s.err
}

func TestOwnersHearOfWhatIsUrgent(t *testing.T) {
	pool := dbtest.AppPool(t)
	ops := operator.New(operatorstore.New(pool), operator.Options{})
	if err := db.InSystemTx(t.Context(), pool, func(tx pgx.Tx) error {
		_, err := tx.Exec(t.Context(), `INSERT INTO users (email, role, locale) VALUES ('owner@example.org', 'owner', 'de'), ('support@example.org', 'support', 'en'), ('max@example.org', 'user', 'en')`)
		return err
	}); err != nil {
		t.Fatal(err)
	}
	out, pushed := &sentMails{}, 0
	w := &alertWorker{ops: ops, mail: out, base: &url.URL{Scheme: "https", Host: "jobs.example.org"},
		push: func(context.Context, operator.Owner, string, string, string) error {
			pushed++
			return errors.New("no device")
		}}
	list := []operator.Alert{{Code: operator.AlertWebhook, Count: 2}, {Code: operator.AlertBackup, Count: 1}}
	if err := w.tell(t.Context(), list); err != nil {
		t.Fatal(err)
	}
	if len(out.list) != 1 || pushed != 1 {
		t.Fatalf("%d mails, %d pushes", len(out.list), pushed)
	}
	m := out.list[0]
	if m.To != "owner@example.org" || m.Kind != "operator_alert" || m.Subject != "getafjob braucht dich: 2 Meldungen des Zahlungsanbieters nicht verarbeitet" ||
		!strings.Contains(m.Text, "Die letzte Sicherung ist zu alt") || !strings.Contains(m.Text, "https://jobs.example.org/admin") {
		t.Errorf("mail %+v", m)
	}
	out.err = errors.New("down")
	if err := w.tell(t.Context(), list); err == nil {
		t.Error("nobody was reached, and that is no error")
	}
}

func TestTermsMailNamesTheirStart(t *testing.T) {
	w := &announceWorker{base: &url.URL{Scheme: "https", Host: "jobs.example.org"}, zone: time.UTC}
	n := w.notice(operator.AnnouncementMail{Kind: operator.KindTerms, Locale: "en", Title: "New terms", Text: "Shorter.", Effective: time.Date(2027, 3, 1, 0, 0, 0, 0, time.UTC)})
	if n.Unsubscribe != "" || !strings.Contains(n.Text, "2027") || !strings.HasSuffix(n.Text, "https://jobs.example.org/terms") {
		t.Errorf("notice %+v", n)
	}
}

type noInbox struct{}

func (noInbox) Recipient(context.Context, string) (tracking.Target, error) {
	return tracking.Target{}, tracking.ErrNotFound
}

func (noInbox) Receive(context.Context, tracking.Target, string, mail.Auth, []byte) error {
	return errors.New("not for the mailboxes")
}

func TestBouncesMarkTheirMail(t *testing.T) {
	ops := operator.New(operatorstore.New(dbtest.AppPool(t)), operator.Options{})
	if err := ops.MailDone(t.Context(), "magic_link", "max@example.org", "abc123@post.example", nil); err != nil {
		t.Fatal(err)
	}
	r := returned{Inbox: noInbox{}, from: "getafjob@post.example", ops: ops, logger: slog.New(slog.DiscardHandler)}
	if _, err := r.Recipient(t.Context(), "somebody@post.example"); !errors.Is(err, tracking.ErrNotFound) {
		t.Errorf("a strange address: %v", err)
	}
	to, err := r.Recipient(t.Context(), "GetafJob@post.example")
	if err != nil || !to.Returned {
		t.Fatalf("own address %+v, %v", to, err)
	}
	raw := "Message-ID: <r@mx.example>\r\nContent-Type: multipart/report; boundary=x\r\n\r\nAction: failed\r\nStatus: 5.1.1\r\n\r\nMessage-ID: <abc123@post.example>\r\n"
	if err := r.Receive(t.Context(), to, "", mail.Auth{}, []byte(raw)); err != nil {
		t.Fatal(err)
	}
	if list, _, err := ops.Mails(t.Context(), operator.MailFilter{Bad: true}); err != nil || len(list) != 1 || list[0].Result != operator.MailBounced {
		t.Errorf("mails %+v, %v", list, err)
	}
}
