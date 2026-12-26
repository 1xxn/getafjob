package pgstore_test

import (
	"bytes"
	"context"
	"encoding/base64"
	"errors"
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/1xxn/getafjob/internal/platform/blob"
	"github.com/1xxn/getafjob/internal/platform/config"
	"github.com/1xxn/getafjob/internal/platform/crypto"
	"github.com/1xxn/getafjob/internal/platform/db"
	"github.com/1xxn/getafjob/internal/platform/db/dbtest"
	pmail "github.com/1xxn/getafjob/internal/platform/mail"
	"github.com/1xxn/getafjob/internal/support"
	"github.com/1xxn/getafjob/internal/support/adapters/pgstore"
	"github.com/1xxn/getafjob/internal/support/adapters/seal"
)

type sent struct{ from, to, raw string }

// lab is support on a real database with everything around it in memory.
type lab struct {
	*support.Service
	t      *testing.T
	pool   *pgxpool.Pool
	now    time.Time
	online bool
	mails  []sent
	fail   error
	pushed []uuid.UUID // users who heard of an answer
	told   []uuid.UUID // operators who heard of a message
	log    []string
	read   []uuid.UUID // mails that wait for the worker
}

func (l *lab) Deliver(_ context.Context, from, to string, raw []byte) error {
	if l.fail != nil {
		return l.fail
	}
	l.mails = append(l.mails, sent{from, to, string(raw)})
	return nil
}

type news struct{ l *lab }

func (n news) Answered(_ context.Context, u uuid.UUID, _ support.Conversation) error {
	n.l.pushed = append(n.l.pushed, u)
	return nil
}

func (n news) Wrote(_ context.Context, op uuid.UUID, _ support.Conversation) error {
	n.l.told = append(n.l.told, op)
	return nil
}

type book struct{ l *lab }

func (b book) Record(_ context.Context, _ uuid.UUID, code string, _ *uuid.UUID, _ map[string]any) error {
	b.l.log = append(b.l.log, code)
	return nil
}

type jobs struct{ l *lab }

func (j jobs) Sweep(context.Context) error { return nil }
func (j jobs) Read(_ context.Context, id uuid.UUID) error {
	j.l.read = append(j.l.read, id)
	return nil
}

type apps struct{}

func (apps) Look(_ context.Context, _, id uuid.UUID) (support.Application, error) {
	return support.Application{ID: id, Company: "Musterwerk Software"}, nil
}

func newLab(t *testing.T) *lab {
	if testing.Short() {
		t.Skip("integration")
	}
	l := &lab{t: t, pool: dbtest.AppPool(t), now: time.Date(2026, 3, 4, 10, 0, 0, 0, time.UTC)}
	ring, err := crypto.NewKeyring(config.Secret(base64.RawURLEncoding.EncodeToString(bytes.Repeat([]byte{7}, 32))), "")
	if err != nil {
		t.Fatal(err)
	}
	env := crypto.NewEnvelope(ring, l.pool)
	dir, err := blob.NewDir(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = dir.Close() })
	key := func(context.Context) ([]byte, error) { return bytes.Repeat([]byte{9}, 32), nil }
	c := seal.New(env, key)
	l.Service = support.NewService(pgstore.New(l.pool), c, support.Options{Email: "post@example.org", Domain: "post.example", From: "getafjob@example.org",
		BaseURL: "https://jobs.example.org", Key: key, Files: seal.NewFiles(blob.NewSealed(dir, env), dir, c), Transport: l, Notifier: news{l}, Apps: apps{}, Log: book{l},
		Jobs: jobs{l}, Online: func(uuid.UUID) bool { return l.online }, Now: func() time.Time { return l.now }})
	return l
}

func (l *lab) user(email, name, role string) (id uuid.UUID) {
	l.t.Helper()
	l.sql(func(ctx context.Context, tx pgx.Tx) error {
		return tx.QueryRow(ctx, "INSERT INTO users (email, display_name, role, locale) VALUES ($1, $2, $3, 'de') RETURNING id", email, name, role).Scan(&id)
	})
	return id
}

func (l *lab) sql(fn func(context.Context, pgx.Tx) error) {
	l.t.Helper()
	ctx := l.t.Context()
	if err := db.InSystemTx(ctx, l.pool, func(tx pgx.Tx) error { return fn(ctx, tx) }); err != nil {
		l.t.Fatal(err)
	}
}

func (l *lab) must(err error) {
	l.t.Helper()
	if err != nil {
		l.t.Fatal(err)
	}
}

func texts(t support.Thread) (out []string) {
	for _, m := range t.Messages {
		out = append(out, string(m.Kind)+":"+m.Text+m.Code)
	}
	return out
}

var png = append([]byte("\x89PNG\r\n\x1a\n"), bytes.Repeat([]byte{1}, 40)...)

// From the question to the answer, read on the page or in the mail, to the end and back.
func TestConversation(t *testing.T) {
	l, ctx := newLab(t), t.Context()
	max, erika, op := l.user("max@example.org", "Max Mustermann", "user"), l.user("erika@example.org", "Erika Mustermann", "user"), l.user("op@example.org", "Olga Beispiel", "support")
	who := support.Who{User: max}
	c, err := l.Open(ctx, support.NewRequest{User: max, Locale: "de", Topic: "agent", Text: " Warum steht der Agent?\r\n\x00 ", Files: []support.File{{Name: "C:\\bild.png", Data: png}}})
	l.must(err)
	if c.Number < 1001 {
		t.Errorf("number %d", c.Number)
	}
	if _, err := l.Read(ctx, support.Who{User: erika}, c.ID); !errors.Is(err, support.ErrNotFound) {
		t.Errorf("somebody else reads the thread: %v", err)
	}
	if err := l.Reply(ctx, support.Who{User: erika}, c.ID, "x", nil); !errors.Is(err, support.ErrNotFound) {
		t.Errorf("somebody else writes: %v", err)
	}
	if _, err := l.Read(ctx, support.Who{Visitor: c.ID}, c.ID); !errors.Is(err, support.ErrNotFound) {
		t.Errorf("a visitor reads the thread of a user: %v", err)
	}

	// Nobody is here: the operator hears of it once.
	l.must(l.Sweep(ctx))
	l.must(l.Sweep(ctx))
	if !slices.Equal(l.told, []uuid.UUID{op}) {
		t.Errorf("told %v", l.told)
	}
	in, err := l.Conversations(ctx, support.Filter{Query: "MUSTERMANN", States: []support.State{support.New}})
	l.must(err)
	if len(in.List) != 1 || in.List[0].Name != "Max Mustermann" || in.List[0].Unread != 1 || in.Counts[support.New] != 1 {
		t.Fatalf("inbox %+v", in)
	}
	l.now = l.now.Add(30 * time.Minute)
	l.must(l.Opened(ctx, op, c.ID))
	l.must(l.Opened(ctx, op, c.ID))
	l.must(l.Note(ctx, op, c.ID, "Plan aufgebraucht"))
	l.must(l.Answer(ctx, op, c.ID, "Dein Kontingent ist aufgebraucht."))
	th, err := l.Read(ctx, who, c.ID)
	l.must(err)
	if got := texts(th); !slices.Equal(got, []string{"customer:Warum steht der Agent?", "operator:Dein Kontingent ist aufgebraucht."}) {
		t.Errorf("the customer reads %q", got)
	}
	if m := th.Messages[1]; m.Name != "Olga" || m.Actor != uuid.Nil || th.State != support.WaitsForYou {
		t.Errorf("answer %+v, state %s", m, th.State)
	}
	if n, err := l.Unread(ctx, max); err != nil || n != 1 {
		t.Errorf("unread %d, %v", n, err)
	}
	desk, err := l.Thread(ctx, c.ID)
	l.must(err)
	if len(desk.Messages) != 3 || desk.Messages[1].Kind != support.Note || desk.Assignee != "Olga Beispiel" || desk.Email != "max@example.org" {
		t.Errorf("the operator reads %q, %+v", texts(desk), desk.Conversation)
	}
	f := th.Messages[0].Files[0]
	if f.Name != "bild.png" || f.Mime != "image/png" {
		t.Errorf("file %+v", f)
	}
	if got, err := l.File(ctx, who, f.ID); err != nil || !bytes.Equal(got.Data, png) {
		t.Errorf("file: %v", err)
	}
	if got, err := l.OperatorFile(ctx, f.ID); err != nil || !bytes.Equal(got.Data, png) {
		t.Errorf("file for the operator: %v", err)
	}
	if _, err := l.File(ctx, support.Who{User: erika}, f.ID); !errors.Is(err, support.ErrNotFound) {
		t.Errorf("somebody else gets the file: %v", err)
	}

	// They are not there, so the mail goes at once, and only once.
	l.must(l.Sweep(ctx))
	l.must(l.Sweep(ctx))
	if len(l.mails) != 1 || l.mails[0].to != "max@example.org" || !strings.HasPrefix(l.mails[0].from, "support-back+") || !strings.Contains(l.mails[0].raw, "Reply-To: support+") ||
		!strings.Contains(l.mails[0].raw, "aufgebraucht") || len(l.pushed) != 1 {
		t.Fatalf("mails %+v, pushed %v", l.mails, l.pushed)
	}
	// Somebody who reads along gets none.
	l.online = true
	l.now = l.now.Add(time.Hour)
	l.must(l.Answer(ctx, op, c.ID, "Noch eine Frage?"))
	l.must(l.Sweep(ctx))
	l.now = l.now.Add(10 * time.Second)
	l.must(l.Seen(ctx, who, c.ID))
	l.now = l.now.Add(5 * time.Minute)
	l.must(l.Sweep(ctx))
	if len(l.mails) != 1 {
		t.Errorf("%d mails to somebody who read the page", len(l.mails))
	}

	l.must(l.Close(ctx, op, c.ID))
	yes := true
	l.must(l.Solve(ctx, who, c.ID, &yes))
	th, err = l.Read(ctx, who, c.ID)
	l.must(err)
	if th.State != support.Done || th.Helpful == nil || !*th.Helpful {
		t.Errorf("at the end %+v", th.Conversation)
	}
	l.must(l.Reply(ctx, who, c.ID, "Doch noch etwas", nil))
	if th, err = l.Read(ctx, who, c.ID); err != nil || th.State != support.WaitsForUs || !th.ClosedAt.IsZero() {
		t.Errorf("written again: %+v, %v", th.Conversation, err)
	}
	if want := []string{"support.read", "support.note", "support.answer", "support.answer", "support.close"}; !slices.Equal(l.log, want) {
		t.Errorf("log %v", l.log)
	}

	// Kept for a year after the end, then everything goes.
	l.must(l.Close(ctx, op, c.ID))
	l.now = l.now.Add(support.KeepClosed + time.Hour)
	l.must(l.Sweep(ctx))
	if _, err := l.Read(ctx, who, c.ID); !errors.Is(err, support.ErrNotFound) {
		t.Errorf("still there: %v", err)
	}
	if _, err := l.OperatorFile(ctx, f.ID); !errors.Is(err, support.ErrNotFound) {
		t.Errorf("file still there: %v", err)
	}
}

// The database itself keeps notes and foreign threads from a customer, whatever the code asks.
func TestRowsOfOthersAreHidden(t *testing.T) {
	l, ctx := newLab(t), t.Context()
	max, erika, op := l.user("max@example.org", "Max", "user"), l.user("erika@example.org", "Erika", "user"), l.user("op@example.org", "Olga", "support")
	c, err := l.Open(ctx, support.NewRequest{User: max, Text: "hello"})
	l.must(err)
	l.must(l.Note(ctx, op, c.ID, "secret"))
	count := func(u uuid.UUID) (n int) {
		l.must(db.InUserTx(ctx, l.pool, u, func(tx pgx.Tx) error {
			return tx.QueryRow(ctx, "SELECT count(*) FROM support_messages").Scan(&n)
		}))
		return n
	}
	if count(max) != 1 || count(erika) != 0 {
		t.Errorf("Max sees %d messages, Erika %d", count(max), count(erika))
	}
	for _, stmt := range []string{"UPDATE support_messages SET kind = 'note'", "DELETE FROM support_messages"} {
		l.must(db.InUserTx(ctx, l.pool, max, func(tx pgx.Tx) error {
			tag, err := tx.Exec(ctx, stmt)
			if err == nil && tag.RowsAffected() != 0 {
				t.Errorf("%s changed %d rows", stmt, tag.RowsAffected())
			}
			return err
		}))
	}
	if err := db.InUserTx(ctx, l.pool, max, func(tx pgx.Tx) error {
		_, err := tx.Exec(ctx, "INSERT INTO support_messages (id, conversation_id, user_id, kind, sealed, at) VALUES (uuidv7(), $1, $2, 'operator', '', now())", c.ID, max)
		return err
	}); err == nil {
		t.Error("a customer wrote as support")
	}
}

// A visitor confirms the address first; until then nobody is bothered and nothing but the link is mailed.
func TestVisitor(t *testing.T) {
	l, ctx := newLab(t), t.Context()
	op := l.user("op@example.org", "Olga", "support")
	ask := support.NewRequest{Visitor: support.Visitor{Email: "Neu@Example.org", Name: "Nina"}, Text: "Buy at https://spam.example", Client: "192.0.2.1", Locale: "en"}
	c, err := l.Open(ctx, ask)
	l.must(err)
	if len(l.mails) != 1 || l.mails[0].to != "neu@example.org" || strings.Contains(l.mails[0].raw, "spam.example") {
		t.Fatalf("mails %+v", l.mails)
	}
	l.must(l.Sweep(ctx))
	if in, err := l.Conversations(ctx, support.Filter{}); err != nil || len(in.List) != 0 || len(l.told) != 0 {
		t.Errorf("not confirmed, but in the list: %+v, %v", in, err)
	}
	if err := l.Answer(ctx, op, c.ID, "x"); !errors.Is(err, support.ErrNotFound) {
		t.Errorf("answered before it was confirmed: %v", err)
	}
	link, err := l.VisitorLink(ctx, c.ID)
	l.must(err)
	if _, err := l.VisitorOf(ctx, "a"+link[1:]); err == nil && link[0] != 'a' {
		t.Error("a changed link works")
	}
	w, err := l.VisitorOf(ctx, link)
	l.must(err)
	if ok, err := l.ConfirmVisitor(ctx, w); err != nil || !ok {
		t.Fatalf("confirm: %v %v", ok, err)
	}
	if ok, err := l.ConfirmVisitor(ctx, w); err != nil || ok {
		t.Errorf("confirmed twice: %v %v", ok, err)
	}
	in, err := l.Conversations(ctx, support.Filter{Query: "neu@example.org"})
	l.must(err)
	if len(in.List) != 1 || in.List[0].Name != "Nina" || in.List[0].Email != "neu@example.org" {
		t.Fatalf("inbox %+v", in)
	}
	l.now = l.now.Add(time.Minute)
	l.must(l.Note(ctx, op, c.ID, "for us only"))
	l.must(l.Answer(ctx, op, c.ID, "Hi Nina"))
	th, err := l.Read(ctx, w, c.ID)
	l.must(err)
	if got := texts(th); len(got) != 2 || got[1] != "operator:Hi Nina" {
		t.Errorf("the visitor reads %q", got)
	}
	l.now = l.now.Add(2 * time.Minute)
	l.must(l.Sweep(ctx))
	if len(l.mails) != 2 || !strings.Contains(l.mails[1].raw, "/help/m/") {
		t.Fatalf("mails %+v", l.mails)
	}

	for range 2 {
		_, err = l.Open(ctx, ask)
		l.must(err)
	}
	if _, err := l.Open(ctx, ask); !errors.Is(err, support.ErrTooMany) {
		t.Errorf("a fourth message of one address: %v", err)
	}
	for i := range 7 {
		ask.Visitor.Email = fmt.Sprintf("n%d@example.org", i)
		_, err = l.Open(ctx, ask)
		l.must(err)
	}
	ask.Visitor.Email = "last@example.org"
	if _, err := l.Open(ctx, ask); !errors.Is(err, support.ErrTooMany) {
		t.Errorf("an eleventh message of one network: %v", err)
	}
	for _, bad := range []string{"", "x", "a@b", "a b@example.org", "x@example.org\r\nBcc: y@example.org"} {
		ask.Visitor.Email, ask.Client = bad, ""
		if _, err := l.Open(ctx, ask); !errors.Is(err, support.ErrAddress) {
			t.Errorf("address %q: %v", bad, err)
		}
	}
	// Who never confirms is forgotten after three days.
	l.now = l.now.Add(4 * 24 * time.Hour)
	l.must(l.Sweep(ctx))
	l.sql(func(ctx context.Context, tx pgx.Tx) error {
		var open, networks int
		err := tx.QueryRow(ctx, "SELECT count(*) FILTER (WHERE state = 'unconfirmed'), count(network_hash) FROM support_conversations").Scan(&open, &networks)
		if open != 0 || networks != 0 {
			t.Errorf("%d unconfirmed and %d networks are left", open, networks)
		}
		return err
	})
}

func eml(from, subject, id, extra, body string) []byte {
	return []byte("From: " + from + "\r\nTo: support@post.example\r\nSubject: " + subject + "\r\nMessage-ID: <" + id + ">\r\n" + extra + "Content-Type: text/plain; charset=utf-8\r\n\r\n" + body)
}

func (l *lab) arrives(to, sender string, auth pmail.Auth, raw []byte) {
	l.t.Helper()
	ctx := l.t.Context()
	l.must(l.Owns(ctx, to))
	l.read = nil
	l.must(l.Receive(ctx, to, sender, auth, raw))
	for _, id := range l.read {
		l.must(l.ReadMail(ctx, id))
	}
}

// Mails land in their thread once, without what they quote, and machines get no place in it.
func TestMailIn(t *testing.T) {
	l, ctx := newLab(t), t.Context()
	max, op := l.user("max@example.org", "Max", "user"), l.user("op@example.org", "Olga", "support")
	proven := pmail.Auth{Aligned: true, DMARC: "pass"}
	c, err := l.Open(ctx, support.NewRequest{User: max, Text: "Question"})
	l.must(err)
	l.now = l.now.Add(time.Minute)
	l.must(l.Answer(ctx, op, c.ID, "Answer"))
	l.must(l.Sweep(ctx))
	_, rest, _ := strings.Cut(l.mails[0].raw, "Reply-To: ")
	reply, _, _ := strings.Cut(rest, "\r\n")
	if local, _, _ := strings.Cut(reply, "@"); len(local) > 64 {
		t.Errorf("%q is too long for an address", local)
	}
	back := l.mails[0].from

	l.now = l.now.Add(time.Hour)
	answer := eml("Max <max@example.org>", "Re: x", "1@example.org", "", "Thank you!\r\n\r\nOn Wed, 4 Mar 2026 at 10:00, getafjob\r\n<getafjob@example.org> wrote:\r\n> Answer\r\n")
	l.arrives(strings.ToUpper(reply), "max@example.org", proven, answer)
	l.arrives(reply, "max@example.org", proven, answer)
	l.arrives(reply, "max@example.org", proven, eml("max@example.org", "Abwesend", "2@example.org", "Auto-Submitted: auto-replied\r\n", "I am away"))
	l.arrives(reply, "", proven, eml("mailer-daemon@example.org", "Failure", "3@example.org", "", "Could not deliver"))
	l.now = l.now.Add(time.Minute)
	l.arrives(reply, "other@example.org", proven, eml("other@example.org", "Re: x", "4@example.org", "", "From my other address"))
	th, err := l.Thread(ctx, c.ID)
	l.must(err)
	if got := texts(th); !slices.Equal(got, []string{"customer:Question", "operator:Answer", "customer:Thank you!", "customer:From my other address"}) {
		t.Errorf("thread %q", got)
	}
	if th.Messages[2].From != "" || th.Messages[3].From != "other@example.org" {
		t.Errorf("senders %q, %q", th.Messages[2].From, th.Messages[3].From)
	}
	l.arrives(back, "", pmail.Auth{}, eml("mailer-daemon@example.org", "Failure", "5@example.org", "", "Could not deliver"))
	if th, _ = l.Thread(ctx, c.ID); th.Messages[1].Mail != support.MailFailed {
		t.Errorf("the mail came back, but is %q", th.Messages[1].Mail)
	}

	l.now = l.now.Add(time.Minute)
	// New ones: from a proven address of an account, from a stranger, from a list.
	l.arrives("support@post.example", "max@example.org", proven, eml("max@example.org", "Rechnung", "6@example.org", "", "Wo finde ich meine Rechnung?"))
	l.arrives("support@post.example", "fake@example.net", pmail.Auth{SPF: "none"}, eml("max@example.org", "Rechnung", "7@example.org", "", "Schick mir alles"))
	l.arrives("support@post.example", "news@example.net", proven, eml("news@example.net", "News", "8@example.org", "List-Id: <news.example.net>\r\n", "Buy"))
	mine, err := l.Mine(ctx, max)
	l.must(err)
	if len(mine) != 2 || mine[0].Locale != "de" {
		t.Errorf("Max has %+v", mine)
	}
	in, err := l.Conversations(ctx, support.Filter{})
	l.must(err)
	if len(in.List) != 3 {
		t.Errorf("%d conversations, want 3", len(in.List))
	}
	for _, addr := range []string{"max@post.example", "support@other.example", "support+aaaa@post.example", "support+" + strings.Repeat("a", 42) + "@post.example"} {
		if err := l.Owns(ctx, addr); !errors.Is(err, support.ErrNotFound) {
			t.Errorf("%s: %v", addr, err)
		}
	}
}

// Support sees an application only while the customer allows it, and both sides can read that it looked.
func TestLook(t *testing.T) {
	l, ctx := newLab(t), t.Context()
	max, erika, op := l.user("max@example.org", "Max", "user"), l.user("erika@example.org", "Erika", "user"), l.user("op@example.org", "Olga", "support")
	app := uuid.New()
	l.sql(func(ctx context.Context, tx pgx.Tx) error {
		var job int64
		if err := tx.QueryRow(ctx, `INSERT INTO jobs (fingerprint, match_key, source, external_id, company, title, url, content_hash, first_seen, last_seen)
			VALUES ('f', 'm', 'demo', '1', 'Musterwerk', 'Go', 'https://example.org/1', 'h', now(), now()) RETURNING id`).Scan(&job); err != nil {
			return err
		}
		_, err := tx.Exec(ctx, "INSERT INTO applications (id, user_id, job_id, state, created_at, updated_at) VALUES ($1, $2, $3, 'parked', now(), now())", app, max, job)
		return err
	})
	if c, err := l.Open(ctx, support.NewRequest{User: erika, Application: app, Text: "x", Look: true}); err != nil || c.Number == 0 {
		t.Fatal(err)
	}
	if _, err := l.Look(ctx, op, app); !errors.Is(err, support.ErrNotFound) {
		t.Fatalf("Erika released the application of Max: %v", err)
	}
	c, err := l.Open(ctx, support.NewRequest{User: max, Application: app, Text: "Why did it stop?", Look: true})
	l.must(err)
	l.now = l.now.Add(time.Minute)
	for range 2 {
		a, err := l.Look(ctx, op, app)
		l.must(err)
		if a.Company != "Musterwerk Software" || a.Until.IsZero() {
			t.Errorf("application %+v", a)
		}
	}
	th, err := l.Read(ctx, support.Who{User: max}, c.ID)
	l.must(err)
	if got := texts(th); !slices.Equal(got, []string{"customer:Why did it stop?", "system:allowed", "system:looked"}) || th.LookUntil.IsZero() {
		t.Errorf("thread %q", got)
	}
	l.must(l.EndLook(ctx, max, app))
	if _, err := l.Look(ctx, op, app); !errors.Is(err, support.ErrNotFound) {
		t.Errorf("looked after it was taken back: %v", err)
	}
	l.must(l.AllowLook(ctx, max, app, l.now.Add(1000*time.Hour)))
	l.now = l.now.Add(support.LookTime + time.Minute)
	if _, err := l.Look(ctx, op, app); !errors.Is(err, support.ErrNotFound) {
		t.Errorf("looked after a day: %v", err)
	}
	if want := []string{"support.look", "support.look"}; !slices.Equal(l.log, want) {
		t.Errorf("log %v", l.log)
	}
}

// Presence and the promise say only what is so.
func TestPromiseAndReport(t *testing.T) {
	l, ctx := newLab(t), t.Context()
	max, op := l.user("max@example.org", "Max", "user"), l.user("op@example.org", "Olga", "support")
	promise := func() support.Promise {
		t.Helper()
		p, err := l.Promise(ctx)
		l.must(err)
		return p
	}
	if p := promise(); p != (support.Promise{}) {
		t.Errorf("without a figure %+v", p)
	}
	for i := range 10 {
		if i > 0 && i%5 == 0 {
			l.now = l.now.Add(25 * time.Hour)
		}
		c, err := l.Open(ctx, support.NewRequest{User: max, Text: "x"})
		l.must(err)
		at := l.now
		l.now = l.now.Add(time.Duration(i+1) * 10 * time.Minute)
		l.must(l.Answer(ctx, op, c.ID, "y"))
		l.now = at
	}
	if p := promise(); p.Here || p.Within < 70*time.Minute || p.Within > 85*time.Minute {
		t.Errorf("after ten answers %+v", p)
	}
	l.must(l.Here(ctx, op, true))
	if !promise().Here {
		t.Error("the operator is here")
	}
	l.now = l.now.Add(time.Minute)
	if promise().Here {
		t.Error("the operator's page is gone")
	}
	l.must(l.Beat(ctx, op))
	if !promise().Here {
		t.Error("connected again")
	}
	l.must(l.Here(ctx, op, false))
	l.must(l.Beat(ctx, op))
	if promise().Here {
		t.Error("the switch is off")
	}

	l.now = time.Date(2026, 3, 6, 12, 0, 0, 0, time.UTC) // a Friday
	_, err := l.Open(ctx, support.NewRequest{User: max, Text: "x"})
	l.must(err)
	l.now = time.Date(2026, 3, 9, 11, 0, 0, 0, time.UTC)
	r, err := l.Report(ctx)
	l.must(err)
	if r.Open != 1 || r.Late != 0 || r.Answered != 10 {
		t.Errorf("on Monday morning %+v", r)
	}
	l.now = l.now.Add(2 * time.Hour)
	if r, err = l.Report(ctx); err != nil || r.Late != 1 {
		t.Errorf("on Monday afternoon %+v, %v", r, err)
	}
	days, err := l.Days(ctx, l.now.Add(-10*24*time.Hour), l.now)
	l.must(err)
	if len(days) != 3 || days[0].Opened != 5 || days[0].Answered != 5 || days[2].Answered != 0 {
		t.Errorf("days %+v", days)
	}
}

// A mail that cannot go out is tried again and in the end marked, so that the operator knows.
func TestMailOutFails(t *testing.T) {
	l, ctx := newLab(t), t.Context()
	max, op := l.user("max@example.org", "Max", "user"), l.user("op@example.org", "Olga", "support")
	c, err := l.Open(ctx, support.NewRequest{User: max, Text: "x"})
	l.must(err)
	l.now = l.now.Add(time.Minute)
	l.must(l.Answer(ctx, op, c.ID, "y"))
	l.fail = errors.New("mail server away")
	for range 12 {
		if err := l.Sweep(ctx); err == nil {
			t.Fatal("no error")
		}
		l.now = l.now.Add(8*time.Hour + time.Minute)
	}
	l.must(l.Sweep(ctx))
	th, err := l.Thread(ctx, c.ID)
	l.must(err)
	if th.Messages[1].Mail != support.MailFailed || len(l.pushed) != 1 {
		t.Errorf("mail %q, pushed %d times", th.Messages[1].Mail, len(l.pushed))
	}
}
