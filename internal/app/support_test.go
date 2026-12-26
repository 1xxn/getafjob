package app

import (
	"bytes"
	"context"
	"encoding/base64"
	"errors"
	"log/slog"
	"net/url"
	"slices"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/riverqueue/river"

	"github.com/1xxn/getafjob/internal/operator"
	"github.com/1xxn/getafjob/internal/platform/blob"
	"github.com/1xxn/getafjob/internal/platform/config"
	"github.com/1xxn/getafjob/internal/platform/crypto"
	"github.com/1xxn/getafjob/internal/platform/db"
	"github.com/1xxn/getafjob/internal/platform/db/dbtest"
	"github.com/1xxn/getafjob/internal/platform/mail"
	"github.com/1xxn/getafjob/internal/support"
	"github.com/1xxn/getafjob/internal/tracking"
)

type mailedIDs struct{ ids []uuid.UUID }

func (*mailedIDs) Sweep(context.Context) error { return nil }
func (m *mailedIDs) Read(_ context.Context, id uuid.UUID) error {
	m.ids = append(m.ids, id)
	return nil
}

// A mail to support takes its own way through the receiving server into a thread, what the operator does is in the admin
// log, and the user's export has it all.
func TestSupportFromMailToExport(t *testing.T) {
	pool, ctx := dbtest.AppPool(t), t.Context()
	ring, err := crypto.NewKeyring(config.Secret(base64.RawURLEncoding.EncodeToString(bytes.Repeat([]byte{7}, 32))), "")
	if err != nil {
		t.Fatal(err)
	}
	env, logger := crypto.NewEnvelope(ring, pool), slog.New(slog.DiscardHandler)
	files, err := blob.NewDir(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = files.Close() })
	var user, op uuid.UUID
	if err := db.InSystemTx(ctx, pool, func(tx pgx.Tx) error {
		return errors.Join(tx.QueryRow(ctx, "INSERT INTO users (email, display_name) VALUES ('max@example.org', 'Max') RETURNING id").Scan(&user),
			tx.QueryRow(ctx, "INSERT INTO users (email, display_name, role) VALUES ('olga@example.org', 'Olga', 'owner') RETURNING id").Scan(&op))
	}); err != nil {
		t.Fatal(err)
	}
	base, _ := url.Parse("https://jobs.example.org")
	cfg := config.Config{MailDomain: "post.example", MailFrom: "getafjob@post.example", TimeZone: time.UTC, PublicURL: base, Operator: config.Operator{Email: "kontakt@example.org"}}
	ops := newOperator(cfg, pool, nil)
	jobs := &mailedIDs{}
	svc := newSupport(pool, env, cfg, ops, files, support.Options{Jobs: jobs, Log: supportLog{ops}}, logger)
	in := post{newTracking(pool, env, cfg, tracking.Options{}, logger), svc}

	target, err := in.Recipient(ctx, "Support@post.example")
	if err != nil || target.Support == "" {
		t.Fatalf("support address: %+v, %v", target, err)
	}
	if _, err := in.Recipient(ctx, "nobody@post.example"); !errors.Is(err, tracking.ErrNotFound) {
		t.Errorf("an address of nobody: %v", err)
	}
	pdf := base64.StdEncoding.EncodeToString([]byte("%PDF-1.7 invoice"))
	raw := []byte("From: Max <max@example.org>\r\nTo: support@post.example\r\nSubject: Invoice\r\nMessage-ID: <1@example.org>\r\nMIME-Version: 1.0\r\n" +
		"Content-Type: multipart/mixed; boundary=b\r\n\r\n--b\r\nContent-Type: text/plain\r\n\r\nIs this right?\r\n--b\r\nContent-Type: application/pdf; name=\"invoice.pdf\"\r\n" +
		"Content-Disposition: attachment; filename=\"invoice.pdf\"\r\nContent-Transfer-Encoding: base64\r\n\r\n" + pdf + "\r\n--b--\r\n")
	if err := in.Receive(ctx, target, "max@example.org", mail.Auth{Aligned: true, DMARC: "pass"}, raw); err != nil || len(jobs.ids) != 1 {
		t.Fatalf("receive: %v, %d queued", err, len(jobs.ids))
	}
	w := &supportMailWorker{svc: svc}
	if err := w.Work(ctx, &river.Job[SupportMailArgs]{Args: SupportMailArgs{ID: jobs.ids[0]}}); err != nil {
		t.Fatal(err)
	}
	mine, err := svc.Mine(ctx, user)
	if err != nil || len(mine) != 1 {
		t.Fatalf("%d conversations, %v", len(mine), err)
	}
	if err := svc.Answer(ctx, op, mine[0].ID, "Yes."); err != nil {
		t.Fatal(err)
	}
	log, _, err := ops.Entries(ctx, operator.EntryFilter{Limit: 10})
	if err != nil || !slices.ContainsFunc(log, func(e operator.Entry) bool {
		return e.Code == "support.answer" && e.Subject != nil && *e.Subject == user
	}) {
		t.Errorf("admin log %+v, %v", log, err)
	}

	list, attached, err := supportExport{svc}.Conversations(ctx, user)
	if err != nil || len(list) != 1 || len(list[0].Messages) != 2 || len(attached) != 1 {
		t.Fatalf("export %+v, %d files, %v", list, len(attached), err)
	}
	if name := list[0].Messages[0].Files[0]; string(attached[name]) != "%PDF-1.7 invoice" || list[0].Messages[0].Text != "Invoice\n\nIs this right?" {
		t.Errorf("message %+v", list[0].Messages[0])
	}
	if err := svc.PurgeFiles(ctx, user); err != nil {
		t.Fatal(err)
	}
	if _, _, err := (supportExport{svc}).Conversations(ctx, user); err == nil {
		t.Error("the file is still there after the account was purged")
	}
}
