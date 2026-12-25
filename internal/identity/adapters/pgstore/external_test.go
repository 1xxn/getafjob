package pgstore_test

import (
	"errors"
	"testing"

	"github.com/1xxn/getafjob/internal/identity"
	"github.com/1xxn/getafjob/internal/identity/softauthn"
)

// An account elsewhere opens the account of its address only when the provider runs the mailbox, and never one with a
// passkey.
func TestSignInExternal(t *testing.T) {
	e := passkeyEnv(t)
	ctx := t.Context()
	max := identity.External{Provider: "google", Subject: "1", Email: "Max.Mustermann@example.com", Name: "Max Mustermann", Verified: true, Owner: true, Locale: "de"}
	if _, _, _, err := e.svc.SignInExternal(ctx, max, false); !errors.Is(err, identity.ErrNoAccount) {
		t.Fatalf("closed instance: %v", err)
	}
	u, token, created, err := e.svc.SignInExternal(ctx, max, true)
	if err != nil || !created || u.Email != "max.mustermann@example.com" || u.Locale != "de" || u.DisplayName != "Max Mustermann" {
		t.Fatalf("new account %+v %t, %v", u, created, err)
	}
	if got, _, err := e.svc.Authenticate(ctx, string(token)); err != nil || got.ID != u.ID {
		t.Fatalf("session: %v", err)
	}
	// The address changed at Google: the account stays the same.
	moved := max
	moved.Email = "neu@example.com"
	if again, _, created, err := e.svc.SignInExternal(ctx, moved, true); err != nil || created || again.ID != u.ID {
		t.Fatalf("again %+v %t, %v", again, created, err)
	}
	list, err := e.svc.Sessions(ctx, u.ID, string(token))
	if err != nil || len(list) != 2 || list[0].Method != identity.MethodGoogle {
		t.Fatalf("sessions %+v, %v", list, err)
	}

	erika := signedUp(t, e, "erika.musterfrau@example.com")
	stranger := identity.External{Provider: "google", Subject: "2", Email: erika.Email, Verified: true}
	if _, _, _, err := e.svc.SignInExternal(ctx, stranger, true); !errors.Is(err, identity.ErrProveAddress) {
		t.Fatalf("address checked long ago: %v", err)
	}
	stranger.Verified = false
	if _, _, _, err := e.svc.SignInExternal(ctx, stranger, true); !errors.Is(err, identity.ErrInvalidEmail) {
		t.Fatalf("unverified: %v", err)
	}
	owner := identity.External{Provider: "google", Subject: "3", Email: erika.Email, Verified: true, Owner: true}
	if got, _, created, err := e.svc.SignInExternal(ctx, owner, true); err != nil || created || got.ID != erika.ID {
		t.Fatalf("link by address: %+v, %v", got, err)
	}

	if err := register(t, e, u, token, softauthn.New("jobs.example.org", "https://jobs.example.org")); err != nil {
		t.Fatal(err)
	}
	if _, _, _, err := e.svc.SignInExternal(ctx, max, true); !errors.Is(err, identity.ErrPasskeyRequired) {
		t.Fatalf("around the passkey: %v", err)
	}
}
