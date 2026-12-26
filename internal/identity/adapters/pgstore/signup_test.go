package pgstore_test

import (
	"context"
	"errors"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/1xxn/getafjob/internal/identity"
	"github.com/1xxn/getafjob/internal/identity/adapters/pgstore"
	"github.com/1xxn/getafjob/internal/platform/db/dbtest"
	"github.com/1xxn/getafjob/internal/platform/i18n"
)

type outbox struct{ mails []identity.Mail }

func (o *outbox) Send(_ context.Context, m identity.Mail) error {
	o.mails = append(o.mails, m)
	return nil
}

// A sign-up mails a link that creates the account. A known address gets a sign-in link instead, in the same silence,
// and nobody can use the form to flood an address or the instance.
func TestSignUp(t *testing.T) {
	st, box := pgstore.New(dbtest.AppPool(t)), &outbox{}
	base, _ := url.Parse("https://getafjob.example.org")
	now := time.Date(2026, 12, 24, 9, 0, 0, 0, time.UTC)
	svc := identity.NewService(st, box, base).WithClock(func() time.Time { return now })
	ctx := t.Context()
	ask := func(email, client string) error {
		return svc.SignUp(ctx, identity.SignUpRequest{Email: email, Locale: i18n.DE, Client: client})
	}
	if err := ask("Max@Example.org", "192.0.2.1"); err != nil || len(box.mails) != 1 || box.mails[0].To != "max@example.org" {
		t.Fatalf("sign-up: %v, mails %+v", err, box.mails)
	}
	_, token, ok := strings.Cut(box.mails[0].Text, "/invite/")
	if !ok || !strings.Contains(box.mails[0].Text, "dein Konto ist da") {
		t.Fatalf("mail = %q", box.mails[0].Text)
	}
	u, _, err := svc.AcceptInvitation(ctx, token[:43], "Max", i18n.DE)
	if err != nil || u.Role != identity.RoleUser {
		t.Fatalf("accept: %+v, %v", u, err)
	}
	if err := svc.Record(ctx, u.ID, "identity.terms_accepted", map[string]any{"version": "x"}); err != nil {
		t.Fatal(err)
	}
	if ev, err := svc.AuditEvents(ctx, u.ID); err != nil || ev[len(ev)-1].Code != "identity.terms_accepted" {
		t.Fatalf("audit = %+v, %v", ev, err)
	}

	if err := ask("max@example.org", "192.0.2.1"); err != nil || len(box.mails) != 2 || !strings.Contains(box.mails[1].Text, "/login/link/") {
		t.Fatalf("known address: %v, %d mails", err, len(box.mails))
	}
	for range 5 { // the third request of the address is the last that sends anything
		if err := ask("erika@example.org", "192.0.2.2"); err != nil {
			t.Fatal(err)
		}
	}
	if len(box.mails) != 5 {
		t.Fatalf("%d mails, want 5: three for erika", len(box.mails))
	}
	for i := range 12 {
		if err := ask("user"+string(rune('a'+i))+"@example.org", "192.0.2.3"); err != nil {
			t.Fatal(err)
		}
	}
	if len(box.mails) != 15 {
		t.Fatalf("%d mails, want 15: ten for one client", len(box.mails))
	}
	now = now.Add(25 * time.Hour)
	if err := ask("erika@example.org", "192.0.2.2"); err != nil || len(box.mails) != 16 {
		t.Fatalf("a day later: %v, %d mails", err, len(box.mails))
	}
	for email, want := range map[string]error{"max": identity.ErrInvalidEmail, "max@mailinator.com": identity.ErrThrowaway,
		"max@x.yopmail.com": identity.ErrThrowaway} {
		if err := ask(email, "192.0.2.4"); !errors.Is(err, want) {
			t.Errorf("%s = %v, want %v", email, err, want)
		}
	}
}

func TestWaitlist(t *testing.T) {
	st, box := pgstore.New(dbtest.AppPool(t)), &outbox{}
	base, _ := url.Parse("https://getafjob.example.org")
	now := time.Date(2026, 12, 24, 9, 0, 0, 0, time.UTC)
	svc := identity.NewService(st, box, base).WithClock(func() time.Time { now = now.Add(time.Second); return now })
	ctx := t.Context()
	for _, email := range []string{"a@example.org", "b@example.org", "a@example.org", "c@example.org"} {
		if err := svc.JoinWaitlist(ctx, identity.SignUpRequest{Email: email, Locale: i18n.EN, Client: email}); err != nil {
			t.Fatal(err)
		}
	}
	if n, err := svc.InviteWaiting(ctx, 2); err != nil || n != 2 || len(box.mails) != 2 || box.mails[0].To != "a@example.org" {
		t.Fatalf("invited %d, %v, mails %+v", n, err, box.mails)
	}
	if n, err := svc.InviteWaiting(ctx, 5); err != nil || n != 1 || box.mails[2].To != "c@example.org" {
		t.Fatalf("second round %d, %v", n, err)
	}
	list, err := svc.Waitlist(ctx)
	if err != nil || len(list) != 3 || list[2].Invited == nil {
		t.Fatalf("waitlist = %+v, %v", list, err)
	}
}
