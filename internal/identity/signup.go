package identity

import (
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/google/uuid"

	"github.com/1xxn/getafjob/internal/platform/i18n"
)

// Sign-up policy: a link works for SignUpTTL; one address and one client may ask only so often within signUpWindow.
const (
	SignUpTTL       = 24 * time.Hour
	signUpWindow    = 24 * time.Hour
	signUpPerEmail  = 3
	signUpPerClient = 10
)

// ErrThrowaway reports an address of a disposable mail service: employers could not reach the user there.
var ErrThrowaway = errors.New("identity: disposable e-mail address")

// throwaway are the common disposable mail services. The list only has to stop the obvious; the limits do the rest.
var throwaway = []string{"10minutemail.com", "guerrillamail.com", "guerrillamail.de", "mailinator.com", "tempmail.com",
	"temp-mail.org", "trashmail.com", "trashmail.de", "wegwerfemail.de", "yopmail.com", "sharklasers.com", "getnada.com",
	"maildrop.cc", "dispostable.com", "fakeinbox.com", "mintemail.com", "throwawaymail.com", "spamgourmet.com",
	"byom.de", "discard.email", "emailondeck.com", "mohmal.com", "tempr.email", "einrot.com", "muell.email"}

// SignUpRequest asks for an account.
type SignUpRequest struct {
	Email  string
	Locale i18n.Locale
	// CV seals the key to the CV they uploaded before under the token of the invitation; nil: none.
	CV     func(Token) ([]byte, error)
	Client string // address of the client, stored only as a hash and for signUpWindow
}

// NewSignUp is a stored request.
type NewSignUp struct {
	Email  string
	Client Hash
	At     time.Time
}

// Waiting is an address on the waitlist.
type Waiting struct {
	Email   string
	Locale  i18n.Locale
	Since   time.Time
	Invited *time.Time
}

// SignUpStore keeps sign-up requests and the waitlist (system role).
type SignUpStore interface {
	// AddSignUp stores a request unless the address or the client reached its limit since then; false then.
	AddSignUp(ctx context.Context, r NewSignUp, since time.Time, perEmail, perClient int) (bool, error)
	JoinWaitlist(ctx context.Context, email string, locale i18n.Locale, at time.Time) error
	Waitlist(ctx context.Context) ([]Waiting, error)
	MarkInvited(ctx context.Context, email string, at time.Time) error
	// Audit adds an entry to the audit log.
	Audit(ctx context.Context, e AuditEvent) error
}

// signUpAddress checks the address of a sign-up and reports whether it is within the limits.
func (s *Service) signUpAddress(ctx context.Context, r SignUpRequest) (email string, ok bool, err error) {
	email, err = NormalizeEmail(r.Email)
	if err != nil {
		return "", false, err
	}
	_, domain, _ := strings.Cut(email, "@")
	if slices.ContainsFunc(throwaway, func(d string) bool { return domain == d || strings.HasSuffix(domain, "."+d) }) {
		return "", false, ErrThrowaway
	}
	now := s.now()
	// The day in the hash keeps a client from being followed over time.
	client := sha256.Sum256([]byte(now.UTC().Format(time.DateOnly) + "|" + r.Client))
	ok, err = s.store.AddSignUp(ctx, NewSignUp{Email: email, Client: client, At: now}, now.Add(-signUpWindow), signUpPerEmail, signUpPerClient)
	return email, ok, err
}

// SignUp mails a link that creates the account; the link proves the address. The answer is the same whether the
// address has an account already (it then gets a sign-in link), and above the limits nothing is sent. Only an
// address that cannot be used is an error.
func (s *Service) SignUp(ctx context.Context, r SignUpRequest) error {
	if s.mailer == nil {
		return ErrMailDisabled
	}
	email, ok, err := s.signUpAddress(ctx, r)
	if err != nil || !ok {
		return err
	}
	if u, err := s.store.UserByMailbox(ctx, email); err == nil {
		return s.RequestMagicLink(ctx, u.Email) // the mail goes to the address of the account, which is the same mailbox
	} else if !errors.Is(err, ErrNotFound) {
		return err
	}
	token, hash := NewToken()
	expires := s.now().Add(SignUpTTL)
	audit := AuditEvent{Actor: "user", Code: "identity.signup_requested"}
	var cv []byte
	if r.CV != nil {
		if cv, err = r.CV(token); err != nil {
			return err
		}
	}
	if err := s.store.CreateInvitation(ctx, NewInvitation{Email: email, Role: RoleUser, Hash: hash, ExpiresAt: expires, CV: cv}, audit); err != nil {
		return err
	}
	// The mail goes to the address as it was stored, never to the request's own text.
	inv, err := s.store.InvitationByHash(ctx, hash)
	if err != nil {
		return err
	}
	link := s.link("/invite/", token)
	l := i18n.Parse(string(r.Locale))
	body := i18n.T(l, "mail.signup.body", map[string]any{"link": link, "expires": s.stamp(l, expires)})
	if err := s.mailer.Send(ctx, Mail{Kind: "signup", To: inv.Email, Locale: l, Subject: i18n.T(l, "mail.signup.subject", nil), Text: body, Button: i18n.T(l, "invite.submit", nil)}); err != nil {
		return fmt.Errorf("send sign-up link: %w", err)
	}
	return nil
}

// JoinWaitlist keeps an address until the instance takes new users. The answer is the same for a known address.
func (s *Service) JoinWaitlist(ctx context.Context, r SignUpRequest) error {
	email, ok, err := s.signUpAddress(ctx, r)
	if err != nil || !ok {
		return err
	}
	if _, err := s.store.UserByMailbox(ctx, email); err == nil {
		return nil
	} else if !errors.Is(err, ErrNotFound) {
		return err
	}
	return s.store.JoinWaitlist(ctx, email, i18n.Parse(string(r.Locale)), s.now())
}

// Waitlist lists the waiting addresses, oldest first.
func (s *Service) Waitlist(ctx context.Context) ([]Waiting, error) { return s.store.Waitlist(ctx) }

// InviteWaiting mails an invitation to the n longest waiting addresses and returns how many went out.
func (s *Service) InviteWaiting(ctx context.Context, n int) (int, error) {
	list, err := s.store.Waitlist(ctx)
	if err != nil {
		return 0, err
	}
	sent := 0
	for _, w := range list {
		if sent == n {
			break
		}
		if w.Invited != nil {
			continue
		}
		_, _, err := s.Invite(ctx, InviteRequest{Email: w.Email, Role: RoleUser, Locale: w.Locale, Send: true})
		if err != nil && !errors.Is(err, ErrEmailTaken) {
			return sent, err
		}
		if err == nil {
			sent++
		}
		if err := s.store.MarkInvited(ctx, w.Email, s.now()); err != nil {
			return sent, err
		}
	}
	return sent, nil
}

// Record writes something the user agreed to or withdrew into their audit log: which text (version) and when.
func (s *Service) Record(ctx context.Context, userID uuid.UUID, code string, params map[string]any) error {
	return s.store.Audit(ctx, AuditEvent{UserID: &userID, Actor: "user", Code: code, Params: params})
}
