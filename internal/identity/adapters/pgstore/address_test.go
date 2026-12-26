package pgstore_test

import (
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/1xxn/getafjob/internal/identity"
	"github.com/1xxn/getafjob/internal/identity/softauthn"
	"github.com/1xxn/getafjob/internal/platform/i18n"
)

// account makes a signed-in user with an address.
func account(t *testing.T, e *env, email string) (identity.User, identity.Token) {
	t.Helper()
	link, _, err := e.svc.Invite(t.Context(), identity.InviteRequest{Email: email, Role: identity.RoleUser})
	if err != nil {
		t.Fatal(err)
	}
	u, s, err := e.svc.AcceptInvitation(t.Context(), tokenFrom(link), "Max", i18n.DE)
	if err != nil {
		t.Fatal(err)
	}
	return u, s
}

func TestChangeAddress(t *testing.T) {
	e := newEnv(t)
	ctx := t.Context()
	u, session := account(t, e, "max@example.org")
	_, other := account(t, e, "erika@example.org")
	// A sign-in link for the old mailbox, sent before, must not work after the change.
	if err := e.svc.RequestMagicLink(ctx, u.Email); err != nil {
		t.Fatal(err)
	}
	old := tokenFrom(linkIn(t, e.mail.last(t).Text))

	e.now = e.now.Add(time.Hour)
	if err := e.svc.RequestAddress(ctx, u.ID, string(session), "neu@example.net"); !errors.Is(err, identity.ErrReauthRequired) {
		t.Fatalf("an old session: %v", err)
	}
	e.now = e.now.Add(-time.Hour + time.Minute)
	for _, x := range []struct {
		email string
		want  error
	}{{"nonsense", identity.ErrInvalidEmail}, {u.Email, identity.ErrInvalidEmail}, {"max@mailinator.com", identity.ErrThrowaway}} {
		if err := e.svc.RequestAddress(ctx, u.ID, string(session), x.email); !errors.Is(err, x.want) {
			t.Errorf("%s: %v", x.email, err)
		}
	}
	// The address of another account: no word about it, and nothing is sent.
	n := e.mail.count()
	if err := e.svc.RequestAddress(ctx, u.ID, string(session), "erika+x@example.org"); err != nil || e.mail.count() != n {
		t.Fatalf("taken: %v, %d mails", err, e.mail.count()-n)
	}
	if err := e.svc.RequestAddress(ctx, u.ID, string(session), " Neu@Example.net"); err != nil {
		t.Fatal(err)
	}
	m := e.mail.last(t)
	token := tokenFrom(linkIn(t, m.Text))
	if m.To != "neu@example.net" || !strings.Contains(m.Subject, "neue Adresse") {
		t.Fatalf("mail %+v", m)
	}
	if c, err := e.svc.WaitingAddress(ctx, u.ID); err != nil || c == nil || c.NewEmail != "neu@example.net" {
		t.Fatalf("waiting %+v, %v", c, err)
	}
	stranger, err := e.svc.UserByEmail(ctx, "erika@example.org")
	if err != nil {
		t.Fatal(err)
	}
	if err := e.svc.ConfirmAddress(ctx, stranger.ID, string(other), token); !errors.Is(err, identity.ErrInvalidToken) {
		t.Fatalf("someone else opened the link: %v", err)
	}
	e.mail.fail = errors.New("no mail today") // nobody loses an address without being told
	if err := e.svc.ConfirmAddress(ctx, u.ID, string(session), token); err == nil {
		t.Fatal("changed without a notice")
	}
	e.mail.fail = nil
	if err := e.svc.ConfirmAddress(ctx, u.ID, string(session), token); err != nil {
		t.Fatal(err)
	}
	if err := e.svc.ConfirmAddress(ctx, u.ID, string(session), token); !errors.Is(err, identity.ErrInvalidToken) {
		t.Fatalf("the link twice: %v", err)
	}
	m = e.mail.last(t)
	if m.To != "max@example.org" || strings.Contains(m.Text, "neu@") || !strings.Contains(m.Text, "n***@example.net") {
		t.Fatalf("notice %+v", m)
	}
	undo := tokenFrom(linkIn(t, m.Text))
	if got, _, err := e.svc.Authenticate(ctx, string(session)); err != nil || got.Email != "neu@example.net" {
		t.Fatalf("this session: %+v, %v", got, err)
	}
	if _, _, err := e.svc.SignInWithMagicLink(ctx, old); err == nil {
		t.Error("the link in the old mailbox still signs in")
	}
	if _, err := e.svc.UndoAddress(ctx, undo); err != nil {
		t.Fatal(err)
	}
	if _, _, err := e.svc.Authenticate(ctx, string(session)); !errors.Is(err, identity.ErrSessionExpired) {
		t.Errorf("a session survived: %v", err)
	}
	if got, err := e.svc.UserByID(ctx, u.ID); err != nil || got.Email != "max@example.org" {
		t.Fatalf("taken back %+v, %v", got, err)
	}
	if _, err := e.svc.UndoAddress(ctx, undo); !errors.Is(err, identity.ErrInvalidToken) {
		t.Fatalf("taken back twice: %v", err)
	}
}

// Someone took over a session, moved the account twice and added a passkey: the first mailbox gets all of it back.
func TestUndoAfterTakeover(t *testing.T) {
	e := passkeyEnv(t)
	ctx := t.Context()
	u, session := account(t, e, "max@example.org")
	mine := softauthn.New("jobs.example.org", "https://jobs.example.org")
	if err := register(t, e, u, session, mine); err != nil {
		t.Fatal(err)
	}
	e.now = e.now.Add(time.Minute)
	move := func(to string) string {
		if err := e.svc.RequestAddress(ctx, u.ID, string(session), to); err != nil {
			t.Fatal(err)
		}
		if err := e.svc.ConfirmAddress(ctx, u.ID, string(session), tokenFrom(linkIn(t, e.mail.last(t).Text))); err != nil {
			t.Fatal(err)
		}
		return tokenFrom(linkIn(t, e.mail.last(t).Text))
	}
	first := move("bad@example.net")
	e.now = e.now.Add(time.Minute)
	second := move("worse@example.net")
	if err := register(t, e, u, session, softauthn.New("jobs.example.org", "https://jobs.example.org")); err != nil {
		t.Fatal(err)
	}
	e.now = e.now.Add(6 * 24 * time.Hour)
	if err := e.svc.Cleanup(ctx); err != nil {
		t.Fatal(err)
	}
	if got, err := e.svc.UndoAddress(ctx, first); err != nil || got.Email != "max@example.org" {
		t.Fatalf("taken back %+v, %v", got, err)
	}
	if _, err := e.svc.UndoAddress(ctx, second); !errors.Is(err, identity.ErrInvalidToken) {
		t.Fatalf("the second change still counts: %v", err)
	}
	if keys, err := e.svc.Passkeys(ctx, u.ID); err != nil || len(keys) != 1 {
		t.Fatalf("passkeys %+v, %v", keys, err)
	}
	if _, _, err := login(t, e, mine); err != nil {
		t.Fatalf("the owner's passkey: %v", err)
	}
}

func TestUndoEnds(t *testing.T) {
	e := newEnv(t)
	ctx := t.Context()
	u, session := account(t, e, "max@example.org")
	if err := e.svc.RequestAddress(ctx, u.ID, string(session), "neu@example.net"); err != nil {
		t.Fatal(err)
	}
	if err := e.svc.ConfirmAddress(ctx, u.ID, string(session), tokenFrom(linkIn(t, e.mail.last(t).Text))); err != nil {
		t.Fatal(err)
	}
	undo := tokenFrom(linkIn(t, e.mail.last(t).Text))
	account(t, e, "max@example.org") // the old address is free and got an account of its own
	if _, err := e.svc.UndoAddress(ctx, undo); !errors.Is(err, identity.ErrEmailTaken) {
		t.Fatalf("taken: %v", err)
	}
	e.now = e.now.Add(identity.AddressUndo + time.Minute)
	if _, err := e.svc.UndoAddress(ctx, undo); !errors.Is(err, identity.ErrInvalidToken) {
		t.Fatalf("after a week: %v", err)
	}
	u, session = account(t, e, "erika@example.org")
	for range 5 {
		if err := e.svc.RequestAddress(ctx, u.ID, string(session), "neu2@example.net"); err != nil {
			t.Fatal(err)
		}
	}
	if err := e.svc.RequestAddress(ctx, u.ID, string(session), "neu2@example.net"); !errors.Is(err, identity.ErrTooMany) {
		t.Fatalf("a sixth time: %v", err)
	}
}

func TestAcceptedTerms(t *testing.T) {
	e := newEnv(t)
	ctx := t.Context()
	u, _ := account(t, e, "max@example.org")
	v, _ := account(t, e, "erika@example.org")
	one, two := identity.Terms{Version: "2026-01-01", Locale: i18n.DE, Text: "eins"}, identity.Terms{Version: "2027-01-01", Locale: i18n.DE, Text: "zwei"}
	for _, x := range []struct {
		u identity.User
		t identity.Terms
	}{{u, one}, {v, one}, {u, one}, {u, two}} {
		if err := e.svc.AcceptTerms(ctx, x.u.ID, x.t); err != nil {
			t.Fatal(err)
		}
		e.now = e.now.Add(time.Hour)
	}
	list, err := e.svc.AcceptedTerms(ctx, u.ID)
	if err != nil || len(list) != 2 || list[0].Terms != two || list[1].Terms != one {
		t.Fatalf("agreed to %+v, %v", list, err)
	}
}
